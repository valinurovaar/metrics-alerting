package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"metrics-alerting/internal/model"
	"metrics-alerting/internal/signature"
)

// benchmarkTransport consumes the encoded request without performing network I/O
// or decoding it again, so measurements cover the agent's sending work.
type benchmarkTransport struct {
	signed bool
	calls  int
}

func (t *benchmarkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	if req.Method != http.MethodPost || req.URL.Path != "/updates/" ||
		req.Header.Get("Content-Type") != "application/json" ||
		req.Header.Get("Content-Encoding") != "gzip" {
		return nil, fmt.Errorf("invalid batch request: %s %s, headers %v", req.Method, req.URL.Path, req.Header)
	}
	if (req.Header.Get(signature.Header) != "") != t.signed {
		return nil, fmt.Errorf("unexpected request signature")
	}
	n, err := io.Copy(io.Discard, req.Body)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("empty batch request body")
	}
	t.calls++
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
}

func benchmarkAgentMetrics(count int) []model.Metrics {
	metrics := make([]model.Metrics, count)
	for i := range metrics {
		metrics[i].ID = fmt.Sprintf("metric%03d", i)
		if i%2 == 0 {
			value := float64(i) + 0.5
			metrics[i].MType, metrics[i].Value = model.Gauge, &value
		} else {
			delta := int64(i + 1)
			metrics[i].MType, metrics[i].Delta = model.Counter, &delta
		}
	}
	return metrics
}

func BenchmarkAgentSendBatch(b *testing.B) {
	for _, count := range []int{32, 256} {
		metrics := benchmarkAgentMetrics(count)
		for _, signed := range []bool{false, true} {
			name := fmt.Sprintf("Metrics%d", count)
			if signed {
				name += "Signed"
			}
			b.Run(name, func(b *testing.B) {
				agent := New("http://benchmark.invalid")
				transport := &benchmarkTransport{signed: signed}
				agent.client = &http.Client{Transport: transport}
				if signed {
					agent.SetKey("benchmark-key")
				}
				ctx := context.Background()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if err := agent.sendPayload(ctx, "/updates/", metrics); err != nil {
						b.Fatal(err)
					}
				}
				b.StopTimer()
				if transport.calls != b.N {
					b.Fatalf("sent %d requests, want %d", transport.calls, b.N)
				}
			})
		}
	}
}
