package encryption

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/big"
	"sync"
	"testing"
)

type keyPair struct {
	primary *rsa.PrivateKey
	other   *rsa.PrivateKey
}

var sharedTestKeys = sync.OnceValues(func() (keyPair, error) {
	primary, err := rsa.GenerateKey(rand.Reader, MinRSABits)
	if err != nil {
		return keyPair{}, err
	}
	other, err := rsa.GenerateKey(rand.Reader, MinRSABits)
	return keyPair{primary: primary, other: other}, err
})

func testKeys(t *testing.T) keyPair {
	t.Helper()
	keys, err := sharedTestKeys()
	if err != nil {
		t.Fatalf("generate test RSA keys: %v", err)
	}
	return keys
}

func TestEncryptDecrypt(t *testing.T) {
	key := testKeys(t).primary
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{name: "empty"},
		{name: "JSON", body: []byte(`[{"id":"Alloc","type":"gauge","value":8192}]`)},
		{name: "larger than RSA plaintext limit", body: bytes.Repeat([]byte("metric\x00\xff"), 32768)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := bytes.Clone(tc.body)
			encrypted, err := Encrypt(&key.PublicKey, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(tc.body, before) {
				t.Fatal("Encrypt modified plaintext")
			}
			if got := int(binary.BigEndian.Uint16(encrypted[4:6])); got != key.Size() {
				t.Fatalf("wrapped key length = %d, want %d", got, key.Size())
			}
			if !bytes.HasPrefix(encrypted, []byte("MTR1")) {
				t.Fatal("missing supported envelope version")
			}
			beforeEncrypted := bytes.Clone(encrypted)
			decrypted, err := Decrypt(key, encrypted)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(decrypted, tc.body) {
				t.Fatal("decrypted body does not match plaintext")
			}
			if !bytes.Equal(encrypted, beforeEncrypted) {
				t.Fatal("Decrypt modified envelope")
			}
		})
	}
}

func TestEncryptUsesFreshRandomness(t *testing.T) {
	key := testKeys(t).primary
	plaintext := []byte("the same metrics batch")
	first, err := Encrypt(&key.PublicKey, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Encrypt(&key.PublicKey, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("repeated messages must have distinct encrypted envelopes")
	}
}

func TestDecryptRejectsDamagedEnvelopes(t *testing.T) {
	keys := testKeys(t)
	encrypted, err := Encrypt(&keys.primary.PublicKey, []byte("a metrics batch with a body"))
	if err != nil {
		t.Fatal(err)
	}
	boundary := envelopeSize + keys.primary.Size()
	cases := map[string][]byte{
		"plaintext":         []byte(`[{"id":"Alloc"}]`),
		"truncated key":     encrypted[:boundary-1],
		"missing body":      encrypted[:boundary],
		"truncated nonce":   encrypted[:boundary+11],
		"truncated tag":     encrypted[:boundary+27],
		"truncated message": encrypted[:len(encrypted)-1],
		"extra data":        append(bytes.Clone(encrypted), 0),
	}
	for size := 0; size < envelopeSize; size++ {
		cases[fmt.Sprintf("short header %d", size)] = encrypted[:size]
	}
	for _, tc := range []struct {
		name  string
		index int
	}{
		{name: "unsupported version", index: 3},
		{name: "modified wrapped key", index: envelopeSize + 17},
		{name: "modified nonce", index: boundary},
		{name: "modified ciphertext", index: boundary + 12},
		{name: "modified tag", index: len(encrypted) - 1},
	} {
		corrupt := bytes.Clone(encrypted)
		corrupt[tc.index] ^= 0x80
		cases[tc.name] = corrupt
	}
	for _, size := range []uint16{0, 1, 255, 257, 65535} {
		corrupt := bytes.Clone(encrypted)
		binary.BigEndian.PutUint16(corrupt[4:6], size)
		cases[fmt.Sprintf("wrong wrapped key length %d", size)] = corrupt
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Decrypt(keys.primary, data)
			if err == nil || got != nil {
				t.Fatalf("Decrypt damaged envelope = %x, %v; want nil and error", got, err)
			}
		})
	}
	t.Run("different private key", func(t *testing.T) {
		got, err := Decrypt(keys.other, encrypted)
		if err == nil || got != nil {
			t.Fatalf("Decrypt with foreign key = %x, %v; want nil and error", got, err)
		}
	})
}

func TestDecryptRejectsInvalidSessionKey(t *testing.T) {
	key := testKeys(t).primary
	// An otherwise decryptable OAEP value must not downgrade the AES key size.
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &key.PublicKey, make([]byte, 16), []byte(oaepLabel))
	if err != nil {
		t.Fatal(err)
	}
	envelope := make([]byte, envelopeSize+len(wrapped))
	copy(envelope, envelopeMagic)
	binary.BigEndian.PutUint16(envelope[4:6], uint16(len(wrapped)))
	copy(envelope[envelopeSize:], wrapped)
	if got, err := Decrypt(key, envelope); got != nil || err == nil {
		t.Fatalf("Decrypt with a 128-bit session key = %x, %v; want nil and error", got, err)
	}
}

func TestDecryptAuthenticatesHeader(t *testing.T) {
	key := testKeys(t).primary
	session := bytes.Repeat([]byte{7}, 32)
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &key.PublicKey, session, []byte(oaepLabel))
	if err != nil {
		t.Fatal(err)
	}
	header := make([]byte, envelopeSize+len(wrapped))
	copy(header, envelopeMagic)
	binary.BigEndian.PutUint16(header[4:6], uint16(len(wrapped)))
	copy(header[envelopeSize:], wrapped)
	block, err := aes.NewCipher(session)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	// A valid ciphertext with unauthenticated framing is not a valid envelope.
	envelope := append(header, aead.Seal(nil, nil, []byte("metrics"), nil)...)
	if got, err := Decrypt(key, envelope); got != nil || err == nil {
		t.Fatalf("Decrypt without authenticated header = %x, %v; want nil and error", got, err)
	}
}

func TestEncryptRejectsInvalidPublicKeys(t *testing.T) {
	key := testKeys(t).primary
	negative := new(big.Int).Neg(key.N)
	even := new(big.Int).Sub(key.N, big.NewInt(1))
	tooLarge := new(big.Int).Lsh(big.NewInt(1), 65535*8)
	tooLarge.SetBit(tooLarge, 0, 1)
	for name, publicKey := range map[string]*rsa.PublicKey{
		"nil":               nil,
		"nil modulus":       {E: 65537},
		"zero modulus":      {N: new(big.Int), E: 65537},
		"negative modulus":  {N: negative, E: 65537},
		"even modulus":      {N: even, E: 65537},
		"weak RSA":          {N: big.NewInt(127), E: 65537},
		"zero exponent":     {N: key.N},
		"small exponent":    {N: key.N, E: 1},
		"even exponent":     {N: key.N, E: 4},
		"oversized modulus": {N: tooLarge, E: 65537},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Encrypt(publicKey, []byte("metrics")); got != nil || err == nil {
				t.Fatalf("Encrypt invalid key = %x, %v; want nil and error", got, err)
			}
		})
	}
}

func TestDecryptRejectsInvalidPrivateKeys(t *testing.T) {
	key := testKeys(t).primary
	encrypted, err := Encrypt(&key.PublicKey, []byte("metrics"))
	if err != nil {
		t.Fatal(err)
	}
	for name, privateKey := range map[string]*rsa.PrivateKey{
		"nil":           nil,
		"empty":         {},
		"missing D":     {PublicKey: key.PublicKey, Primes: key.Primes},
		"zero D":        {PublicKey: key.PublicKey, D: new(big.Int), Primes: key.Primes},
		"missing prime": {PublicKey: key.PublicKey, D: key.D, Primes: []*big.Int{key.Primes[0]}},
		"nil prime":     {PublicKey: key.PublicKey, D: key.D, Primes: []*big.Int{key.Primes[0], nil}},
		"zero prime":    {PublicKey: key.PublicKey, D: key.D, Primes: []*big.Int{key.Primes[0], new(big.Int)}},
		"invalid D":     {PublicKey: key.PublicKey, D: big.NewInt(1), Primes: key.Primes},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Decrypt(privateKey, encrypted); got != nil || err == nil {
				t.Fatalf("Decrypt invalid key = %x, %v; want nil and error", got, err)
			}
		})
	}
}

func TestSharedKeyConcurrentRoundTrip(t *testing.T) {
	key := testKeys(t).primary
	for index := 0; index < 8; index++ {
		t.Run(fmt.Sprintf("request %d", index), func(t *testing.T) {
			t.Parallel()
			plaintext := []byte(fmt.Sprintf("request %d", index))
			encrypted, err := Encrypt(&key.PublicKey, plaintext)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Decrypt(key, encrypted)
			if err != nil || !bytes.Equal(got, plaintext) {
				t.Fatalf("concurrent round trip = %q, %v", got, err)
			}
		})
	}
}
