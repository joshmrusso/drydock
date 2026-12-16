package report

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func sampleReport() Report {
	in := []Failure{
		{Check: "golangci-lint", File: "/repo/internal/a/a.go", Line: 12, Col: 3, Rule: "errcheck",
			Message: "Error return value of `f.Close` is not checked"},
		{Check: "go-test", File: "/repo/internal/b/b_test.go", Line: 40, Rule: "TestParse",
			Message: "TestParse failed", Excerpt: "b_test.go:40: got \"x\", want \"y\"\n--- FAIL: TestParse (0.00s)\n"},
		{Check: "golangci-lint", File: "/repo/internal/a/a.go", Line: 30, Col: 1, Rule: "unused",
			Message: "func `helper` is unused"},
		{Check: "golangci-lint", File: "/repo/internal/a/a.go", Line: 31, Rule: "gosec",
			Message: "G104: errors\nunhandled"},
		{Check: "golangci-lint", File: "/repo/internal/a/a.go", Line: 12, Col: 3, Rule: "errcheck",
			Message: "Error return value of `f.Close` is not checked"}, // duplicate
		{Check: "go-vet", File: "/usr/lib/go/src/fmt/print.go", Line: 5, Message: "outside repo"},
		{Check: "go-vet", Message: "whole-output failure", Excerpt: "line one\n\n```\nfenced\n```"},
		{Check: "go-vet", File: "c.go", Line: 1, Message: "capped by per-check limit"},
		{Check: "go-test", File: "internal/c/c_test.go", Line: 7, Message: "panic", Excerpt: "1\n2\n3\n4"},
	}
	return Build("/repo", in, Caps{PerCheck: 2, Total: 6, ExcerptLines: 3, ExcerptBytes: 2048})
}

func TestGoldenJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, sampleReport()); err != nil {
		t.Fatal(err)
	}
	golden(t, "report.json", buf.Bytes())

	var back Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if back.Version != 1 {
		t.Errorf("version = %d", back.Version)
	}
}

func TestGoldenMarkdown(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, sampleReport()); err != nil {
		t.Fatal(err)
	}
	golden(t, "report.md", buf.Bytes())
}

func TestGoldenEmpty(t *testing.T) {
	r := Build("/repo", nil, DefaultCaps())
	var js, md bytes.Buffer
	if err := WriteJSON(&js, r); err != nil {
		t.Fatal(err)
	}
	if err := WriteMarkdown(&md, r); err != nil {
		t.Fatal(err)
	}
	golden(t, "empty.json", js.Bytes())
	golden(t, "empty.md", md.Bytes())
	if strings.Contains(js.String(), "truncated") {
		t.Error("empty truncated map must be omitted")
	}
	// A zero Report still writes arrays, not null.
	js.Reset()
	if err := WriteJSON(&js, Report{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(js.String(), "null") {
		t.Errorf("zero report wrote null: %s", js.String())
	}
}

func TestWriteFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out", "nested")
	r := sampleReport()
	if err := WriteFiles(dir, r); err != nil {
		t.Fatal(err)
	}
	var wantJS, wantMD bytes.Buffer
	_ = WriteJSON(&wantJS, r)
	_ = WriteMarkdown(&wantMD, r)
	for name, want := range map[string][]byte{JSONFile: wantJS.Bytes(), MarkdownFile: wantMD.Bytes()} {
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s content differs from writer output", name)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := st.Mode().Perm(); perm&^0o644 != 0 {
			t.Errorf("%s perm = %o, want at most 0644", name, perm)
		}
	}
}

func TestWriteFilesError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFiles(filepath.Join(file, "sub"), sampleReport()); err == nil {
		t.Error("expected error when dir cannot be created")
	}
}
