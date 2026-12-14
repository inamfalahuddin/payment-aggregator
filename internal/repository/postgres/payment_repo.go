package postgres

import (
	"context"
	"errors"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PaymentRepository struct {
	primary *pgxpool.Pool
	replica *pgxpool.Pool
}

func NewPaymentRepository(primary, replica *pgxpool.Pool) *PaymentRepository {
	return &PaymentRepository{primary: primary, replica: replica}
}

func (r *PaymentRepository) GetMerchantByAPIKey(ctx context.Context, apiKey string) (*domain.Merchant, error) {
	const q = `
		SELECT id, name, api_key, hmac_secret_enc, COALESCE(webhook_url, ''), webhook_secret_enc, status
		FROM merchants.accounts
		WHERE api_key = $1 AND status = 'ACTIVE'
		LIMIT 1`
	var m domain.Merchant
	err := r.replica.QueryRow(ctx, q, apiKey).Scan(
		&m.ID, &m.Name, &m.APIKey, &m.HMACSecretEnc, &m.WebhookURL, &m.WebhookSecretEnc, &m.Status,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *PaymentRepository) CreateTransactionWithOutbox(ctx context.Context, txData *domain.Transaction, outbox *domain.OutboxEvent) error {
	tx, err := r.primary.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const insertTx = `
		INSERT INTO transaction.inbound (
			id, merchant_id, order_id, idempotency_key, vendor_code, vendor_ref_id,
			payment_channel, amount, fee_amount, refunded_amount, currency, status,
			payment_code, payment_method, payment_url, callback_url, expires_at, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`

	_, err = tx.Exec(ctx, insertTx,
		txData.ID, txData.MerchantID, txData.OrderID, txData.IdempotencyKey,
		txData.VendorCode, txData.VendorRefID, txData.Channel, txData.Amount,
		txData.FeeAmount, txData.RefundedAmount, txData.Currency, string(txData.Status),
		txData.PaymentCode, txData.PaymentMethod, txData.PaymentURL, txData.CallbackURL, txData.ExpiresAt, txData.CreatedAt, txData.UpdatedAt,
	)
	if err != nil {
		return err
	}

	if outbox != nil {
		const insertOutbox = `
			INSERT INTO outbox_events (id, aggregate_type, aggregate_id, event_type, payload, status, next_retry_at, created_at)
			VALUES ($1,$2,$3,$4,$5::jsonb,'PENDING',NOW(),NOW())`
		if _, err := tx.Exec(ctx, insertOutbox,
			outbox.ID, outbox.AggregateType, outbox.AggregateID, outbox.EventType, string(outbox.Payload),
		); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// txSelect lists the columns that domain.Transaction reads. Both lookups share it.
const txSelect = `
	SELECT id, merchant_id, order_id, idempotency_key, vendor_code, COALESCE(vendor_ref_id, ''),
	       payment_channel, amount, fee_amount, refunded_amount, currency, status,
	       COALESCE(payment_code, ''), COALESCE(payment_method, ''), COALESCE(payment_url, ''), COALESCE(callback_url, ''),
	       expires_at, paid_at, created_at, updated_at
	FROM transaction.inbound`

func (r *PaymentRepository) GetByIDForMerchant(ctx context.Context, id uuid.UUID, merchantID string) (*domain.Transaction, error) {
	return r.getTransaction(ctx, txSelect+` WHERE id = $1 AND merchant_id = $2 LIMIT 1`, id, merchantID)
}

// GetByID finds a transaction of any merchant. Only operator (admin) code may use it.
func (r *PaymentRepository) GetByID(ctx context.Context, id uuid.UUID) (*domain.Transaction, error) {
	return r.getTransaction(ctx, txSelect+` WHERE id = $1 LIMIT 1`, id)
}

func (r *PaymentRepository) getTransaction(ctx context.Context, q string, args ...any) (*domain.Transaction, error) {
	var t domain.Transaction
	var status string
	err := r.replica.QueryRow(ctx, q, args...).Scan(
		&t.ID, &t.MerchantID, &t.OrderID, &t.IdempotencyKey, &t.VendorCode, &t.VendorRefID,
		&t.Channel, &t.Amount, &t.FeeAmount, &t.RefundedAmount, &t.Currency, &status,
		&t.PaymentCode, &t.PaymentMethod, &t.PaymentURL, &t.CallbackURL, &t.ExpiresAt, &t.PaidAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Status = domain.TransactionStatus(status)
	return &t, nil
}

func (r *PaymentRepository) ListByMerchantKeyset(
	ctx context.Context,
	merchantID, status string,
	cursorTime *time.Time,
	cursorID *uuid.UUID,
	limit int,
) ([]domain.Transaction, error) {
	const q = `
		SELECT id, merchant_id, order_id, idempotency_key, vendor_code, COALESCE(vendor_ref_id, ''),
		       payment_channel, amount, fee_amount, refunded_amount, currency, status,
		       COALESCE(payment_code, ''), COALESCE(payment_method, ''), COALESCE(payment_url, ''), COALESCE(callback_url, ''),
	       expires_at, paid_at, created_at, updated_at
		FROM transaction.inbound
		WHERE merchant_id = $1
		  AND ($2 = '' OR status = $2)
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4))
		ORDER BY created_at DESC, id DESC
		LIMIT $5`

	rows, err := r.replica.Query(ctx, q, merchantID, status, cursorTime, cursorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.Transaction, 0, limit)
	for rows.Next() {
		var t domain.Transaction
		var st string
		if err := rows.Scan(
			&t.ID, &t.MerchantID, &t.OrderID, &t.IdempotencyKey, &t.VendorCode, &t.VendorRefID,
			&t.Channel, &t.Amount, &t.FeeAmount, &t.RefundedAmount, &t.Currency, &st,
			&t.PaymentCode, &t.PaymentMethod, &t.PaymentURL, &t.CallbackURL, &t.ExpiresAt, &t.PaidAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		t.Status = domain.TransactionStatus(st)
		items = append(items, t)
	}
	return items, rows.Err()
}

func (r *PaymentRepository) UpdateStatusByVendorRefWithOutbox(
	ctx context.Context,
	vendorCode, vendorRefID string,
	nextStatus domain.TransactionStatus,
	outbox *domain.OutboxEvent,
) error {
	tx, err := r.primary.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const q = `
		UPDATE transaction.inbound
		SET status = $1,
		    paid_at = CASE WHEN $1 = 'SUCCESS' AND paid_at IS NULL THEN NOW() ELSE paid_at END,
		    updated_at = NOW()
		WHERE vendor_code = $2 AND vendor_ref_id = $3`
	tag, err := tx.Exec(ctx, q, string(nextStatus), vendorCode, vendorRefID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}

	if outbox != nil {
		const insertOutbox = `
			INSERT INTO outbox_events (id, aggregate_type, aggregate_id, event_type, payload, status, next_retry_at, created_at)
			VALUES ($1,$2,$3,$4,$5::jsonb,'PENDING',NOW(),NOW())`
		if _, err := tx.Exec(ctx, insertOutbox,
			outbox.ID, outbox.AggregateType, outbox.AggregateID, outbox.EventType, string(outbox.Payload),
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *PaymentRepository) UpdateStatusAndRefund(
	ctx context.Context,
	id uuid.UUID,
	merchantID string,
	nextStatus domain.TransactionStatus,
	refundDelta int64,
) error {
	const q = `
		UPDATE transaction.inbound
		SET status = $1,
		    refunded_amount = refunded_amount + $2,
		    updated_at = NOW()
		WHERE id = $3 AND merchant_id = $4`
	tag, err := r.primary.Exec(ctx, q, string(nextStatus), refundDelta, id, merchantID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *PaymentRepository) ListStalePending(ctx context.Context, limit int) ([]domain.Transaction, error) {
	const q = `
		SELECT id, merchant_id, order_id, idempotency_key, vendor_code, COALESCE(vendor_ref_id, ''),
		       payment_channel, amount, fee_amount, refunded_amount, currency, status,
		       COALESCE(payment_code, ''), COALESCE(payment_method, ''), COALESCE(payment_url, ''), COALESCE(callback_url, ''),
	       expires_at, paid_at, created_at, updated_at
		FROM transaction.inbound
		WHERE status IN ('PENDING', 'PENDING_AMBIGUOUS')
		  AND created_at < NOW() - INTERVAL '2 minutes'
		  AND vendor_ref_id IS NOT NULL
		ORDER BY created_at ASC
		LIMIT $1`
	rows, err := r.primary.Query(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.Transaction, 0, limit)
	for rows.Next() {
		var t domain.Transaction
		var st string
		if err := rows.Scan(
			&t.ID, &t.MerchantID, &t.OrderID, &t.IdempotencyKey, &t.VendorCode, &t.VendorRefID,
			&t.Channel, &t.Amount, &t.FeeAmount, &t.RefundedAmount, &t.Currency, &st,
			&t.PaymentCode, &t.PaymentMethod, &t.PaymentURL, &t.CallbackURL, &t.ExpiresAt, &t.PaidAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		t.Status = domain.TransactionStatus(st)
		items = append(items, t)
	}
	return items, rows.Err()
}
