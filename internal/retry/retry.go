// Package retry provides a bounded retry policy and predicates for identifying
// network dial failures and PostgreSQL connection errors.
package retry

import (
	"context"
	"database/sql/driver"
	"errors"
	"net"
	"strings"
	"time"
)

// Policy retries an operation up to three times after its initial attempt,
// waiting one, three, and five seconds between attempts. Its zero value uses
// timers that respect context cancellation.
type Policy struct {
	// Wait optionally replaces the timer used between attempts. It receives the
	// operation's context and the requested delay; an error stops the retry loop.
	// A nil Wait uses a timer that can be interrupted by context cancellation.
	Wait func(context.Context, time.Duration) error
}

// Do calls operation until it succeeds, returns an error rejected by retriable,
// or exhausts the initial attempt and three retries. It checks ctx before each
// attempt and uses Wait between retries. The returned error is the final
// operation error, a waiting error, or ctx.Err(); operation itself is responsible
// for honoring ctx while it is running.
func (p Policy) Do(ctx context.Context, operation func() error, retriable func(error) bool) error {
	delays := [...]time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	wait := p.Wait
	if wait == nil {
		wait = waitContext
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := operation()
		if err == nil || attempt == len(delays) || !retriable(err) {
			return err
		}
		if err := wait(ctx, delays[attempt]); err != nil {
			return err
		}
	}
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// IsDialError reports whether err wraps a net.OpError for a dial operation,
// excluding context cancellation. Response and read errors are not retried
// because replaying an already delivered counter batch could count it twice.
func IsDialError(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// IsPostgresConnectionError reports whether err is a PostgreSQL connection error.
// It recognizes SQLSTATE class 08, driver.ErrBadConn, and wrapped net.OpError
// values, but excludes context cancellation and deadline errors. When err has a
// SQLState method, its SQLSTATE class determines the result.
func IsPostgresConnectionError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var pgError interface{ SQLState() string }
	if errors.As(err, &pgError) {
		return strings.HasPrefix(pgError.SQLState(), "08")
	}
	var op *net.OpError
	return errors.Is(err, driver.ErrBadConn) || errors.As(err, &op)
}
