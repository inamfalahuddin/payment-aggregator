package security

import (
	"strconv"
)

// SignCallback returns the hex HMAC-SHA256 of "<unix timestamp>.<body>" with the merchant's
// callback secret. Merchants recompute it to check that a notification is genuine and fresh.
func SignCallback(secret []byte, timestamp int64, body []byte) string {
	payload := make([]byte, 0, len(body)+24)
	payload = strconv.AppendInt(payload, timestamp, 10)
	payload = append(payload, '.')
	payload = append(payload, body...)
	return ComputeHMACSHA256Hex(secret, payload)
}
