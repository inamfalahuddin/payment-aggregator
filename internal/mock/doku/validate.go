package doku

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	amountPattern       = regexp.MustCompile(`^\d{1,16}\.00$`)
	numericPattern      = regexp.MustCompile(`^\d+$`)
	alphanumericPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	currencyPattern     = regexp.MustCompile(`^IDR$`)
	feeTypePattern      = regexp.MustCompile(`^1$`)
	serviceCodePattern  = regexp.MustCompile(`^47$`)
)

// rule describes one request field. Every field in DOKU's QRIS schemas is a
// string; a dot in name reads a nested object.
type rule struct {
	name     string
	required bool
	min, max int // characters; 0 means no limit
	pattern  *regexp.Regexp
}

// fields holds the validated values, keyed by rule name.
type fields map[string]string

// validate checks body against rules, in order, and returns the first failure.
func validate(body []byte, rules []rule) (fields, *apiError) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return nil, errFormat("body")
	}
	out := fields{}
	for _, r := range rules {
		value, present, isString := lookup(root, r.name)
		if present && !isString {
			return nil, errFormat(r.name)
		}
		if value == "" {
			if !r.required {
				continue
			}
			return nil, errMandatory(r.name)
		}
		n := utf8.RuneCountInString(value)
		if n < r.min || (r.max > 0 && n > r.max) || (r.pattern != nil && !r.pattern.MatchString(value)) {
			return nil, errFormat(r.name)
		}
		out[r.name] = value
	}
	return out, nil
}

// lookup reads a dotted name. A null or absent value is not present.
func lookup(root map[string]any, name string) (value string, present, isString bool) {
	var cur any = root
	for _, key := range strings.Split(name, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", true, false
		}
		if cur = obj[key]; cur == nil {
			return "", false, false
		}
	}
	s, ok := cur.(string)
	return s, true, ok
}
