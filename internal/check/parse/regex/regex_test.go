package regex

import (
	"strings"
	"testing"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// AC-1: common compiler and linter line formats become located failures.
func TestParseLine(t *testing.T) {
	tests := []struct {
		name, line string
		want       report.Failure
	}{
		{"gcc error", "src/main.c:12:5: error: 'x' undeclared (first use in this function)",
			report.Failure{File: "src/main.c", Line: 12, Col: 5, Rule: "error", Message: "'x' undeclared (first use in this function)"}},
		{"gcc warning", "src/main.c:3:10: warning: unused variable 'y' [-Wunused-variable]",
			report.Failure{File: "src/main.c", Line: 3, Col: 10, Rule: "warning", Message: "unused variable 'y' [-Wunused-variable]"}},
		{"gcc fatal error", "lib/a.h:1:10: fatal error: b.h: No such file or directory",
			report.Failure{File: "lib/a.h", Line: 1, Col: 10, Rule: "fatal error", Message: "b.h: No such file or directory"}},
		{"go vet", "./internal/x/x.go:42:2: printf: fmt.Sprintf format %d has arg s of wrong type string",
			report.Failure{File: "./internal/x/x.go", Line: 42, Col: 2, Rule: "regex", Message: "printf: fmt.Sprintf format %d has arg s of wrong type string"}},
		{"golangci-lint", "internal/x/x.go:7:6: func `unused` is unused (unused)",
			report.Failure{File: "internal/x/x.go", Line: 7, Col: 6, Rule: "regex", Message: "func `unused` is unused (unused)"}},
		{"go build", "./main.go:9:2: undefined: foo",
			report.Failure{File: "./main.go", Line: 9, Col: 2, Rule: "regex", Message: "undefined: foo"}},
		{"go test indented", "    calc_test.go:27: Div(1, 0) error = <nil>, want ErrDivZero",
			report.Failure{File: "calc_test.go", Line: 27, Rule: "regex", Message: "Div(1, 0) error = <nil>, want ErrDivZero"}},
		{"mypy", "app/models.py:88: error: Incompatible return value type (got \"int\", expected \"str\")  [return-value]",
			report.Failure{File: "app/models.py", Line: 88, Rule: "error", Message: "Incompatible return value type (got \"int\", expected \"str\")  [return-value]"}},
		{"mypy note", "app/models.py:90: note: See https://mypy.rtfd.io/",
			report.Failure{File: "app/models.py", Line: 90, Rule: "note", Message: "See https://mypy.rtfd.io/"}},
		{"ruff", "app/__init__.py:1:8: F401 [*] `os` imported but unused",
			report.Failure{File: "app/__init__.py", Line: 1, Col: 8, Rule: "regex", Message: "F401 [*] `os` imported but unused"}},
		{"eslint unix", "/repo/src/app.js:3:7: 'a' is assigned a value but never used. [Error/no-unused-vars]",
			report.Failure{File: "/repo/src/app.js", Line: 3, Col: 7, Rule: "regex", Message: "'a' is assigned a value but never used. [Error/no-unused-vars]"}},
		{"tsc paren", "src/index.ts(14,3): error TS2322: Type 'number' is not assignable to type 'string'.",
			report.Failure{File: "src/index.ts", Line: 14, Col: 3, Rule: "error", Message: "TS2322: Type 'number' is not assignable to type 'string'."}},
		{"tsc pretty", "src/index.ts:14:3 - error TS2322: Type 'number' is not assignable to type 'string'.",
			report.Failure{File: "src/index.ts", Line: 14, Col: 3, Rule: "error", Message: "TS2322: Type 'number' is not assignable to type 'string'."}},
		{"tsc pretty coloured", "\x1b[96msrc/index.ts\x1b[0m:\x1b[93m14\x1b[0m:\x1b[93m3\x1b[0m - \x1b[91merror\x1b[0m\x1b[90m TS2322: \x1b[0mType 'number' is not assignable.",
			report.Failure{File: "src/index.ts", Line: 14, Col: 3, Rule: "error", Message: "TS2322: Type 'number' is not assignable."}},
		{"msbuild warning", `Program.cs(10,17): warning CS0168: The variable 'e' is declared but never used`,
			report.Failure{File: "Program.cs", Line: 10, Col: 17, Rule: "warning", Message: "CS0168: The variable 'e' is declared but never used"}},
		{"leading severity", "error: src/lib.rs:4: expected `;`",
			report.Failure{File: "src/lib.rs", Line: 4, Rule: "error", Message: "expected `;`"}},
		{"leading warning uppercase", "WARNING: pkg/a.py:2:1: deprecated call",
			report.Failure{File: "pkg/a.py", Line: 2, Col: 1, Rule: "warning", Message: "deprecated call"}},
		{"bracketed code severity", "src/a.rs:1:1: warning[unused]: unused import",
			report.Failure{File: "src/a.rs", Line: 1, Col: 1, Rule: "warning", Message: "unused import"}},
		{"windows path", `C:\work\proj\main.c:7:1: error: expected ';'`,
			report.Failure{File: `C:\work\proj\main.c`, Line: 7, Col: 1, Rule: "error", Message: "expected ';'"}},
		{"dotfile without dir", ".eslintrc.js:2: bad config",
			report.Failure{File: ".eslintrc.js", Line: 2, Rule: "regex", Message: "bad config"}},
		{"trailing whitespace and CR", "a/b.go:1:2: msg  \r",
			report.Failure{File: "a/b.go", Line: 1, Col: 2, Rule: "regex", Message: "msg"}},
		{"extensionless path with slash", "bin/run:5: syntax error near unexpected token",
			report.Failure{File: "bin/run", Line: 5, Rule: "regex", Message: "syntax error near unexpected token"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseLine(tt.line)
			if !ok {
				t.Fatalf("ParseLine(%q) did not match", tt.line)
			}
			if got != tt.want {
				t.Errorf("ParseLine(%q)\n got  %+v\n want %+v", tt.line, got, tt.want)
			}
		})
	}
}

// AC-1: lines that only look like locations are not failures.
func TestParseLineNegatives(t *testing.T) {
	for _, line := range []string{
		"",
		"ok  \tgithub.com/acme/widget\t0.012s",
		"Error:12: something broke",           // path part has no . or /
		"main:3: oops",                        // ditto
		"Makefile:12: *** missing separator.", // ditto
		"10:00:01: server started",
		"127.0.0.1:8080: connection refused",
		"2026/12/17 10:00:00 listening",
		"http://example.com:8080/path: not found",
		"src/a.go:12:5:",       // no message
		"src/a.go:12: ",        // no message
		"src/a.go:x: bad line", // non-numeric line
		"my file.go:3: spaces", // paths with spaces are unsupported
		"--- FAIL: TestDiv (0.00s)",
		"    at Object.<anonymous> (src/a.test.js:4:9)",
		`  File "app/x.py", line 3, in <module>`,
		"FAILED tests/test_math.py::test_add - assert 3 == 4",
		"make: *** [Makefile:20: check] Error 1",
		"src/index.ts(14): error TS1: missing col",
	} {
		if f, ok := ParseLine(line); ok {
			t.Errorf("ParseLine(%q) matched: %+v", line, f)
		}
	}
}

// AC-1: Parse scans stdout then stderr and ignores everything else.
func TestParse(t *testing.T) {
	in := parse.Input{
		Check:    "lint",
		Stdout:   []byte("# github.com/acme/widget\n./a.go:1:2: undefined: x\nnoise\n" + strings.Repeat("y", maxLine+1) + "\nb.go:3: warning: last line without newline"),
		Stderr:   []byte("c.py:4:1: error: boom\nexit status 1\n"),
		ExitCode: 1,
	}
	got, err := Parser{}.Parse(in)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []report.Failure{
		{File: "./a.go", Line: 1, Col: 2, Rule: "regex", Message: "undefined: x"},
		{File: "b.go", Line: 3, Rule: "warning", Message: "last line without newline"},
		{File: "c.py", Line: 4, Col: 1, Rule: "error", Message: "boom"},
	}
	if len(got) != len(want) {
		t.Fatalf("Parse = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("failure %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	if got, err := (Parser{}).Parse(parse.Input{Stdout: []byte("all good\n")}); err != nil || len(got) != 0 {
		t.Errorf("Parse(clean) = %v, %v; want none", got, err)
	}
}

// AC-1: the parser is registered under "regex".
func TestRegistered(t *testing.T) {
	if _, ok := parse.Lookup("regex"); !ok {
		t.Fatal(`parser "regex" not registered`)
	}
}
