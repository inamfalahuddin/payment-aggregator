package middleware

import (
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/security"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
)

type cachedIdemResponse struct {
	RequestHash string `json:"request_hash"`
	StatusCode  int    `json:"status_code"`
	Body        []byte `json:"body"`
}

func Idempotency(rdb *redis.Client, pgRepo *postgres.IdempotencyRepository, ttl time.Duration) fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := c.Get("Idempotency-Key")
		if key == "" || len(key) > 128 {
			return WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "Idempotency-Key header is required (max 128 chars)")
		}
		authCtx, _ := c.Locals(LocalAuthContext).(domain.AuthContext)
		merchantID := authCtx.MerchantID
		reqHash := security.SHA256Hex(c.Body())
		redisKey := "idem:" + merchantID + ":" + key

		if rdb != nil {
			locked, err := rdb.SetNX(c.Context(), redisKey, "IN_PROGRESS:"+reqHash, 30*time.Second).Result()
			if err == nil && !locked {
				existing, err := rdb.Get(c.Context(), redisKey).Result()
				if err == nil {
					if strings.HasPrefix(existing, "IN_PROGRESS:") {
						storedHash := strings.TrimPrefix(existing, "IN_PROGRESS:")
						if storedHash != reqHash {
							return WriteError(c, fiber.StatusUnprocessableEntity, "IDEMPOTENCY_CONFLICT", "idempotency key reused with different payload")
						}
						return WriteError(c, fiber.StatusConflict, "IDEMPOTENCY_IN_PROGRESS", "request with same idempotency key is in progress")
					}
					var cached cachedIdemResponse
					if err := sonic.Unmarshal([]byte(existing), &cached); err == nil {
						if cached.RequestHash != reqHash {
							return WriteError(c, fiber.StatusUnprocessableEntity, "IDEMPOTENCY_CONFLICT", "idempotency key reused with different payload")
						}
						c.Set("Content-Type", "application/json")
						return c.Status(cached.StatusCode).Send(cached.Body)
					}
				}
			}
		}

		if pgRepo != nil {
			if rec, err := pgRepo.Get(c.Context(), merchantID, key); err == nil && rec != nil {
				if rec.RequestHash != reqHash {
					return WriteError(c, fiber.StatusUnprocessableEntity, "IDEMPOTENCY_CONFLICT", "idempotency key reused with different payload")
				}
				c.Set("Content-Type", "application/json")
				return c.Status(rec.StatusCode).Send(rec.ResponseBody)
			}
		}

		if err := c.Next(); err != nil {
			if rdb != nil {
				_ = rdb.Del(c.Context(), redisKey).Err()
			}
			return err
		}

		status := c.Response().StatusCode()
		respBody := append([]byte(nil), c.Response().Body()...)
		if status >= 200 && status < 500 {
			if rdb != nil {
				payload, _ := sonic.Marshal(cachedIdemResponse{
					RequestHash: reqHash,
					StatusCode:  status,
					Body:        respBody,
				})
				_ = rdb.Set(c.Context(), redisKey, payload, ttl).Err()
			}
			if pgRepo != nil {
				_ = pgRepo.Save(c.Context(), postgres.IdempotencyRecord{
					MerchantID:     merchantID,
					IdempotencyKey: key,
					RequestHash:    reqHash,
					StatusCode:     status,
					ResponseBody:   respBody,
				})
			}
		} else if rdb != nil {
			_ = rdb.Del(c.Context(), redisKey).Err()
		}
		return nil
	}
}
