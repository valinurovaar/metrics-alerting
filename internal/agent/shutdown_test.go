package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/retry"
	"metrics-alerting/internal/signature"
)

func shutdownAgent(t *testing.T) *Agent {
	t.Helper()
	a := New("http://metrics.example")
	a.SetPollInterval(time.Hour)
	a.SetReportInterval(time.Hour)
	a.SetRateLimit(1)
	a.retryPolicy = retry.Policy{Wait: func(context.Context, time.Duration) error { return nil }}
	return a
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func shutdownResponse() *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}
}

func readShutdownBatch(t *testing.T, request *http.Request) []model.Metrics {
	t.Helper()
	body := decompressAgentBody(t, readAgentWireBody(t, request))
	var metrics []model.Metrics
	if err := json.Unmarshal(body, &metrics); err != nil {
		t.Fatal(err)
	}
	return metrics
}

func waitShutdown(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not finish draining")
		return nil
	}
}

func TestRunFlushesPendingMetricsBeforeFirstReport(t *testing.T) {
	a := shutdownAgent(t)
	a.Poll()
	a.gauges["FinalGauge"] = 12.5
	a.counters["FinalCounter"] = 7
	var batches [][]model.Metrics
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		batches = append(batches, readShutdownBatch(t, request))
		return shutdownResponse(), nil
	})
	if err := a.Run(canceledContext()); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 {
		t.Fatalf("shutdown batches = %d, want one", len(batches))
	}
	var finalGauge float64
	counters := make(map[string]int64)
	for _, metric := range batches[0] {
		if metric.MType == model.Counter {
			counters[metric.ID] += *metric.Delta
		}
		if metric.ID == "FinalGauge" {
			finalGauge = *metric.Value
		}
	}
	if counters["FinalCounter"] != 7 || counters["PollCount"] != 1 || finalGauge != 12.5 {
		t.Errorf("final metrics = %v, gauge=%v", counters, finalGauge)
	}
	if a.counters["FinalCounter"] != 0 || a.counters["PollCount"] != 0 {
		t.Errorf("confirmed final counters remain pending: %v", a.counters)
	}
}

func TestRunWaitsForActiveRequestAndDoesNotDuplicateCounters(t *testing.T) {
	a := shutdownAgent(t)
	a.SetReportInterval(time.Millisecond)
	a.counters["C"] = 7
	a.gauges["G"] = 1
	entered := make(chan *http.Request, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	var batches [][]model.Metrics
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		metrics := readShutdownBatch(t, request)
		batches = append(batches, metrics)
		if len(batches) == 1 {
			entered <- request
			select {
			case <-release:
			case <-request.Context().Done():
				return nil, request.Context().Err()
			}
		}
		return shutdownResponse(), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	var active *http.Request
	select {
	case active = <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not begin reporting")
	}
	a.mu.Lock()
	a.counters["C"] += 3
	a.gauges["G"] = 2
	a.mu.Unlock()
	cancel()
	if err := active.Context().Err(); err != nil {
		t.Errorf("shutdown canceled the active delivery: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("Run returned before active request completed: %v", err)
	default:
	}
	releaseOnce.Do(func() { close(release) })
	if err := waitShutdown(t, done); err != nil {
		t.Fatal(err)
	}
	var delivered int64
	var gauge float64
	for _, batch := range batches {
		for _, metric := range batch {
			if metric.ID == "C" {
				delivered += *metric.Delta
			}
			if metric.ID == "G" {
				gauge = *metric.Value
			}
		}
	}
	if delivered != 10 || gauge != 2 || a.counters["C"] != 0 {
		t.Errorf("delivered C=%d, final G=%v, pending=%v", delivered, gauge, a.counters)
	}
}

func TestReportWorkerDrainsQueuedJobsAfterCancellation(t *testing.T) {
	a := shutdownAgent(t)
	jobs := make(chan reportJob, 3)
	for _, delta := range []int64{2, 3, 5} {
		jobs <- reportJob{metrics: []model.Metrics{{ID: "C", MType: model.Counter, Delta: &delta}}}
	}
	close(jobs)
	var delivered int64
	requests := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		for _, metric := range readShutdownBatch(t, request) {
			delivered += *metric.Delta
		}
		return shutdownResponse(), nil
	})
	if err := a.reportWorker(context.WithoutCancel(canceledContext()), jobs); err != nil {
		t.Fatal(err)
	}
	if delivered != 10 || requests != 3 {
		t.Errorf("queued delivery = %d via %d requests, want 10 via 3", delivered, requests)
	}
}

func TestCollectorFinishesCurrentSampleBeforeStopping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	done := make(chan struct{})
	var completed atomic.Int32
	go func() {
		collectMetrics(ctx, time.Millisecond, func() {
			close(entered)
			<-release
			completed.Add(1)
		})
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("collector did not begin a sample")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("collector returned before its current sample completed")
	default:
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collector did not stop after completing its sample")
	}
	if got := completed.Load(); got != 1 {
		t.Errorf("completed %d samples, want exactly one", got)
	}
}

func TestRunFinalBatchKeepsEncryptionAndSignature(t *testing.T) {
	a := shutdownAgent(t)
	private := agentPrivateKey(t)
	a.SetCryptoKey(&private.PublicKey)
	a.SetKey("shutdown-signature")
	a.counters["C"] = 5
	requests := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		wire := readAgentWireBody(t, request)
		if request.Header.Get(encryption.Header) != encryption.Algorithm || !signature.Valid(wire, "shutdown-signature", request.Header.Get(signature.Header)) {
			t.Error("final batch lost encryption/signature")
		}
		compressed, err := encryption.Decrypt(private, wire)
		if err != nil {
			t.Fatal(err)
		}
		var metrics []model.Metrics
		if err := json.Unmarshal(decompressAgentBody(t, compressed), &metrics); err != nil {
			t.Fatal(err)
		}
		if len(metrics) != 1 || metrics[0].ID != "C" || *metrics[0].Delta != 5 {
			t.Errorf("encrypted final batch = %+v", metrics)
		}
		return shutdownResponse(), nil
	})
	if err := a.Run(canceledContext()); err != nil || requests != 1 {
		t.Errorf("encrypted final delivery = %v, requests=%d", err, requests)
	}
}

func TestRunFinalFailureReturnsErrorAndKeepsUndeliveredCounters(t *testing.T) {
	a := shutdownAgent(t)
	a.counters["C"] = 7
	calls := 0
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		defer request.Body.Close()
		calls++
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	})
	err := a.Run(canceledContext())
	var dial *net.OpError
	if !errors.As(err, &dial) || calls != 4 || a.counters["C"] != 7 {
		t.Errorf("final failed delivery = %v, calls=%d, counters=%v", err, calls, a.counters)
	}
}

func TestRunRecoversKnownUndeliveredWorkerBatchInFinalFlush(t *testing.T) {
	a := shutdownAgent(t)
	a.SetReportInterval(time.Millisecond)
	a.counters["C"] = 7
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	var delivered int64
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if calls <= 4 {
			_ = request.Body.Close()
			if calls == 4 {
				cancel()
			}
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		for _, metric := range readShutdownBatch(t, request) {
			delivered += *metric.Delta
		}
		return shutdownResponse(), nil
	})
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	if err := waitShutdown(t, done); err != nil || calls != 5 || delivered != 7 || a.counters["C"] != 0 {
		t.Errorf("recovered final delivery = %v, calls=%d, delivered=%d, counters=%v", err, calls, delivered, a.counters)
	}
}

type shutdownReadError struct{}

func (shutdownReadError) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestRunDoesNotReplayUnconfirmedCounters(t *testing.T) {
	for _, failure := range []string{"transport", "HTTP error", "response read", "gzip response"} {
		t.Run(failure, func(t *testing.T) {
			a := shutdownAgent(t)
			a.SetReportInterval(time.Millisecond)
			a.counters["C"] = 7
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				_ = request.Body.Close()
				cancel() // A server might have committed this request before the failure.
				response := shutdownResponse()
				switch failure {
				case "transport":
					return nil, io.ErrUnexpectedEOF
				case "HTTP error":
					response.StatusCode = http.StatusInternalServerError
				case "response read":
					response.Body = io.NopCloser(shutdownReadError{})
				case "gzip response":
					response.Header.Set("Content-Encoding", "gzip")
				}
				return response, nil
			})
			done := make(chan error, 1)
			go func() { done <- a.Run(ctx) }()
			err := waitShutdown(t, done)
			var uncertain *unconfirmedDelivery
			if !errors.As(err, &uncertain) || calls != 1 || a.counters["C"] != 0 {
				t.Errorf("unconfirmed delivery = %v, calls=%d, pending=%v", err, calls, a.counters)
			}
			if failure == "transport" || failure == "response read" {
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("delivery error lost original cause: %v", err)
				}
			}
		})
	}
}

func TestRunEmptyShutdownDoesNotSend(t *testing.T) {
	a := shutdownAgent(t)
	a.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		_ = request.Body.Close()
		t.Error("empty shutdown sent a request")
		return shutdownResponse(), nil
	})
	if err := a.Run(canceledContext()); err != nil {
		t.Fatal(err)
	}
}

func TestRunRejectsInvalidIntervalsBeforeStarting(t *testing.T) {
	a := shutdownAgent(t)
	a.SetPollInterval(0)
	if err := a.Run(context.Background()); err == nil {
		t.Error("invalid interval started the agent")
	}
}
