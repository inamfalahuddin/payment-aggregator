package domain

import (
	"errors"
	"testing"
)

func TestNormalizePhone(t *testing.T) {
	cases := map[string]string{
		"08123456789":     "+628123456789",
		"+628123456789":   "+628123456789",
		"628123456789":    "+628123456789",
		"0812-3456-789":   "+628123456789",
		" 0812 3456 789 ": "+628123456789",
	}
	for in, want := range cases {
		got, err := NormalizePhone(in)
		if err != nil {
			t.Fatalf("NormalizePhone(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("NormalizePhone(%q) = %q, want %q", in, got, want)
		}
	}

	for _, bad := range []string{"", "12345", "+1 555 0100", "0812abc4567", "08123456789012345"} {
		if _, err := NormalizePhone(bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("NormalizePhone(%q) error = %v, want ErrValidation", bad, err)
		}
	}
}

func TestBeneficiaryNormalize(t *testing.T) {
	bank, err := Beneficiary{Method: "bank_transfer", BankCode: " bca ", AccountNo: "0012345", AccountName: " Budi "}.Normalize()
	if err != nil {
		t.Fatalf("bank: %v", err)
	}
	if bank.Method != BeneficiaryBankTransfer || bank.BankCode != "BCA" || bank.AccountNo != "0012345" || bank.AccountName != "Budi" {
		t.Fatalf("bank normalized to %+v", bank)
	}
	if bank.PhoneNo != "" {
		t.Fatalf("bank transfer must not carry a phone number, got %q", bank.PhoneNo)
	}

	wallet, err := Beneficiary{Method: BeneficiaryEWallet, BankCode: "OVO", PhoneNo: "08123456789", AccountNo: "ignored", AccountName: "Siti"}.Normalize()
	if err != nil {
		t.Fatalf("ewallet: %v", err)
	}
	if wallet.PhoneNo != "+628123456789" || wallet.AccountNo != "" {
		t.Fatalf("ewallet normalized to %+v", wallet)
	}

	refused := []Beneficiary{
		{Method: BeneficiaryBankTransfer, BankCode: "BCA", AccountName: "Budi"},
		{Method: BeneficiaryBankTransfer, AccountNo: "1", AccountName: "Budi"},
		{Method: BeneficiaryBankTransfer, BankCode: "BCA", AccountNo: "1"},
		{Method: BeneficiaryEWallet, BankCode: "OVO", AccountName: "Siti"},
		{Method: "CASH", BankCode: "BCA", AccountNo: "1", AccountName: "Budi"},
	}
	for _, b := range refused {
		if _, err := b.Normalize(); !errors.Is(err, ErrValidation) {
			t.Fatalf("Normalize(%+v) error = %v, want ErrValidation", b, err)
		}
	}
}
