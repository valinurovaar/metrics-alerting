// Package encryption protects agent request bodies with RSA-OAEP and AES-256-GCM.
// RSA wraps a fresh symmetric key for each message; authenticated encryption
// protects the body without RSA's plaintext-size limit. Keys must be at least
// MinRSABits bits and must not be modified after being shared with callers.
//
// The versioned binary envelope contains "MTR1", a two-byte big-endian wrapped-key
// length, the RSA-OAEP encrypted key, and the GCM nonce/ciphertext/tag. The envelope
// header, including the wrapped key, is authenticated as GCM additional data.
package encryption

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// Header identifies encrypted HTTP request bodies.
	Header = "X-Encrypted"
	// Algorithm identifies the request-encryption scheme used by this package.
	Algorithm = "rsa-oaep-aes-256-gcm"
	// MinRSABits is the minimum accepted RSA modulus length.
	MinRSABits = 2048

	envelopeMagic = "MTR1"
	envelopeSize  = len(envelopeMagic) + 2
	sessionSize   = 32
	oaepLabel     = "metrics-alerting encryption v1"
)

// Encrypt protects plaintext with a fresh AES-256 key and random GCM nonce. It
// wraps that key with RSA-OAEP/SHA-256 using publicKey. The returned envelope owns
// its storage; plaintext and publicKey are not changed. Empty messages are valid.
func Encrypt(publicKey *rsa.PublicKey, plaintext []byte) ([]byte, error) {
	if err := checkPublicKey(publicKey); err != nil {
		return nil, err
	}
	session := make([]byte, sessionSize)
	if _, err := rand.Read(session); err != nil {
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	defer clear(session)
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, publicKey, session, []byte(oaepLabel))
	if err != nil {
		return nil, fmt.Errorf("wrap encryption key: %w", err)
	}
	aead, err := newAEAD(session)
	if err != nil {
		return nil, err
	}
	header := make([]byte, envelopeSize+len(wrapped))
	copy(header, envelopeMagic)
	binary.BigEndian.PutUint16(header[len(envelopeMagic):envelopeSize], uint16(len(wrapped)))
	copy(header[envelopeSize:], wrapped)
	sealed := aead.Seal(nil, nil, plaintext, header)
	return append(header, sealed...), nil
}

// Decrypt authenticates and decrypts an envelope created by Encrypt. It returns
// no plaintext on malformed, damaged, or incorrectly keyed input. The envelope
// and privateKey are not changed. Initialize and validate private keys with
// LoadPrivateKey before sharing them between request handlers.
func Decrypt(privateKey *rsa.PrivateKey, envelope []byte) ([]byte, error) {
	if err := checkPrivateKey(privateKey); err != nil {
		return nil, err
	}
	if len(envelope) < envelopeSize || !bytes.Equal(envelope[:len(envelopeMagic)], []byte(envelopeMagic)) {
		return nil, errors.New("invalid encryption envelope")
	}
	wrappedSize := int(binary.BigEndian.Uint16(envelope[len(envelopeMagic):envelopeSize]))
	if wrappedSize != privateKey.Size() || len(envelope)-envelopeSize < wrappedSize {
		return nil, errors.New("invalid wrapped encryption key length")
	}
	boundary := envelopeSize + wrappedSize
	session, err := rsa.DecryptOAEP(sha256.New(), nil, privateKey, envelope[envelopeSize:boundary], []byte(oaepLabel))
	if err != nil {
		return nil, fmt.Errorf("unwrap encryption key: %w", err)
	}
	defer clear(session)
	if len(session) != sessionSize {
		return nil, errors.New("invalid symmetric encryption key length")
	}
	aead, err := newAEAD(session)
	if err != nil {
		return nil, err
	}
	if len(envelope)-boundary < aead.Overhead() {
		return nil, errors.New("truncated encrypted body")
	}
	plaintext, err := aead.Open(nil, nil, envelope[boundary:], envelope[:boundary])
	if err != nil {
		return nil, fmt.Errorf("authenticate encrypted body: %w", err)
	}
	return plaintext, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create encryption cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("create authenticated encryption: %w", err)
	}
	return aead, nil
}

func checkPublicKey(key *rsa.PublicKey) error {
	if key == nil || key.N == nil || key.N.Sign() <= 0 || key.N.Bit(0) == 0 ||
		key.E < 3 || key.E%2 == 0 || key.E > 1<<31-1 {
		return errors.New("invalid RSA public key")
	}
	if key.N.BitLen() < MinRSABits {
		return fmt.Errorf("RSA key must contain at least %d bits", MinRSABits)
	}
	if key.Size() > 1<<16-1 {
		return errors.New("RSA key is too large for the encryption envelope")
	}
	return nil
}

func checkPrivateKey(key *rsa.PrivateKey) error {
	if key == nil {
		return errors.New("invalid RSA private key")
	}
	if err := checkPublicKey(&key.PublicKey); err != nil {
		return err
	}
	if key.D == nil || key.D.Sign() <= 0 || len(key.Primes) < 2 {
		return errors.New("invalid RSA private key")
	}
	for _, prime := range key.Primes {
		if prime == nil || prime.Sign() <= 0 {
			return errors.New("invalid RSA private key")
		}
	}
	return nil
}
