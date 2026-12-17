package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/handler"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/retry"
	"metrics-alerting/internal/signature"
	"metrics-alerting/internal/storage"
)

var agentEncryptionTestKey = sync.OnceValues(func() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, 2048)
})

func agentPrivateKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := agentEncryptionTestKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func readAgentWireBody(t *testing.T, request *http.Request) []byte {
	t.Helper()
	defer request.Body.Close()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	if request.ContentLength != int64(len(body)) {
		t.Errorf("content length = %d, want %d", request.ContentLength, len(body))
	}
	return body
}

func decompressAgentBody(t *testing.T, compressed []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestSendPayloadEncryptsCompressedBodyBeforeSigning(t *testing.T) {
	private := agentPrivateKey(t)
	randomPayload := make([]byte, 32<<10)
	if _, err := rand.Read(randomPayload); err != nil {
		t.Fatal(err)
	}
	payload := struct {
		Data []byte `json:"data"`
	}{Data: randomPayload}
	wantJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	const key = "encrypted-signature-key"
	a := New("http://metrics.example")
	a.SetCryptoKey(&private.PublicKey)
	a.SetKey(key)
	calls := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.Path != "/updates/" || request.Method != http.MethodPost {
			t.Errorf("request = %s %s, want POST /updates/", request.Method, request.URL.Path)
		}
		if got := request.Header.Get(encryption.Header); got != encryption.Algorithm {
			t.Errorf("encryption header = %q, want %q", got, encryption.Algorithm)
		}
		if request.Header.Get("Content-Encoding") != "gzip" || request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("logical request headers = %v", request.Header)
		}
		wire := readAgentWireBody(t, request)
		if !signature.Valid(wire, key, request.Header.Get(signature.Header)) {
			t.Error("signature does not authenticate the transmitted encrypted body")
		}
		compressed, err := encryption.Decrypt(private, wire)
		if err != nil {
			t.Fatal(err)
		}
		if len(compressed) <= private.Size()-2*32-2 {
			t.Fatal("test payload does not exceed the direct RSA-OAEP message limit")
		}
		if signature.Valid(compressed, key, request.Header.Get(signature.Header)) {
			t.Error("signature authenticates plaintext instead of encrypted wire bytes")
		}
		if got := decompressAgentBody(t, compressed); !bytes.Equal(got, wantJSON) {
			t.Error("decrypted JSON differs from the original payload")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}, nil
	})
	if err := a.sendPayload(context.Background(), "/updates/", payload); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
}

func TestSetCryptoKeyNilDisablesEncryption(t *testing.T) {
	private := agentPrivateKey(t)
	a := New("http://metrics.example")
	a.SetCryptoKey(&private.PublicKey)
	a.SetCryptoKey(nil)
	a.SetKey("legacy-key")
	calls := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if got := request.Header.Get(encryption.Header); got != "" {
			t.Errorf("encryption header = %q after disabling encryption", got)
		}
		wire := readAgentWireBody(t, request)
		if !signature.Valid(wire, "legacy-key", request.Header.Get(signature.Header)) {
			t.Error("unencrypted request no longer uses the existing signature format")
		}
		if got := decompressAgentBody(t, wire); string(got) != "[1,2,3]" {
			t.Errorf("legacy JSON = %s, want [1,2,3]", got)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}, nil
	})
	if err := a.sendPayload(context.Background(), "/updates/", []int{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
}

func TestEncryptionFailureDoesNotSendPlaintext(t *testing.T) {
	a := New("http://metrics.example")
	a.SetCryptoKey(&rsa.PublicKey{})
	calls := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		_ = request.Body.Close()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	if err := a.sendPayload(context.Background(), "/updates/", []int{1}); err == nil {
		t.Fatal("invalid public key did not stop sending")
	}
	if calls != 0 {
		t.Errorf("requests = %d, want no plaintext fallback", calls)
	}
	a.counters["PollCount"] = 7
	runReport(a, context.Background())
	if a.counters["PollCount"] != 7 {
		t.Errorf("failed encryption lost pending counters: %v", a.counters)
	}
	if calls != 0 {
		t.Errorf("worker sent %d requests after encryption failure", calls)
	}
}

func TestEncryptedDialRetriesPreservePayloadAndSignature(t *testing.T) {
	private := agentPrivateKey(t)
	const key = "retry-key"
	a := New("http://metrics.example")
	a.SetCryptoKey(&private.PublicKey)
	a.SetKey(key)
	a.retryPolicy = retry.Policy{Wait: func(context.Context, time.Duration) error { return nil }}
	calls := 0
	var first []byte
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		wire := readAgentWireBody(t, request)
		if request.Header.Get(encryption.Header) != encryption.Algorithm || !signature.Valid(wire, key, request.Header.Get(signature.Header)) {
			t.Errorf("retry %d has invalid encryption/signature headers", calls)
		}
		compressed, err := encryption.Decrypt(private, wire)
		if err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			first = compressed
		} else if !bytes.Equal(first, compressed) {
			t.Errorf("retry %d changed the compressed plaintext", calls)
		}
		if calls < 4 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}, nil
	})
	if err := a.sendPayload(context.Background(), "/updates/", []int{4, 5}); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Errorf("requests = %d, want 4", calls)
	}
	if got := decompressAgentBody(t, first); string(got) != "[4,5]" {
		t.Errorf("retried JSON = %s, want [4,5]", got)
	}
}

func TestEncryptedAgentBatchReachesMetricsServer(t *testing.T) {
	private := agentPrivateKey(t)
	store := storage.NewMemStorage()
	server := handler.NewMetricsServer(store, zap.NewNop())
	server.SetCryptoKey(private)
	server.SetKey("shared-integration-key")
	receiver := httptest.NewServer(server.Routes())
	defer receiver.Close()
	a := New(receiver.URL)
	a.SetCryptoKey(&private.PublicKey)
	a.SetKey("shared-integration-key")
	value, delta := 12.5, int64(7)
	metrics := []model.Metrics{
		{ID: "Alloc", MType: model.Gauge, Value: &value},
		{ID: "PollCount", MType: model.Counter, Delta: &delta},
	}
	if err := a.sendPayload(context.Background(), "/updates/", metrics); err != nil {
		t.Fatal(err)
	}
	gauge, ok, err := store.GetMetric(context.Background(), "Alloc", model.Gauge)
	if err != nil || !ok || gauge.Value == nil || *gauge.Value != value {
		t.Errorf("stored gauge = %+v, found = %t, error = %v", gauge, ok, err)
	}
	counter, ok, err := store.GetMetric(context.Background(), "PollCount", model.Counter)
	if err != nil || !ok || counter.Delta == nil || *counter.Delta != delta {
		t.Errorf("stored counter = %+v, found = %t, error = %v", counter, ok, err)
	}
}
