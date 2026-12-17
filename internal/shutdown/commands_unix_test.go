//go:build unix

package shutdown

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"metrics-alerting/internal/model"
)

// TestCommandsFinishRequestsOnTermination exercises the built applications, not
// just the signal helper. Prebuilt executables allow running this test binary in
// a Unix environment that does not have the Go toolchain installed.
func TestCommandsFinishRequestsOnTermination(t *testing.T) {
	agentBinary, serverBinary := commandBinaries(t)
	for _, signal := range []os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT} {
		t.Run("agent/"+signal.String(), func(t *testing.T) {
			testAgentCommandTermination(t, agentBinary, signal)
		})
		t.Run("server/"+signal.String(), func(t *testing.T) {
			testServerCommandTermination(t, serverBinary, signal)
		})
	}
}

func commandBinaries(t *testing.T) (string, string) {
	t.Helper()
	agentBinary := os.Getenv("METRICS_TEST_AGENT_BINARY")
	serverBinary := os.Getenv("METRICS_TEST_SERVER_BINARY")
	if agentBinary != "" && serverBinary != "" {
		return agentBinary, serverBinary
	}
	if agentBinary != "" || serverBinary != "" {
		t.Fatal("METRICS_TEST_AGENT_BINARY and METRICS_TEST_SERVER_BINARY must be supplied together")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	for _, command := range []string{"agent", "server"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		binary := filepath.Join(directory, command)
		build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/"+command)
		build.Dir = root
		var output commandOutput
		build.Stdout = &output
		build.Stderr = &output
		err := build.Run()
		cancel()
		if err != nil {
			t.Fatalf("build %s: %v\n%s", command, err, output.String())
		}
	}
	return filepath.Join(directory, "agent"), filepath.Join(directory, "server")
}

type commandOutput struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (o *commandOutput) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	const limit = 64 << 10
	remaining := limit - o.data.Len()
	if remaining > 0 {
		_, _ = o.data.Write(data[:min(len(data), remaining)])
	}
	return len(data), nil
}

func (o *commandOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.data.String()
}

type commandProcess struct {
	command *exec.Cmd
	output  commandOutput
	done    chan struct{}
	err     error // Read only after done is closed by the sole Wait goroutine.
}

func startCommand(t *testing.T, binary string, arguments ...string) *commandProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	p := &commandProcess{command: exec.CommandContext(ctx, binary, arguments...), done: make(chan struct{})}
	p.command.Stdout = &p.output
	p.command.Stderr = &p.output
	p.command.Env = commandEnvironment()
	if err := p.command.Start(); err != nil {
		cancel()
		t.Fatalf("start command: %v", err)
	}
	go func() {
		p.err = p.command.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		cancel() // Kill only this owned child if a failed test left it running.
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			t.Error("command did not exit after cleanup cancellation")
		}
	})
	return p
}

func commandEnvironment() []string {
	options := map[string]bool{
		"CONFIG": true, "ADDRESS": true, "STORE_INTERVAL": true, "STORE_FILE": true,
		"FILE_STORAGE_PATH": true, "RESTORE": true, "DATABASE_DSN": true,
		"AUDIT_FILE": true, "AUDIT_URL": true, "KEY": true, "CRYPTO_KEY": true,
		"POLL_INTERVAL": true, "REPORT_INTERVAL": true, "RATE_LIMIT": true,
	}
	var environment []string
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if !options[name] {
			environment = append(environment, variable)
		}
	}
	return environment
}

func (p *commandProcess) signal(t *testing.T, signal os.Signal) {
	t.Helper()
	if err := p.command.Process.Signal(signal); err != nil {
		t.Fatalf("send %s: %v\n%s", signal, err, p.output.String())
	}
}

func (p *commandProcess) wait(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("command did not exit successfully: %v\n%s", p.err, p.output.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("command did not finish its shutdown\n%s", p.output.String())
	}
}

func writeCommandConfig(t *testing.T, configuration any) string {
	t.Helper()
	data, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func testAgentCommandTermination(t *testing.T, binary string, signal os.Signal) {
	ready := make(chan struct{})
	release := make(chan struct{})
	canceled := make(chan struct{})
	errorsSeen := make(chan error, 1)
	var releaseOnce sync.Once
	var requests atomic.Int64
	var counterSum atomic.Int64
	var gaugeCount atomic.Int64
	reportError := func(err error) {
		select {
		case errorsSeen <- err:
		default:
		}
	}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			compressed, err := gzip.NewReader(r.Body)
			if err != nil {
				reportError(fmt.Errorf("decode agent gzip: %w", err))
				http.Error(w, "invalid gzip", http.StatusBadRequest)
				return
			}
			defer compressed.Close()
			reader = compressed
		}
		var metrics []model.Metrics
		if err := json.NewDecoder(reader).Decode(&metrics); err != nil {
			reportError(fmt.Errorf("decode agent metrics: %w", err))
			http.Error(w, "invalid metrics", http.StatusBadRequest)
			return
		}
		for _, metric := range metrics {
			if metric.ID == "PollCount" && metric.MType == model.Counter && metric.Delta != nil {
				counterSum.Add(*metric.Delta)
			}
			if metric.MType == model.Gauge && metric.Value != nil {
				gaugeCount.Add(1)
			}
		}
		if requests.Add(1) == 1 {
			close(ready)
			select {
			case <-release:
			case <-r.Context().Done():
				close(canceled)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(receiver.Close)
	configuration := writeCommandConfig(t, map[string]any{
		"address": receiver.URL, "report_interval": "20ms", "poll_interval": "10ms", "rate_limit": 1,
	})
	process := startCommand(t, binary, "-c", configuration)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	select {
	case <-ready:
	case err := <-errorsSeen:
		t.Fatal(err)
	case <-process.done:
		t.Fatalf("agent exited before sending metrics: %v\n%s", process.err, process.output.String())
	case <-time.After(5 * time.Second):
		t.Fatalf("agent did not start a report\n%s", process.output.String())
	}
	process.signal(t, signal)
	select {
	case <-canceled:
		t.Fatal("termination canceled the in-flight agent request")
	case <-process.done:
		t.Fatalf("agent exited before its pending HTTP response: %v\n%s", process.err, process.output.String())
	case <-time.After(100 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	process.wait(t)
	select {
	case <-canceled:
		t.Fatal("termination canceled the in-flight agent request")
	case err := <-errorsSeen:
		t.Fatal(err)
	default:
	}
	if requests.Load() < 2 || counterSum.Load() <= 0 || gaugeCount.Load() == 0 {
		t.Fatalf("agent did not deliver a final batch: requests=%d counterSum=%d gauges=%d", requests.Load(), counterSum.Load(), gaugeCount.Load())
	}
}

func testServerCommandTermination(t *testing.T, binary string, signal os.Signal) {
	ready := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	var readyOnce sync.Once
	auditReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		readyOnce.Do(func() { close(ready) })
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(auditReceiver.Close)
	address := availableCommandAddress(t)
	filename := filepath.Join(t.TempDir(), "metrics.json")
	configuration := writeCommandConfig(t, map[string]any{
		"address": address, "store_file": filename, "store_interval": "1h", "audit_url": auditReceiver.URL,
	})
	process := startCommand(t, binary, "-config", configuration)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	waitCommandServer(t, process, address)
	type result struct {
		status int
		err    error
	}
	responseDone := make(chan result, 1)
	requestContext, cancelRequest := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancelRequest)
	go func() {
		request, err := http.NewRequestWithContext(requestContext, http.MethodPost, "http://"+address+"/updates/", strings.NewReader(`[{"id":"PollCount","type":"counter","delta":7},{"id":"Alloc","type":"gauge","value":12.5}]`))
		if err != nil {
			responseDone <- result{err: err}
			return
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			responseDone <- result{err: err}
			return
		}
		defer response.Body.Close()
		_, err = io.Copy(io.Discard, response.Body)
		responseDone <- result{status: response.StatusCode, err: err}
	}()
	select {
	case <-ready:
	case response := <-responseDone:
		t.Fatalf("server update returned before audit delivery: %+v\n%s", response, process.output.String())
	case <-process.done:
		t.Fatalf("server exited before audit delivery: %v\n%s", process.err, process.output.String())
	case <-time.After(5 * time.Second):
		t.Fatalf("server did not start audit delivery\n%s", process.output.String())
	}
	process.signal(t, signal)
	select {
	case response := <-responseDone:
		t.Fatalf("server finished an active request before audit was released: %+v", response)
	case <-process.done:
		t.Fatalf("server exited before the active handler finished: %v\n%s", process.err, process.output.String())
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("server persisted its final snapshot before draining handlers: %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case response := <-responseDone:
		if response.err != nil || response.status != http.StatusOK {
			t.Fatalf("in-flight update did not succeed: %+v\n%s", response, process.output.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not finish the in-flight update")
	}
	process.wait(t)
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatalf("server did not save its final metrics: %v", err)
	}
	var metrics []model.Metrics
	if err := json.Unmarshal(data, &metrics); err != nil {
		t.Fatalf("invalid final metrics snapshot: %v", err)
	}
	var counterFound, gaugeFound bool
	for _, metric := range metrics {
		counterFound = counterFound || metric.ID == "PollCount" && metric.MType == model.Counter && metric.Delta != nil && *metric.Delta == 7
		gaugeFound = gaugeFound || metric.ID == "Alloc" && metric.MType == model.Gauge && metric.Value != nil && *metric.Value == 12.5
	}
	if len(metrics) != 2 || !counterFound || !gaugeFound {
		t.Fatalf("final snapshot does not contain the successful update: %s", data)
	}
}

func availableCommandAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

func waitCommandServer(t *testing.T, process *commandProcess, address string) {
	t.Helper()
	client := &http.Client{Timeout: 200 * time.Millisecond}
	defer client.CloseIdleConnections()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		response, err := client.Get("http://" + address + "/")
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-process.done:
			t.Fatalf("server exited before accepting requests: %v\n%s", process.err, process.output.String())
		case <-deadline.C:
			t.Fatalf("server did not begin accepting requests\n%s", process.output.String())
		case <-ticker.C:
		}
	}
}
