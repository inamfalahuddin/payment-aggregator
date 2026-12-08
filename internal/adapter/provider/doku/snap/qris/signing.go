package qris

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// wib is the timezone DOKU's SNAP timestamps are written in (+07:00).
var wib = time.FixedZone("WIB", 7*60*60)

// snapTimestamp formats the current time as X-TIMESTAMP: yyyy-MM-ddTHH:mm:ss+07:00.
func snapTimestamp(now time.Time) string {
	return now.In(wib).Format("2006-01-02T15:04:05-07:00")
}

// bodyDigest is Lowercase(HexEncode(SHA-256(body))). The body must be the exact
// bytes sent on the wire, so the signature matches what DOKU receives.
func bodyDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// stringToSign builds the value signed for the QRIS endpoints:
// HTTPMethod:EndpointUrl:AccessToken:Lowercase(HexEncode(SHA-256(minify(body)))):TimeStamp
func stringToSign(method, path, accessToken string, body []byte, timestamp string) string {
	return strings.Join([]string{method, path, accessToken, bodyDigest(body), timestamp}, ":")
}

// signQRIS computes X-SIGNATURE for the QRIS endpoints: HMAC-SHA512 keyed with
// the client secret over the string to sign, base64-encoded.
func signQRIS(clientSecret, method, path, accessToken string, body []byte, timestamp string) string {
	mac := hmac.New(sha512.New, []byte(clientSecret))
	mac.Write([]byte(stringToSign(method, path, accessToken, body, timestamp)))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// signTokenRequest computes X-SIGNATURE for the B2B access token request:
// SHA256withRSA with the merchant private key over clientID|timestamp, base64-encoded.
func signTokenRequest(key *rsa.PrivateKey, clientID, timestamp string) (string, error) {
	digest := sha256.Sum256([]byte(clientID + "|" + timestamp))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// parsePrivateKey accepts a PKCS#8 or PKCS#1 PEM RSA private key.
func parsePrivateKey(pemData []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, errors.New("private key: no PEM block found")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key: PKCS#8 key is not RSA")
		}
		return rsaKey, nil
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	return key, nil
}

// externalID returns a numeric X-EXTERNAL-ID derived from seed. DOKU requires it
// to be unique within a day. Deriving it from the transaction keeps a retried
// call on the same reference, so a duplicate is detected rather than doubled.
func externalID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return strconv.FormatUint(binary.BigEndian.Uint64(sum[:8]), 10)
}

// newRefundRef returns a partnerRefundNo. Each refund attempt gets a new one.
func newRefundRef(vendorRefID string, now time.Time) string {
	return externalID(vendorRefID + "|refund|" + strconv.FormatInt(now.UnixNano(), 10))
}
