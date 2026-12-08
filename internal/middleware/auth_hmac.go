package middleware

import (
	"math"
	"strconv"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
	"payment-aggregator/internal/security"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
)

type AuthConfig struct {
	PaymentRepo  *postgres.PaymentRepository
	Redis        *redis.Client
	AESMasterKey []byte
	MaxSkewSec   int64
}

func AuthHMAC(cfg AuthConfig) fiber.Handler {
	return func(c *fiber.Ctx) error {
		apiKey := c.Get("X-API-Key")
		tsStr := c.Get("X-Timestamp")
		nonce := c.Get("X-Nonce")
		sig := c.Get("X-Signature")

		if apiKey == "" || tsStr == "" || nonce == "" || sig == "" {
			return WriteError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "missing authentication headers")
		}

		ts, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			return WriteError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "invalid X-Timestamp")
		}
		if math.Abs(float64(time.Now().Unix()-ts)) > float64(cfg.MaxSkewSec) {
			return WriteError(c, fiber.StatusUnauthorized, "TIMESTAMP_EXPIRED", "timestamp outside allowed skew")
		}

		merchant, err := cfg.PaymentRepo.GetMerchantByAPIKey(c.Context(), apiKey)
		if err != nil {
			return WriteError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "invalid API key")
		}

		secret, err := security.DecryptAES256GCM(cfg.AESMasterKey, merchant.HMACSecretEnc)
		if err != nil {
			return WriteError(c, fiber.StatusInternalServerError, "INTERNAL_ERROR", "failed to verify credentials")
		}

		bodyHash := security.SHA256Hex(c.Body())
		var sb strings.Builder
		sb.WriteString(c.Method())
		sb.WriteByte(':')
		sb.WriteString(c.Path())
		sb.WriteByte(':')
		sb.WriteString(tsStr)
		sb.WriteByte(':')
		sb.WriteString(nonce)
		sb.WriteByte(':')
		sb.WriteString(bodyHash)

		if !security.VerifyHMACSHA256Hex(secret, []byte(sb.String()), sig) {
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_SIGNATURE", "HMAC signature verification failed")
		}

		if cfg.Redis != nil {
			nonceKey := "nonce:" + merchant.ID + ":" + nonce
			ok, err := cfg.Redis.SetNX(c.Context(), nonceKey, "1", time.Duration(cfg.MaxSkewSec)*time.Second).Result()
			if err == nil && !ok {
				return WriteError(c, fiber.StatusConflict, "REPLAY_DETECTED", "nonce already used")
			}
		}

		c.Locals(LocalAuthContext, domain.AuthContext{
			MerchantID: merchant.ID,
			Role:       domain.RoleMerchantDev,
			ClientIP:   c.IP(),
		})
		return c.Next()
	}
}
