package vendor

import (
	"net/http"

	"payment-aggregator/internal/domain"
)

// RejectionError classifies a 4xx answer to a create-payment call. 401 and 403 mean the
// vendor refused our credentials: it made no payment, and the merchant cannot fix it, so
// the router may try the next vendor. Anything else is a fault in the request itself.
func RejectionError(status int) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return domain.ErrVendorUnavailable
	}
	return domain.ErrValidation
}
