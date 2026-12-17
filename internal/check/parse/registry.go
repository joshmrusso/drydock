// Package parse holds the parser registry for `drydock check` (spec C1). A parser turns one
// check command's captured output into normalized report.Failures. Parser implementations live in
// subpackages and register themselves by name from init; drydock.yaml refers to them by that name.
package parse

import (
	"fmt"
	"sync"

	"github.com/joshmrusso/drydock/internal/check/report"
)

// Input is everything a parser gets about one finished check command.
type Input struct {
	Check    string // name of the check, from drydock.yaml
	RepoRoot string // absolute repo root the command ran in, for making paths relative
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Parser converts a check command's output into failures.
//
// Parse must be pure: no process execution, filesystem or network access. It returns the
// failures it found (possibly none). An error means the output could not be understood; the
// runner then reports a generic failure so that nothing is lost. The runner sets Check on every
// returned failure to Input.Check.
type Parser interface {
	Parse(in Input) ([]report.Failure, error)
}

var (
	mu      sync.RWMutex
	parsers = map[string]Parser{}
)

// Register adds p under name. It is meant to be called from init and panics on an empty name, a
// nil parser or a duplicate name.
func Register(name string, p Parser) {
	if name == "" || p == nil {
		panic(fmt.Sprintf("parse: invalid registration of parser %q", name))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := parsers[name]; dup {
		panic(fmt.Sprintf("parse: parser %q registered twice", name))
	}
	parsers[name] = p
}

// Lookup returns the parser registered under name.
func Lookup(name string) (Parser, bool) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := parsers[name]
	return p, ok
}
