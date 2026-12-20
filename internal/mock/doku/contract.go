// Package doku is a stand-in for DOKU's SNAP QRIS API, for local development
// and tests. Paths, field names, limits and error messages follow
// https://docs.doku.com/developers/accept-payments/direct-api/snap/integration-guide/qris
package doku

import (
	"encoding/json"
	"net/http"
	"strconv"
)

const (
	pathToken    = "/authorization/v1/access-token/b2b"
	pathGenerate = "/snap-adapter/b2b/v1.0/qr/qr-mpm-generate"
	pathQuery    = "/snap-adapter/b2b/v1.0/qr/qr-mpm-query"
	pathRefund   = "/snap-adapter/b2b/v1.0/qr/qr-mpm-refund"
	pathExpire   = "/snap-adapter/b2b/v1.0/qr/qr-expire"
)

// Service codes are the two digits in the middle of responseCode. DOKU documents
// 73 (token) and 47 (QRIS). It writes the others as "XX", so 51, 77 and 78 are
// the national SNAP numbers: an assumption, kept in this one place.
const (
	svcToken    = "73"
	svcGenerate = "47"
	svcQuery    = "51"
	svcExpire   = "77"
	svcRefund   = "78"
)

// latestTransactionStatus values from DOKU's SNAP notification page.
const (
	statusSuccess  = "00"
	statusPending  = "03"
	statusRefunded = "04"
	statusCanceled = "05"
	statusFailed   = "06"
)

var statusDesc = map[string]string{
	statusSuccess:  "Success",
	statusPending:  "Pending",
	statusRefunded: "Refunded",
	statusCanceled: "Canceled",
	statusFailed:   "Failed",
}

const (
	msgSuccess      = "Request has been processed successfully"
	msgTokenSuccess = "Successful"
)

// apiError is one row of DOKU's "HTTP status and case code" table.
type apiError struct {
	HTTP    int
	Case    string
	Message string
}

func errFormat(field string) *apiError {
	return &apiError{http.StatusBadRequest, "01", "Invalid Field Format (" + field + ")"}
}

func errMandatory(field string) *apiError {
	return &apiError{http.StatusBadRequest, "02", "Invalid Mandatory Field (" + field + ")"}
}

var (
	errSignature      = &apiError{http.StatusUnauthorized, "00", "Unauthorized . Signature Not Match"}
	errUnknownClient  = &apiError{http.StatusUnauthorized, "00", "Unauthorized . Unknown Client"}
	errAccessToken    = &apiError{http.StatusUnauthorized, "01", "Access Token Invalid (B2B)"}
	errNotPermitted   = &apiError{http.StatusForbidden, "15", "Transaction Not Permitted"}
	errAmountLimit    = &apiError{http.StatusForbidden, "02", "Exceeds Transaction Amount Limit"}
	errTxNotFound     = &apiError{http.StatusNotFound, "01", "Transaction Not Found"}
	errQRNotFound     = &apiError{http.StatusNotFound, "01", "QR Transaction Not Found"}
	errMerchant       = &apiError{http.StatusNotFound, "08", "Invalid Merchant"}
	errInconsistent   = &apiError{http.StatusNotFound, "18", "Inconsistent Request"}
	errConflict       = &apiError{http.StatusConflict, "00", "Conflict"}
	errQRExpired      = &apiError{http.StatusBadRequest, "00", "QR is Expired"}
	errTokenClient    = &apiError{http.StatusUnauthorized, "00", "Unauthorized. Unknown Client"}
	errTokenSignature = &apiError{http.StatusUnauthorized, "00", "Unauthorized. Signature"}
)

type result struct {
	ResponseCode    string `json:"responseCode"`
	ResponseMessage string `json:"responseMessage"`
}

type amount struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

// responseCode is HTTP status (3) + service code (2) + case code (2).
func responseCode(status int, service, caseCode string) string {
	return strconv.Itoa(status) + service + caseCode
}

func success(service string) result {
	return result{responseCode(http.StatusOK, service, "00"), msgSuccess}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, service string, e *apiError) {
	writeJSON(w, e.HTTP, result{responseCode(e.HTTP, service, e.Case), e.Message})
}
