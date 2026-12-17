// Package junit is the `junit` check parser (spec C1). It reads a JUnit XML report from the
// check command's stdout and turns every failed or errored <testcase> into a report.Failure.
//
// Checks must print the JUnit document to stdout; the parser never reads files. A typical
// drydock.yaml entry writes the report to a file, prints it and keeps the test exit code:
//
//	cmd: "pytest -q --junitxml=.junit.xml; rc=$?; cat .junit.xml; exit $rc"
//
// Other text may surround the document: parsing starts at the first `<?xml`, `<testsuites` or
// `<testsuite` on stdout and stops at the end of the root element. At most 16 MiB from that point
// are considered. Both a <testsuites> and a bare <testsuite> root are accepted, and suites may
// nest.
//
// Mapping: a <failure> becomes rule "test" and an <error> becomes rule "error". The message is
// "classname.name: " followed by the first line of the element's message attribute (or of its
// text when the attribute is empty), and the excerpt is the element's text, usually a stack
// trace. File and line come from the testcase's file/line attributes when present (pytest,
// vitest and playwright set some of them), otherwise from the first `path:line[:col]` in the
// text that names a source file outside node_modules or site-packages. Skipped tests are ignored.
//
// Output with no JUnit document, a malformed document or an oversized one is an error; the runner
// then reports a generic failure carrying the output tail, so nothing is lost. The decoder is
// strict and resolves no external entities or DTDs.
package junit

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// MaxBytes is the most stdout the parser considers, counted from the start of the document.
const MaxBytes = 16 << 20

// Rules set on the returned failures.
const (
	RuleTest  = "test"  // a <failure>: an assertion failed
	RuleError = "error" // an <error>: the test crashed or could not run
)

func init() { parse.Register("junit", Parser{}) }

// Parser implements parse.Parser for JUnit XML on stdout.
type Parser struct{}

type suite struct {
	Suites []suite    `xml:"testsuite"`
	Cases  []testcase `xml:"testcase"`
}

type testcase struct {
	Classname string   `xml:"classname,attr"`
	Name      string   `xml:"name,attr"`
	File      string   `xml:"file,attr"`
	Line      string   `xml:"line,attr"`
	Failures  []result `xml:"failure"`
	Errors    []result `xml:"error"`
}

type result struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Text    string `xml:",chardata"`
}

var errNoDocument = errors.New("no JUnit XML found on stdout (the check must print the report)")

// Parse implements parse.Parser.
func (Parser) Parse(in parse.Input) ([]report.Failure, error) {
	doc, oversized, err := extract(in.Stdout)
	if err != nil {
		return nil, err
	}
	root, err := decode(doc)
	if err != nil {
		if oversized {
			return nil, fmt.Errorf("junit: document larger than %d bytes: %w", MaxBytes, err)
		}
		return nil, fmt.Errorf("junit: %w", err)
	}
	var out []report.Failure
	collect(root, &out)
	return out, nil
}

// extract returns stdout from the first JUnit document marker on, capped at MaxBytes.
func extract(stdout []byte) (doc []byte, oversized bool, err error) {
	start := -1
	for _, marker := range []string{"<?xml", "<testsuite"} { // "<testsuite" also finds "<testsuites"
		if i := bytes.Index(stdout, []byte(marker)); i >= 0 && (start < 0 || i < start) {
			start = i
		}
	}
	if start < 0 {
		return nil, false, errNoDocument
	}
	doc = stdout[start:]
	if len(doc) > MaxBytes {
		return doc[:MaxBytes], true, nil
	}
	return doc, false, nil
}

// decode parses the root element, which must be <testsuites> or <testsuite>. Text after the root
// element is ignored.
func decode(doc []byte) (suite, error) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.Strict = true
	for {
		tok, err := d.Token()
		if err != nil {
			return suite{}, fmt.Errorf("reading XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var s suite
			switch t.Name.Local {
			case "testsuites", "testsuite":
			default:
				return suite{}, fmt.Errorf("unexpected root element <%s>, want <testsuites> or <testsuite>", t.Name.Local)
			}
			if err := d.DecodeElement(&s, &t); err != nil {
				return suite{}, fmt.Errorf("decoding <%s>: %w", t.Name.Local, err)
			}
			// A <testsuites> root holds suites; a bare <testsuite> root holds testcases (and
			// perhaps nested suites) directly. The same shape decodes both.
			return s, nil
		case xml.Directive:
			return suite{}, errors.New("DTDs and other directives are not supported")
		}
	}
}

func collect(s suite, out *[]report.Failure) {
	for _, tc := range s.Cases {
		for _, r := range tc.Failures {
			*out = append(*out, failure(tc, r, RuleTest))
		}
		for _, r := range tc.Errors {
			*out = append(*out, failure(tc, r, RuleError))
		}
	}
	for _, sub := range s.Suites {
		collect(sub, out)
	}
}

func failure(tc testcase, r result, rule string) report.Failure {
	text := trimText(r.Text)
	f := report.Failure{Rule: rule, Message: message(tc, r, text), Excerpt: text}

	f.File = strings.TrimSpace(tc.File)
	if n, err := strconv.Atoi(strings.TrimSpace(tc.Line)); err == nil && n > 0 {
		f.Line = n
	}
	if f.File != "" && f.Line > 0 {
		return f
	}
	// Fill in what the attributes left out from the stack text. With a file attribute, only a
	// location in that same file is used.
	for _, loc := range locations(text) {
		if f.File != "" && !sameFile(f.File, loc.file) {
			continue
		}
		if f.File == "" {
			f.File = loc.file
		}
		if f.Line == 0 {
			f.Line, f.Col = loc.line, loc.col
		}
		break
	}
	return f
}

func message(tc testcase, r result, text string) string {
	var id string
	switch {
	case tc.Classname != "" && tc.Name != "":
		id = tc.Classname + "." + tc.Name
	case tc.Name != "":
		id = tc.Name
	default:
		id = tc.Classname
	}
	msg := firstLine(r.Message)
	if msg == "" {
		msg = firstLine(text)
	}
	if msg == "" {
		msg = strings.TrimSpace(r.Type)
	}
	switch {
	case id == "":
		return msg
	case msg == "":
		return id
	}
	return id + ": " + msg
}

// trimText drops leading blank lines and trailing whitespace, keeping the first line's indent.
func trimText(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	for {
		line, rest, ok := strings.Cut(s, "\n")
		if !ok || strings.TrimSpace(line) != "" {
			return s
		}
		s = rest
	}
}

// firstLine returns the first non-blank line of s, trimmed.
func firstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// locRE finds path:line[:col] where path ends in a common source file extension. The path may
// not contain spaces, colons, quotes or parentheses, so `at fn (/x/y.js:1:2)` and
// `file:///x/y.js:1:2` both yield the path part.
var locRE = regexp.MustCompile(`([\w.@+\-/\\]+\.(?:go|py|pyi|js|jsx|mjs|cjs|ts|tsx|mts|cts|vue|svelte|java|kt|kts|scala|groovy|rb|rs|c|cc|cpp|cxx|h|hh|hpp|cs|fs|php|swift|m|mm|dart|ex|exs|erl|lua|pl|sh|zig)):(\d+)(?::(\d+))?\b`)

type location struct {
	file      string
	line, col int
}

func locations(text string) []location {
	var out []location
	for _, m := range locRE.FindAllStringSubmatch(text, -1) {
		file := m[1]
		if strings.Contains(file, "node_modules/") || strings.Contains(file, "site-packages/") || strings.Contains(file, "dist-packages/") {
			continue
		}
		file = strings.TrimPrefix(file, "//") // from file:///abs/path
		line, err := strconv.Atoi(m[2])
		if err != nil || line <= 0 {
			continue
		}
		col, _ := strconv.Atoi(m[3])
		out = append(out, location{file: file, line: line, col: col})
	}
	return out
}

// sameFile reports whether a and b name the same file, allowing one to be a suffix path of the
// other (an absolute stack path against a relative attribute, say).
func sameFile(a, b string) bool {
	a, b = strings.ReplaceAll(a, `\`, "/"), strings.ReplaceAll(b, `\`, "/")
	return a == b || strings.HasSuffix(a, "/"+b) || strings.HasSuffix(b, "/"+a)
}
