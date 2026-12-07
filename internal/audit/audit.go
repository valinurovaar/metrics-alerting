// Package audit delivers metric request events to registered observers.
package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Event describes a successfully processed metric update request.
type Event struct {
	// TS is the request processing time as a Unix timestamp in seconds.
	TS int64 `json:"ts"`
	// Metrics contains the updated metric identifiers in request order.
	Metrics []string `json:"metrics"`
	// IPAddress is the source address of the client that sent the update.
	IPAddress string `json:"ip_address"`
}

// Observer receives events from a Dispatcher.
type Observer interface {
	// Notify delivers an event using ctx for cancellation and deadlines.
	// A delivery failure is returned to the caller.
	Notify(context.Context, Event) error
}

// Dispatcher notifies every registered observer, even if another observer fails.
// Its observer list is immutable. Observers must support concurrent Notify calls,
// including when the same observer is registered more than once.
type Dispatcher struct {
	observers []Observer
}

// NewDispatcher creates a dispatcher with a copy of the supplied observer list.
// Observers must be non-nil. With no observers, notifications succeed without
// delivering any events.
func NewDispatcher(observers ...Observer) *Dispatcher {
	return &Dispatcher{observers: append([]Observer(nil), observers...)}
}

// Notify delivers independent copies of event to all observers concurrently.
// It forwards ctx to each observer and waits for every delivery, returning a
// joined error if any observer fails, or nil if all observers succeed.
func (d *Dispatcher) Notify(ctx context.Context, event Event) error {
	errs := make([]error, len(d.observers))
	var wg sync.WaitGroup
	wg.Add(len(d.observers))
	for i, observer := range d.observers {
		// Give observers independent event data so one cannot change another's event.
		eventCopy := event
		eventCopy.Metrics = append([]string{}, event.Metrics...)
		go func(index int, observer Observer, eventCopy Event) {
			defer wg.Done()
			if err := observer.Notify(ctx, eventCopy); err != nil {
				errs[index] = fmt.Errorf("notify audit observer %T: %w", observer, err)
			}
		}(i, observer, eventCopy)
	}
	wg.Wait()
	return errors.Join(errs...)
}
