package vendor

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/observability"

	toml "github.com/pelletier/go-toml/v2"
)

// Process identifies which binary is loading the registry. Vendors may use a
// different bulkhead size per process (API is latency-bound, worker is batch).
type Process string

const (
	ProcessAPI    Process = "api"
	ProcessWorker Process = "worker"
)

// Runtime carries the process-wide settings a vendor module may need.
type Runtime struct {
	Process      Process
	HTTPTimeout  time.Duration
	MaxIdleConns int
}

// Built is what a module returns: the vendor client, its bulkhead limit, and
// optionally the HTTP endpoints it exposes (nil if it has none).
type Built struct {
	Vendor        domain.PaymentVendor
	MaxConcurrent int
	Routes        RouteFunc
}

// Builder constructs one vendor from its [vendors.<name>] config section.
type Builder func(section map[string]any, rt Runtime) (Built, error)

var builders = map[string]Builder{}

// RegisterBuilder is called from each vendor module's init(). Registering the
// same name twice is a programming error and panics at startup.
func RegisterBuilder(name string, b Builder) {
	key := strings.ToLower(name)
	if _, dup := builders[key]; dup {
		panic("vendor module already registered: " + key)
	}
	builders[key] = b
}

// Settings is the vendor part of the application config.
type Settings struct {
	Enabled  []string
	Default  string
	Sections map[string]map[string]any
	Runtime  Runtime
}

// LoadRegistry builds a registry containing exactly the enabled vendors.
// Any failure is returned so the process refuses to start with a broken vendor.
func LoadRegistry(metrics *observability.Metrics, s Settings) (*Registry, error) {
	if len(s.Enabled) == 0 {
		return nil, errors.New("vendors.enabled is empty: at least one vendor must be enabled")
	}

	reg := NewRegistry(metrics)
	enabled := make(map[string]bool, len(s.Enabled))
	for _, name := range s.Enabled {
		key := strings.ToLower(name)
		builder, ok := builders[key]
		if !ok {
			return nil, fmt.Errorf("vendor %q is enabled but no module is registered (add it to internal/adapter/provider/all)", key)
		}
		built, err := builder(s.Sections[key], s.Runtime)
		if err != nil {
			return nil, fmt.Errorf("vendor %q: %w", key, err)
		}
		reg.Register(built.Vendor, built.MaxConcurrent)
		reg.entries[strings.ToUpper(built.Vendor.Code())].Routes = built.Routes
		enabled[strings.ToUpper(key)] = true
	}

	def := strings.ToUpper(s.Default)
	if def == "" {
		def = strings.ToUpper(s.Enabled[0])
	}
	if !enabled[def] {
		return nil, fmt.Errorf("vendors.default %q is not in vendors.enabled", s.Default)
	}
	reg.defaultCode = def
	return reg, nil
}

// RegisteredModules returns the names of every compiled-in vendor module, sorted.
// Used in startup errors and docs; not on the request path.
func RegisteredModules() []string {
	names := make([]string, 0, len(builders))
	for name := range builders {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Decode converts a raw TOML section into a typed module config struct.
func Decode(section map[string]any, out any) error {
	if section == nil {
		section = map[string]any{}
	}
	b, err := toml.Marshal(section)
	if err != nil {
		return fmt.Errorf("encode vendor section: %w", err)
	}
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("invalid vendor config: %w", err)
	}
	return nil
}
