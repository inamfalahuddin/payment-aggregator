package router

import (
	"net/netip"
	"time"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/dashauth"
	"payment-aggregator/internal/docs"
	"payment-aggregator/internal/handler"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/observability"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/web"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"
)

type Dependencies struct {
	Logger             zerolog.Logger
	Metrics            *observability.Metrics
	PaymentRepo        *postgres.PaymentRepository
	IdempotencyRepo    *postgres.IdempotencyRepository
	Redis              *redis.Client
	AESMasterKey       []byte
	HMACTimestampSkew  int64
	IdempotencyTTL     time.Duration
	InternalAllowCIDRs []netip.Prefix

	Registry *vendor.Registry

	// Exchange stores every request and response; nil disables recording.
	Exchange *middleware.ExchangeRecorder

	HealthHandler  *handler.HealthHandler
	PaymentHandler *handler.PaymentHandler
	ReportHandler  *handler.ReportHandler
	WebhookHandler *handler.WebhookHandler
	AdminHandler   *handler.AdminHandler
	ChannelHandler *handler.ChannelHandler

	AdminQueryHandler *handler.AdminQueryHandler
	// AdminCallbackHandler serves manual Notify and callback history.
	AdminCallbackHandler *handler.AdminCallbackHandler

	// DashboardAuth guards the monitoring dashboard. It must be set.
	DashboardAuth *dashauth.Auth
}

func Register(app *fiber.App, deps Dependencies) {
	// 0. Monitoring dashboard: static files embedded in the binary, behind a login.
	// Registered before the global middleware so page loads are not logged or recorded.
	app.Get("/dashboard/login", web.Page("login.html"))
	app.Post("/dashboard/login", deps.DashboardAuth.Login)
	app.Post("/dashboard/logout", deps.DashboardAuth.Logout)
	app.Get("/dashboard", deps.DashboardAuth.Guard(web.Handler("/dashboard")))
	app.Get("/dashboard/*", deps.DashboardAuth.Guard(web.Handler("/dashboard")))

	// 1. Global Observability & Panic Recovery
	app.Use(recover.New())
	app.Use(middleware.RequestID())
	app.Use(middleware.Exchange(deps.Exchange))
	app.Use(middleware.Logger(deps.Logger))
	app.Use(middleware.Metrics(deps.Metrics))

	// 2. Operational Probes, Metrics & Interactive Swagger Docs
	app.Get("/healthz", deps.HealthHandler.Liveness)
	app.Get("/readyz", deps.HealthHandler.Readiness)
	app.Get("/metrics", adaptor.HTTPHandler(promhttp.Handler()))
	app.Get("/docs", docs.SwaggerUIHandler())
	app.Get("/docs/openapi.yaml", docs.OpenAPISpecHandler())

	// 3. Public Merchant API v1
	v1 := app.Group("/v1")
	registerPaymentRoutes(v1.Group("/payments"), deps)
	registerReportRoutes(v1.Group("/reports"), deps)

	// 4. Vendor endpoints: every enabled provider mounts its own routes under
	// /v1/<vendor>/ (e.g. /v1/xendit/webhook). Webhooks verify the vendor's own
	// signature, not the merchant HMAC.
	deps.Registry.MountRoutes(v1, vendor.RouteDeps{Webhook: deps.WebhookHandler.ReceiveFor})

	// 5. Internal Ops / Circuit Breaker Control (/v1/:vendor/circuit with RBAC + Internal CIDR allowlist)
	registerAdminRoutes(v1, deps)
}
