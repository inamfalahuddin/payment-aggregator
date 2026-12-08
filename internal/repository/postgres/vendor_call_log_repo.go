package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5/pgxpool"
)

// vendorCodePattern limits vendor codes to plain identifiers. The code becomes a
// schema name, so anything else is refused before it reaches SQL.
var vendorCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,15}$`)

// VendorCallLogRepository keeps one schema per vendor, as the backbone project
// does: XENDIT calls go to xendit.transaction_logs, DOKU calls to
// doku.transaction_logs, and so on. Vendors added later get their schema at
// startup, with no migration needed.
type VendorCallLogRepository struct {
	pool *pgxpool.Pool
}

var _ domain.VendorCallLogger = (*VendorCallLogRepository)(nil)

func NewVendorCallLogRepository(pool *pgxpool.Pool) *VendorCallLogRepository {
	return &VendorCallLogRepository{pool: pool}
}

// vendorSchema maps a vendor code (XENDIT) to its schema name (xendit).
func vendorSchema(code string) (string, error) {
	if !vendorCodePattern.MatchString(code) {
		return "", fmt.Errorf("%w: invalid vendor code %q", domain.ErrValidation, code)
	}
	return strings.ToLower(code), nil
}

// EnsureSchema creates the vendor's schema and log table if they are missing,
// and adds the raw exchange columns to tables created before they existed.
// It is safe to run on every startup.
func (r *VendorCallLogRepository) EnsureSchema(ctx context.Context, vendorCode string) error {
	schema, err := vendorSchema(vendorCode)
	if err != nil {
		return err
	}
	statements := []string{
		fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %s`, schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.transaction_logs (
			id              BIGSERIAL PRIMARY KEY,
			transaction_id  UUID NOT NULL,
			order_id        VARCHAR(64) NOT NULL,
			operation       VARCHAR(32) NOT NULL,
			attempt         SMALLINT NOT NULL CHECK (attempt >= 1),
			status          VARCHAR(16) NOT NULL CHECK (status IN ('SUCCESS', 'FAILED')),
			vendor_ref_id   VARCHAR(128) NOT NULL DEFAULT '',
			channel         VARCHAR(32) NOT NULL,
			amount          BIGINT NOT NULL,
			currency        CHAR(3) NOT NULL,
			http_status     INTEGER NOT NULL DEFAULT 0,
			error_message   TEXT NOT NULL DEFAULT '',
			retryable       BOOLEAN NOT NULL DEFAULT FALSE,
			latency_ms      DOUBLE PRECISION NOT NULL,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
		)`, schema),
		// Raw exchange: what was sent, what came back, and a curl that repeats the request.
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS request_method VARCHAR(10) NOT NULL DEFAULT ''`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS request_url TEXT NOT NULL DEFAULT ''`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS request_headers JSONB NOT NULL DEFAULT '[]'`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS request_body BYTEA NOT NULL DEFAULT ''::bytea`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS response_headers JSONB NOT NULL DEFAULT '[]'`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS response_body BYTEA NOT NULL DEFAULT ''::bytea`, schema),
		fmt.Sprintf(`ALTER TABLE %s.transaction_logs ADD COLUMN IF NOT EXISTS curl_command TEXT NOT NULL DEFAULT ''`, schema),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tl_transaction ON %s.transaction_logs (transaction_id)`, schema, schema),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tl_order ON %s.transaction_logs (order_id)`, schema, schema),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tl_status_created ON %s.transaction_logs (status, created_at)`, schema, schema),
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, stmt := range statements {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("prepare schema %s: %w", schema, err)
		}
	}
	return tx.Commit(ctx)
}

// LogVendorCall stores one vendor call attempt in the vendor's own table.
func (r *VendorCallLogRepository) LogVendorCall(ctx context.Context, vendorCode string, l domain.VendorCallLog) error {
	schema, err := vendorSchema(vendorCode)
	if err != nil {
		return err
	}
	reqHeaders, err := headersJSON(l.RequestHeaders)
	if err != nil {
		return err
	}
	respHeaders, err := headersJSON(l.ResponseHeaders)
	if err != nil {
		return err
	}

	query := fmt.Sprintf(`
		INSERT INTO %s.transaction_logs (
			transaction_id, order_id, operation, attempt, status, vendor_ref_id,
			channel, amount, currency, http_status, error_message, retryable,
			latency_ms, created_at,
			request_method, request_url, request_headers, request_body,
			response_headers, response_body, curl_command
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,
		          $15,$16,$17::jsonb,$18,$19::jsonb,$20,$21)`, schema)

	// A nil slice would be stored as NULL, and the body columns are NOT NULL. A
	// call that never got a response, or had no body, has nothing to store.
	reqBody, respBody := l.RequestBody, l.ResponseBody
	if reqBody == nil {
		reqBody = []byte{}
	}
	if respBody == nil {
		respBody = []byte{}
	}

	_, err = r.pool.Exec(ctx, query,
		l.TransactionID, l.OrderID, l.Operation, l.Attempt, l.Status, l.VendorRefID,
		l.Channel, l.Amount, l.Currency, l.HTTPStatus, l.ErrorMessage, l.Retryable,
		l.LatencyMs, l.CreatedAt,
		l.RequestMethod, l.RequestURL, reqHeaders, reqBody,
		respHeaders, respBody, l.CurlCommand,
	)
	return err
}

// headersJSON encodes headers as a JSON array of {name, value} objects, keeping
// their order and duplicates. A nil list is stored as an empty array.
func headersJSON(h []domain.HeaderPair) (string, error) {
	if h == nil {
		h = []domain.HeaderPair{}
	}
	b, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
