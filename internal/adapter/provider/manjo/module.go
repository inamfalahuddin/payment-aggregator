package manjo

import (
	"errors"

	vendor "payment-aggregator/internal/adapter/provider"
)

// moduleConfig mirrors the [vendors.manjo] section of .config.toml.
type moduleConfig struct {
	BaseURL             string `toml:"base_url"`
	ClientID            string `toml:"client_id"`
	ClientSecret        string `toml:"client_secret"`
	MerchantID          string `toml:"merchant_id"`
	PrivateKey          string `toml:"private_key"`
	MaxConcurrent       int    `toml:"max_concurrent"`
	WorkerMaxConcurrent int    `toml:"worker_max_concurrent"`
}

func init() {
	vendor.RegisterBuilder("manjo", build)
}

func build(section map[string]any, rt vendor.Runtime) (vendor.Built, error) {
	var cfg moduleConfig
	if err := vendor.Decode(section, &cfg); err != nil {
		return vendor.Built{}, err
	}
	if cfg.BaseURL == "" || cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.MerchantID == "" || cfg.PrivateKey == "" {
		return vendor.Built{}, errors.New("base_url, client_id, client_secret, merchant_id and private_key are required")
	}

	limit := cfg.MaxConcurrent
	if rt.Process == vendor.ProcessWorker {
		limit = cfg.WorkerMaxConcurrent
	}
	if limit <= 0 {
		return vendor.Built{}, errors.New("max_concurrent (or worker_max_concurrent) must be > 0")
	}

	client, err := NewClient(cfg.BaseURL, cfg.ClientID, cfg.ClientSecret, cfg.MerchantID, cfg.PrivateKey, rt.HTTPTimeout, rt.MaxIdleConns)
	if err != nil {
		return vendor.Built{}, err
	}
	return vendor.Built{Vendor: client, MaxConcurrent: limit, Routes: routes}, nil
}
