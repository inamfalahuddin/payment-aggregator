package vendor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"payment-aggregator/internal/domain"
)

// fakeVendor is a minimal PaymentVendor for registry tests.
type fakeVendor struct{ code string }

func (f fakeVendor) Code() string { return f.code }
func (f fakeVendor) CreatePayment(context.Context, domain.VendorCreateRequest) (domain.VendorCreateResponse, error) {
	return domain.VendorCreateResponse{}, nil
}
func (f fakeVendor) GetPaymentStatus(context.Context, domain.VendorPaymentRef) (domain.TransactionStatus, error) {
	return "", nil
}
func (f fakeVendor) CancelPayment(context.Context, domain.VendorPaymentRef) error { return nil }
func (f fakeVendor) RefundPayment(context.Context, domain.VendorRefundRequest) error {
	return nil
}
func (f fakeVendor) VerifyWebhook(map[string]string, []byte) error { return nil }
func (f fakeVendor) ParseWebhook([]byte) (domain.VendorWebhookEvent, error) {
	return domain.VendorWebhookEvent{}, nil
}

var lastRuntime Runtime

func init() {
	RegisterBuilder("fakeone", func(section map[string]any, rt Runtime) (Built, error) {
		lastRuntime = rt
		return Built{Vendor: fakeVendor{code: "FAKEONE"}, MaxConcurrent: 7}, nil
	})
	RegisterBuilder("fakebroken", func(map[string]any, Runtime) (Built, error) {
		return Built{}, errors.New("missing api_key")
	})
	RegisterBuilder("faketwo", func(map[string]any, Runtime) (Built, error) {
		return Built{Vendor: fakeVendor{code: "FAKETWO"}, MaxConcurrent: 3}, nil
	})
}

func TestLoadRegistry_RejectsEmptyEnabled(t *testing.T) {
	_, err := LoadRegistry(nil, Settings{})
	if err == nil || !strings.Contains(err.Error(), "vendors.enabled is empty") {
		t.Fatalf("want empty-enabled error, got %v", err)
	}
}

func TestLoadRegistry_UnknownModuleFailsFast(t *testing.T) {
	_, err := LoadRegistry(nil, Settings{Enabled: []string{"nope"}})
	if err == nil || !strings.Contains(err.Error(), "no module is registered") {
		t.Fatalf("want unknown-module error, got %v", err)
	}
}

func TestLoadRegistry_BuilderErrorIsWrappedWithName(t *testing.T) {
	_, err := LoadRegistry(nil, Settings{Enabled: []string{"fakebroken"}})
	if err == nil || !strings.Contains(err.Error(), `vendor "fakebroken"`) || !strings.Contains(err.Error(), "missing api_key") {
		t.Fatalf("want wrapped builder error, got %v", err)
	}
}

func TestLoadRegistry_DefaultFallsBackToFirstEnabled(t *testing.T) {
	reg, err := LoadRegistry(nil, Settings{Enabled: []string{"fakeone", "faketwo"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.Resolve(""); got != "FAKEONE" {
		t.Fatalf("empty preference: want FAKEONE, got %s", got)
	}
}

func TestLoadRegistry_DefaultMustBeEnabled(t *testing.T) {
	_, err := LoadRegistry(nil, Settings{Enabled: []string{"fakeone"}, Default: "faketwo"})
	if err == nil || !strings.Contains(err.Error(), "not in vendors.enabled") {
		t.Fatalf("want default-not-enabled error, got %v", err)
	}
}

func TestLoadRegistry_PassesRuntimePerProcess(t *testing.T) {
	_, err := LoadRegistry(nil, Settings{
		Enabled: []string{"fakeone"},
		Runtime: Runtime{Process: ProcessWorker, MaxIdleConns: 9},
	})
	if err != nil {
		t.Fatal(err)
	}
	if lastRuntime.Process != ProcessWorker || lastRuntime.MaxIdleConns != 9 {
		t.Fatalf("runtime not passed through: %+v", lastRuntime)
	}
}

func TestResolve_KnownPreferenceWins(t *testing.T) {
	reg, err := LoadRegistry(nil, Settings{Enabled: []string{"fakeone", "faketwo"}, Default: "fakeone"})
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.Resolve(" faketwo "); got != "FAKETWO" {
		t.Fatalf("want FAKETWO, got %s", got)
	}
}

func TestResolve_UnknownOrDisabledFallsBackToDefault(t *testing.T) {
	reg, err := LoadRegistry(nil, Settings{Enabled: []string{"fakeone"}, Default: "fakeone"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pref := range []string{"DOKU", "xendit", "garbage"} {
		if got := reg.Resolve(pref); got != "FAKEONE" {
			t.Fatalf("pref %q: want default FAKEONE, got %s", pref, got)
		}
	}
}

func TestDecode_RejectsUnknownKeys(t *testing.T) {
	var out struct {
		APIKey string `toml:"api_key"`
	}
	err := Decode(map[string]any{"api_key": "k", "apy_key": "typo"}, &out)
	if err == nil {
		t.Fatal("want error for misspelled key, got nil")
	}
}

func TestDecode_NilSectionIsEmpty(t *testing.T) {
	var out struct {
		APIKey string `toml:"api_key"`
	}
	if err := Decode(nil, &out); err != nil {
		t.Fatalf("nil section should decode to zero value, got %v", err)
	}
}

func TestRegisterBuilder_DuplicatePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want panic on duplicate module registration")
		}
	}()
	RegisterBuilder("FakeOne", func(map[string]any, Runtime) (Built, error) { return Built{}, nil })
}
