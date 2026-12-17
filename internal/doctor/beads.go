package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// beadsStoreRel is Drydock's Beads store root under the home directory (spec C4.1).
var beadsStoreRel = filepath.Join(".local", "share", "drydock", "beads")

// checkBeadsIsolation enforces the C4.1 isolation rules: target repos carry no Beads state, and
// Drydock's own store has no Dolt remote.
func checkBeadsIsolation(ctx context.Context, env Env) Result {
	var ps []problem
	for _, repo := range env.Repos {
		ps = append(ps, repoBeadsProblems(ctx, env, repo)...)
	}
	stores := -1
	if env.Home != "" {
		storeDir := filepath.Join(env.Home, beadsStoreRel)
		if fi, err := fs.Stat(env.FS, fsPath(storeDir)); err == nil && fi.IsDir() {
			var sps []problem
			stores, sps = storeRemoteProblems(env, storeDir)
			ps = append(ps, sps...)
		}
	}
	if len(env.Repos) == 0 && stores < 0 {
		return skip("no --repo given and no Beads store at ~/" + filepath.ToSlash(beadsStoreRel))
	}
	if len(ps) > 0 {
		return failAll(ps)
	}
	var parts []string
	if len(env.Repos) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s clean", len(env.Repos), pluralize(len(env.Repos), "repo")))
	}
	if stores >= 0 {
		parts = append(parts, fmt.Sprintf("%d %s without a Dolt remote", stores, pluralize(stores, "store")))
	}
	return ok(strings.Join(parts, ", "))
}

// repoBeadsProblems flags bd's footprint in a target repo: .beads/, core.hooksPath and bd hooks in
// .claude/settings.json.
func repoBeadsProblems(ctx context.Context, env Env, repo string) []problem {
	fi, err := fs.Stat(env.FS, fsPath(repo))
	if err != nil || !fi.IsDir() {
		return []problem{{"repo " + repo + " is not a directory", "pass an existing repo dir to --repo"}}
	}
	var ps []problem
	beadsDir := filepath.Join(repo, ".beads")
	if _, err := fs.Stat(env.FS, fsPath(beadsDir)); err == nil {
		ps = append(ps, problem{repo + " contains .beads/",
			"remove " + beadsDir + "; Drydock's Beads store lives under ~/" + filepath.ToSlash(beadsStoreRel)})
	}

	out, errOut, code, err := env.Runner.Run(ctx, Cmd{Name: "git", Args: []string{"-C", repo, "config", "--local", "--get", "core.hooksPath"}})
	switch {
	case err == nil && code == 1: // unset
	case err == nil && code == 0:
		ps = append(ps, problem{fmt.Sprintf("core.hooksPath is set to %q in %s", firstLine(out), repo),
			"git -C " + repo + " config --local --unset core.hooksPath"})
	default:
		ps = append(ps, problem{"cannot read git config of " + repo + ": " + cmdError(errOut, code, err),
			"pass a git repo to --repo"})
	}

	settings := filepath.Join(repo, ".claude", "settings.json")
	if data, err := fs.ReadFile(env.FS, fsPath(settings)); err == nil {
		if cmds := bdHookCommands(data); len(cmds) > 0 {
			ps = append(ps, problem{fmt.Sprintf("%s runs bd hooks (%s)", settings, strings.Join(cmds, ", ")),
				"remove the bd hooks from " + settings})
		}
	}
	return ps
}

// bdHookCommands returns the "command" strings in a Claude settings file that invoke bd, as
// `bd init` writes them (e.g. "bd prime --hook-json"). Unparseable files yield nothing.
func bdHookCommands(data []byte) []string {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	var cmds []string
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if s, isStr := t[k].(string); isStr && k == "command" {
					if f := strings.Fields(s); len(f) > 0 && (f[0] == "bd" || strings.HasSuffix(f[0], "/bd")) {
						cmds = append(cmds, s)
					}
					continue
				}
				walk(t[k])
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	return cmds
}

// maxStoreDepth bounds the walk below the store root. Embedded Dolt keeps its repo state at
// <owner>/<repo>/.beads/embeddeddolt/<db>/.dolt/repo_state.json, six directories down.
const maxStoreDepth = 6

// storeRemoteProblems finds every Beads store (a .beads dir) under root and flags any Dolt remote.
//
// With bd 1.4.0 a remote shows up in two places, both checked here without running bd:
//   - Dolt's own .dolt/repo_state.json gets a non-empty "remotes" object
//     (`bd dolt remote add` writes it, `bd dolt remote remove` empties it);
//   - .beads/config.yaml gets an uncommented `sync.remote` value.
//
// It returns the number of stores found.
func storeRemoteProblems(env Env, root string) (int, []problem) {
	const fix = "run `bd dolt remote remove <name>` in that store (Drydock's Beads store must stay local-only)"
	var ps []problem
	stores := 0
	rootFS := fsPath(root)
	walkErr := fs.WalkDir(env.FS, rootFS, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			ps = append(ps, problem{fmt.Sprintf("cannot read %s: %v", "/"+p, err), "fix the permissions of " + root})
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == "noms" || depth(rootFS, p) > maxStoreDepth {
				return fs.SkipDir
			}
			if d.Name() == ".beads" {
				stores++
				if syncRemote(env.FS, path.Join(p, "config.yaml")) != "" {
					ps = append(ps, problem{"Beads store " + "/" + path.Dir(p) + " has sync.remote set in .beads/config.yaml", fix})
				}
			}
			return nil
		}
		if d.Name() == "repo_state.json" && path.Base(path.Dir(p)) == ".dolt" {
			names, err := doltRemotes(env.FS, p)
			if err != nil {
				ps = append(ps, problem{fmt.Sprintf("cannot read %s: %v", "/"+p, err), fix})
			} else if len(names) > 0 {
				ps = append(ps, problem{fmt.Sprintf("Dolt database %s has %s %s", "/"+path.Dir(path.Dir(p)),
					pluralize(len(names), "remote"), strings.Join(names, ", ")), fix})
			}
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		ps = append(ps, problem{fmt.Sprintf("cannot walk %s: %v", root, walkErr), ""})
	}
	return stores, ps
}

func depth(root, p string) int {
	rel := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
	if rel == "" {
		return 0
	}
	return strings.Count(rel, "/") + 1
}

// doltRemotes returns the remote names in a Dolt repo_state.json.
func doltRemotes(fsys fs.FS, p string) ([]string, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	var st struct {
		Remotes map[string]json.RawMessage `json:"remotes"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	names := make([]string, 0, len(st.Remotes))
	for n := range st.Remotes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// syncRemote returns the uncommented `sync.remote` value in a bd config.yaml ("" if none or
// unreadable). bd writes it as a nested `sync:` / `  remote: "<url>"` block; commenting it out
// is how `bd dolt remote remove` clears it. The flat `sync.remote:` form is accepted too.
func syncRemote(fsys fs.FS, p string) string {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return ""
	}
	inSync := false
	for line := range strings.Lines(string(data)) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if indented := line[0] == ' ' || line[0] == '\t'; !indented {
			inSync = trimmed == "sync:"
			if v, found := strings.CutPrefix(trimmed, "sync.remote:"); found {
				if v = yamlScalar(v); v != "" {
					return v
				}
			}
			continue
		}
		if v, found := strings.CutPrefix(trimmed, "remote:"); inSync && found {
			if v = yamlScalar(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// yamlScalar trims a simple YAML scalar: whitespace, a trailing comment and quotes.
func yamlScalar(v string) string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "'") {
		if i := strings.Index(v, " #"); i >= 0 {
			v = v[:i]
		}
	}
	return strings.Trim(strings.TrimSpace(v), `"'`)
}
