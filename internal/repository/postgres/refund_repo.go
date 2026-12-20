package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// refundLease is how long a refund may stay PENDING before its process counts as dead.
// It must be longer than one vendor refund call with all its timeouts.
const refundLease = 2 * time.Minute

// refundRetryAfter leaves the merchant time to retry before the worker does.
const refundRetryAfter = 30 * time.Second

// BeginRefund records a refund before the vendor is called and returns it with its payment.
// The payment row is locked, so two requests cannot both pass the amount check.
//
// When an earlier refund of the payment is undecided, that refund is returned with Resumed
// set, but only if the vendor can recognise a repeated refund number (retrySafe) and the
// amount is the same.
func (r *PaymentRepository) BeginRefund(ctx context.Context, txID uuid.UUID, amount int64, reason string, retrySafe bool) (*domain.Refund, *domain.Transaction, error) {
	if amount <= 0 {
		return nil, nil, fmt.Errorf("%w: refund amount must be > 0", domain.ErrValidation)
	}
	dbtx, err := r.primary.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = dbtx.Rollback(ctx) }()

	t, err := scanTransaction(dbtx.QueryRow(ctx, txSelect+` WHERE id = $1 FOR UPDATE`, txID))
	if err != nil {
		return nil, nil, err
	}

	var open domain.Refund
	var stale bool
	err = dbtx.QueryRow(ctx, `
		SELECT id, amount, reason, status = 'UNKNOWN' OR updated_at < NOW() - make_interval(secs => $2)
		FROM transaction.refunds
		WHERE transaction_id = $1 AND status IN ('PENDING', 'UNKNOWN')`, txID, refundLease.Seconds()).
		Scan(&open.ID, &open.Amount, &open.Reason, &stale)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No undecided refund: start a new one below.
	case err != nil:
		return nil, nil, err
	case !stale:
		return nil, nil, domain.ErrRefundInProgress
	case !retrySafe || open.Amount != amount:
		return nil, nil, fmt.Errorf("%w (amount %d)", domain.ErrRefundUnresolved, open.Amount)
	default:
		if _, err := dbtx.Exec(ctx, `UPDATE transaction.refunds SET status = 'PENDING', updated_at = NOW() WHERE id = $1`, open.ID); err != nil {
			return nil, nil, err
		}
		open.TransactionID, open.Resumed = txID, true
		return &open, t, dbtx.Commit(ctx)
	}

	if t.RefundedAmount+amount > t.Amount {
		return nil, nil, fmt.Errorf("%w: refund exceeds remaining amount", domain.ErrValidation)
	}
	if !t.Status.CanTransitionTo(t.StatusAfterRefund(amount)) {
		return nil, nil, domain.ErrInvalidStateTransition
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, nil, err
	}
	if _, err := dbtx.Exec(ctx, `
		INSERT INTO transaction.refunds (id, transaction_id, merchant_id, amount, reason, status)
		VALUES ($1, $2, $3, $4, $5, 'PENDING')`, id, txID, t.MerchantID, amount, reason); err != nil {
		return nil, nil, err
	}
	return &domain.Refund{ID: id, TransactionID: txID, Amount: amount, Reason: reason}, t, dbtx.Commit(ctx)
}

// CompleteRefund marks the refund paid and adds it to the payment, in one transaction.
// A refund that is already decided is left as it is, so it is never added twice.
func (r *PaymentRepository) CompleteRefund(ctx context.Context, refund *domain.Refund) error {
	dbtx, err := r.primary.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = dbtx.Rollback(ctx) }()
	// Same lock order as BeginRefund: payment first, then refund.
	t, err := scanTransaction(dbtx.QueryRow(ctx, txSelect+` WHERE id = $1 FOR UPDATE`, refund.TransactionID))
	if err != nil {
		return err
	}
	tag, err := dbtx.Exec(ctx, `
		UPDATE transaction.refunds SET status = 'SUCCESS', last_error = NULL, updated_at = NOW()
		WHERE id = $1 AND status IN ('PENDING', 'UNKNOWN')`, refund.ID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if _, err := dbtx.Exec(ctx, `
		UPDATE transaction.inbound
		SET status = $1, refunded_amount = refunded_amount + $2, updated_at = NOW()
		WHERE id = $3`, string(t.StatusAfterRefund(refund.Amount)), refund.Amount, refund.TransactionID); err != nil {
		return err
	}
	return dbtx.Commit(ctx)
}

// CloseRefund records a refund the vendor refused (FAILED) or did not clearly answer (UNKNOWN).
func (r *PaymentRepository) CloseRefund(ctx context.Context, id uuid.UUID, unknown bool, cause error) error {
	status := "FAILED"
	if unknown {
		status = "UNKNOWN"
	}
	_, err := r.primary.Exec(ctx, `
		UPDATE transaction.refunds SET status = $2, last_error = $3, updated_at = NOW()
		WHERE id = $1 AND status = 'PENDING'`, id, status, cause.Error())
	return err
}

// ListUnresolvedRefunds returns undecided refunds of these vendors that nobody is working
// on, least recently tried first.
func (r *PaymentRepository) ListUnresolvedRefunds(ctx context.Context, vendorCodes []string, limit int) ([]domain.Refund, error) {
	rows, err := r.primary.Query(ctx, `
		SELECT r.id, r.transaction_id, r.amount, r.reason, i.vendor_code
		FROM transaction.refunds r
		JOIN transaction.inbound i ON i.id = r.transaction_id
		WHERE i.vendor_code = ANY($1)
		  AND (r.status = 'UNKNOWN' AND r.updated_at < NOW() - make_interval(secs => $2)
		    OR r.status = 'PENDING' AND r.updated_at < NOW() - make_interval(secs => $3))
		ORDER BY r.updated_at
		LIMIT $4`, vendorCodes, refundRetryAfter.Seconds(), refundLease.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Refund, error) {
		var x domain.Refund
		err := row.Scan(&x.ID, &x.TransactionID, &x.Amount, &x.Reason, &x.VendorCode)
		return x, err
	})
}
