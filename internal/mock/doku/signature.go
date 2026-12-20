package doku

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
)

// verifyTokenSignature checks SHA256withRSA(privateKey, clientID|timestamp).
func verifyTokenSignature(pub *rsa.PublicKey, clientID, timestamp, signature string) bool {
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(clientID + "|" + timestamp))
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil
}

// symmetricSignature is HMAC-SHA512(clientSecret, stringToSign), base64, where
// stringToSign = METHOD:path:accessToken:lowerhex(sha256(minify(body))):timestamp.
// DOKU does not name the output encoding; its sample value is base64.
func symmetricSignature(secret, method, path, token string, body []byte, timestamp string) (string, error) {
	var minified bytes.Buffer
	if err := json.Compact(&minified, body); err != nil {
		return "", err
	}
	sum := sha256.Sum256(minified.Bytes())
	toSign := strings.Join([]string{method, path, token, hex.EncodeToString(sum[:]), timestamp}, ":")
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(toSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// ParsePublicKey reads the PEM public key the merchant would register with DOKU.
func ParsePublicKey(data []byte) (*rsa.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("public key: no PEM block found")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("public key: not RSA")
	}
	return pub, nil
}
