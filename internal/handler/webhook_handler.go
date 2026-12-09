package handler

import (
	"context"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/service"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
)

// callbackLogTimeout bounds the write to the vendor's logs_callback table. A slow
// log write must not hold the vendor's callback open.
const callbackLogTimeout = 2 * time.Second

type WebhookHandler struct {
	svc       *service.WebhookService
	callbacks domain.VendorCallbackLogger
	log       zerolog.Logger
}

func NewWebhookHandler(svc *service.WebhookService, callbacks domain.VendorCallbackLogger, log zerolog.Logger) *WebhookHandler {
	return &WebhookHandler{svc: svc, callbacks: callbacks, log: log}
}

// ReceiveFor returns the callback handler for one vendor. Each vendor module
// mounts it on its own path (see provider/<name>/http.go); the vendor code is
// fixed by the module, not read from the URL.
//
// Every callback is written to the vendor's logs_callback table, accepted or
// rejected, after the response has been built, so the log holds exactly what
// the vendor received.
func (h *WebhookHandler) ReceiveFor(vendorCode string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		headers := make(map[string]string)
		c.Request().Header.VisitAll(func(k, v []byte) {
			headers[string(k)] = string(v)
		})
		body := append([]byte(nil), c.Body()...)

		event, err := h.svc.HandleVendorWebhook(c.Context(), vendorCode, headers, body)

		var respErr error
		if err != nil {
			respErr = handleDomainError(c, err)
		} else {
			respErr = c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "accepted"})
		}
		h.recordCallback(vendorCode, c, body, event, err)
		return respErr
	}
}

// recordCallback writes one callback to logs_callback. A failure is logged and
// otherwise ignored: the vendor has already been answered.
func (h *WebhookHandler) recordCallback(vendorCode string, c *fiber.Ctx, body []byte, event domain.VendorWebhookEvent, cause error) {
	reqHeaders := collectHeaders(c.Request().Header.VisitAll)
	respHeaders := collectHeaders(c.Response().Header.VisitAll)
	method := c.Method()
	url := c.BaseURL() + c.OriginalURL()

	entry := domain.VendorCallbackLog{
		VendorRefID:     event.VendorRefID,
		EventStatus:     string(event.Status),
		Accepted:        cause == nil,
		HTTPStatus:      c.Response().StatusCode(),
		RequestMethod:   method,
		RequestURL:      url,
		RequestHeaders:  reqHeaders,
		RequestBody:     body,
		ResponseHeaders: respHeaders,
		ResponseBody:    append([]byte(nil), c.Response().Body()...),
		CurlCommand:     domain.CurlOneLine(method, url, reqHeaders, body),
		CreatedAt:       time.Now().UTC(),
	}
	if cause != nil {
		_, entry.ErrorCode, entry.ErrorMessage = domainErrorResponse(cause)
	}

	ctx, cancel := context.WithTimeout(context.Background(), callbackLogTimeout)
	defer cancel()
	if err := h.callbacks.LogVendorCallback(ctx, vendorCode, entry); err != nil {
		h.log.Error().Err(err).Str("vendor", vendorCode).Msg("failed to log vendor callback")
	}
}

// collectHeaders copies headers in order, replacing the value of any secret header
// with [REDACTED] so it never reaches the log.
func collectHeaders(visit func(func(key, value []byte))) []domain.HeaderPair {
	out := []domain.HeaderPair{}
	visit(func(k, v []byte) {
		name := string(k)
		value := string(v)
		if domain.IsSecretHeader(name) {
			value = "[REDACTED]"
		}
		out = append(out, domain.HeaderPair{Name: name, Value: value})
	})
	return out
}
