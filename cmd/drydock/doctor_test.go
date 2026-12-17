package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/joshmrusso/drydock/internal/doctor"
)

// noToolsRunner fails every command, like a machine with nothing installed.
type noToolsRunner struct{}

func (noToolsRunner) Run(context.Context, doctor.Cmd) (string, string, int, error) {
	return "", "", -1, exec.ErrNotFound
}

// fakeDoctorEnv swaps in an empty fake machine and records the repos doctor was given.
func fakeDoctorEnv(t *testing.T) *[]string {
	t.Helper()
	var gotRepos []string
	prev := doctorEnv
	doctorEnv = func(repos []string) doctor.Env {
		gotRepos = repos
		return doctor.Env{
			Runner:   noToolsRunner{},
			FS:       fstest.MapFS{},
			LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
			Getenv:   func(string) string { return "" },
			Home:     "/home/u",
			Repos:    repos,
		}
	}
	t.Cleanup(func() { doctorEnv = prev })
	return &gotRepos
}

func TestDoctorCommand(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout []string
		wantStderr string
	}{
		{"extra argument", []string{"now"}, exitUsage, nil, "usage: drydock doctor"},
		{"unknown flag", []string{"--fast"}, exitUsage, nil, "flag provided but not defined"},
		{"empty repo", []string{"--repo", ""}, exitUsage, nil, "empty repo dir"},
		// AC-35: missing required dependencies exit 1, one aligned line per check plus a summary.
		{"text report", nil, exitFail, []string{
			"FAIL container runtime  neither docker nor podman found on PATH (fix: ",
			"FAIL bd                 bd not found on PATH (fix: install bd 1.4.0",
			"WARN opencode           opencode not found on PATH [optional]",
			"skip claude in image    available from M2\n",
			"FAIL: 5 required checks failed (0 ok, 2 warn, 5 fail, 3 skip)\n",
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeDoctorEnv(t)
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"doctor"}, tt.args...), &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit %d, want %d; stdout:\n%s\nstderr:\n%s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			for _, s := range tt.wantStdout {
				if !strings.Contains(stdout.String(), s) {
					t.Errorf("stdout lacks %q:\n%s", s, stdout.String())
				}
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr lacks %q:\n%s", tt.wantStderr, stderr.String())
			}
		})
	}
}

func TestDoctorJSONAndRepos(t *testing.T) {
	gotRepos := fakeDoctorEnv(t)
	var stdout, stderr bytes.Buffer
	code := run([]string{"doctor", "--json", "--repo", "a", "--repo", "/abs/b"}, &stdout, &stderr)
	if code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail) // AC-35
	}
	var raw struct {
		ExitCode int `json:"exit_code"`
		Results  []struct {
			Name, Status string
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		t.Fatalf("stdout is not JSON (%v):\n%s", err, stdout.String())
	}
	if raw.ExitCode != 1 || len(raw.Results) != len(doctor.Checks()) {
		t.Errorf("report = %+v", raw)
	}
	wantA, err := filepath.Abs("a")
	if err != nil {
		t.Fatal(err)
	}
	if len(*gotRepos) != 2 || (*gotRepos)[0] != wantA || (*gotRepos)[1] != "/abs/b" {
		t.Errorf("repos = %q, want absolute [%s /abs/b]", *gotRepos, wantA)
	}
	// The repo dirs don't exist in the fake FS, so isolation must fail rather than skip.
	for _, r := range raw.Results {
		if r.Name == "beads isolation" && r.Status != "fail" {
			t.Errorf("beads isolation = %s, want fail", r.Status)
		}
	}
}

func TestDoctorRegistered(t *testing.T) {
	if _, ok := commands["doctor"]; !ok {
		t.Fatal("doctor command not registered")
	}
}
