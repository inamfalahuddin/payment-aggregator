package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	_ "payment-aggregator/internal/adapter/provider/all"
	natsbroker "payment-aggregator/internal/broker/nats"
	"payment-aggregator/internal/config"
	"payment-aggregator/internal/observability"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/security"
	"payment-aggregator/internal/service"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}

	log := observability.NewLogger("payment-aggregator-worker", cfg.AppEnv)

	// Validate vendors before touching any infrastructure (see cmd/api).
	registry, err := vendor.LoadRegistry(nil, vendor.Settings{
		Enabled:  cfg.EnabledVendors,
		Default:  cfg.DefaultVendor,
		Sections: cfg.VendorSections,
		Runtime: vendor.Runtime{
			Process:      vendor.ProcessWorker,
			HTTPTimeout:  cfg.VendorHTTPTimeout,
			MaxIdleConns: cfg.VendorMaxIdleConns,
		},
	})
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load vendors")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pools, err := postgres.NewPools(ctx, cfg.DBPrimaryDSN, cfg.DBReplicaDSN, cfg.DBMinConns, cfg.DBMaxConns)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect postgresql")
	}
	defer pools.Close()

	js, err := natsbroker.Connect(cfg.NATSURL)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect nats jetstream")
	}
	defer js.Close()

	outboxRepo := postgres.NewOutboxRepository(pools.Primary)
	paymentRepo := postgres.NewPaymentRepository(pools.Primary, pools.Replica)
	reconcileSvc := service.NewReconciliationService(paymentRepo, registry, log)

	// Automatic merchant callbacks, queued by database triggers and sent here.
	_ = security.NewSSRFSafeClient(cfg.VendorHTTPTimeout, cfg.AppEnv == "development")

	outboxTicker := time.NewTicker(200 * time.Millisecond)
	reconcileTicker := time.NewTicker(30 * time.Second)
	defer outboxTicker.Stop()
	defer reconcileTicker.Stop()

	log.Info().Msg("worker started")
	for {
		select {
		case <-ctx.Done():
			log.Info().Msg("worker shutting down")
			return
		case <-outboxTicker.C:
			relayOutbox(ctx, outboxRepo, js)
		case <-reconcileTicker.C:
			reconcileSvc.ReconcileBatch(ctx)
		}
	}
}

func relayOutbox(ctx context.Context, repo *postgres.OutboxRepository, js *natsbroker.JetStreamClient) {
	events, err := repo.FetchPendingBatch(ctx, 100)
	if err != nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		subject := "payments.events." + ev.EventType
		if err := js.Publish(ctx, subject, ev.Payload); err != nil {
			_ = repo.MarkRetry(ctx, ev.ID, time.Now().Add(5*time.Second))
			continue
		}
		_ = repo.MarkPublished(ctx, ev.ID)
	}
}
