package midtrans

import (
	"errors"

	vendor "payment-aggregator/internal/adapter/provider"
)

// moduleConfig mirrors the [vendors.midtrans] section of .config.toml.
type moduleConfig struct {
	BaseURL             string `toml:"base_url"`
	ServerKey           string `toml:"server_key"`
	MaxConcurrent       int    `toml:"max_concurrent"`
	WorkerMaxConcurrent int    `toml:"worker_max_concurrent"`
}

func init() {
	vendor.RegisterBuilder("midtrans", build)
}

func build(section map[string]any, rt vendor.Runtime) (vendor.Built, error) {
	var cfg moduleConfig
	if err := vendor.Decode(section, &cfg); err != nil {
		return vendor.Built{}, err
	}
	if cfg.BaseURL == "" || cfg.ServerKey == "" {
		return vendor.Built{}, errors.New("base_url and server_key are required")
	}

	limit := cfg.MaxConcurrent
	if rt.Process == vendor.ProcessWorker {
		limit = cfg.WorkerMaxConcurrent
	}
	if limit <= 0 {
		return vendor.Built{}, errors.New("max_concurrent (or worker_max_concurrent) must be > 0")
	}

	client := NewClient(cfg.BaseURL, cfg.ServerKey, rt.HTTPTimeout, rt.MaxIdleConns)
	return vendor.Built{Vendor: client, MaxConcurrent: limit, Routes: routes}, nil
}
