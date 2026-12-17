package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const httpShutdownTimeout = 30 * time.Second

// serveUntilShutdown runs serve until ctx is canceled or serving stops.
// The signal context controls accepting requests, not their execution.
// Shutdown waits for active handlers up to timeout. If handlers
// do not finish in time, the server is forcibly closed and the timeout is
// returned to the caller. Closing connections cancels their request contexts;
// it does not wait for handlers that ignore cancellation.
func serveUntilShutdown(ctx context.Context, server *http.Server, timeout time.Duration, serve func() error) error {
	stopped := make(chan error, 1)
	go func() { stopped <- serve() }()

	var serveErr error
	serveStopped := false
	select {
	case <-ctx.Done():
	case serveErr = <-stopped:
		serveStopped = true
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		timeout,
	)
	defer cancel()

	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = fmt.Errorf("graceful HTTP shutdown failed; forcing server close: %w", shutdownErr)

		if closeErr := server.Close(); closeErr != nil {
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("force close HTTP server: %w", closeErr))
		}
	}

	if !serveStopped {
		serveErr = <-stopped
	}

	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	if serveErr != nil {
		serveErr = fmt.Errorf("serve HTTP: %w", serveErr)
	}
	if shutdownErr != nil {
		shutdownErr = fmt.Errorf("drain HTTP handlers: %w", shutdownErr)
	}

	return errors.Join(serveErr, shutdownErr)
}
