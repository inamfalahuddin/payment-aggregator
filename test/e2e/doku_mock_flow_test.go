//go:build e2e

package e2e_test

// End-to-end test of DOKU_QRIS against the local mock (cmd/mock-doku). It needs no
// DOKU credentials. The stack must run with docker-compose.mock.yml (make up-mock).
// It creates merchants and payments, and moves created_at of its own rows back so the
// worker picks them up at once. Do not point it at a database that matters.
//
// Set E2E_CALLBACK_HOST to this machine's address on the Docker network (its gateway)
// to test merchant notifications too.
//
//	E2E_MOCK_URL=http://localhost:8090 E2E_API_URL=http://localhost:8080 \
//	E2E_DB_DSN='postgres://aggregator:aggregator_secret@localhost:5432/payment_aggregator?sslmode=disable' \
//	go test -tags e2e -v -count=1 ./test/e2e/ -run TestDOKUMock

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"payment-aggregator/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type mockStack struct {
	api, mock             string
	pool                  *pgxpool.Pool
	merchant, key, secret string
	channel               string

	// Set when E2E_CALLBACK_HOST names this machine as the worker container sees it.
	callbackURL string
	mu          sync.Mutex
	callbacks   map[string][]string // transaction id -> statuses received
}

type payment struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	PaymentCode    string `json:"payment_code"`
	PaymentMethod  string `json:"payment_method"`
	VendorRefID    string `json:"vendor_ref_id"`
	RefundedAmount int64  `json:"refunded_amount"`
}

func newMockStack(t *testing.T) *mockStack {
	t.Helper()
	mock := os.Getenv("E2E_MOCK_URL")
	if mock == "" {
		t.Skip("E2E_MOCK_URL is not set")
	}
	aesKey, err := hex.DecodeString(envOr("E2E_AES_MASTER_KEY_HEX", defaultAESKey))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(context.Background(), envOr("E2E_DB_DSN", defaultDSN))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	id := uuid.NewString()[:8]
	s := &mockStack{
		api: envOr("E2E_API_URL", defaultAPIURL), mock: mock, pool: pool,
		merchant: "mrc-mock-" + id, key: "key-mock-" + id, secret: "hmac-mock-" + id,
		channel: "QRIS_MOCK_" + strings.ToUpper(id),
	}
	s.startCallbackReceiver(t)
	resp := doRequest(t, context.Background(), http.MethodPut, s.api+"/v1/admin/channels/"+s.channel, map[string]any{
		"name": "QRIS mock", "enabled": true,
		"vendors": []map[string]any{{"vendor_code": "DOKU_QRIS", "priority": 1, "enabled": true}},
	}, map[string]string{"X-Admin-Role": "ADMIN"})
	requireStatus(t, resp, http.StatusOK)
	enc, err := security.EncryptAES256GCM(aesKey, []byte(s.secret))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO merchants.accounts (id, name, api_key, hmac_secret_enc, status) VALUES ($1,'Merchant mock',$2,$3,'ACTIVE')`, s.merchant, s.key, enc)
	if s.callbackURL != "" {
		mustExec(t, pool, `UPDATE merchants.accounts SET webhook_url=$2, webhook_secret_enc=hmac_secret_enc WHERE id=$1`, s.merchant, s.callbackURL)
	}
	mustExec(t, pool, `INSERT INTO merchants.balances (merchant_id) VALUES ($1)`, s.merchant)
	mustExec(t, pool, `INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code) VALUES ($1,'DOKU_QRIS',$2)`, s.merchant, s.channel)
	return s
}

// startCallbackReceiver plays the merchant's server and records valid notifications.
func (s *mockStack) startCallbackReceiver(t *testing.T) {
	t.Helper()
	host := os.Getenv("E2E_CALLBACK_HOST")
	if host == "" {
		return
	}
	s.callbacks = map[string][]string{}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ts, _ := strconv.ParseInt(r.Header.Get("X-Callback-Timestamp"), 10, 64)
		if r.Header.Get("X-Callback-Signature") != security.SignCallback([]byte(s.secret), ts, body) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var msg struct {
			Data struct {
				TransactionID string `json:"transaction_id"`
				Status        string `json:"status"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &msg)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.callbacks[msg.Data.TransactionID] = append(s.callbacks[msg.Data.TransactionID], msg.Data.Status)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	s.callbackURL = "http://" + ln.Addr().String() + "/callback"
}

func (s *mockStack) received(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.callbacks[id]...)
}

// refundedAtDOKU asks the mock how much it has really paid back.
func (s *mockStack) refundedAtDOKU(t *testing.T, id string) int64 {
	t.Helper()
	r := doRequest(t, context.Background(), "GET", s.mock+"/__mock/qris/"+id, nil, nil)
	var tx struct {
		Refunded int64 `json:"refundedAmount"`
	}
	if err := json.Unmarshal(r.body, &tx); err != nil || r.status != 200 {
		t.Fatalf("mock transaction: %d %s", r.status, r.body)
	}
	return tx.Refunded
}

// call sends one merchant request. An empty idem means a fresh Idempotency-Key.
func (s *mockStack) call(t *testing.T, method, path, idem string, body any) httpResult {
	t.Helper()
	raw := []byte{}
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	if idem == "" {
		idem = uuid.NewString()
	}
	ts, nonce := strconv.FormatInt(time.Now().Unix(), 10), uuid.NewString()
	canonical := strings.Join([]string{method, path, ts, nonce, security.SHA256Hex(raw)}, ":")
	return doRawRequest(t, context.Background(), method, s.api+path, raw, map[string]string{
		"Content-Type": "application/json", "X-API-Key": s.key, "X-Timestamp": ts, "X-Nonce": nonce,
		"X-Signature": security.ComputeHMACSHA256Hex([]byte(s.secret), []byte(canonical)), "Idempotency-Key": idem,
	})
}

func (s *mockStack) body(order string) map[string]any {
	return map[string]any{"order_id": order, "amount": 15000, "currency": "IDR", "channel": s.channel,
		"customer": map[string]string{"name": "E2E", "email": "e2e@example.com"}}
}

func decodePayment(t *testing.T, r httpResult) payment {
	t.Helper()
	var p payment
	if err := json.Unmarshal(r.body, &p); err != nil || p.ID == "" {
		t.Fatalf("not a payment (%d): %s", r.status, r.body)
	}
	return p
}

func (s *mockStack) create(t *testing.T) payment {
	t.Helper()
	r := s.call(t, "POST", "/v1/payments", "", s.body("ord-"+uuid.NewString()[:13]))
	requireStatus(t, r, http.StatusAccepted)
	return decodePayment(t, r)
}

func (s *mockStack) control(t *testing.T, path string, body any) {
	t.Helper()
	r := doRequest(t, context.Background(), "POST", s.mock+"/__mock/"+path, body, nil)
	if r.status >= 300 {
		t.Fatalf("mock %s: %d %s", path, r.status, r.body)
	}
}

// awaitStatus waits for the worker, which runs every 30 seconds.
func (s *mockStack) awaitStatus(t *testing.T, id, want string) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(100 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if err := s.pool.QueryRow(context.Background(), `SELECT status FROM transaction.inbound WHERE id = $1::uuid`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == want {
			return
		}
	}
	t.Fatalf("status = %s after 100s, want %s", got, want)
}

func (s *mockStack) paid(t *testing.T) payment { return s.paidMany(t, 1)[0] }

// paidMany returns n paid payments that the worker settled together.
func (s *mockStack) paidMany(t *testing.T, n int) []payment {
	t.Helper()
	out := make([]payment, n)
	for i := range out {
		out[i] = s.create(t)
		s.control(t, "qris/"+out[i].ID+"/pay", nil)
		s.makeStale(t, out[i].ID, "3 minutes")
	}
	for _, p := range out {
		s.awaitStatus(t, p.ID, "SUCCESS")
	}
	return out
}

// makeStale moves created_at back, because the worker skips payments younger than 10 seconds.
func (s *mockStack) makeStale(t *testing.T, id, by string) {
	t.Helper()
	mustExec(t, s.pool, `UPDATE transaction.inbound SET created_at = created_at - $2::text::interval WHERE id = $1::uuid`, id, by)
}

func TestDOKUMock(t *testing.T) {
	s := newMockStack(t)

	// Scenarios apply to the next call of any payment, so these run one at a time,
	// before the parallel group below starts.
	t.Run("one 500 is retried", func(t *testing.T) {
		s.control(t, "scenarios", map[string]any{"operation": "generate", "httpStatus": 500, "caseCode": "01"})
		p := s.create(t)
		if p.Status != "PENDING" || p.PaymentCode == "" {
			t.Fatalf("payment = %+v", p)
		}
	})
	t.Run("rejection is returned and stored as FAILED", func(t *testing.T) {
		s.control(t, "scenarios", map[string]any{"operation": "generate", "httpStatus": 404, "caseCode": "08", "responseMessage": "Invalid Merchant"})
		r := s.call(t, "POST", "/v1/payments", "", s.body("ord-rejected"))
		if r.status < 400 || r.status > 499 {
			t.Errorf("status = %d: %s", r.status, r.body)
		}
		var st string
		if err := s.pool.QueryRow(context.Background(), `SELECT status FROM transaction.inbound WHERE merchant_id=$1 AND order_id='ord-rejected'`, s.merchant).Scan(&st); err != nil || st != "FAILED" {
			t.Errorf("stored status = %q, %v", st, err)
		}
	})
	var ambiguous payment
	t.Run("timeout is recorded as PENDING_AMBIGUOUS", func(t *testing.T) {
		s.control(t, "scenarios", map[string]any{"operation": "generate", "delayMs": 6000})
		ambiguous = s.create(t)
		if ambiguous.Status != "PENDING_AMBIGUOUS" {
			t.Fatalf("payment = %+v", ambiguous)
		}
	})
	// Prepared together: each wait for the worker takes up to 30 seconds.
	ready := s.paidMany(t, 3)
	t.Run("refund survives a revoked token", func(t *testing.T) {
		p := ready[0]
		s.control(t, "scenarios", map[string]any{"operation": "refund", "httpStatus": 401, "caseCode": "01", "responseMessage": "Access Token Invalid (B2B)"})
		r := s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", "", map[string]any{"amount": 15000, "reason": "e2e"})
		requireStatus(t, r, http.StatusOK)
	})

	slowRefund := map[string]any{"operation": "refund", "delayMs": 6000}
	t.Run("retry after a refund timeout pays back once", func(t *testing.T) {
		p := ready[1]
		path, body := "/v1/payments/"+p.ID+"/refunds", map[string]any{"amount": 5000, "reason": "e2e"}
		s.control(t, "scenarios", slowRefund)
		if r := s.call(t, "POST", path, "", body); r.status != 503 {
			t.Errorf("timed-out refund: %d %s, want 503", r.status, r.body)
		}
		r := s.call(t, "POST", path, "", body)
		if got := s.refundedAtDOKU(t, p.ID); got != 5000 {
			t.Errorf("DOKU paid back %d, want 5000", got)
		}
		requireStatus(t, r, http.StatusOK)
		if got := decodePayment(t, r); got.RefundedAmount != 5000 || got.Status != "PARTIALLY_REFUNDED" {
			t.Errorf("payment = %+v", got)
		}
	})
	t.Run("worker settles a timed-out refund nobody retries", func(t *testing.T) {
		p := ready[2]
		s.control(t, "scenarios", slowRefund)
		s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", "", map[string]any{"amount": 15000, "reason": "e2e"})
		s.awaitStatus(t, p.ID, "REFUNDED")
		if got := s.refundedAtDOKU(t, p.ID); got != 15000 {
			t.Errorf("DOKU paid back %d, want 15000", got)
		}
	})

	t.Run("parallel", func(t *testing.T) {
		// The merchant never received this QR, so nobody can pay it. Once it has
		// expired it must not stay undecided for ever.
		t.Run("timed-out payment is closed after the QR expires", func(t *testing.T) {
			t.Parallel()
			if ambiguous.ID == "" {
				t.Skip("no ambiguous payment")
			}
			s.makeStale(t, ambiguous.ID, "26 hours")
			s.awaitStatus(t, ambiguous.ID, "FAILED")
		})
		t.Run("merchant is notified of the payment", func(t *testing.T) {
			t.Parallel()
			if s.callbackURL == "" {
				t.Skip("E2E_CALLBACK_HOST is not set")
			}
			p := s.paid(t)
			time.Sleep(5 * time.Second)
			if got := s.received(p.ID); len(got) != 1 || got[0] != "SUCCESS" {
				t.Errorf("notifications = %v, want one SUCCESS", got)
			}
		})
		t.Run("paid payment becomes SUCCESS with events published", func(t *testing.T) {
			t.Parallel()
			p := s.paid(t)
			var paidAt *time.Time
			if err := s.pool.QueryRow(context.Background(), `SELECT paid_at FROM transaction.inbound WHERE id=$1::uuid`, p.ID).Scan(&paidAt); err != nil || paidAt == nil {
				t.Errorf("paid_at = %v, %v", paidAt, err)
			}
			time.Sleep(2 * time.Second)
			var total, published int
			if err := s.pool.QueryRow(context.Background(), `SELECT count(*), count(*) FILTER (WHERE status='PUBLISHED') FROM outbox_events WHERE aggregate_id=$1::uuid`, p.ID).Scan(&total, &published); err != nil || total != 2 || published != 2 {
				t.Errorf("outbox total=%d published=%d err=%v, want 2 and 2", total, published, err)
			}
		})
		t.Run("failed payment becomes FAILED", func(t *testing.T) {
			t.Parallel()
			p := s.create(t)
			s.control(t, "qris/"+p.ID+"/fail", nil)
			s.makeStale(t, p.ID, "3 minutes")
			s.awaitStatus(t, p.ID, "FAILED")
		})
		t.Run("full refund, then no more", func(t *testing.T) {
			t.Parallel()
			p := s.paid(t)
			path := "/v1/payments/" + p.ID + "/refunds"
			if r := s.call(t, "POST", path, "", map[string]any{"amount": 15001, "reason": "x"}); r.status != 400 {
				t.Errorf("over-refund: %d %s", r.status, r.body)
			}
			r := s.call(t, "POST", path, "", map[string]any{"amount": 15000, "reason": "x"})
			requireStatus(t, r, http.StatusOK)
			if got := decodePayment(t, r); got.Status != "REFUNDED" || got.RefundedAmount != 15000 {
				t.Errorf("refund = %+v", got)
			}
			if r := s.call(t, "POST", path, "", map[string]any{"amount": 1, "reason": "x"}); r.status < 400 || r.status > 499 {
				t.Errorf("refund after full refund: %d %s", r.status, r.body)
			}
		})
		t.Run("two partial refunds", func(t *testing.T) {
			t.Parallel()
			p := s.paid(t)
			for i, want := range []string{"PARTIALLY_REFUNDED", "REFUNDED"} {
				r := s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", "", map[string]any{"amount": 7500, "reason": "x"})
				requireStatus(t, r, http.StatusOK)
				if got := decodePayment(t, r); got.Status != want {
					t.Errorf("refund %d: %s, want %s", i+1, got.Status, want)
				}
			}
		})
		t.Run("concurrent halves match what DOKU paid back", func(t *testing.T) {
			t.Parallel()
			p := s.paid(t)
			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", "", map[string]any{"amount": 7500, "reason": "x"})
					if r.status != 200 && r.status != 409 {
						t.Errorf("refund: %d %s, want 200 or 409", r.status, r.body)
					}
				}()
			}
			wg.Wait()
			got := decodePayment(t, s.call(t, "GET", "/v1/payments/"+p.ID, "", nil))
			if atDOKU := s.refundedAtDOKU(t, p.ID); got.RefundedAmount != atDOKU || atDOKU == 0 {
				t.Errorf("recorded %d, DOKU paid back %d", got.RefundedAmount, atDOKU)
			}
			if want := map[int64]string{7500: "PARTIALLY_REFUNDED", 15000: "REFUNDED"}[got.RefundedAmount]; got.Status != want {
				t.Errorf("status = %s for %d, want %s", got.Status, got.RefundedAmount, want)
			}
		})
		t.Run("concurrent refunds never exceed the amount", func(t *testing.T) {
			t.Parallel()
			p := s.paid(t)
			var wg sync.WaitGroup
			for i := 0; i < 5; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", "", map[string]any{"amount": 15000, "reason": "x"})
				}()
			}
			wg.Wait()
			var refunded int64
			if err := s.pool.QueryRow(context.Background(), `SELECT refunded_amount FROM transaction.inbound WHERE id=$1::uuid`, p.ID).Scan(&refunded); err != nil || refunded != 15000 {
				t.Errorf("refunded_amount = %d, %v; want 15000", refunded, err)
			}
		})
		t.Run("cancel closes the QR at DOKU", func(t *testing.T) {
			t.Parallel()
			p := s.create(t)
			r := s.call(t, "POST", "/v1/payments/"+p.ID+"/cancel", "", nil)
			requireStatus(t, r, http.StatusOK)
			if got := decodePayment(t, r); got.Status != "CANCELLED" {
				t.Errorf("status = %s, want CANCELLED", got.Status)
			}
			if r := doRequest(t, context.Background(), "POST", s.mock+"/__mock/qris/"+p.ID+"/pay", nil, nil); r.status != 409 {
				t.Errorf("a cancelled QR can still be paid: %d %s", r.status, r.body)
			}
		})
		t.Run("paid QR cannot be cancelled", func(t *testing.T) {
			t.Parallel()
			p := s.create(t)
			s.control(t, "qris/"+p.ID+"/pay", nil)
			if r := s.call(t, "POST", "/v1/payments/"+p.ID+"/cancel", "", nil); r.status != 409 {
				t.Errorf("cancel: %d %s, want 409", r.status, r.body)
			}
			s.makeStale(t, p.ID, "3 minutes")
			s.awaitStatus(t, p.ID, "SUCCESS")
		})
		t.Run("idempotency", func(t *testing.T) {
			t.Parallel()
			idem := uuid.NewString()
			first := s.call(t, "POST", "/v1/payments", idem, s.body("ord-idem"))
			second := s.call(t, "POST", "/v1/payments", idem, s.body("ord-idem"))
			if string(first.body) != string(second.body) {
				t.Errorf("replay differs:\n%s\n%s", first.body, second.body)
			}
			if r := s.call(t, "POST", "/v1/payments", idem, s.body("ord-other")); r.status != 422 {
				t.Errorf("same key, other payload: %d %s", r.status, r.body)
			}
		})
		t.Run("one key cannot cancel two payments", func(t *testing.T) {
			t.Parallel()
			a, b, idem := s.create(t), s.create(t), uuid.NewString()
			if r := s.call(t, "POST", "/v1/payments/"+a.ID+"/cancel", idem, nil); r.status != 200 {
				t.Fatalf("cancel: %d %s", r.status, r.body)
			}
			if r := s.call(t, "POST", "/v1/payments/"+b.ID+"/cancel", idem, nil); r.status != 422 {
				t.Errorf("second payment, same key: %d %s, want 422", r.status, r.body)
			}
		})
		t.Run("same key works after a conflict has passed", func(t *testing.T) {
			t.Parallel()
			p, idem := s.create(t), uuid.NewString()
			refund := func() httpResult {
				return s.call(t, "POST", "/v1/payments/"+p.ID+"/refunds", idem, map[string]any{"amount": 100, "reason": "e2e"})
			}
			if r := refund(); r.status != 409 {
				t.Fatalf("refund before payment: %d %s, want 409", r.status, r.body)
			}
			s.control(t, "qris/"+p.ID+"/pay", nil)
			mustExec(t, s.pool, `UPDATE transaction.inbound SET status='SUCCESS' WHERE id=$1::uuid`, p.ID)
			if r := refund(); r.status != 200 {
				t.Errorf("refund after payment, same key: %d %s, want 200", r.status, r.body)
			}
		})
		t.Run("bad requests", func(t *testing.T) {
			t.Parallel()
			bad := s.body("ord-bad")
			bad["amount"] = 0
			if r := s.call(t, "POST", "/v1/payments", "", bad); r.status != 400 {
				t.Errorf("amount 0: %d %s", r.status, r.body)
			}
			for field, value := range map[string]string{"channel": "VA_BCA", "order_id": strings.Repeat("x", 65)} {
				bad := s.body("ord-bad")
				bad[field] = value
				if r := s.call(t, "POST", "/v1/payments", "", bad); r.status != 400 {
					t.Errorf("%s %q: %d %s", field, value, r.status, r.body)
				}
			}
			other := &mockStack{api: s.api, key: s.key, secret: "wrong"}
			if r := other.call(t, "POST", "/v1/payments", "", s.body("ord-sig")); r.status != 401 {
				t.Errorf("wrong signature: %d %s", r.status, r.body)
			}
		})
		t.Run("50 concurrent payments", func(t *testing.T) {
			t.Parallel()
			var wg sync.WaitGroup
			var mu sync.Mutex
			codes := map[string]bool{}
			for i := 0; i < 50; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := s.call(t, "POST", "/v1/payments", "", s.body(fmt.Sprintf("ord-load-%d", i)))
					var p payment
					_ = json.Unmarshal(r.body, &p)
					mu.Lock()
					defer mu.Unlock()
					if r.status != 202 || p.Status != "PENDING" {
						t.Errorf("payment %d: %d %s", i, r.status, r.body)
					}
					codes[p.PaymentCode] = true
				}()
			}
			wg.Wait()
			if len(codes) != 50 {
				t.Errorf("%d distinct QR codes, want 50", len(codes))
			}
		})
	})
}
