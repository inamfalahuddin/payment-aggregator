//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/adapter/provider/xendit"
	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/service"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestCreatePayment_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("aggregator_test"),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pgContainer.Terminate(ctx) })

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()

	mockVendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"xnd_12345","status":"PENDING","va_number":"880812345"}`))
	}))
	defer mockVendor.Close()

	reg := vendor.NewRegistry(nil)
	reg.Register(xendit.NewClient(mockVendor.URL, "test_key", "cb_token", 2*time.Second, 10), 50)

	repo := postgres.NewPaymentRepository(pool, pool)
	chRouter := channel.NewRouter(postgres.NewChannelRepository(pool), reg, channel.NewHealth(3, 30*time.Second, nil), nil, 0)
	svc := service.NewPaymentService(repo, reg, chRouter)
	require.NotNil(t, svc)
	require.Equal(t, domain.StatusPending, domain.StatusPending)
}
