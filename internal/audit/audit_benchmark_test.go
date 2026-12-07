package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
)

func auditBenchmarkEvents() []struct {
	name  string
	event Event
} {
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("Metric%03d", i)
	}
	return []struct {
		name  string
		event Event
	}{
		{
			name:  "single",
			event: Event{TS: 12345678, Metrics: []string{"Alloc"}, IPAddress: "192.168.0.42"},
		},
		{
			name:  "batch_100",
			event: Event{TS: 12345678, Metrics: names, IPAddress: "192.168.0.42"},
		},
	}
}

type benchmarkNoopObserver struct{}

func (benchmarkNoopObserver) Notify(context.Context, Event) error {
	return nil
}

func BenchmarkDispatcherNotify(b *testing.B) {
	ctx := context.Background()
	for _, sample := range auditBenchmarkEvents() {
		for _, count := range []int{0, 1, 2} {
			b.Run(fmt.Sprintf("%s/observers_%d", sample.name, count), func(b *testing.B) {
				observers := make([]Observer, count)
				for i := range observers {
					observers[i] = benchmarkNoopObserver{}
				}
				dispatcher := NewDispatcher(observers...)
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if err := dispatcher.Notify(ctx, sample.event); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkFileObserverNotify(b *testing.B) {
	ctx := context.Background()
	for _, sample := range auditBenchmarkEvents() {
		b.Run(sample.name, func(b *testing.B) {
			observer, err := NewFileObserver(filepath.Join(b.TempDir(), "audit.jsonl"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := observer.Close(); err != nil {
					b.Error(err)
				}
			})
			data, err := json.Marshal(sample.event)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(data) + 1))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := observer.Notify(ctx, sample.event); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// benchmarkDiscardTransport exercises request creation and body consumption without
// including network latency or the receiver's event handling in the measurement.
type benchmarkDiscardTransport struct{}

func (benchmarkDiscardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	_, err := io.Copy(io.Discard, r.Body)
	_ = r.Body.Close()
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: r}, nil
}

func BenchmarkHTTPObserverNotify(b *testing.B) {
	ctx := context.Background()
	for _, sample := range auditBenchmarkEvents() {
		b.Run(sample.name, func(b *testing.B) {
			observer, err := NewHTTPObserver("https://audit.example.com/events")
			if err != nil {
				b.Fatal(err)
			}
			observer.client.Transport = benchmarkDiscardTransport{}
			data, err := json.Marshal(sample.event)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := observer.Notify(ctx, sample.event); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
