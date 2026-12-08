package xendit

import (
	"errors"

	vendor "payment-aggregator/internal/adapter/provider"
)

// moduleConfig mirrors the [vendors.xendit] section of .config.toml.
type moduleConfig struct {
	BaseURL             string `toml:"base_url"`
	APIKey              string `toml:"api_key"`
	CallbackToken       string `toml:"callback_token"`
	MaxConcurrent       int    `toml:"max_concurrent"`
	WorkerMaxConcurrent int    `toml:"worker_max_concurrent"`
}

func init() {
	vendor.RegisterBuilder("xendit", build)
}

func build(section map[string]any, rt vendor.Runtime) (vendor.Built, error) {
	var cfg moduleConfig
	if err := vendor.Decode(section, &cfg); err != nil {
		return vendor.Built{}, err
	}
	if cfg.BaseURL == "" || cfg.APIKey == "" || cfg.CallbackToken == "" {
		return vendor.Built{}, errors.New("base_url, api_key and callback_token are required")
	}

	limit := cfg.MaxConcurrent
	if rt.Process == vendor.ProcessWorker {
		limit = cfg.WorkerMaxConcurrent
	}
	if limit <= 0 {
		return vendor.Built{}, errors.New("max_concurrent (or worker_max_concurrent) must be > 0")
	}

	client := NewClient(cfg.BaseURL, cfg.APIKey, cfg.CallbackToken, rt.HTTPTimeout, rt.MaxIdleConns)
	return vendor.Built{Vendor: client, MaxConcurrent: limit, Routes: routes}, nil
}
