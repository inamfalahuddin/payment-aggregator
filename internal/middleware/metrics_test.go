package middleware

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"

	"payment-aggregator/internal/observability"

	"github.com/gofiber/fiber/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

// Fiber's c.Method() points into a buffer that the next request on the same
// connection context overwrites. Prometheus keeps label values forever, so an
// uncloned method corrupts stored series and makes /metrics fail with duplicates.
// Several connections are needed: with one, the buffer always matches the request.
func TestMetricsLabelsSurviveBufferReuse(t *testing.T) {
	reg := prometheus.NewRegistry()
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Use(Metrics(observability.NewMetrics(reg)))
	app.All("/x", func(c *fiber.Ctx) error { return c.SendString("ok") })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = app.Listener(ln) }()
	defer func() { _ = app.Shutdown() }()

	const conns, perConn = 20, 100
	methods := []string{"GET", "POST", "PUT", "DELETE"}
	errs := make(chan error, conns)
	var wg sync.WaitGroup
	for k := 0; k < conns; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- func() error {
				conn, err := net.Dial("tcp", ln.Addr().String())
				if err != nil {
					return err
				}
				defer conn.Close()
				br := bufio.NewReader(conn)
				for i := 0; i < perConn; i++ {
					if _, err := fmt.Fprintf(conn, "%s /x HTTP/1.1\r\nHost: a\r\nContent-Length: 0\r\n\r\n", methods[(i+k+i/5)%len(methods)]); err != nil {
						return err
					}
					resp, err := http.ReadResponse(br, nil)
					if err != nil {
						return err
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				return nil
			}()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	families, err := reg.Gather()
	require.NoError(t, err)
	got := map[string]bool{}
	total := 0.0
	for _, f := range families {
		if f.GetName() != "aggregator_http_requests_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			total += m.GetCounter().GetValue()
			for _, l := range m.GetLabel() {
				if l.GetName() == "method" {
					got[l.GetValue()] = true
				}
			}
		}
	}
	require.Equal(t, map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true}, got)
	require.Equal(t, float64(conns*perConn), total)
}
