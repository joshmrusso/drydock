package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
			stdout, stderr, code, err := ShellExecutor{}.Run(context.Background(), dir, tt.command, 10*time.Second)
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
	stdout, _, _, err := ShellExecutor{}.Run(context.Background(), dir, command, 200*time.Millisecond)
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
	_, _, _, err := ShellExecutor{}.Run(ctx, t.TempDir(), "sleep 30", 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
