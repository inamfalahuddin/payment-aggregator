package qris

import (
	"errors"
	"fmt"
	"os"

	vendor "payment-aggregator/internal/adapter/provider"
)

// moduleConfig mirrors the [vendors.doku_qris] section of .config.toml.
type moduleConfig struct {
	BaseURL             string `toml:"base_url"`
	ClientID            string `toml:"client_id"`
	ClientSecret        string `toml:"client_secret"`
	PrivateKeyPath      string `toml:"private_key_path"`
	MerchantID          string `toml:"merchant_id"`
	TerminalID          string `toml:"terminal_id"`
	PostalCode          string `toml:"postal_code"`
	MaxConcurrent       int    `toml:"max_concurrent"`
	WorkerMaxConcurrent int    `toml:"worker_max_concurrent"`
}

func init() {
	vendor.RegisterBuilder("doku_qris", build)
}

func build(section map[string]any, rt vendor.Runtime) (vendor.Built, error) {
	var cfg moduleConfig
	if err := vendor.Decode(section, &cfg); err != nil {
		return vendor.Built{}, err
	}
	if cfg.BaseURL == "" || cfg.ClientID == "" || cfg.ClientSecret == "" ||
		cfg.PrivateKeyPath == "" || cfg.MerchantID == "" || cfg.TerminalID == "" {
		return vendor.Built{}, errors.New("base_url, client_id, client_secret, private_key_path, merchant_id and terminal_id are required")
	}
	if len(cfg.PostalCode) > 5 {
		return vendor.Built{}, errors.New("postal_code must be at most 5 characters")
	}

	pem, err := os.ReadFile(cfg.PrivateKeyPath)
	if err != nil {
		return vendor.Built{}, fmt.Errorf("read private key: %w", err)
	}
	key, err := parsePrivateKey(pem)
	if err != nil {
		return vendor.Built{}, err
	}

	limit := cfg.MaxConcurrent
	if rt.Process == vendor.ProcessWorker {
		limit = cfg.WorkerMaxConcurrent
	}
	if limit <= 0 {
		return vendor.Built{}, errors.New("max_concurrent (or worker_max_concurrent) must be > 0")
	}

	client := NewClient(Settings{
		BaseURL:      cfg.BaseURL,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		MerchantID:   cfg.MerchantID,
		TerminalID:   cfg.TerminalID,
		PostalCode:   cfg.PostalCode,
		PrivateKey:   key,
		Timeout:      rt.HTTPTimeout,
		MaxIdleConns: rt.MaxIdleConns,
	})
	// No Routes: QRIS payment notifications are not implemented (see client.go).
	return vendor.Built{Vendor: client, MaxConcurrent: limit}, nil
}
