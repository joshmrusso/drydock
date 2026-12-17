package doctor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func fixed(r Result) func(context.Context, Env) Result {
	return func(context.Context, Env) Result { return r }
}

// AC-35: exit 1 iff a required check fails; warnings, skips and optional failures give 0.
func TestExitCode(t *testing.T) {
	cr := func(sev Severity, st Status) CheckResult {
		return CheckResult{Name: "x", Severity: sev, Result: Result{Status: st}}
	}
	tests := []struct {
		name    string
		results []CheckResult
		want    int
	}{
		{"no checks", nil, 0},
		{"all ok", []CheckResult{cr(Required, StatusOK), cr(Optional, StatusOK)}, 0},
		{"required warn", []CheckResult{cr(Required, StatusWarn)}, 0},
		{"required skip", []CheckResult{cr(Required, StatusSkip)}, 0},
		{"optional warn", []CheckResult{cr(Required, StatusOK), cr(Optional, StatusWarn)}, 0},
		{"optional fail", []CheckResult{cr(Required, StatusOK), cr(Optional, StatusFail)}, 0},
		{"required fail", []CheckResult{cr(Required, StatusOK), cr(Required, StatusFail)}, 1},
		{"required and optional fail", []CheckResult{cr(Optional, StatusFail), cr(Required, StatusFail)}, 1},
	}
	for _, tt := range tests {
		if got := ExitCode(tt.results); got != tt.want {
			t.Errorf("%s: ExitCode = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestRunChecksOrderAndExitCode(t *testing.T) {
	checks := []Check{
		{Name: "b", Severity: Required, Run: fixed(ok("fine"))},
		{Name: "a", Severity: Optional, Run: fixed(fail("broken", "fix it"))},
	}
	rep := RunChecks(context.Background(), Env{}, checks)
	if rep.ExitCode != 0 {
		t.Errorf("optional failure: exit %d, want 0", rep.ExitCode) // AC-35
	}
	if len(rep.Results) != 2 || rep.Results[0].Name != "b" || rep.Results[1].Name != "a" {
		t.Errorf("results out of order: %+v", rep.Results)
	}
	checks = append(checks, Check{Name: "c", Severity: Required, Run: fixed(fail("missing", "install"))})
	if rep := RunChecks(context.Background(), Env{}, checks); rep.ExitCode != 1 {
		t.Errorf("required failure: exit %d, want 1", rep.ExitCode) // AC-35
	}
}

// healthyEnv is a fake machine where every check passes.
func healthyEnv(t *testing.T) *testEnv {
	t.Helper()
	const fakeBin = "bd"
	sum := sha256.Sum256([]byte(fakeBin))
	BdBinarySHA256["test/fake"] = hex.EncodeToString(sum[:])
	t.Cleanup(func() { delete(BdBinarySHA256, "test/fake") })

	te := cleanRepo()
	for _, tool := range []string{"docker", "devcontainer", "git", "bd", "opencode"} {
		te.tools[tool] = true
	}
	te.cmd("docker version --format {{.Server.Version}}", out{stdout: "27.3.1\n"}).
		cmd("devcontainer --version", out{stdout: "0.71.0\n"}).
		cmd("git --version", out{stdout: "git version 2.43.0\n"}).
		cmd("bd version", out{stdout: "bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)\n"}).
		cmd("opencode --version", out{stdout: "0.15.2\n"}).
		file("/usr/bin/bd", fakeBin, 0o755).
		file("/home/u/.config/drydock/github-app.pem", "k", 0o600)
	store(te, noRemotes, bdConfig)
	te.vars[EnvGitHubAppID] = "1"
	te.vars[EnvGitHubInstallation] = "2"
	te.vars[EnvEndpoints] = "http://llm/v1"
	te.vars[EnvLiteLLMURL] = "http://litellm"
	te.http.byURL["http://llm/v1/models"] = 200
	te.http.byURL["http://litellm/health/liveliness"] = 200
	return te
}

func runFake(t *testing.T, te *testEnv) Report {
	t.Helper()
	env := te.env()
	env.Platform = "test/fake"
	return Run(context.Background(), env)
}

func TestRunHealthy(t *testing.T) {
	rep := runFake(t, healthyEnv(t))
	if rep.ExitCode != 0 {
		t.Errorf("exit %d, want 0", rep.ExitCode)
	}
	for _, r := range rep.Results {
		want := StatusOK
		if r.Name == "claude in image" {
			want = StatusSkip
		}
		if r.Status != want {
			t.Errorf("%s: %s (%s), want %s", r.Name, r.Status, r.Detail, want)
		}
	}
}

// AC-35: missing optional components (opencode, LiteLLM) warn and exit 0; a missing or
// misconfigured required dependency exits 1.
func TestRunAC35(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(te *testEnv)
		wantExit int
		wantName string
		wantStat Status
	}{
		{"opencode missing", func(te *testEnv) { delete(te.tools, "opencode") }, 0, "opencode", StatusWarn},
		{"litellm unset", func(te *testEnv) { delete(te.vars, EnvLiteLLMURL) }, 0, "litellm", StatusWarn},
		{"litellm down", func(te *testEnv) { delete(te.http.byURL, "http://litellm/health/liveliness") }, 0, "litellm", StatusFail},
		{"no endpoints", func(te *testEnv) { delete(te.vars, EnvEndpoints) }, 0, "endpoints", StatusSkip},
		{"docker missing", func(te *testEnv) { delete(te.tools, "docker") }, 1, "container runtime", StatusFail},
		{"devcontainer missing", func(te *testEnv) { delete(te.tools, "devcontainer") }, 1, "devcontainer", StatusFail},
		{"git old", func(te *testEnv) { te.cmd("git --version", out{stdout: "git version 2.39.5\n"}) }, 1, "git", StatusFail},
		{"bd missing", func(te *testEnv) { delete(te.tools, "bd") }, 1, "bd", StatusFail},
		{"bd hash mismatch", func(te *testEnv) { te.file("/usr/bin/bd", "other", 0o755) }, 1, "bd", StatusFail},
		{"repo has .beads", func(te *testEnv) { te.dir("/src/proj/.beads") }, 1, "beads isolation", StatusFail},
		{"key mode 0644", func(te *testEnv) { te.file("/home/u/.config/drydock/github-app.pem", "k", 0o644) }, 1, "github app", StatusFail},
		{"app id missing", func(te *testEnv) { delete(te.vars, EnvGitHubAppID) }, 1, "github app", StatusFail},
		{"endpoint down", func(te *testEnv) { te.http.byURL["http://llm/v1/models"] = 502 }, 1, "endpoints", StatusFail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			te := healthyEnv(t)
			tt.mutate(te)
			rep := runFake(t, te)
			if rep.ExitCode != tt.wantExit {
				t.Errorf("exit %d, want %d", rep.ExitCode, tt.wantExit)
			}
			for _, r := range rep.Results {
				if r.Name == tt.wantName && r.Status != tt.wantStat {
					t.Errorf("%s: %s (%s), want %s", r.Name, r.Status, r.Detail, tt.wantStat)
				}
			}
		})
	}
}

func TestWriteText(t *testing.T) {
	rep := Report{Results: []CheckResult{
		{Name: "git", Severity: Required, Result: ok("2.43.0")},
		{Name: "bd", Severity: Required, Result: fail("not found\non PATH", "install bd 1.4.0")},
		{Name: "opencode", Severity: Optional, Result: warnf("not found", "install opencode")},
		{Name: "claude in image", Severity: Required, Result: skip("available from M2")},
	}}
	rep.ExitCode = ExitCode(rep.Results)
	var b bytes.Buffer
	if err := WriteText(&b, rep); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"ok   git              2.43.0\n" +
		"FAIL bd               not found on PATH (fix: install bd 1.4.0)\n" +
		"WARN opencode         not found [optional] (fix: install opencode)\n" +
		"skip claude in image  available from M2\n" +
		"FAIL: 1 required check failed (1 ok, 1 warn, 1 fail, 1 skip)\n"
	if b.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", b.String(), want)
	}

	b.Reset()
	if err := WriteText(&b, Report{Results: rep.Results[:1]}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b.String(), "ok: all required checks passed (1 ok, 0 warn, 0 fail, 0 skip)\n") {
		t.Errorf("summary for a passing run: %q", b.String())
	}
}

func TestWriteJSON(t *testing.T) {
	rep := Report{Results: []CheckResult{
		{Name: "bd", Severity: Required, Result: fail("not found", "install bd")},
		{Name: "opencode", Severity: Optional, Result: ok("0.15.2")},
	}, ExitCode: 1}
	var b bytes.Buffer
	if err := WriteJSON(&b, rep); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Results []struct {
			Name, Severity, Status, Detail, Fix string
		}
		ExitCode int `json:"exit_code"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", b.String(), err)
	}
	if got.ExitCode != 1 || len(got.Results) != 2 ||
		got.Results[0].Severity != "required" || got.Results[0].Status != "fail" || got.Results[0].Fix != "install bd" ||
		got.Results[1].Severity != "optional" || got.Results[1].Status != "ok" {
		t.Errorf("JSON = %s", b.String())
	}
	if strings.Contains(b.String(), `"fix": ""`) {
		t.Errorf("empty fix should be omitted: %s", b.String())
	}
}

func TestExecRunner(t *testing.T) {
	r := ExecRunner{Timeout: 5 * time.Second}
	ctx := context.Background()
	tests := []struct {
		name                string
		cmd                 Cmd
		wantOut, wantErrOut string
		wantCode            int
		wantErr             bool
	}{
		{"ok", Cmd{Name: "sh", Args: []string{"-c", "echo hi"}}, "hi\n", "", 0, false},
		{"exit code", Cmd{Name: "sh", Args: []string{"-c", "echo oops >&2; exit 3"}}, "", "oops\n", 3, false},
		{"env", Cmd{Name: "sh", Args: []string{"-c", "echo $DRYDOCK_DOCTOR_TEST"}, Env: []string{"DRYDOCK_DOCTOR_TEST=x"}}, "x\n", "", 0, false},
		{"not found", Cmd{Name: "drydock-no-such-command-xyz"}, "", "", -1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, e, code, err := r.Run(ctx, tt.cmd)
			if o != tt.wantOut || e != tt.wantErrOut || code != tt.wantCode || (err != nil) != tt.wantErr {
				t.Errorf("Run = %q, %q, %d, %v", o, e, code, err)
			}
		})
	}

	short := ExecRunner{Timeout: 50 * time.Millisecond}
	start := time.Now()
	_, _, code, err := short.Run(ctx, Cmd{Name: "sh", Args: []string{"-c", "sleep 10"}})
	if !errors.Is(err, context.DeadlineExceeded) || code != -1 {
		t.Errorf("timeout: code %d, err %v", code, err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("timeout took %s", d)
	}

	o, _, _, err := r.Run(ctx, Cmd{Name: "sh", Args: []string{"-c", "head -c 200000 /dev/zero"}})
	if err != nil || len(o) != maxOutput {
		t.Errorf("capped output: len %d, err %v", len(o), err)
	}
}

func TestFSPath(t *testing.T) {
	for in, want := range map[string]string{"/": ".", "/a/b/": "a/b", "/a/../b": "b", "/home/u/x.pem": "home/u/x.pem"} {
		if got := fsPath(in); got != want {
			t.Errorf("fsPath(%q) = %q, want %q", in, got, want)
		}
	}
}
