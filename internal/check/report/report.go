// Package report normalizes check failures and renders the condensed report that agents read
// (spec C1): relative paths, truncated excerpts, deduplication, caps per check and in total, and
// writers for report.json and report.md.
package report

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// SchemaVersion is the value of the "version" field in report.json.
const SchemaVersion = 1

// TruncationMarker is appended as its own line to an excerpt that was shortened.
const TruncationMarker = "… (truncated)"

// Failure is one normalized failure reported by a check.
type Failure struct {
	Check   string `json:"check"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Col     int    `json:"col,omitempty"`
	Rule    string `json:"rule,omitempty"`
	Message string `json:"message"`
	Excerpt string `json:"excerpt,omitempty"`
}

// Caps limits the size of a report. A value of zero or less means "no limit".
type Caps struct {
	PerCheck     int
	Total        int
	ExcerptLines int
	ExcerptBytes int
}

// DefaultCaps returns the spec C1 defaults: 20 per check, 50 in total, excerpts of at most
// 20 lines and 2 KiB.
func DefaultCaps() Caps {
	return Caps{PerCheck: 20, Total: 50, ExcerptLines: 20, ExcerptBytes: 2048}
}

// CheckSummary gives the scale of one check's failures.
type CheckSummary struct {
	Name     string `json:"name"`
	Failures int    `json:"failures"` // shown in the report, after caps
	Total    int    `json:"total"`    // after dedupe, before caps
}

// Report is the condensed, capped failure report.
type Report struct {
	Version   int            `json:"version"`
	Checks    []CheckSummary `json:"checks"`
	Failures  []Failure      `json:"failures"`
	Truncated map[string]int `json:"truncated,omitempty"`
}

// OK reports whether the report contains no failures at all (before caps).
func (r Report) OK() bool {
	for _, c := range r.Checks {
		if c.Total > 0 {
			return false
		}
	}
	return len(r.Failures) == 0
}

type dedupeKey struct {
	check, file string
	line        int
	rule, msg   string
}

// Build normalizes failures into a Report. It is pure: the input slice is not modified.
//
// Steps: make paths relative to repoRoot, truncate excerpts, dedupe on
// (check, file, line, rule, message) keeping the first occurrence, cap per check (input order kept
// within a check), then cap in total (check groups in order of first appearance). Everything
// dropped by a cap is counted in Truncated.
func Build(repoRoot string, failures []Failure, caps Caps) Report {
	var order []string
	groups := map[string][]Failure{}
	seen := map[dedupeKey]bool{}
	for _, f := range failures {
		f.File = relPath(repoRoot, f.File)
		f.Excerpt = truncateExcerpt(f.Excerpt, caps.ExcerptLines, caps.ExcerptBytes)
		k := dedupeKey{f.Check, f.File, f.Line, f.Rule, f.Message}
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := groups[f.Check]; !ok {
			order = append(order, f.Check)
		}
		groups[f.Check] = append(groups[f.Check], f)
	}

	r := Report{Version: SchemaVersion, Checks: []CheckSummary{}, Failures: []Failure{}}
	remaining := caps.Total
	for _, name := range order {
		g := groups[name]
		keep := len(g)
		if caps.PerCheck > 0 && keep > caps.PerCheck {
			keep = caps.PerCheck
		}
		if caps.Total > 0 && keep > remaining {
			keep = remaining
		}
		remaining -= keep
		r.Failures = append(r.Failures, g[:keep]...)
		r.Checks = append(r.Checks, CheckSummary{Name: name, Failures: keep, Total: len(g)})
		if dropped := len(g) - keep; dropped > 0 {
			if r.Truncated == nil {
				r.Truncated = map[string]int{}
			}
			r.Truncated[name] = dropped
		}
	}
	return r
}

// relPath makes an absolute path under root relative to it, with forward slashes. Other paths are
// cleaned and otherwise kept as they are.
func relPath(root, file string) string {
	if file == "" {
		return ""
	}
	if root != "" && filepath.IsAbs(file) && filepath.IsAbs(root) {
		rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(file))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Clean(file))
}

// truncateExcerpt limits an excerpt to maxLines lines and then maxBytes bytes (marker included,
// when maxBytes leaves room for it), never splitting a UTF-8 rune. Trailing newlines are dropped.
// A shortened excerpt ends with a TruncationMarker line.
func truncateExcerpt(s string, maxLines, maxBytes int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	cut := false
	if maxLines > 0 {
		lines := strings.SplitN(s, "\n", maxLines+1)
		if len(lines) > maxLines {
			s = strings.Join(lines[:maxLines], "\n")
			cut = true
		}
	}
	suffix := "\n" + TruncationMarker
	if maxBytes > 0 && (len(s) > maxBytes || (cut && len(s)+len(suffix) > maxBytes)) {
		budget := max(maxBytes-len(suffix), 0)
		if budget < len(s) {
			for budget > 0 && !utf8.RuneStart(s[budget]) {
				budget--
			}
			s = strings.TrimRight(s[:budget], "\n")
		}
		cut = true
	}
	if !cut {
		return s
	}
	if s == "" {
		return TruncationMarker
	}
	return s + suffix
}
