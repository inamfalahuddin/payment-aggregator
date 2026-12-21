package doku

import (
	_ "embed"
	"net/http"
)

// simulatorHTML is a stand-alone customer screen for the mock: it lists QRIS codes,
// shows each one, and lets the developer pay or fail it. The dashboard has the same
// screen; this one works without the aggregator running.
//
//go:embed simulator.html
var simulatorHTML []byte

func (s *Server) simulatorPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(simulatorHTML)
}
