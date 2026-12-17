package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// out is a canned command result.
type out struct {
	stdout, stderr string
	code           int
	err            error
}

// fakeRunner answers commands keyed by "<base name> <args...>". Unknown commands fail to start.
type fakeRunner struct {
	cmds  map[string]out
	calls []Cmd
}

func (f *fakeRunner) Run(_ context.Context, c Cmd) (string, string, int, error) {
	f.calls = append(f.calls, c)
	key := strings.Join(append([]string{filepath.Base(c.Name)}, c.Args...), " ")
	o, ok := f.cmds[key]
	if !ok {
		return "", "", -1, fmt.Errorf("fake: unexpected command %q: %w", key, exec.ErrNotFound)
	}
	return o.stdout, o.stderr, o.code, o.err
}

// hangs, as a fakeHTTP status, makes the request block until its context ends, like an endpoint
// that never answers.
const hangs = -1

// fakeHTTP answers requests by URL with a status code (or hangs); unknown URLs get a transport
// error.
type fakeHTTP struct {
	byURL map[string]int
	urls  []string
}

func (f *fakeHTTP) Do(req *http.Request) (*http.Response, error) {
	f.urls = append(f.urls, req.URL.String())
	code, ok := f.byURL[req.URL.String()]
	switch {
	case !ok:
		return nil, errors.New("dial tcp: connection refused")
	case code == hangs:
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

// testEnv is a builder for fake environments.
type testEnv struct {
	tools  map[string]bool
	runner *fakeRunner
	fs     fstest.MapFS
	http   *fakeHTTP
	vars   map[string]string
	home   string
	repos  []string
}

func newTestEnv(tools ...string) *testEnv {
	te := &testEnv{
		tools:  map[string]bool{},
		runner: &fakeRunner{cmds: map[string]out{}},
		fs:     fstest.MapFS{},
		http:   &fakeHTTP{byURL: map[string]int{}},
		vars:   map[string]string{},
		home:   "/home/u",
	}
	for _, t := range tools {
		te.tools[t] = true
	}
	return te
}

func (te *testEnv) cmd(key string, o out) *testEnv {
	te.runner.cmds[key] = o
	return te
}

func (te *testEnv) file(p, content string, mode fs.FileMode) *testEnv {
	te.fs[fsPath(p)] = &fstest.MapFile{Data: []byte(content), Mode: mode}
	return te
}

func (te *testEnv) dir(p string) *testEnv {
	te.fs[fsPath(p)] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	return te
}

func (te *testEnv) env() Env {
	return Env{
		Runner: te.runner,
		FS:     te.fs,
		HTTP:   te.http,
		LookPath: func(f string) (string, error) {
			if te.tools[f] {
				return "/usr/bin/" + f, nil
			}
			return "", fmt.Errorf("%s: %w", f, exec.ErrNotFound)
		},
		Getenv:          func(k string) string { return te.vars[k] },
		Home:            te.home,
		Repos:           te.repos,
		Platform:        "linux/amd64",
		EndpointTimeout: 50 * time.Millisecond,
	}.withDefaults()
}

// assertResult checks a result's status and that its detail contains want.
func assertResult(t *testing.T, got Result, wantStatus Status, wantDetail string) {
	t.Helper()
	if got.Status != wantStatus {
		t.Errorf("status = %q, want %q (detail %q, fix %q)", got.Status, wantStatus, got.Detail, got.Fix)
	}
	if !strings.Contains(got.Detail, wantDetail) {
		t.Errorf("detail = %q, want it to contain %q", got.Detail, wantDetail)
	}
	if (got.Status == StatusFail || got.Status == StatusWarn) && got.Fix == "" {
		t.Errorf("%s result has no fix hint: %q", got.Status, got.Detail)
	}
	if strings.Contains(got.Detail, "\n") || strings.Contains(got.Fix, "\n") {
		t.Errorf("result spans lines: %q / %q", got.Detail, got.Fix)
	}
}
