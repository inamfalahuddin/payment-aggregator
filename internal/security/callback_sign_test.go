package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestSignCallback_MatchesManualHMAC(t *testing.T) {
	secret := []byte("merchant-secret")
	body := []byte(`{"callback_id":"abc"}`)
	const ts int64 = 1765350000

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("1765350000." + string(body)))
	want := hex.EncodeToString(mac.Sum(nil))

	if got := SignCallback(secret, ts, body); got != want {
		t.Fatalf("signature mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestSignCallback_TimestampIsPartOfSignature(t *testing.T) {
	secret := []byte("merchant-secret")
	body := []byte(`{}`)
	if SignCallback(secret, 1, body) == SignCallback(secret, 2, body) {
		t.Fatal("changing the timestamp must change the signature")
	}
}

func TestSignCallback_VerifiesWithExistingHelper(t *testing.T) {
	secret := []byte("merchant-secret")
	body := []byte(`{"x":1}`)
	sig := SignCallback(secret, 42, body)
	if !VerifyHMACSHA256Hex(secret, []byte("42."+string(body)), sig) {
		t.Fatal("signature must verify with VerifyHMACSHA256Hex over timestamp.body")
	}
}
