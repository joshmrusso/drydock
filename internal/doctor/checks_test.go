package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

func TestParseGitVersion(t *testing.T) {
	tests := []struct {
		in           string
		major, minor int
		display      string
		ok           bool
	}{
		{"git version 2.43.0\n", 2, 43, "2.43.0", true},
		{"git version 2.43.0.windows.1", 2, 43, "2.43.0.windows.1", true},
		{"git version 2.39.3 (Apple Git-146)", 2, 39, "2.39.3", true},
		{"git version 2.40", 2, 40, "2.40", true},
		{"git version 3.0.0-rc1", 3, 0, "3.0.0-rc1", true},
		{"git version 10.1.2", 10, 1, "10.1.2", true},
		{"  git version 2.45.1  \nextra line", 2, 45, "2.45.1", true},
		{"git version two", 0, 0, "", false},
		{"version 2.43.0", 0, 0, "", false},
		{"", 0, 0, "", false},
	}
	for _, tt := range tests {
		major, minor, display, ok := parseGitVersion(tt.in)
		if major != tt.major || minor != tt.minor || display != tt.display || ok != tt.ok {
			t.Errorf("parseGitVersion(%q) = %d, %d, %q, %v; want %d, %d, %q, %v",
				tt.in, major, minor, display, ok, tt.major, tt.minor, tt.display, tt.ok)
		}
	}
}

func TestCheckGit(t *testing.T) {
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		// AC-35: a missing required dependency fails.
		{"missing", newTestEnv(), StatusFail, "not found"},
		{"command fails", newTestEnv("git").cmd("git --version", out{stderr: "boom", code: 2}), StatusFail, "exit 2: boom"},
		{"too old", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.39.5\n"}), StatusFail, "2.39.5 is older than 2.40"},
		{"apple too old", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.39.3 (Apple Git-146)\n"}), StatusFail, "2.39.3 is older"},
		{"exactly 2.40", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.40.0\n"}), StatusOK, "2.40.0"},
		{"newer", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.43.0\n"}), StatusOK, "2.43.0"},
		{"windows", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.43.0.windows.1\n"}), StatusOK, "2.43.0.windows.1"},
		{"apple new", newTestEnv("git").cmd("git --version", out{stdout: "git version 2.45.2 (Apple Git-154)\n"}), StatusOK, "2.45.2"},
		{"major 3", newTestEnv("git").cmd("git --version", out{stdout: "git version 3.0.0\n"}), StatusOK, "3.0.0"},
		{"unparseable", newTestEnv("git").cmd("git --version", out{stdout: "hub version 2.14\n"}), StatusFail, "cannot parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertResult(t, checkGit(context.Background(), tt.te.env()), tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestCheckContainerRuntime(t *testing.T) {
	const dockerCmd = "docker version --format {{.Server.Version}}"
	podmanOut := "Client:       Podman Engine\nVersion:      4.9.3\nAPI Version:  4.9.3\n"
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		// AC-35: no container runtime fails.
		{"neither", newTestEnv(), StatusFail, "neither docker nor podman"},
		{"docker ok", newTestEnv("docker").cmd(dockerCmd, out{stdout: "27.3.1\n"}), StatusOK, "docker 27.3.1"},
		{"docker daemon down", newTestEnv("docker").cmd(dockerCmd, out{stderr: "Cannot connect to the Docker daemon\n", code: 1}),
			StatusFail, "docker not responding: exit 1: Cannot connect"},
		{"docker timeout", newTestEnv("docker").cmd(dockerCmd, out{code: -1, err: context.DeadlineExceeded}),
			StatusFail, "docker not responding: context deadline exceeded"},
		{"docker empty version", newTestEnv("docker").cmd(dockerCmd, out{stdout: "\n"}), StatusFail, "no server version"},
		{"docker down, podman ok", newTestEnv("docker", "podman").
			cmd(dockerCmd, out{code: 1}).cmd("podman version", out{stdout: podmanOut}), StatusOK, "podman 4.9.3"},
		{"podman only", newTestEnv("podman").cmd("podman version", out{stdout: podmanOut}), StatusOK, "podman 4.9.3"},
		{"podman failing", newTestEnv("podman").cmd("podman version", out{stderr: "cannot connect", code: 125}),
			StatusFail, "podman not responding: exit 125"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertResult(t, checkContainerRuntime(context.Background(), tt.te.env()), tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestCheckDevcontainer(t *testing.T) {
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		// AC-35: a missing devcontainer CLI fails.
		{"missing", newTestEnv(), StatusFail, "not found"},
		{"ok", newTestEnv("devcontainer").cmd("devcontainer --version", out{stdout: "0.71.0\n"}), StatusOK, "0.71.0"},
		{"fails", newTestEnv("devcontainer").cmd("devcontainer --version", out{stderr: "node: not found", code: 127}), StatusFail, "exit 127"},
		{"silent", newTestEnv("devcontainer").cmd("devcontainer --version", out{}), StatusFail, "printed nothing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertResult(t, checkDevcontainer(context.Background(), tt.te.env()), tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestParseBdVersion(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)\n", "1.4.0", true},
		{"bd version 1.4.1\n", "1.4.1", true},
		{"bd version 1.4.0-rc.1 (abc)", "1.4.0-rc.1", true},
		{`{"version": "1.4.0"}`, "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := parseBdVersion(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("parseBdVersion(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestCheckBd(t *testing.T) {
	const fakeBin = "fake bd binary"
	sum := sha256.Sum256([]byte(fakeBin))
	BdBinarySHA256["test/fake"] = hex.EncodeToString(sum[:])
	t.Cleanup(func() { delete(BdBinarySHA256, "test/fake") })

	goodVersion := out{stdout: "bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)\n"}
	bd := func() *testEnv { return newTestEnv("bd").file("/usr/bin/bd", fakeBin, 0o755) }
	tests := []struct {
		name       string
		te         *testEnv
		platform   string
		wantStatus Status
		wantDetail string
	}{
		// AC-35: a missing bd fails.
		{"missing", newTestEnv(), "test/fake", StatusFail, "not found"},
		{"ok", bd().cmd("bd version", goodVersion), "test/fake", StatusOK, "1.4.0 at /usr/bin/bd (sha256 verified)"},
		{"wrong version", bd().cmd("bd version", out{stdout: "bd version 1.3.2 (abc)\n"}), "test/fake", StatusFail, "bd 1.3.2 at /usr/bin/bd, want 1.4.0"},
		{"version fails", bd().cmd("bd version", out{stderr: "panic", code: 2}), "test/fake", StatusFail, "bd version failed: exit 2: panic"},
		{"unparseable", bd().cmd("bd version", out{stdout: "beads\n"}), "test/fake", StatusFail, "cannot parse"},
		{"hash mismatch", newTestEnv("bd").file("/usr/bin/bd", "tampered", 0o755).cmd("bd version", goodVersion),
			"test/fake", StatusFail, "not the pinned bd 1.4.0 binary"},
		{"real pin, fake binary", bd().cmd("bd version", goodVersion), "linux/amd64", StatusFail, "not the pinned"},
		{"unknown platform", bd().cmd("bd version", goodVersion), "plan9/mips", StatusFail, "no pinned binary sha256 for plan9/mips"},
		{"binary unreadable", newTestEnv("bd").cmd("bd version", goodVersion), "test/fake", StatusFail, "cannot hash /usr/bin/bd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.te.env()
			env.Platform = tt.platform
			assertResult(t, checkBd(context.Background(), env), tt.wantStatus, tt.wantDetail)
			for _, c := range tt.te.runner.calls {
				if !slices.Contains(c.Env, "DO_NOT_TRACK=1") {
					t.Errorf("bd ran without DO_NOT_TRACK=1: %v", c)
				}
			}
		})
	}
}

func TestBdPins(t *testing.T) {
	if BdVersion != "1.4.0" || BdTarballSHA256 != "aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d" {
		t.Errorf("bd pin changed (%s, %s): update spec C4.1 and re-run the S1 contract test", BdVersion, BdTarballSHA256)
	}
	for p, h := range BdBinarySHA256 {
		if len(h) != 64 || strings.Trim(h, "0123456789abcdef") != "" {
			t.Errorf("BdBinarySHA256[%s] = %q is not a sha256 hex digest", p, h)
		}
	}
}

// openGuardFS fails the test if anything opens the given path (Stat is allowed).
type openGuardFS struct {
	fs.StatFS
	t       *testing.T
	guarded string
}

func (g openGuardFS) Open(name string) (fs.File, error) {
	if name == g.guarded {
		g.t.Errorf("key file %s was opened", name)
	}
	return g.StatFS.Open(name)
}

func TestCheckGitHubApp(t *testing.T) {
	const keyBody = "KEYMATERIAL-must-never-be-printed"
	const defKey = "/home/u/.config/drydock/github-app.pem"
	ids := func(te *testEnv) *testEnv {
		te.vars[EnvGitHubAppID] = "123456"
		te.vars[EnvGitHubInstallation] = "7890"
		return te
	}
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
		wantFix    string
	}{
		{"ok default path", ids(newTestEnv().file(defKey, keyBody, 0o600)), StatusOK, "key " + defKey + " (0600), app 123456, installation 7890", ""},
		{"ok env path", func() *testEnv {
			te := ids(newTestEnv().file("/secrets/app.pem", keyBody, 0o600))
			te.vars[EnvGitHubAppKey] = "/secrets/app.pem"
			return te
		}(), StatusOK, "key /secrets/app.pem", ""},
		// AC-35: missing App credentials fail.
		{"missing key", ids(newTestEnv()), StatusFail, "key file " + defKey + " not found", "github-app.pem"},
		{"mode 0644", ids(newTestEnv().file(defKey, keyBody, 0o644)), StatusFail, "has mode 0644, want 0600", "chmod 600 " + defKey},
		{"mode 0640", ids(newTestEnv().file(defKey, keyBody, 0o640)), StatusFail, "has mode 0640", "chmod 600"},
		{"mode 0400", ids(newTestEnv().file(defKey, keyBody, 0o400)), StatusFail, "has mode 0400", "chmod 600"},
		{"directory", ids(newTestEnv().dir(defKey)), StatusFail, "not a regular file", ""},
		{"empty", ids(newTestEnv().file(defKey, "", 0o600)), StatusFail, "is empty", ""},
		{"inside repo", func() *testEnv {
			te := ids(newTestEnv().file("/src/proj/keys/app.pem", keyBody, 0o600).dir("/src/proj"))
			te.vars[EnvGitHubAppKey] = "/src/proj/keys/app.pem"
			te.repos = []string{"/src/other", "/src/proj"}
			return te
		}(), StatusFail, "is inside repo /src/proj", "outside every repo"},
		{"sibling with same prefix is not inside", func() *testEnv {
			te := ids(newTestEnv().file("/src/proj-keys/app.pem", keyBody, 0o600))
			te.vars[EnvGitHubAppKey] = "/src/proj-keys/app.pem"
			te.repos = []string{"/src/proj"}
			return te
		}(), StatusOK, "key /src/proj-keys/app.pem", ""},
		{"relative env path", func() *testEnv {
			te := ids(newTestEnv())
			te.vars[EnvGitHubAppKey] = "app.pem"
			return te
		}(), StatusFail, "must be an absolute path", ""},
		{"no home", func() *testEnv { te := ids(newTestEnv()); te.home = ""; return te }(), StatusFail, "home directory", ""},
		{"ids missing", newTestEnv().file(defKey, keyBody, 0o600), StatusFail,
			EnvGitHubAppID + " not set; " + EnvGitHubInstallation + " not set", "numeric ID"},
		{"ids not numeric", func() *testEnv {
			te := newTestEnv().file(defKey, keyBody, 0o600)
			te.vars[EnvGitHubAppID] = "my-app"
			te.vars[EnvGitHubInstallation] = "-5"
			return te
		}(), StatusFail, EnvGitHubAppID + " is not a positive number; " + EnvGitHubInstallation + " is not a positive number", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.te.env()
			env.FS = openGuardFS{StatFS: tt.te.fs, t: t, guarded: fsPath(defKey)}
			got := checkGitHubApp(context.Background(), env)
			assertResult(t, got, tt.wantStatus, tt.wantDetail)
			if !strings.Contains(got.Fix, tt.wantFix) {
				t.Errorf("fix = %q, want it to contain %q", got.Fix, tt.wantFix)
			}
			if strings.Contains(got.Detail+got.Fix, keyBody) {
				t.Error("result leaks key contents")
			}
		})
	}
}

func TestWithin(t *testing.T) {
	tests := []struct {
		dir, path string
		want      bool
	}{
		{"/a/b", "/a/b/c.pem", true},
		{"/a/b", "/a/b", true},
		{"/a/b/", "/a/b/x/../c.pem", true},
		{"/a/b", "/a/bc/c.pem", false},
		{"/a/b", "/a/c.pem", false},
		{"/a/b", "/a/b/../c.pem", false},
	}
	for _, tt := range tests {
		if got := within(tt.dir, tt.path); got != tt.want {
			t.Errorf("within(%q, %q) = %v, want %v", tt.dir, tt.path, got, tt.want)
		}
	}
}

func TestCheckEndpoints(t *testing.T) {
	withEndpoints := func(list string, routes map[string]int) *testEnv {
		te := newTestEnv()
		te.vars[EnvEndpoints] = list
		te.http.byURL = routes
		return te
	}
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		{"none configured", newTestEnv(), StatusSkip, "no endpoints configured"},
		{"blank list", withEndpoints(" , ", nil), StatusSkip, "no endpoints configured"},
		{"all ok", withEndpoints("http://a:4000/v1, https://b.example/v1/", map[string]int{
			"http://a:4000/v1/models":      200,
			"https://b.example/v1/models":  204,
			"https://b.example/v1//models": 500,
		}), StatusOK, "2 endpoints answered GET /models"},
		// AC-35: a configured endpoint that doesn't answer fails.
		{"non-2xx", withEndpoints("http://a:4000/v1", map[string]int{
			"http://a:4000/v1/models": 401,
		}), StatusFail, "GET http://a:4000/v1/models: HTTP 401"},
		{"redirect status", withEndpoints("http://a/v1", map[string]int{
			"http://a/v1/models": 302,
		}), StatusFail, "HTTP 302"},
		{"timeout", withEndpoints("http://slow/v1", map[string]int{
			"http://slow/v1/models": hangs,
		}), StatusFail, "GET http://slow/v1/models: no answer within 50ms"},
		{"connection refused", withEndpoints("http://down/v1", nil), StatusFail, "connection refused"},
		{"one bad of two", withEndpoints("http://a/v1,http://b/v1", map[string]int{
			"http://a/v1/models": 200,
			"http://b/v1/models": 503,
		}), StatusFail, "http://b/v1/models: HTTP 503"},
		{"invalid url", withEndpoints("localhost:4000", nil), StatusFail, `invalid endpoint URL "localhost:4000"`},
		{"userinfo redacted", withEndpoints("http://user:hunter2@a/v1", map[string]int{
			"http://user:hunter2@a/v1/models": 500,
		}), StatusFail, "http://user:xxxxx@a/v1/models"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkEndpoints(context.Background(), tt.te.env())
			assertResult(t, got, tt.wantStatus, tt.wantDetail)
			if strings.Contains(got.Detail, "hunter2") {
				t.Errorf("detail leaks a password: %q", got.Detail)
			}
		})
	}
}

func TestCheckOpencode(t *testing.T) {
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		{"missing warns", newTestEnv(), StatusWarn, "not found"},
		{"ok", newTestEnv("opencode").cmd("opencode --version", out{stdout: "0.15.2\n"}), StatusOK, "0.15.2"},
		{"broken fails", newTestEnv("opencode").cmd("opencode --version", out{code: 1}), StatusFail, "exit 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertResult(t, checkOpencode(context.Background(), tt.te.env()), tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestCheckLiteLLM(t *testing.T) {
	withURL := func(u string, routes map[string]int) *testEnv {
		te := newTestEnv()
		te.vars[EnvLiteLLMURL] = u
		te.http.byURL = routes
		return te
	}
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
	}{
		{"unset warns", newTestEnv(), StatusWarn, "no LiteLLM proxy configured"},
		{"liveliness", withURL("http://litellm:4000/", map[string]int{
			"http://litellm:4000/health/liveliness": 200,
		}), StatusOK, "http://litellm:4000/ is live"},
		{"models fallback", withURL("http://litellm:4000", map[string]int{
			"http://litellm:4000/health/liveliness": 404,
			"http://litellm:4000/models":            200,
		}), StatusOK, "answered GET /models"},
		{"down fails", withURL("http://litellm:4000", nil), StatusFail, "health/liveliness"},
		{"timeout fails", withURL("http://litellm:4000", map[string]int{
			"http://litellm:4000/health/liveliness": hangs,
			"http://litellm:4000/models":            hangs,
		}), StatusFail, "no answer within"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertResult(t, checkLiteLLM(context.Background(), tt.te.env()), tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestCheckClaudeInImage(t *testing.T) {
	assertResult(t, checkClaudeInImage(context.Background(), newTestEnv().env()), StatusSkip, "available from M2")
}

func TestChecksRegistry(t *testing.T) {
	want := []struct {
		name string
		sev  Severity
	}{
		{"container runtime", Required}, {"devcontainer", Required}, {"git", Required}, {"bd", Required},
		{"beads isolation", Required}, {"github app", Required}, {"endpoints", Required},
		{"opencode", Optional}, {"litellm", Optional}, {"claude in image", Required},
	}
	got := Checks()
	if len(got) != len(want) {
		t.Fatalf("got %d checks, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Severity != w.sev || got[i].Run == nil {
			t.Errorf("check %d = %q/%v, want %q/%v", i, got[i].Name, got[i].Severity, w.name, w.sev)
		}
	}
}

func TestCmdError(t *testing.T) {
	if got := cmdError("", 3, nil); got != "exit 3" {
		t.Errorf("got %q", got)
	}
	if got := cmdError("first\nsecond", 1, nil); got != "exit 1: first" {
		t.Errorf("got %q", got)
	}
	if got := cmdError("x", -1, errors.New("boom")); got != "boom" {
		t.Errorf("got %q", got)
	}
}
