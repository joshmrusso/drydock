//go:build ignore

// gen_testdata captures real go test, golangci-lint and go vet output for the golden tests. It
// builds throwaway modules in a temp dir, runs the real tools there, replaces machine-specific
// paths (the module root with /repo, GOROOT with /goroot) and writes testdata/<parser>/<case>.stdout
// and .stderr. The unit tests only read these files. Regenerate with `go generate`, then accept
// the new expectations with `go test -update`.
//
// Expected commands (the go preset uses the same flags):
//
//	go test -json -fullpath ./...
//	golangci-lint run --output.json.path=stdout --show-stats=false ./...
//	go vet ./...
package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type scenario struct {
	dir   string // testdata subdirectory: the parser
	name  string
	files map[string]string
	cmd   []string
	env   []string
}

const gomod = "module %s\n\ngo 1.27\n"

func mod(path string, files map[string]string) map[string]string {
	files["go.mod"] = fmt.Sprintf(gomod, path)
	return files
}

var scenarios = []scenario{
	{
		dir: "gotest", name: "pass",
		files: mod("example.com/fixture", map[string]string{
			"calc/calc.go": "package calc\n\nfunc Add(a, b int) int { return a + b }\n",
			"calc/calc_test.go": `package calc

import "testing"

func TestAdd(t *testing.T) {
	t.Log("adding")
	if Add(1, 2) != 3 {
		t.Fatal("bad")
	}
}

func TestSkipped(t *testing.T) { t.Skip("not today") }
`,
		}),
		cmd: []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		dir: "gotest", name: "fail",
		files: mod("example.com/fixture", map[string]string{
			"calc/calc.go": "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/calc_test.go": `package calc

import "testing"

func TestAdd(t *testing.T) {
	t.Log("adding 1 and 2")
	if got := Add(1, 2); got != 3 {
		t.Errorf("Add(1, 2) = %d, want 3", got)
	}
}

func TestZero(t *testing.T) {
	if Add(0, 0) != 0 {
		t.Fatal("zero")
	}
}
`,
			"other/other_test.go": "package other\n\nimport \"testing\"\n\nfunc TestFine(t *testing.T) {}\n",
		}),
		cmd: []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		dir: "gotest", name: "subtests",
		files: mod("example.com/fixture", map[string]string{
			"table/table_test.go": `package table

import "testing"

func TestTable(t *testing.T) {
	for _, name := range []string{"ok", "bad", "worse"} {
		t.Run(name, func(t *testing.T) {
			if name != "ok" {
				t.Fatalf("case %s failed", name)
			}
		})
	}
}

func TestNested(t *testing.T) {
	t.Run("outer", func(t *testing.T) {
		t.Run("inner", func(t *testing.T) {
			t.Error("deep failure")
		})
	})
}

func TestParentToo(t *testing.T) {
	t.Run("child", func(t *testing.T) { t.Error("child failure") })
	t.Error("parent failure after subtests")
}
`,
		}),
		cmd: []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		dir: "gotest", name: "parallel",
		files: mod("example.com/fixture", map[string]string{
			"par/par_test.go": `package par

import (
	"testing"
	"time"
)

func TestSlow(t *testing.T) {
	t.Parallel()
	t.Log("slow start")
	time.Sleep(40 * time.Millisecond)
	t.Error("slow broke")
	t.Log("slow end")
}

func TestQuick(t *testing.T) {
	t.Parallel()
	t.Log("quick start")
	time.Sleep(10 * time.Millisecond)
	t.Error("quick broke")
	time.Sleep(60 * time.Millisecond)
	t.Log("quick end")
}

func TestPasses(t *testing.T) {
	t.Parallel()
	time.Sleep(20 * time.Millisecond)
	t.Log("passing")
}
`,
		}),
		cmd: []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		dir: "gotest", name: "buildfail",
		files: buildFailFiles(),
		cmd:   []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		// Build output as text on stderr, as before Go 1.24.
		dir: "gotest", name: "buildfail_text",
		files: buildFailFiles(),
		cmd:   []string{"go", "test", "-json", "-fullpath", "./..."},
		env:   []string{"GODEBUG=gotestjsonbuildtext=1"},
	},
	{
		dir: "gotest", name: "panic",
		files: mod("example.com/fixture", map[string]string{
			"boom/boom.go": "package boom\n\nfunc Div(a, b int) int {\n\treturn a / b\n}\n",
			"boom/boom_test.go": `package boom

import "testing"

func TestDiv(t *testing.T) {
	t.Log("dividing")
	_ = Div(1, 0)
}

func TestNotRun(t *testing.T) {}
`,
			"initp/initp_test.go": `package initp

import "testing"

var table map[string]int

func init() { table["x"] = 1 }

func TestNever(t *testing.T) {}
`,
			"mainp/mainp_test.go": `package mainp

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	fmt.Println("setup: database unavailable")
	os.Exit(1)
}

func TestNever(t *testing.T) {}
`,
		}),
		cmd: []string{"go", "test", "-json", "-fullpath", "./..."},
	},
	{
		// Without -fullpath, test output names files by basename only.
		dir: "gotest", name: "nofullpath",
		files: mod("github.com/acme/fixture", map[string]string{
			"pkg/calc/calc_test.go": `package calc

import "testing"

func TestAdd(t *testing.T) {
	t.Errorf("Add(1, 2) = %d, want 3", 4)
}
`,
		}),
		cmd: []string{"go", "test", "-json", "./..."},
	},
	{
		dir: "golangci", name: "issues",
		files: mod("example.com/fixture", map[string]string{
			".golangci.yml": "version: \"2\"\nlinters:\n  default: standard\n  enable: [gosec, misspell, revive]\n",
			"store/store.go": `// Package store is a lint fixture.
package store

import (
	"fmt"
	"os"
)

func unused() {}

// Save saves.
func Save(name string) {
	os.Remove(name)
	var n int = 3
	fmt.Printf("%d\n", name)
	n = 4
	_ = n
	_ = os.WriteFile(name, nil, 0o666)
}

// Recieve is misspelled.
func Recieve() {}

func Exported() {}
`,
		}),
		cmd: []string{"golangci-lint", "run", "--output.json.path=stdout", "--show-stats=false", "./..."},
	},
	{
		// Default flags: the "N issues" stats follow the JSON on stdout.
		dir: "golangci", name: "stats",
		files: mod("example.com/fixture", map[string]string{
			"a/a.go": "package a\n\nimport \"os\"\n\n// F removes.\nfunc F() { os.Remove(\"x\") }\n",
		}),
		cmd: []string{"golangci-lint", "run", "--output.json.path=stdout", "./..."},
	},
	{
		dir: "golangci", name: "clean",
		files: mod("example.com/fixture", map[string]string{
			"a/a.go": "// Package a is clean.\npackage a\n\n// F is fine.\nfunc F() int { return 1 }\n",
		}),
		cmd: []string{"golangci-lint", "run", "--output.json.path=stdout", "--show-stats=false", "./..."},
	},
	{
		dir: "golangci", name: "typecheck",
		files: mod("example.com/fixture", map[string]string{
			"broken/broken.go": "package broken\n\nfunc F() int { return \"x\" }\n",
			"broken/other.go":  "package broken\n\nfunc G() {}\n",
		}),
		cmd: []string{"golangci-lint", "run", "--output.json.path=stdout", "--show-stats=false", "./..."},
	},
	{
		dir: "vet", name: "issues",
		files: mod("example.com/fixture", map[string]string{
			"printer/printer.go": "package printer\n\nimport \"fmt\"\n\nfunc F(s string) {\n\tfmt.Printf(\"%d\\n\", s)\n}\n",
			"locks/locks.go": `package locks

import "sync"

type T struct{ mu sync.Mutex }

func Copy(t T) T { return t }
`,
			"tags/tags.go":     "package tags\n\ntype S struct {\n\tA int `json:a`\n}\n",
			"broken/broken.go": "package broken\n\nfunc F() int { return \"x\" }\n",
			"fine/fine.go":     "package fine\n\nfunc F() int { return 1 }\n",
		}),
		cmd: []string{"go", "vet", "./..."},
	},
	{
		dir: "vet", name: "clean",
		files: mod("example.com/fixture", map[string]string{
			"fine/fine.go": "package fine\n\nfunc F() int { return 1 }\n",
		}),
		cmd: []string{"go", "vet", "./..."},
	},
}

func buildFailFiles() map[string]string {
	return mod("example.com/fixture", map[string]string{
		"broken/broken.go":        "package broken\n\nfunc F() int { return \"x\" }\n",
		"broken/broken_test.go":   "package broken\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n",
		"user/user.go":            "package user\n\nimport \"example.com/fixture/broken\"\n\nfunc G() int { return broken.F() }\n",
		"user/user_test.go":       "package user\n\nimport \"testing\"\n\nfunc TestG(t *testing.T) { _ = G() }\n",
		"badtest/badtest_test.go": "package badtest\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { undefined() }\n",
		"good/good_test.go":       "package good\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n",
	})
}

func main() {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		log.Fatalf("go env GOROOT: %v", err)
	}
	for _, s := range scenarios {
		if err := capture(s, strings.TrimSpace(string(goroot))); err != nil {
			log.Fatalf("%s/%s: %v", s.dir, s.name, err)
		}
	}
}

func capture(s scenario, goroot string) error {
	tmp, err := os.MkdirTemp("", "drydock-golang-testdata-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	root, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return err
	}
	for name, content := range s.files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(s.cmd[0], s.cmd[1:]...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), append([]string{"GOFLAGS=-count=1"}, s.env...)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return fmt.Errorf("run %v: %w", s.cmd, err)
	}
	scrub := func(b []byte) []byte {
		b = bytes.ReplaceAll(b, []byte(root), []byte("/repo"))
		b = bytes.ReplaceAll(b, []byte(tmp), []byte("/repo"))
		return bytes.ReplaceAll(b, []byte(goroot), []byte("/goroot"))
	}
	base := filepath.Join("testdata", s.dir, s.name)
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(base+".stdout", scrub(stdout.Bytes()), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(base+".stderr", scrub(stderr.Bytes()), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s/%s: exit %d, %d bytes stdout, %d bytes stderr\n", s.dir, s.name, cmd.ProcessState.ExitCode(), stdout.Len(), stderr.Len())
	return nil
}
