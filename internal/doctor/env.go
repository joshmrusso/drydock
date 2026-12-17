package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Environment variables doctor reads until the global config (C8) exists.
const (
	EnvGitHubAppKey        = "DRYDOCK_GITHUB_APP_KEY"
	EnvGitHubAppID         = "DRYDOCK_GITHUB_APP_ID"
	EnvGitHubInstallation  = "DRYDOCK_GITHUB_INSTALLATION_ID"
	EnvEndpoints           = "DRYDOCK_ENDPOINTS"
	EnvLiteLLMURL          = "DRYDOCK_LITELLM_URL"
	defaultCommandTimeout  = 10 * time.Second
	defaultEndpointTimeout = 5 * time.Second
)

// Cmd is a command for a Runner. Env entries ("K=V") are added to the inherited environment.
type Cmd struct {
	Name string
	Args []string
	Env  []string
}

func (c Cmd) String() string { return strings.Join(append([]string{c.Name}, c.Args...), " ") }

// Runner runs a command and returns its output and exit code. err is non-nil only when the
// command could not be run or finish (not found, timeout); a non-zero exit is not an error.
type Runner interface {
	Run(ctx context.Context, c Cmd) (stdout, stderr string, code int, err error)
}

// HTTPDoer is the part of *http.Client that doctor uses.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Env bundles everything the checks touch, so tests can use fakes.
type Env struct {
	Runner Runner
	// FS is the filesystem rooted at "/": checks open absolute path p as p without its leading
	// slash (see fsPath). os.DirFS("/") in production, fstest.MapFS in tests.
	FS       fs.FS
	HTTP     HTTPDoer
	LookPath func(file string) (string, error)
	Getenv   func(key string) string

	// Home is the user's home directory ("" when unknown).
	Home string
	// Repos are absolute target repo dirs to inspect (--repo).
	Repos []string
	// Platform is GOOS/GOARCH, used to pick the pinned bd binary hash.
	Platform string
	// EndpointTimeout bounds each HTTP probe (default 5s).
	EndpointTimeout time.Duration
}

// OSEnv returns an Env backed by the real system.
func OSEnv(repos []string) Env {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return Env{
		Runner:   ExecRunner{Timeout: defaultCommandTimeout},
		FS:       os.DirFS("/"),
		HTTP:     &http.Client{},
		LookPath: exec.LookPath,
		Getenv:   os.Getenv,
		Home:     home,
		Repos:    repos,
	}
}

func (e Env) withDefaults() Env {
	if e.Platform == "" {
		e.Platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	if e.EndpointTimeout <= 0 {
		e.EndpointTimeout = defaultEndpointTimeout
	}
	if e.Getenv == nil {
		e.Getenv = func(string) string { return "" }
	}
	if e.LookPath == nil {
		e.LookPath = func(f string) (string, error) { return "", fmt.Errorf("%s: %w", f, exec.ErrNotFound) }
	}
	return e
}

// fsPath converts an absolute OS path to a path in Env.FS.
func fsPath(p string) string {
	p = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "/")
	if p == "" {
		return "."
	}
	return p
}

// ExecRunner runs commands with os/exec, each bounded by Timeout.
type ExecRunner struct {
	Timeout time.Duration
}

// maxOutput caps captured stdout/stderr; doctor only needs a version line or two.
const maxOutput = 64 << 10

// Run implements Runner.
func (r ExecRunner) Run(ctx context.Context, c Cmd) (string, string, int, error) {
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, c.Name, c.Args...) //nolint:gosec // doctor runs fixed tool names with fixed arguments
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.WaitDelay = time.Second
	var stdout, stderr capped
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.String(), stderr.String(), -1, fmt.Errorf("%s: %w", c, ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), stderr.String(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return stdout.String(), stderr.String(), -1, fmt.Errorf("run %s: %w", c, err)
	}
	return stdout.String(), stderr.String(), 0, nil
}

// capped keeps the first maxOutput bytes written to it and drops the rest. It deliberately has
// no ReadFrom method, so io.Copy can't bypass the cap.
type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capped) String() string { return c.buf.String() }
