//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"

	"github.com/google/uuid"
)

// TestVendorBeneficiary checks that checked account names are stored per vendor, that
// leading zeros in account numbers survive, and that a phone number written two ways
// is stored once.
// Requires TEST_DATABASE_DSN with migrations 000001 to 000011 applied.
func TestVendorBeneficiary(t *testing.T) {
	pool := ledgerPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := postgres.NewVendorCallLogRepository(pool)
	if err := repo.EnsureSchema(ctx, "MANJO"); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	store := postgres.NewVendorBeneficiaryRepository(pool)

	suffix := uuid.NewString()[:8]

	t.Run("bank account is found after it is stored, leading zeros kept", func(t *testing.T) {
		account := domain.Beneficiary{
			Method:      domain.BeneficiaryBankTransfer,
			BankCode:    "bca",
			AccountNo:   "0012345" + suffix,
			AccountName: "Budi Santoso",
		}
		if err := store.Upsert(ctx, "MANJO", account); err != nil {
			t.Fatalf("upsert: %v", err)
		}
		got, found, err := store.Find(ctx, "MANJO", account)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		if !found {
			t.Fatal("stored bank account not found")
		}
		if got.AccountNo != account.AccountNo || got.AccountName != "Budi Santoso" || got.BankCode != "BCA" {
			t.Fatalf("found %+v", got)
		}
	})

	t.Run("unknown account is not found", func(t *testing.T) {
		_, found, err := store.Find(ctx, "MANJO", domain.Beneficiary{
			Method: domain.BeneficiaryBankTransfer, BankCode: "BCA", AccountNo: "99" + suffix,
		})
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		if found {
			t.Fatal("unchecked account reported as found")
		}
	})

	t.Run("08 and +62 forms of one phone number are stored once", func(t *testing.T) {
		phone := fmt.Sprintf("0812%08d", time.Now().UnixNano()%100000000)
		local := domain.Beneficiary{Method: domain.BeneficiaryEWallet, BankCode: "OVO", PhoneNo: phone, AccountName: "Siti"}
		intl := local
		intl.PhoneNo = "+62" + phone[1:]

		if err := store.Upsert(ctx, "MANJO", local); err != nil {
			t.Fatalf("upsert local form: %v", err)
		}
		if err := store.Upsert(ctx, "MANJO", intl); err != nil {
			t.Fatalf("upsert +62 form: %v", err)
		}
		var rows int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM vendor_manjo.logs_beneficiary WHERE phone_no = $1`, "+62"+phone[1:]).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Fatalf("rows for one phone number = %d, want 1", rows)
		}
		got, found, err := store.Find(ctx, "MANJO", local)
		if err != nil || !found {
			t.Fatalf("find local form: found=%v err=%v", found, err)
		}
		if got.PhoneNo != "+62"+phone[1:] {
			t.Fatalf("stored phone = %s", got.PhoneNo)
		}
	})

	t.Run("invalid identity is refused before reaching the table", func(t *testing.T) {
		err := store.Upsert(ctx, "MANJO", domain.Beneficiary{Method: domain.BeneficiaryEWallet, BankCode: "OVO", PhoneNo: "12345", AccountName: "X"})
		if err == nil {
			t.Fatal("short phone number accepted")
		}
	})
}
