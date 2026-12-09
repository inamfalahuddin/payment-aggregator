package domain

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Beneficiary methods. A bank transfer is identified by bank code and account number;
// an e-wallet by bank_code (the wallet's code) and phone number.
const (
	BeneficiaryBankTransfer = "BANK_TRANSFER"
	BeneficiaryEWallet      = "EWALLET"
)

// Beneficiary is an account name already checked with a vendor. Reusing it avoids
// asking the vendor again for an account that was checked before.
type Beneficiary struct {
	Method      string
	BankCode    string
	AccountNo   string // bank transfer only
	PhoneNo     string // e-wallet only, normalized to +62...
	AccountName string
	CheckedAt   time.Time
}

// Normalize checks b for storing: the identity fields and the account name must
// both be present. The result is the canonical form used as the lookup key.
func (b Beneficiary) Normalize() (Beneficiary, error) {
	out, err := b.NormalizeKey()
	if err != nil {
		return Beneficiary{}, err
	}
	if out.AccountName == "" {
		return Beneficiary{}, fmt.Errorf("%w: account_name is required", ErrValidation)
	}
	return out, nil
}

// NormalizeKey checks only the identity of the beneficiary (method, bank code, and
// account number or phone) and returns it in canonical form. A lookup needs this
// much and no name. The account number is kept exactly as given, because leading
// zeros matter; the phone number is converted to +62 form, so 08... and +628...
// match the same row.
func (b Beneficiary) NormalizeKey() (Beneficiary, error) {
	out := Beneficiary{
		Method:      strings.ToUpper(strings.TrimSpace(b.Method)),
		BankCode:    strings.ToUpper(strings.TrimSpace(b.BankCode)),
		AccountNo:   strings.TrimSpace(b.AccountNo),
		AccountName: strings.TrimSpace(b.AccountName),
		CheckedAt:   b.CheckedAt,
	}
	if out.BankCode == "" {
		return Beneficiary{}, fmt.Errorf("%w: bank_code is required", ErrValidation)
	}

	switch out.Method {
	case BeneficiaryBankTransfer:
		if out.AccountNo == "" {
			return Beneficiary{}, fmt.Errorf("%w: account_no is required for bank transfer", ErrValidation)
		}
		out.PhoneNo = ""
	case BeneficiaryEWallet:
		phone, err := NormalizePhone(b.PhoneNo)
		if err != nil {
			return Beneficiary{}, err
		}
		out.PhoneNo = phone
		out.AccountNo = ""
	default:
		return Beneficiary{}, fmt.Errorf("%w: method must be %s or %s", ErrValidation, BeneficiaryBankTransfer, BeneficiaryEWallet)
	}
	return out, nil
}

// NormalizePhone converts an Indonesian mobile number to +62 form. Spaces, dashes
// and brackets are dropped. Accepts 08..., 628... and +628...
func NormalizePhone(raw string) (string, error) {
	s := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(raw))
	var rest string
	switch {
	case strings.HasPrefix(s, "+62"):
		rest = s[3:]
	case strings.HasPrefix(s, "62"):
		rest = s[2:]
	case strings.HasPrefix(s, "0"):
		rest = s[1:]
	default:
		return "", fmt.Errorf("%w: phone number must start with 0, 62 or +62", ErrValidation)
	}
	if len(rest) < 8 || len(rest) > 13 {
		return "", fmt.Errorf("%w: phone number has an invalid length", ErrValidation)
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("%w: phone number must contain digits only", ErrValidation)
		}
	}
	return "+62" + rest, nil
}

// BeneficiaryStore keeps checked account names per vendor.
type BeneficiaryStore interface {
	// Find returns the stored beneficiary for b, and false when it was never checked.
	Find(ctx context.Context, vendorCode string, b Beneficiary) (Beneficiary, bool, error)
	// Upsert stores b, replacing the name and checked time of an existing row.
	Upsert(ctx context.Context, vendorCode string, b Beneficiary) error
}
