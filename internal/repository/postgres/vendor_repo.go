package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type VendorRepository struct {
	pool *pgxpool.Pool
}

func NewVendorRepository(pool *pgxpool.Pool) *VendorRepository {
	return &VendorRepository{pool: pool}
}

// SyncVendors makes enabled in vendors match codes exactly: every code is an
// enabled row, and every other row is disabled. Rows are never deleted, because
// old transactions still reference them, so the foreign key keeps working.
func (r *VendorRepository) SyncVendors(ctx context.Context, codes []string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const q = `
		INSERT INTO vendors (code, enabled) VALUES ($1, TRUE)
		ON CONFLICT (code) DO UPDATE SET enabled = TRUE, updated_at = NOW()`
	for _, code := range codes {
		if _, err := tx.Exec(ctx, q, code); err != nil {
			return err
		}
	}
	const disable = `
		UPDATE vendors SET enabled = FALSE, updated_at = NOW()
		WHERE enabled AND code <> ALL($1::text[])`
	if _, err := tx.Exec(ctx, disable, codes); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
