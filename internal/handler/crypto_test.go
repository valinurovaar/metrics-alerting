package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"

	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/signature"
	"metrics-alerting/internal/storage"
)

var cryptoTestKeys struct {
	once sync.Once
	keys [2]*rsa.PrivateKey
	err  error
}

func cryptoTestKey(t *testing.T, index int) *rsa.PrivateKey {
	t.Helper()
	cryptoTestKeys.once.Do(func() {
		for i := range cryptoTestKeys.keys {
			cryptoTestKeys.keys[i], cryptoTestKeys.err = rsa.GenerateKey(rand.Reader, 2048)
			if cryptoTestKeys.err != nil {
				return
			}
			cryptoTestKeys.keys[i].Precompute()
		}
	})
	if cryptoTestKeys.err != nil {
		t.Fatal(cryptoTestKeys.err)
	}
	return cryptoTestKeys.keys[index]
}

type cryptoTrackedBody struct {
	io.Reader
	closed bool
}

func (b *cryptoTrackedBody) Close() error {
	b.closed = true
	return nil
}

type cryptoReadError struct{}

func (cryptoReadError) Read([]byte) (int, error) {
	return 0, errors.New("underlying request read failed")
}

func TestDecryptMiddlewarePassesUnmarkedRequests(t *testing.T) {
	key := cryptoTestKey(t, 0)
	body := &cryptoTrackedBody{Reader: strings.NewReader("plain request")}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Body = body
	req.Header.Set("Content-Type", "text/plain")
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Body != body || body.closed {
			t.Error("unmarked request body was replaced or closed")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "plain request" {
			t.Errorf("plain request body = %q, %v", data, err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	DecryptMiddleware(key)(next).ServeHTTP(response, req)
	if !called || response.Code != http.StatusNoContent {
		t.Errorf("unmarked request called/status = %t/%d, want true/204", called, response.Code)
	}
}

func TestDecryptMiddlewareRestoresBodyAndMetadata(t *testing.T) {
	key := cryptoTestKey(t, 0)
	plaintext := cryptoCompressed(t, []byte(`{"value":42}`))
	ciphertext := cryptoEncrypted(t, key, plaintext)
	body := &cryptoTrackedBody{Reader: bytes.NewReader(ciphertext)}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Body = body
	req.ContentLength = -1
	req.TransferEncoding = []string{"chunked"}
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(ciphertext)), nil }
	req.Header.Set(encryption.Header, encryption.Algorithm)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Transfer-Encoding", "chunked")
	req.Header.Set("Content-Length", "99999")
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if !body.closed {
			t.Error("encrypted body was not closed before the next handler")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(data, plaintext) {
			t.Errorf("decrypted body = %q, %v, want compressed plaintext", data, err)
		}
		if r.ContentLength != int64(len(plaintext)) || r.Header.Get("Content-Length") != strconv.Itoa(len(plaintext)) {
			t.Errorf("decrypted length field/header = %d/%q", r.ContentLength, r.Header.Get("Content-Length"))
		}
		if r.Header.Get(encryption.Header) != "" || len(r.TransferEncoding) != 0 || r.Header.Get("Transfer-Encoding") != "" || r.GetBody != nil {
			t.Error("encrypted-body metadata was retained after decryption")
		}
		if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("logical content type or compression metadata was changed")
		}
		_, _ = w.Write([]byte("plain response"))
	})
	response := httptest.NewRecorder()
	DecryptMiddleware(key)(next).ServeHTTP(response, req)
	if !called || response.Code != http.StatusOK || response.Body.String() != "plain response" {
		t.Errorf("decrypted request called/status/response = %t/%d/%q", called, response.Code, response.Body.String())
	}
}

func TestDecryptMiddlewareRejectsInvalidRequests(t *testing.T) {
	key := cryptoTestKey(t, 0)
	ciphertext := cryptoEncrypted(t, key, []byte("payload"))
	tampered := append([]byte(nil), ciphertext...)
	tampered[len(tampered)-1] ^= 1
	for _, test := range []struct {
		name      string
		key       *rsa.PrivateKey
		algorithm string
		data      []byte
		nilBody   bool
		readError bool
	}{
		{name: "wrong key", key: cryptoTestKey(t, 1), algorithm: encryption.Algorithm, data: ciphertext},
		{name: "tampered", key: key, algorithm: encryption.Algorithm, data: tampered},
		{name: "truncated", key: key, algorithm: encryption.Algorithm, data: ciphertext[:len(ciphertext)-1]},
		{name: "plain bytes marked encrypted", key: key, algorithm: encryption.Algorithm, data: []byte("payload")},
		{name: "empty encrypted body", key: key, algorithm: encryption.Algorithm},
		{name: "empty algorithm", key: key, data: ciphertext},
		{name: "unknown algorithm", key: key, algorithm: "unsupported", data: ciphertext},
		{name: "missing body", key: key, algorithm: encryption.Algorithm, nilBody: true},
		{name: "read failure", key: key, algorithm: encryption.Algorithm, readError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := &cryptoTrackedBody{Reader: bytes.NewReader(test.data)}
			if test.readError {
				body.Reader = cryptoReadError{}
			}
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.Body = body
			if test.nilBody {
				req.Body = nil
				req.Method = http.MethodGet
			}
			req.Header.Set(encryption.Header, test.algorithm)
			called := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
			response := httptest.NewRecorder()
			DecryptMiddleware(test.key)(next).ServeHTTP(response, req)
			if called || response.Code != http.StatusBadRequest {
				t.Errorf("invalid encrypted request called/status = %t/%d, want false/400", called, response.Code)
			}
			if response.Body.String() != "invalid encrypted request\n" {
				t.Errorf("error response disclosed decryption details: %q", response.Body.String())
			}
			if !test.nilBody && !body.closed {
				t.Error("rejected encrypted request body was not closed")
			}
		})
	}
}

func TestEncryptedBatchPreservesHashAndGzipPipeline(t *testing.T) {
	const signingKey = "shared signing key"
	key := cryptoTestKey(t, 0)
	stor := storage.NewMemStorage()
	server := NewMetricsServer(stor, zap.NewNop())
	server.SetCryptoKey(key)
	server.SetKey(signingKey)
	plaintext := cryptoCompressed(t, []byte(`[{"id":"Alloc","type":"gauge","value":1.5},{"id":"PollCount","type":"counter","delta":2}]`))
	ciphertext := cryptoEncrypted(t, key, plaintext)
	req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(ciphertext))
	req.Header.Set(encryption.Header, encryption.Algorithm)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set(signature.Header, signature.Calculate(ciphertext, signingKey))
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("encrypted batch status/body = %d/%s", response.Code, response.Body)
	}
	metric, found, err := stor.GetMetric(context.Background(), "PollCount", model.Counter)
	if err != nil || !found || metric.Delta == nil || *metric.Delta != 2 {
		t.Fatalf("encrypted counter = %+v, %t, %v", metric, found, err)
	}
	metric, found, err = stor.GetMetric(context.Background(), "Alloc", model.Gauge)
	if err != nil || !found || metric.Value == nil || *metric.Value != 1.5 {
		t.Fatalf("encrypted gauge = %+v, %t, %v", metric, found, err)
	}
	if response.Header().Get("Content-Encoding") != "gzip" || response.Header().Get(encryption.Header) != "" {
		t.Fatalf("response has unexpected encoding: %v", response.Header())
	}
	if !signature.Valid(response.Body.Bytes(), signingKey, response.Header().Get(signature.Header)) {
		t.Error("response signature does not cover the compressed wire bytes")
	}
	reader, err := gzip.NewReader(bytes.NewReader(response.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "{}" {
		t.Errorf("decompressed response = %q, %v", data, err)
	}
}

func TestEncryptedBatchRejectsWrongSignatureBeforeDecryption(t *testing.T) {
	const signingKey = "shared signing key"
	key := cryptoTestKey(t, 0)
	stor := storage.NewMemStorage()
	server := NewMetricsServer(stor, zap.NewNop())
	server.SetCryptoKey(key)
	server.SetKey(signingKey)
	plaintext := cryptoCompressed(t, []byte(`[{"id":"PollCount","type":"counter","delta":2}]`))
	ciphertext := cryptoEncrypted(t, key, plaintext)
	req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(ciphertext))
	req.Header.Set(encryption.Header, encryption.Algorithm)
	req.Header.Set("Content-Encoding", "gzip")
	// This signature would be accepted if verification ran after decryption.
	req.Header.Set(signature.Header, signature.Calculate(plaintext, signingKey))
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest || response.Body.String() != "invalid request hash\n" {
		t.Errorf("wrong signature status/body = %d/%q", response.Code, response.Body.String())
	}
	all, err := stor.GetAllMetrics(context.Background())
	if err != nil || len(all) != 0 {
		t.Errorf("invalid signature changed storage: %v, %v", all, err)
	}
}

func TestInvalidEncryptedBatchDoesNotChangeStorage(t *testing.T) {
	key := cryptoTestKey(t, 0)
	for _, test := range []struct {
		name string
		body []byte
		want string
	}{
		{name: "invalid envelope", body: []byte("not encrypted"), want: "invalid encrypted request\n"},
		{name: "invalid compressed payload", body: cryptoEncrypted(t, key, []byte("not gzip")), want: "invalid gzip body\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stor := storage.NewMemStorage()
			server := NewMetricsServer(stor, zap.NewNop())
			server.SetCryptoKey(key)
			req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(test.body))
			req.Header.Set(encryption.Header, encryption.Algorithm)
			req.Header.Set("Content-Encoding", "gzip")
			response := httptest.NewRecorder()
			server.Routes().ServeHTTP(response, req)
			if response.Code != http.StatusBadRequest || response.Body.String() != test.want {
				t.Errorf("invalid encrypted batch status/body = %d/%q", response.Code, response.Body.String())
			}
			all, err := stor.GetAllMetrics(context.Background())
			if err != nil || len(all) != 0 {
				t.Errorf("invalid encrypted batch changed storage: %v, %v", all, err)
			}
		})
	}
}

func TestUpdateBodySizeBoundary(t *testing.T) {
	router := NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()
	data := bytes.Repeat([]byte(" "), maxRequestBytes+1)
	copy(data, `{"id":"Alloc","type":"gauge","value":42}`)
	for _, test := range []struct{ size, want int }{
		{maxRequestBytes, http.StatusOK},
		{maxRequestBytes + 1, http.StatusRequestEntityTooLarge},
	} {
		req := httptest.NewRequest(http.MethodPost, "/update/", bytes.NewReader(data[:test.size]))
		req.ContentLength = -1
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != test.want {
			t.Errorf("body of %d bytes: status = %d, want %d", test.size, response.Code, test.want)
		}
	}
}

func TestRoutesLimitRequestBodies(t *testing.T) {
	body := bytes.Repeat([]byte(" "), maxRequestBytes+2)
	for _, test := range []struct {
		name                string
		sign, encrypt, gzip bool
	}{
		{name: "plain"},
		{name: "hash", sign: true},
		{name: "encrypted", encrypt: true},
		{name: "decompressed", gzip: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := NewMetricsServer(storage.NewMemStorage(), zap.NewNop())
			data := body
			if test.gzip {
				data = cryptoCompressed(t, body)
			}
			reader := bytes.NewReader(data)
			req := httptest.NewRequest(http.MethodPost, "/updates/", reader)
			req.ContentLength = -1
			if test.sign {
				server.SetKey("secret")
			}
			if test.encrypt {
				server.SetCryptoKey(cryptoTestKey(t, 0))
				req.Header.Set(encryption.Header, encryption.Algorithm)
			}
			if test.gzip {
				req.Header.Set("Content-Encoding", "gzip")
			}
			response := httptest.NewRecorder()
			server.Routes().ServeHTTP(response, req)
			if response.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413: %s", response.Code, response.Body)
			}
			if !test.gzip && reader.Len() == 0 {
				t.Error("read past the byte needed to detect overflow")
			}
		})
	}
}

func TestRoutesSkipDecryptionWithoutKey(t *testing.T) {
	server := NewMetricsServer(storage.NewMemStorage(), zap.NewNop())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(encryption.Header, encryption.Algorithm)
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status without private key = %d, want 200", response.Code)
	}
}

func TestCryptoEnabledServerAcceptsPlainRequests(t *testing.T) {
	stor := storage.NewMemStorage()
	server := NewMetricsServer(stor, zap.NewNop())
	server.SetCryptoKey(cryptoTestKey(t, 0))
	router := server.Routes()
	request := httptest.NewRequest(http.MethodPost, "/update/", strings.NewReader(`{"id":"Alloc","type":"gauge","value":42}`))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("plain update with configured private key status = %d", response.Code)
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Alloc") {
		t.Errorf("plain GET with configured key status/body = %d/%s", response.Code, response.Body)
	}
}

func cryptoEncrypted(t *testing.T, key *rsa.PrivateKey, plaintext []byte) []byte {
	t.Helper()
	ciphertext, err := encryption.Encrypt(&key.PublicKey, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	return ciphertext
}

func cryptoCompressed(t *testing.T, plaintext []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(plaintext); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
