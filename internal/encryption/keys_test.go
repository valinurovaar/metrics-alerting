package encryption

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
)

func writeKey(t *testing.T, data []byte) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func pemKey(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func TestLoadKeyFormats(t *testing.T) {
	key := testKeys(t).primary
	pkix, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"PKIX":  pemKey("PUBLIC KEY", pkix),
		"PKCS1": pemKey("RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(&key.PublicKey)),
	} {
		t.Run("public "+name, func(t *testing.T) {
			// Whitespace surrounding the single PEM block is harmless.
			data = append([]byte("\r\n\t "), data...)
			data = append(data, []byte(" \n\t")...)
			got, err := LoadPublicKey(writeKey(t, data))
			if err != nil {
				t.Fatal(err)
			}
			if got.N.Cmp(key.N) != 0 || got.E != key.E {
				t.Fatal("loaded public key differs from the original")
			}
		})
	}
	for name, data := range map[string][]byte{
		"PKCS8": pemKey("PRIVATE KEY", pkcs8),
		"PKCS1": pemKey("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key)),
	} {
		t.Run("private "+name, func(t *testing.T) {
			got, err := LoadPrivateKey(writeKey(t, data))
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(key) {
				t.Fatal("loaded private key differs from the original")
			}
			if got.Precomputed.Dp == nil || got.Precomputed.Dq == nil || got.Precomputed.Qinv == nil {
				t.Fatal("loaded private key has not been precomputed")
			}
			body := []byte("loaded key metrics")
			encrypted, err := Encrypt(&got.PublicKey, body)
			if err != nil {
				t.Fatal(err)
			}
			decrypted, err := Decrypt(got, encrypted)
			if err != nil || !bytes.Equal(body, decrypted) {
				t.Fatalf("round trip with loaded key = %q, %v", decrypted, err)
			}
		})
	}
}

func TestLoadKeysRejectMalformedFiles(t *testing.T) {
	key := testKeys(t).primary
	publicPEM := pemKey("RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(&key.PublicKey))
	for name, data := range map[string][]byte{
		"empty":                   nil,
		"not PEM":                 []byte("this is not a key"),
		"missing end":             []byte("-----BEGIN PUBLIC KEY-----\nAQID\n"),
		"invalid base64":          []byte("-----BEGIN PUBLIC KEY-----\n!@#$\n-----END PUBLIC KEY-----\n"),
		"leading garbage":         append([]byte("garbage\n"), publicPEM...),
		"trailing garbage":        append(bytes.Clone(publicPEM), []byte("garbage\n")...),
		"multiple blocks":         append(bytes.Clone(publicPEM), publicPEM...),
		"skipped malformed block": append([]byte("-----BEGIN RSA PUBLIC KEY-----\n!@#$\n-----END RSA PUBLIC KEY-----\n"), publicPEM...),
		"PEM headers":             pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Headers: map[string]string{"Comment": "key"}, Bytes: x509.MarshalPKCS1PublicKey(&key.PublicKey)}),
		"encrypted PEM":           pemKey("ENCRYPTED PRIVATE KEY", []byte{1, 2, 3}),
	} {
		t.Run(name, func(t *testing.T) {
			filename := writeKey(t, data)
			if got, err := LoadPublicKey(filename); got != nil || err == nil {
				t.Fatalf("LoadPublicKey = %v, %v; want nil and error", got, err)
			}
			if got, err := LoadPrivateKey(filename); got != nil || err == nil {
				t.Fatalf("LoadPrivateKey = %v, %v; want nil and error", got, err)
			}
		})
	}
	for name, filename := range map[string]string{
		"missing file": filepath.Join(t.TempDir(), "missing.pem"),
		"directory":    t.TempDir(),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := LoadPublicKey(filename); got != nil || err == nil {
				t.Fatalf("LoadPublicKey = %v, %v; want nil and error", got, err)
			}
			if got, err := LoadPrivateKey(filename); got != nil || err == nil {
				t.Fatalf("LoadPrivateKey = %v, %v; want nil and error", got, err)
			}
		})
	}
}

func TestLoadKeysRejectWrongKinds(t *testing.T) {
	key := testKeys(t).primary
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaPublic, err := x509.MarshalPKIXPublicKey(&ecdsaKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaPrivate, err := x509.MarshalPKCS8PrivateKey(ecdsaKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"private role": pemKey("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key)),
		"ECDSA":        pemKey("PUBLIC KEY", ecdsaPublic),
		"bad PKIX":     pemKey("PUBLIC KEY", []byte{1, 2, 3}),
		"bad PKCS1":    pemKey("RSA PUBLIC KEY", []byte{1, 2, 3}),
		"wrong label":  pemKey("CERTIFICATE", []byte{1, 2, 3}),
		"weak RSA":     pemKey("RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(&rsa.PublicKey{N: big.NewInt(127), E: 65537})),
	} {
		t.Run("public "+name, func(t *testing.T) {
			if got, err := LoadPublicKey(writeKey(t, data)); got != nil || err == nil {
				t.Fatalf("LoadPublicKey = %v, %v; want nil and error", got, err)
			}
		})
	}
	for name, data := range map[string][]byte{
		"public role": pemKey("RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(&key.PublicKey)),
		"ECDSA":       pemKey("PRIVATE KEY", ecdsaPrivate),
		"bad PKCS8":   pemKey("PRIVATE KEY", []byte{1, 2, 3}),
		"bad PKCS1":   pemKey("RSA PRIVATE KEY", []byte{1, 2, 3}),
		"wrong label": pemKey("EC PRIVATE KEY", []byte{1, 2, 3}),
	} {
		t.Run("private "+name, func(t *testing.T) {
			if got, err := LoadPrivateKey(writeKey(t, data)); got != nil || err == nil {
				t.Fatalf("LoadPrivateKey = %v, %v; want nil and error", got, err)
			}
		})
	}
}
