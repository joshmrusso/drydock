package junit

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

// AC-1: realistic JUnit outputs from common runners parse into the expected failures.
func TestParseGolden(t *testing.T) {
	for _, name := range []string{"pytest", "vitest", "playwright", "gotestsum", "nested"} {
		t.Run(name, func(t *testing.T) {
			in, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := Parser{}.Parse(parse.Input{Check: "test", Stdout: in, ExitCode: 1})
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			js, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			js = append(js, '\n')
			path := filepath.Join("testdata", name+".golden.json")
			if *update {
				if err := os.WriteFile(path, js, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create): %v", err)
			}
			if !bytes.Equal(js, want) {
				t.Errorf("mismatch (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", js, want)
			}
		})
	}
}

// AC-1: malformed or missing JUnit is an error, so the runner reports a generic failure.
func TestParseErrors(t *testing.T) {
	malformed, err := os.ReadFile(filepath.Join("testdata", "malformed.txt"))
	if err != nil {
		t.Fatal(err)
	}
	big := "<testsuites>" + strings.Repeat("<testsuite></testsuite>", MaxBytes/23+1) + "</testsuites>"
	tests := []struct {
		name, stdout, want string
	}{
		{"malformed", string(malformed), "junit:"},
		{"empty", "", "no JUnit XML"},
		{"plain text", "FAILED 3 tests\n", "no JUnit XML"},
		{"wrong root", `<?xml version="1.0"?><html><body/></html>`, "unexpected root element <html>"},
		{"doctype", `<?xml version="1.0"?><!DOCTYPE testsuites [<!ENTITY x SYSTEM "file:///etc/passwd">]><testsuites>&x;</testsuites>`, "directives are not supported"},
		{"unknown entity", `<testsuite><testcase name="a"><failure message="&x;"/></testcase></testsuite>`, "junit:"},
		{"truncated", `<testsuites><testsuite>`, "junit:"},
		{"oversized", big, "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parser{}.Parse(parse.Input{Stdout: []byte(tt.stdout)})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse err = %v, want containing %q (failures %v)", err, tt.want, got)
			}
		})
	}
}

// AC-1: mapping details for testcase attributes, messages and stack locations.
func TestParseCases(t *testing.T) {
	tests := []struct {
		name, stdout string
		want         []report.Failure
	}{
		{
			name:   "all passing",
			stdout: `<testsuite><testcase classname="a" name="b"/><testcase classname="a" name="c"><skipped/></testcase></testsuite>`,
			want:   nil,
		},
		{
			name:   "surrounding text and bare testsuite root",
			stdout: "noise <not xml>\n<testsuite><testcase classname=\"pkg.T\" name=\"t1\"><failure message=\"boom\nmore\">x</failure></testcase></testsuite>\ntrailing <junk",
			want:   []report.Failure{{Rule: RuleTest, Message: "pkg.T.t1: boom", Excerpt: "x"}},
		},
		{
			name:   "failure and error on one testcase",
			stdout: `<testsuites><testsuite><testcase name="t"><failure message="f"/><error message="e"/></testcase></testsuite></testsuites>`,
			want: []report.Failure{
				{Rule: RuleTest, Message: "t: f"},
				{Rule: RuleError, Message: "t: e"},
			},
		},
		{
			name:   "message falls back to text then type",
			stdout: `<testsuite><testcase classname="c" name="n"><failure>` + "\n\n  first line\nsecond" + `</failure><error type="Crash"/></testcase></testsuite>`,
			want: []report.Failure{
				{Rule: RuleTest, Message: "c.n: first line", Excerpt: "  first line\nsecond"},
				{Rule: RuleError, Message: "c.n: Crash"},
			},
		},
		{
			name:   "attributes win over the stack",
			stdout: `<testsuite><testcase name="t" file="src/a.py" line="12"><failure message="m">src/b.py:99: boom</failure></testcase></testsuite>`,
			want:   []report.Failure{{File: "src/a.py", Line: 12, Rule: RuleTest, Message: "t: m", Excerpt: "src/b.py:99: boom"}},
		},
		{
			name:   "file attribute, line from the same file in the stack",
			stdout: `<testsuite><testcase name="t" file="tests/a.test.ts"><failure message="m">at x (/r/node_modules/lib/x.js:1:1)` + "\n" + `at other (/r/src/b.ts:3:4)` + "\n" + `at /r/tests/a.test.ts:7:9</failure></testcase></testsuite>`,
			want:   []report.Failure{{File: "tests/a.test.ts", Line: 7, Col: 9, Rule: RuleTest, Message: "t: m", Excerpt: "at x (/r/node_modules/lib/x.js:1:1)\nat other (/r/src/b.ts:3:4)\nat /r/tests/a.test.ts:7:9"}},
		},
		{
			name:   "invalid line attribute ignored",
			stdout: `<testsuite><testcase name="t" file="a.py" line="x"><failure message="m"/></testcase></testsuite>`,
			want:   []report.Failure{{File: "a.py", Rule: RuleTest, Message: "t: m"}},
		},
		{
			name:   "stack skips non-source and library paths",
			stdout: `<testsuite><testcase name="t"><error message="m">GET http://localhost:8080/x failed at 10:30:00` + "\n" + `/usr/lib/python3/site-packages/req/api.py:5: in get` + "\n" + `file:///home/u/app/main.mjs:3:14</error></testcase></testsuite>`,
			want:   []report.Failure{{File: "/home/u/app/main.mjs", Line: 3, Col: 14, Rule: RuleError, Message: "t: m", Excerpt: "GET http://localhost:8080/x failed at 10:30:00\n/usr/lib/python3/site-packages/req/api.py:5: in get\nfile:///home/u/app/main.mjs:3:14"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parser{}.Parse(parse.Input{Stdout: []byte(tt.stdout)})
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(tt.want)
			if !bytes.Equal(gj, wj) {
				t.Errorf("got  %s\nwant %s", gj, wj)
			}
		})
	}
}

// AC-1: the parser is registered under "junit".
func TestRegistered(t *testing.T) {
	if _, ok := parse.Lookup("junit"); !ok {
		t.Fatal(`parser "junit" not registered`)
	}
}
