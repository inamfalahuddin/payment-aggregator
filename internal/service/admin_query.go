package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
)

// AdminQueryStore is the read side used by the admin dashboard (*postgres.AdminQueryRepository).
type AdminQueryStore interface {
	ChannelSummaries(ctx context.Context, from, to time.Time) ([]domain.ChannelSummary, error)
	ListTransactions(ctx context.Context, f domain.TxFilter) ([]domain.TxListItem, error)
	ListExchanges(ctx context.Context, f domain.ExchangeFilter) ([]domain.ExchangeListItem, error)
	GetExchange(ctx context.Context, id int64) (domain.ExchangeDetail, error)
}

const (
	defaultLimit = 50
	maxLimit     = 200
)

var windows = map[string]time.Duration{
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

var knownStatuses = map[string]bool{
	"PENDING": true, "PENDING_AMBIGUOUS": true, "SUCCESS": true, "FAILED": true,
	"EXPIRED": true, "CANCELLED": true, "REFUNDED": true, "PARTIALLY_REFUNDED": true,
}

// ParseWindow turns "1h", "24h", "7d" or "30d" into [now-d, now). Empty means 24h.
func ParseWindow(raw string, now time.Time) (time.Time, time.Time, error) {
	if raw == "" {
		raw = "24h"
	}
	d, ok := windows[raw]
	if !ok {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: window must be one of 1h, 24h, 7d, 30d", domain.ErrValidation)
	}
	return now.Add(-d), now, nil
}

// ParseLimit clamps the page size to 1..200 and defaults to 50.
func ParseLimit(raw string) (int, error) {
	if raw == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%w: limit must be a positive number", domain.ErrValidation)
	}
	if n > maxLimit {
		n = maxLimit
	}
	return n, nil
}

// FormatTxCursor encodes the keyset position of the last row of a page.
func FormatTxCursor(t time.Time, id string) string {
	return strconv.FormatInt(t.UnixNano(), 10) + "|" + id
}

// ParseTxCursor decodes a cursor from FormatTxCursor. An empty string means the first page.
func ParseTxCursor(raw string) (*time.Time, string, error) {
	if raw == "" {
		return nil, "", nil
	}
	parts := strings.SplitN(raw, "|", 2)
	if len(parts) != 2 {
		return nil, "", fmt.Errorf("%w: invalid cursor", domain.ErrValidation)
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid cursor", domain.ErrValidation)
	}
	t := time.Unix(0, nanos).UTC()
	return &t, parts[1], nil
}

// AdminQueries serves the read-only admin views: summary, transactions and logs.
type AdminQueries struct {
	store AdminQueryStore
	now   func() time.Time
}

func NewAdminQueries(store AdminQueryStore) *AdminQueries {
	return &AdminQueries{store: store, now: time.Now}
}

// SummaryResult is the summary view: totals across channels plus one row per channel.
type SummaryResult struct {
	Window   string                 `json:"window"`
	From     time.Time              `json:"from"`
	To       time.Time              `json:"to"`
	Totals   ChannelTotals          `json:"totals"`
	Channels []ChannelSummaryResult `json:"channels"`
}

type ChannelTotals struct {
	Total          int64   `json:"total"`
	Success        int64   `json:"success"`
	Pending        int64   `json:"pending"`
	Failed         int64   `json:"failed"`
	SuccessRatePct float64 `json:"success_rate_pct"`
	GMVSuccess     int64   `json:"gmv_success"`
	FeeSuccess     int64   `json:"fee_success"`
	RefundedAmount int64   `json:"refunded_amount"`
}

type ChannelSummaryResult struct {
	domain.ChannelSummary
	SuccessRatePct float64 `json:"success_rate_pct"`
}

func rate(success, total int64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(success) / float64(total)
}

func (s *AdminQueries) Summary(ctx context.Context, window string) (SummaryResult, error) {
	from, to, err := ParseWindow(window, s.now())
	if err != nil {
		return SummaryResult{}, err
	}
	rows, err := s.store.ChannelSummaries(ctx, from, to)
	if err != nil {
		return SummaryResult{}, err
	}
	if window == "" {
		window = "24h"
	}
	res := SummaryResult{Window: window, From: from, To: to, Channels: make([]ChannelSummaryResult, 0, len(rows))}
	for _, r := range rows {
		res.Channels = append(res.Channels, ChannelSummaryResult{ChannelSummary: r, SuccessRatePct: rate(r.Success, r.Total)})
		res.Totals.Total += r.Total
		res.Totals.Success += r.Success
		res.Totals.Pending += r.Pending
		res.Totals.Failed += r.Failed
		res.Totals.GMVSuccess += r.GMVSuccess
		res.Totals.FeeSuccess += r.FeeSuccess
		res.Totals.RefundedAmount += r.RefundedAmount
	}
	res.Totals.SuccessRatePct = rate(res.Totals.Success, res.Totals.Total)
	return res, nil
}

// TxQuery is the parsed request for the transaction list.
type TxQuery struct {
	Window  string
	Channel string
	Status  string
	Limit   string
	Cursor  string
}

// Transactions returns one page of transactions and the cursor for the next page ("" when done).
func (s *AdminQueries) Transactions(ctx context.Context, q TxQuery) ([]domain.TxListItem, string, error) {
	from, to, err := ParseWindow(q.Window, s.now())
	if err != nil {
		return nil, "", err
	}
	limit, err := ParseLimit(q.Limit)
	if err != nil {
		return nil, "", err
	}
	beforeTime, beforeID, err := ParseTxCursor(q.Cursor)
	if err != nil {
		return nil, "", err
	}
	status := strings.ToUpper(strings.TrimSpace(q.Status))
	if status != "" && !knownStatuses[status] {
		return nil, "", fmt.Errorf("%w: unknown status %s", domain.ErrValidation, status)
	}
	f := domain.TxFilter{
		From:       from,
		To:         to,
		Channel:    strings.ToUpper(strings.TrimSpace(q.Channel)),
		Status:     status,
		Limit:      limit,
		BeforeTime: beforeTime,
		BeforeID:   beforeID,
	}
	items, err := s.store.ListTransactions(ctx, f)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(items) == limit {
		last := items[len(items)-1]
		next = FormatTxCursor(last.CreatedAt, last.ID)
	}
	return items, next, nil
}

// ExchangeQuery is the parsed request for the request log.
type ExchangeQuery struct {
	Window    string
	MinStatus string
	Limit     string
	Before    string
}

// Exchanges returns one page of logged requests and the id to pass as `before` for the next page (0 when done).
func (s *AdminQueries) Exchanges(ctx context.Context, q ExchangeQuery) ([]domain.ExchangeListItem, int64, error) {
	from, to, err := ParseWindow(q.Window, s.now())
	if err != nil {
		return nil, 0, err
	}
	limit, err := ParseLimit(q.Limit)
	if err != nil {
		return nil, 0, err
	}
	minStatus := 0
	if q.MinStatus != "" {
		minStatus, err = strconv.Atoi(q.MinStatus)
		if err != nil || minStatus < 0 || minStatus > 599 {
			return nil, 0, fmt.Errorf("%w: min_status must be 0-599", domain.ErrValidation)
		}
	}
	var before int64
	if q.Before != "" {
		before, err = strconv.ParseInt(q.Before, 10, 64)
		if err != nil || before < 1 {
			return nil, 0, fmt.Errorf("%w: invalid before", domain.ErrValidation)
		}
	}
	items, err := s.store.ListExchanges(ctx, domain.ExchangeFilter{
		From: from, To: to, MinStatus: minStatus, Limit: limit, BeforeID: before,
	})
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if len(items) == limit {
		next = items[len(items)-1].ID
	}
	return items, next, nil
}

// Exchange returns one logged request with its bodies.
func (s *AdminQueries) Exchange(ctx context.Context, rawID string) (domain.ExchangeDetail, error) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id < 1 {
		return domain.ExchangeDetail{}, fmt.Errorf("%w: invalid log id", domain.ErrValidation)
	}
	return s.store.GetExchange(ctx, id)
}
