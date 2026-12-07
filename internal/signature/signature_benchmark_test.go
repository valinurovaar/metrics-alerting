package signature

import (
	"bytes"
	"fmt"
	"testing"
)

var (
	benchmarkSignature string
	benchmarkValid     bool
)

func signatureBenchmarkPayloads() []struct {
	name string
	body []byte
} {
	metrics := make([][]byte, 100)
	for i := range metrics {
		metrics[i] = []byte(fmt.Sprintf(`{"id":"Metric%03d","type":"gauge","value":123.45}`, i))
	}
	batch := append([]byte{'['}, bytes.Join(metrics, []byte{','})...)
	batch = append(batch, ']')
	return []struct {
		name string
		body []byte
	}{
		{name: "single", body: []byte(`{"id":"Alloc","type":"gauge","value":123.45}`)},
		{name: "batch_100", body: batch},
	}
}

func BenchmarkCalculate(b *testing.B) {
	const key = "benchmark-key-for-metrics-alerting"
	for _, payload := range signatureBenchmarkPayloads() {
		b.Run(payload.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(payload.body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchmarkSignature = Calculate(payload.body, key)
			}
		})
	}
}

func BenchmarkValid(b *testing.B) {
	const key = "benchmark-key-for-metrics-alerting"
	for _, payload := range signatureBenchmarkPayloads() {
		b.Run(payload.name, func(b *testing.B) {
			received := Calculate(payload.body, key)
			b.ReportAllocs()
			b.SetBytes(int64(len(payload.body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchmarkValid = Valid(payload.body, key, received)
			}
			b.StopTimer()
			if !benchmarkValid {
				b.Fatal("valid signature rejected")
			}
		})
	}
}
