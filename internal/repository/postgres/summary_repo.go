package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// sqlExecer is satisfied by *pgxpool.Pool and pgx.Tx, so a settle history row can
// be written inside the same transaction as the status change it records.
type sqlExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pgCheckViolation is the SQLSTATE for a failed CHECK constraint.
const pgCheckViolation = "23514"

// SummaryRepository writes the summary schema.
type SummaryRepository struct {
	pool *pgxpool.Pool
}

func NewSummaryRepository(pool *pgxpool.Pool) *SummaryRepository {
	return &SummaryRepository{pool: pool}
}

// AppendSettleHistory records one status change of a settlement or disbursement.
func (r *SummaryRepository) AppendSettleHistory(ctx context.Context, db sqlExecer, h domain.SettleHistory) error {
	const q = `
		INSERT INTO summary.settle_histories (outbound_id, from_status, to_status, attempt, vendor_ref_id, last_error, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`
	createdAt := h.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := db.Exec(ctx, q,
		h.OutboundID, h.FromStatus, h.ToStatus, h.Attempt, h.VendorRefID, h.LastError, createdAt,
	)
	return err
}

// PostBalanceEntry moves money into or out of one bucket of a merchant's balance and
// writes the matching summary.balance_ledger row, in one transaction. It returns the
// bucket's balance after the entry. A debit that would make the balance negative is
// rejected as a validation error by the table's CHECK constraint.
func (r *SummaryRepository) PostBalanceEntry(ctx context.Context, e domain.BalanceEntry) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	after, err := PostBalanceEntryTx(ctx, tx, e)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return after, nil
}

// PostBalanceEntryTx is PostBalanceEntry inside a transaction the caller owns, so a
// balance credit can commit together with the payment status change that earns it.
func PostBalanceEntryTx(ctx context.Context, tx pgx.Tx, e domain.BalanceEntry) (int64, error) {
	column, err := bucketColumn(e.Bucket)
	if err != nil {
		return 0, err
	}
	if e.Amount <= 0 {
		return 0, fmt.Errorf("%w: amount must be positive", domain.ErrValidation)
	}
	var delta int64
	switch e.Direction {
	case domain.DirectionCredit:
		delta = e.Amount
	case domain.DirectionDebit:
		delta = -e.Amount
	default:
		return 0, fmt.Errorf("%w: direction must be %s or %s", domain.ErrValidation, domain.DirectionCredit, domain.DirectionDebit)
	}

	// column is one of two fixed names from bucketColumn, never user input.
	update := fmt.Sprintf(`
		UPDATE merchants.balances
		SET %[1]s = %[1]s + $1, updated_at = NOW()
		WHERE merchant_id = $2
		RETURNING %[1]s`, column)

	var after int64
	err = tx.QueryRow(ctx, update, delta, e.MerchantID).Scan(&after)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgCheckViolation {
			return 0, fmt.Errorf("%w: insufficient %s balance", domain.ErrValidation, e.Bucket)
		}
		return 0, err
	}

	const insert = `
		INSERT INTO summary.balance_ledger (
			merchant_id, direction, bucket, amount, balance_after, reference_type, reference_id, description
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	if _, err := tx.Exec(ctx, insert,
		e.MerchantID, e.Direction, e.Bucket, e.Amount, after, e.ReferenceType, e.ReferenceID, e.Description,
	); err != nil {
		return 0, err
	}
	return after, nil
}

// bucketColumn maps a balance bucket to its merchants.balances column.
func bucketColumn(bucket string) (string, error) {
	switch bucket {
	case domain.BucketActive:
		return "active_balance", nil
	case domain.BucketSettle:
		return "settle_balance", nil
	}
	return "", fmt.Errorf("%w: bucket must be %s or %s", domain.ErrValidation, domain.BucketActive, domain.BucketSettle)
}
