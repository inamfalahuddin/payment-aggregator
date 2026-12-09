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

// VendorCallLogRepository keeps one schema per vendor (xendit, doku, midtrans,
// manjo). Each schema holds logs_transaction, logs_callback and logs_beneficiary.
// Vendors added later get their schema at startup, with no migration needed.
type VendorCallLogRepository struct {
	pool *pgxpool.Pool
}

var _ domain.VendorCallLogger = (*VendorCallLogRepository)(nil)
var _ domain.VendorCallbackLogger = (*VendorCallLogRepository)(nil)

func NewVendorCallLogRepository(pool *pgxpool.Pool) *VendorCallLogRepository {
	return &VendorCallLogRepository{pool: pool}
}

// vendorSchema maps a vendor code (XENDIT) to its schema name (xendit).
func vendorSchema(code string) (string, error) {
	if !vendorCodePattern.MatchString(code) {
		return "", fmt.Errorf("%w: invalid vendor code %q", domain.ErrValidation, code)
	}
	return "vendor_" + strings.ToLower(code), nil
}

// EnsureSchema creates the vendor's schema and its three log tables if they are
// missing. A transaction_logs table from an earlier release is renamed in place.
// It is safe to run on every startup; the DDL matches migration 000008.
func (r *VendorCallLogRepository) EnsureSchema(ctx context.Context, vendorCode string) error {
	schema, err := vendorSchema(vendorCode)
	bare := strings.ToLower(vendorCode)
	if err != nil {
		return err
	}
	statements := []string{
		// Schemas from earlier releases were named after the vendor alone (xendit).
		fmt.Sprintf(`DO $do$ BEGIN
			IF EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = '%[2]s')
			   AND NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = '%[1]s') THEN
				ALTER SCHEMA %[2]s RENAME TO %[1]s;
			END IF;
		END $do$`, schema, bare),
		fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %[1]s`, schema),
		fmt.Sprintf(`DO $do$ BEGIN
			IF to_regclass('%[1]s.transaction_logs') IS NOT NULL AND to_regclass('%[1]s.logs_transaction') IS NULL THEN
				ALTER TABLE %[1]s.transaction_logs RENAME TO logs_transaction;
			END IF;
		END $do$`, schema),
		fmt.Sprintf(`ALTER INDEX IF EXISTS %[1]s.idx_%[2]s_tl_transaction RENAME TO idx_%[2]s_lt_transaction`, schema, bare),
		fmt.Sprintf(`ALTER INDEX IF EXISTS %[1]s.idx_%[2]s_tl_order RENAME TO idx_%[2]s_lt_order`, schema, bare),
		fmt.Sprintf(`ALTER INDEX IF EXISTS %[1]s.idx_%[2]s_tl_status_created RENAME TO idx_%[2]s_lt_status_created`, schema, bare),

		// Every vendor call attempt, with the raw exchange and a curl that repeats it.
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %[1]s.logs_transaction (
			id               BIGSERIAL PRIMARY KEY,
			transaction_id   UUID NOT NULL,
			order_id         VARCHAR(64) NOT NULL,
			operation        VARCHAR(32) NOT NULL,
			attempt          SMALLINT NOT NULL CHECK (attempt >= 1),
			status           VARCHAR(16) NOT NULL CHECK (status IN ('SUCCESS', 'FAILED')),
			vendor_ref_id    VARCHAR(128) NOT NULL DEFAULT '',
			channel          VARCHAR(32) NOT NULL,
			amount           BIGINT NOT NULL,
			currency         CHAR(3) NOT NULL,
			http_status      INTEGER NOT NULL DEFAULT 0,
			error_message    TEXT NOT NULL DEFAULT '',
			retryable        BOOLEAN NOT NULL DEFAULT FALSE,
			latency_ms       DOUBLE PRECISION NOT NULL,
			created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
			request_method   VARCHAR(10) NOT NULL DEFAULT '',
			request_url      TEXT NOT NULL DEFAULT '',
			request_headers  JSONB NOT NULL DEFAULT '[]',
			request_body     BYTEA NOT NULL DEFAULT ''::bytea,
			response_headers JSONB NOT NULL DEFAULT '[]',
			response_body    BYTEA NOT NULL DEFAULT ''::bytea,
			curl_command     TEXT NOT NULL DEFAULT ''
		)`, schema),
		// Tables created before the raw exchange columns existed get them here.
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS request_method VARCHAR(10) NOT NULL DEFAULT ''`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS request_url TEXT NOT NULL DEFAULT ''`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS request_headers JSONB NOT NULL DEFAULT '[]'`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS request_body BYTEA NOT NULL DEFAULT ''::bytea`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS response_headers JSONB NOT NULL DEFAULT '[]'`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS response_body BYTEA NOT NULL DEFAULT ''::bytea`, schema),
		fmt.Sprintf(`ALTER TABLE %[1]s.logs_transaction ADD COLUMN IF NOT EXISTS curl_command TEXT NOT NULL DEFAULT ''`, schema),

		// Every callback the vendor sent us, accepted or rejected.
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %[1]s.logs_callback (
			id               BIGSERIAL PRIMARY KEY,
			vendor_ref_id    VARCHAR(128) NOT NULL DEFAULT '',
			event_status     VARCHAR(24) NOT NULL DEFAULT '',
			accepted         BOOLEAN NOT NULL,
			http_status      INTEGER NOT NULL,
			error_code       VARCHAR(64) NOT NULL DEFAULT '',
			error_message    TEXT NOT NULL DEFAULT '',
			request_method   VARCHAR(10) NOT NULL DEFAULT '',
			request_url      TEXT NOT NULL DEFAULT '',
			request_headers  JSONB NOT NULL DEFAULT '[]',
			request_body     BYTEA NOT NULL DEFAULT ''::bytea,
			response_headers JSONB NOT NULL DEFAULT '[]',
			response_body    BYTEA NOT NULL DEFAULT ''::bytea,
			curl_command     TEXT NOT NULL DEFAULT '',
			created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
		)`, schema),

		// Account names already checked with the vendor.
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %[1]s.logs_beneficiary (
			id           BIGSERIAL PRIMARY KEY,
			method       VARCHAR(16) NOT NULL CHECK (method IN ('BANK_TRANSFER', 'EWALLET')),
			bank_code    VARCHAR(32) NOT NULL,
			account_no   VARCHAR(64) NOT NULL DEFAULT '',
			phone_no     VARCHAR(20) NOT NULL DEFAULT '',
			account_name VARCHAR(128) NOT NULL,
			checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			CONSTRAINT uq_%[1]s_beneficiary UNIQUE (method, bank_code, account_no, phone_no),
			CONSTRAINT chk_%[1]s_beneficiary_identity CHECK (
				(method = 'BANK_TRANSFER' AND account_no <> '' AND phone_no = '')
				OR (method = 'EWALLET' AND phone_no <> '' AND account_no = '')
			)
		)`, schema),

		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%[2]s_lt_transaction ON %[1]s.logs_transaction (transaction_id)`, schema, bare),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%[2]s_lt_order ON %[1]s.logs_transaction (order_id)`, schema, bare),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%[2]s_lt_status_created ON %[1]s.logs_transaction (status, created_at)`, schema, bare),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%[2]s_lc_vendor_ref ON %[1]s.logs_callback (vendor_ref_id)`, schema, bare),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%[2]s_lc_created ON %[1]s.logs_callback (created_at)`, schema, bare),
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

// LogVendorCall stores one vendor call attempt in the vendor's logs_transaction table.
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
		INSERT INTO %s.logs_transaction (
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
