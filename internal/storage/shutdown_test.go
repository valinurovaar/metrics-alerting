package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"metrics-alerting/internal/model"
)

func TestCloseSavesPendingMetricsBeforeBackgroundInterval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	store, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path, StoreInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	metrics := []model.Metrics{
		{ID: "Alloc", MType: model.Gauge, Value: isolationFloat(42.5)},
		{ID: "PollCount", MType: model.Counter, Delta: isolationInt(7)},
		{ID: "PollCount", MType: model.Counter, Delta: isolationInt(3)},
	}
	if err := store.UpdateBatch(context.Background(), metrics); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot exists before final save: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("final save failed: %v", err)
	}
	restored, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path, Restore: true, StoreInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	got, err := restored.GetAllMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*model.Metrics{
		"gauge:Alloc":       {ID: "Alloc", MType: model.Gauge, Value: isolationFloat(42.5)},
		"counter:PollCount": {ID: "PollCount", MType: model.Counter, Delta: isolationInt(10)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored final snapshot = %+v, want %+v", got, want)
	}
}

func TestCloseReturnsFinalSaveError(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewPersistentMemStorage(PersistenceConfig{
		FilePath: filepath.Join(parent, "metrics.json"), StoreInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Update(context.Background(), &model.Metrics{
		ID: "PollCount", MType: model.Counter, Delta: isolationInt(5),
	}); err != nil {
		t.Fatal(err)
	}
	err = store.Close()
	var filesystemError *os.PathError
	if !errors.As(err, &filesystemError) {
		t.Fatalf("Close error = %v, want wrapped filesystem failure", err)
	}
	// An unsuccessful final snapshot must not discard the in-memory metrics.
	if got := isolationMetric(t, store, "PollCount", model.Counter); got.Delta == nil || *got.Delta != 5 {
		t.Fatalf("failed final save lost metrics: %+v", got)
	}
}

func TestConcurrentClosePreservesFinalSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	store, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path, StoreInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Update(context.Background(), &model.Metrics{
		ID: "PollCount", MType: model.Counter, Delta: isolationInt(11),
	}); err != nil {
		t.Fatal(err)
	}
	const callers = 8
	start := make(chan struct{})
	results := make(chan error, callers)
	var finished sync.WaitGroup
	for i := 0; i < callers; i++ {
		finished.Add(1)
		go func() {
			defer finished.Done()
			<-start
			results <- store.Close()
		}()
	}
	close(start)
	finished.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent Close failed: %v", err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("repeated Close failed: %v", err)
	}
	restored, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path, Restore: true, StoreInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if got := isolationMetric(t, restored, "PollCount", model.Counter); got.Delta == nil || *got.Delta != 11 {
		t.Fatalf("concurrent final saves changed counter: %+v", got)
	}
}

func TestCloseMemoryOnlyStore(t *testing.T) {
	store := NewMemStorage()
	if err := store.Close(); err != nil {
		t.Fatalf("memory-only Close returned an error: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("repeated memory-only Close returned an error: %v", err)
	}
}
