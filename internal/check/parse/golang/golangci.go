package golang

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// RuleGolangciLint is the rule of a failure for golangci-lint's own error (Report.Error), such as
// a package that could not be loaded.
const RuleGolangciLint = "golangci-lint"

// lintOutput is the part of golangci-lint v2's JSON output (printers.JSONResult) we use.
type lintOutput struct {
	Issues *[]lintIssue
	Report *struct {
		Error string
	}
}

type lintIssue struct {
	FromLinter  string
	Text        string
	SourceLines []string
	Pos         struct {
		Filename     string
		Line, Column int
	}
}

// golangciParser parses `golangci-lint run --output.json.path=stdout --show-stats=false`.
type golangciParser struct{}

// Parse implements parse.Parser. Lines that are not the JSON document (a preamble, the "N
// issues" stats that follow it unless --show-stats=false, log lines) are ignored.
func (golangciParser) Parse(in parse.Input) ([]report.Failure, error) {
	if len(bytes.TrimSpace(in.Stdout)) == 0 {
		return nil, nil
	}
	res, ok := findLintJSON(in.Stdout)
	if !ok {
		return nil, errors.New("no golangci-lint JSON result found in stdout")
	}
	var out []report.Failure
	for _, is := range *res.Issues {
		out = append(out, lintFailure(is))
	}
	if res.Report != nil && res.Report.Error != "" {
		out = append(out, report.Failure{Rule: RuleGolangciLint, Message: res.Report.Error})
	}
	return out, nil
}

// findLintJSON decodes the first JSON object with an "Issues" field that starts a line.
func findLintJSON(b []byte) (lintOutput, bool) {
	for off := 0; off < len(b); {
		rest := b[off:]
		if rest[0] == '{' {
			var res lintOutput
			if err := json.NewDecoder(bytes.NewReader(rest)).Decode(&res); err == nil && res.Issues != nil {
				return res, true
			}
		}
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		off += i + 1
	}
	return lintOutput{}, false
}

// lintCode matches a rule code at the start of an issue's text: "ST1023: ...", "G104: ...",
// or an analyzer or rule name for the linters that prefix one ("printf: ..." from govet,
// "exported: ..." from revive).
var (
	lintCode     = regexp.MustCompile(`^([A-Z]+[0-9]+): `)
	lintSubRule  = regexp.MustCompile(`^([a-z][a-z0-9-]*): `)
	subRuleLints = map[string]bool{"govet": true, "revive": true, "gocritic": true}
)

func lintFailure(is lintIssue) report.Failure {
	f := report.Failure{
		File:    is.Pos.Filename,
		Line:    is.Pos.Line,
		Col:     is.Pos.Column,
		Rule:    is.FromLinter,
		Message: is.Text,
		Excerpt: strings.Join(is.SourceLines, "\n"),
	}
	if m := lintCode.FindStringSubmatch(is.Text); m != nil {
		f.Rule += "/" + m[1]
	} else if m := lintSubRule.FindStringSubmatch(is.Text); m != nil && subRuleLints[is.FromLinter] {
		f.Rule += "/" + m[1]
	}
	if is.FromLinter == "typecheck" {
		typecheck(&f, is.Text)
	}
	return f
}

// typecheck improves a typecheck issue whose text is compiler output (": # pkg\nfile.go:3:23:
// msg"), reported at line 1 of some file: the first diagnostic line gives the real position
// and message, and the full text becomes the excerpt.
func typecheck(f *report.Failure, text string) {
	for _, l := range strings.Split(text, "\n") {
		m := diagLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		loc := toLoc(m)
		f.File, f.Line, f.Col = loc.file, loc.line, loc.col
		f.Message = strings.TrimSpace(m[4])
		f.Excerpt = strings.TrimSpace(strings.TrimPrefix(text, ":"))
		return
	}
	f.Message = strings.TrimSpace(strings.TrimPrefix(text, ":"))
}
