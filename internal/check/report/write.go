package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// File names written by WriteFiles.
const (
	JSONFile     = "report.json"
	MarkdownFile = "report.md"
)

// WriteJSON writes r as indented JSON. Field order follows the struct definitions; map keys in
// Truncated are sorted by encoding/json, so output is stable.
func WriteJSON(w io.Writer, r Report) error {
	if r.Checks == nil {
		r.Checks = []CheckSummary{}
	}
	if r.Failures == nil {
		r.Failures = []Failure{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("write report json: %w", err)
	}
	return nil
}

// WriteMarkdown writes r as compact markdown grouped by check, in report order.
func WriteMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	shown, total := 0, 0
	for _, c := range r.Checks {
		shown += c.Failures
		total += c.Total
	}
	if r.OK() {
		b.WriteString("# drydock check: ok\n")
	} else {
		fmt.Fprintf(&b, "# drydock check: %d %s in %d %s", total, plural(total, "failure"),
			len(r.Checks), plural(len(r.Checks), "check"))
		if shown < total {
			fmt.Fprintf(&b, " (%d shown)", shown)
		}
		b.WriteString("\n")
	}

	byCheck := map[string][]Failure{}
	for _, f := range r.Failures {
		byCheck[f.Check] = append(byCheck[f.Check], f)
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "\n## %s · %d %s", c.Name, c.Total, plural(c.Total, "failure"))
		if c.Failures < c.Total {
			fmt.Fprintf(&b, " (%d shown)", c.Failures)
		}
		b.WriteString("\n\n")
		for _, f := range byCheck[c.Name] {
			writeFailure(&b, f)
		}
		if n := r.Truncated[c.Name]; n > 0 {
			fmt.Fprintf(&b, "- +%d more not shown\n", n)
		}
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write report markdown: %w", err)
	}
	return nil
}

func writeFailure(b *strings.Builder, f Failure) {
	parts := []string{"`" + location(f) + "`"}
	if f.Rule != "" {
		parts = append(parts, f.Rule)
	}
	parts = append(parts, oneLine(f.Message))
	b.WriteString("- " + strings.Join(parts, " · ") + "\n")
	if f.Excerpt == "" {
		return
	}
	fence := "```"
	for strings.Contains(f.Excerpt, fence) {
		fence += "`"
	}
	b.WriteString("  " + fence + "\n")
	for _, line := range strings.Split(f.Excerpt, "\n") {
		if line == "" {
			b.WriteString("\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	b.WriteString("  " + fence + "\n")
}

func location(f Failure) string {
	loc := f.File
	if loc == "" {
		loc = "(no file)"
	}
	if f.Line > 0 {
		loc += ":" + strconv.Itoa(f.Line)
		if f.Col > 0 {
			loc += ":" + strconv.Itoa(f.Col)
		}
	}
	return loc
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// WriteFiles writes report.json and report.md into dir, creating dir if needed.
func WriteFiles(dir string, r Report) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // report dir is meant to be readable by other tools
		return fmt.Errorf("create report dir: %w", err)
	}
	var js, md bytes.Buffer
	if err := WriteJSON(&js, r); err != nil {
		return err
	}
	if err := WriteMarkdown(&md, r); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
	}{{JSONFile, js.Bytes()}, {MarkdownFile, md.Bytes()}}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644); err != nil { //nolint:gosec // reports are meant to be readable by other tools
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	return nil
}
