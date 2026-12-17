package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakePreset stands in for the real presets, which task 0001-15 registers.
var fakePreset = Preset{
	Name: "fake",
	Checks: []Check{
		{Name: "fmt", Fix: "gofmt -w ."},
		{Name: "vet", Cmd: "go vet ./...", Parser: "govet", Timeout: time.Minute},
		{Name: "test", Cmd: "go test -json ./...", Parser: "gotest", Tier: TierSlow},
	},
}

func init() { RegisterPreset(fakePreset) }

func TestLoad(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		want Config
	}{
		{
			name: "valid minimal config gets defaults",
			dir:  "minimal",
			want: Config{
				Preset: PresetNone,
				Checks: []Check{{Name: "lint", Cmd: "make lint", Tier: TierFast, Timeout: 10 * time.Minute}},
				Caps:   Caps{PerCheck: 20, Total: 50, ExcerptLines: 20, ExcerptBytes: 2048},
			},
		},
		{
			name: "empty file is all defaults",
			dir:  "empty",
			want: Config{Preset: PresetNone, Checks: []Check{}, Caps: DefaultCaps()},
		},
		{
			name: "every field set, partial caps override keeps other defaults",
			dir:  "overrides",
			want: Config{
				Preset: PresetNone,
				Checks: []Check{
					{Name: "fmt", Fix: "gofmt -w .", Tier: TierFast, Timeout: DefaultTimeout},
					{
						Name: "journey", Cmd: "npm run e2e\n", Parser: "junit", Tier: TierSlow,
						Needs: []Need{NeedServices, NeedBrowser}, Timeout: 5 * time.Minute, Affected: "web/**",
					},
				},
				Caps: Caps{PerCheck: 5, Total: 50, ExcerptLines: 20, ExcerptBytes: 512},
			},
		},
		{
			name: "preset merge: override by name in place, new names appended",
			dir:  "preset_merge",
			want: Config{
				Preset: "fake",
				Checks: []Check{
					{Name: "fmt", Fix: "gofmt -w .", Tier: TierFast, Timeout: DefaultTimeout},
					// Replaced wholesale: the preset's 1m timeout does not carry over.
					{Name: "vet", Cmd: "go vet -tags integration ./...", Parser: "govet", Tier: TierFast, Timeout: DefaultTimeout},
					{Name: "test", Cmd: "go test -json ./...", Parser: "gotest", Tier: TierSlow, Timeout: DefaultTimeout},
					{Name: "extra", Cmd: "./scripts/extra.sh", Tier: TierFast, Timeout: DefaultTimeout},
				},
				Caps: DefaultCaps(),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(filepath.Join("testdata", tt.dir))
			if err != nil {
				t.Fatalf("Load: unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Load:\n got  %+v\n want %+v", got, tt.want)
			}
		})
	}
}

// AC-3: every misconfiguration is an error wrapping ErrConfig (mapped to exit 2), and all
// problems are reported together with file:line:col.
func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		want []string // one entry per joined error, matched as "drydock.yaml:" + entry
	}{
		{
			name: "unknown keys at every level", // AC-3
			dir:  "unknown_key",
			want: []string{
				"1:1: chekcs: unknown key",
				"6:5: checks[0].comand: unknown key",
				"9:3: caps.per_chek: unknown key",
			},
		},
		{
			name: "duplicate check name", // AC-3
			dir:  "duplicate_name",
			want: []string{`6:11: checks[2].name: duplicate check name "lint" (first defined on line 2)`},
		},
		{
			name: "missing fix and cmd", // AC-3
			dir:  "missing_fix_cmd",
			want: []string{"2:5: checks[0]: at least one of fix or cmd is required"},
		},
		{
			name: "missing or empty name", // AC-3
			dir:  "missing_name",
			want: []string{"2:11: checks[0].name: required", "4:5: checks[1].name: required"},
		},
		{
			name: "bad tier", // AC-3
			dir:  "bad_tier",
			want: []string{`4:11: checks[0].tier: must be "fast" or "slow", got "medium"`},
		},
		{
			name: "bad needs value", // AC-3
			dir:  "bad_needs",
			want: []string{`4:23: checks[0].needs[1]: must be "services" or "browser", got "gpu"`},
		},
		{
			name: "bad and nonpositive timeout", // AC-3
			dir:  "bad_timeout",
			want: []string{
				`4:14: checks[0].timeout: invalid duration "5 minutes" (use e.g. "90s" or "5m")`,
				`7:14: checks[1].timeout: must be positive, got "0s"`,
			},
		},
		{
			name: "nonpositive and non-integer caps", // AC-3
			dir:  "nonpositive_cap",
			want: []string{
				"5:14: caps.per_check: must be a positive integer, got 0",
				"6:10: caps.total: must be a positive integer, got -5",
				"7:18: caps.excerpt_lines: must be a positive integer",
			},
		},
		{
			name: "unknown preset", // AC-3
			dir:  "unknown_preset",
			want: []string{`1:9: preset: unknown preset "cobol" (known: fake, none)`},
		},
		{
			name: "invalid YAML syntax", // AC-3
			dir:  "syntax_error",
			want: []string{"3:10: invalid YAML: "},
		},
		{
			name: "multiple errors reported together with line numbers", // AC-3
			dir:  "multiple_errors",
			want: []string{
				`5:11: checks[0].tier: must be "fast" or "slow", got "medium"`,
				"6:5: checks[1].name: required",
				`7:14: checks[1].timeout: invalid duration "soon"`,
				`8:11: checks[2].name: duplicate check name "lint" (first defined on line 3)`,
				`9:13: checks[2].needs[0]: must be "services" or "browser", got "gpu"`,
				"11:5: checks[3]: at least one of fix or cmd is required",
				"13:10: caps.total: must be a positive integer, got 0",
				"14:1: typo: unknown key",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(filepath.Join("testdata", tt.dir))
			if err == nil {
				t.Fatal("Load: expected an error, got nil")
			}
			if !errors.Is(err, ErrConfig) {
				t.Errorf("Load: error does not wrap ErrConfig: %v", err)
			}
			got := splitErrors(err)
			if len(got) != len(tt.want) {
				t.Errorf("Load: got %d errors, want %d:\n%v", len(got), len(tt.want), err)
			}
			for _, w := range tt.want {
				if !containsErr(got, FileName+":"+w) {
					t.Errorf("Load: missing error %q in:\n%v", w, err)
				}
			}
		})
	}
}

// AC-3: a repo without drydock.yaml is a config error.
func TestLoadMissingFile(t *testing.T) {
	_, err := Load(t.TempDir())
	if err == nil {
		t.Fatal("Load: expected an error for a missing file")
	}
	if !errors.Is(err, ErrConfig) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load: want ErrConfig and os.ErrNotExist, got %v", err)
	}
}

func TestParseRejectsYAMLExtras(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"top level not a mapping", "- a\n", "1:1: top level: must be a mapping"},
		{"checks not a list", "checks: lint\n", "1:9: checks: must be a list"},
		{"check not a mapping", "checks:\n  - lint\n", "2:5: checks[0]: must be a mapping"},
		{"name not a string", "checks:\n  - name: 3\n    cmd: x\n", "2:11: checks[0].name: must be a string"},
		{"duplicate key", "preset: none\npreset: none\n", "2:1: preset: duplicate key"},
		{"alias", "checks:\n  - &a {name: x, cmd: y}\n  - *a\n", "3:5: YAML aliases are not supported"},
		{"two documents", "preset: none\n---\npreset: none\n", "3:1: multiple YAML documents are not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(FileName, []byte(tt.src))
			if !errors.Is(err, ErrConfig) {
				t.Fatalf("Parse: want ErrConfig, got %v", err)
			}
			if got := splitErrors(err); len(got) != 1 || !containsErr(got, FileName+":"+tt.want) {
				t.Errorf("Parse: missing %q in:\n%v", tt.want, err)
			}
		})
	}
}

func TestPresetRegistry(t *testing.T) {
	p, ok := LookupPreset("fake")
	if !ok || p.Name != "fake" || len(p.Checks) != len(fakePreset.Checks) {
		t.Fatalf("LookupPreset(fake) = %+v, %v", p, ok)
	}
	p.Checks[0].Name = "mutated"
	if again, _ := LookupPreset("fake"); again.Checks[0].Name != "fmt" {
		t.Error("LookupPreset returned a slice aliasing the registry")
	}
	if _, ok := LookupPreset("none"); ok {
		t.Error(`LookupPreset("none") should not find a preset`)
	}
	for _, bad := range []Preset{{Name: ""}, {Name: PresetNone}, {Name: "fake"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("RegisterPreset(%q): expected panic", bad.Name)
				}
			}()
			RegisterPreset(bad)
		}()
	}
}

func splitErrors(err error) []string {
	var out []string
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			out = append(out, e.Error())
		}
		return out
	}
	return []string{err.Error()}
}

func containsErr(errs []string, want string) bool {
	for _, e := range errs {
		if strings.Contains(e, want) {
			return true
		}
	}
	return false
}
