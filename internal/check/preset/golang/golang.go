// Package golang registers the "go" preset for drydock.yaml (spec C1). All its checks are tier
// fast and run from the repo root, in this order:
//
//   - format (fix only): golangci-lint fmt -E gofmt ./...
//   - vet: go vet ./... (parser go-vet)
//   - lint: golangci-lint run with JSON on stdout (parser golangci-lint-json)
//   - test: go test -json -fullpath ./... (parser go-test-json)
//
// Expected tool versions: Go 1.27.x (go, gofmt) and golangci-lint 2.16.x. The preset does not
// enforce them; checking installed versions is `drydock doctor`'s job.
//
// Formatting uses golangci-lint fmt rather than `gofmt -s -w .` because it skips testdata/ and
// vendor/ (gofmt would rewrite deliberately misformatted fixtures and vendored code) and applies
// the repo's own formatters from .golangci.yml when it has one. Without a config golangci-lint
// fmt formats like plain gofmt but does not simplify, so -E gofmt turns on the gofmt formatter,
// whose simplify setting (gofmt -s) defaults to true.
//
// Lint passes --max-issues-per-linter=0 --max-same-issues=0: golangci-lint otherwise drops issues
// beyond 50 per linter and 3 with the same text, and Drydock applies its own caps and must count
// what it truncates. golangci-lint's default linters include govet, so go vet diagnostics also
// appear under lint.
//
// Import it for its side effect of registering the preset.
package golang

import (
	"time"

	"github.com/joshmrusso/drydock/internal/check/parse/golang"
	"github.com/joshmrusso/drydock/internal/config"
)

// Name is the preset name used in drydock.yaml.
const Name = "go"

// Commands run by the preset's checks.
const (
	FormatFix = "golangci-lint fmt -E gofmt ./..."
	VetCmd    = "go vet ./..."
	LintCmd   = "golangci-lint run --output.json.path=stdout --show-stats=false " +
		"--max-issues-per-linter=0 --max-same-issues=0 ./..."
	TestCmd = "go test -json -fullpath ./..."
)

// Timeouts for the preset's checks.
const (
	DefaultTimeout = 5 * time.Minute
	TestTimeout    = 10 * time.Minute
)

func init() { config.RegisterPreset(Preset()) }

// Preset returns the go preset.
func Preset() config.Preset {
	return config.Preset{
		Name: Name,
		Checks: []config.Check{
			{Name: "format", Fix: FormatFix, Tier: config.TierFast, Timeout: DefaultTimeout},
			{Name: "vet", Cmd: VetCmd, Parser: golang.GoVet, Tier: config.TierFast, Timeout: DefaultTimeout},
			{Name: "lint", Cmd: LintCmd, Parser: golang.GolangciLintJSON, Tier: config.TierFast, Timeout: DefaultTimeout},
			{Name: "test", Cmd: TestCmd, Parser: golang.GoTestJSON, Tier: config.TierFast, Timeout: TestTimeout},
		},
	}
}
