package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// VendorBeneficiaryRepository reads and writes the logs_beneficiary table of a vendor.
type VendorBeneficiaryRepository struct {
	pool *pgxpool.Pool
}

var _ domain.BeneficiaryStore = (*VendorBeneficiaryRepository)(nil)

func NewVendorBeneficiaryRepository(pool *pgxpool.Pool) *VendorBeneficiaryRepository {
	return &VendorBeneficiaryRepository{pool: pool}
}

// Find returns the stored beneficiary for b, or false when none exists. b is
// normalized first, so 08... and +628... find the same row.
func (r *VendorBeneficiaryRepository) Find(ctx context.Context, vendorCode string, b domain.Beneficiary) (domain.Beneficiary, bool, error) {
	schema, err := vendorSchema(vendorCode)
	if err != nil {
		return domain.Beneficiary{}, false, err
	}
	key, err := b.NormalizeKey()
	if err != nil {
		return domain.Beneficiary{}, false, err
	}

	query := fmt.Sprintf(`
		SELECT method, bank_code, account_no, phone_no, account_name, checked_at
		FROM %s.logs_beneficiary
		WHERE method = $1 AND bank_code = $2 AND account_no = $3 AND phone_no = $4`, schema)

	var out domain.Beneficiary
	err = r.pool.QueryRow(ctx, query, key.Method, key.BankCode, key.AccountNo, key.PhoneNo).Scan(
		&out.Method, &out.BankCode, &out.AccountNo, &out.PhoneNo, &out.AccountName, &out.CheckedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Beneficiary{}, false, nil
	}
	if err != nil {
		return domain.Beneficiary{}, false, err
	}
	return out, true, nil
}

// Upsert stores b. An existing row for the same key gets the new name and checked time.
func (r *VendorBeneficiaryRepository) Upsert(ctx context.Context, vendorCode string, b domain.Beneficiary) error {
	schema, err := vendorSchema(vendorCode)
	if err != nil {
		return err
	}
	key, err := b.Normalize()
	if err != nil {
		return err
	}
	checkedAt := key.CheckedAt
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}

	query := fmt.Sprintf(`
		INSERT INTO %s.logs_beneficiary (method, bank_code, account_no, phone_no, account_name, checked_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (method, bank_code, account_no, phone_no)
		DO UPDATE SET account_name = EXCLUDED.account_name, checked_at = EXCLUDED.checked_at`, schema)

	_, err = r.pool.Exec(ctx, query, key.Method, key.BankCode, key.AccountNo, key.PhoneNo, key.AccountName, checkedAt)
	return err
}
