package doku

import (
	"crypto/hmac"
	"crypto/rsa"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxBody  = 1 << 20
	tokenTTL = 900 * time.Second
)

var wib = time.FixedZone("WIB", 7*60*60)

// Config is the merchant account the mock knows about.
type Config struct {
	ClientID     string
	ClientSecret string
	MerchantID   string
	PublicKey    *rsa.PublicKey
	Now          func() time.Time
	Logf         func(format string, args ...any)
	// CORSOrigins lists the browser origins allowed to call the /__mock endpoints,
	// such as the dashboard. Other origins get no CORS headers, so a page on any
	// other site cannot mark a QR as paid.
	CORSOrigins []string
}

type transaction struct {
	PartnerReferenceNo string    `json:"partnerReferenceNo"`
	ReferenceNo        string    `json:"referenceNo"`
	Amount             amount    `json:"amount"`
	TerminalID         string    `json:"terminalId"`
	QRContent          string    `json:"qrContent"`
	Status             string    `json:"latestTransactionStatus"`
	ApprovalCode       string    `json:"approvalCode"`
	Refunded           int64     `json:"refundedAmount"`
	ExpiresAt          time.Time `json:"expiresAt"`
	PaidAt             time.Time `json:"paidAt"`
	refundNos          map[string]bool
}

// Server is the mock. All state is in memory and is lost on restart.
type Server struct {
	cfg Config
	mux *http.ServeMux

	mu          sync.Mutex
	seq         int
	tokens      map[string]time.Time // access token -> expiry
	externalIDs map[string]bool      // "yyyy-mm-dd|X-EXTERNAL-ID"
	txs         map[string]*transaction
	scenarios   map[string]*scenario // endpoint path -> active scenario
}

func New(cfg Config) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	s := &Server{
		cfg:         cfg,
		mux:         http.NewServeMux(),
		tokens:      map[string]time.Time{},
		externalIDs: map[string]bool{},
		txs:         map[string]*transaction{},
		scenarios:   map[string]*scenario{},
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__mock/") && !s.allowBrowserOrigin(w, r) {
		return
	}
	s.mux.ServeHTTP(w, r)
}

// allowBrowserOrigin adds CORS headers for an allowed origin on /__mock paths.
// It returns false when the request was a preflight and has been answered.
func (s *Server) allowBrowserOrigin(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	w.Header().Add("Vary", "Origin")
	if !slices.Contains(s.cfg.CORSOrigins, origin) {
		return true
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	if r.Method != http.MethodOptions {
		return true
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.WriteHeader(http.StatusNoContent)
	return false
}

func (s *Server) routes() {
	s.mux.HandleFunc("POST "+pathToken, s.handleToken)
	s.handle(pathGenerate, svcGenerate, generateRules, s.generate)
	s.handle(pathQuery, svcQuery, queryRules, s.query)
	s.handle(pathRefund, svcRefund, refundRules, s.refund)
	s.handle(pathExpire, svcExpire, expireRules, s.expire)
	s.controlRoutes()
}

// operation runs with s.mu held, after the request has been authenticated and
// validated. It returns the success body or an error.
type operation func(f fields, now time.Time) (any, *apiError)

// handle mounts one QRIS endpoint behind the checks they all share.
func (s *Server) handle(path, service string, rules []rule, op operation) {
	s.mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, service, errFormat("body"))
			return
		}
		if apiErr := s.authenticate(r, body); apiErr != nil {
			s.cfg.Logf("%s rejected: %s", path, apiErr.Message)
			writeError(w, service, apiErr)
			return
		}
		delay, answered := s.runScenario(w, path, service)
		if answered {
			return
		}
		// Runs after the lock below is released: the request has been processed,
		// and only the answer is late.
		defer func() { time.Sleep(delay) }()
		f, apiErr := validate(body, rules)
		if apiErr != nil {
			s.cfg.Logf("%s rejected: %s", path, apiErr.Message)
			writeError(w, service, apiErr)
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()
		now := s.cfg.Now()
		key := now.In(wib).Format(time.DateOnly) + "|" + r.Header.Get("X-EXTERNAL-ID")
		if s.externalIDs[key] {
			writeError(w, service, errConflict)
			return
		}
		s.externalIDs[key] = true
		resp, apiErr := op(f, now)
		if apiErr != nil {
			writeError(w, service, apiErr)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

// authenticate checks the SNAP headers, the bearer token and X-SIGNATURE.
func (s *Server) authenticate(r *http.Request, body []byte) *apiError {
	for _, h := range []string{"X-PARTNER-ID", "X-EXTERNAL-ID", "X-TIMESTAMP", "X-SIGNATURE", "Authorization", "CHANNEL-ID"} {
		if r.Header.Get(h) == "" {
			return errMandatory(h)
		}
	}
	if !numericPattern.MatchString(r.Header.Get("X-EXTERNAL-ID")) {
		return errFormat("X-EXTERNAL-ID")
	}
	if r.Header.Get("CHANNEL-ID") != "H2H" {
		return errFormat("CHANNEL-ID")
	}
	ts := r.Header.Get("X-TIMESTAMP")
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		return errFormat("X-TIMESTAMP")
	}
	if r.Header.Get("X-PARTNER-ID") != s.cfg.ClientID {
		return errUnknownClient
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !s.tokenValid(token) {
		return errAccessToken
	}
	want, err := symmetricSignature(s.cfg.ClientSecret, r.Method, r.URL.Path, token, body, ts)
	if err != nil {
		return errFormat("body")
	}
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-SIGNATURE"))) {
		return errSignature
	}
	return nil
}

func (s *Server) tokenValid(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	expiry, ok := s.tokens[token]
	return ok && s.cfg.Now().Before(expiry)
}

// nextRef returns a unique 20-digit reference. Call it with s.mu held.
func (s *Server) nextRef(now time.Time) string {
	s.seq++
	return fmt.Sprintf("%s%06d", now.In(wib).Format("20060102150405"), s.seq%1000000)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(wib).Format(time.RFC3339)
}
