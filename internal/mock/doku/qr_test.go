package doku

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCRC16_StandardCheckValue(t *testing.T) {
	if got := crc16("123456789"); got != 0x29B1 {
		t.Fatalf("crc16 = %04X, want 29B1", got)
	}
}

func TestBuildQRContent(t *testing.T) {
	qr := buildQRContent("20261220100000000001", "TERM1", "12345", "15000.00")
	if !strings.HasPrefix(qr, "000201010212") {
		t.Errorf("not a dynamic EMV QR: %s", qr)
	}
	for _, want := range []string{"5303360", "540815000.00", "ID.DOKU.MOCK"} {
		if !strings.Contains(qr, want) {
			t.Errorf("%q missing from %s", want, qr)
		}
	}
	body, crc := qr[:len(qr)-4], qr[len(qr)-4:]
	if want := fmt.Sprintf("%04X", crc16(body)); crc != want {
		t.Errorf("crc = %s, want %s", crc, want)
	}
	if len(qr) > 512 {
		t.Errorf("length %d exceeds DOKU's 512 limit", len(qr))
	}
}

func TestParseValidity(t *testing.T) {
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	ok := map[string]time.Time{
		"PT24H":                     now.Add(24 * time.Hour),
		"P30D":                      now.Add(720 * time.Hour),
		"P1DT2H3M4S":                now.Add(26*time.Hour + 3*time.Minute + 4*time.Second),
		"2026-12-20T11:00:00+07:00": now.Add(time.Hour),
	}
	for in, want := range ok {
		if got, err := parseValidity(in, now); err != nil || !got.Equal(want) {
			t.Errorf("%s -> %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "P", "PT", "PT0S", "24H", "2020-01-01T00:00:00Z"} {
		if _, err := parseValidity(in, now); err == nil {
			t.Errorf("%q must be rejected", in)
		}
	}
}
