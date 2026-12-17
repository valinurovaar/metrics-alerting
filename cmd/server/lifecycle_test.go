package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"metrics-alerting/internal/config"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/storage"
)

type shutdownListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *shutdownListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func TestServerShutdownDrainsActiveRequestBeforeFinalSnapshot(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tracked := &shutdownListener{Listener: listener, closed: make(chan struct{})}
	t.Cleanup(func() { _ = tracked.Close() })
	path := filepath.Join(t.TempDir(), "metrics.json")
	store, err := storage.NewPersistentMemStorage(storage.PersistenceConfig{
		FilePath: path, StoreInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	requestStarted := make(chan context.Context, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRequest := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseRequest)
	const delta = int64(17)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestStarted <- r.Context()
		<-release
		value := delta
		if err := store.Update(r.Context(), &model.Metrics{ID: "LastBatch", MType: model.Counter, Delta: &value}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "stored")
	})}
	t.Cleanup(func() { _ = server.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		serveErr := serveUntilShutdown(ctx, server, httpShutdownTimeout, func() error { return server.Serve(tracked) })
		done <- errors.Join(serveErr, store.Close())
	}()
	t.Cleanup(func() {
		releaseRequest()
		cancel()
		_ = server.Close()
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Error("server did not stop during test cleanup")
		}
	})
	responseDone := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Get("http://" + listener.Addr().String())
		if err == nil {
			defer response.Body.Close()
			body, readErr := io.ReadAll(response.Body)
			if readErr != nil {
				err = readErr
			} else if response.StatusCode != http.StatusOK || string(body) != "stored" {
				err = errors.New("active request was not stored successfully")
			}
		}
		responseDone <- err
	}()
	var requestContext context.Context
	select {
	case requestContext = <-requestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case <-tracked.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not close the listener")
	}
	if err := requestContext.Err(); err != nil {
		t.Fatalf("shutdown canceled the active request: %v", err)
	}
	if connection, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
		_ = connection.Close()
		t.Error("server accepted a new connection during shutdown")
	}
	select {
	case err := <-done:
		t.Fatalf("shutdown returned before the handler finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final snapshot was written before the handler finished: %v", err)
	}
	releaseRequest()
	select {
	case err := <-responseDone:
		if err != nil {
			t.Fatalf("in-flight response failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight response did not complete")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish after releasing the handler")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var metrics []model.Metrics
	if err := json.Unmarshal(data, &metrics); err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 || metrics[0].ID != "LastBatch" || metrics[0].Delta == nil || *metrics[0].Delta != delta {
		t.Fatalf("final snapshot lost the last in-flight update: %s", data)
	}
}

func TestServeUntilShutdownForcesCloseOnTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	})}
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveUntilShutdown(ctx, server, 20*time.Millisecond, func() error {
			return server.Serve(listener)
		})
	}()
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("shutdown error = %v, want deadline exceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked on active handler")
	}
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("read after forced close = %v, want EOF", err)
	}
}

func TestServeUntilShutdownReturnsServeError(t *testing.T) {
	want := errors.New("listener failed")
	server := &http.Server{}
	if err := serveUntilShutdown(context.Background(), server, httpShutdownTimeout, func() error { return want }); !errors.Is(err, want) {
		t.Fatalf("serve error = %v, want %v", err, want)
	}
}

func TestRunServerPreflightFailuresPreserveSnapshot(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, test := range []struct {
		name   string
		change func(*config.Server, string)
		want   string
	}{
		{"bind", func(cfg *config.Server, dir string) {
			cfg.Address = listener.Addr().String()
			cfg.AuditFile = filepath.Join(dir, "audit.jsonl")
		}, "listen HTTP"},
		{"key", func(cfg *config.Server, dir string) {
			cfg.CryptoKey = filepath.Join(dir, "missing-key.pem")
		}, "load private encryption key"},
		{"audit URL", func(cfg *config.Server, _ string) {
			cfg.AuditURL = "://invalid"
		}, "initialize HTTP audit receiver"},
		{"audit file", func(cfg *config.Server, dir string) {
			cfg.AuditFile = dir
		}, "initialize file audit receiver"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "metrics.json")
			snapshot := []byte("[{\"id\":\"Preserved\",\"type\":\"counter\",\"delta\":42}]\n")
			if err := os.WriteFile(path, snapshot, 0600); err != nil {
				t.Fatal(err)
			}
			cfg := config.Server{Address: "127.0.0.1:0", StoreInterval: time.Hour, StoreFile: path, Restore: false}
			test.change(&cfg, dir)
			err := runServer(context.Background(), cfg, zap.NewNop())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("startup error = %v, want %s", err, test.want)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, snapshot) {
				t.Fatalf("failed startup changed existing snapshot: %q, %v", got, err)
			}
			if test.name == "bind" {
				// The audit file was opened before bind failed; check its handle
				// is released as well (Windows rejects renaming an open handle).
				if err := os.Rename(cfg.AuditFile, filepath.Join(dir, "closed-audit.jsonl")); err != nil {
					t.Fatalf("startup failure left the audit resource open: %v", err)
				}
			}
		})
	}
}

func TestRunServerStorageFailureReleasesListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "invalid-snapshot.json")
	if err := os.WriteFile(path, []byte("invalid JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	err = runServer(context.Background(), config.Server{
		Address: address, StoreFile: path, Restore: true, StoreInterval: time.Hour,
	}, zap.NewNop())
	if err == nil || !strings.Contains(err.Error(), "initialize file storage") {
		t.Fatalf("storage startup error = %v", err)
	}
	rebound, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("storage initialization failure left the listener open: %v", err)
	}
	_ = rebound.Close()
}

func TestRunServerReturnsFinalSaveFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A directory cannot be replaced by a JSON file, so the final rename fails.
	err := runServer(ctx, config.Server{
		Address: "127.0.0.1:0", StoreInterval: time.Hour, StoreFile: t.TempDir(),
	}, zap.NewNop())
	if err == nil || !strings.Contains(err.Error(), "save final metrics snapshot") {
		t.Fatalf("final save error = %v, want a reported snapshot failure", err)
	}
}
