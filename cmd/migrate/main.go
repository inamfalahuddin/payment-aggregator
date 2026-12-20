// Command migrate applies and rolls back the SQL files in migrations/.
//
//	migrate up                apply every pending migration, in version order
//	migrate down              roll back the most recently applied migration
//	migrate status            list applied and pending migrations
//	migrate baseline N        mark versions <= N as applied without running them.
//	                          Use once for a database that was set up before this tool
//	                          existed (for example by the old docker initdb mounts).
//
// Environment:
//
//	DB_PRIMARY_DSN  target database. Point it at postgres directly, not pgbouncer:
//	                each migration runs in one transaction and takes an advisory lock.
//	MIGRATIONS_DIR  directory with NNNNNN_name.up.sql / .down.sql (default ./migrations).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// advisoryLockKey serialises concurrent migrate runs (for example two containers starting at once).
const advisoryLockKey = 728117001

var fileRe = regexp.MustCompile(`^(\d{6})_(.+)\.up\.sql$`)

type migration struct {
	version int
	name    string
	upPath  string
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: migrate up | down | status | baseline N")
	}
	dsn := os.Getenv("DB_PRIMARY_DSN")
	if dsn == "" {
		return errors.New("DB_PRIMARY_DSN is not set")
	}
	dir := os.Getenv("MIGRATIONS_DIR")
	if dir == "" {
		dir = "migrations"
	}
	migs, err := load(dir)
	if err != nil {
		return err
	}

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, advisoryLockKey); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	defer conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey)

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.schema_migrations (
		version    INT PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create tracking table: %w", err)
	}

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}

	switch args[0] {
	case "up":
		return up(ctx, conn, migs, applied)
	case "down":
		return down(ctx, conn, migs, applied)
	case "status":
		status(migs, applied)
		return nil
	case "baseline":
		if len(args) != 2 {
			return errors.New("usage: migrate baseline N")
		}
		n, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		return baseline(ctx, conn, migs, applied, n)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// load reads every up file in dir, sorted by version. Versions must be unique.
func load(dir string) ([]migration, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil {
		return nil, err
	}
	var migs []migration
	seen := map[int]string{}
	for _, p := range paths {
		m := fileRe.FindStringSubmatch(filepath.Base(p))
		if m == nil {
			return nil, fmt.Errorf("bad migration file name %s (want NNNNNN_name.up.sql)", p)
		}
		v, _ := strconv.Atoi(m[1])
		if prev, dup := seen[v]; dup {
			return nil, fmt.Errorf("version %d used twice: %s and %s", v, prev, p)
		}
		seen[v] = p
		migs = append(migs, migration{version: v, name: m[2], upPath: p})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	if len(migs) == 0 {
		return nil, fmt.Errorf("no *.up.sql files in %s", dir)
	}
	return migs, nil
}

func appliedVersions(ctx context.Context, conn *pgx.Conn) (map[int]bool, error) {
	rows, err := conn.Query(ctx, `SELECT version FROM public.schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read tracking table: %w", err)
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

func up(ctx context.Context, conn *pgx.Conn, migs []migration, applied map[int]bool) error {
	n := 0
	for _, m := range migs {
		if applied[m.version] {
			continue
		}
		sql, err := os.ReadFile(m.upPath)
		if err != nil {
			return err
		}
		if err := apply(ctx, conn, m, string(sql), true); err != nil {
			return fmt.Errorf("%06d_%s: %w (nothing from this file was kept)", m.version, m.name, err)
		}
		fmt.Printf("applied %06d_%s\n", m.version, m.name)
		n++
	}
	fmt.Printf("done: %d applied\n", n)
	return nil
}

func down(ctx context.Context, conn *pgx.Conn, migs []migration, applied map[int]bool) error {
	last := -1
	for _, m := range migs {
		if applied[m.version] && m.version > last {
			last = m.version
		}
	}
	if last < 0 {
		fmt.Println("nothing to roll back")
		return nil
	}
	for _, m := range migs {
		if m.version != last {
			continue
		}
		downPath := strings.TrimSuffix(m.upPath, ".up.sql") + ".down.sql"
		sql, err := os.ReadFile(downPath)
		if err != nil {
			return fmt.Errorf("no down file for %06d: %w", m.version, err)
		}
		if err := apply(ctx, conn, m, string(sql), false); err != nil {
			return fmt.Errorf("rollback %06d_%s: %w", m.version, m.name, err)
		}
		fmt.Printf("rolled back %06d_%s\n", m.version, m.name)
	}
	return nil
}

// apply runs one file and updates the tracking table in the same transaction.
func apply(ctx context.Context, conn *pgx.Conn, m migration, sql string, forward bool) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, sql); err != nil {
		return err
	}
	if forward {
		_, err = tx.Exec(ctx, `INSERT INTO public.schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM public.schema_migrations WHERE version = $1`, m.version)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func status(migs []migration, applied map[int]bool) {
	for _, m := range migs {
		state := "pending"
		if applied[m.version] {
			state = "applied"
		}
		fmt.Printf("%06d_%-40s %s\n", m.version, m.name, state)
	}
}

func baseline(ctx context.Context, conn *pgx.Conn, migs []migration, applied map[int]bool, upTo int) error {
	n := 0
	for _, m := range migs {
		if m.version > upTo || applied[m.version] {
			continue
		}
		if _, err := conn.Exec(ctx, `INSERT INTO public.schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			return err
		}
		fmt.Printf("baselined %06d_%s (not executed)\n", m.version, m.name)
		n++
	}
	fmt.Printf("done: %d recorded\n", n)
	return nil
}
