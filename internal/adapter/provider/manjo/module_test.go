package manjo

import (
	"testing"

	vendor "payment-aggregator/internal/adapter/provider"
)

func validSection(keyPEM string) map[string]any {
	return map[string]any{
		"base_url":              "https://api.example.test",
		"client_id":             "client-1",
		"client_secret":         "secret",
		"merchant_id":           "M-1",
		"private_key":           keyPEM,
		"max_concurrent":        int64(600),
		"worker_max_concurrent": int64(300),
	}
}

func TestBuild_RequiredFields(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	for _, k := range []string{"client_id", "client_secret", "merchant_id", "private_key"} {
		s := validSection(keyPEM)
		delete(s, k)
		if _, err := build(s, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
			t.Errorf("want error when %s is missing", k)
		}
	}
}

func TestBuild_RejectsBadPrivateKey(t *testing.T) {
	s := validSection("not a pem")
	if _, err := build(s, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error for invalid private_key")
	}
}

func TestBuild_BulkheadDependsOnProcess(t *testing.T) {
	keyPEM, _ := testKeyPEM(t)
	api, err := build(validSection(keyPEM), vendor.Runtime{Process: vendor.ProcessAPI})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := build(validSection(keyPEM), vendor.Runtime{Process: vendor.ProcessWorker})
	if err != nil {
		t.Fatal(err)
	}
	if api.MaxConcurrent != 600 || worker.MaxConcurrent != 300 {
		t.Fatalf("limits: api=%d worker=%d", api.MaxConcurrent, worker.MaxConcurrent)
	}
	if worker.Vendor.Code() != "MANJO" {
		t.Fatalf("code: %s", worker.Vendor.Code())
	}
}
