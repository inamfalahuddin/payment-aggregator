package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type IdempotencyRecord struct {
	MerchantID     string
	IdempotencyKey string
	RequestHash    string
	StatusCode     int
	ResponseBody   []byte
}

type IdempotencyRepository struct {
	pool *pgxpool.Pool
}

func NewIdempotencyRepository(pool *pgxpool.Pool) *IdempotencyRepository {
	return &IdempotencyRepository{pool: pool}
}

func (r *IdempotencyRepository) Get(ctx context.Context, merchantID, key string) (*IdempotencyRecord, error) {
	const q = `
		SELECT merchant_id, idempotency_key, request_hash, status_code, response_body
		FROM idempotency_records
		WHERE merchant_id = $1 AND idempotency_key = $2
		LIMIT 1`
	var rec IdempotencyRecord
	err := r.pool.QueryRow(ctx, q, merchantID, key).Scan(
		&rec.MerchantID, &rec.IdempotencyKey, &rec.RequestHash, &rec.StatusCode, &rec.ResponseBody,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (r *IdempotencyRepository) Save(ctx context.Context, rec IdempotencyRecord) error {
	const q = `
		INSERT INTO idempotency_records (merchant_id, idempotency_key, request_hash, status_code, response_body)
		VALUES ($1, $2, $3, $4, $5::jsonb)
		ON CONFLICT (merchant_id, idempotency_key) DO NOTHING`
	// As a string: our connections use the simple protocol, which sends []byte as bytea.
	_, err := r.pool.Exec(ctx, q, rec.MerchantID, rec.IdempotencyKey, rec.RequestHash, rec.StatusCode, string(rec.ResponseBody))
	return err
}
