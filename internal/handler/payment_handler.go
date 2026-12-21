package handler

import (
	"fmt"
	"strconv"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/middleware"
	"payment-aggregator/internal/service"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type PaymentHandler struct {
	svc *service.PaymentService
}

func NewPaymentHandler(svc *service.PaymentService) *PaymentHandler {
	return &PaymentHandler{svc: svc}
}

type createPaymentRequest struct {
	OrderID         string `json:"order_id"`
	Amount          int64  `json:"amount"`
	Currency        string `json:"currency"`
	Channel         string `json:"channel"`
	PreferredVendor string `json:"preferred_vendor"`
	CallbackURL     string `json:"callback_url"`
	Customer        struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"customer"`
}

type refundPaymentRequest struct {
	Amount int64  `json:"amount"`
	Reason string `json:"reason"`
}

func (h *PaymentHandler) Create(c *fiber.Ctx) error {
	var req createPaymentRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON payload")
	}
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	txData, err := h.svc.CreatePayment(c.Context(), service.CreatePaymentInput{
		MerchantID:      authCtx.MerchantID,
		OrderID:         req.OrderID,
		IdempotencyKey:  c.Get("Idempotency-Key"),
		Amount:          req.Amount,
		Currency:        req.Currency,
		Channel:         req.Channel,
		PreferredVendor: req.PreferredVendor,
		CustomerName:    req.Customer.Name,
		CustomerEmail:   req.Customer.Email,
		CallbackURL:     req.CallbackURL,
	})
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusAccepted).JSON(txData)
}

func (h *PaymentHandler) List(c *fiber.Ctx) error {
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	items, nextCursor, err := h.svc.ListPayments(
		c.Context(),
		authCtx.MerchantID,
		c.Query("status"),
		c.Query("cursor"),
		limit,
	)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"data":        items,
		"next_cursor": nextCursor,
	})
}

func (h *PaymentHandler) GetByID(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid payment id")
	}
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	txData, err := h.svc.GetPayment(c.Context(), authCtx.MerchantID, id)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}

// Sync POST /payments/:id/sync: tanya status ke vendor sekarang, lalu kembalikan
// pembayaran terbaru. Aman diulang; tidak memerlukan Idempotency-Key.
func (h *PaymentHandler) Sync(c *fiber.Ctx) error {
	id, err := parsePaymentID(c)
	if err != nil {
		return handleDomainError(c, err)
	}
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	txData, err := h.svc.SyncPayment(c.Context(), authCtx.MerchantID, id)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}

// parsePaymentID reads the :id path parameter. A bad id is a validation error (400).
func parsePaymentID(c *fiber.Ctx) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: invalid payment id", domain.ErrValidation)
	}
	return id, nil
}

func (h *PaymentHandler) Cancel(c *fiber.Ctx) error {
	id, err := parsePaymentID(c)
	if err != nil {
		return handleDomainError(c, err)
	}
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	txData, err := h.svc.CancelPayment(c.Context(), authCtx.MerchantID, id)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}

func (h *PaymentHandler) Refund(c *fiber.Ctx) error {
	id, err := parsePaymentID(c)
	if err != nil {
		return handleDomainError(c, err)
	}
	var req refundPaymentRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON payload")
	}
	authCtx, _ := c.Locals(middleware.LocalAuthContext).(domain.AuthContext)
	txData, err := h.svc.RefundPayment(c.Context(), authCtx.MerchantID, id, req.Amount, req.Reason)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}

// AdminCancel handles POST /v1/admin/transactions/:id/cancel. It is mounted in the admin
// group, so the internal IP and ADMIN role checks apply. No merchant HMAC is involved.
func (h *PaymentHandler) AdminCancel(c *fiber.Ctx) error {
	id, err := parsePaymentID(c)
	if err != nil {
		return handleDomainError(c, err)
	}
	txData, err := h.svc.AdminCancelPayment(c.Context(), id)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}

// AdminRefund handles POST /v1/admin/transactions/:id/refund. Same guards as AdminCancel.
func (h *PaymentHandler) AdminRefund(c *fiber.Ctx) error {
	id, err := parsePaymentID(c)
	if err != nil {
		return handleDomainError(c, err)
	}
	var req refundPaymentRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON payload")
	}
	txData, err := h.svc.AdminRefundPayment(c.Context(), id, req.Amount, req.Reason)
	if err != nil {
		return handleDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(txData)
}
