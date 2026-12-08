package midtrans

import (
	"testing"

	vendor "payment-aggregator/internal/adapter/provider"
)

func validSection() map[string]any {
	return map[string]any{
		"base_url":              "https://api.example.test",
		"server_key":            "SB-Mid-server-test",
		"max_concurrent":        int64(800),
		"worker_max_concurrent": int64(400),
	}
}

func TestBuild_RequiresServerKey(t *testing.T) {
	section := validSection()
	delete(section, "server_key")
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error when server_key is missing")
	}
}

func TestBuild_RejectsUnknownKey(t *testing.T) {
	section := validSection()
	section["server_keyy"] = "typo"
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error for misspelled key")
	}
}

func TestBuild_BulkheadDependsOnProcess(t *testing.T) {
	api, err := build(validSection(), vendor.Runtime{Process: vendor.ProcessAPI})
	if err != nil {
		t.Fatal(err)
	}
	if api.MaxConcurrent != 800 {
		t.Errorf("api limit: want 800, got %d", api.MaxConcurrent)
	}
	worker, err := build(validSection(), vendor.Runtime{Process: vendor.ProcessWorker})
	if err != nil {
		t.Fatal(err)
	}
	if worker.MaxConcurrent != 400 {
		t.Errorf("worker limit: want 400, got %d", worker.MaxConcurrent)
	}
	if worker.Vendor.Code() != "MIDTRANS" {
		t.Errorf("code: want MIDTRANS, got %s", worker.Vendor.Code())
	}
}

func TestBuild_ZeroLimitIsRejected(t *testing.T) {
	section := validSection()
	section["max_concurrent"] = int64(0)
	if _, err := build(section, vendor.Runtime{Process: vendor.ProcessAPI}); err == nil {
		t.Fatal("want error for zero bulkhead limit")
	}
}
