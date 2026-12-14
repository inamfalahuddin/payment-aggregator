package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func setValidEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_PRIMARY_DSN", "postgres://primary")
	t.Setenv("AES_MASTER_KEY_HEX", validKeyHex)
}

func TestParse_DefaultsAndEnvReferences(t *testing.T) {
	setValidEnv(t)
	t.Setenv("HTTP_ADDR", "")
	raw := []byte(`
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"
`)
	cfg, err := parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr default: want :8080, got %q", cfg.HTTPAddr)
	}
	if cfg.DBReplicaDSN != "postgres://primary" {
		t.Errorf("replica should default to primary, got %q", cfg.DBReplicaDSN)
	}
	if cfg.ShutdownTimeout != 25*time.Second {
		t.Errorf("ShutdownTimeout default: got %v", cfg.ShutdownTimeout)
	}
	if cfg.HMACTimestampSkew != 300 {
		t.Errorf("HMACTimestampSkew default: got %d", cfg.HMACTimestampSkew)
	}
	if len(cfg.InternalAllowCIDRs) != 4 {
		t.Errorf("default CIDRs: want 4, got %d", len(cfg.InternalAllowCIDRs))
	}
	if len(cfg.AESMasterKey) != 32 {
		t.Errorf("AES key should decode to 32 bytes, got %d", len(cfg.AESMasterKey))
	}
}

func TestExpand_UsesEnvOrDefault(t *testing.T) {
	t.Setenv("SET_ME", "from-env")
	t.Setenv("EMPTY_ME", "")
	t.Setenv("UNSET_ME", "")
	os.Unsetenv("UNSET_ME")

	cases := map[string]string{
		"${SET_ME}":             "from-env",
		"${EMPTY_ME:-fallback}": "fallback",
		"${UNSET_ME:-fallback}": "fallback",
		"${UNSET_ME}":           "",
		"plain-text":            "plain-text",
		"pre-${SET_ME}-post":    "pre-from-env-post",
	}
	for in, want := range cases {
		if got := expand(in); got != want {
			t.Errorf("expand(%q): want %q, got %q", in, want, got)
		}
	}
}

func TestParse_SecretWithQuotesDoesNotBreakTOML(t *testing.T) {
	setValidEnv(t)
	t.Setenv("XENDIT_API_KEY", `xnd"quoted\key`)
	raw := []byte(`
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"

[vendors]
enabled = ["xendit"]

[vendors.xendit]
api_key = "${XENDIT_API_KEY}"
`)
	cfg, err := parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := cfg.VendorSections["xendit"]["api_key"]; got != `xnd"quoted\key` {
		t.Fatalf("secret not preserved verbatim, got %q", got)
	}
}

func TestParse_VendorSectionsAreSeparatedFromScalars(t *testing.T) {
	setValidEnv(t)
	raw := []byte(`
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"

[vendors]
enabled = ["Xendit", "doku"]
default = "DOKU"
http_timeout = "3s"
max_idle_conns = 42

[vendors.Xendit]
max_concurrent = 1500

[vendors.doku]
max_concurrent = 1000
`)
	cfg, err := parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, ok := cfg.VendorSections["enabled"]; ok {
		t.Error("scalar key 'enabled' must not appear as a vendor section")
	}
	if _, ok := cfg.VendorSections["xendit"]; !ok {
		t.Error("vendor section names should be lowercased")
	}
	if strings.Join(cfg.EnabledVendors, ",") != "xendit,doku" {
		t.Errorf("EnabledVendors: got %v", cfg.EnabledVendors)
	}
	if cfg.DefaultVendor != "doku" {
		t.Errorf("DefaultVendor: got %q", cfg.DefaultVendor)
	}
	if cfg.VendorHTTPTimeout != 3*time.Second || cfg.VendorMaxIdleConns != 42 {
		t.Errorf("vendor runtime settings not read: %v %d", cfg.VendorHTTPTimeout, cfg.VendorMaxIdleConns)
	}
}

func TestParse_CallbackDefaultsAndOverrides(t *testing.T) {
	setValidEnv(t)
	base := "[database]\nprimary_dsn = \"postgres://x\"\n\n[security]\naes_master_key_hex = \"" + validKeyHex + "\"\n\n[dashboard]\nusername = \"admin\"\npassword = \"s3cret\"\n"

	t.Run("defaults when the section is absent", func(t *testing.T) {
		cfg, err := parse([]byte(base))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if cfg.CallbackTimeout != 10*time.Second || cfg.CallbackPollInterval != time.Second ||
			cfg.CallbackLease != 60*time.Second || cfg.CallbackBatchSize != 50 {
			t.Fatalf("defaults wrong: timeout=%v poll=%v lease=%v batch=%d",
				cfg.CallbackTimeout, cfg.CallbackPollInterval, cfg.CallbackLease, cfg.CallbackBatchSize)
		}
	})

	t.Run("values from [callbacks]", func(t *testing.T) {
		cfg, err := parse([]byte(base + "\n[callbacks]\ntimeout = \"3s\"\npoll_interval = \"500ms\"\nbatch_size = 20\nlease = \"30s\"\n"))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if cfg.CallbackTimeout != 3*time.Second || cfg.CallbackPollInterval != 500*time.Millisecond ||
			cfg.CallbackLease != 30*time.Second || cfg.CallbackBatchSize != 20 {
			t.Fatalf("overrides not read: %+v", cfg)
		}
	})

	t.Run("invalid duration is refused", func(t *testing.T) {
		_, err := parse([]byte(base + "\n[callbacks]\ntimeout = \"soon\"\n"))
		if err == nil || !strings.Contains(err.Error(), "callbacks.timeout") {
			t.Fatalf("want callbacks.timeout error, got %v", err)
		}
	})
}

func TestParse_DashboardCredentials(t *testing.T) {
	setValidEnv(t)
	base := `
[database]
primary_dsn = "postgres://x"

[security]
aes_master_key_hex = "` + validKeyHex + `"
`
	t.Run("missing username or password is refused", func(t *testing.T) {
		for name, section := range map[string]string{
			"no section":  "",
			"no username": "[dashboard]\npassword = \"secret\"\n",
			"no password": "[dashboard]\nusername = \"admin\"\n",
		} {
			_, err := parse([]byte(base + section))
			if err == nil || !strings.Contains(err.Error(), "dashboard.username and dashboard.password are required") {
				t.Fatalf("%s: want credentials error, got %v", name, err)
			}
		}
	})
	t.Run("values and default session ttl", func(t *testing.T) {
		cfg, err := parse([]byte(base + "[dashboard]\nusername = \"admin\"\npassword = \"s3cret\"\n"))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if cfg.DashboardUsername != "admin" || cfg.DashboardPassword != "s3cret" {
			t.Fatalf("credentials not read: %q / %q", cfg.DashboardUsername, cfg.DashboardPassword)
		}
		if cfg.DashboardSessionTTL != 8*time.Hour {
			t.Fatalf("default session ttl: want 8h, got %v", cfg.DashboardSessionTTL)
		}
	})
}

func TestParse_RequiredValues(t *testing.T) {
	cases := map[string]struct {
		toml    string
		wantErr string
	}{
		"missing primary dsn": {
			toml: `
[security]
aes_master_key_hex = "` + validKeyHex + `"
`,
			wantErr: "database.primary_dsn is required",
		},
		"short aes key": {
			toml: `
[database]
primary_dsn = "postgres://x"

[security]
aes_master_key_hex = "abcd"
`,
			wantErr: "aes_master_key_hex must be a 64-char",
		},
		"bad cidr": {
			toml: `
[database]
primary_dsn = "postgres://x"

[security]
aes_master_key_hex = "` + validKeyHex + `"
internal_allow_cidrs = ["not-a-cidr"]
`,
			wantErr: "invalid CIDR",
		},
		"bad duration": {
			toml: `
[app]
shutdown_timeout = "soon"

[database]
primary_dsn = "postgres://x"

[security]
aes_master_key_hex = "` + validKeyHex + `"
`,
			wantErr: "invalid duration for app.shutdown_timeout",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parse([]byte(tc.toml))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoad_ReadsFileFromConfigFileEnv(t *testing.T) {
	setValidEnv(t)
	path := filepath.Join(t.TempDir(), "custom.toml")
	body := `
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"

[app]
env = "staging"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_FILE", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AppEnv != "staging" {
		t.Errorf("AppEnv: got %q", cfg.AppEnv)
	}
}

func TestLoad_MissingFileNamesThePath(t *testing.T) {
	t.Setenv("CONFIG_FILE", filepath.Join(t.TempDir(), "does-not-exist.toml"))
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "does-not-exist.toml") {
		t.Fatalf("want error naming the missing file, got %v", err)
	}
}

func TestParse_EnabledVendorsFromEnvList(t *testing.T) {
	setValidEnv(t)
	raw := []byte(`
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"

[vendors]
enabled = ["${VENDORS_ENABLED:-xendit,doku}"]
default = "${VENDORS_DEFAULT:-xendit}"
`)

	t.Setenv("VENDORS_ENABLED", " Manjo, doku ,")
	t.Setenv("VENDORS_DEFAULT", "manjo")
	cfg, err := parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if strings.Join(cfg.EnabledVendors, ",") != "manjo,doku" {
		t.Errorf("EnabledVendors: got %v", cfg.EnabledVendors)
	}
	if cfg.DefaultVendor != "manjo" {
		t.Errorf("DefaultVendor: got %q", cfg.DefaultVendor)
	}
}

func TestParse_EmptyEnabledEnvFallsBackToDefaultList(t *testing.T) {
	setValidEnv(t)
	raw := []byte(`
[database]
primary_dsn = "${DB_PRIMARY_DSN}"

[dashboard]
username = "admin"
password = "secret"

[security]
aes_master_key_hex = "${AES_MASTER_KEY_HEX}"

[vendors]
enabled = ["${VENDORS_ENABLED:-xendit,doku}"]
default = "xendit"
`)
	t.Setenv("VENDORS_ENABLED", "")
	cfg, err := parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if strings.Join(cfg.EnabledVendors, ",") != "xendit,doku" {
		t.Errorf("EnabledVendors: got %v", cfg.EnabledVendors)
	}
}
