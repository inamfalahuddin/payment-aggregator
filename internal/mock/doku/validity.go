package doku

import (
	"errors"
	"regexp"
	"strconv"
	"time"
)

const defaultValidity = "P30D" // DOKU: 30 days when validityPeriod is not sent

var durationPattern = regexp.MustCompile(`^P(?:(\d{1,4})D)?(?:T(?:(\d{1,5})H)?(?:(\d{1,6})M)?(?:(\d{1,7})S)?)?$`)

// parseValidity turns an ISO 8601 duration (PT24H) or date-time into the moment
// the QR expires. DOKU says only "ISO 8601 Format", so both are accepted.
func parseValidity(value string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		if !t.After(now) {
			return time.Time{}, errors.New("validityPeriod is in the past")
		}
		return t, nil
	}
	m := durationPattern.FindStringSubmatch(value)
	if m == nil {
		return time.Time{}, errors.New("validityPeriod is not ISO 8601")
	}
	var total time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if m[i+1] != "" {
			n, _ := strconv.Atoi(m[i+1]) // digits only, bounded by the pattern
			total += time.Duration(n) * unit
		}
	}
	if total <= 0 {
		return time.Time{}, errors.New("validityPeriod is empty")
	}
	return now.Add(total), nil
}
