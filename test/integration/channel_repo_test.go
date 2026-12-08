//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestChannelRepository round-trips channel configuration through Postgres.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000005 applied; this test
// applies 000006 when the channels table is missing.
func TestChannelRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	ensureChannelMigration(t, ctx, pool)
	repo := postgres.NewChannelRepository(pool)
	const code = "ITEST_QRIS"
	t.Cleanup(func() { _ = repo.DeleteChannel(context.Background(), code) })

	first := domain.Channel{Code: code, Name: "QRIS test", Enabled: true, Vendors: []domain.ChannelVendor{
		{VendorCode: "XENDIT", Priority: 1, Enabled: true},
		{VendorCode: "DOKU", Priority: 2, Enabled: true},
	}}
	if err := repo.SaveChannel(ctx, first); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := repo.GetChannel(ctx, code)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "QRIS test" || !got.Enabled || len(got.Vendors) != 2 {
		t.Fatalf("unexpected channel: %+v", got)
	}
	if got.Vendors[0].VendorCode != "XENDIT" || got.Vendors[1].VendorCode != "DOKU" {
		t.Fatalf("vendors must come back ordered by priority: %+v", got.Vendors)
	}

	// Saving again replaces the vendor rows: DOKU moves first and XENDIT is disabled.
	second := domain.Channel{Code: code, Name: "QRIS renamed", Enabled: true, Vendors: []domain.ChannelVendor{
		{VendorCode: "DOKU", Priority: 1, Enabled: true},
		{VendorCode: "XENDIT", Priority: 2, Enabled: false},
	}}
	if err := repo.SaveChannel(ctx, second); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	got, err = repo.GetChannel(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "QRIS renamed" || len(got.Vendors) != 2 || got.Vendors[0].VendorCode != "DOKU" || got.Vendors[1].Enabled {
		t.Fatalf("re-save must replace vendors: %+v", got)
	}

	all, err := repo.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range all {
		if ch.Code == code {
			found = true
		}
	}
	if !found {
		t.Fatalf("list must include %s", code)
	}

	if err := repo.DeleteChannel(ctx, code); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.GetChannel(ctx, code); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get after delete: want ErrNotFound, got %v", err)
	}
	if err := repo.DeleteChannel(ctx, code); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: want ErrNotFound, got %v", err)
	}
}

func ensureChannelMigration(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.channels') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		return
	}
	_, file, _, _ := runtime.Caller(0)
	sql, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "migrations", "000006_channel_routing.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("apply channel migration: %v", err)
	}
}
