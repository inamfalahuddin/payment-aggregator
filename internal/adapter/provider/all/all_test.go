package all

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"

	vendor "payment-aggregator/internal/adapter/provider"
	"payment-aggregator/internal/config"
)

// TestShippedConfigBuildsEveryVendor loads the repository's .config.toml with
// placeholder secrets and builds the registry the way the API and worker do.
// It catches a config section that drifts from its module's expected keys.
func TestShippedConfigBuildsEveryVendor(t *testing.T) {
	t.Setenv("CONFIG_FILE", "../../../../.config.toml")
	t.Setenv("DB_PRIMARY_DSN", "postgres://test")
	t.Setenv("AES_MASTER_KEY_HEX", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("XENDIT_API_KEY", "xnd_test")
	t.Setenv("XENDIT_CALLBACK_TOKEN", "cb_test")
	t.Setenv("DOKU_CLIENT_ID", "client")
	t.Setenv("DOKU_SECRET_KEY", "secret")
	t.Setenv("MIDTRANS_SERVER_KEY", "SB-Mid-server-test")
	t.Setenv("MANJO_CLIENT_ID", "manjo-client")
	t.Setenv("MANJO_CLIENT_SECRET", "manjo-secret")
	t.Setenv("MANJO_MERCHANT_ID", "M-1")
	t.Setenv("MANJO_PRIVATE_KEY", testRSAKeyPEM(t))

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load shipped config: %v", err)
	}

	for _, process := range []vendor.Process{vendor.ProcessAPI, vendor.ProcessWorker} {
		reg, err := vendor.LoadRegistry(nil, vendor.Settings{
			Enabled:  cfg.EnabledVendors,
			Default:  cfg.DefaultVendor,
			Sections: cfg.VendorSections,
			Runtime: vendor.Runtime{
				Process:      process,
				HTTPTimeout:  cfg.VendorHTTPTimeout,
				MaxIdleConns: cfg.VendorMaxIdleConns,
			},
		})
		if err != nil {
			t.Fatalf("%s: build registry: %v", process, err)
		}
		if got := reg.Resolve("doku"); got != "DOKU" {
			t.Errorf("%s: doku should resolve to DOKU, got %s", process, got)
		}
		if got := reg.Resolve("unknown"); got != "XENDIT" {
			t.Errorf("%s: unknown should fall back to default XENDIT, got %s", process, got)
		}
	}
}

// testRSAKeyPEM returns a throwaway PKCS#8 key so the manjo module can parse its private_key.
func testRSAKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}
