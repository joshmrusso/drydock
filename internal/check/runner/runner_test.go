package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
	"github.com/joshmrusso/drydock/internal/config"
)

// response is what fakeExec returns for one command.
type response struct {
	stdout, stderr string
	code           int
	truncated      bool
	err            error
}

// fakeExec returns canned responses by command string (default: exit 0, no output) and records
// the order of calls.
type fakeExec struct {
	resp  map[string]response
	calls []string
}

func (f *fakeExec) Run(_ context.Context, _, command string, _ time.Duration) (Output, error) {
	f.calls = append(f.calls, command)
	r := f.resp[command]
	return Output{Stdout: []byte(r.stdout), Stderr: []byte(r.stderr), ExitCode: r.code, Truncated: r.truncated}, r.err
}

// fakeParser returns fixed failures or an error, and records its input.
type fakeParser struct {
	failures []report.Failure
	err      error
	got      *parse.Input
}

func (p fakeParser) Parse(in parse.Input) ([]report.Failure, error) {
	if p.got != nil {
		*p.got = in
	}
	return p.failures, p.err
}

func lookupFrom(m map[string]parse.Parser) ParserLookup {
	return func(name string) (parse.Parser, bool) {
		p, ok := m[name]
		return p, ok
	}
}

func writeConfig(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		tier      Tier
		resp      map[string]response
		parsers   map[string]parse.Parser
		wantCalls []string
		wantFails []report.Failure
		wantN     int
	}{
		{
			name: "tier fast selects only fast checks, in config order",
			yaml: `checks:
  - {name: a, cmd: cmd-a}
  - {name: slow, cmd: cmd-slow, tier: slow}
  - {name: b, cmd: cmd-b, tier: fast}
`,
			tier:      TierFast,
			wantCalls: []string{"cmd-a", "cmd-b"},
			wantN:     2,
		},
		{
			name: "tier all selects every check",
			yaml: `checks:
  - {name: a, cmd: cmd-a}
  - {name: slow, cmd: cmd-slow, tier: slow}
  - {name: b, cmd: cmd-b}
`,
			tier:      TierAll,
			wantCalls: []string{"cmd-a", "cmd-slow", "cmd-b"},
			wantN:     3,
		},
		{
			// AC-2: every fix runs before any cmd.
			name: "all fixes run before all cmds",
			yaml: `checks:
  - {name: a, fix: fix-a, cmd: cmd-a}
  - {name: b, cmd: cmd-b}
  - {name: c, fix: fix-c, cmd: cmd-c}
`,
			tier:      TierAll,
			wantCalls: []string{"fix-a", "fix-c", "cmd-a", "cmd-b", "cmd-c"},
			wantN:     3,
		},
		{
			name: "nonzero fix exit becomes a failure and the cmd still runs",
			yaml: `checks:
  - {name: fmt, fix: fix-fmt, cmd: cmd-fmt}
`,
			tier:      TierAll,
			resp:      map[string]response{"fix-fmt": {stdout: "out", stderr: "boom", code: 1}},
			wantCalls: []string{"fix-fmt", "cmd-fmt"},
			wantFails: []report.Failure{{Check: "fmt", Rule: RuleFix, Message: "fix command exited 1", Excerpt: "out\nboom"}},
			wantN:     1,
		},
		{
			name: "fix timeout becomes a failure",
			yaml: `checks:
  - {name: fmt, fix: fix-fmt, timeout: 1s}
`,
			tier:      TierAll,
			resp:      map[string]response{"fix-fmt": {stderr: "slow", code: -1, err: fmt.Errorf("%w after 1s", ErrTimeout)}},
			wantCalls: []string{"fix-fmt"},
			wantFails: []report.Failure{{Check: "fmt", Rule: RuleFix, Message: "fix command timed out after 1s", Excerpt: "slow"}},
			wantN:     1,
		},
		{
			name: "fix-only check passes once its fix succeeds",
			yaml: `checks:
  - {name: fmt, fix: fix-fmt}
`,
			tier:      TierAll,
			wantCalls: []string{"fix-fmt"},
			wantN:     1,
		},
		{
			name: "parser failures pass through with the check name set",
			yaml: `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
`,
			tier: TierAll,
			resp: map[string]response{"cmd-lint": {stdout: "x", code: 1}},
			parsers: map[string]parse.Parser{"p": fakeParser{failures: []report.Failure{
				{File: "a.go", Line: 3, Rule: "r1", Message: "m1"},
				{Check: "other", File: "b.go", Line: 4, Rule: "r2", Message: "m2"},
			}}},
			wantCalls: []string{"cmd-lint"},
			wantFails: []report.Failure{
				{Check: "lint", File: "a.go", Line: 3, Rule: "r1", Message: "m1"},
				{Check: "lint", File: "b.go", Line: 4, Rule: "r2", Message: "m2"},
			},
			wantN: 1,
		},
		{
			name: "parser failures count even when the command exits 0",
			yaml: `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
`,
			tier:      TierAll,
			parsers:   map[string]parse.Parser{"p": fakeParser{failures: []report.Failure{{Message: "m"}}}},
			wantCalls: []string{"cmd-lint"},
			wantFails: []report.Failure{{Check: "lint", Message: "m"}},
			wantN:     1,
		},
		{
			name: "nonzero exit with zero parsed failures gives the generic failure",
			yaml: `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
`,
			tier:      TierAll,
			resp:      map[string]response{"cmd-lint": {stdout: "o", stderr: "e", code: 2}},
			parsers:   map[string]parse.Parser{"p": fakeParser{}},
			wantCalls: []string{"cmd-lint"},
			wantFails: []report.Failure{{Check: "lint", Rule: RuleExit, Message: "command exited 2", Excerpt: "o\ne"}},
			wantN:     1,
		},
		{
			name: "nonzero exit with a parser error gives the generic failure",
			yaml: `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
`,
			tier:      TierAll,
			resp:      map[string]response{"cmd-lint": {stderr: "e", code: 1}},
			parsers:   map[string]parse.Parser{"p": fakeParser{err: errors.New("bad json")}},
			wantCalls: []string{"cmd-lint"},
			wantFails: []report.Failure{{Check: "lint", Rule: RuleExit, Message: `command exited 1 (parser "p": bad json)`, Excerpt: "e"}},
			wantN:     1,
		},
		{
			name: "parser error on a zero exit is reported",
			yaml: `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
`,
			tier:      TierAll,
			resp:      map[string]response{"cmd-lint": {stdout: "garbage"}},
			parsers:   map[string]parse.Parser{"p": fakeParser{err: errors.New("bad json")}},
			wantCalls: []string{"cmd-lint"},
			wantFails: []report.Failure{{Check: "lint", Rule: RuleParser, Message: `parser "p" failed: bad json`, Excerpt: "garbage"}},
			wantN:     1,
		},
		{
			name: "no parser and nonzero exit gives the generic failure",
			yaml: `checks:
  - {name: t, cmd: cmd-t}
  - {name: ok, cmd: cmd-ok}
`,
			tier:      TierAll,
			resp:      map[string]response{"cmd-t": {stderr: "oops", code: 3}},
			wantCalls: []string{"cmd-t", "cmd-ok"},
			wantFails: []report.Failure{{Check: "t", Rule: RuleExit, Message: "command exited 3", Excerpt: "oops"}},
			wantN:     2,
		},
		{
			name: "cmd timeout becomes a failure",
			yaml: `checks:
  - {name: t, cmd: cmd-t, timeout: 2s}
`,
			tier:      TierAll,
			resp:      map[string]response{"cmd-t": {stdout: "partial", code: -1, err: fmt.Errorf("%w after 2s", ErrTimeout)}},
			wantCalls: []string{"cmd-t"},
			wantFails: []report.Failure{{Check: "t", Rule: RuleTimeout, Message: "command timed out after 2s", Excerpt: "partial"}},
			wantN:     1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeConfig(t, tt.yaml)
			ex := &fakeExec{resp: tt.resp}
			res, err := Run(context.Background(), Options{RepoRoot: root, Tier: tt.tier, Executor: ex, Parsers: lookupFrom(tt.parsers)})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if !reflect.DeepEqual(ex.calls, tt.wantCalls) {
				t.Errorf("calls = %q, want %q", ex.calls, tt.wantCalls)
			}
			got := res.Report.Failures
			if len(got) == 0 && len(tt.wantFails) == 0 {
				got = nil
			}
			if !reflect.DeepEqual(got, tt.wantFails) {
				t.Errorf("failures =\n%+v\nwant\n%+v", got, tt.wantFails)
			}
			if res.Report.OK() != (len(tt.wantFails) == 0) {
				t.Errorf("OK() = %v", res.Report.OK())
			}
			if res.Checks != tt.wantN {
				t.Errorf("Checks = %d, want %d", res.Checks, tt.wantN)
			}
		})
	}
}

func TestRunParserInput(t *testing.T) {
	root := writeConfig(t, "checks:\n  - {name: lint, cmd: cmd-lint, parser: p}\n")
	var got parse.Input
	ex := &fakeExec{resp: map[string]response{"cmd-lint": {stdout: "so", stderr: "se", code: 1}}}
	_, err := Run(context.Background(), Options{
		RepoRoot: root, Tier: TierAll, Executor: ex,
		Parsers: lookupFrom(map[string]parse.Parser{"p": fakeParser{got: &got}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := parse.Input{Check: "lint", RepoRoot: root, Stdout: []byte("so"), Stderr: []byte("se"), ExitCode: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parser input = %+v, want %+v", got, want)
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string // empty: no drydock.yaml
		tier      Tier
		resp      map[string]response
		wantIs    error
		wantMsg   string
		wantCalls int
	}{
		{
			// AC-3
			name: "unknown parser is a config error and nothing runs", tier: TierAll,
			yaml:    "checks:\n  - {name: fmt, fix: fix-fmt}\n  - {name: lint, cmd: cmd-lint, parser: nope}\n",
			wantIs:  config.ErrConfig,
			wantMsg: `check "lint": unknown parser "nope"`,
		},
		{
			// AC-3
			name: "invalid drydock.yaml is a config error", tier: TierAll,
			yaml:   "checks:\n  - {name: lint}\n",
			wantIs: config.ErrConfig,
		},
		{
			// AC-3
			name: "missing drydock.yaml is a config error", tier: TierAll,
			wantIs: config.ErrConfig,
		},
		{
			name: "exit 127 from cmd is a tool error", tier: TierAll,
			yaml:      "checks:\n  - {name: lint, cmd: golangci-lint run}\n",
			resp:      map[string]response{"golangci-lint run": {stderr: "sh: golangci-lint: not found\n", code: 127}},
			wantIs:    ErrTool,
			wantMsg:   `check "lint": cmd: command not found (exit 127): sh: golangci-lint: not found`,
			wantCalls: 1,
		},
		{
			name: "exit 127 from fix is a tool error", tier: TierAll,
			yaml:      "checks:\n  - {name: fmt, fix: gofumpt -w ., cmd: x}\n",
			resp:      map[string]response{"gofumpt -w .": {code: 127}},
			wantIs:    ErrTool,
			wantMsg:   `check "fmt": fix: command not found (exit 127)`,
			wantCalls: 1,
		},
		{
			name: "a command that cannot start is a tool error", tier: TierAll,
			yaml:      "checks:\n  - {name: lint, cmd: x}\n",
			resp:      map[string]response{"x": {code: -1, err: errors.New("fork failed")}},
			wantIs:    ErrTool,
			wantMsg:   `check "lint": cmd: fork failed`,
			wantCalls: 1,
		},
		{
			name: "invalid tier", tier: "slow",
			yaml:    "checks:\n  - {name: lint, cmd: x}\n",
			wantMsg: `invalid tier "slow"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.yaml != "" {
				root = writeConfig(t, tt.yaml)
			}
			ex := &fakeExec{resp: tt.resp}
			_, err := Run(context.Background(), Options{RepoRoot: root, Tier: tt.tier, Executor: ex, Parsers: lookupFrom(nil)})
			if err == nil {
				t.Fatal("Run: want error")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("error %q does not wrap %v", err, tt.wantIs)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantMsg)
			}
			if len(ex.calls) != tt.wantCalls {
				t.Errorf("calls = %q, want %d", ex.calls, tt.wantCalls)
			}
		})
	}
}

func TestRunCapsAndDuration(t *testing.T) {
	root := writeConfig(t, `checks:
  - {name: lint, cmd: cmd-lint, parser: p}
caps:
  per_check: 2
  total: 10
  excerpt_lines: 3
  excerpt_bytes: 1000
`)
	var fs []report.Failure
	for i := range 5 {
		fs = append(fs, report.Failure{File: "a.go", Line: i + 1, Message: "m", Excerpt: "1\n2\n3\n4"})
	}
	ex := &fakeExec{}
	now := time.Unix(100, 0)
	clock := func() time.Time { now = now.Add(1500 * time.Millisecond); return now }
	res, err := Run(context.Background(), Options{
		RepoRoot: root, Tier: TierAll, Executor: ex, Now: clock,
		Parsers: lookupFrom(map[string]parse.Parser{"p": fakeParser{failures: fs}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.Report.Failures); got != 2 {
		t.Errorf("failures = %d, want 2 (per_check cap)", got)
	}
	if got := res.Report.Truncated["lint"]; got != 3 {
		t.Errorf("truncated = %d, want 3", got)
	}
	if got, want := res.Report.Failures[0].Excerpt, "1\n2\n3\n"+report.TruncationMarker; got != want {
		t.Errorf("excerpt = %q, want %q (excerpt_lines cap)", got, want)
	}
	if res.Duration != 1500*time.Millisecond {
		t.Errorf("Duration = %s, want 1.5s", res.Duration)
	}
}

func TestRunGenericExcerptKeepsTail(t *testing.T) {
	root := writeConfig(t, "checks:\n  - {name: t, cmd: cmd-t}\ncaps:\n  excerpt_lines: 3\n")
	ex := &fakeExec{resp: map[string]response{"cmd-t": {stdout: "1\n2\n3\n4\n", stderr: "5\n", code: 1}}}
	res, err := Run(context.Background(), Options{RepoRoot: root, Tier: TierAll, Executor: ex, Parsers: lookupFrom(nil)})
	if err != nil {
		t.Fatal(err)
	}
	want := omittedMarker + "\n4\n5"
	if got := res.Report.Failures[0].Excerpt; got != want {
		t.Errorf("excerpt = %q, want %q", got, want)
	}
}

func TestRunTruncatedOutputMarksExcerpt(t *testing.T) {
	root := writeConfig(t, "checks:\n  - {name: t, cmd: cmd-t}\n")
	ex := &fakeExec{resp: map[string]response{"cmd-t": {stderr: "last words", code: 1, truncated: true}}}
	res, err := Run(context.Background(), Options{RepoRoot: root, Tier: TierAll, Executor: ex, Parsers: lookupFrom(nil)})
	if err != nil {
		t.Fatal(err)
	}
	want := omittedMarker + "\nlast words"
	if got := res.Report.Failures[0].Excerpt; got != want {
		t.Errorf("excerpt = %q, want %q", got, want)
	}
}

func TestTailText(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		lines   int
		bytes   int
		dropped bool
		want    string
	}{
		{name: "fits", in: "a\nb", lines: 2, bytes: 100, want: "a\nb"},
		{name: "no limits", in: "a\nb\nc", want: "a\nb\nc"},
		{name: "line cap keeps the end", in: "a\nb\nc\nd", lines: 3, want: omittedMarker + "\nc\nd"},
		{name: "byte cap keeps the end", in: strings.Repeat("x", 50) + "END", bytes: 40, want: omittedMarker + "\n" + "xxxxxxxxEND"},
		{name: "dropped output is marked even when it fits", in: "x\ny", lines: 5, dropped: true, want: omittedMarker + "\nx\ny"},
		{name: "dropped output leaves room for the marker line", in: "a\nb\nc", lines: 3, dropped: true, want: omittedMarker + "\nb\nc"},
		{name: "byte cap does not split runes", in: strings.Repeat("é", 20), bytes: len(omittedMarker) + 1 + 3, want: omittedMarker + "\né"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tailText(tt.in, tt.lines, tt.bytes, tt.dropped)
			if got != tt.want {
				t.Errorf("tailText = %q, want %q", got, tt.want)
			}
			if tt.bytes > 0 && len(got) > tt.bytes {
				t.Errorf("len = %d > %d", len(got), tt.bytes)
			}
		})
	}
}
