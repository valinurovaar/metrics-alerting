// Command profile runs a repeatable, in-process metrics server workload and
// records both live heap and cumulative allocations in a pprof memory profile.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"

	"go.uber.org/zap"

	"metrics-alerting/internal/handler"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/storage"
)

func main() {
	output := flag.String("output", "profiles/memory.pprof", "Output memory profile")
	metricCount := flag.Int("metrics", 10000, "Number of distinct metrics (positive)")
	rounds := flag.Int("rounds", 5, "Number of updates per metric (positive)")
	flag.Parse()
	if *metricCount <= 0 || *rounds <= 0 {
		log.Fatal("metrics and rounds must be positive")
	}
	// Record every allocation; use the same rate for baseline and result.
	runtime.MemProfileRate = 1
	store, err := workload(*metricCount, *rounds)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(*output), 0o755); err != nil {
		log.Fatal(err)
	}
	file, err := os.Create(*output)
	if err != nil {
		log.Fatal(err)
	}
	// Transient request objects must be collected before measuring retained heap.
	runtime.GC()
	err = pprof.WriteHeapProfile(file)
	closeErr := file.Close()
	// Keep the actual server state live through the snapshot, not its fixtures.
	runtime.KeepAlive(store)
	if err != nil {
		log.Fatal(err)
	}
	if closeErr != nil {
		log.Fatal(closeErr)
	}
	fmt.Printf("profile=%s metrics=%d rounds=%d memprofilerate=1\n", *output, *metricCount, *rounds)
}

func workload(metricCount, rounds int) (*storage.MemStorage, error) {
	store := storage.NewMemStorage()
	router := handler.NewMetricsServer(store, zap.NewNop()).Routes()
	const batchSize = 100
	bodies := make([][]byte, 0, (metricCount+batchSize-1)/batchSize)
	for start := 0; start < metricCount; start += batchSize {
		end := start + batchSize
		if end > metricCount {
			end = metricCount
		}
		batch := make([]model.Metrics, 0, batchSize)
		for i := start; i < end; i++ {
			metric := model.Metrics{ID: fmt.Sprintf("Metric%05d", i)}
			if i%2 == 0 {
				value := float64(i) + 0.5
				metric.MType, metric.Value = model.Gauge, &value
			} else {
				delta := int64(1)
				metric.MType, metric.Delta = model.Counter, &delta
			}
			batch = append(batch, metric)
		}
		body, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, body)
	}
	for round := 0; round < rounds; round++ {
		for _, body := range bodies {
			req := httptest.NewRequest(http.MethodPost, "/updates/", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != http.StatusOK {
				return nil, fmt.Errorf("update status %d: %s", response.Code, response.Body.String())
			}
		}
		// Exercise snapshots and HTML rendering, including gzip compression.
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			return nil, fmt.Errorf("list status %d", response.Code)
		}
	}
	return store, nil
}
