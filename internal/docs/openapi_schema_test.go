package docs

import (
	"reflect"
	"strings"
	"testing"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"gopkg.in/yaml.v3"
)

// Merchants integrate from the spec, so a field the API returns must be described there,
// and the spec must not promise a field that the API never returns.
func TestMerchantSchemasMatchTheAPI(t *testing.T) {
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{
		"Transaction":            domain.Transaction{},
		"PaymentCallback":        domain.CallbackPayload{},
		"PaymentCallbackData":    domain.CallbackPaymentData{},
		"SettlementCallbackData": domain.CallbackSettlementData{},
		"MonthlyReportRow":       postgres.MonthlyReportRow{},
		"QuarterlyReportRow":     postgres.QuarterlyReportRow{},
	} {
		documented := spec.Components.Schemas[name].Properties
		returned := map[string]bool{}
		typ := reflect.TypeOf(value)
		for i := range typ.NumField() {
			field, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if field == "-" {
				continue
			}
			returned[field] = true
			if _, ok := documented[field]; !ok {
				t.Errorf("%s: %q is returned but not documented", name, field)
			}
		}
		for field := range documented {
			if !returned[field] {
				t.Errorf("%s: %q is documented but not returned", name, field)
			}
		}
	}
}
