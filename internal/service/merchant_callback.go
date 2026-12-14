package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/security"
)

// maxCallbackResponseBytes caps what is stored from a merchant's response (data-model.md).
const maxCallbackResponseBytes = 2048

// CallbackSender builds, signs and posts one notification to the merchant.
// It never returns or logs the signing secret.
type CallbackSender struct {
	client *http.Client
	aesKey []byte
	now    func() time.Time
}

func NewCallbackSender(client *http.Client, aesKey []byte) *CallbackSender {
	return &CallbackSender{client: client, aesKey: aesKey, now: time.Now}
}

// Send posts cb to target.CallbackURL and returns the attempt record. The caller sets
// AttemptNo and stores it. A non-empty Error means the attempt failed.
func (s *CallbackSender) Send(ctx context.Context, cb domain.MerchantCallback, target *domain.CallbackTarget) domain.CallbackAttempt {
	now := s.now().UTC()
	attempt := domain.CallbackAttempt{
		CallbackID: cb.ID,
		URL:        target.CallbackURL,
		CreatedAt:  now,
	}
	if target.CallbackURL == "" {
		attempt.Error = "NO_CALLBACK_URL"
		return attempt
	}

	secret, err := security.DecryptAES256GCM(s.aesKey, target.SecretEnc)
	if err != nil || len(secret) == 0 {
		// No secret, or it cannot be decrypted. Unsigned callbacks about money are not sent.
		attempt.Error = "NO_SIGNING_SECRET"
		return attempt
	}

	body, err := buildCallbackBody(cb, target, now)
	if err != nil {
		attempt.Error = "BUILD_FAILED"
		return attempt
	}
	attempt.RequestBody = string(body)

	ts := now.Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.CallbackURL, bytes.NewReader(body))
	if err != nil {
		attempt.Error = "INVALID_URL"
		return attempt
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "payment-aggregator-callback/1")
	req.Header.Set("X-Callback-Id", cb.ID)
	req.Header.Set("X-Callback-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Callback-Signature", security.SignCallback(secret, ts, body))

	started := time.Now()
	resp, err := s.client.Do(req)
	attempt.DurationMs = int(time.Since(started).Milliseconds())
	if err != nil {
		attempt.Error = classifyCallbackError(err)
		return attempt
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxCallbackResponseBytes))
	_, _ = io.Copy(io.Discard, resp.Body)
	code := resp.StatusCode
	attempt.HTTPStatus = &code
	attempt.ResponseBody = string(respBody)

	switch {
	case code >= 200 && code < 300:
		// delivered
	case code >= 300 && code < 400:
		attempt.Error = "REDIRECT_NOT_FOLLOWED"
	default:
		attempt.Error = "HTTP_" + strconv.Itoa(code)
	}
	return attempt
}

// classifyCallbackError maps a transport error to a short code stored in last_error.
func classifyCallbackError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "TIMEOUT"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "TIMEOUT"
	}
	if strings.Contains(err.Error(), "blocked") {
		return "BLOCKED_ADDRESS"
	}
	return "CONNECTION_ERROR"
}

// buildCallbackBody returns the JSON body for a notification (contracts/merchant-callback.md).
// Status comes from the event; amounts are read from the transaction at send time.
func buildCallbackBody(cb domain.MerchantCallback, target *domain.CallbackTarget, now time.Time) ([]byte, error) {
	switch target.Direction {
	case domain.CallbackInbound:
		return json.Marshal(domain.CallbackPayload{
			CallbackID: cb.ID,
			Type:       "PAYMENT",
			Trigger:    cb.Trigger,
			EventTime:  now,
			Data: domain.CallbackPaymentData{
				TransactionID:  target.TransactionID,
				OrderID:        target.OrderID,
				Status:         cb.StatusAtEvent,
				Amount:         target.Amount,
				FeeAmount:      target.FeeAmount,
				RefundedAmount: target.RefundedAmount,
				Currency:       target.Currency,
				Channel:        target.Channel,
				PaymentMethod:  target.PaymentMethod,
				PaidAt:         target.PaidAt,
			},
		})
	case domain.CallbackOutbound:
		if target.Type != "SETTLEMENT" && target.Type != "DISBURSE" {
			return nil, fmt.Errorf("unknown outbound type %q", target.Type)
		}
		return json.Marshal(domain.CallbackSettlementPayload{
			CallbackID: cb.ID,
			Type:       target.Type,
			Trigger:    cb.Trigger,
			EventTime:  now,
			Data: domain.CallbackSettlementData{
				TransactionID:       target.TransactionID,
				PeriodDate:          target.PeriodDate.Format("2006-01-02"),
				Status:              cb.StatusAtEvent,
				GrossAmount:         target.GrossAmount,
				FeeAmount:           target.FeeAmount,
				NetAmount:           target.NetAmount,
				Currency:            target.Currency,
				DestinationBankCode: target.DestinationBankCode,
			},
		})
	default:
		return nil, fmt.Errorf("unknown direction %q", target.Direction)
	}
}

// nextAttemptAt returns when the next automatic try is due after attempt number attemptCount
// (1-based) failed. Returns false when no attempts are left.
func nextAttemptAt(attemptCount int, now time.Time) (time.Time, bool) {
	if attemptCount < 1 || attemptCount >= domain.CallbackMaxAutoAttempts {
		return time.Time{}, false
	}
	return now.Add(domain.CallbackRetrySchedule[attemptCount-1]), true
}
