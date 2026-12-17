package golang

import (
	"strings"
	"testing"
	"time"

	"github.com/joshmrusso/drydock/internal/check/parse"
	"github.com/joshmrusso/drydock/internal/config"
)

func TestPresetRegistered(t *testing.T) {
	cfg, err := config.Parse("drydock.yaml", []byte("preset: go\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []struct {
		name, fix, cmd, parser string
		timeout                time.Duration
	}{
		{"format", FormatFix, "", "", 5 * time.Minute},
		{"vet", "", VetCmd, "go-vet", 5 * time.Minute},
		{"lint", "", LintCmd, "golangci-lint-json", 5 * time.Minute},
		{"test", "", TestCmd, "go-test-json", 10 * time.Minute},
	}
	if len(cfg.Checks) != len(want) {
		t.Fatalf("got %d checks, want %d: %+v", len(cfg.Checks), len(want), cfg.Checks)
	}
	for i, w := range want {
		c := cfg.Checks[i]
		if c.Name != w.name || c.Fix != w.fix || c.Cmd != w.cmd || c.Parser != w.parser || c.Timeout != w.timeout {
			t.Errorf("check %d = %+v, want %+v", i, c, w)
		}
		if c.Tier != config.TierFast {
			t.Errorf("check %q: tier %q, want fast", c.Name, c.Tier)
		}
		if c.Parser != "" {
			if _, ok := parse.Lookup(c.Parser); !ok {
				t.Errorf("check %q: parser %q is not registered", c.Name, c.Parser)
			}
		}
	}
}

func TestPresetCommands(t *testing.T) {
	// The parsers depend on these flags (see internal/check/parse/golang).
	for _, tc := range []struct{ cmd, flag string }{
		{LintCmd, "--output.json.path=stdout"},
		{LintCmd, "--show-stats=false"},
		{LintCmd, "--max-same-issues=0"},
		{LintCmd, "--max-issues-per-linter=0"},
		{TestCmd, "-json"},
		{TestCmd, "-fullpath"},
		{FormatFix, "-E gofmt"},
	} {
		if !strings.Contains(tc.cmd, tc.flag) {
			t.Errorf("%q lacks %q", tc.cmd, tc.flag)
		}
	}
}

func TestRepoOverride(t *testing.T) {
	yaml := "preset: go\nchecks:\n  - name: test\n    cmd: go test ./...\n    timeout: 1m\n"
	cfg, err := config.Parse("drydock.yaml", []byte(yaml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cfg.Checks) != 4 || cfg.Checks[3].Name != "test" || cfg.Checks[3].Cmd != "go test ./..." ||
		cfg.Checks[3].Parser != "" || cfg.Checks[3].Timeout != time.Minute {
		t.Errorf("override not applied in place: %+v", cfg.Checks)
	}
}
