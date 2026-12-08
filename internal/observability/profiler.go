package observability

import (
	"net/http"
	_ "net/http/pprof"

	"github.com/rs/zerolog"
)

func StartPprofServer(addr string, log zerolog.Logger) {
	if addr == "" {
		return
	}
	go func() {
		log.Info().Str("addr", addr).Msg("starting internal pprof server")
		if err := http.ListenAndServe(addr, nil); err != nil {
			log.Error().Err(err).Msg("pprof server stopped")
		}
	}()
}
