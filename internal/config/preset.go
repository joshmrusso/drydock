package config

import (
	"fmt"
	"sync"
)

// Preset is a named set of default checks. Repo checks override preset checks by name.
type Preset struct {
	Name   string
	Checks []Check
}

var (
	presetsMu sync.RWMutex
	presets   = map[string]Preset{}
)

// RegisterPreset adds p to the preset registry. It is meant to be called from init and panics on
// an empty, reserved or duplicate name.
func RegisterPreset(p Preset) {
	if p.Name == "" || p.Name == PresetNone {
		panic(fmt.Sprintf("config: invalid preset name %q", p.Name))
	}
	presetsMu.Lock()
	defer presetsMu.Unlock()
	if _, dup := presets[p.Name]; dup {
		panic(fmt.Sprintf("config: preset %q registered twice", p.Name))
	}
	presets[p.Name] = clonePreset(p)
}

// LookupPreset returns the registered preset with the given name. The result is a copy.
func LookupPreset(name string) (Preset, bool) {
	presetsMu.RLock()
	defer presetsMu.RUnlock()
	p, ok := presets[name]
	if !ok {
		return Preset{}, false
	}
	return clonePreset(p), true
}

func clonePreset(p Preset) Preset {
	checks := make([]Check, len(p.Checks))
	for i, c := range p.Checks {
		checks[i] = c.clone()
	}
	p.Checks = checks
	return p
}

// mergeChecks returns base with each override replacing the base check of the same name in
// place; overrides with new names are appended in order.
func mergeChecks(base, overrides []Check) []Check {
	out := make([]Check, 0, len(base)+len(overrides))
	idx := make(map[string]int, len(base))
	for _, c := range base {
		idx[c.Name] = len(out)
		out = append(out, c.clone())
	}
	for _, c := range overrides {
		if i, ok := idx[c.Name]; ok {
			out[i] = c.clone()
			continue
		}
		idx[c.Name] = len(out)
		out = append(out, c.clone())
	}
	for i := range out {
		out[i].applyDefaults()
	}
	return out
}
