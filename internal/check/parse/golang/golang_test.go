package golang

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

var update = flag.Bool("update", false, "rewrite the .golden.json files in testdata/")

// root is the repo root that gen_testdata.go substitutes for the capture's temp dir.
const root = "/repo"

func load(t *testing.T, dir, name string) parse.Input {
	t.Helper()
	base := filepath.Join("testdata", dir, name)
	stdout, err := os.ReadFile(base + ".stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.ReadFile(base + ".stderr")
	if err != nil {
		t.Fatal(err)
	}
	return parse.Input{Check: "c", RepoRoot: root, Stdout: stdout, Stderr: stderr}
}

func golden(t *testing.T, path string, got []report.Failure) {
	t.Helper()
	if got == nil {
		got = []report.Failure{}
	}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if *update {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if !bytes.Equal(b, want) {
		t.Errorf("%s mismatch (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", path, b, want)
	}
}

func byMessage(fs []report.Failure) map[string]report.Failure {
	m := map[string]report.Failure{}
	for _, f := range fs {
		m[f.Message] = f
	}
	return m
}

func messages(fs []report.Failure) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Message)
	}
	return out
}

// AC-1: each parser turns captured real tool output into the expected failures (golden files),
// with the key properties of each scenario checked explicitly as well.
func TestGolden(t *testing.T) {
	tests := []struct {
		parser, dir, name string
		check             func(t *testing.T, fs []report.Failure)
	}{
		{GoTestJSON, "gotest", "pass", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 0 {
				t.Errorf("passing run: got %v", messages(fs))
			}
		}},
		{GoTestJSON, "gotest", "fail", func(t *testing.T, fs []report.Failure) {
			want := report.Failure{
				File: "/repo/calc/calc_test.go", Line: 8, Rule: RuleTest,
				Message: "TestAdd failed: Add(1, 2) = -1, want 3",
				Excerpt: "    calc/calc_test.go:6: adding 1 and 2\n    calc/calc_test.go:8: Add(1, 2) = -1, want 3",
			}
			if len(fs) != 1 || fs[0] != want {
				t.Errorf("got %+v\nwant [%+v]", fs, want)
			}
		}},
		{GoTestJSON, "gotest", "subtests", func(t *testing.T, fs []report.Failure) {
			got := messages(fs)
			want := []string{
				"TestTable/bad failed: case bad failed",
				"TestTable/worse failed: case worse failed",
				"TestNested/outer/inner failed: deep failure",
				"TestParentToo/child failed: child failure",
				"TestParentToo failed: parent failure after subtests",
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("messages = %q\nwant %q", got, want)
			}
		}},
		{GoTestJSON, "gotest", "parallel", func(t *testing.T, fs []report.Failure) {
			m := byMessage(fs)
			slow, quick := m["TestSlow failed: slow broke"], m["TestQuick failed: quick broke"]
			if len(fs) != 2 || slow.Line != 12 || quick.Line != 20 {
				t.Fatalf("got %+v", fs)
			}
			if strings.Contains(slow.Excerpt, "quick") || strings.Contains(quick.Excerpt, "slow") {
				t.Errorf("interleaved output mixed up:\n%s\n---\n%s", slow.Excerpt, quick.Excerpt)
			}
			if !strings.Contains(quick.Excerpt, "quick end") {
				t.Errorf("output after the failure missing from excerpt:\n%s", quick.Excerpt)
			}
		}},
		{GoTestJSON, "gotest", "buildfail", checkBuildFail},
		{GoTestJSON, "gotest", "buildfail_text", checkBuildFail},
		{GoTestJSON, "gotest", "panic", func(t *testing.T, fs []report.Failure) {
			m := byMessage(fs)
			div := m["TestDiv failed: panic: runtime error: integer divide by zero [recovered, repanicked]"]
			if div.File != "/repo/boom/boom_test.go" || div.Line != 7 {
				t.Errorf("TestDiv: got %+v", div)
			}
			initp := m["example.com/fixture/initp failed: panic: assignment to entry in nil map"]
			if initp.File != "/repo/initp/initp_test.go" || initp.Line != 7 || !strings.Contains(initp.Excerpt, "goroutine 1") {
				t.Errorf("init panic: got %+v", initp)
			}
			mainp := m["example.com/fixture/mainp failed"]
			if mainp.Excerpt != "setup: database unavailable" {
				t.Errorf("TestMain exit: got %+v", mainp)
			}
			if len(fs) != 3 {
				t.Errorf("got %q", messages(fs))
			}
		}},
		{GoTestJSON, "gotest", "nofullpath", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 1 || fs[0].File != "pkg/calc/calc_test.go" || fs[0].Line != 6 {
				t.Errorf("got %+v", fs)
			}
		}},
		{GolangciLintJSON, "golangci", "issues", func(t *testing.T, fs []report.Failure) {
			rules := map[string]bool{}
			for _, f := range fs {
				rules[f.Rule] = true
				if f.File != "store/store.go" || f.Line == 0 || f.Excerpt == "" {
					t.Errorf("incomplete issue %+v", f)
				}
			}
			for _, r := range []string{"errcheck", "gosec/G306", "govet/printf", "misspell", "revive/exported", "unused"} {
				if !rules[r] {
					t.Errorf("rule %q missing; got %v", r, rules)
				}
			}
		}},
		{GolangciLintJSON, "golangci", "stats", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 1 || fs[0].Rule != "errcheck" || fs[0].Line != 6 || fs[0].Col != 21 {
				t.Errorf("got %+v", fs)
			}
		}},
		{GolangciLintJSON, "golangci", "clean", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 0 {
				t.Errorf("got %+v", fs)
			}
		}},
		{GolangciLintJSON, "golangci", "typecheck", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 1 || fs[0].File != "broken/broken.go" || fs[0].Line != 3 || fs[0].Col != 23 ||
				!strings.HasPrefix(fs[0].Message, "cannot use") {
				t.Errorf("got %+v", fs)
			}
		}},
		{GoVet, "vet", "issues", func(t *testing.T, fs []report.Failure) {
			files := map[string]bool{}
			for _, f := range fs {
				files[f.File] = true
			}
			if len(fs) != 5 || len(files) != 4 {
				t.Errorf("got %+v", fs)
			}
			if fs[0].File != "broken/broken.go" || fs[0].Line != 3 || fs[0].Col != 23 || fs[0].Rule != RuleVet {
				t.Errorf("vet: prefixed type error: got %+v", fs[0])
			}
		}},
		{GoVet, "vet", "clean", func(t *testing.T, fs []report.Failure) {
			if len(fs) != 0 {
				t.Errorf("got %+v", fs)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.dir+"/"+tt.name, func(t *testing.T) {
			p, ok := parse.Lookup(tt.parser)
			if !ok {
				t.Fatalf("parser %q not registered", tt.parser)
			}
			fs, err := p.Parse(load(t, tt.dir, tt.name))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			golden(t, filepath.Join("testdata", tt.dir, tt.name+".golden.json"), fs)
			tt.check(t, fs)
		})
	}
}

func checkBuildFail(t *testing.T, fs []report.Failure) {
	t.Helper()
	m := byMessage(fs)
	broken := m[`example.com/fixture/broken: build failed: cannot use "x" (untyped string constant) as int value in return statement`]
	if broken.File != "broken/broken.go" || broken.Line != 3 || broken.Col != 23 || broken.Rule != RuleBuild ||
		!strings.Contains(broken.Excerpt, "# example.com/fixture/broken") {
		t.Errorf("broken: got %+v\nall: %q", broken, messages(fs))
	}
	bad := m["example.com/fixture/badtest: build failed: undefined: undefined"]
	if bad.File != "badtest/badtest_test.go" || bad.Line != 5 {
		t.Errorf("badtest: got %+v\nall: %q", bad, messages(fs))
	}
	// user imports broken and fails on broken's error: reported once, as broken's failure.
	if len(fs) != 2 {
		t.Errorf("got %q", messages(fs))
	}
}

// AC-1: absolute paths from -fullpath become repo-relative in the report.
func TestGoTestPathsRelativeAfterBuild(t *testing.T) {
	fs, err := goTestParser{}.Parse(load(t, "gotest", "fail"))
	if err != nil {
		t.Fatal(err)
	}
	r := report.Build(root, fs, report.Caps{})
	if len(r.Failures) != 1 || r.Failures[0].File != "calc/calc_test.go" {
		t.Errorf("got %+v", r.Failures)
	}
}

// AC-1: edge cases on synthetic input.
func TestGoTestSynthetic(t *testing.T) {
	tests := []struct {
		name    string
		stdout  string
		stderr  string
		want    []report.Failure
		wantErr bool
	}{
		{name: "empty", stdout: ""},
		{name: "no JSON at all", stdout: "go: something went wrong\n", wantErr: true},
		{
			name: "non-JSON lines are ignored, older Go without OutputType",
			stdout: "go: downloading example.com/dep v1.0.0\n" +
				`{"Action":"run","Package":"m/p","Test":"TestX"}` + "\n" +
				`{"Action":"output","Package":"m/p","Test":"TestX","Output":"    x_test.go:3: logged\n"}` + "\n" +
				`{"Action":"output","Package":"m/p","Test":"TestX","Output":"    x_test.go:4: boom\n"}` + "\n" +
				`{"Action":"output","Package":"m/p","Test":"TestX","Output":"--- FAIL: TestX (0.00s)\n"}` + "\n" +
				`{"Action":"fail","Package":"m/p","Test":"TestX"}` + "\n" +
				`{"Action":"output","Package":"m/p","Output":"FAIL\n"}` + "\n" +
				`{"Action":"fail","Package":"m/p"}` + "\n",
			want: []report.Failure{{
				File: "p/x_test.go", Line: 3, Rule: RuleTest, Message: "TestX failed: logged",
				Excerpt: "    x_test.go:3: logged\n    x_test.go:4: boom",
			}},
		},
		{
			name: "text build output on stderr whose header names another package",
			stdout: `{"Action":"output","Package":"m/p","Output":"FAIL\tm/p [build failed]\n"}` + "\n" +
				`{"Action":"fail","Package":"m/p"}` + "\n",
			stderr: "# m/dep\ndep/dep.go:1:2: syntax error\n",
			want: []report.Failure{{
				File: "dep/dep.go", Line: 1, Col: 2, Rule: RuleBuild, Message: "m/p: build failed: syntax error",
				Excerpt: "# m/dep\ndep/dep.go:1:2: syntax error",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := goTestParser{}.Parse(parse.Input{RepoRoot: root, Stdout: []byte(tt.stdout), Stderr: []byte(tt.stderr)})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// AC-1
func TestGuessModules(t *testing.T) {
	tests := []struct {
		pkgs []string
		pkg  string
		dir  string
	}{
		{[]string{"github.com/a/b/x/y"}, "github.com/a/b/x/y", "x/y"},
		{[]string{"github.com/a/b/v2/x"}, "github.com/a/b/v2/x", "x"},
		{[]string{"drydock/internal/x"}, "drydock/internal/x", "internal/x"},
		{[]string{"example.com/m/a", "example.com/m/b/c"}, "example.com/m/b/c", "b/c"},
		{[]string{"example.com/m/a"}, "example.com/m/a", ""},
	}
	for _, tt := range tests {
		mod := guessModules(tt.pkgs)
		if got := pkgDir(tt.pkg, mod[tt.pkg]); got != tt.dir {
			t.Errorf("pkgDir(%q) with %v = %q, want %q", tt.pkg, tt.pkgs, got, tt.dir)
		}
	}
}

// AC-1
func TestGolangciSynthetic(t *testing.T) {
	issue := `{"Issues":[{"FromLinter":"staticcheck","Text":"SA4006: x is never used","SourceLines":["a","b"],"Pos":{"Filename":"p/a.go","Line":3,"Column":2}}],"Report":{"Error":"can't load package q"}}`
	tests := []struct {
		name    string
		stdout  string
		want    []report.Failure
		wantErr bool
	}{
		{name: "empty", stdout: ""},
		{name: "no JSON", stdout: "level=error msg=\"bad config\"\n", wantErr: true},
		{
			name:   "preamble and trailing stats",
			stdout: "level=warning msg=\"something\"\n{not json\n" + issue + "\n1 issues:\n* staticcheck: 1\n",
			want: []report.Failure{
				{File: "p/a.go", Line: 3, Col: 2, Rule: "staticcheck/SA4006", Message: "SA4006: x is never used", Excerpt: "a\nb"},
				{Rule: RuleGolangciLint, Message: "can't load package q"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := golangciParser{}.Parse(parse.Input{Stdout: []byte(tt.stdout)})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// AC-1
func TestVetSynthetic(t *testing.T) {
	stderr := "# m/p\n" +
		"# [m/p]\n" +
		"p/a.go:5:2: printf: bad verb\n" +
		"\tcontext line\n" +
		"p/b.go:7: unreachable code\n" +
		"go: some other error\n" +
		"  stray indented line\n"
	got, err := vetParser{}.Parse(parse.Input{Stderr: []byte(stderr)})
	if err != nil {
		t.Fatal(err)
	}
	want := []report.Failure{
		{File: "p/a.go", Line: 5, Col: 2, Rule: "vet/printf", Message: "bad verb", Excerpt: "p/a.go:5:2: printf: bad verb\n\tcontext line"},
		{File: "p/b.go", Line: 7, Rule: RuleVet, Message: "unreachable code", Excerpt: "p/b.go:7: unreachable code"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}
