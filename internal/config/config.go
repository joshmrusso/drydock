package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// FileName is the per-repo config file, read from the repo root.
const FileName = "drydock.yaml"

// ErrConfig is wrapped by every error that Load reports. Callers map it to exit code 2.
var ErrConfig = errors.New("config error")

// Defaults applied when drydock.yaml leaves a field unset.
const (
	DefaultPreset       = PresetNone
	DefaultTier         = TierFast
	DefaultTimeout      = 10 * time.Minute
	DefaultPerCheck     = 20
	DefaultTotal        = 50
	DefaultExcerptLines = 20
	DefaultExcerptBytes = 2048
)

// PresetNone selects no preset: only the repo's own checks run.
const PresetNone = "none"

// Tier says when a check runs: fast checks on every run, slow ones only with --tier all.
type Tier string

// Check tiers.
const (
	TierFast Tier = "fast"
	TierSlow Tier = "slow"
)

// Need is an extra capability a check requires from its environment.
type Need string

// Check needs.
const (
	NeedServices Need = "services"
	NeedBrowser  Need = "browser"
)

// Check is one entry of drydock.yaml `checks`, after defaults are applied.
type Check struct {
	Name     string
	Fix      string // deterministic autofix command; optional
	Cmd      string // check command; optional, but Fix or Cmd is required
	Parser   string
	Tier     Tier
	Needs    []Need
	Timeout  time.Duration
	Affected string
}

// Caps limit how many failures and how much excerpt text a report keeps.
type Caps struct {
	PerCheck     int
	Total        int
	ExcerptLines int
	ExcerptBytes int
}

// DefaultCaps returns the caps from spec C1.
func DefaultCaps() Caps {
	return Caps{
		PerCheck:     DefaultPerCheck,
		Total:        DefaultTotal,
		ExcerptLines: DefaultExcerptLines,
		ExcerptBytes: DefaultExcerptBytes,
	}
}

// Config is the validated per-repo configuration. Checks holds the preset's checks merged with
// the repo's overrides.
type Config struct {
	Preset string
	Checks []Check
	Caps   Caps
}

// Error is one validation problem at a position in a config file. It wraps ErrConfig.
type Error struct {
	File   string
	Line   int // 0 when unknown
	Column int // 0 when unknown
	Msg    string
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.File)
	if e.Line > 0 {
		fmt.Fprintf(&b, ":%d", e.Line)
		if e.Column > 0 {
			fmt.Fprintf(&b, ":%d", e.Column)
		}
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

// Unwrap makes errors.Is(err, ErrConfig) hold.
func (e *Error) Unwrap() error { return ErrConfig }

// applyDefaults fills unset check fields.
func (c *Check) applyDefaults() {
	if c.Tier == "" {
		c.Tier = DefaultTier
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultTimeout
	}
}

func (c Check) clone() Check {
	if c.Needs != nil {
		c.Needs = append([]Need(nil), c.Needs...)
	}
	return c
}
