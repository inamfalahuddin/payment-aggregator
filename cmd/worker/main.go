package main

import (
	"context"
	"os"
	"os/signal"
	"sync"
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

	refundSvc := service.NewRefundService(paymentRepo, registry, log)

	// Automatic merchant callbacks, queued by database triggers and sent here.
	callbackClient := security.NewSSRFSafeClientNoRedirect(cfg.CallbackTimeout, cfg.AppEnv == "development")
	callbacks := service.NewCallbackDispatcher(postgres.NewMerchantCallbackRepository(pools.Primary),
		service.NewCallbackSender(callbackClient, cfg.AESMasterKey), cfg.CallbackBatchSize, cfg.CallbackLease, log)

	// Each job has its own loop, so a slow vendor or merchant does not hold up the others.
	log.Info().Msg("worker started")
	var wg sync.WaitGroup
	for _, job := range []struct {
		every time.Duration
		run   func()
	}{
		{200 * time.Millisecond, func() { relayOutbox(ctx, outboxRepo, js) }},
		{service.ReconcileInterval, func() { reconcileSvc.Reconcile(ctx) }},
		{30 * time.Second, func() { refundSvc.ResumeUnknown(ctx) }},
		{cfg.CallbackPollInterval, func() {
			if _, err := callbacks.DispatchBatch(ctx); err != nil && ctx.Err() == nil {
				log.Error().Err(err).Msg("merchant callback dispatch failed")
			}
		}},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(job.every)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					job.run()
				}
			}
		}()
	}
	wg.Wait()
	log.Info().Msg("worker stopped")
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
