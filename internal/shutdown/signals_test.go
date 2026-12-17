package shutdown

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNotifyContextParentCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx, stop := NotifyContext(parent)
	defer stop()
	if ctx.Err() != nil {
		t.Fatalf("new context is canceled: %v", ctx.Err())
	}
	cancel()
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Errorf("context error = %v, want canceled", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("parent cancellation did not stop signal context")
	}
}

func TestNotifyContextStopIsIdempotent(t *testing.T) {
	parent := context.Background()
	ctx, stop := NotifyContext(parent)
	defer stop()
	stop()
	stop()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("stopped context error = %v, want canceled", ctx.Err())
	}
	if parent.Err() != nil {
		t.Fatal("stopping signal context canceled its parent")
	}
}
