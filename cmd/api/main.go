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
	"payment-aggregator/internal/channel"
	"payment-aggregator/internal/config"
	"payment-aggregator/internal/dashauth"
	"payment-aggregator/internal/handler"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/observability"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/security"
	"payment-aggregator/internal/router"
	"payment-aggregator/internal/service"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v2"
	"github.com/nats-io/nats.go"
	"github.com/redis/go-redis/v9"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}

	log := observability.NewLogger("payment-aggregator-api", cfg.AppEnv)
	observability.StartPprofServer(cfg.PprofAddr, log)
	metrics := observability.NewMetrics(nil)

	// Validate vendors before touching any infrastructure: a bad vendor section
	// should fail in milliseconds, not after a database connection attempt.
	registry, err := vendor.LoadRegistry(metrics, vendor.Settings{
		Enabled:  cfg.EnabledVendors,
		Default:  cfg.DefaultVendor,
		Sections: cfg.VendorSections,
		Runtime: vendor.Runtime{
			Process:      vendor.ProcessAPI,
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

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
	})
	defer func() { _ = rdb.Close() }()

	nc, err := nats.Connect(cfg.NATSURL)
	if err != nil {
		log.Warn().Err(err).Msg("nats connection unavailable at startup")
	} else {
		defer nc.Close()
	}

	paymentRepo := postgres.NewPaymentRepository(pools.Primary, pools.Replica)
	idemRepo := postgres.NewIdempotencyRepository(pools.Primary)
	reportRepo := postgres.NewReportRepository(pools.Replica)
	exchangeRec := middleware.NewExchangeRecorder(postgres.NewExchangeRepository(pools.Primary), log)

	// Channel routing: a vendor is skipped after 3 failures in a row for 30s.
	// Channel config is re-read at most every 5s, or at once after an admin change.
	channelHealth := channel.NewHealth(3, 30*time.Second, nil)
	channelStore := postgres.NewChannelRepository(pools.Primary)
	channelRouter := channel.NewRouter(channelStore, registry, channelHealth, metrics, 5*time.Second)
	channelAdmin := channel.NewAdmin(channelStore, registry, channelRouter)

	paymentSvc := service.NewPaymentService(paymentRepo, registry, channelRouter).WithAllowHTTPCallback(cfg.AppEnv == "development")

	// Merchant callbacks: manual Notify from the dashboard. The worker sends automatic ones.
	callbackRepo := postgres.NewMerchantCallbackRepository(pools.Primary)
	callbackSender := service.NewCallbackSender(security.NewSSRFSafeClientNoRedirect(cfg.CallbackTimeout, cfg.AppEnv == "development"), cfg.AESMasterKey)
	callbackNotifier := service.NewCallbackNotifier(callbackRepo, callbackSender, cfg.CallbackLease)
	webhookSvc := service.NewWebhookService(paymentRepo, registry)
	reportSvc := service.NewReportService(reportRepo)

	// Keep the vendors table in step with the configured vendors before serving:
	// transactions and channel routes reference it by foreign key.
	if err := postgres.NewVendorRepository(pools.Primary).SyncVendors(ctx, registry.Codes()); err != nil {
		log.Fatal().Err(err).Msg("failed to sync vendors table")
	}

	// Every vendor call attempt and every vendor callback is logged in that vendor's own
	// schema (for example vendor_xendit.logs_transaction, vendor_xendit.logs_callback). Each schema is created here.
	vendorLogs := postgres.NewVendorCallLogRepository(pools.Primary)
	for _, code := range registry.Codes() {
		if err := vendorLogs.EnsureSchema(ctx, code); err != nil {
			log.Fatal().Err(err).Str("vendor", code).Msg("failed to prepare vendor log schema")
		}
	}
	registry.SetCallLogger(vendorLogs)

	// Broker and outbox gauges for the dashboard, sampled every 10s.
	if nc != nil {
		if js, err := nc.JetStream(); err == nil {
			sampler := natsbroker.NewSampler(nc, js, []string{"PAYMENTS"}, postgres.NewOutboxRepository(pools.Primary), metrics)
			go sampler.Run(ctx, 10*time.Second)
		} else {
			log.Warn().Err(err).Msg("jetstream context unavailable; broker metrics disabled")
		}
	}

	healthH := handler.NewHealthHandler(pools.Primary, rdb, nc)

	app := fiber.New(fiber.Config{
		JSONEncoder:           sonic.Marshal,
		JSONDecoder:           sonic.Unmarshal,
		DisableStartupMessage: true,
		ReadTimeout:           cfg.VendorHTTPTimeout * 2,
		WriteTimeout:          cfg.VendorHTTPTimeout * 2,
	})

	dashboardAuth, err := dashauth.New(cfg.DashboardUsername, cfg.DashboardPassword, cfg.DashboardSessionTTL)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to set up dashboard login")
	}

	router.Register(app, router.Dependencies{
		DashboardAuth:      dashboardAuth,
		Logger:             log,
		Metrics:            metrics,
		PaymentRepo:        paymentRepo,
		IdempotencyRepo:    idemRepo,
		Redis:              rdb,
		AESMasterKey:       cfg.AESMasterKey,
		HMACTimestampSkew:  cfg.HMACTimestampSkew,
		IdempotencyTTL:     cfg.IdempotencyTTL,
		InternalAllowCIDRs: cfg.InternalAllowCIDRs,
		HealthHandler:      healthH,
		PaymentHandler:     handler.NewPaymentHandler(paymentSvc),
		ReportHandler:      handler.NewReportHandler(reportSvc),
		WebhookHandler:     handler.NewWebhookHandler(webhookSvc, vendorLogs, log),
		Registry:           registry,
		Exchange:           exchangeRec,
		AdminHandler:       handler.NewAdminHandler(registry),
		ChannelHandler:     handler.NewChannelHandler(channelAdmin, registry, channelHealth),
		AdminQueryHandler:  handler.NewAdminQueryHandler(service.NewAdminQueries(postgres.NewAdminQueryRepository(pools.Replica))),
		AdminCallbackHandler: handler.NewAdminCallbackHandler(callbackNotifier),
	})

	go func() {
		log.Info().Str("addr", cfg.HTTPAddr).Msg("starting HTTP server")
		if err := app.Listen(cfg.HTTPAddr); err != nil {
			log.Fatal().Err(err).Msg("http server failed")
		}
	}()

	<-ctx.Done()
	log.Info().Msg("shutdown signal received, draining connections")
	healthH.MarkShuttingDown()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("graceful shutdown error")
	}
	// Only after the server stopped: no handler can record into the queue anymore.
	exchangeRec.Close()
	log.Info().Msg("api stopped cleanly")
}
