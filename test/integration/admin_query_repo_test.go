//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestAdminQueryRepository seeds transactions and logged exchanges for a test
// channel, then checks summary, keyset paging, log filters and log detail.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestAdminQueryRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	const channel = "ITEST_ADMINQ"
	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM transaction.inbound WHERE payment_channel = $1`, channel)
		_, _ = pool.Exec(ctx, `DELETE FROM http_exchanges WHERE merchant_id = 'itest-adminq'`)
	}
	cleanup()
	t.Cleanup(cleanup)

	statuses := []string{"SUCCESS", "PENDING", "FAILED"}
	for i, st := range statuses {
		_, err := pool.Exec(ctx, `
			INSERT INTO transaction.inbound (id, merchant_id, order_id, idempotency_key, vendor_code, payment_channel,
			                          amount, fee_amount, status, created_at, updated_at)
			VALUES ($1, 'itest-adminq', $2, $3, 'XENDIT', $4, $5, $6, $7, NOW() - make_interval(secs => $8), NOW())`,
			uuid.New(), "order-"+st, uuid.NewString(), channel, int64(100000*(i+1)), int64(2000), st, float64(i))
		if err != nil {
			t.Fatalf("seed transaction: %v", err)
		}
	}
	for i := 0; i < 3; i++ {
		_, err := pool.Exec(ctx, `
			INSERT INTO http_exchanges (request_id, correlation_id, merchant_id, method, path, status_code,
			                            latency_ms, request_body, response_body)
			VALUES ($1, $1, 'itest-adminq', 'POST', '/v1/payments', $2, 12.5, $3::bytea, $4::bytea)`,
			uuid.NewString(), []int{201, 422, 500}[i], []byte(`{"amount":1}`), []byte(`{"ok":false}`))
		if err != nil {
			t.Fatalf("seed exchange: %v", err)
		}
	}

	repo := postgres.NewAdminQueryRepository(pool)
	from := time.Now().Add(-time.Hour)
	to := time.Now().Add(time.Minute)

	sums, err := repo.ChannelSummaries(ctx, from, to)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	var found *domain.ChannelSummary
	for i := range sums {
		if sums[i].Channel == channel {
			found = &sums[i]
		}
	}
	if found == nil || found.Total != 3 || found.Success != 1 || found.Pending != 1 || found.Failed != 1 {
		t.Fatalf("summary row wrong: %+v", found)
	}
	if found.GMVSuccess != 100000 || found.FeeSuccess != 2000 {
		t.Fatalf("money in summary wrong: %+v", found)
	}

	all, err := repo.ListTransactions(ctx, domain.TxFilter{From: from, To: to, Channel: channel, Limit: 2})
	if err != nil || len(all) != 2 {
		t.Fatalf("first page: %v %d", err, len(all))
	}
	last := all[len(all)-1]
	before := last.CreatedAt
	rest, err := repo.ListTransactions(ctx, domain.TxFilter{From: from, To: to, Channel: channel, Limit: 10, BeforeTime: &before, BeforeID: last.ID})
	if err != nil || len(rest) != 1 {
		t.Fatalf("keyset next page: %v %d", err, len(rest))
	}
	if rest[0].ID == all[0].ID || rest[0].ID == all[1].ID {
		t.Fatal("keyset page must not repeat rows")
	}

	success, err := repo.ListTransactions(ctx, domain.TxFilter{From: from, To: to, Channel: channel, Status: "SUCCESS", Limit: 10})
	if err != nil || len(success) != 1 || success[0].Status != "SUCCESS" {
		t.Fatalf("status filter: %v %+v", err, success)
	}

	logs, err := repo.ListExchanges(ctx, domain.ExchangeFilter{From: from, To: to, MinStatus: 400, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	mine := 0
	for _, l := range logs {
		if l.MerchantID == "itest-adminq" {
			mine++
		}
	}
	if mine != 2 {
		t.Fatalf("min_status 400 must return the 422 and 500 rows, got %d", mine)
	}

	detail, err := repo.GetExchange(ctx, logs[0].ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.RequestBody != `{"amount":1}` || detail.ResponseBody == "" {
		t.Fatalf("bodies not returned: %+v", detail)
	}
	if _, err := repo.GetExchange(ctx, -1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing exchange: want ErrNotFound, got %v", err)
	}
}
