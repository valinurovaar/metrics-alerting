package audit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
