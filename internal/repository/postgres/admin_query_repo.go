package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AdminQueryRepository reads transactions and logged exchanges for the admin
// dashboard. It uses the replica pool, so dashboard reads do not load the primary.
type AdminQueryRepository struct {
	replica *pgxpool.Pool
}

func NewAdminQueryRepository(replica *pgxpool.Pool) *AdminQueryRepository {
	return &AdminQueryRepository{replica: replica}
}

// ChannelSummaries returns one row per payment channel with transactions in [from, to).
// SUM results are cast to bigint so they scan into int64 (SUM of bigint is numeric).
func (r *AdminQueryRepository) ChannelSummaries(ctx context.Context, from, to time.Time) ([]domain.ChannelSummary, error) {
	const q = `
		SELECT payment_channel,
		       COUNT(*),
		       COUNT(*) FILTER (WHERE status = 'SUCCESS'),
		       COUNT(*) FILTER (WHERE status IN ('PENDING', 'PENDING_AMBIGUOUS')),
		       COUNT(*) FILTER (WHERE status IN ('FAILED', 'EXPIRED', 'CANCELLED')),
		       COALESCE(SUM(amount) FILTER (WHERE status = 'SUCCESS'), 0)::bigint,
		       COALESCE(SUM(fee_amount) FILTER (WHERE status = 'SUCCESS'), 0)::bigint,
		       COALESCE(SUM(refunded_amount), 0)::bigint
		FROM transaction.inbound
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY payment_channel
		ORDER BY COUNT(*) DESC, payment_channel`
	rows, err := r.replica.Query(ctx, q, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.ChannelSummary{}
	for rows.Next() {
		var s domain.ChannelSummary
		if err := rows.Scan(&s.Channel, &s.Total, &s.Success, &s.Pending, &s.Failed,
			&s.GMVSuccess, &s.FeeSuccess, &s.RefundedAmount); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// likePattern turns a user search into a substring LIKE pattern. % and _ and \ are escaped,
// so the search text is matched literally.
func likePattern(s string) any {
	if s == "" {
		return nil
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// ListTransactions returns incoming transactions newest first, keyset-paginated on (created_at, id).
func (r *AdminQueryRepository) ListTransactions(ctx context.Context, f domain.TxFilter) ([]domain.TxListItem, error) {
	const q = `
		SELECT id::text, merchant_id, order_id, vendor_code, COALESCE(vendor_ref_id, ''),
		       payment_channel, currency::text, status, amount, fee_amount, refunded_amount,
		       created_at, paid_at, settled_at, settled_task_id, COALESCE(callback_url, ''),
		       lc.state, lc.last_http_status, lc.updated_at
		FROM transaction.inbound
		LEFT JOIN LATERAL (
		    SELECT mc.state, mc.last_http_status, mc.updated_at
		    FROM transaction.merchant_callbacks mc
		    WHERE mc.direction = 'INBOUND' AND mc.transaction_id = transaction.inbound.id
		    ORDER BY mc.created_at DESC LIMIT 1
		) lc ON TRUE
		WHERE (
		        ($3::boolean AND paid_at IS NOT NULL AND paid_at >= $4 AND paid_at < $5)
		     OR (NOT $3::boolean AND created_at >= $1 AND created_at < $2)
		      )
		  AND ($6::text IS NULL OR payment_channel = $6)
		  AND ($7::text IS NULL OR vendor_code = $7)
		  AND ($8::text IS NULL OR status = $8)
		  AND ($9::text IS NULL OR order_id ILIKE $9 ESCAPE '\' OR vendor_ref_id ILIKE $9 ESCAPE '\'
		       OR id::text ILIKE $9 ESCAPE '\')
		  AND ($10::timestamptz IS NULL OR (created_at, id) < ($10::timestamptz, $11::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $12`

	var channel, vendor, status, search, beforeID, beforeTime any
	paidMode := f.PaidFrom != nil || f.PaidTo != nil
	paidFrom, paidTo := f.From, f.To // unused unless paidMode
	if paidMode {
		paidFrom, paidTo = time.Time{}, time.Time{}
		if f.PaidFrom != nil {
			paidFrom = *f.PaidFrom
		}
		if f.PaidTo != nil {
			paidTo = *f.PaidTo
		}
	}
	if f.Channel != "" {
		channel = f.Channel
	}
	if f.Vendor != "" {
		vendor = f.Vendor
	}
	if f.Status != "" {
		status = f.Status
	}
	search = likePattern(f.Search)
	if f.BeforeTime != nil {
		beforeTime = *f.BeforeTime
		beforeID = f.BeforeID
	}

	rows, err := r.replica.Query(ctx, q, f.From, f.To, paidMode, paidFrom, paidTo,
		channel, vendor, status, search, beforeTime, beforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.TxListItem{}
	for rows.Next() {
		var t domain.TxListItem
		var lcState *string
		var lcHTTP *int
		var lcUpdated *time.Time
		if err := rows.Scan(&t.ID, &t.MerchantID, &t.OrderID, &t.VendorCode, &t.VendorRefID,
			&t.Channel, &t.Currency, &t.Status, &t.Amount, &t.FeeAmount, &t.RefundedAmount,
			&t.CreatedAt, &t.PaidAt, &t.SettledAt, &t.SettledTaskID, &t.CallbackURL,
			&lcState, &lcHTTP, &lcUpdated); err != nil {
			return nil, err
		}
		t.LastCallback = lastCallbackSummary(lcState, lcHTTP, lcUpdated)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListOutbounds returns settlements and disbursements newest first, keyset-paginated on (created_at, id).
func (r *AdminQueryRepository) ListOutbounds(ctx context.Context, f domain.OutboundFilter) ([]domain.OutboundListItem, error) {
	const q = `
		SELECT id::text, type, merchant_id, vendor_code, period_date, gross_amount, fee_amount, net_amount,
		       currency::text, COALESCE(destination_bank_code, ''), status, attempt,
		       COALESCE(vendor_ref_id, ''), COALESCE(last_error, ''), created_at, COALESCE(callback_url, ''),
		       lc.state, lc.last_http_status, lc.updated_at
		FROM transaction.outbound
		LEFT JOIN LATERAL (
		    SELECT mc.state, mc.last_http_status, mc.updated_at
		    FROM transaction.merchant_callbacks mc
		    WHERE mc.direction = 'OUTBOUND' AND mc.transaction_id = transaction.outbound.id
		    ORDER BY mc.created_at DESC LIMIT 1
		) lc ON TRUE
		WHERE created_at >= $1 AND created_at < $2
		  AND ($3::text IS NULL OR vendor_code = $3)
		  AND ($4::text IS NULL OR status = $4)
		  AND ($5::timestamptz IS NULL OR (created_at, id) < ($5::timestamptz, $6::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $7`

	var vendor, status, beforeID, beforeTime any
	if f.Vendor != "" {
		vendor = f.Vendor
	}
	if f.Status != "" {
		status = f.Status
	}
	if f.BeforeTime != nil {
		beforeTime = *f.BeforeTime
		beforeID = f.BeforeID
	}

	rows, err := r.replica.Query(ctx, q, f.From, f.To, vendor, status, beforeTime, beforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.OutboundListItem{}
	for rows.Next() {
		var o domain.OutboundListItem
		var lcState *string
		var lcHTTP *int
		var lcUpdated *time.Time
		if err := rows.Scan(&o.ID, &o.Type, &o.MerchantID, &o.VendorCode, &o.PeriodDate, &o.GrossAmount,
			&o.FeeAmount, &o.NetAmount, &o.Currency, &o.DestinationBank, &o.Status, &o.Attempt,
			&o.VendorRefID, &o.LastError, &o.CreatedAt, &o.CallbackURL,
			&lcState, &lcHTTP, &lcUpdated); err != nil {
			return nil, err
		}
		o.LastCallback = lastCallbackSummary(lcState, lcHTTP, lcUpdated)
		out = append(out, o)
	}
	return out, rows.Err()
}

// ListExchanges returns logged exchanges newest first, without bodies.
func (r *AdminQueryRepository) ListExchanges(ctx context.Context, f domain.ExchangeFilter) ([]domain.ExchangeListItem, error) {
	const q = `
		SELECT id, request_id, merchant_id, method, path, remote_ip, status_code, latency_ms, created_at
		FROM http_exchanges
		WHERE created_at >= $1 AND created_at < $2
		  AND status_code >= $3
		  AND ($4::bigint = 0 OR id < $4::bigint)
		ORDER BY id DESC
		LIMIT $5`
	rows, err := r.replica.Query(ctx, q, f.From, f.To, f.MinStatus, f.BeforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.ExchangeListItem{}
	for rows.Next() {
		var e domain.ExchangeListItem
		if err := rows.Scan(&e.ID, &e.RequestID, &e.MerchantID, &e.Method, &e.Path, &e.RemoteIP,
			&e.StatusCode, &e.LatencyMs, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetExchange returns one logged exchange with headers and bodies, or domain.ErrNotFound.
func (r *AdminQueryRepository) GetExchange(ctx context.Context, id int64) (domain.ExchangeDetail, error) {
	const q = `
		SELECT id, request_id, merchant_id, method, path, remote_ip, status_code, latency_ms, created_at,
		       request_headers, response_headers,
		       request_body, request_body_truncated, response_body, response_body_truncated
		FROM http_exchanges
		WHERE id = $1`
	var (
		d                      domain.ExchangeDetail
		reqHeaders, resHeaders []byte
		reqBody, resBody       []byte
	)
	err := r.replica.QueryRow(ctx, q, id).Scan(
		&d.ID, &d.RequestID, &d.MerchantID, &d.Method, &d.Path, &d.RemoteIP, &d.StatusCode, &d.LatencyMs, &d.CreatedAt,
		&reqHeaders, &resHeaders,
		&reqBody, &d.RequestBodyTruncated, &resBody, &d.ResponseBodyTruncated,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, domain.ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(reqHeaders, &d.RequestHeaders); err != nil {
		return d, err
	}
	if err := json.Unmarshal(resHeaders, &d.ResponseHeaders); err != nil {
		return d, err
	}
	d.RequestBody = string(reqBody)
	d.ResponseBody = string(resBody)
	return d, nil
}
