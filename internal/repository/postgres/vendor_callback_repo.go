package postgres

import (
	"context"
	"fmt"

	"payment-aggregator/internal/domain"
)

// LogVendorCallback stores one callback from a vendor in the vendor's logs_callback table.
func (r *VendorCallLogRepository) LogVendorCallback(ctx context.Context, vendorCode string, l domain.VendorCallbackLog) error {
	schema, err := vendorSchema(vendorCode)
	if err != nil {
		return err
	}
	reqHeaders, err := headersJSON(l.RequestHeaders)
	if err != nil {
		return err
	}
	respHeaders, err := headersJSON(l.ResponseHeaders)
	if err != nil {
		return err
	}

	query := fmt.Sprintf(`
		INSERT INTO %s.logs_callback (
			vendor_ref_id, event_status, accepted, http_status, error_code, error_message,
			request_method, request_url, request_headers, request_body,
			response_headers, response_body, curl_command, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11::jsonb,$12,$13,$14)`, schema)

	// Same rule as logs_transaction: the body columns are NOT NULL, so nil becomes empty.
	reqBody, respBody := l.RequestBody, l.ResponseBody
	if reqBody == nil {
		reqBody = []byte{}
	}
	if respBody == nil {
		respBody = []byte{}
	}

	_, err = r.pool.Exec(ctx, query,
		l.VendorRefID, l.EventStatus, l.Accepted, l.HTTPStatus, l.ErrorCode, l.ErrorMessage,
		l.RequestMethod, l.RequestURL, reqHeaders, reqBody,
		respHeaders, respBody, l.CurlCommand, l.CreatedAt,
	)
	return err
}
