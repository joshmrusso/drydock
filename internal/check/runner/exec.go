package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// ErrTimeout is wrapped by the error an Executor returns when a command exceeded its timeout.
var ErrTimeout = errors.New("command timed out")

// Executor runs one shell command. err is reserved for a command that could not be started, a
// timeout (wrapping ErrTimeout) or a cancelled ctx; a command that ran and exited nonzero returns
// its exit code and a nil error.
type Executor interface {
	Run(ctx context.Context, dir, command string, timeout time.Duration) (stdout, stderr []byte, exitCode int, err error)
}

// ShellExecutor runs commands with `sh -c` on the local machine. Each command runs in its own
// process group, and the whole group is killed on timeout or when ctx is cancelled.
type ShellExecutor struct{}

// killGrace is how long Run waits for output pipes to close after killing a process group.
const killGrace = 2 * time.Second

// Run implements Executor. A timeout of zero or less means no timeout.
func (ShellExecutor) Run(ctx context.Context, dir, command string, timeout time.Duration) ([]byte, []byte, int, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("sh", "-c", command) //nolint:gosec // running the repo's configured checks is the point
	cmd.Dir = dir
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = killGrace
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, -1, fmt.Errorf("start %q: %w", command, err)
	}

	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}

	var stopErr error
	select {
	case <-done:
	case <-timer:
		killGroup(cmd)
		<-done
		stopErr = fmt.Errorf("%w after %s", ErrTimeout, timeout)
	case <-ctx.Done():
		killGroup(cmd)
		<-done
		stopErr = fmt.Errorf("command cancelled: %w", ctx.Err())
	}
	if stopErr != nil {
		return stdout.Bytes(), stderr.Bytes(), -1, stopErr
	}

	// ErrWaitDelay: the shell exited 0 but a background child kept the output pipes open past
	// killGrace. The command itself finished, so its result stands.
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
		return stdout.Bytes(), stderr.Bytes(), -1, fmt.Errorf("run %q: %w", command, waitErr)
	}
	return stdout.Bytes(), stderr.Bytes(), exitCode(cmd), nil
}
