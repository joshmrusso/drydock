package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestShellExecutor(t *testing.T) {
	tests := []struct {
		name       string
		command    string
		wantStdout string
		wantStderr string
		wantCode   int
	}{
		{name: "success", command: "echo hello", wantStdout: "hello\n"},
		{name: "nonzero exit is not an error", command: "echo out; echo err >&2; exit 3", wantStdout: "out\n", wantStderr: "err\n", wantCode: 3},
		{name: "runs in dir", command: "cat marker.txt", wantStdout: "here"},
		{name: "command not found", command: "drydock-no-such-command-xyz", wantCode: 127},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "marker.txt"), []byte("here"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := ShellExecutor{}.Run(context.Background(), dir, tt.command, 10*time.Second)
			stdout, stderr, code := out.Stdout, out.Stderr, out.ExitCode
			if out.Truncated {
				t.Error("small output reported as truncated")
			}
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if string(stdout) != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout, tt.wantStdout)
			}
			if tt.wantStderr != "" && string(stderr) != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr, tt.wantStderr)
			}
		})
	}
}

func TestShellExecutorTimeoutKillsGroup(t *testing.T) {
	dir := t.TempDir()
	// The background child writes a file after 1s unless the whole process group is killed.
	command := "(sleep 1; touch survived) & echo started; sleep 30"
	start := time.Now()
	out, err := ShellExecutor{}.Run(context.Background(), dir, command, 200*time.Millisecond)
	stdout := out.Stdout
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Run took %s after a 200ms timeout", elapsed)
	}
	if !strings.Contains(string(stdout), "started") {
		t.Errorf("stdout before the timeout was lost: %q", stdout)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "survived")); err == nil {
		t.Error("background child survived the timeout: process group not killed")
	}
}

func TestShellExecutorCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	_, err := ShellExecutor{}.Run(ctx, t.TempDir(), "sleep 30", 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestShellExecutorBoundsOutput(t *testing.T) {
	// Prints 3*MaxOutput bytes of numbered lines on stdout, then a final marker on both streams.
	n := 3 * MaxOutput / 8
	command := "yes 1234567 | head -n " + strconv.Itoa(n) + "; echo END; echo END-ERR >&2"
	out, err := ShellExecutor{}.Run(context.Background(), t.TempDir(), command, time.Minute)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(out.Stdout) > MaxOutput {
		t.Errorf("stdout kept %d bytes, cap is %d", len(out.Stdout), MaxOutput)
	}
	if !out.Truncated {
		t.Error("Truncated = false after dropping output")
	}
	if !bytes.HasSuffix(out.Stdout, []byte("1234567\nEND\n")) {
		t.Errorf("stdout tail lost: ...%q", out.Stdout[max(0, len(out.Stdout)-32):])
	}
	if !bytes.HasPrefix(out.Stdout, []byte("1234567\n")) {
		t.Errorf("stdout does not start at a line boundary: %q...", out.Stdout[:min(16, len(out.Stdout))])
	}
	if string(out.Stderr) != "END-ERR\n" {
		t.Errorf("stderr = %q", out.Stderr)
	}
}

func TestShellExecutorKillsBackgroundChildrenOnExit(t *testing.T) {
	for _, tt := range []struct {
		name     string
		command  string
		wantCode int
	}{
		{name: "exit 0", command: "sleep 300 & echo $!; exit 0"},
		{name: "exit 1, output redirected", command: "sleep 300 >/dev/null 2>&1 & echo $!; exit 1", wantCode: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := ShellExecutor{}.Run(context.Background(), t.TempDir(), tt.command, time.Minute)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if out.ExitCode != tt.wantCode {
				t.Errorf("exit code = %d, want %d", out.ExitCode, tt.wantCode)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(out.Stdout)))
			if err != nil {
				t.Fatalf("stdout %q is not a pid: %v", out.Stdout, err)
			}
			// SIGKILL is delivered asynchronously; allow the kernel a moment to reap.
			deadline := time.Now().Add(2 * time.Second)
			for syscall.Kill(pid, 0) == nil {
				if time.Now().After(deadline) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatalf("background child %d outlived the check", pid)
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func TestTailBuffer(t *testing.T) {
	tests := []struct {
		name        string
		writes      []string
		want        string
		wantDropped bool
	}{
		{name: "under the cap", writes: []string{"ab", "c"}, want: "abc"},
		{name: "exactly the cap", writes: []string{"abcd\n", "ef\nghi"}, want: "abcd\nef\nghi"},
		{name: "wraps and keeps the tail from a line start", writes: []string{"aaaa\n", "bb\ncc\n", "dd\n"}, want: "bb\ncc\ndd\n", wantDropped: true},
		{name: "one huge write", writes: []string{"xxxxxxxxxxxxxxxxxxxx\nyy\nzz"}, want: "yy\nzz", wantDropped: true},
		{name: "no newline keeps the raw tail", writes: []string{"0123456789", "abcde"}, want: "456789abcde", wantDropped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTailBuffer(11)
			for _, w := range tt.writes {
				if n, err := b.Write([]byte(w)); n != len(w) || err != nil {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if len(b.buf) > 11 {
				t.Errorf("buffer grew to %d bytes", len(b.buf))
			}
			if got := string(b.Bytes()); got != tt.want {
				t.Errorf("Bytes = %q, want %q", got, tt.want)
			}
			if b.Dropped() != tt.wantDropped {
				t.Errorf("Dropped = %v, want %v", b.Dropped(), tt.wantDropped)
			}
		})
	}
}
