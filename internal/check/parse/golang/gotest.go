package golang

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/check/report"
)

// Rules reported by the go-test-json parser.
const (
	RuleTest  = "test"  // a failing test, or a package that failed outside any test (panic in init, TestMain)
	RuleBuild = "build" // a package (or its test binary) that failed to build
)

// testEvent is one line of `go test -json` (cmd/test2json) output, including the build events
// that `go test -json` emits since Go 1.24.
type testEvent struct {
	Action      string
	Package     string
	Test        string
	Output      string
	OutputType  string
	ImportPath  string // build-output, build-fail
	FailedBuild string // package-level fail caused by a build failure
}

type testKey struct{ pkg, test string } // test == "" for package-level output and failures

type outLine struct{ text, typ string }

// goTestParser parses `go test -json [-fullpath] ./...`.
type goTestParser struct{}

// Parse implements parse.Parser.
func (goTestParser) Parse(in parse.Input) ([]report.Failure, error) {
	s := &testState{
		seenPkg: map[string]bool{},
		out:     map[testKey][]outLine{},
		failed:  map[testKey]bool{},
		fbuild:  map[string]string{},
		build:   map[string][]string{},
	}
	stdout := splitLines(in.Stdout)
	for _, l := range stdout {
		s.line(l)
	}
	s.group = "" // stderr is a separate stream; don't continue a stdout build group
	for _, l := range splitLines(in.Stderr) {
		s.text(l)
	}
	if !s.sawEvent {
		if strings.TrimSpace(string(in.Stdout)) != "" {
			return nil, errors.New("no go test -json events found in stdout")
		}
		return nil, nil
	}
	return s.failures(in.RepoRoot), nil
}

type testState struct {
	sawEvent bool
	pkgs     []string // packages in order of first appearance
	seenPkg  map[string]bool
	out      map[testKey][]outLine
	fails    []testKey // fail events in order (tests and packages)
	failed   map[testKey]bool
	fbuild   map[string]string   // package -> FailedBuild of its fail event
	build    map[string][]string // build output by "# header" / ImportPath, without line endings
	order    []string            // build keys in order of first appearance
	group    string              // current text build group
	nonJSON  []string            // every non-JSON line
}

func (s *testState) line(l string) {
	if strings.HasPrefix(l, "{") {
		var ev testEvent
		if err := json.Unmarshal([]byte(l), &ev); err == nil && ev.Action != "" {
			s.event(ev)
			return
		}
	}
	s.text(l)
}

// text records a non-JSON line: build output printed as text (before Go 1.24, or with
// GODEBUG=gotestjsonbuildtext=1), grouped under its "# import/path" header.
func (s *testState) text(l string) {
	s.nonJSON = append(s.nonJSON, l)
	if h, ok := strings.CutPrefix(l, "# "); ok {
		s.group = h
	}
	if s.group != "" {
		s.addBuild(s.group, l)
	}
}

func (s *testState) addBuild(key, l string) {
	if _, ok := s.build[key]; !ok {
		s.order = append(s.order, key)
	}
	s.build[key] = append(s.build[key], l)
}

func (s *testState) event(ev testEvent) {
	s.sawEvent = true
	if ev.Package != "" && !s.seenPkg[ev.Package] {
		s.seenPkg[ev.Package] = true
		s.pkgs = append(s.pkgs, ev.Package)
	}
	switch ev.Action {
	case "build-output":
		for _, l := range splitLines([]byte(ev.Output)) {
			s.addBuild(ev.ImportPath, l)
		}
	case "output":
		k := testKey{ev.Package, ev.Test}
		for _, l := range splitLines([]byte(ev.Output)) {
			s.out[k] = append(s.out[k], outLine{text: l, typ: ev.OutputType})
		}
	case "fail":
		k := testKey{ev.Package, ev.Test}
		if !s.failed[k] {
			s.failed[k] = true
			s.fails = append(s.fails, k)
		}
		if ev.Test == "" {
			s.fbuild[ev.Package] = ev.FailedBuild
		}
	}
}

func (s *testState) failures(root string) []report.Failure {
	pkgHasFailedTest := map[string]bool{}
	for _, k := range s.fails {
		if k.test != "" {
			pkgHasFailedTest[k.pkg] = true
		}
	}
	mod := guessModules(s.pkgs)
	var out []report.Failure
	seen := map[report.Failure]bool{}
	var orphans []report.Failure
	add := func(f report.Failure) {
		if !seen[f] { // packages that fail on the same broken dependency
			seen[f] = true
			out = append(out, f)
		}
	}
	for _, k := range s.fails {
		switch {
		case k.test == "" && pkgHasFailedTest[k.pkg]:
			continue // its tests are reported
		case k.test == "":
			if f, ok := s.packageFailure(k.pkg, root, mod); ok {
				add(f)
			} else {
				orphans = append(orphans, f)
			}
		case s.hasFailedSubtest(k) && !s.hasOwnError(k):
			continue // report the deepest failing subtests instead
		default:
			add(s.testFailure(k, root, mod))
		}
	}
	if !slices.ContainsFunc(out, func(f report.Failure) bool { return f.Rule == RuleBuild }) {
		for _, f := range orphans {
			add(f)
		}
	}
	return out
}

func (s *testState) hasFailedSubtest(k testKey) bool {
	for _, o := range s.fails {
		if o.pkg == k.pkg && strings.HasPrefix(o.test, k.test+"/") {
			return true
		}
	}
	return false
}

// hasOwnError reports whether a parent test failed by itself (t.Error after its subtests), not
// only because a subtest failed. It needs OutputType, which go test sets since Go 1.25.
func (s *testState) hasOwnError(k testKey) bool {
	for _, l := range s.out[k] {
		if l.typ == "error" {
			return true
		}
	}
	return false
}

func (s *testState) testFailure(k testKey, root string, mod map[string]string) report.Failure {
	lines := clean(s.out[k])
	var msg string
	var loc location
	// The assertion: the first line go test marks as an error (t.Error, t.Fatal), else a panic,
	// else the first "file.go:N: text" line (older Go versions don't mark errors).
	for _, l := range lines {
		if l.typ == "error" {
			msg, loc = assertion(l.text)
			break
		}
	}
	if msg == "" {
		var stack []outLine
		msg, stack = firstPanic(lines)
		loc = locate(stack, root)
	}
	if msg == "" {
		for _, l := range lines {
			if m := diagLine.FindStringSubmatch(l.text); m != nil {
				msg, loc = strings.TrimSpace(m[4]), toLoc(m)
				break
			}
		}
	}
	if !loc.ok() {
		loc = locate(lines, root)
	}
	f := report.Failure{Rule: RuleTest, Message: k.test + " failed"}
	if msg != "" {
		f.Message += ": " + msg
	}
	setLoc(&f, loc, k.pkg, mod)
	f.Excerpt = excerpt(lines, root)
	return f
}

// packageFailure reports a package that failed with no failing test. ok is false for a build
// failure with no build output of its own while other packages' build output exists: with text
// build output (before Go 1.24) a package that fails because a dependency doesn't build can't be
// matched to that output, and the dependency's own failure is usually reported already.
func (s *testState) packageFailure(pkg, root string, mod map[string]string) (f report.Failure, ok bool) {
	lines := clean(s.out[testKey{pkg, ""}])
	buildFailed := s.fbuild[pkg] != ""
	for _, l := range s.out[testKey{pkg, ""}] {
		if strings.Contains(l.text, "[build failed]") || strings.Contains(l.text, "[setup failed]") {
			buildFailed = true
		}
	}
	if !buildFailed {
		f = report.Failure{Rule: RuleTest, Message: pkg + " failed"}
		loc := locate(lines, root)
		if p, stack := firstPanic(lines); p != "" {
			f.Message += ": " + p
			loc = locate(stack, root)
		}
		setLoc(&f, loc, pkg, mod)
		f.Excerpt = excerpt(lines, root)
		return f, true
	}

	key, blines := s.buildOutput(pkg)
	name := pkg
	if key != "" {
		name = trimVariant(key)
	}
	f = report.Failure{Rule: RuleBuild, Message: name + ": build failed"}
	var bl []outLine
	for _, l := range blines {
		bl = append(bl, outLine{text: l})
	}
	if len(bl) == 0 {
		bl = lines
	}
	for _, l := range bl {
		if strings.HasPrefix(l.text, "#") {
			continue
		}
		if m := diagLine.FindStringSubmatch(l.text); m != nil {
			f.Message += ": " + strings.TrimSpace(m[4])
			loc := toLoc(m)
			f.File, f.Line, f.Col = loc.file, loc.line, loc.col
			break
		}
	}
	f.Excerpt = excerpt(bl, root)
	return f, key != "" || len(s.order) == 0
}

// buildOutput finds the build output behind a package's build failure: the group named by the
// fail event's FailedBuild, else a group for the package or its test binary, else (key "") every
// non-JSON line.
func (s *testState) buildOutput(pkg string) (key string, lines []string) {
	if fb := s.fbuild[pkg]; fb != "" {
		if l, ok := s.build[fb]; ok {
			return fb, l
		}
	}
	for _, k := range s.order {
		if trimVariant(k) == pkg {
			return k, s.build[k]
		}
	}
	for _, k := range s.order {
		if strings.Contains(k, "["+pkg+".test]") {
			return k, s.build[k]
		}
	}
	return "", s.nonJSON
}

// trimVariant turns "pkg [pkg.test]" into "pkg".
func trimVariant(importPath string) string {
	if i := strings.Index(importPath, " ["); i >= 0 {
		return importPath[:i]
	}
	return importPath
}

// noise matches the framing lines that go test prints around test output.
var noise = regexp.MustCompile(`^(=== (RUN|PAUSE|CONT|NAME)\b|--- (FAIL|PASS|SKIP):|(PASS|FAIL)$|(ok|FAIL|\?) *\t)`)

// clean drops framing lines and surrounding blank lines.
func clean(lines []outLine) []outLine {
	var out []outLine
	for _, l := range lines {
		if noise.MatchString(strings.TrimLeft(l.text, " \t")) {
			continue
		}
		out = append(out, l)
	}
	for len(out) > 0 && strings.TrimSpace(out[0].text) == "" {
		out = out[1:]
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1].text) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// assertion splits "    file_test.go:12: message" into the message and its location.
func assertion(l string) (string, location) {
	if m := diagLine.FindStringSubmatch(l); m != nil {
		return strings.TrimSpace(m[4]), toLoc(m)
	}
	return strings.TrimSpace(l), location{}
}

// firstPanic returns the first "panic: ..." line and the lines after it (the stack trace).
func firstPanic(lines []outLine) (string, []outLine) {
	for i, l := range lines {
		if t := strings.TrimSpace(l.text); strings.HasPrefix(t, "panic: ") {
			return t, lines[i+1:]
		}
	}
	return "", nil
}

// locate returns the first _test.go location in lines, else the first .go location inside the
// repo (a relative path or one under root), else the first .go location at all.
func locate(lines []outLine, root string) location {
	var local, first location
	for _, l := range lines {
		for _, m := range goLoc.FindAllStringSubmatch(l.text, -1) {
			loc := toLoc(m)
			if strings.HasSuffix(loc.file, "_test.go") {
				return loc
			}
			if !local.ok() && inRepo(loc.file, root) {
				local = loc
			}
			if !first.ok() {
				first = loc
			}
		}
	}
	if local.ok() {
		return local
	}
	return first
}

func inRepo(file, root string) bool {
	if !isAbs(file) {
		return true
	}
	return root != "" && strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/")
}

func isAbs(file string) bool {
	return strings.HasPrefix(file, "/") || strings.HasPrefix(file, `\`) ||
		(len(file) > 2 && file[1] == ':' && (file[2] == '\\' || file[2] == '/'))
}

// setLoc sets f's location. A bare basename (go test without -fullpath) gets the package's
// directory prefixed, when it can be inferred from the import path.
func setLoc(f *report.Failure, loc location, pkg string, mod map[string]string) {
	if !loc.ok() {
		return
	}
	file := loc.file
	if !strings.ContainsAny(file, `/\`) {
		if dir := pkgDir(pkg, mod[pkg]); dir != "" {
			file = dir + "/" + file
		}
	}
	f.File, f.Line, f.Col = file, loc.line, loc.col
}

// excerpt joins lines, making absolute paths under root relative.
func excerpt(lines []outLine, root string) string {
	var b strings.Builder
	prefix := strings.TrimSuffix(root, "/") + "/"
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		t := strings.TrimRight(l.text, " \t")
		if prefix != "/" {
			t = strings.ReplaceAll(t, prefix, "")
		}
		b.WriteString(t)
	}
	return b.String()
}

// knownHosts are code hosts whose module paths are host/owner/repo.
var knownHosts = map[string]bool{
	"github.com": true, "gitlab.com": true, "bitbucket.org": true, "codeberg.org": true,
}

var majorVersion = regexp.MustCompile(`^v[0-9]+$`)

// guessModules guesses each package's module path from import paths alone (a parser can't read
// go.mod). It is used only to place bare test file names; -fullpath makes it unnecessary.
func guessModules(pkgs []string) map[string]string {
	out := map[string]string{}
	var common []string
	for i, p := range pkgs {
		segs := strings.Split(p, "/")
		if i == 0 {
			common = segs
			continue
		}
		n := 0
		for n < len(common) && n < len(segs) && common[n] == segs[n] {
			n++
		}
		common = common[:n]
	}
	for _, p := range pkgs {
		segs := strings.Split(p, "/")
		n := len(common)
		switch {
		case !strings.Contains(segs[0], "."):
			n = 1 // e.g. module "drydock"
		case knownHosts[segs[0]] && len(segs) >= 3:
			n = 3
		}
		if n < len(segs) && majorVersion.MatchString(segs[n]) {
			n++
		}
		if n > len(segs) {
			n = len(segs)
		}
		out[p] = strings.Join(segs[:n], "/")
	}
	return out
}

func pkgDir(pkg, mod string) string {
	if mod == "" || mod == pkg {
		return ""
	}
	if rest, ok := strings.CutPrefix(pkg, mod+"/"); ok {
		return path.Clean(rest)
	}
	return ""
}
