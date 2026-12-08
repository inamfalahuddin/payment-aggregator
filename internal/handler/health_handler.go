package handler

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/redis/go-redis/v9"
)

type HealthHandler struct {
	shuttingDown atomic.Bool
	primaryDB    *pgxpool.Pool
	redis        *redis.Client
	natsConn     *nats.Conn
}

func NewHealthHandler(primaryDB *pgxpool.Pool, rdb *redis.Client, nc *nats.Conn) *HealthHandler {
	return &HealthHandler{
		primaryDB: primaryDB,
		redis:     rdb,
		natsConn:  nc,
	}
}

func (h *HealthHandler) MarkShuttingDown() {
	h.shuttingDown.Store(true)
}

func (h *HealthHandler) Liveness(c *fiber.Ctx) error {
	if h.shuttingDown.Load() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "shutting_down"})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "ok"})
}

func (h *HealthHandler) Readiness(c *fiber.Ctx) error {
	if h.shuttingDown.Load() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "shutting_down"})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	defer cancel()

	if h.primaryDB != nil {
		if err := h.primaryDB.Ping(ctx); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "db_unavailable"})
		}
	}
	if h.redis != nil {
		if err := h.redis.Ping(ctx).Err(); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "redis_unavailable"})
		}
	}
	if h.natsConn != nil && !h.natsConn.IsConnected() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "nats_unavailable"})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "ready"})
}
