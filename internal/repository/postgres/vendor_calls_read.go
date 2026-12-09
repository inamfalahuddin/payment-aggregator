package postgres

import (
	"context"
	"fmt"
	"sort"

	"payment-aggregator/internal/domain"

	"github.com/google/uuid"
)

// vendorCallsLimit caps the attempts returned for one transaction.
const vendorCallsLimit = 50

// ListVendorCalls returns the logged vendor call attempts of one transaction across
// all vendors, newest first. Each vendor has its own logs_transaction table, so the
// query runs per vendor that has one. A vendor without a schema has no calls.
func (r *AdminQueryRepository) ListVendorCalls(ctx context.Context, txID uuid.UUID) ([]domain.VendorCallItem, error) {
	codes, err := r.vendorCodes(ctx)
	if err != nil {
		return nil, err
	}

	out := []domain.VendorCallItem{}
	for _, code := range codes {
		schema, err := vendorSchema(code)
		if err != nil {
			return nil, err
		}
		var exists bool
		if err := r.replica.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, schema+".logs_transaction").Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}

		q := fmt.Sprintf(`SELECT operation, attempt, status, COALESCE(http_status, 0), COALESCE(error_message, ''),
			retryable, COALESCE(latency_ms, 0), COALESCE(vendor_ref_id, ''), created_at,
			COALESCE(request_method, ''), COALESCE(request_url, ''), request_body, response_body, COALESCE(curl_command, '')
			FROM %s.logs_transaction
			WHERE transaction_id = $1
			ORDER BY created_at DESC
			LIMIT %d`, schema, vendorCallsLimit)
		rows, err := r.replica.Query(ctx, q, txID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var it domain.VendorCallItem
			var reqBody, resBody []byte
			if err := rows.Scan(&it.Operation, &it.Attempt, &it.Status, &it.HTTPStatus, &it.ErrorMessage,
				&it.Retryable, &it.LatencyMs, &it.VendorRefID, &it.CreatedAt,
				&it.RequestMethod, &it.RequestURL, &reqBody, &resBody, &it.CurlCommand); err != nil {
				rows.Close()
				return nil, err
			}
			it.Vendor = code
			it.RequestBody = string(reqBody)
			it.ResponseBody = string(resBody)
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *AdminQueryRepository) vendorCodes(ctx context.Context) ([]string, error) {
	rows, err := r.replica.Query(ctx, `SELECT code FROM vendors ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var codes []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		codes = append(codes, c)
	}
	return codes, rows.Err()
}
