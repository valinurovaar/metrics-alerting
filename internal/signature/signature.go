// Package signature calculates and verifies HMAC-SHA256 signatures for HTTP
// message bodies exchanged by the metrics agent and server.
package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// Header is the HTTP header used to carry a hexadecimal HMAC-SHA256 signature.
const Header = "HashSHA256"

// Calculate returns the lowercase hex-encoded HMAC-SHA256 signature of value
// using key. It signs the exact bytes supplied, including any compression.
func Calculate(value []byte, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(value)
	return hex.EncodeToString(mac.Sum(nil))
}

// Valid reports whether received is a hexadecimal HMAC-SHA256 signature of value
// using key. It returns false for malformed hexadecimal input and compares the
// decoded signatures in constant time.
func Valid(value []byte, key, received string) bool {
	expected, err := hex.DecodeString(Calculate(value, key))
	if err != nil {
		return false
	}
	actual, err := hex.DecodeString(received)
	if err != nil {
		return false
	}
	return hmac.Equal(actual, expected)
}
