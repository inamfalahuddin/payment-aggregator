package xendit

import (
	"testing"

	vendor "payment-aggregator/internal/adapter/provider"
)

func validSection() map[string]any {
	return map[string]any{
		"base_url":              "https://api.example.test",
		"api_key":               "key",
		"callback_token":        "token",
		"max_concurrent":        int64(1500),
		"worker_max_concurrent": int64(500),
	}
}

func TestBuild_RequiresCredentials(t *testing.T) {
	section := validSection()
	delete(section, "callback_token")
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error when callback_token is missing")
	}
}

func TestBuild_RejectsUnknownKey(t *testing.T) {
	section := validSection()
	section["api_kye"] = "typo"
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error for misspelled key")
	}
}

func TestBuild_BulkheadDependsOnProcess(t *testing.T) {
	api, err := build(validSection(), vendor.Runtime{Process: vendor.ProcessAPI})
	if err != nil {
		t.Fatal(err)
	}
	if api.MaxConcurrent != 1500 {
		t.Errorf("api limit: want 1500, got %d", api.MaxConcurrent)
	}

	worker, err := build(validSection(), vendor.Runtime{Process: vendor.ProcessWorker})
	if err != nil {
		t.Fatal(err)
	}
	if worker.MaxConcurrent != 500 {
		t.Errorf("worker limit: want 500, got %d", worker.MaxConcurrent)
	}
	if worker.Vendor.Code() != "XENDIT" {
		t.Errorf("code: want XENDIT, got %s", worker.Vendor.Code())
	}
}

func TestBuild_ZeroLimitIsRejected(t *testing.T) {
	section := validSection()
	section["max_concurrent"] = int64(0)
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error for zero bulkhead limit")
	}
}
