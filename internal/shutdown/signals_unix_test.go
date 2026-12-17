//go:build unix

package shutdown

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestNotifyContextReceivesTerminationSignals(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalSubprocess$")
			command.Env = append(os.Environ(), "METRICS_TEST_SIGNAL_SUBPROCESS=1")
			command.Stderr = os.Stderr
			output, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if command.ProcessState == nil {
					_ = command.Process.Kill()
					_ = command.Wait()
				}
			}()
			ready, err := bufio.NewReader(output).ReadString('\n')
			if err != nil || ready != "ready\n" {
				t.Fatalf("signal subprocess readiness = %q, %v", ready, err)
			}
			if err := command.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if err := command.Wait(); err != nil {
				t.Fatalf("subprocess did not handle %s gracefully: %v", sig, err)
			}
		})
	}
}

func TestSignalSubprocess(t *testing.T) {
	if os.Getenv("METRICS_TEST_SIGNAL_SUBPROCESS") != "1" {
		return
	}
	ctx, stop := NotifyContext(context.Background())
	defer stop()
	fmt.Println("ready")
	select {
	case <-ctx.Done():
		if ctx.Err() != context.Canceled {
			t.Fatalf("termination error = %v", ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("termination signal did not cancel context")
	}
}
