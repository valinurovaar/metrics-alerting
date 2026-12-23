package encryption

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// LoadPublicKey reads one unencrypted PEM RSA public key. PUBLIC KEY (PKIX) and
// RSA PUBLIC KEY (PKCS #1) encodings are supported. Other key types, PEM headers,
// additional blocks, non-whitespace surrounding data, and weak keys are rejected.
func LoadPublicKey(filename string) (*rsa.PublicKey, error) {
	block, err := readPEM(filename)
	if err != nil {
		return nil, err
	}
	var key *rsa.PublicKey
	switch block.Type {
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse public key: %w", err)
		}
		var ok bool
		key, ok = parsed.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("public key must be RSA")
		}
	case "RSA PUBLIC KEY":
		key, err = x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse RSA public key: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported public key PEM type %q", block.Type)
	}
	if err := checkPublicKey(key); err != nil {
		return nil, err
	}
	return key, nil
}

// LoadPrivateKey reads one unencrypted PEM RSA private key, validates it, and
// precomputes its RSA values before returning it. PRIVATE KEY (PKCS #8) and
// RSA PRIVATE KEY (PKCS #1) encodings are supported. Returned keys must remain
// immutable and can be shared by concurrent request handlers.
func LoadPrivateKey(filename string) (*rsa.PrivateKey, error) {
	block, err := readPEM(filename)
	if err != nil {
		return nil, err
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse private key: %w", err)
		}
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key must be RSA")
		}
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse RSA private key: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported private key PEM type %q", block.Type)
	}
	if err := checkPrivateKey(key); err != nil {
		return nil, err
	}
	if err := key.Validate(); err != nil {
		return nil, fmt.Errorf("validate RSA private key: %w", err)
	}
	key.Precompute()
	return key, nil
}

func readPEM(filename string) (*pem.Block, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read crypto key %q: %w", filename, err)
	}
	data = bytes.TrimSpace(data)
	block, rest := pem.Decode(data)
	if block == nil {
		return nil, errors.New("crypto key file contains no PEM key")
	}
	if !bytes.HasPrefix(data, []byte("-----BEGIN "+block.Type+"-----")) ||
		bytes.Count(data, []byte("-----BEGIN ")) != 1 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("crypto key file must contain one PEM block without extra data")
	}
	if len(block.Headers) != 0 || strings.Contains(block.Type, "ENCRYPTED") {
		return nil, errors.New("encrypted or header-bearing PEM keys are not supported")
	}
	return block, nil
}
