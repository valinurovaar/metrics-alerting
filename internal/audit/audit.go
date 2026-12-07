// Package audit delivers metric request events to registered observers.
package audit

import (
	"context"
	"errors"
	"fmt"
)

// Event describes a successfully processed metric update request.
type Event struct {
	TS        int64    `json:"ts"`
	Metrics   []string `json:"metrics"`
	IPAddress string   `json:"ip_address"`
}

// Observer receives events from a Dispatcher.
type Observer interface {
	Notify(context.Context, Event) error
}

// Dispatcher notifies every registered observer, even if another observer fails.
// Its observer list is immutable, so Notify can be called concurrently.
type Dispatcher struct {
	observers []Observer
}

func NewDispatcher(observers ...Observer) *Dispatcher {
	return &Dispatcher{observers: append([]Observer(nil), observers...)}
}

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
