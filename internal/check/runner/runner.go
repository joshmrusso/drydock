// Package runner implements the `drydock check` flow (spec C1): load drydock.yaml, select the
// checks for a tier, run every fix command, then every check command, parse the output into
// failures and build the capped report.
package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
	"github.com/joshmrusso/drydock/internal/config"
)

// ErrTool is wrapped by errors for a check command that could not be found or started. Callers
// map it to exit code 2, like config.ErrConfig.
var ErrTool = errors.New("tool error")

// Tier selects which checks run.
type Tier string

// Tiers accepted by Run.
const (
	TierFast Tier = "fast" // only checks with tier fast
	TierAll  Tier = "all"  // every check
)

// Failure rules the runner itself reports.
const (
	RuleFix     = "fix"     // a fix command exited nonzero or timed out
	RuleExit    = "exit"    // a check command exited nonzero with no parsed failures
	RuleTimeout = "timeout" // a check command timed out
	RuleParser  = "parser"  // a parser could not understand a successful command's output
)

// ParserLookup finds a parser by name; parse.Lookup is the default.
type ParserLookup func(name string) (parse.Parser, bool)

// Options configure Run.
type Options struct {
	RepoRoot string       // directory holding drydock.yaml; commands run here
	Tier     Tier         // TierFast or TierAll
	Executor Executor     // default ShellExecutor
	Parsers  ParserLookup // default parse.Lookup
	Now      func() time.Time
}

// Result is the outcome of a run that completed. Report.OK() says whether every check passed.
type Result struct {
	Report   report.Report
	Checks   int // number of checks selected and run
	Duration time.Duration
}

// Run executes the checks for opts.Tier. It returns an error wrapping config.ErrConfig for a
// bad drydock.yaml (including an unknown parser name) and one wrapping ErrTool when a command
// cannot be found or started; failing checks are reported in Result, not as an error.
func Run(ctx context.Context, opts Options) (Result, error) {
	if opts.Executor == nil {
		opts.Executor = ShellExecutor{}
	}
	if opts.Parsers == nil {
		opts.Parsers = parse.Lookup
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tier != TierFast && opts.Tier != TierAll {
		return Result{}, fmt.Errorf("invalid tier %q: must be %q or %q", opts.Tier, TierFast, TierAll)
	}
	start := opts.Now()

	cfg, err := config.Load(opts.RepoRoot)
	if err != nil {
		return Result{}, err
	}
	checks := selectChecks(cfg.Checks, opts.Tier)
	parsers, err := resolveParsers(checks, opts.Parsers)
	if err != nil {
		return Result{}, err
	}
	caps := report.Caps(cfg.Caps)
	r := &run{ctx: ctx, root: opts.RepoRoot, exec: opts.Executor, caps: caps}

	for _, c := range checks {
		if c.Fix == "" {
			continue
		}
		if err := r.fix(c); err != nil {
			return Result{}, err
		}
	}
	for _, c := range checks {
		if c.Cmd == "" {
			continue
		}
		if err := r.check(c, parsers[c.Name]); err != nil {
			return Result{}, err
		}
	}

	return Result{
		Report:   report.Build(opts.RepoRoot, r.failures, caps),
		Checks:   len(checks),
		Duration: opts.Now().Sub(start),
	}, nil
}

// selectChecks keeps config order. TierAll includes every check, TierFast only fast ones.
func selectChecks(all []config.Check, tier Tier) []config.Check {
	var out []config.Check
	for _, c := range all {
		if tier == TierAll || c.Tier == config.TierFast {
			out = append(out, c)
		}
	}
	return out
}

// resolveParsers looks up every parser before anything runs, so a typo fails fast with exit 2.
func resolveParsers(checks []config.Check, lookup ParserLookup) (map[string]parse.Parser, error) {
	out := map[string]parse.Parser{}
	var errs []error
	for _, c := range checks {
		if c.Parser == "" || c.Cmd == "" {
			continue
		}
		p, ok := lookup(c.Parser)
		if !ok {
			errs = append(errs, fmt.Errorf("%w: check %q: unknown parser %q", config.ErrConfig, c.Name, c.Parser))
			continue
		}
		out[c.Name] = p
	}
	return out, errors.Join(errs...)
}

type run struct {
	ctx      context.Context
	root     string
	exec     Executor
	caps     report.Caps
	failures []report.Failure
}

func (r *run) add(f report.Failure) { r.failures = append(r.failures, f) }

func (r *run) fix(c config.Check) error {
	out, err := r.exec.Run(r.ctx, r.root, c.Fix, c.Timeout)
	code := out.ExitCode
	excerpt := r.tail(out)
	switch {
	case errors.Is(err, ErrTimeout):
		r.add(report.Failure{Check: c.Name, Rule: RuleFix, Message: fmt.Sprintf("fix command timed out after %s", c.Timeout), Excerpt: excerpt})
		return nil
	case err != nil:
		return toolError(c.Name, "fix", err)
	case notRunnable(code):
		return toolError(c.Name, "fix", notRunnableErr(code, out.Stderr))
	case code != 0:
		r.add(report.Failure{Check: c.Name, Rule: RuleFix, Message: fmt.Sprintf("fix command exited %d", code), Excerpt: excerpt})
	}
	return nil
}

func (r *run) check(c config.Check, p parse.Parser) error {
	out, err := r.exec.Run(r.ctx, r.root, c.Cmd, c.Timeout)
	stdout, stderr, code := out.Stdout, out.Stderr, out.ExitCode
	excerpt := r.tail(out)
	switch {
	case errors.Is(err, ErrTimeout):
		r.add(report.Failure{Check: c.Name, Rule: RuleTimeout, Message: fmt.Sprintf("command timed out after %s", c.Timeout), Excerpt: excerpt})
		return nil
	case err != nil:
		return toolError(c.Name, "cmd", err)
	case notRunnable(code):
		return toolError(c.Name, "cmd", notRunnableErr(code, stderr))
	}

	var parsed []report.Failure
	var perr error
	if p != nil {
		parsed, perr = p.Parse(parse.Input{Check: c.Name, RepoRoot: r.root, Stdout: stdout, Stderr: stderr, ExitCode: code})
	}
	for _, f := range parsed {
		f.Check = c.Name
		r.add(f)
	}
	// Never lose a failure: a nonzero exit always yields at least one failure.
	switch {
	case code != 0 && len(parsed) == 0:
		msg := fmt.Sprintf("command exited %d", code)
		if perr != nil {
			msg += fmt.Sprintf(" (parser %q: %v)", c.Parser, perr)
		}
		r.add(report.Failure{Check: c.Name, Rule: RuleExit, Message: msg, Excerpt: excerpt})
	case perr != nil:
		r.add(report.Failure{Check: c.Name, Rule: RuleParser, Message: fmt.Sprintf("parser %q failed: %v", c.Parser, perr), Excerpt: excerpt})
	}
	return nil
}

// notRunnable reports the shell's "command not found" (127) and "not executable" (126) codes.
func notRunnable(code int) bool { return code == 126 || code == 127 }

func notRunnableErr(code int, stderr []byte) error {
	what := "command not found"
	if code == 126 {
		what = "command not executable"
	}
	msg := fmt.Sprintf("%s (exit %d)", what, code)
	if s := lastLine(stderr); s != "" {
		msg += ": " + s
	}
	return errors.New(msg)
}

func toolError(check, which string, err error) error {
	return fmt.Errorf("%w: check %q: %s: %w", ErrTool, check, which, err)
}

func lastLine(b []byte) string {
	s := strings.TrimRight(string(b), "\n")
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// omittedMarker starts an excerpt whose beginning was cut by tail.
const omittedMarker = "… (earlier output omitted)"

// tail returns the end of stdout followed by stderr (so error messages, usually on stderr, come
// last and survive), limited to the excerpt caps. report.Build keeps the head of an excerpt, so
// the runner pre-cuts the tail itself: the end of a failing command's output is what matters.
// When the executor already dropped output, the excerpt starts with omittedMarker too.
func (r *run) tail(o Output) string {
	s := strings.TrimRight(string(o.Stdout), "\n")
	if e := strings.TrimRight(string(o.Stderr), "\n"); e != "" {
		if s != "" {
			s += "\n"
		}
		s += e
	}
	return tailText(s, r.caps.ExcerptLines, r.caps.ExcerptBytes, o.Truncated)
}

// tailText keeps the last lines of s so that the result, including a leading omittedMarker line
// when anything was cut (or dropped is set: s itself is already a tail), has at most maxLines
// lines and maxBytes bytes. Limits <= 0 mean none.
func tailText(s string, maxLines, maxBytes int, dropped bool) string {
	prefix := omittedMarker + "\n"
	cut := dropped
	if maxLines > 0 {
		lines := strings.Split(s, "\n")
		keep := maxLines
		if cut || len(lines) > maxLines {
			keep = maxLines - 1 // room for the marker line
		}
		if len(lines) > keep {
			s = strings.Join(lines[len(lines)-keep:], "\n")
			cut = true
		}
	}
	if maxBytes > 0 && (len(s) > maxBytes || (cut && len(s)+len(prefix) > maxBytes)) {
		budget := max(maxBytes-len(prefix), 0)
		if budget < len(s) {
			i := len(s) - budget
			for i < len(s) && !utf8.RuneStart(s[i]) {
				i++
			}
			s = s[i:]
		}
		cut = true
	}
	if !cut {
		return s
	}
	return prefix + s
}
