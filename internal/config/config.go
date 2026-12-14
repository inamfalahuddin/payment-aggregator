// Package config loads the application config from a TOML file.
//
// The file (default ".config.toml", override with CONFIG_FILE) holds all
// non-secret settings. Secrets and deployment-specific values are referenced
// as ${NAME} or ${NAME:-default} and are resolved from the environment after
// parsing, so a secret never has to be escaped to be valid TOML.
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"

	toml "github.com/pelletier/go-toml/v2"
)

const defaultConfigFile = ".config.toml"

// Config is the resolved, validated application configuration.
type Config struct {
	AppEnv          string
	HTTPAddr        string
	PprofAddr       string
	ShutdownTimeout time.Duration

	DBPrimaryDSN string
	DBReplicaDSN string
	DBMaxConns   int32
	DBMinConns   int32

	RedisAddr     string
	RedisPassword string
	NATSURL       string

	AESMasterKey       []byte
	HMACTimestampSkew  int64
	IdempotencyTTL     time.Duration
	InternalAllowCIDRs []netip.Prefix

	VendorHTTPTimeout  time.Duration
	VendorMaxIdleConns int
	EnabledVendors     []string
	DefaultVendor      string
	// VendorSections holds the raw [vendors.<name>] tables, keyed by lowercase name.
	// Each vendor module decodes its own section.
	VendorSections map[string]map[string]any

	// Dashboard login. Both values are required: the dashboard never runs without them.
	DashboardUsername   string
	DashboardPassword   string
	DashboardSessionTTL time.Duration

	// Merchant callbacks (automatic and manual notify).
	CallbackTimeout      time.Duration // one HTTP attempt to the merchant
	CallbackPollInterval time.Duration // how often the worker claims due jobs
	CallbackBatchSize    int           // jobs claimed per tick
	CallbackLease        time.Duration // how long a claimed job is locked before it is swept
}

// file mirrors the TOML layout. Vendor sections are read separately because
// their names are not known in advance.
type file struct {
	App struct {
		Env             string `toml:"env"`
		HTTPAddr        string `toml:"http_addr"`
		PprofAddr       string `toml:"pprof_addr"`
		ShutdownTimeout string `toml:"shutdown_timeout"`
	} `toml:"app"`
	Database struct {
		PrimaryDSN string `toml:"primary_dsn"`
		ReplicaDSN string `toml:"replica_dsn"`
		MaxConns   int32  `toml:"max_conns"`
		MinConns   int32  `toml:"min_conns"`
	} `toml:"database"`
	Redis struct {
		Addr     string `toml:"addr"`
		Password string `toml:"password"`
	} `toml:"redis"`
	NATS struct {
		URL string `toml:"url"`
	} `toml:"nats"`
	Security struct {
		AESMasterKeyHex      string   `toml:"aes_master_key_hex"`
		HMACTimestampSkewSec int64    `toml:"hmac_timestamp_skew_sec"`
		InternalAllowCIDRs   []string `toml:"internal_allow_cidrs"`
	} `toml:"security"`
	Idempotency struct {
		TTL string `toml:"ttl"`
	} `toml:"idempotency"`
	Vendors struct {
		Enabled      []string `toml:"enabled"`
		Default      string   `toml:"default"`
		HTTPTimeout  string   `toml:"http_timeout"`
		MaxIdleConns int      `toml:"max_idle_conns"`
	} `toml:"vendors"`
	Dashboard struct {
		Username   string `toml:"username"`
		Password   string `toml:"password"`
		SessionTTL string `toml:"session_ttl"`
	} `toml:"dashboard"`
	Callbacks struct {
		Timeout      string `toml:"timeout"`
		PollInterval string `toml:"poll_interval"`
		BatchSize    int    `toml:"batch_size"`
		Lease        string `toml:"lease"`
	} `toml:"callbacks"`
}

type vendorSections struct {
	Vendors map[string]any `toml:"vendors"`
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// Load reads and validates the config file. It fails fast on any error so a
// misconfigured deployment never starts serving traffic.
func Load() (*Config, error) {
	path := os.Getenv("CONFIG_FILE")
	if path == "" {
		path = defaultConfigFile
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file %s (set CONFIG_FILE to override): %w", path, err)
	}
	return parse(raw)
}

func parse(raw []byte) (*Config, error) {
	var f file
	if err := toml.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	var sections vendorSections
	if err := toml.Unmarshal(raw, &sections); err != nil {
		return nil, fmt.Errorf("parse vendor sections: %w", err)
	}

	cfg := &Config{
		AppEnv:    orDefault(expand(f.App.Env), "development"),
		HTTPAddr:  orDefault(expand(f.App.HTTPAddr), ":8080"),
		PprofAddr: orDefault(expand(f.App.PprofAddr), "127.0.0.1:6060"),
	}

	var err error
	if cfg.ShutdownTimeout, err = duration("app.shutdown_timeout", f.App.ShutdownTimeout, 25*time.Second); err != nil {
		return nil, err
	}

	cfg.DBPrimaryDSN = expand(f.Database.PrimaryDSN)
	if cfg.DBPrimaryDSN == "" {
		return nil, errors.New("database.primary_dsn is required")
	}
	cfg.DBReplicaDSN = expand(f.Database.ReplicaDSN)
	if cfg.DBReplicaDSN == "" {
		cfg.DBReplicaDSN = cfg.DBPrimaryDSN
	}
	cfg.DBMaxConns = orDefaultInt32(f.Database.MaxConns, 50)
	cfg.DBMinConns = orDefaultInt32(f.Database.MinConns, 10)

	cfg.RedisAddr = orDefault(expand(f.Redis.Addr), "localhost:6379")
	cfg.RedisPassword = expand(f.Redis.Password)
	cfg.NATSURL = orDefault(expand(f.NATS.URL), "nats://localhost:4222")

	keyHex := expand(f.Security.AESMasterKeyHex)
	if len(keyHex) != 64 {
		return nil, errors.New("security.aes_master_key_hex must be a 64-char hex string (32 bytes)")
	}
	if cfg.AESMasterKey, err = hex.DecodeString(keyHex); err != nil {
		return nil, fmt.Errorf("invalid security.aes_master_key_hex: %w", err)
	}
	cfg.HMACTimestampSkew = f.Security.HMACTimestampSkewSec
	if cfg.HMACTimestampSkew == 0 {
		cfg.HMACTimestampSkew = 300
	}

	cidrs := f.Security.InternalAllowCIDRs
	if cidrs == nil {
		cidrs = []string{"127.0.0.1/32", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}
	}
	for _, raw := range cidrs {
		raw = expand(raw)
		if raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR in security.internal_allow_cidrs (%s): %w", raw, err)
		}
		cfg.InternalAllowCIDRs = append(cfg.InternalAllowCIDRs, prefix)
	}

	if cfg.IdempotencyTTL, err = duration("idempotency.ttl", f.Idempotency.TTL, 24*time.Hour); err != nil {
		return nil, err
	}

	if cfg.VendorHTTPTimeout, err = duration("vendors.http_timeout", f.Vendors.HTTPTimeout, 5*time.Second); err != nil {
		return nil, err
	}
	cfg.VendorMaxIdleConns = f.Vendors.MaxIdleConns
	if cfg.VendorMaxIdleConns == 0 {
		cfg.VendorMaxIdleConns = 500
	}
	// Each entry may be a ${VAR} that holds a comma list, so the active vendors
	// can differ per environment (VENDORS_ENABLED=xendit,doku).
	for _, entry := range f.Vendors.Enabled {
		for _, name := range strings.Split(expand(entry), ",") {
			if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
				cfg.EnabledVendors = append(cfg.EnabledVendors, name)
			}
		}
	}
	cfg.DefaultVendor = strings.ToLower(expand(f.Vendors.Default))

	cfg.DashboardUsername = expand(f.Dashboard.Username)
	cfg.DashboardPassword = expand(f.Dashboard.Password)
	if cfg.DashboardUsername == "" || cfg.DashboardPassword == "" {
		return nil, errors.New("dashboard.username and dashboard.password are required")
	}
	if cfg.DashboardSessionTTL, err = duration("dashboard.session_ttl", f.Dashboard.SessionTTL, 8*time.Hour); err != nil {
		return nil, err
	}

	if cfg.CallbackTimeout, err = duration("callbacks.timeout", f.Callbacks.Timeout, 10*time.Second); err != nil {
		return nil, err
	}
	if cfg.CallbackPollInterval, err = duration("callbacks.poll_interval", f.Callbacks.PollInterval, time.Second); err != nil {
		return nil, err
	}
	if cfg.CallbackLease, err = duration("callbacks.lease", f.Callbacks.Lease, 60*time.Second); err != nil {
		return nil, err
	}
	cfg.CallbackBatchSize = f.Callbacks.BatchSize
	if cfg.CallbackBatchSize <= 0 {
		cfg.CallbackBatchSize = 50
	}

	cfg.VendorSections = make(map[string]map[string]any)
	for name, value := range sections.Vendors {
		table, ok := value.(map[string]any)
		if !ok {
			continue // scalar keys such as enabled/default
		}
		resolved, _ := expandValue(table).(map[string]any)
		cfg.VendorSections[strings.ToLower(name)] = resolved
	}

	return cfg, nil
}

// expand resolves ${NAME} and ${NAME:-default} references from the environment.
// Unknown references without a default resolve to an empty string.
func expand(s string) string {
	return envRef.ReplaceAllStringFunc(s, func(match string) string {
		sub := envRef.FindStringSubmatch(match)
		if v := os.Getenv(sub[1]); v != "" {
			return v
		}
		return sub[2]
	})
}

// expandValue walks a decoded TOML value and expands every string inside it.
func expandValue(v any) any {
	switch t := v.(type) {
	case string:
		return expand(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = expandValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = expandValue(item)
		}
		return out
	default:
		return v
	}
}

func duration(field, raw string, def time.Duration) (time.Duration, error) {
	raw = expand(raw)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid duration for %s: %w", field, err)
	}
	return d, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func orDefaultInt32(v, def int32) int32 {
	if v == 0 {
		return def
	}
	return v
}
