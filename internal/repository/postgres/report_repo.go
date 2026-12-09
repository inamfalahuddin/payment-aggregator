package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type MonthlyReportRow struct {
	MerchantID   string  `json:"merchant_id"`
	VendorCode   string  `json:"vendor_code"`
	PeriodMonth  string  `json:"periode_bulan"`
	TotalTx      int64   `json:"total_transaksi"`
	SuccessTx    int64   `json:"transaksi_sukses"`
	TotalGMV     int64   `json:"total_gmv_sukses"`
	TotalFee     int64   `json:"total_pendapatan_fee"`
	SuccessRate  float64 `json:"success_rate_persen"`
}

type QuarterlyReportRow struct {
	MerchantID  string `json:"merchant_id"`
	Year        int    `json:"tahun"`
	Quarter     int    `json:"kuartal"`
	TotalTx     int64  `json:"total_sukses"`
	TotalGMV    int64  `json:"gmv_kuartalan"`
	TotalFee    int64  `json:"fee_kuartalan"`
}

type ReportRepository struct {
	replica *pgxpool.Pool
}

func NewReportRepository(replica *pgxpool.Pool) *ReportRepository {
	return &ReportRepository{replica: replica}
}

func (r *ReportRepository) GetMonthlyReport(ctx context.Context, merchantID string, year, month int) ([]MonthlyReportRow, error) {
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.FixedZone("WIB", 7*3600))
	end := start.AddDate(0, 1, 0)

	const q = `
		SELECT
			merchant_id,
			vendor_code,
			TO_CHAR(DATE_TRUNC('month', created_at AT TIME ZONE 'Asia/Jakarta'), 'YYYY-MM-DD') AS periode_bulan,
			COUNT(*) AS total_transaksi,
			COUNT(*) FILTER (WHERE status = 'SUCCESS') AS transaksi_sukses,
			COALESCE(SUM(amount) FILTER (WHERE status = 'SUCCESS'), 0) AS total_gmv_sukses,
			COALESCE(SUM(fee_amount) FILTER (WHERE status = 'SUCCESS'), 0) AS total_pendapatan_fee,
			ROUND(100.0 * COUNT(*) FILTER (WHERE status = 'SUCCESS') / NULLIF(COUNT(*), 0), 2)::float8 AS success_rate_persen
		FROM transaction.inbound
		WHERE merchant_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		GROUP BY merchant_id, vendor_code, DATE_TRUNC('month', created_at AT TIME ZONE 'Asia/Jakarta')
		ORDER BY total_gmv_sukses DESC`

	rows, err := r.replica.Query(ctx, q, merchantID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make([]MonthlyReportRow, 0, 4)
	for rows.Next() {
		var row MonthlyReportRow
		if err := rows.Scan(
			&row.MerchantID, &row.VendorCode, &row.PeriodMonth,
			&row.TotalTx, &row.SuccessTx, &row.TotalGMV, &row.TotalFee, &row.SuccessRate,
		); err != nil {
			return nil, err
		}
		res = append(res, row)
	}
	return res, rows.Err()
}

func (r *ReportRepository) GetQuarterlyReport(ctx context.Context, merchantID string, year, quarter int) ([]QuarterlyReportRow, error) {
	startMonth := time.Month((quarter-1)*3 + 1)
	start := time.Date(year, startMonth, 1, 0, 0, 0, 0, time.FixedZone("WIB", 7*3600))
	end := start.AddDate(0, 3, 0)

	const q = `
		SELECT
			merchant_id,
			EXTRACT(YEAR FROM created_at AT TIME ZONE 'Asia/Jakarta')::INT AS tahun,
			EXTRACT(QUARTER FROM created_at AT TIME ZONE 'Asia/Jakarta')::INT AS kuartal,
			COUNT(*) FILTER (WHERE status = 'SUCCESS') AS total_sukses,
			COALESCE(SUM(amount) FILTER (WHERE status = 'SUCCESS'), 0) AS gmv_kuartalan,
			COALESCE(SUM(fee_amount) FILTER (WHERE status = 'SUCCESS'), 0) AS fee_kuartalan
		FROM transaction.inbound
		WHERE merchant_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		GROUP BY merchant_id,
			EXTRACT(YEAR FROM created_at AT TIME ZONE 'Asia/Jakarta'),
			EXTRACT(QUARTER FROM created_at AT TIME ZONE 'Asia/Jakarta')`

	rows, err := r.replica.Query(ctx, q, merchantID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make([]QuarterlyReportRow, 0, 1)
	for rows.Next() {
		var row QuarterlyReportRow
		if err := rows.Scan(
			&row.MerchantID, &row.Year, &row.Quarter,
			&row.TotalTx, &row.TotalGMV, &row.TotalFee,
		); err != nil {
			return nil, err
		}
		res = append(res, row)
	}
	return res, rows.Err()
}
