package audit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"metrics-alerting/internal/retry"
)

func TestHTTPObserverPostsJSON(t *testing.T) {
	event := Event{TS: 12345678, Metrics: []string{"Alloc", "Frees"}, IPAddress: "192.168.0.42"}
	receivedEvents := make(chan Event, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/audit?source=metrics" {
			t.Errorf("request = %s %s, want POST /audit?source=metrics", r.Method, r.URL.RequestURI())
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var received Event
		if err := json.Unmarshal(body, &received); err != nil {
			t.Error(err)
		}
		receivedEvents <- received
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(body, &fields); err != nil || len(fields) != 3 || fields["ts"] == nil || fields["metrics"] == nil || fields["ip_address"] == nil {
			t.Errorf("incorrect event JSON: %s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	observer, err := NewHTTPObserver(server.URL + "/audit?source=metrics")
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.Notify(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	received := <-receivedEvents
	if !reflect.DeepEqual(received, event) {
		t.Errorf("received = %+v, want %+v", received, event)
	}
}

func TestHTTPObserverValidatesURL(t *testing.T) {
	for _, address := range []string{"", "/audit", "localhost:8080/audit", "ftp://example.com/audit", "http://", "http://:8080/audit", "http://bad host/audit"} {
		t.Run(address, func(t *testing.T) {
			if _, err := NewHTTPObserver(address); err == nil {
				t.Fatalf("NewHTTPObserver(%q) must fail", address)
			}
		})
	}
	for _, address := range []string{"http://example.com/audit", "https://example.com/audit?source=metrics"} {
		if _, err := NewHTTPObserver(address); err != nil {
			t.Errorf("NewHTTPObserver(%q): %v", address, err)
		}
	}
}

func TestHTTPObserverRejectsErrorStatuses(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(status)
			}))
			defer server.Close()
			observer, err := NewHTTPObserver(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			if err := observer.Notify(context.Background(), Event{}); err == nil {
				t.Fatal("Notify must report receiver failure")
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("requests = %d, want 1", got)
			}
		})
	}
}

func TestHTTPObserverDoesNotFollowRedirects(t *testing.T) {
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusFound)
	}))
	defer server.Close()
	observer, err := NewHTTPObserver(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.Notify(context.Background(), Event{}); err == nil {
		t.Fatal("Notify must report redirect status")
	}
	if redirected.Load() {
		t.Fatal("observer followed receiver redirect")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestHTTPObserverRetriesDialErrorsWithFreshRequests(t *testing.T) {
	observer, err := NewHTTPObserver("https://example.com/audit")
	if err != nil {
		t.Fatal(err)
	}
	var delays []time.Duration
	observer.retryPolicy = retry.Policy{Wait: func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}}
	event := Event{TS: 12345678, Metrics: []string{"Alloc", "Frees"}, IPAddress: "192.168.0.42"}
	expectedBody, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var previousRequest *http.Request
	body := &trackingBody{Reader: strings.NewReader("accepted")}
	observer.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		defer r.Body.Close()
		if r == previousRequest {
			t.Error("retry reused the previous request")
		}
		previousRequest = r
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s with Content-Type %q, want POST application/json", r.Method, r.Header.Get("Content-Type"))
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(expectedBody) {
			t.Errorf("attempt %d body = %s, want %s", calls, data, expectedBody)
		}
		if calls < 4 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: body}, nil
	})
	if err := observer.Notify(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Errorf("requests = %d, want 4", calls)
	}
	if want := []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}; !reflect.DeepEqual(delays, want) {
		t.Errorf("retry delays = %v, want %v", delays, want)
	}
	if !body.closed {
		t.Error("response body was not closed after retry")
	}
}

func TestHTTPObserverDoesNotRetryNonDialErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "transport", err: errors.New("transport failed")},
		{name: "read", err: &net.OpError{Op: "read", Net: "tcp", Err: io.ErrUnexpectedEOF}},
	} {
		t.Run(test.name, func(t *testing.T) {
			observer, err := NewHTTPObserver("https://example.com/audit")
			if err != nil {
				t.Fatal(err)
			}
			observer.retryPolicy = retry.Policy{Wait: func(context.Context, time.Duration) error {
				t.Error("non-dial error triggered a retry")
				return errors.New("unexpected retry")
			}}
			calls := 0
			observer.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				_ = r.Body.Close()
				return nil, test.err
			})
			if err := observer.Notify(context.Background(), Event{}); !errors.Is(err, test.err) {
				t.Errorf("Notify error = %v, want %v", err, test.err)
			}
			if calls != 1 {
				t.Errorf("requests = %d, want 1", calls)
			}
		})
	}
}

func TestHTTPObserverCancelsDuringRetryBackoff(t *testing.T) {
	observer, err := NewHTTPObserver("https://example.com/audit")
	if err != nil {
		t.Fatal(err)
	}
	waitStarted := make(chan struct{})
	observer.retryPolicy = retry.Policy{Wait: func(ctx context.Context, _ time.Duration) error {
		close(waitStarted)
		<-ctx.Done()
		return ctx.Err()
	}}
	calls := 0
	observer.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		_ = r.Body.Close()
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- observer.Notify(ctx, Event{})
	}()
	select {
	case <-waitStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("Notify did not enter retry backoff")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Notify error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Notify did not stop after cancellation")
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
}

func TestHTTPObserverCancellationAndTimeout(t *testing.T) {
	observer, err := NewHTTPObserver("https://example.com/audit")
	if err != nil {
		t.Fatal(err)
	}
	if observer.client.Timeout <= 0 {
		t.Fatal("HTTP observer must have a finite timeout")
	}
	observer.client.Timeout = 20 * time.Millisecond
	observer.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := observer.Notify(ctx, Event{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Notify error = %v, want context.Canceled", err)
	}
	if err := observer.Notify(context.Background(), Event{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout error = %v, want context.DeadlineExceeded", err)
	}
}

type trackingBody struct {
	io.Reader
	closed bool
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

func TestHTTPObserverClosesResponseBody(t *testing.T) {
	observer, err := NewHTTPObserver("https://example.com/audit")
	if err != nil {
		t.Fatal(err)
	}
	body := &trackingBody{Reader: strings.NewReader("accepted")}
	observer.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})
	if err := observer.Notify(context.Background(), Event{}); err != nil {
		t.Fatal(err)
	}
	if !body.closed {
		t.Fatal("response body was not closed")
	}
}
