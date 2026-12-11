package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"

	"metrics-alerting/internal/model"
	"metrics-alerting/internal/signature"
	"metrics-alerting/internal/storage"
)

// benchmarkResponseWriter discards response bodies while retaining the HTTP
// status and byte count. Recorder buffer growth would obscure handler costs.
type benchmarkResponseWriter struct {
	header http.Header
	status int
	bytes  int
}

func (w *benchmarkResponseWriter) Header() http.Header { return w.header }

func (w *benchmarkResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *benchmarkResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.bytes += len(body)
	return len(body), nil
}

func benchmarkHandlerMetrics(count int) []model.Metrics {
	metrics := make([]model.Metrics, count)
	for i := range metrics {
		metrics[i].ID = fmt.Sprintf("metric%03d", i)
		if i%2 == 0 {
			value := float64(i) + 0.5
			metrics[i].MType, metrics[i].Value = model.Gauge, &value
		} else {
			delta := int64(1)
			metrics[i].MType, metrics[i].Delta = model.Counter, &delta
		}
	}
	return metrics
}

func benchmarkMetricsServer(b *testing.B, count int) *MetricsServer {
	b.Helper()
	stor := storage.NewMemStorage()
	if err := stor.UpdateBatch(context.Background(), benchmarkHandlerMetrics(count)); err != nil {
		b.Fatal(err)
	}
	return NewMetricsServer(stor, zap.NewNop())
}

func benchmarkJSON(b *testing.B, payload any) []byte {
	b.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		b.Fatal(err)
	}
	return body
}

func benchmarkGzip(b *testing.B, body []byte) []byte {
	b.Helper()
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write(body); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	return compressed.Bytes()
}

func benchmarkHTTP(b *testing.B, server *MetricsServer, method, path string, payload []byte, headers http.Header) {
	b.Helper()
	router := server.Routes()
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	for name, values := range headers {
		req.Header[name] = values
	}
	var reader bytes.Reader
	body := io.NopCloser(&reader)
	response := &benchmarkResponseWriter{header: make(http.Header)}
	contentEncoding := req.Header.Get("Content-Encoding")
	// GzipMiddleware removes request encoding headers. Restore their original
	// values with prepared slices, without allocating a fresh request per call.
	encodingHeader := []string{contentEncoding}

	b.ReportAllocs()
	if len(payload) != 0 {
		b.SetBytes(int64(len(payload)))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reader.Reset(payload)
		req.Body = body
		req.ContentLength = int64(len(payload))
		if contentEncoding != "" {
			req.Header["Content-Encoding"] = encodingHeader
		}
		clear(response.header)
		response.status, response.bytes = 0, 0
		router.ServeHTTP(response, req)
		if response.status != http.StatusOK {
			b.Fatalf("%s %s returned status %d", method, path, response.status)
		}
	}
	b.StopTimer()
	if response.bytes == 0 {
		b.Fatal("handler returned an empty response")
	}
	if headers.Get("Accept-Encoding") == "gzip" && response.header.Get("Content-Encoding") != "gzip" {
		b.Fatal("response was not compressed")
	}
}

func BenchmarkMetricsUpdate(b *testing.B) {
	metrics := benchmarkHandlerMetrics(32)
	for _, tt := range []struct {
		name  string
		path  string
		body  []byte
		count int
	}{
		{"URLGauge", "/update/gauge/metric000/42.5", nil, 32},
		{"URLCounter", "/update/counter/metric001/1", nil, 32},
		{"JSONGauge", "/update/", benchmarkJSON(b, metrics[0]), 32},
		{"JSONCounter", "/update/", benchmarkJSON(b, metrics[1]), 32},
		{"Batch32", "/updates/", benchmarkJSON(b, metrics), 32},
		{"Batch256", "/updates/", benchmarkJSON(b, benchmarkHandlerMetrics(256)), 256},
	} {
		b.Run(tt.name, func(b *testing.B) {
			benchmarkHTTP(b, benchmarkMetricsServer(b, tt.count), http.MethodPost, tt.path, tt.body, nil)
		})
	}
	compressed := benchmarkGzip(b, benchmarkJSON(b, metrics))
	for _, signed := range []bool{false, true} {
		name := "GzipBatch32"
		if signed {
			name = "SignedGzipBatch32"
		}
		b.Run(name, func(b *testing.B) {
			server := benchmarkMetricsServer(b, 32)
			headers := http.Header{"Content-Encoding": {"gzip"}}
			if signed {
				const key = "benchmark-key"
				server.SetKey(key)
				headers.Set(signature.Header, signature.Calculate(compressed, key))
			}
			benchmarkHTTP(b, server, http.MethodPost, "/updates/", compressed, headers)
		})
	}
}

func BenchmarkMetricsRead(b *testing.B) {
	b.Run("URLValue", func(b *testing.B) {
		benchmarkHTTP(b, benchmarkMetricsServer(b, 32), http.MethodGet, "/value/gauge/metric000", nil, nil)
	})
	b.Run("JSONValue", func(b *testing.B) {
		body := []byte(`{"id":"metric000","type":"gauge"}`)
		benchmarkHTTP(b, benchmarkMetricsServer(b, 32), http.MethodPost, "/value/", body, nil)
	})
	for _, count := range []int{32, 256} {
		b.Run(fmt.Sprintf("List%d", count), func(b *testing.B) {
			benchmarkHTTP(b, benchmarkMetricsServer(b, count), http.MethodGet, "/", nil, nil)
		})
		b.Run(fmt.Sprintf("GzipList%d", count), func(b *testing.B) {
			headers := http.Header{"Accept-Encoding": {"gzip"}}
			benchmarkHTTP(b, benchmarkMetricsServer(b, count), http.MethodGet, "/", nil, headers)
		})
	}
}
