// Package agent collects runtime and host metrics and reports them to a metrics
// server in gzip-compressed JSON batches, with optional encryption and
// HMAC-SHA256 signatures.
package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/mem"
	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/retry"
	"metrics-alerting/internal/signature"
)

const (
	// PollInterval is the default period for collecting runtime and host metrics.
	PollInterval = 2 * time.Second
	// ReportInterval is the default period for scheduling metric batches.
	ReportInterval = 10 * time.Second
	// RateLimit is the default number of concurrent batch-reporting workers.
	RateLimit = 3
)

// Agent collects metric values and periodically sends them to a metrics server.
// Gauge values are replaced by each sample; counter increments are restored to
// the pending metrics if sending a batch fails. Use New to initialize an Agent.
type Agent struct {
	serverURL      string
	client         *http.Client
	gauges         map[string]float64
	counters       map[string]int64
	reportInterval time.Duration
	pollInterval   time.Duration
	rateLimit      int
	mu             sync.Mutex
	retryPolicy    retry.Policy
	key            string
	cryptoKey      *rsa.PublicKey
}

// New creates an Agent with the default polling interval, reporting interval,
// worker limit, and a 30-second HTTP client timeout. It adds the http:// scheme
// to serverURL when neither http:// nor https:// is specified.
func New(serverURL string) *Agent {
	if !strings.HasPrefix(serverURL, "http://") &&
		!strings.HasPrefix(serverURL, "https://") {
		serverURL = "http://" + serverURL
	}

	return &Agent{
		serverURL: serverURL,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
		gauges:         make(map[string]float64),
		counters:       make(map[string]int64),
		reportInterval: ReportInterval,
		pollInterval:   PollInterval,
		rateLimit:      RateLimit,
	}
}

// Run collects runtime and host metrics and schedules batches for reporting until
// ctx is canceled. It reads the polling interval, reporting interval, and worker
// limit at startup, then waits for its collectors and workers before returning.
// Both intervals must be positive. Run does not send a final batch on shutdown.
func (a *Agent) Run(ctx context.Context) {
	a.mu.Lock()
	pollInterval, reportInterval, rateLimit := a.pollInterval, a.reportInterval, a.rateLimit
	a.mu.Unlock()

	jobs := make(chan reportJob, rateLimit)
	var wg sync.WaitGroup
	for i := 0; i < rateLimit; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.reportWorker(ctx, jobs)
		}()
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		a.collectRuntime(ctx, pollInterval)
	}()
	go func() {
		defer wg.Done()
		a.collectSystem(ctx, pollInterval)
	}()

	reportTicker := time.NewTicker(reportInterval)
	defer reportTicker.Stop()
	defer wg.Wait()

	for {
		select {
		case <-ctx.Done():
			close(jobs)
			return
		case <-reportTicker.C:
			if !a.enqueueReport(ctx, jobs) {
				close(jobs)
				return
			}
		}
	}
}

type reportJob struct {
	metrics []model.Metrics
}

func (a *Agent) collectRuntime(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.Poll()
		}
	}
}

func (a *Agent) collectSystem(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.PollSystem(); err != nil {
				log.Printf("collect system metrics error: %v", err)
			}
		}
	}
}

func (a *Agent) enqueueReport(ctx context.Context, jobs chan<- reportJob) bool {
	a.mu.Lock()
	job := reportJob{metrics: make([]model.Metrics, 0, len(a.gauges)+len(a.counters))}
	for name, gauge := range a.gauges {
		value := gauge
		job.metrics = append(job.metrics, model.Metrics{ID: name, MType: model.Gauge, Value: &value})
	}
	for name, counter := range a.counters {
		if counter == 0 {
			continue
		}
		delta := counter
		job.metrics = append(job.metrics, model.Metrics{ID: name, MType: model.Counter, Delta: &delta})
		a.counters[name] -= delta
	}
	a.mu.Unlock()

	if ctx.Err() != nil {
		a.restoreCounter(job)
		return false
	}
	if len(job.metrics) == 0 {
		return true
	}
	select {
	case jobs <- job:
		return true
	case <-ctx.Done():
		a.restoreCounter(job)
		return false
	}
}

func (a *Agent) reportWorker(ctx context.Context, jobs <-chan reportJob) {
	for job := range jobs {
		if err := a.sendPayload(ctx, "/updates/", job.metrics); err != nil {
			a.restoreCounter(job)
			if ctx.Err() == nil {
				log.Printf("send batch error: %v", err)
			}
		}
	}
}

func (a *Agent) restoreCounter(job reportJob) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, metric := range job.metrics {
		if metric.MType == model.Counter && metric.Delta != nil {
			a.counters[metric.ID] += *metric.Delta
		}
	}
}

// Poll samples Go runtime memory statistics, replaces the RandomValue gauge,
// and increments the pending PollCount counter by one.
func (a *Agent) Poll() {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	a.mu.Lock()
	defer a.mu.Unlock()

	a.gauges["Alloc"] = float64(ms.Alloc)
	a.gauges["BuckHashSys"] = float64(ms.BuckHashSys)
	a.gauges["Frees"] = float64(ms.Frees)
	a.gauges["GCCPUFraction"] = ms.GCCPUFraction
	a.gauges["GCSys"] = float64(ms.GCSys)
	a.gauges["HeapAlloc"] = float64(ms.HeapAlloc)
	a.gauges["HeapIdle"] = float64(ms.HeapIdle)
	a.gauges["HeapInuse"] = float64(ms.HeapInuse)
	a.gauges["HeapObjects"] = float64(ms.HeapObjects)
	a.gauges["HeapReleased"] = float64(ms.HeapReleased)
	a.gauges["HeapSys"] = float64(ms.HeapSys)
	a.gauges["LastGC"] = float64(ms.LastGC)
	a.gauges["Lookups"] = float64(ms.Lookups)
	a.gauges["MCacheInuse"] = float64(ms.MCacheInuse)
	a.gauges["MCacheSys"] = float64(ms.MCacheSys)
	a.gauges["MSpanInuse"] = float64(ms.MSpanInuse)
	a.gauges["MSpanSys"] = float64(ms.MSpanSys)
	a.gauges["Mallocs"] = float64(ms.Mallocs)
	a.gauges["NextGC"] = float64(ms.NextGC)
	a.gauges["NumForcedGC"] = float64(ms.NumForcedGC)
	a.gauges["NumGC"] = float64(ms.NumGC)
	a.gauges["OtherSys"] = float64(ms.OtherSys)
	a.gauges["PauseTotalNs"] = float64(ms.PauseTotalNs)
	a.gauges["StackInuse"] = float64(ms.StackInuse)
	a.gauges["StackSys"] = float64(ms.StackSys)
	a.gauges["Sys"] = float64(ms.Sys)
	a.gauges["TotalAlloc"] = float64(ms.TotalAlloc)

	a.counters["PollCount"]++
	a.gauges["RandomValue"] = rand.Float64()
}

// PollSystem samples host memory and per-CPU utilization independently from Go
// runtime metrics. TotalMemory and FreeMemory are measured in bytes; the numbered
// CPUutilization gauges contain percentages. If collection fails, it returns an
// error without updating the stored system metrics.
func (a *Agent) PollSystem() error {
	memory, err := mem.VirtualMemory()
	if err != nil {
		return fmt.Errorf("read virtual memory: %w", err)
	}
	utilization, err := cpu.Percent(0, true)
	if err != nil {
		return fmt.Errorf("read cpu utilization: %w", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.gauges["TotalMemory"] = float64(memory.Total)
	a.gauges["FreeMemory"] = float64(memory.Free)
	for i, value := range utilization {
		a.gauges[fmt.Sprintf("CPUutilization%d", i+1)] = value
	}
	return nil
}

// SetReportInterval sets the reporting period used by the next call to Run.
// The interval must be positive.
func (a *Agent) SetReportInterval(interval time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reportInterval = interval
}

// SetPollInterval sets the runtime and host polling period used by the next call
// to Run. The interval must be positive.
func (a *Agent) SetPollInterval(interval time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pollInterval = interval
}

// SetRateLimit sets the number of reporting workers used by the next call to Run.
// Values less than one are treated as one.
func (a *Agent) SetRateLimit(limit int) {
	if limit <= 0 {
		limit = 1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rateLimit = limit
}

// SetKey sets the HMAC-SHA256 key used to sign the transmitted request body,
// including any compression and encryption.
// An empty key disables request signing. The key is read for each send attempt.
func (a *Agent) SetKey(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key = key
}

// SetCryptoKey sets the RSA public key used to encrypt request bodies.
// A nil key disables encryption. The key must not be modified after it is set.
// Configuration is snapshotted for each send attempt, together with the HMAC key.
func (a *Agent) SetCryptoKey(key *rsa.PublicKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cryptoKey = key
}

func (a *Agent) sendPayload(ctx context.Context, path string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	gzipWriter := gzip.NewWriter(&buf)

	if _, err := gzipWriter.Write(body); err != nil {
		return err
	}

	if err := gzipWriter.Close(); err != nil {
		return err
	}

	endpoint := strings.TrimRight(a.serverURL, "/") + path
	compressed := append([]byte(nil), buf.Bytes()...)
	return a.retryPolicy.Do(ctx, func() error {
		return a.sendRequest(ctx, endpoint, compressed)
	}, retry.IsDialError)
}

func (a *Agent) sendRequest(ctx context.Context, endpoint string, compressed []byte) error {
	a.mu.Lock()
	key, cryptoKey := a.key, a.cryptoKey
	a.mu.Unlock()
	body := compressed
	if cryptoKey != nil {
		var err error
		body, err = encryption.Encrypt(cryptoKey, compressed)
		if err != nil {
			return fmt.Errorf("encrypt request body: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpoint,
		bytes.NewReader(body),
	)
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Accept-Encoding", "gzip")
	if cryptoKey != nil {
		req.Header.Set(encryption.Header, encryption.Algorithm)
	}
	if key != "" {
		req.Header.Set(signature.Header, signature.Calculate(body, key))
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") {
		gzipReader, err := gzip.NewReader(resp.Body)
		if err == nil {
			defer gzipReader.Close()
			_, _ = io.Copy(io.Discard, gzipReader)
		} else {
			_, _ = io.Copy(io.Discard, resp.Body)
		}
	} else {
		_, _ = io.Copy(io.Discard, resp.Body)
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status: %d", resp.StatusCode)
	}
	return nil
}
