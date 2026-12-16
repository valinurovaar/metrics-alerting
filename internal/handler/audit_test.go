package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"metrics-alerting/internal/audit"
	"metrics-alerting/internal/model"
	"metrics-alerting/internal/signature"
	"metrics-alerting/internal/storage"
)

type auditObserverFunc func(context.Context, audit.Event) error

func (f auditObserverFunc) Notify(ctx context.Context, event audit.Event) error {
	return f(ctx, event)
}

func TestSuccessfulMetricUpdatesEmitAudit(t *testing.T) {
	for _, tt := range []struct {
		name       string
		path       string
		body       string
		remoteAddr string
		wantIP     string
		wantIDs    []string
		compressed bool
	}{
		{"URL gauge", "/update/gauge/Alloc/42", "", "192.168.0.42:1234", "192.168.0.42", []string{"Alloc"}, false},
		{"URL counter", "/update/counter/Frees/2", "", "[2001:db8::42]:1234", "2001:db8::42", []string{"Frees"}, false},
		{"JSON gauge", "/update", `{"id":"Alloc","type":"gauge","value":42}`, "192.168.0.42", "192.168.0.42", []string{"Alloc"}, false},
		{"JSON counter", "/update/", `{"id":"Frees","type":"counter","delta":2}`, "2001:db8::42", "2001:db8::42", []string{"Frees"}, false},
		{"batch", "/updates", `[{"id":"Alloc","type":"gauge","value":42},{"id":"Frees","type":"counter","delta":2},{"id":"Frees","type":"counter","delta":3}]`, "192.168.0.42:1234", "192.168.0.42", []string{"Alloc", "Frees", "Frees"}, false},
		{"signed gzip batch", "/updates/", `[{"id":"Alloc","type":"gauge","value":42},{"id":"Frees","type":"counter","delta":2}]`, "[::1]:1234", "::1", []string{"Alloc", "Frees"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stor := storage.NewMemStorage()
			server := NewMetricsServer(stor, zap.NewNop())
			var events []audit.Event
			server.SetAuditor(auditObserverFunc(func(ctx context.Context, event audit.Event) error {
				all, err := stor.GetAllMetrics(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, id := range event.Metrics {
					found := false
					for _, metric := range all {
						found = found || metric.ID == id
					}
					if !found {
						t.Errorf("audit emitted before metric %q was stored", id)
					}
				}
				events = append(events, event)
				return nil
			}))

			var body bytes.Buffer
			if tt.compressed {
				gz := gzip.NewWriter(&body)
				if _, err := gz.Write([]byte(tt.body)); err != nil {
					t.Fatal(err)
				}
				if err := gz.Close(); err != nil {
					t.Fatal(err)
				}
				server.SetKey("test-key")
			} else {
				body.WriteString(tt.body)
			}
			req := httptest.NewRequest(http.MethodPost, tt.path, bytes.NewReader(body.Bytes()))
			req.RemoteAddr = tt.remoteAddr
			req.Header.Set("X-Forwarded-For", "203.0.113.10")
			if tt.compressed {
				req.Header.Set("Content-Encoding", "gzip")
				req.Header.Set(signature.Header, signature.Calculate(body.Bytes(), "test-key"))
			}
			before := time.Now().Unix()
			w := httptest.NewRecorder()
			server.Routes().ServeHTTP(w, req)
			after := time.Now().Unix()

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body)
			}
			if len(events) != 1 {
				t.Fatalf("audit events = %d, want 1", len(events))
			}
			event := events[0]
			if !reflect.DeepEqual(event.Metrics, tt.wantIDs) {
				t.Errorf("metric IDs = %v, want %v", event.Metrics, tt.wantIDs)
			}
			if event.IPAddress != tt.wantIP {
				t.Errorf("IP = %q, want %q", event.IPAddress, tt.wantIP)
			}
			if event.TS < before || event.TS > after {
				t.Errorf("timestamp = %d, want between %d and %d", event.TS, before, after)
			}
		})
	}
}

func TestAuditNotEmittedForRejectedOrReadRequests(t *testing.T) {
	for _, tt := range []struct {
		name   string
		method string
		path   string
		body   string
		status int
		header string
	}{
		{"invalid URL type", http.MethodPost, "/update/invalid/Alloc/42", "", http.StatusBadRequest, ""},
		{"invalid URL value", http.MethodPost, "/update/gauge/Alloc/bad", "", http.StatusBadRequest, ""},
		{"invalid JSON", http.MethodPost, "/update/", "broken", http.StatusBadRequest, ""},
		{"missing ID", http.MethodPost, "/update/", `{"type":"gauge","value":42}`, http.StatusNotFound, ""},
		{"missing delta", http.MethodPost, "/update/", `{"id":"Frees","type":"counter"}`, http.StatusBadRequest, ""},
		{"invalid batch", http.MethodPost, "/updates/", `[{"id":"Frees","type":"counter","delta":2},{"id":"Alloc","type":"gauge"}]`, http.StatusBadRequest, ""},
		{"empty batch", http.MethodPost, "/updates/", `[]`, http.StatusOK, ""},
		{"null batch", http.MethodPost, "/updates/", `null`, http.StatusOK, ""},
		{"invalid signature", http.MethodPost, "/update/", `{"id":"Alloc","type":"gauge","value":42}`, http.StatusBadRequest, signature.Header},
		{"invalid gzip", http.MethodPost, "/updates/", "broken", http.StatusBadRequest, "Content-Encoding"},
		{"list", http.MethodGet, "/", "", http.StatusOK, ""},
		{"read URL", http.MethodGet, "/value/counter/Frees", "", http.StatusOK, ""},
		{"read JSON", http.MethodPost, "/value/", `{"id":"Frees","type":"counter"}`, http.StatusOK, ""},
		{"ping", http.MethodGet, "/ping", "", http.StatusOK, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stor := storage.NewMemStorage()
			delta := int64(1)
			if err := stor.Update(context.Background(), &model.Metrics{ID: "Frees", MType: model.Counter, Delta: &delta}); err != nil {
				t.Fatal(err)
			}
			server := NewMetricsServer(stor, zap.NewNop(), databaseStub{})
			calls := 0
			server.SetAuditor(auditObserverFunc(func(context.Context, audit.Event) error {
				calls++
				return nil
			}))
			server.SetKey("test-key")
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			if tt.header == "Content-Encoding" {
				req.Header.Set(tt.header, "gzip")
			} else if tt.header != "" {
				req.Header.Set(tt.header, "invalid")
			}
			w := httptest.NewRecorder()
			server.Routes().ServeHTTP(w, req)
			if w.Code != tt.status {
				t.Errorf("status = %d, want %d", w.Code, tt.status)
			}
			if calls != 0 {
				t.Errorf("audit calls = %d, want 0", calls)
			}
		})
	}
}

type auditFailingStorage struct {
	storage.Storage
}

func (auditFailingStorage) Update(context.Context, *model.Metrics) error {
	return errors.New("storage unavailable")
}

func (auditFailingStorage) UpdateBatch(context.Context, []model.Metrics) error {
	return errors.New("storage unavailable")
}

func TestMetricUpdateAuditFailureHandling(t *testing.T) {
	for _, endpoint := range []struct {
		path string
		body string
	}{
		{"/update/counter/Frees/2", ""},
		{"/update/", `{"id":"Frees","type":"counter","delta":2}`},
		{"/updates/", `[{"id":"Frees","type":"counter","delta":2}]`},
	} {
		for _, mode := range []string{"disabled", "storage failure", "audit failure"} {
			t.Run(endpoint.path+"/"+mode, func(t *testing.T) {
				var stor storage.Storage = storage.NewMemStorage()
				if mode == "storage failure" {
					stor = auditFailingStorage{Storage: stor}
				}
				core, logs := observer.New(zap.ErrorLevel)
				server := NewMetricsServer(stor, zap.New(core))
				calls := 0
				if mode != "disabled" {
					server.SetAuditor(auditObserverFunc(func(context.Context, audit.Event) error {
						calls++
						return errors.New("audit unavailable")
					}))
				}
				w := httptest.NewRecorder()
				server.Routes().ServeHTTP(w, httptest.NewRequest(http.MethodPost, endpoint.path, strings.NewReader(endpoint.body)))
				wantStatus, wantCalls := http.StatusOK, 0
				if mode == "storage failure" {
					wantStatus = http.StatusInternalServerError
				} else if mode == "audit failure" {
					wantCalls = 1
					if logs.FilterMessage("failed to deliver audit event").Len() != 1 {
						t.Error("audit failure was not logged")
					}
				}
				if w.Code != wantStatus || calls != wantCalls {
					t.Errorf("status/audit calls = %d/%d, want %d/%d", w.Code, calls, wantStatus, wantCalls)
				}
				if mode != "storage failure" {
					metric, ok, err := stor.GetMetric(context.Background(), "Frees", model.Counter)
					if err != nil || !ok || metric.Delta == nil || *metric.Delta != 2 {
						t.Errorf("metric was not stored: %+v, %v", metric, err)
					}
				}
			})
		}
	}
}

func TestMetricUpdateAuditDeliveryTimeout(t *testing.T) {
	for _, endpoint := range []struct {
		name string
		path string
		body string
	}{
		{"URL", "/update/counter/Frees/2", ""},
		{"JSON", "/update/", `{"id":"Frees","type":"counter","delta":2}`},
		{"batch", "/updates/", `[{"id":"Frees","type":"counter","delta":2}]`},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stor := storage.NewMemStorage()
				core, logs := observer.New(zap.ErrorLevel)
				server := NewMetricsServer(stor, zap.New(core))
				var deliveryErr error
				server.SetAuditor(auditObserverFunc(func(ctx context.Context, _ audit.Event) error {
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("audit delivery has no deadline")
					}
					<-ctx.Done()
					deliveryErr = ctx.Err()
					return deliveryErr
				}))

				start := time.Now()
				w := httptest.NewRecorder()
				server.Routes().ServeHTTP(w, httptest.NewRequest(http.MethodPost, endpoint.path, strings.NewReader(endpoint.body)))
				if elapsed := time.Since(start); elapsed != 5*time.Second {
					t.Errorf("audit delay = %v, want 5s", elapsed)
				}
				if !errors.Is(deliveryErr, context.DeadlineExceeded) {
					t.Errorf("audit error = %v, want context.DeadlineExceeded", deliveryErr)
				}
				if w.Code != http.StatusOK {
					t.Errorf("status = %d, want 200", w.Code)
				}
				metric, ok, err := stor.GetMetric(context.Background(), "Frees", model.Counter)
				if err != nil || !ok || metric.Delta == nil || *metric.Delta != 2 {
					t.Errorf("metric was not stored: %+v, %v", metric, err)
				}
				entries := logs.FilterMessage("failed to deliver audit event").All()
				if len(entries) != 1 {
					t.Fatalf("audit error log entries = %d, want 1", len(entries))
				}
				if got := entries[0].ContextMap()["error"]; got != context.DeadlineExceeded.Error() {
					t.Errorf("logged audit error = %v, want %q", got, context.DeadlineExceeded)
				}
			})
		})
	}
}

type auditCancelingStorage struct {
	storage.Storage
	cancel context.CancelFunc
}

func (s auditCancelingStorage) Update(ctx context.Context, metric *model.Metrics) error {
	if err := s.Storage.Update(ctx, metric); err != nil {
		return err
	}
	s.cancel()
	return nil
}

func TestStoredMetricAuditSurvivesRequestCancellation(t *testing.T) {
	type contextKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "request-value"))
	defer cancel()
	stor := auditCancelingStorage{Storage: storage.NewMemStorage(), cancel: cancel}
	server := NewMetricsServer(stor, zap.NewNop())
	called := false
	var deliveryCtx context.Context
	server.SetAuditor(auditObserverFunc(func(auditCtx context.Context, event audit.Event) error {
		called = true
		deliveryCtx = auditCtx
		if ctx.Err() == nil {
			t.Error("request context was not canceled after storing the metric")
		}
		if err := auditCtx.Err(); err != nil {
			t.Errorf("audit context is canceled: %v", err)
		}
		if got := auditCtx.Value(contextKey{}); got != "request-value" {
			t.Errorf("audit context value = %v, want request-value", got)
		}
		return nil
	}))
	req := httptest.NewRequest(http.MethodPost, "/update/counter/Frees/2", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	server.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !called {
		t.Errorf("status/audit called = %d/%t, want 200/true", w.Code, called)
	}
	if deliveryCtx != nil && !errors.Is(deliveryCtx.Err(), context.Canceled) {
		t.Errorf("audit context after successful delivery = %v, want context.Canceled", deliveryCtx.Err())
	}
}

func TestStoredMetricAuditSurvivesRequestDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		server := NewMetricsServer(storage.NewMemStorage(), zap.NewNop())
		var deliveryCtx context.Context
		server.SetAuditor(auditObserverFunc(func(auditCtx context.Context, _ audit.Event) error {
			deliveryCtx = auditCtx
			time.Sleep(2 * time.Second)
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("request context error = %v, want context.DeadlineExceeded", ctx.Err())
			}
			if err := auditCtx.Err(); err != nil {
				t.Errorf("audit stopped at the original request deadline: %v", err)
			}
			return nil
		}))
		start := time.Now()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/update/counter/Frees/2", nil).WithContext(ctx)
		server.Routes().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", w.Code)
		}
		if elapsed := time.Since(start); elapsed != 2*time.Second {
			t.Errorf("successful audit delay = %v, want 2s", elapsed)
		}
		if deliveryCtx == nil {
			t.Fatal("audit was not called")
		}
		if !errors.Is(deliveryCtx.Err(), context.Canceled) {
			t.Errorf("audit context after successful delivery = %v, want context.Canceled", deliveryCtx.Err())
		}
	})
}

func TestMetricBatchAuditDeliveredToFileAndHTTP(t *testing.T) {
	received := make(chan audit.Event, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("audit request method/content type = %s/%s", r.Method, r.Header.Get("Content-Type"))
		}
		var event audit.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode audit HTTP event: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- event
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()

	path := filepath.Join(t.TempDir(), "audit.jsonl")
	fileObserver, err := audit.NewFileObserver(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fileObserver.Close()
	httpObserver, err := audit.NewHTTPObserver(receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	server := NewMetricsServer(storage.NewMemStorage(), zap.NewNop())
	server.SetAuditor(audit.NewDispatcher(fileObserver, httpObserver))
	req := httptest.NewRequest(http.MethodPost, "/updates/", strings.NewReader(`[{"id":"Alloc","type":"gauge","value":42},{"id":"Frees","type":"counter","delta":2}]`))
	req.RemoteAddr = "192.168.0.42:1234"
	w := httptest.NewRecorder()
	before := time.Now().Unix()
	server.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fileEvent audit.Event
	if err := json.Unmarshal(data, &fileEvent); err != nil {
		t.Fatalf("decode audit file event: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || fields["ts"] == nil || fields["metrics"] == nil || fields["ip_address"] == nil {
		t.Errorf("unexpected audit JSON schema: %s", data)
	}
	if !bytes.HasSuffix(data, []byte("\n")) || bytes.Count(data, []byte("\n")) != 1 {
		t.Errorf("want one newline-terminated audit record, got %q", data)
	}
	if fileEvent.TS < before || fileEvent.TS > time.Now().Unix() || fileEvent.IPAddress != "192.168.0.42" ||
		!reflect.DeepEqual(fileEvent.Metrics, []string{"Alloc", "Frees"}) {
		t.Errorf("unexpected audit event: %+v", fileEvent)
	}
	select {
	case httpEvent := <-received:
		if !reflect.DeepEqual(httpEvent, fileEvent) {
			t.Errorf("HTTP event = %+v, want file event %+v", httpEvent, fileEvent)
		}
	default:
		t.Fatal("HTTP receiver did not receive the audit event")
	}
}
