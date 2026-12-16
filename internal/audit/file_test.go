package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
)

func readFileEvents(t *testing.T, path string) []Event {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		t.Fatalf("audit file must end with a newline, got %q", data)
	}
	lines := bytes.Split(bytes.TrimSuffix(data, []byte{'\n'}), []byte{'\n'})
	events := make([]Event, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal(line, &events[i]); err != nil {
			t.Fatalf("invalid JSON on line %d: %v", i+1, err)
		}
	}
	return events
}

func TestFileObserverAppendsEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	event := Event{TS: 12345678, Metrics: []string{"Alloc", "Frees"}, IPAddress: "192.168.0.42"}
	// Reopening must preserve all previously written events.
	for i := 0; i < 2; i++ {
		observer, err := NewFileObserver(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := observer.Notify(context.Background(), event); err != nil {
			t.Fatal(err)
		}
		if err := observer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if got := readFileEvents(t, path); !reflect.DeepEqual(got, []Event{event, event}) {
		t.Fatalf("file events = %+v, want two copies of %+v", got, event)
	}
}

func TestFileObserverConcurrentWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	observer, err := NewFileObserver(path)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	const count = 50
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			event := Event{TS: int64(i), Metrics: []string{strconv.Itoa(i)}, IPAddress: "::1"}
			if err := observer.Notify(context.Background(), event); err != nil {
				t.Errorf("Notify: %v", err)
			}
		}(i)
	}
	wg.Wait()
	events := readFileEvents(t, path)
	if len(events) != count {
		t.Fatalf("file contains %d events, want %d", len(events), count)
	}
	seen := make(map[int64]bool, count)
	for _, event := range events {
		if seen[event.TS] || event.TS < 0 || event.TS >= count {
			t.Errorf("unexpected or repeated event %+v", event)
		}
		seen[event.TS] = true
		if !reflect.DeepEqual(event.Metrics, []string{strconv.FormatInt(event.TS, 10)}) || event.IPAddress != "::1" {
			t.Errorf("corrupted event %+v", event)
		}
	}
}

func TestFileObserverErrors(t *testing.T) {
	if _, err := NewFileObserver(t.TempDir()); err == nil {
		t.Fatal("opening a directory as an audit file must fail")
	}
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	observer, err := NewFileObserver(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := observer.Notify(ctx, Event{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Notify with canceled context = %v, want context.Canceled", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 0 {
		t.Fatalf("canceled Notify wrote data: %q, error %v", data, err)
	}
	if err := observer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := observer.Notify(context.Background(), Event{}); err == nil {
		t.Fatal("Notify after Close must fail")
	}
}
