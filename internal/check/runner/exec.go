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

// MaxOutput is the most bytes ShellExecutor keeps of each of stdout and stderr. Check commands
// are untrusted repo code and may print without bound; only the tail is kept, since errors are
// usually at the end.
const MaxOutput = 4 << 20

// Output is what a finished (or killed) command produced.
type Output struct {
	Stdout, Stderr []byte
	ExitCode       int  // -1 when the command did not exit on its own
	Truncated      bool // the beginning of stdout or stderr was dropped to bound memory
}

// Executor runs one shell command. err is reserved for a command that could not be started, a
// timeout (wrapping ErrTimeout) or a cancelled ctx; a command that ran and exited nonzero returns
// its exit code and a nil error. Output holds whatever was captured, also when err is non-nil.
type Executor interface {
	Run(ctx context.Context, dir, command string, timeout time.Duration) (Output, error)
}

// ShellExecutor runs commands with `sh -c` on the local machine. Each command runs in its own
// process group. The whole group is killed when the shell exits, on timeout and when ctx is
// cancelled, so background children never outlive the check (a child that moves itself to a new
// session or group escapes this; the M2 sandbox container bounds those). Each output stream is
// capped at MaxOutput bytes, keeping the tail.
type ShellExecutor struct{}

// killGrace is how long Run waits for output pipes to close after the shell exits or is killed.
const killGrace = 2 * time.Second

// Run implements Executor. A timeout of zero or less means no timeout.
func (ShellExecutor) Run(ctx context.Context, dir, command string, timeout time.Duration) (Output, error) {
	stdout, stderr := newTailBuffer(MaxOutput), newTailBuffer(MaxOutput)
	cmd := exec.Command("sh", "-c", command) //nolint:gosec // running the repo's configured checks is the point
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = killGrace
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return Output{ExitCode: -1}, fmt.Errorf("start %q: %w", command, err)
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
	// The shell is gone; take any background children it left behind with it.
	killGroup(cmd)

	out := Output{
		Stdout:    stdout.Bytes(),
		Stderr:    stderr.Bytes(),
		ExitCode:  -1,
		Truncated: stdout.Dropped() || stderr.Dropped(),
	}
	if stopErr != nil {
		return out, stopErr
	}

	// ErrWaitDelay: the shell exited 0 but a background child kept the output pipes open past
	// killGrace. The command itself finished, so its result stands.
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
		return out, fmt.Errorf("run %q: %w", command, waitErr)
	}
	out.ExitCode = exitCode(cmd)
	return out, nil
}

// tailBuffer is an io.Writer that keeps only the last max bytes written, in a ring.
type tailBuffer struct {
	buf     []byte // ring storage, grows up to max
	max     int
	start   int // index of the oldest byte once the ring is full
	dropped bool
}

func newTailBuffer(maxBytes int) *tailBuffer { return &tailBuffer{max: maxBytes} }

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= b.max {
		b.dropped = b.dropped || len(p) > b.max || len(b.buf) > 0
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		b.start = 0
		return n, nil
	}
	if room := b.max - len(b.buf); room > 0 { // still growing
		k := min(room, len(p))
		b.buf = append(b.buf, p[:k]...)
		p = p[k:]
	}
	for len(p) > 0 { // full: overwrite the oldest bytes
		b.dropped = true
		k := copy(b.buf[b.start:], p)
		p = p[k:]
		b.start = (b.start + k) % b.max
	}
	return n, nil
}

// Dropped reports whether any bytes were discarded.
func (b *tailBuffer) Dropped() bool { return b.dropped }

// Bytes returns the kept tail in order. When bytes were dropped, the partial first line is removed
// too (if a later line exists), so line-oriented parsers never see a cut line.
func (b *tailBuffer) Bytes() []byte {
	out := make([]byte, 0, len(b.buf))
	out = append(out, b.buf[b.start:]...)
	out = append(out, b.buf[:b.start]...)
	if b.dropped {
		if i := bytes.IndexByte(out, '\n'); i >= 0 && i+1 < len(out) {
			out = out[i+1:]
		}
	}
	return out
}
