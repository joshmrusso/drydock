package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Severity says whether a failing check makes doctor fail.
type Severity int

const (
	// Required checks make doctor exit 1 when they fail.
	Required Severity = iota
	// Optional checks only warn; doctor still exits 0 when they fail.
	Optional
)

func (s Severity) String() string {
	if s == Optional {
		return "optional"
	}
	return "required"
}

// MarshalText makes Severity a readable string in JSON.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Status is the outcome of one check.
type Status string

// Check outcomes.
const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
	StatusSkip Status = "skip"
)

// Result is what a check reports: a one-line detail and, when not ok, a fix hint.
type Result struct {
	Status Status `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Check is one doctor check.
type Check struct {
	Name     string
	Severity Severity
	Run      func(ctx context.Context, env Env) Result
}

// CheckResult is a Result tagged with the check that produced it.
type CheckResult struct {
	Name     string   `json:"name"`
	Severity Severity `json:"severity"`
	Result
}

// Report is the outcome of a doctor run.
type Report struct {
	Results  []CheckResult `json:"results"`
	ExitCode int           `json:"exit_code"`
}

func ok(detail string) Result         { return Result{Status: StatusOK, Detail: detail} }
func skip(detail string) Result       { return Result{Status: StatusSkip, Detail: detail} }
func fail(detail, fix string) Result  { return Result{Status: StatusFail, Detail: detail, Fix: fix} }
func warnf(detail, fix string) Result { return Result{Status: StatusWarn, Detail: detail, Fix: fix} }

// Run runs every check in Checks, in order.
func Run(ctx context.Context, env Env) Report {
	return RunChecks(ctx, env, Checks())
}

// RunChecks runs the given checks in order and computes the exit code.
func RunChecks(ctx context.Context, env Env, checks []Check) Report {
	env = env.withDefaults()
	r := Report{Results: make([]CheckResult, 0, len(checks))}
	for _, c := range checks {
		res := c.Run(ctx, env)
		r.Results = append(r.Results, CheckResult{Name: c.Name, Severity: c.Severity, Result: res})
	}
	r.ExitCode = ExitCode(r.Results)
	return r
}

// ExitCode is 0 unless a required check failed, then 1. Warnings, skips and optional failures
// don't change it.
func ExitCode(results []CheckResult) int {
	for _, r := range results {
		if r.Severity == Required && r.Status == StatusFail {
			return 1
		}
	}
	return 0
}

// WriteText writes one aligned line per check, then a summary line.
func WriteText(w io.Writer, r Report) error {
	width := 0
	for _, c := range r.Results {
		width = max(width, len(c.Name))
	}
	var b strings.Builder
	counts := map[Status]int{}
	requiredFails := 0
	for _, c := range r.Results {
		counts[c.Status]++
		if c.Status == StatusFail && c.Severity == Required {
			requiredFails++
		}
		label := string(c.Status)
		if c.Status == StatusFail || c.Status == StatusWarn {
			label = strings.ToUpper(label)
		}
		line := fmt.Sprintf("%-4s %-*s  %s", label, width, c.Name, oneLine(c.Detail))
		if c.Severity == Optional {
			line += " [optional]"
		}
		if c.Fix != "" && c.Status != StatusOK {
			line += " (fix: " + oneLine(c.Fix) + ")"
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	verdict := "ok: all required checks passed"
	if requiredFails > 0 {
		verdict = fmt.Sprintf("FAIL: %d required %s failed", requiredFails, pluralize(requiredFails, "check"))
	}
	fmt.Fprintf(&b, "%s (%d ok, %d warn, %d fail, %d skip)\n", verdict,
		counts[StatusOK], counts[StatusWarn], counts[StatusFail], counts[StatusSkip])
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("encode doctor report: %w", err)
	}
	return nil
}

// oneLine collapses whitespace so a detail never breaks the one-line-per-check layout.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func pluralize(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
