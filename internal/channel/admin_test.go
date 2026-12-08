package channel

import (
	"context"
	"errors"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
)

func TestValidateChannel_NormalizesAndSortsByPriority(t *testing.T) {
	in := domain.Channel{
		Code:    " va_bca ",
		Name:    "  BCA Virtual Account ",
		Enabled: true,
		Vendors: []domain.ChannelVendor{
			{VendorCode: "doku", Priority: 2, Enabled: true},
			{VendorCode: "xendit", Priority: 1, Enabled: true},
		},
	}
	got, err := ValidateChannel(in, registeredFn("XENDIT", "DOKU"))
	if err != nil {
		t.Fatalf("valid channel rejected: %v", err)
	}
	if got.Code != "VA_BCA" || got.Name != "BCA Virtual Account" {
		t.Fatalf("code/name not normalized: %+v", got)
	}
	if got.Vendors[0].VendorCode != "XENDIT" || got.Vendors[1].VendorCode != "DOKU" {
		t.Fatalf("vendors must be ordered by priority: %+v", got.Vendors)
	}
}

func TestValidateChannel_Rejections(t *testing.T) {
	reg := registeredFn("XENDIT", "DOKU")
	base := func() domain.Channel {
		return domain.Channel{Code: "QRIS", Enabled: true, Vendors: []domain.ChannelVendor{
			{VendorCode: "XENDIT", Priority: 1, Enabled: true},
		}}
	}
	cases := map[string]func(*domain.Channel){
		"code too short": func(c *domain.Channel) { c.Code = "X" },
		"code with dash": func(c *domain.Channel) { c.Code = "VA-BCA" },
		"name too long":  func(c *domain.Channel) { c.Name = string(make([]byte, 65)) },
		"unknown vendor": func(c *domain.Channel) { c.Vendors[0].VendorCode = "MIDTRANS" },
		"duplicate vendor": func(c *domain.Channel) {
			c.Vendors = append(c.Vendors, domain.ChannelVendor{VendorCode: "XENDIT", Priority: 2, Enabled: true})
		},
		"duplicate priority": func(c *domain.Channel) {
			c.Vendors = append(c.Vendors, domain.ChannelVendor{VendorCode: "DOKU", Priority: 1, Enabled: true})
		},
		"zero priority":         func(c *domain.Channel) { c.Vendors[0].Priority = 0 },
		"empty vendor code":     func(c *domain.Channel) { c.Vendors[0].VendorCode = "  " },
		"enabled, no vendor on": func(c *domain.Channel) { c.Vendors[0].Enabled = false },
		"too many vendors": func(c *domain.Channel) {
			c.Vendors = nil
			for i := 1; i <= 11; i++ {
				c.Vendors = append(c.Vendors, domain.ChannelVendor{VendorCode: "XENDIT", Priority: i, Enabled: true})
			}
		},
	}
	for name, mutate := range cases {
		ch := base()
		mutate(&ch)
		if _, err := ValidateChannel(ch, reg); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("%s: want ErrValidation, got %v", name, err)
		}
	}
}

func TestValidateChannel_DisabledChannelMayHaveNoVendors(t *testing.T) {
	ch := domain.Channel{Code: "QRIS", Enabled: false}
	if _, err := ValidateChannel(ch, registeredFn()); err != nil {
		t.Fatalf("a disabled channel without vendors is allowed: %v", err)
	}
}

type fakeAdminStore struct {
	fakeStore
	saved   []domain.Channel
	deleted []string
	err     error
}

func (f *fakeAdminStore) GetChannel(context.Context, string) (domain.Channel, error) {
	return domain.Channel{}, domain.ErrNotFound
}
func (f *fakeAdminStore) SaveChannel(_ context.Context, ch domain.Channel) error {
	f.saved = append(f.saved, ch)
	return f.err
}
func (f *fakeAdminStore) DeleteChannel(_ context.Context, code string) error {
	f.deleted = append(f.deleted, code)
	return f.err
}

func TestAdmin_SaveValidatesStoresAndInvalidatesRouter(t *testing.T) {
	store := &fakeAdminStore{}
	exec := &fakeExec{registered: allRegistered("XENDIT"), def: "XENDIT"}
	router := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Hour)
	admin := NewAdmin(store, exec, router)
	ctx := context.Background()

	router.Candidates(ctx, "QRIS", "")
	before := store.loads

	saved, err := admin.Save(ctx, domain.Channel{Code: "qris", Enabled: true, Vendors: []domain.ChannelVendor{
		{VendorCode: "XENDIT", Priority: 1, Enabled: true},
	}})
	if err != nil {
		t.Fatalf("save failed: %v", err)
	}
	if saved.Code != "QRIS" || len(store.saved) != 1 {
		t.Fatalf("channel not stored normalized: saved=%+v store=%d", saved, len(store.saved))
	}

	router.Candidates(ctx, "QRIS", "")
	if store.loads == before {
		t.Fatal("save must invalidate the router so the next payment reloads routes")
	}

	if _, err := admin.Save(ctx, domain.Channel{Code: "QRIS", Enabled: true}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid channel must be rejected, got %v", err)
	}
	if len(store.saved) != 1 {
		t.Fatal("an invalid channel must not reach the store")
	}
}

func TestAdmin_DeleteInvalidatesAndPropagatesNotFound(t *testing.T) {
	store := &fakeAdminStore{err: domain.ErrNotFound}
	exec := &fakeExec{registered: allRegistered(), def: "X"}
	router := NewRouter(store, exec, NewHealth(3, time.Minute, nil), nil, time.Hour)
	admin := NewAdmin(store, exec, router)

	if err := admin.Delete(context.Background(), "qris"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "QRIS" {
		t.Fatalf("code must be normalized before delete, got %v", store.deleted)
	}
}

func registeredFn(codes ...string) func(string) bool {
	m := allRegistered(codes...)
	return func(c string) bool { return m[c] }
}
