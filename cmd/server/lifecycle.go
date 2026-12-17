package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// serveUntilShutdown runs serve until ctx is canceled or serving stops. The
// signal context controls accepting requests, not their execution. Shutdown
// closes listeners and idle connections, then waits for active handlers without
// canceling them or imposing a separate shutdown deadline. Only after it returns
// may callers close persistence, database, or audit resources.
func serveUntilShutdown(ctx context.Context, server *http.Server, serve func() error) error {
	stopped := make(chan error, 1)
	go func() { stopped <- serve() }()

	var serveErr error
	serveStopped := false
	select {
	case <-ctx.Done():
	case serveErr = <-stopped:
		serveStopped = true
	}

	shutdownErr := server.Shutdown(context.WithoutCancel(ctx))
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
