// Package audit delivers metric request events to registered observers.
package audit

import (
	"context"
	"errors"
	"fmt"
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
// Its observer list is immutable. Observers must support concurrent Notify calls
// if the dispatcher is used concurrently.
type Dispatcher struct {
	observers []Observer
}

// NewDispatcher creates a dispatcher with a copy of the supplied observer list.
// Observers must be non-nil. With no observers, notifications succeed without
// delivering any events.
func NewDispatcher(observers ...Observer) *Dispatcher {
	return &Dispatcher{observers: append([]Observer(nil), observers...)}
}

// Notify delivers independent copies of event to observers in registration order.
// It forwards ctx to each observer and attempts every delivery, returning a joined
// error if any observer fails, or nil if all observers succeed.
func (d *Dispatcher) Notify(ctx context.Context, event Event) error {
	var errs []error
	for _, observer := range d.observers {
		// Give observers independent event data so one cannot change another's event.
		copy := event
		copy.Metrics = append([]string{}, event.Metrics...)
		if err := observer.Notify(ctx, copy); err != nil {
			errs = append(errs, fmt.Errorf("notify audit observer %T: %w", observer, err))
		}
	}
	return errors.Join(errs...)
}
