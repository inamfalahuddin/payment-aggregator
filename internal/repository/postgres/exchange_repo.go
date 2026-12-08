package postgres

import (
	"context"
	"encoding/json"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var exchangeColumns = []string{
	"request_id", "correlation_id", "merchant_id", "method", "path", "remote_ip",
	"request_headers", "request_body", "request_body_truncated",
	"status_code", "response_headers", "response_body", "response_body_truncated",
	"latency_ms", "created_at",
}

type ExchangeRepository struct {
	pool *pgxpool.Pool
}

func NewExchangeRepository(pool *pgxpool.Pool) *ExchangeRepository {
	return &ExchangeRepository{pool: pool}
}

// InsertExchanges writes a batch with COPY, which is one round trip per batch.
func (r *ExchangeRepository) InsertExchanges(ctx context.Context, rows []domain.HTTPExchange) error {
	_, err := r.pool.CopyFrom(ctx, pgx.Identifier{"http_exchanges"}, exchangeColumns,
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			ex := rows[i]
			reqHeaders, err := json.Marshal(ex.RequestHeaders)
			if err != nil {
				return nil, err
			}
			resHeaders, err := json.Marshal(ex.ResponseHeaders)
			if err != nil {
				return nil, err
			}
			// A nil []byte is written as NULL by COPY, and the body columns are NOT NULL.
			reqBody := ex.RequestBody
			if reqBody == nil {
				reqBody = []byte{}
			}
			resBody := ex.ResponseBody
			if resBody == nil {
				resBody = []byte{}
			}
			return []any{
				ex.RequestID, ex.CorrelationID, ex.MerchantID, ex.Method, ex.Path, ex.RemoteIP,
				reqHeaders, reqBody, ex.RequestBodyTruncated,
				ex.StatusCode, resHeaders, resBody, ex.ResponseBodyTruncated,
				ex.LatencyMs, ex.CreatedAt,
			}, nil
		}))
	return err
}

// GetExchangesByRequestID returns the stored exchanges for one request_id, oldest first.
func (r *ExchangeRepository) GetExchangesByRequestID(ctx context.Context, requestID string) ([]domain.HTTPExchange, error) {
	const q = `
		SELECT request_id, correlation_id, merchant_id, method, path, remote_ip,
		       request_headers, request_body, request_body_truncated,
		       status_code, response_headers, response_body, response_body_truncated,
		       latency_ms, created_at
		FROM http_exchanges
		WHERE request_id = $1
		ORDER BY id`
	rows, err := r.pool.Query(ctx, q, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.HTTPExchange
	for rows.Next() {
		var ex domain.HTTPExchange
		var reqHeaders, resHeaders []byte
		if err := rows.Scan(&ex.RequestID, &ex.CorrelationID, &ex.MerchantID, &ex.Method, &ex.Path, &ex.RemoteIP,
			&reqHeaders, &ex.RequestBody, &ex.RequestBodyTruncated,
			&ex.StatusCode, &resHeaders, &ex.ResponseBody, &ex.ResponseBodyTruncated,
			&ex.LatencyMs, &ex.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(reqHeaders, &ex.RequestHeaders); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(resHeaders, &ex.ResponseHeaders); err != nil {
			return nil, err
		}
		out = append(out, ex)
	}
	return out, rows.Err()
}
