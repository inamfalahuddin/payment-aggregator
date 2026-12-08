package vendor

import (
	"reflect"
	"testing"
)

func TestRegistryCodes_SortedAndComplete(t *testing.T) {
	reg := NewRegistry(nil)
	reg.Register(fakeVendor{code: "MANJO"}, 1)
	reg.Register(fakeVendor{code: "DOKU"}, 1)
	reg.Register(fakeVendor{code: "MIDTRANS"}, 1)

	want := []string{"DOKU", "MANJO", "MIDTRANS"}
	if got := reg.Codes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestRegistryCodes_EmptyRegistry(t *testing.T) {
	if got := NewRegistry(nil).Codes(); len(got) != 0 {
		t.Fatalf("empty registry must return no codes, got %v", got)
	}
}
