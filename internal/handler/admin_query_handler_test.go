package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
)

type memQueryStore struct{}

func (memQueryStore) ChannelSummaries(context.Context, time.Time, time.Time) ([]domain.ChannelSummary, error) {
	return []domain.ChannelSummary{{Channel: "QRIS", Total: 4, Success: 3, GMVSuccess: 300000, FeeSuccess: 2100}}, nil
}
func (memQueryStore) ListTransactions(_ context.Context, f domain.TxFilter) ([]domain.TxListItem, error) {
	return []domain.TxListItem{{ID: "t1", Channel: f.Channel, Status: "SUCCESS", Amount: 100000}}, nil
}
func (memQueryStore) ListOutbounds(_ context.Context, f domain.OutboundFilter) ([]domain.OutboundListItem, error) {
	return []domain.OutboundListItem{{ID: "o1", Type: "SETTLEMENT", VendorCode: f.Vendor, Status: "PENDING"}}, nil
}
func (memQueryStore) ListExchanges(context.Context, domain.ExchangeFilter) ([]domain.ExchangeListItem, error) {
	return []domain.ExchangeListItem{{ID: 5, Method: "POST", Path: "/v1/payments", StatusCode: 201}}, nil
}
func (memQueryStore) GetExchange(_ context.Context, id int64) (domain.ExchangeDetail, error) {
	if id != 5 {
		return domain.ExchangeDetail{}, domain.ErrNotFound
	}
	return domain.ExchangeDetail{
		ExchangeListItem: domain.ExchangeListItem{ID: 5, StatusCode: 201},
		RequestBody:      `{"amount":100000}`,
		ResponseBody:     `{"status":"PENDING"}`,
	}, nil
}

func newQueryApp() *fiber.App {
	app := fiber.New()
	h := NewAdminQueryHandler(service.NewAdminQueries(memQueryStore{}))
	app.Get("/summary", h.Summary)
	app.Get("/transactions", h.Transactions)
	app.Get("/logs", h.Logs)
	app.Get("/logs/:id", h.LogDetail)
	return app
}

func call(t *testing.T, app *fiber.App, path string) (int, map[string]any) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	return resp.StatusCode, body
}

func TestAdminQueryHandler_Summary(t *testing.T) {
	status, body := call(t, newQueryApp(), "/summary?window=7d")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	totals := body["totals"].(map[string]any)
	if totals["total"].(float64) != 4 || totals["gmv_success"].(float64) != 300000 {
		t.Fatalf("totals: %v", totals)
	}
	channels := body["channels"].([]any)
	if channels[0].(map[string]any)["channel"] != "QRIS" {
		t.Fatalf("channels: %v", channels)
	}
}

func TestAdminQueryHandler_TransactionsPassesChannelFilter(t *testing.T) {
	status, body := call(t, newQueryApp(), "/transactions?channel=qris&limit=20")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	data := body["data"].([]any)
	if len(data) != 1 || data[0].(map[string]any)["channel"] != "QRIS" {
		t.Fatalf("channel filter not applied: %v", data)
	}
	if _, ok := body["next_cursor"]; !ok {
		t.Fatal("response must always carry next_cursor")
	}
}

func TestAdminQueryHandler_BadInputIsBadRequest(t *testing.T) {
	app := newQueryApp()
	for _, p := range []string{"/summary?window=5y", "/transactions?status=NOPE", "/logs?min_status=999"} {
		if status, _ := call(t, app, p); status != 400 {
			t.Errorf("%s: want 400, got %d", p, status)
		}
	}
}

func TestAdminQueryHandler_LogsAndDetail(t *testing.T) {
	app := newQueryApp()
	status, body := call(t, app, "/logs?min_status=400")
	if status != 200 || len(body["data"].([]any)) != 1 {
		t.Fatalf("logs: %d %v", status, body)
	}
	status, body = call(t, app, "/logs/5")
	if status != 200 || body["request_body"] != `{"amount":100000}` {
		t.Fatalf("detail: %d %v", status, body)
	}
	if status, _ = call(t, app, "/logs/99"); status != 404 {
		t.Fatalf("missing log: want 404, got %d", status)
	}
}
