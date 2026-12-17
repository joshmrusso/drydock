package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// checkRepo makes a temp repo with the given drydock.yaml (none when yaml is "") and extra files.
func checkRepo(t *testing.T, yaml string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if yaml != "" {
		files = mapWith(files, "drydock.yaml", yaml)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func mapWith(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for mk, mv := range m {
		out[mk] = mv
	}
	return out
}

var okLine = regexp.MustCompile(`^ok: \d+ checks? in \d+\.\ds\n$`)

func TestCheckCommand(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		files      map[string]string
		extra      []string
		wantCode   int
		wantStdout []string // substrings
		wantStderr string
	}{
		{
			name:     "passing checks print one ok line",
			yaml:     "preset: none\nchecks:\n  - {name: a, cmd: 'true'}\n  - {name: b, fix: 'true'}\n",
			wantCode: exitOK,
		},
		{
			name:     "tier fast skips slow checks",
			yaml:     "preset: none\nchecks:\n  - {name: a, cmd: 'true'}\n  - {name: s, cmd: 'false', tier: slow}\n",
			extra:    []string{"--tier", "fast"},
			wantCode: exitOK,
		},
		{
			name:       "default tier is all",
			yaml:       "preset: none\nchecks:\n  - {name: a, cmd: 'true'}\n  - {name: s, cmd: 'false', tier: slow}\n",
			wantCode:   exitFail,
			wantStdout: []string{"## s · 1 failure", "command exited 1"},
		},
		{
			name:       "failing check prints report.md",
			yaml:       "preset: none\nchecks:\n  - {name: ok, cmd: 'true'}\n  - {name: bad, cmd: 'echo to-stderr >&2; exit 3'}\n",
			wantCode:   exitFail,
			wantStdout: []string{"# drydock check: 1 failure in 1 check", "## bad · 1 failure", "exit · command exited 3", "to-stderr"},
		},
		{
			// AC-2: the fix rewrites the file, so the check that runs after it passes.
			name:     "autofix runs before the check",
			yaml:     "preset: none\nchecks:\n  - {name: fmt, fix: 'printf good > state.txt', cmd: 'grep -q good state.txt'}\n",
			files:    map[string]string{"state.txt": "bad"},
			wantCode: exitOK,
		},
		{
			// AC-3
			name:       "missing drydock.yaml",
			wantCode:   exitUsage,
			wantStderr: "config error",
		},
		{
			// AC-3
			name:       "invalid drydock.yaml",
			yaml:       "preset: none\nchecks:\n  - {name: a, tier: medium, cmd: 'true'}\n",
			wantCode:   exitUsage,
			wantStderr: `tier: must be "fast" or "slow"`,
		},
		{
			// AC-3
			name:       "unknown parser",
			yaml:       "preset: none\nchecks:\n  - {name: a, cmd: 'true', parser: no-such-parser}\n",
			wantCode:   exitUsage,
			wantStderr: `check "a": unknown parser "no-such-parser"`,
		},
		{
			// AC-3
			name:       "tool not found",
			yaml:       "preset: none\nchecks:\n  - {name: lint, cmd: drydock-no-such-tool-xyz}\n",
			wantCode:   exitUsage,
			wantStderr: `check "lint": cmd: command not found (exit 127)`,
		},
		{
			name:       "bad tier flag",
			yaml:       "preset: none\nchecks:\n  - {name: a, cmd: 'true'}\n",
			extra:      []string{"--tier", "slow"},
			wantCode:   exitUsage,
			wantStderr: "--tier must be",
		},
		{
			name:       "positional args rejected",
			yaml:       "preset: none\nchecks:\n  - {name: a, cmd: 'true'}\n",
			extra:      []string{"extra"},
			wantCode:   exitUsage,
			wantStderr: "usage: drydock check",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := checkRepo(t, tt.yaml, tt.files)
			out := filepath.Join(t.TempDir(), "out")
			args := append([]string{"check", "--repo", repo, "--out", out}, tt.extra...)
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			for _, s := range tt.wantStdout {
				if !strings.Contains(stdout.String(), s) {
					t.Errorf("stdout = %q, want it to contain %q", stdout.String(), s)
				}
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}

			mdPath := filepath.Join(out, "report.md")
			switch code {
			case exitOK:
				if !okLine.MatchString(stdout.String()) {
					t.Errorf("stdout = %q, want exactly one ok line", stdout.String())
				}
				if _, err := os.Stat(out); err == nil {
					t.Error("report dir written on pass")
				}
			case exitFail:
				md, err := os.ReadFile(mdPath)
				if err != nil {
					t.Fatalf("report.md: %v", err)
				}
				if _, err := os.Stat(filepath.Join(out, "report.json")); err != nil {
					t.Errorf("report.json: %v", err)
				}
				want := string(md) + "report: " + mdPath + "\n"
				if stdout.String() != want {
					t.Errorf("stdout =\n%s\nwant report.md then the report line:\n%s", stdout.String(), want)
				}
			case exitUsage:
				if stdout.Len() != 0 {
					t.Errorf("stdout = %q, want empty on error", stdout.String())
				}
			}
		})
	}
}

func TestCheckDefaultOutDir(t *testing.T) {
	cache := t.TempDir()
	orig := userCacheDir
	userCacheDir = func() (string, error) { return cache, nil }
	t.Cleanup(func() { userCacheDir = orig })

	repo := checkRepo(t, "preset: none\nchecks:\n  - {name: bad, cmd: 'false'}\n", nil)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"check", "--repo", repo}, &stdout, &stderr); code != exitFail {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitFail, stderr.String())
	}
	dirs, err := filepath.Glob(filepath.Join(cache, "drydock", "check", filepath.Base(repo)+"-*"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("report dirs = %v, %v", dirs, err)
	}
	if !regexp.MustCompile(`-[0-9a-f]{8}$`).MatchString(dirs[0]) {
		t.Errorf("report dir %q lacks an 8-hex hash suffix", dirs[0])
	}
	if !strings.HasSuffix(stdout.String(), "report: "+filepath.Join(dirs[0], "report.md")+"\n") {
		t.Errorf("stdout does not end with the report line: %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "report.md")); err == nil {
		t.Error("report written inside the repo")
	}

	got, err := defaultOutDir("/a/b/repo")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := defaultOutDir("/a/b/repo")
	other, _ := defaultOutDir("/c/repo")
	if got != again || got == other {
		t.Errorf("defaultOutDir not stable per path: %q %q %q", got, again, other)
	}
}

func TestCheckPassRemovesStaleReports(t *testing.T) {
	repo := checkRepo(t, "preset: none\nchecks:\n  - {name: t, cmd: 'test -f fixed'}\n", nil)
	out := filepath.Join(t.TempDir(), "out")
	args := []string{"check", "--repo", repo, "--out", out}

	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != exitFail {
		t.Fatalf("first run: exit code = %d, want %d (stderr: %s)", code, exitFail, stderr.String())
	}
	other := filepath.Join(out, "notes.txt")
	if err := os.WriteFile(other, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "fixed"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(args, &stdout, &stderr); code != exitOK {
		t.Fatalf("second run: exit code = %d, want %d (stderr: %s)", code, exitOK, stderr.String())
	}
	if !okLine.MatchString(stdout.String()) {
		t.Errorf("stdout = %q, want exactly one ok line", stdout.String())
	}
	for _, name := range []string{"report.json", "report.md"} {
		if _, err := os.Stat(filepath.Join(out, name)); !os.IsNotExist(err) {
			t.Errorf("stale %s not removed (stat err: %v)", name, err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("unrelated file in out dir removed: %v", err)
	}
}
