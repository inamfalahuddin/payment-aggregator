package security_test

import (
	"testing"

	"payment-aggregator/internal/security"

	"github.com/stretchr/testify/require"
)

func TestHMACVerification(t *testing.T) {
	secret := []byte("super-secret-merchant-key")
	payload := []byte("POST:/v1/payments:1764840000:nonce-1:abc")
	sig := security.ComputeHMACSHA256Hex(secret, payload)

	require.True(t, security.VerifyHMACSHA256Hex(secret, payload, sig))
	require.False(t, security.VerifyHMACSHA256Hex(secret, []byte("tampered"), sig))
	require.False(t, security.VerifyHMACSHA256Hex(secret, payload, "invalid-hex"))
}

func TestAES256GCMRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	plain := []byte("xnd_development_secret_123")
	ct, err := security.EncryptAES256GCM(key, plain)
	require.NoError(t, err)
	require.NotEqual(t, plain, ct)

	got, err := security.DecryptAES256GCM(key, ct)
	require.NoError(t, err)
	require.Equal(t, plain, got)
}

func TestValidateWebhookURL(t *testing.T) {
	require.NoError(t, security.ValidateWebhookURL("https://merchant.example.com/hook", false))
	require.Error(t, security.ValidateWebhookURL("http://merchant.example.com/hook", false))
	require.NoError(t, security.ValidateWebhookURL("http://localhost:8081/hook", true))
}
