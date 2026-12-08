package middleware

import (
	"context"
	"strings"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
)

const (
	// maxStoredBodyBytes caps how much of one body is stored. Larger bodies are
	// stored truncated and flagged, so a single upload cannot bloat the table.
	maxStoredBodyBytes = 1 << 20
	exchangeQueueSize  = 10000
	exchangeBatchSize  = 500
	exchangeFlushEvery = 100 * time.Millisecond
	exchangeWriteTries = 3
)

// secretHeaders are stored as [REDACTED]. Bodies are stored as received.
var secretHeaders = map[string]bool{
	"authorization":    true,
	"x-api-key":        true,
	"x-signature":      true,
	"signature":        true,
	"x-callback-token": true,
	"cookie":           true,
	"set-cookie":       true,
}

// ExchangeSink persists a batch of exchanges. The postgres repository implements it.
type ExchangeSink interface {
	InsertExchanges(ctx context.Context, rows []domain.HTTPExchange) error
}

// ExchangeRecorder writes exchanges in batches from one background goroutine.
// Record blocks when the queue is full rather than dropping a row, so every
// request is stored; under a slow database that back-pressure reaches callers.
type ExchangeRecorder struct {
	sink ExchangeSink
	log  zerolog.Logger
	ch   chan domain.HTTPExchange
	done chan struct{}
}

func NewExchangeRecorder(sink ExchangeSink, log zerolog.Logger) *ExchangeRecorder {
	r := &ExchangeRecorder{
		sink: sink,
		log:  log,
		ch:   make(chan domain.HTTPExchange, exchangeQueueSize),
		done: make(chan struct{}),
	}
	go r.run()
	return r
}

// Record queues one exchange. It must not be called after Close.
func (r *ExchangeRecorder) Record(ex domain.HTTPExchange) {
	r.ch <- ex
}

// Close stops accepting rows, flushes what is queued, and returns when written.
// Call it after the HTTP server has stopped.
func (r *ExchangeRecorder) Close() {
	close(r.ch)
	<-r.done
}

func (r *ExchangeRecorder) run() {
	defer close(r.done)
	batch := make([]domain.HTTPExchange, 0, exchangeBatchSize)
	ticker := time.NewTicker(exchangeFlushEvery)
	defer ticker.Stop()

	flush := func() {
		if len(batch) > 0 {
			r.write(batch)
			batch = batch[:0]
		}
	}
	for {
		select {
		case ex, ok := <-r.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, ex)
			if len(batch) >= exchangeBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (r *ExchangeRecorder) write(batch []domain.HTTPExchange) {
	var err error
	for attempt := 1; attempt <= exchangeWriteTries; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = r.sink.InsertExchanges(ctx, batch)
		cancel()
		if err == nil {
			return
		}
		time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
	}
	ids := make([]string, 0, len(batch))
	for _, ex := range batch {
		ids = append(ids, ex.RequestID)
	}
	r.log.Error().Err(err).Int("rows", len(batch)).Strs("request_ids", ids).
		Msg("failed to store http exchanges; rows lost")
}

// Exchange records every request and its response. It must be registered after
// RequestID (for request_id) and runs its write after the handler finished.
func Exchange(rec *ExchangeRecorder) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if rec == nil {
			return c.Next()
		}
		start := time.Now()
		reqHeaders := collectHeaders(c.Request().Header.VisitAll)
		reqBody, reqTruncated := copyCapped(c.Request().Body())

		panicked := true
		defer func() {
			// Runs also when a handler panics, so a crash is still recorded.
			status := c.Response().StatusCode()
			if panicked {
				status = fiber.StatusInternalServerError
			}
			reqID, _ := c.Locals(LocalRequestID).(string)
			corrID, _ := c.Locals(LocalCorrelationID).(string)
			authCtx, _ := c.Locals(LocalAuthContext).(domain.AuthContext)
			respBody, respTruncated := copyCapped(c.Response().Body())
			// Fiber's string getters point into a reused fasthttp buffer. The row is
			// written later by another goroutine, so every string must be cloned here.
			rec.Record(domain.HTTPExchange{
				RequestID:             strings.Clone(reqID),
				CorrelationID:         strings.Clone(corrID),
				MerchantID:            strings.Clone(authCtx.MerchantID),
				Method:                strings.Clone(c.Method()),
				Path:                  strings.Clone(c.OriginalURL()),
				RemoteIP:              strings.Clone(c.IP()),
				RequestHeaders:        reqHeaders,
				RequestBody:           reqBody,
				RequestBodyTruncated:  reqTruncated,
				StatusCode:            status,
				ResponseHeaders:       collectHeaders(c.Response().Header.VisitAll),
				ResponseBody:          respBody,
				ResponseBodyTruncated: respTruncated,
				LatencyMs:             float64(time.Since(start).Microseconds()) / 1000.0,
				CreatedAt:             start.UTC(),
			})
		}()

		err := c.Next()
		if err != nil {
			// Run the app's error handler now so the stored response is the real
			// one, then stop the error from being handled a second time.
			_ = c.App().Config().ErrorHandler(c, err)
			err = nil
		}
		panicked = false
		return err
	}
}

// collectHeaders copies headers in order, redacting secret values.
func collectHeaders(visit func(func(k, v []byte))) []domain.HeaderPair {
	var out []domain.HeaderPair
	visit(func(k, v []byte) {
		name := string(k)
		value := string(v)
		if secretHeaders[strings.ToLower(name)] {
			value = "[REDACTED]"
		}
		out = append(out, domain.HeaderPair{Name: name, Value: value})
	})
	return out
}

// copyCapped returns an owned copy of at most maxStoredBodyBytes, because the
// fasthttp buffers are reused after the handler returns.
func copyCapped(b []byte) ([]byte, bool) {
	truncated := len(b) > maxStoredBodyBytes
	if truncated {
		b = b[:maxStoredBodyBytes]
	}
	return append([]byte(nil), b...), truncated
}
