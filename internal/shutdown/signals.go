// Package shutdown provides the termination signals shared by both commands.
package shutdown

import (
	"context"
	"os/signal"
	"syscall"
)

// NotifyContext is canceled by SIGTERM, SIGINT, SIGQUIT, or cancellation of
// parent. Call stop after draining work and closing resources to unregister
// signal handling. Canceling this context should stop accepting new work, while
// work already accepted must use its own context until it completes.
func NotifyContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT)
}
