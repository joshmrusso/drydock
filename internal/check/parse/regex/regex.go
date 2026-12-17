// Package regex is the `regex` check parser (spec C1): a generic location parser for compilers and
// linters that print one problem per line. It scans stdout, then stderr, line by line and
// recognizes these formats (leading whitespace and ANSI colour codes are ignored):
//
//	path:line:col: message                  gcc, go vet, golangci-lint, ruff, eslint -f unix
//	path:line: message                      mypy, go test, pytest tracebacks
//	path(line,col): message                 tsc (--pretty false), MSBuild
//	path:line:col - error CODE: message     tsc (pretty output without colour)
//
// A severity such as `error:` or `warning:` may lead the line (`error: path:line: message`) or the
// message (`path:line:col: warning: message`); it becomes the failure's rule, lowercased. Without
// one the rule is "regex". tsc's code (TS2322) stays at the front of the message.
//
// Limitations: the path may not contain whitespace, colons (other than a Windows drive prefix),
// quotes or parentheses, so paths with spaces are not supported. A line whose path part has no `.`,
// `/` or `\` (`Error:12: ...`) or consists only of digits and dots (`127.0.0.1:8080: ...`) is
// skipped. Lines that match nothing are ignored: the runner reports a nonzero exit with no parsed
// failures as a generic failure carrying the output tail. Duplicates are left to report.Build.
//
// There is no per-check pattern yet: drydock.yaml has no field for one. A configurable pattern
// with named groups (file, line, col, rule, message) is a later addition.
package regex

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// RuleDefault is the rule of a failure whose line carries no severity.
const RuleDefault = "regex"

// maxLine is the longest line considered; longer lines (minified bundles, base64) are skipped.
const maxLine = 64 << 10

func init() { parse.Register("regex", Parser{}) }

// Parser implements parse.Parser for compiler- and linter-style location lines.
type Parser struct{}

const (
	sev  = `(?i:fatal error|error|warning|warn|note|info)`
	path = `((?:[A-Za-z]:[\\/])?[^\s:()"'<>]+)`
)

var (
	ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// Each pattern captures: leading severity, path, line, col, then format-specific groups.
	tscPrettyRE = regexp.MustCompile(`^\s*(?:(` + sev + `)\s*:\s+)?` + path + `:(\d+):(\d+)\s+-\s+(` + sev + `)\s+([A-Za-z]+\d+):\s*(\S.*)$`)
	parenRE     = regexp.MustCompile(`^\s*(?:(` + sev + `)\s*:\s+)?` + path + `\((\d+),(\d+)\)\s*:\s*(\S.*)$`)
	colonRE     = regexp.MustCompile(`^\s*(?:(` + sev + `)\s*:\s+)?` + path + `:(\d+)(?::(\d+))?:\s*(\S.*)$`)
	// msgSevRE splits a severity off the front of a message: "error: x", "warning[E1]: x",
	// "error TS2322: x" (the code is kept in the message).
	msgSevRE  = regexp.MustCompile(`^(` + sev + `)(?:\[[^\]]*\])?\s*:\s*(\S.*)$`)
	msgCodeRE = regexp.MustCompile(`^(` + sev + `)\s+([A-Za-z]+\d+\s*:\s*\S.*)$`)
	digitsDot = regexp.MustCompile(`^[\d.]+$`)
	bareColRE = regexp.MustCompile(`^\d+:$`)
)

// Parse implements parse.Parser. It never returns an error.
func (Parser) Parse(in parse.Input) ([]report.Failure, error) {
	var out []report.Failure
	for _, rest := range [][]byte{in.Stdout, in.Stderr} {
		for len(rest) > 0 {
			var line []byte
			line, rest, _ = bytes.Cut(rest, []byte("\n"))
			if len(line) > maxLine {
				continue
			}
			if f, ok := ParseLine(string(line)); ok {
				out = append(out, f)
			}
		}
	}
	return out, nil
}

// ParseLine parses one output line. ok is false when the line is not a location line.
func ParseLine(line string) (f report.Failure, ok bool) {
	line = strings.TrimRight(ansiRE.ReplaceAllString(line, ""), " \t\r")
	if m := tscPrettyRE.FindStringSubmatch(line); m != nil {
		// m: 1 leading sev, 2 path, 3 line, 4 col, 5 sev, 6 code, 7 message
		return build(m[2], m[3], m[4], m[5], m[6]+": "+m[7])
	}
	if m := parenRE.FindStringSubmatch(line); m != nil {
		return build(m[2], m[3], m[4], m[1], m[5])
	}
	if m := colonRE.FindStringSubmatch(line); m != nil {
		if m[4] == "" && bareColRE.MatchString(m[5]) {
			return report.Failure{}, false // "path:line:col:" with an empty message
		}
		return build(m[2], m[3], m[4], m[1], m[5])
	}
	return report.Failure{}, false
}

func build(file, line, col, severity, msg string) (report.Failure, bool) {
	if !strings.ContainsAny(file, "./\\") || digitsDot.MatchString(file) {
		return report.Failure{}, false
	}
	n, err := strconv.Atoi(line)
	if err != nil {
		return report.Failure{}, false
	}
	c, _ := strconv.Atoi(col)
	if severity == "" {
		if m := msgSevRE.FindStringSubmatch(msg); m != nil {
			severity, msg = m[1], m[2]
		} else if m := msgCodeRE.FindStringSubmatch(msg); m != nil {
			severity, msg = m[1], m[2]
		}
	}
	rule := RuleDefault
	if severity != "" {
		rule = strings.ToLower(severity)
	}
	return report.Failure{File: file, Line: n, Col: c, Rule: rule, Message: strings.TrimSpace(msg)}, true
}
