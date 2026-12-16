package report

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRelPath(t *testing.T) {
	tests := []struct {
		name, root, file, want string
	}{
		{"abs under root", "/repo", "/repo/internal/x.go", "internal/x.go"},
		{"abs under root trailing slash", "/repo/", "/repo/a/../b.go", "b.go"},
		{"abs outside root", "/repo", "/usr/lib/go/src/x.go", "/usr/lib/go/src/x.go"},
		{"sibling with shared prefix", "/repo", "/repo2/x.go", "/repo2/x.go"},
		{"abs outside root uncleaned", "/repo", "/other/./a//b.go", "/other/a/b.go"},
		{"already relative", "/repo", "./pkg/../pkg/x.go", "pkg/x.go"},
		{"relative escaping", "/repo", "../x.go", "../x.go"},
		{"empty", "/repo", "", ""},
		{"no root", "", "/repo/x.go", "/repo/x.go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Build(tt.root, []Failure{{Check: "c", File: tt.file, Message: "m"}}, DefaultCaps())
			if got.Failures[0].File != tt.want {
				t.Errorf("File = %q, want %q", got.Failures[0].File, tt.want)
			}
		})
	}
}

// AC-3: excerpts are limited to the configured lines and bytes.
func TestTruncateExcerpt(t *testing.T) {
	m := "\n" + TruncationMarker
	tests := []struct {
		name         string
		in           string
		lines, bytes int
		want         string
	}{
		{"short unchanged", "a\nb", 3, 100, "a\nb"},
		{"trailing newlines trimmed", "a\nb\n\n", 3, 100, "a\nb"},
		{"empty", "", 3, 100, ""},
		{"exact line count", "a\nb\nc", 3, 100, "a\nb\nc"},
		{"line cap", "a\nb\nc\nd", 2, 100, "a\nb" + m},
		{"no caps", "a\nb\nc\nd", 0, 0, "a\nb\nc\nd"},
		{"byte cap", strings.Repeat("x", 50), 0, 30, strings.Repeat("x", 30-len(m)) + m},
		{"exact byte count", strings.Repeat("x", 30), 0, 30, strings.Repeat("x", 30)},
		{"line then byte", "aaaaaaaaaa\nbbbbbbbbbb\ncccccccccc", 2, 9 + len(m), "aaaaaaaaa" + m},
		{"byte cut drops dangling newline", "aaaa\nbbbbbbbbbbbbbbbbbbbbbbbb", 0, 5 + len(m), "aaaa" + m},
		{"tiny byte budget", "abcdef", 0, 3, TruncationMarker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateExcerpt(tt.in, tt.lines, tt.bytes)
			if got != tt.want {
				t.Errorf("truncateExcerpt(%q, %d, %d) = %q, want %q", tt.in, tt.lines, tt.bytes, got, tt.want)
			}
			if tt.bytes > len(m) && len(got) > tt.bytes {
				t.Errorf("len = %d, exceeds byte cap %d", len(got), tt.bytes)
			}
		})
	}
}

// AC-3: byte truncation never splits a multibyte rune.
func TestTruncateExcerptMultibyteBoundary(t *testing.T) {
	m := "\n" + TruncationMarker
	// "é" is 2 bytes and "世" is 3; place each so the byte budget falls inside it.
	for _, r := range []string{"é", "世", "🙂"} {
		for off := 1; off < len(r); off++ {
			prefix := strings.Repeat("a", 10)
			in := prefix + r + strings.Repeat("b", 40)
			limit := len(prefix) + off + len(m) // budget ends `off` bytes into the rune
			got := truncateExcerpt(in, 0, limit)
			if !utf8.ValidString(got) {
				t.Fatalf("rune %q off %d: invalid UTF-8 %q", r, off, got)
			}
			if want := prefix + m; got != want {
				t.Errorf("rune %q off %d: got %q, want %q", r, off, got, want)
			}
		}
		// Budget exactly after the rune keeps it whole.
		in := "aa" + r + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		got := truncateExcerpt(in, 0, 2+len(r)+len(m))
		if want := "aa" + r + m; got != want {
			t.Errorf("rune %q at boundary: got %q, want %q", r, got, want)
		}
	}
}

func TestBuildExcerptUsesCaps(t *testing.T) {
	caps := Caps{ExcerptLines: 1, ExcerptBytes: 1000}
	r := Build("/repo", []Failure{{Check: "c", Message: "m", Excerpt: "one\ntwo"}}, caps)
	if want := "one\n" + TruncationMarker; r.Failures[0].Excerpt != want {
		t.Errorf("Excerpt = %q, want %q", r.Failures[0].Excerpt, want)
	}
}

func TestDedupe(t *testing.T) {
	in := []Failure{
		{Check: "lint", File: "/repo/a.go", Line: 1, Col: 2, Rule: "r", Message: "m", Excerpt: "first"},
		{Check: "lint", File: "a.go", Line: 1, Col: 9, Rule: "r", Message: "m", Excerpt: "second"}, // same after rel path; col/excerpt ignored
		{Check: "lint", File: "a.go", Line: 2, Rule: "r", Message: "m"},                            // different line
		{Check: "lint", File: "a.go", Line: 1, Rule: "r2", Message: "m"},                           // different rule
		{Check: "lint", File: "a.go", Line: 1, Rule: "r", Message: "m2"},                           // different message
		{Check: "vet", File: "a.go", Line: 1, Rule: "r", Message: "m"},                             // different check
		{Check: "lint", File: "b.go", Line: 1, Rule: "r", Message: "m"},                            // different file
		{Check: "lint", File: "b.go", Line: 1, Rule: "r", Message: "m"},                            // exact duplicate
	}
	r := Build("/repo", in, DefaultCaps())
	if len(r.Failures) != 6 {
		t.Fatalf("got %d failures, want 6: %+v", len(r.Failures), r.Failures)
	}
	if r.Failures[0].Excerpt != "first" || r.Failures[0].Col != 2 {
		t.Errorf("first occurrence not kept: %+v", r.Failures[0])
	}
	wantChecks := []CheckSummary{{"lint", 5, 5}, {"vet", 1, 1}}
	if !reflect.DeepEqual(r.Checks, wantChecks) {
		t.Errorf("Checks = %+v, want %+v", r.Checks, wantChecks)
	}
	if r.Truncated != nil {
		t.Errorf("dedupe must not count as truncation: %v", r.Truncated)
	}
}

func gen(check string, n int) []Failure {
	out := make([]Failure, n)
	for i := range out {
		out[i] = Failure{Check: check, File: "f.go", Line: i + 1, Message: fmt.Sprintf("%s %d", check, i+1)}
	}
	return out
}

func concat(fs ...[]Failure) []Failure {
	var out []Failure
	for _, f := range fs {
		out = append(out, f...)
	}
	return out
}

// AC-3: caps per check and in total, with correct truncated counts.
func TestCaps(t *testing.T) {
	tests := []struct {
		name          string
		in            []Failure
		caps          Caps
		wantChecks    []CheckSummary
		wantTruncated map[string]int
	}{
		{
			name:       "under caps",
			in:         concat(gen("a", 3), gen("b", 2)),
			caps:       DefaultCaps(),
			wantChecks: []CheckSummary{{"a", 3, 3}, {"b", 2, 2}},
		},
		{
			name:          "per-check cap",
			in:            gen("a", 25),
			caps:          DefaultCaps(),
			wantChecks:    []CheckSummary{{"a", 20, 25}},
			wantTruncated: map[string]int{"a": 5},
		},
		{
			name:          "total cap across checks",
			in:            concat(gen("a", 30), gen("b", 30), gen("c", 30)),
			caps:          DefaultCaps(),
			wantChecks:    []CheckSummary{{"a", 20, 30}, {"b", 20, 30}, {"c", 10, 30}},
			wantTruncated: map[string]int{"a": 10, "b": 10, "c": 20},
		},
		{
			name:          "total cap exhausted leaves later checks empty",
			in:            concat(gen("a", 30), gen("b", 30), gen("c", 30), gen("d", 4)),
			caps:          DefaultCaps(),
			wantChecks:    []CheckSummary{{"a", 20, 30}, {"b", 20, 30}, {"c", 10, 30}, {"d", 0, 4}},
			wantTruncated: map[string]int{"a": 10, "b": 10, "c": 20, "d": 4},
		},
		{
			name:          "200 failures over four checks",
			in:            concat(gen("lint", 50), gen("vet", 50), gen("test", 50), gen("fmt", 50)),
			caps:          DefaultCaps(),
			wantChecks:    []CheckSummary{{"lint", 20, 50}, {"vet", 20, 50}, {"test", 10, 50}, {"fmt", 0, 50}},
			wantTruncated: map[string]int{"lint": 30, "vet": 30, "test": 40, "fmt": 50},
		},
		{
			name:          "dedupe happens before caps",
			in:            concat(gen("a", 22), gen("a", 22)),
			caps:          DefaultCaps(),
			wantChecks:    []CheckSummary{{"a", 20, 22}},
			wantTruncated: map[string]int{"a": 2},
		},
		{
			name:       "zero caps mean unlimited",
			in:         gen("a", 100),
			caps:       Caps{},
			wantChecks: []CheckSummary{{"a", 100, 100}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Build("/repo", tt.in, tt.caps)
			if !reflect.DeepEqual(r.Checks, tt.wantChecks) {
				t.Errorf("Checks = %+v, want %+v", r.Checks, tt.wantChecks)
			}
			if !reflect.DeepEqual(r.Truncated, tt.wantTruncated) {
				t.Errorf("Truncated = %v, want %v", r.Truncated, tt.wantTruncated)
			}
			shown := 0
			perCheck := map[string]int{}
			for _, f := range r.Failures {
				perCheck[f.Check]++
			}
			for _, c := range r.Checks {
				shown += c.Failures
				if perCheck[c.Name] != c.Failures {
					t.Errorf("check %s: %d failures in list, summary says %d", c.Name, perCheck[c.Name], c.Failures)
				}
				if c.Total-c.Failures != r.Truncated[c.Name] {
					t.Errorf("check %s: total-shown = %d, truncated = %d", c.Name, c.Total-c.Failures, r.Truncated[c.Name])
				}
			}
			if shown != len(r.Failures) {
				t.Errorf("summaries count %d, list has %d", shown, len(r.Failures))
			}
			if tt.caps.Total > 0 && len(r.Failures) > tt.caps.Total {
				t.Errorf("total %d exceeds cap %d", len(r.Failures), tt.caps.Total)
			}
		})
	}
}

// AC-3: groups keep first-appearance order; input order is kept within a check, and the first
// failures of each check are the ones kept.
func TestOrderingStability(t *testing.T) {
	in := []Failure{
		{Check: "vet", Line: 1, Message: "v1"},
		{Check: "lint", Line: 1, Message: "l1"},
		{Check: "vet", Line: 9, Message: "v2"},
		{Check: "lint", Line: 3, Message: "l2"},
		{Check: "test", Line: 2, Message: "t1"},
		{Check: "lint", Line: 2, Message: "l3"},
	}
	caps := Caps{PerCheck: 2, Total: 5}
	want := []string{"v1", "v2", "l1", "l2", "t1"}
	for i := 0; i < 5; i++ { // repeated runs give identical output
		r := Build("", in, caps)
		var got []string
		for _, f := range r.Failures {
			got = append(got, f.Message)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order = %v, want %v", got, want)
		}
		if !reflect.DeepEqual(r.Truncated, map[string]int{"lint": 1}) {
			t.Fatalf("Truncated = %v", r.Truncated)
		}
	}
}

func TestBuildDoesNotMutateInput(t *testing.T) {
	in := []Failure{{Check: "c", File: "/repo/a.go", Message: "m", Excerpt: "1\n2\n3"}}
	Build("/repo", in, Caps{ExcerptLines: 1})
	if in[0].File != "/repo/a.go" || in[0].Excerpt != "1\n2\n3" {
		t.Errorf("input mutated: %+v", in[0])
	}
}

func TestEmptyReport(t *testing.T) {
	for _, in := range [][]Failure{nil, {}} {
		r := Build("/repo", in, DefaultCaps())
		if !r.OK() {
			t.Error("empty report should be OK")
		}
		if r.Version != 1 || r.Checks == nil || r.Failures == nil || r.Truncated != nil {
			t.Errorf("unexpected empty report: %+v", r)
		}
	}
	if Build("", gen("a", 1), DefaultCaps()).OK() {
		t.Error("report with failures should not be OK")
	}
	// Even if every failure was capped away, the report is not OK.
	if (Report{Version: 1, Checks: []CheckSummary{{"a", 0, 3}}, Truncated: map[string]int{"a": 3}}).OK() {
		t.Error("report with failures should not be OK")
	}
}
