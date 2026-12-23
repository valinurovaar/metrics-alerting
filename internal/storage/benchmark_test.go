package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"metrics-alerting/internal/model"
)

func benchmarkMetrics(count int) []model.Metrics {
	metrics := make([]model.Metrics, count)
	for i := range metrics {
		metrics[i] = model.Metrics{ID: fmt.Sprintf("Metric%04d", i), MType: model.Gauge}
		if i%2 == 0 {
			value := float64(i)
			metrics[i].Value = &value
		} else {
			delta := int64(1)
			metrics[i].MType, metrics[i].Delta = model.Counter, &delta
		}
	}
	return metrics
}

func BenchmarkMemStorageUpdate(b *testing.B) {
	for _, metric := range benchmarkMetrics(2) {
		b.Run(metric.MType, func(b *testing.B) {
			store := NewMemStorage()
			ctx := context.Background()
			if err := store.Update(ctx, &metric); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := store.Update(ctx, &metric); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkMemStorageUpdateBatch(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			store := NewMemStorage()
			ctx := context.Background()
			metrics := benchmarkMetrics(count)
			if err := store.UpdateBatch(ctx, metrics); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := store.UpdateBatch(ctx, metrics); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkMemStorageGetMetric(b *testing.B) {
	store := NewMemStorage()
	ctx := context.Background()
	metrics := benchmarkMetrics(100)
	if err := store.UpdateBatch(ctx, metrics); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok, err := store.GetMetric(ctx, metrics[0].ID, metrics[0].MType); err != nil || !ok {
			b.Fatalf("GetMetric: found=%t err=%v", ok, err)
		}
	}
}

func BenchmarkMemStorageGetAllMetrics(b *testing.B) {
	store := NewMemStorage()
	ctx := context.Background()
	if err := store.UpdateBatch(ctx, benchmarkMetrics(100)); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := store.GetAllMetrics(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMemStorageSave(b *testing.B) {
	store, err := NewPersistentMemStorage(PersistenceConfig{
		FilePath: filepath.Join(b.TempDir(), "metrics.json"), StoreInterval: time.Hour,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := store.Close(); err != nil {
			b.Fatal(err)
		}
	})
	if err := store.UpdateBatch(context.Background(), benchmarkMetrics(100)); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := store.Save(); err != nil {
			b.Fatal(err)
		}
	}
}
