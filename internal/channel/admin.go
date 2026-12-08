package channel

import (
	"context"
	"fmt"
	"strings"

	"payment-aggregator/internal/domain"
)

const (
	maxChannelCodeLen = 32
	maxChannelName    = 64
	maxVendorsPerChan = 10
)

// AdminStore persists channel configuration.
type AdminStore interface {
	Store
	GetChannel(ctx context.Context, code string) (domain.Channel, error)
	SaveChannel(ctx context.Context, ch domain.Channel) error
	DeleteChannel(ctx context.Context, code string) error
}

// VendorChecker tells whether a vendor code is loaded in this process.
type VendorChecker interface {
	IsRegistered(code string) bool
}

// Admin validates and stores channel configuration, then refreshes the router.
type Admin struct {
	store   AdminStore
	vendors VendorChecker
	router  *Router
}

// NewAdmin returns the channel administration service.
func NewAdmin(store AdminStore, vendors VendorChecker, router *Router) *Admin {
	return &Admin{store: store, vendors: vendors, router: router}
}

// List returns every configured channel.
func (a *Admin) List(ctx context.Context) ([]domain.Channel, error) {
	return a.store.ListChannels(ctx)
}

// Get returns one channel, or domain.ErrNotFound.
func (a *Admin) Get(ctx context.Context, code string) (domain.Channel, error) {
	return a.store.GetChannel(ctx, normalizeCode(code))
}

// Save validates the channel and stores it, replacing its vendor list.
func (a *Admin) Save(ctx context.Context, ch domain.Channel) (domain.Channel, error) {
	clean, err := ValidateChannel(ch, a.vendors.IsRegistered)
	if err != nil {
		return domain.Channel{}, err
	}
	if err := a.store.SaveChannel(ctx, clean); err != nil {
		return domain.Channel{}, err
	}
	a.router.Invalidate()
	return clean, nil
}

// Delete removes a channel. Payments already stored keep their vendor and channel values.
func (a *Admin) Delete(ctx context.Context, code string) error {
	if err := a.store.DeleteChannel(ctx, normalizeCode(code)); err != nil {
		return err
	}
	a.router.Invalidate()
	return nil
}

// ValidateChannel checks a channel and returns it normalized: codes upper-cased,
// vendors sorted by priority. registered reports whether a vendor is loaded.
func ValidateChannel(ch domain.Channel, registered func(string) bool) (domain.Channel, error) {
	code := normalizeCode(ch.Code)
	if err := validateCode(code); err != nil {
		return domain.Channel{}, err
	}
	name := strings.TrimSpace(ch.Name)
	if len(name) > maxChannelName {
		return domain.Channel{}, fmt.Errorf("%w: channel name longer than %d characters", domain.ErrValidation, maxChannelName)
	}
	if len(ch.Vendors) > maxVendorsPerChan {
		return domain.Channel{}, fmt.Errorf("%w: a channel can list at most %d vendors", domain.ErrValidation, maxVendorsPerChan)
	}

	seenVendor := make(map[string]bool, len(ch.Vendors))
	seenPriority := make(map[int]bool, len(ch.Vendors))
	vendors := make([]domain.ChannelVendor, 0, len(ch.Vendors))
	enabledCount := 0
	for _, cv := range ch.Vendors {
		vc := normalizeCode(cv.VendorCode)
		if vc == "" {
			return domain.Channel{}, fmt.Errorf("%w: vendor_code is required", domain.ErrValidation)
		}
		if !registered(vc) {
			return domain.Channel{}, fmt.Errorf("%w: vendor %s is not enabled in this deployment", domain.ErrValidation, vc)
		}
		if seenVendor[vc] {
			return domain.Channel{}, fmt.Errorf("%w: vendor %s is listed more than once", domain.ErrValidation, vc)
		}
		if cv.Priority < 1 {
			return domain.Channel{}, fmt.Errorf("%w: priority of %s must be 1 or more", domain.ErrValidation, vc)
		}
		if seenPriority[cv.Priority] {
			return domain.Channel{}, fmt.Errorf("%w: priority %d is used more than once", domain.ErrValidation, cv.Priority)
		}
		seenVendor[vc] = true
		seenPriority[cv.Priority] = true
		if cv.Enabled {
			enabledCount++
		}
		vendors = append(vendors, domain.ChannelVendor{VendorCode: vc, Priority: cv.Priority, Enabled: cv.Enabled})
	}
	if ch.Enabled && enabledCount == 0 {
		return domain.Channel{}, fmt.Errorf("%w: an enabled channel needs at least one enabled vendor", domain.ErrValidation)
	}

	return domain.Channel{
		Code:    code,
		Name:    name,
		Enabled: ch.Enabled,
		Vendors: orderByPriority(vendors),
	}, nil
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func validateCode(code string) error {
	if len(code) < 2 || len(code) > maxChannelCodeLen {
		return fmt.Errorf("%w: channel code must be 2 to %d characters", domain.ErrValidation, maxChannelCodeLen)
	}
	for _, r := range code {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return fmt.Errorf("%w: channel code may only contain A-Z, 0-9 and _", domain.ErrValidation)
		}
	}
	return nil
}
