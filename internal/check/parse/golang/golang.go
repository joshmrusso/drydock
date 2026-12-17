// Package golang holds the `drydock check` parsers for the Go toolchain (spec C1):
//
//   - "go-test-json" for `go test -json -fullpath ./...` (stdout; stderr is used for build output)
//   - "golangci-lint-json" for `golangci-lint run --output.json.path=stdout --show-stats=false ./...`
//   - "go-vet" for `go vet ./...` (stderr)
//
// Import it for its side effect of registering the parsers.
package golang

//go:generate go run gen_testdata.go

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
)

// Registered parser names.
const (
	GoTestJSON       = "go-test-json"
	GolangciLintJSON = "golangci-lint-json"
	GoVet            = "go-vet"
)

func init() {
	parse.Register(GoTestJSON, goTestParser{})
	parse.Register(GolangciLintJSON, golangciParser{})
	parse.Register(GoVet, vetParser{})
}

// goLoc matches a Go source location "file.go:LINE" with an optional ":COL". The file may be
// absolute, relative or a bare basename, and may start with a Windows drive letter.
var goLoc = regexp.MustCompile(`((?:[A-Za-z]:)?[^\s:]*\.go):(\d+)(?::(\d+))?`)

// diagLine matches a diagnostic line "file.go:LINE[:COL]: message", possibly indented (as
// t.Errorf output is).
var diagLine = regexp.MustCompile(`^\s*((?:[A-Za-z]:)?[^\s:]*\.go):(\d+)(?::(\d+))?: ?(.*)$`)

type location struct {
	file      string
	line, col int
}

func (l location) ok() bool { return l.file != "" }

func toLoc(m []string) location {
	line, _ := strconv.Atoi(m[2])
	col := 0
	if m[3] != "" {
		col, _ = strconv.Atoi(m[3])
	}
	return location{file: m[1], line: line, col: col}
}

// splitLines splits b into lines without their line endings. A final empty line is dropped.
func splitLines(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		return nil
	}
	out := strings.Split(s, "\n")
	for i, l := range out {
		out[i] = strings.TrimSuffix(l, "\r")
	}
	return out
}
