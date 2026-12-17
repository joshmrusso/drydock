//go:build e2e

// Package check_test runs the drydock binary's `check` command end to end against the Go preset
// fixtures in testdata/fixtures/go. It needs the Go toolchain and golangci-lint on PATH and never
// touches the network (GOPROXY=off; the fixtures have no dependencies).
//
//	go test -tags e2e ./e2e/check/...
package check_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshmrusso/drydock/internal/check/report"
	"github.com/joshmrusso/drydock/internal/config"
)

// fixtures is the Go preset fixture directory, relative to this package.
const fixtures = "../../testdata/fixtures/go"

var (
	drydockBin string // built once by TestMain
	skipReason string // non-empty when the tools are missing
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	for _, tool := range []string{"go", "gofmt", "golangci-lint"} {
		if _, err := exec.LookPath(tool); err != nil {
			skipReason = fmt.Sprintf("e2e check tests need %s on PATH: %v", tool, err)
			return m.Run()
		}
	}
	dir, err := os.MkdirTemp("", "drydock-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	drydockBin = filepath.Join(dir, "drydock")
	build := exec.Command("go", "build", "-o", drydockBin, "github.com/joshmrusso/drydock/cmd/drydock")
	build.Env = offlineEnv()
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build drydock: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// offlineEnv is the environment for every command: no module downloads, no toolchain switch.
func offlineEnv() []string {
	return append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
}

func requireTools(t *testing.T) {
	t.Helper()
	if skipReason != "" {
		t.Skip(skipReason)
	}
}

type result struct {
	code           int
	stdout, stderr string
	outDir         string
}

// check runs `drydock check --repo repo --out <tmp>`.
func check(t *testing.T, repo string) result {
	t.Helper()
	outDir := filepath.Join(t.TempDir(), "out")
	cmd := exec.Command(drydockBin, "check", "--repo", repo, "--out", outDir)
	cmd.Env = offlineEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run drydock: %v", err)
		}
		code = ee.ExitCode()
	}
	return result{code: code, stdout: stdout.String(), stderr: stderr.String(), outDir: outDir}
}

func (r result) String() string {
	return fmt.Sprintf("exit %d\n--- stdout:\n%s\n--- stderr:\n%s", r.code, r.stdout, r.stderr)
}

// copyFixture copies a checked-in fixture into a fresh temp dir, since the format fix rewrites
// files.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join(fixtures, name)
	dst := filepath.Join(t.TempDir(), name)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("copy fixture %s: %v", name, err)
	}
	return dst
}

func readReport(t *testing.T, r result) report.Report {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.outDir, report.JSONFile))
	if err != nil {
		t.Fatalf("read report.json: %v\n%s", err, r)
	}
	var rep report.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatalf("decode report.json: %v", err)
	}
	return rep
}

// gofmtList returns the files under dir that gofmt would change.
func gofmtList(t *testing.T, dir string) []string {
	t.Helper()
	out, err := exec.Command("gofmt", "-l", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("gofmt -l %s: %v\n%s", dir, err, out)
	}
	var files []string
	for _, f := range strings.Fields(string(out)) {
		rel, err := filepath.Rel(dir, f)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, filepath.ToSlash(rel))
	}
	return files
}

// AC-1: a clean repo prints exactly one line, starting with "ok:", and exits 0.
func TestCleanRepoPasses(t *testing.T) {
	requireTools(t)
	repo := copyFixture(t, "clean")
	r := check(t, repo)
	if r.code != 0 {
		t.Fatalf("want exit 0, got %s", r)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "ok:") {
		t.Errorf("want exactly one line starting with %q, got %s", "ok:", r)
	}
	if _, err := os.Stat(filepath.Join(r.outDir, report.JSONFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a passing run must not leave report.json (stat: %v)", err)
	}
}

// faultList is testdata/fixtures/go/broken/faults.json.
type faultList struct {
	Formatted []string `json:"formatted"` // misformatted files, fixed by the format check
	Faults    []struct {
		Check string `json:"check"`
		File  string `json:"file"`
		Line  int    `json:"line"`
	} `json:"faults"`
}

// AC-1, AC-2: the broken repo exits 1, and report.json has each injected fault at its file:line
// and nothing else; the misformatted file is fixed and absent from the report.
func TestBrokenRepoReportsInjectedFaults(t *testing.T) {
	requireTools(t)
	repo := copyFixture(t, "broken")
	data, err := os.ReadFile(filepath.Join(repo, "faults.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want faultList
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatalf("decode faults.json: %v", err)
	}
	if len(want.Faults) == 0 || len(want.Formatted) == 0 {
		t.Fatalf("faults.json lists no faults or no misformatted files: %s", data)
	}
	// AC-2 precondition: the fixture really is misformatted, and only in the listed files.
	if got := gofmtList(t, repo); strings.Join(got, ",") != strings.Join(want.Formatted, ",") {
		t.Fatalf("before the run, gofmt -l lists %q, want %q", got, want.Formatted)
	}

	r := check(t, repo)
	if r.code != 1 {
		t.Fatalf("want exit 1, got %s", r)
	}
	rep := readReport(t, r)

	// AC-1: every injected fault is reported at its file:line.
	faultFiles := map[string]bool{}
	for _, f := range want.Faults {
		faultFiles[f.File] = true
		found := false
		for _, got := range rep.Failures {
			if got.Check == f.Check && got.File == f.File && got.Line == f.Line {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("fault %s %s:%d missing from report.json", f.Check, f.File, f.Line)
		}
	}
	// AC-1: nothing from untouched files, and one diagnostic per listed fault.
	for _, got := range rep.Failures {
		if !faultFiles[got.File] {
			t.Errorf("failure outside the injected-fault files: %+v", got)
		}
	}
	if len(rep.Failures) != len(want.Faults) {
		t.Errorf("report has %d failures, faults.json lists %d:\n%s", len(rep.Failures), len(want.Faults), r)
	}
	if len(rep.Truncated) != 0 {
		t.Errorf("unexpected truncation: %v", rep.Truncated)
	}

	// AC-2: the format fix rewrote the misformatted file, and the report never mentions it.
	if got := gofmtList(t, repo); len(got) != 0 {
		t.Errorf("after the run, gofmt -l still lists %q", got)
	}
	for _, f := range want.Formatted {
		for _, got := range rep.Failures {
			if got.File == f {
				t.Errorf("report points at the formatted file %s: %+v", f, got)
			}
		}
	}
	for _, c := range rep.Checks {
		if c.Name == "format" {
			t.Errorf("format check appears in the report: %+v", c)
		}
	}
}

// Faults generated in the "many" fixture, per kind.
const (
	manyVet  = 60 // malformed struct tags: one go vet diagnostic each, also one govet lint issue
	manyLint = 60 // unchecked errors: errcheck only
	manyTest = 60 // failing tests
)

// writeMany generates the "many" fixture: manyVet + manyLint + manyTest injected faults, which
// the vet, lint and test checks report as manyVet, manyLint+manyVet and manyTest failures.
func writeMany(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "many")
	var vet, lint, test strings.Builder
	vet.WriteString("package many\n\n// Record has malformed struct tags.\ntype Record struct {\n")
	for i := range manyVet {
		fmt.Fprintf(&vet, "\tF%d string `json:f%d`\n", i, i)
	}
	vet.WriteString("}\n")
	lint.WriteString("package many\n\nimport \"os\"\n\n// Cleanup removes paths, ignoring errors.\nfunc Cleanup(p string) {\n")
	for range manyLint {
		lint.WriteString("\tos.Remove(p)\n")
	}
	lint.WriteString("}\n")
	test.WriteString("package many\n\nimport \"testing\"\n")
	for i := range manyTest {
		fmt.Fprintf(&test, "\nfunc TestFail%d(t *testing.T) {\n\tt.Errorf(\"failure %d\")\n}\n", i, i)
	}
	files := map[string]string{
		"go.mod":       "module example.com/fixture/many\n\ngo 1.27\n",
		"drydock.yaml": "preset: go\n",
		"doc.go":       "// Package many is a generated fixture with hundreds of check failures.\npackage many\n",
		"vet.go":       vet.String(),
		"lint.go":      lint.String(),
		"many_test.go": test.String(),
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// AC-3: 240 failures are capped at 20 per check and 50 in total, with exact truncated counts.
func TestManyFailuresAreCapped(t *testing.T) {
	requireTools(t)
	repo := writeMany(t)
	r := check(t, repo)
	if r.code != 1 {
		t.Fatalf("want exit 1, got %s", r)
	}
	rep := readReport(t, r)

	// The preset runs vet, lint, test in that order; the caps fill in that order.
	totals := []struct {
		name  string
		total int
	}{{"vet", manyVet}, {"lint", manyLint + manyVet}, {"test", manyTest}}
	if sum := manyVet + manyLint + manyVet + manyTest; sum < 200 {
		t.Fatalf("fixture yields only %d failures, want >= 200", sum)
	}
	perCheck, remaining := config.DefaultPerCheck, config.DefaultTotal
	wantTrunc := map[string]int{}
	var wantChecks []report.CheckSummary
	for _, c := range totals {
		shown := min(c.total, perCheck, remaining)
		remaining -= shown
		wantChecks = append(wantChecks, report.CheckSummary{Name: c.name, Failures: shown, Total: c.total})
		if c.total > shown {
			wantTrunc[c.name] = c.total - shown
		}
	}
	// With 60/120/60 failures: 20 + 20 + 10 shown; truncated vet 40, lint 100, test 50.
	if fmt.Sprint(rep.Checks) != fmt.Sprint(wantChecks) {
		t.Errorf("checks = %+v, want %+v", rep.Checks, wantChecks)
	}
	if fmt.Sprint(rep.Truncated) != fmt.Sprint(wantTrunc) {
		t.Errorf("truncated = %v, want %v", rep.Truncated, wantTrunc)
	}
	if len(rep.Failures) != config.DefaultTotal {
		t.Errorf("report has %d failures, want %d", len(rep.Failures), config.DefaultTotal)
	}
	perCheckGot := map[string]int{}
	for _, f := range rep.Failures {
		perCheckGot[f.Check]++
	}
	for _, c := range wantChecks {
		if perCheckGot[c.Name] != c.Failures {
			t.Errorf("check %s: %d failures listed, want %d", c.Name, perCheckGot[c.Name], c.Failures)
		}
	}
}

// AC-3: a misconfigured drydock.yaml exits 2 and names the unknown key.
func TestBadConfigExits2(t *testing.T) {
	requireTools(t)
	repo := copyFixture(t, "badconfig")
	r := check(t, repo)
	if r.code != 2 {
		t.Fatalf("want exit 2, got %s", r)
	}
	if !strings.Contains(r.stderr, "colour: unknown key") {
		t.Errorf("stderr does not name the unknown key %q:\n%s", "colour", r)
	}
}
