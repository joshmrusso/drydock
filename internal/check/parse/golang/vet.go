package golang

import (
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// RuleVet is the rule of a go vet diagnostic. A message that starts with a known analyzer name
// ("printf: ...") gets the rule "vet/<analyzer>" instead.
const RuleVet = "vet"

// vetAnalyzers are the analyzers that `go vet` runs, for recognizing an analyzer prefix.
var vetAnalyzers = map[string]bool{
	"appends": true, "asmdecl": true, "assign": true, "atomic": true, "bools": true,
	"buildtag": true, "cgocall": true, "composites": true, "copylocks": true, "defers": true,
	"directive": true, "errorsas": true, "framepointer": true, "hostport": true,
	"httpresponse": true, "ifaceassert": true, "loopclosure": true, "lostcancel": true,
	"nilfunc": true, "printf": true, "shift": true, "sigchanyzer": true, "slog": true,
	"stdmethods": true, "stdversion": true, "stringintconv": true, "structtag": true,
	"testinggoroutine": true, "tests": true, "timeformat": true, "unmarshal": true,
	"unreachable": true, "unsafeptr": true, "unusedresult": true, "waitgroup": true,
}

// vetParser parses the text output of `go vet ./...` (stderr): "file.go:L:C: message" lines,
// "vet: file.go:L:C: message" for type errors, "# package" headers (skipped) and indented
// continuation lines, which join the previous diagnostic's excerpt.
type vetParser struct{}

// Parse implements parse.Parser.
func (vetParser) Parse(in parse.Input) ([]report.Failure, error) {
	var out []report.Failure
	var lines []string
	lines = append(lines, splitLines(in.Stderr)...)
	lines = append(lines, splitLines(in.Stdout)...)
	last := -1
	for _, l := range lines {
		if strings.HasPrefix(l, "#") {
			last = -1
			continue
		}
		if m := diagLine.FindStringSubmatch(strings.TrimPrefix(l, "vet: ")); m != nil && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			loc := toLoc(m)
			f := report.Failure{File: loc.file, Line: loc.line, Col: loc.col, Rule: RuleVet, Message: strings.TrimSpace(m[4]), Excerpt: l}
			if name, msg, ok := strings.Cut(f.Message, ": "); ok && vetAnalyzers[name] {
				f.Rule += "/" + name
				f.Message = msg
			}
			out = append(out, f)
			last = len(out) - 1
			continue
		}
		if last >= 0 && (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) {
			out[last].Excerpt += "\n" + l
			continue
		}
		last = -1
	}
	return out, nil
}
