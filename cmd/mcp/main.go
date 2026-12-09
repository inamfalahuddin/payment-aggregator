// Command mcp is a Model Context Protocol server for this project. It speaks
// newline-delimited JSON-RPC over stdio, so Claude Code can start it as a local
// server (see .mcp.json at the repo root).
//
// Tools:
//
//	list_tables     tables and partitioned tables in every schema
//	describe_table columns, indexes, constraints and triggers of one table
//	query_readonly  one SELECT/WITH/SHOW/VALUES statement, run read-only
//	list_migrations migration files in migrations/, in order
//	run_tests       go test for the unit or integration suite
//
// Environment:
//
//	MCP_DATABASE_DSN  Postgres DSN for the tools that read the database. Required
//	                  for list_tables, describe_table, query_readonly, and for the
//	                  integration suite. Never written to the repo.
//	MCP_PROJECT_DIR   project root. Defaults to the working directory.
//
// Everything the server writes to stdout is protocol. Logs go to stderr.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "payment-aggregator"
	serverVersion   = "0.1.0"

	defaultRowLimit = 100
	maxRowLimit     = 500
	maxCellWidth    = 120
	queryTimeout    = 10 * time.Second
	testTimeout     = 10 * time.Minute
	maxTestOutput   = 8000 // bytes of go test output returned, from the end
)

// linkCheckFlag works around the bytedance/sonic linkname failure seen with Go 1.26.
// Remove it once sonic is upgraded.
const linkCheckFlag = "-ldflags=-checklinkname=0"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type server struct {
	pool       *pgxpool.Pool // nil when MCP_DATABASE_DSN is not set or unreachable
	dbErr      string        // why pool is nil, returned to the caller
	projectDir string
}

func main() {
	ctx := context.Background()
	srv := &server{projectDir: os.Getenv("MCP_PROJECT_DIR")}
	if srv.projectDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, "getwd:", err)
			os.Exit(1)
		}
		srv.projectDir = wd
	}
	if dsn := os.Getenv("MCP_DATABASE_DSN"); dsn == "" {
		srv.dbErr = "MCP_DATABASE_DSN is not set"
	} else if pool, err := pgxpool.New(ctx, dsn); err != nil {
		srv.dbErr = "cannot create database pool: " + err.Error()
	} else {
		srv.pool = pool
		defer pool.Close()
	}

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 16<<20)
	out := json.NewEncoder(os.Stdout)

	for in.Scan() {
		line := bytes.TrimSpace(in.Bytes())
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = out.Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		resp, reply := srv.handle(ctx, req)
		if reply {
			_ = out.Encode(resp)
		}
	}
	if err := in.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "stdin:", err)
	}
}

// handle returns the response to req. The bool is false for notifications, which get none.
func (s *server) handle(ctx context.Context, req rpcRequest) (rpcResponse, bool) {
	isNotification := len(req.ID) == 0
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}

	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": serverName, "version": serverVersion},
		}
	case "notifications/initialized", "notifications/cancelled":
		return resp, false
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolDefinitions()}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		// Tool failures are reported inside the result with isError, as MCP specifies,
		// so the model can read the message and adjust.
		text, err := s.callTool(ctx, p.Name, p.Arguments)
		if err != nil {
			text = err.Error()
		}
		resp.Result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": err != nil,
		}
	default:
		if isNotification {
			return resp, false
		}
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp, !isNotification
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_tables",
			"description": "List tables, partitioned tables and materialized views in every schema of the payment database, with estimated row counts. Partitions are left out.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "describe_table",
			"description": "Show the columns, indexes, constraints and triggers of one table or materialized view.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"schema": map[string]any{"type": "string", "description": "e.g. public, transaction, merchants, xendit"},
					"table":  map[string]any{"type": "string", "description": "e.g. inbound, outbound, logs_transaction"},
				},
				"required": []string{"schema", "table"},
			},
		},
		{
			"name":        "query_readonly",
			"description": "Run one SELECT, WITH, SHOW or VALUES statement inside a read-only transaction with a 10 second timeout. Other statements are refused. Results are capped at a row limit.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"sql":   map[string]any{"type": "string"},
					"limit": map[string]any{"type": "integer", "description": fmt.Sprintf("default %d, max %d", defaultRowLimit, maxRowLimit)},
				},
				"required": []string{"sql"},
			},
		},
		{
			"name":        "list_migrations",
			"description": "List the migration files in migrations/ in the order they apply, with the up and down file for each.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "run_tests",
			"description": "Run the Go unit tests (internal and cmd packages) or the integration tests (test/integration, needs MCP_DATABASE_DSN with migrations applied). Returns the outcome and the end of the output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"suite": map[string]any{"type": "string", "enum": []string{"unit", "integration"}},
				},
				"required": []string{"suite"},
			},
		},
	}
}

func (s *server) callTool(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	var args map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("arguments must be a JSON object: %w", err)
		}
	}
	str := func(key string) string {
		v, _ := args[key].(string)
		return v
	}

	switch name {
	case "list_tables":
		return s.listTables(ctx)
	case "describe_table":
		schema, table := str("schema"), str("table")
		if schema == "" || table == "" {
			return "", fmt.Errorf("schema and table are required")
		}
		return s.describeTable(ctx, schema, table)
	case "query_readonly":
		limit := defaultRowLimit
		if v, ok := args["limit"].(float64); ok && v > 0 {
			limit = int(v)
		}
		if limit > maxRowLimit {
			limit = maxRowLimit
		}
		return s.queryReadOnly(ctx, str("sql"), limit)
	case "list_migrations":
		return s.listMigrations()
	case "run_tests":
		return s.runTests(ctx, str("suite"))
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func (s *server) requirePool() error {
	if s.pool == nil {
		return fmt.Errorf("database not available: %s", s.dbErr)
	}
	return nil
}

func (s *server) listTables(ctx context.Context) (string, error) {
	if err := s.requirePool(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const q = `
		SELECT n.nspname, c.relname,
		       CASE c.relkind WHEN 'r' THEN 'table' WHEN 'p' THEN 'partitioned' WHEN 'm' THEN 'matview' END,
		       c.reltuples::bigint
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'm')
		  AND NOT c.relispartition
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND n.nspname NOT LIKE 'pg_toast%'
		ORDER BY 1, 2`
	rows, err := s.pool.Query(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var b strings.Builder
	fmt.Fprintf(&b, "%-14s %-28s %-12s %s\n", "SCHEMA", "TABLE", "KIND", "ROWS~")
	for rows.Next() {
		var schema, name, kind string
		var est int64
		if err := rows.Scan(&schema, &name, &kind, &est); err != nil {
			return "", err
		}
		rows := "n/a" // PostgreSQL reports -1 until the table has been analyzed
		if est >= 0 {
			rows = fmt.Sprint(est)
		}
		fmt.Fprintf(&b, "%-14s %-28s %-12s %s\n", schema, name, kind, rows)
	}
	return b.String(), rows.Err()
}

func (s *server) describeTable(ctx context.Context, schema, table string) (string, error) {
	if err := s.requirePool(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	// $1 and $2 are bound as values. The regclass cast quotes them itself.
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT to_regclass(format('%I.%I', $1::text, $2::text)) IS NOT NULL`, schema, table).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", fmt.Errorf("%s.%s does not exist", schema, table)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "== %s.%s ==\n\nCOLUMNS\n", schema, table)
	colRows, err := s.pool.Query(ctx, `
		SELECT column_name, data_type, is_nullable, COALESCE(column_default, '')
		FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2
		ORDER BY ordinal_position`, schema, table)
	if err != nil {
		return "", err
	}
	for colRows.Next() {
		var name, dtype, nullable, def string
		if err := colRows.Scan(&name, &dtype, &nullable, &def); err != nil {
			colRows.Close()
			return "", err
		}
		null := "NOT NULL"
		if nullable == "YES" {
			null = "NULL"
		}
		fmt.Fprintf(&b, "  %-26s %-24s %-9s %s\n", name, dtype, null, def)
	}
	colRows.Close()

	b.WriteString("\nCONSTRAINTS\n")
	conRows, err := s.pool.Query(ctx, `
		SELECT con.conname, pg_get_constraintdef(con.oid)
		FROM pg_constraint con
		WHERE con.conrelid = format('%I.%I', $1::text, $2::text)::regclass
		ORDER BY con.conname`, schema, table)
	if err != nil {
		return "", err
	}
	for conRows.Next() {
		var name, def string
		if err := conRows.Scan(&name, &def); err != nil {
			conRows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "  %s: %s\n", name, def)
	}
	conRows.Close()

	b.WriteString("\nINDEXES\n")
	idxRows, err := s.pool.Query(ctx, `
		SELECT indexname, indexdef FROM pg_indexes
		WHERE schemaname = $1 AND tablename = $2
		ORDER BY indexname`, schema, table)
	if err != nil {
		return "", err
	}
	for idxRows.Next() {
		var name, def string
		if err := idxRows.Scan(&name, &def); err != nil {
			idxRows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "  %s\n", def)
	}
	idxRows.Close()

	b.WriteString("\nTRIGGERS\n")
	trgRows, err := s.pool.Query(ctx, `
		SELECT tgname, pg_get_triggerdef(oid)
		FROM pg_trigger
		WHERE NOT tgisinternal AND tgrelid = format('%I.%I', $1::text, $2::text)::regclass
		ORDER BY tgname`, schema, table)
	if err != nil {
		return "", err
	}
	for trgRows.Next() {
		var name, def string
		if err := trgRows.Scan(&name, &def); err != nil {
			trgRows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "  %s\n", def)
	}
	trgRows.Close()
	return b.String(), nil
}

func (s *server) queryReadOnly(ctx context.Context, sql string, limit int) (string, error) {
	if err := s.requirePool(); err != nil {
		return "", err
	}
	clean, err := checkReadOnlySQL(sql)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '5s'"); err != nil {
		return "", err
	}

	rows, err := tx.Query(ctx, clean)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	var b strings.Builder
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	b.WriteString(strings.Join(names, "\t") + "\n")

	count := 0
	truncated := false
	for rows.Next() {
		if count == limit {
			truncated = true
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return "", err
		}
		cells := make([]string, len(vals))
		for i, v := range vals {
			cells[i] = formatCell(v)
		}
		b.WriteString(strings.Join(cells, "\t") + "\n")
		count++
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if truncated {
		fmt.Fprintf(&b, "(%d rows shown; limit reached, add a WHERE or raise limit up to %d)\n", count, maxRowLimit)
	} else {
		fmt.Fprintf(&b, "(%d rows)\n", count)
	}
	return b.String(), nil
}

// formatCell renders one value on one line. Binary columns show their size, not their bytes.
func formatCell(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return fmt.Sprintf("<%d bytes>", len(x))
	case time.Time:
		s = x.UTC().Format(time.RFC3339)
	default:
		s = fmt.Sprint(x)
	}
	s = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
	if len(s) > maxCellWidth {
		s = s[:maxCellWidth] + "…"
	}
	return s
}

// checkReadOnlySQL accepts one statement that starts with SELECT, WITH, SHOW, VALUES
// or TABLE. It returns the statement without its trailing semicolon. EXPLAIN is refused
// because EXPLAIN ANALYZE runs the statement. The read-only transaction is the real
// guard; this check gives a clear message before anything is sent.
func checkReadOnlySQL(sql string) (string, error) {
	s := strings.TrimSpace(sql)
	s = strings.TrimRight(s, "; \t\r\n")
	if s == "" {
		return "", fmt.Errorf("sql is empty")
	}
	if strings.Contains(s, ";") {
		return "", fmt.Errorf("send one statement at a time (found ';')")
	}

	body := stripLeadingComments(s)
	word := strings.ToUpper(firstWord(body))
	switch word {
	case "SELECT", "WITH", "SHOW", "VALUES", "TABLE":
		return s, nil
	case "":
		return "", fmt.Errorf("sql has no statement")
	}
	return "", fmt.Errorf("%s is not allowed here; query_readonly runs SELECT, WITH, SHOW, VALUES or TABLE only", word)
}

// stripLeadingComments removes "-- ..." and "/* ... */" comments that come before the statement.
func stripLeadingComments(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "--"):
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				return ""
			}
			s = s[i+1:]
		case strings.HasPrefix(s, "/*"):
			i := strings.Index(s, "*/")
			if i < 0 {
				return ""
			}
			s = s[i+2:]
		default:
			return s
		}
	}
}

func firstWord(s string) string {
	end := 0
	for end < len(s) {
		c := s[end]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			break
		}
		end++
	}
	return s[:end]
}

func (s *server) listMigrations() (string, error) {
	dir := filepath.Join(s.projectDir, "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read migrations: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s\n", n)
	}
	return b.String(), nil
}

func (s *server) runTests(ctx context.Context, suite string) (string, error) {
	args := []string{"test", "-count=1", linkCheckFlag}
	var env []string
	switch suite {
	case "unit":
		args = append(args, "./internal/...", "./cmd/...")
	case "integration":
		dsn := os.Getenv("MCP_DATABASE_DSN")
		if dsn == "" {
			return "", fmt.Errorf("MCP_DATABASE_DSN is not set; the integration suite needs a migrated database")
		}
		args = append(args, "-tags=integration", "./test/integration/...")
		env = append(os.Environ(), "TEST_DATABASE_DSN="+dsn)
	default:
		return "", fmt.Errorf("suite must be unit or integration")
	}

	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = os.Getenv("MCP_PROJECT_DIR")
	if cmd.Dir == "" {
		cmd.Dir = s.projectDir
	}
	if env != nil {
		cmd.Env = env
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	runErr := cmd.Run()

	out := buf.String()
	if len(out) > maxTestOutput {
		out = "...\n" + out[len(out)-maxTestOutput:]
	}
	status := "PASS"
	if runErr != nil {
		status = "FAIL"
	}
	return fmt.Sprintf("go test %s suite: %s\n\n%s", suite, status, out), nil
}
