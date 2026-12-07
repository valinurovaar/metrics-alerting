package audit

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

type observerFunc func(context.Context, Event) error

func (f observerFunc) Notify(ctx context.Context, event Event) error {
	return f(ctx, event)
}

func TestDispatcherNotifiesAllObservers(t *testing.T) {
	firstErr := errors.New("file unavailable")
	lastErr := errors.New("remote unavailable")
	event := Event{TS: 12345678, Metrics: []string{"Alloc", "Frees"}, IPAddress: "192.168.0.42"}
	var calls [3]int
	observers := []Observer{
		observerFunc(func(_ context.Context, received Event) error {
			calls[0]++
			received.Metrics[0] = "changed"
			return firstErr
		}),
		observerFunc(func(_ context.Context, received Event) error {
			calls[1]++
			if !reflect.DeepEqual(received, event) {
				t.Errorf("received event = %+v, want %+v", received, event)
			}
			return nil
		}),
		observerFunc(func(context.Context, Event) error {
			calls[2]++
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
	if calls != [3]int{1, 1, 1} {
		t.Errorf("observer call counts = %v, want [1 1 1]", calls)
	}
	if event.Metrics[0] != "Alloc" {
		t.Errorf("Notify changed caller's event: %+v", event)
	}
}

func TestDispatcherWaitsForConcurrentObservers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	observer := observerFunc(func(receivedCtx context.Context, _ Event) error {
		if receivedCtx != ctx {
			t.Errorf("observer received a different context")
		}
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-receivedCtx.Done():
			return receivedCtx.Err()
		}
	})
	done := make(chan error, 1)
	go func() {
		done <- NewDispatcher(observer, observer).Notify(ctx, Event{})
	}()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("Notify returned before every observer started: %v", err)
		case <-timeout.C:
			t.Fatal("observers did not start concurrently")
		}
	}
	select {
	case err := <-done:
		t.Fatalf("Notify returned before observers completed: %v", err)
	default:
	}
	release <- struct{}{}
	release <- struct{}{}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Notify: %v", err)
		}
	case <-timeout.C:
		t.Fatal("Notify did not return after observers completed")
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
