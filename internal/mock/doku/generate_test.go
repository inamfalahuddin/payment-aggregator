package doku

import (
	"strings"
	"testing"
	"time"
)

func TestToken_Contract(t *testing.T) {
	h := newHarness(t)
	r := h.getToken()
	r.want(t, "2007300", "Successful")
	wantKeys(t, r.body, "responseCode responseMessage accessToken tokenType expiresIn additionalInfo")
	if r.body["tokenType"] != "Bearer" || r.body["expiresIn"] != float64(900) {
		t.Errorf("token body = %v", r.body)
	}
	if r.header.Get("X-CLIENT-KEY") != "MOCK-CLIENT" || r.header.Get("X-TIMESTAMP") == "" {
		t.Errorf("response headers = %v", r.header)
	}
}

func TestToken_Rejections(t *testing.T) {
	h := newHarness(t)
	const body = `{"grantType":"client_credentials"}`
	cases := []struct{ header, value, message string }{
		{"X-CLIENT-KEY", "OTHER", "Unauthorized. Unknown Client"},
		{"X-TIMESTAMP", "yesterday", "Unauthorized. Unknown Client"},
		{"X-SIGNATURE", "AAAA", "Unauthorized. Signature"},
	}
	for _, c := range cases {
		hd := h.tokenHeaders()
		hd[c.header] = c.value
		h.send("POST", pathToken, body, hd).want(t, "4017300", c.message)
	}
	h.send("POST", pathToken, `{}`, h.tokenHeaders()).want(t, "4007302", "Invalid Mandatory Field (grantType)")
}

func TestGenerate_Contract(t *testing.T) {
	h := newHarness(t)
	r := h.post(pathGenerate, generateBody)
	r.want(t, "2004700", "Request has been processed successfully")
	wantKeys(t, r.body, "responseCode responseMessage referenceNo partnerReferenceNo qrContent terminalId additionalInfo")
	wantKeys(t, r.body["additionalInfo"], "validityPeriod postalCode feeType")
	if r.body["partnerReferenceNo"] != "TX-1" || r.body["terminalId"] != "TERM1" {
		t.Errorf("request values not echoed: %v", r.body)
	}
}

func TestGenerate_FieldValidation(t *testing.T) {
	h := newHarness(t)
	cases := []struct{ old, new, code, message string }{
		{`"partnerReferenceNo":"TX-1",`, ``, "4004702", "Invalid Mandatory Field (partnerReferenceNo)"},
		{`"TX-1"`, `"` + strings.Repeat("x", 65) + `"`, "4004701", "Invalid Field Format (partnerReferenceNo)"},
		{`"15000.00"`, `"15000"`, "4004701", "Invalid Field Format (amount.value)"},
		{`"15000.00"`, `15000`, "4004701", "Invalid Field Format (amount.value)"},
		{`"IDR"`, `"USD"`, "4004701", "Invalid Field Format (amount.currency)"},
		{`"TERM1"`, `"T1"`, "4004701", "Invalid Field Format (terminalId)"},
		{`"PT24H"`, `"24 hours"`, "4004701", "Invalid Field Format (validityPeriod)"},
		{`"12345"`, `"123456"`, "4004701", "Invalid Field Format (additionalInfo.postalCode)"},
		{`"feeType":"1"`, `"feeType":"2"`, "4004701", "Invalid Field Format (additionalInfo.feeType)"},
		{`"MOCK-MERCHANT"`, `"OTHER"`, "4044708", "Invalid Merchant"},
	}
	for _, c := range cases {
		body := strings.Replace(generateBody, c.old, c.new, 1)
		h.post(pathGenerate, body).want(t, c.code, c.message)
	}
}

func TestGenerate_HeaderChecks(t *testing.T) {
	h := newHarness(t)
	cases := []struct{ header, value, code, message string }{
		{"X-PARTNER-ID", "", "4004702", "Invalid Mandatory Field (X-PARTNER-ID)"},
		{"X-EXTERNAL-ID", "abc", "4004701", "Invalid Field Format (X-EXTERNAL-ID)"},
		{"CHANNEL-ID", "WEB", "4004701", "Invalid Field Format (CHANNEL-ID)"},
		{"X-TIMESTAMP", "now", "4004701", "Invalid Field Format (X-TIMESTAMP)"},
		{"X-PARTNER-ID", "OTHER", "4014700", "Unauthorized . Unknown Client"},
		{"Authorization", "Bearer nope", "4014701", "Access Token Invalid (B2B)"},
		{"X-SIGNATURE", "nope", "4014700", "Unauthorized . Signature Not Match"},
	}
	for _, c := range cases {
		hd := h.headers(pathGenerate, generateBody)
		hd[c.header] = c.value
		h.send("POST", pathGenerate, generateBody, hd).want(t, c.code, c.message)
	}
}

func TestGenerate_ExpiredToken(t *testing.T) {
	h := newHarness(t)
	h.now = h.now.Add(tokenTTL)
	h.post(pathGenerate, generateBody).want(t, "4014701", "Access Token Invalid (B2B)")
}

func TestGenerate_Duplicates(t *testing.T) {
	h := newHarness(t)
	hd := h.headers(pathGenerate, generateBody)
	h.send("POST", pathGenerate, generateBody, hd).want(t, "2004700", msgSuccess)
	// Same X-EXTERNAL-ID on the same day.
	h.send("POST", pathGenerate, generateBody, hd).want(t, "4094700", "Conflict")
	// New X-EXTERNAL-ID, but the partnerReferenceNo is taken.
	h.post(pathGenerate, generateBody).want(t, "4044718", "Inconsistent Request")
	// The next day the same X-EXTERNAL-ID may be used again.
	h.now = h.now.Add(24 * time.Hour)
	h.token = h.getToken().body["accessToken"].(string)
	body := strings.Replace(generateBody, "TX-1", "TX-2", 1)
	next := h.headers(pathGenerate, body)
	next["X-EXTERNAL-ID"] = hd["X-EXTERNAL-ID"]
	h.send("POST", pathGenerate, body, next).want(t, "2004700", msgSuccess)
}
