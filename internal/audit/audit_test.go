package audit

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
)

type observerFunc func(context.Context, Event) error

func (f observerFunc) Notify(ctx context.Context, event Event) error {
	return f(ctx, event)
}

func TestDispatcherNotifiesAllObservers(t *testing.T) {
	firstErr := errors.New("file unavailable")
	lastErr := errors.New("remote unavailable")
	event := Event{TS: 12345678, Metrics: []string{"Alloc", "Frees"}, IPAddress: "192.168.0.42"}
	var calls []int
	observers := []Observer{
		observerFunc(func(_ context.Context, received Event) error {
			calls = append(calls, 1)
			received.Metrics[0] = "changed"
			return firstErr
		}),
		observerFunc(func(_ context.Context, received Event) error {
			calls = append(calls, 2)
			if !reflect.DeepEqual(received, event) {
				t.Errorf("received event = %+v, want %+v", received, event)
			}
			return nil
		}),
		observerFunc(func(context.Context, Event) error {
			calls = append(calls, 3)
			return lastErr
		}),
	}
	dispatcher := NewDispatcher(observers...)
	// Replacing the caller's slice must not change the subscription list.
	observers[0] = nil
	err := dispatcher.Notify(context.Background(), event)
	if !errors.Is(err, firstErr) || !errors.Is(err, lastErr) {
		t.Fatalf("Notify error = %v, want both observer errors", err)
	}
	if !reflect.DeepEqual(calls, []int{1, 2, 3}) {
		t.Errorf("observer calls = %v, want [1 2 3]", calls)
	}
	if event.Metrics[0] != "Alloc" {
		t.Errorf("Notify changed caller's event: %+v", event)
	}
}

func TestDispatcherWithoutObservers(t *testing.T) {
	if err := NewDispatcher().Notify(context.Background(), Event{}); err != nil {
		t.Fatalf("Notify without observers: %v", err)
	}
}

func TestDispatcherConcurrentNotify(t *testing.T) {
	const count = 50
	var mu sync.Mutex
	var received int
	dispatcher := NewDispatcher(observerFunc(func(context.Context, Event) error {
		mu.Lock()
		received++
		mu.Unlock()
		return nil
	}))
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := dispatcher.Notify(context.Background(), Event{Metrics: []string{"Alloc"}}); err != nil {
				t.Errorf("Notify: %v", err)
			}
		}()
	}
	wg.Wait()
	if received != count {
		t.Errorf("received %d events, want %d", received, count)
	}
}
