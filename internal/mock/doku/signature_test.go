package doku

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
)

func TestResponseCode(t *testing.T) {
	if got := responseCode(401, svcToken, "00"); got != "4017300" {
		t.Fatalf("responseCode = %s, want 4017300", got)
	}
}

func TestVerifyTokenSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const ts = "2026-12-20T10:00:00+07:00"
	digest := sha256.Sum256([]byte("CLIENT|" + ts))
	raw, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(raw)
	if !verifyTokenSignature(&key.PublicKey, "CLIENT", ts, sig) {
		t.Error("valid signature rejected")
	}
	if verifyTokenSignature(&key.PublicKey, "OTHER", ts, sig) {
		t.Error("signature for another client accepted")
	}
	if verifyTokenSignature(&key.PublicKey, "CLIENT", ts, "%%%") {
		t.Error("non-base64 signature accepted")
	}
}

func TestSymmetricSignature_IgnoresFormattingButNotStringSpaces(t *testing.T) {
	sign := func(body string) string {
		s, err := symmetricSignature("secret", "POST", "/p", "tok", []byte(body), "ts")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if sign(`{"a":"x"}`) != sign("{\n  \"a\": \"x\"\n}") {
		t.Error("formatting whitespace must not change the signature")
	}
	if sign(`{"a":"x"}`) == sign(`{"a":"  x"}`) {
		t.Error("spaces inside a string value must change the signature")
	}
	if _, err := symmetricSignature("secret", "POST", "/p", "tok", []byte("{"), "ts"); err == nil {
		t.Error("invalid JSON must return an error")
	}
}

func TestParsePublicKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePublicKey(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil || !got.Equal(&key.PublicKey) {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	if _, err := ParsePublicKey([]byte("not pem")); err == nil {
		t.Error("non-PEM input must be rejected")
	}
}
