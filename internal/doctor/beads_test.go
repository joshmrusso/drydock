package doctor

import (
	"context"
	"strings"
	"testing"
)

const (
	hooksKey  = "git -C /src/proj config --local --get core.hooksPath"
	storeRoot = "/home/u/.local/share/drydock/beads"
	stateFile = storeRoot + "/o/r/.beads/embeddeddolt/r/.dolt/repo_state.json"
	noRemotes = `{"head":"refs/heads/main","remotes":{},"backups":{},"branches":{}}`
	oneRemote = `{"head":"refs/heads/main","remotes":{"origin":{"name":"origin","url":"git+file:///x.git"}},"backups":{},"branches":{}}`
	bdConfig  = "no-git-ops: true\nsync:\n    # remote: \"file:///x.git\"\n"
	bdSettled = "no-git-ops: true\nsync:\n    remote: \"file:///x.git\"\n"
	bdHooks   = `{"hooks":{"SessionStart":[{"hooks":[{"command":"bd prime --hook-json","type":"command"}],"matcher":""}]}}`
	userHooks = `{"hooks":{"PostToolUse":[{"hooks":[{"command":"gofmt -l .","type":"command"}]}]},"note":"bd prime"}`
)

// cleanRepo is a git repo at /src/proj with no Beads footprint.
func cleanRepo() *testEnv {
	te := newTestEnv().dir("/src/proj").cmd(hooksKey, out{code: 1})
	te.repos = []string{"/src/proj"}
	return te
}

// store adds a Beads store o/r under the Drydock store root.
func store(te *testEnv, repoState, config string) *testEnv {
	te.file(stateFile, repoState, 0o644)
	te.file(storeRoot+"/o/r/.beads/config.yaml", config, 0o600)
	te.file(storeRoot+"/o/r/.beads/embeddeddolt/r/.dolt/noms/manifest", "x", 0o644)
	return te
}

func TestCheckBeadsIsolation(t *testing.T) {
	tests := []struct {
		name       string
		te         *testEnv
		wantStatus Status
		wantDetail string
		wantFix    string
	}{
		{"nothing to check", newTestEnv(), StatusSkip, "no --repo given", ""},
		{"clean repo", cleanRepo(), StatusOK, "1 repo clean", ""},
		{".beads present", cleanRepo().dir("/src/proj/.beads"), StatusFail, "/src/proj contains .beads/", "remove /src/proj/.beads"},
		{"hooksPath set", cleanRepo().cmd(hooksKey, out{stdout: ".beads/hooks\n"}), StatusFail,
			`core.hooksPath is set to ".beads/hooks" in /src/proj`, "--unset core.hooksPath"},
		{"bd hooks in claude settings", cleanRepo().file("/src/proj/.claude/settings.json", bdHooks, 0o644), StatusFail,
			"runs bd hooks (bd prime --hook-json)", "remove the bd hooks"},
		{"other claude hooks are fine", cleanRepo().file("/src/proj/.claude/settings.json", userHooks, 0o644), StatusOK, "1 repo clean", ""},
		{"invalid claude settings ignored", cleanRepo().file("/src/proj/.claude/settings.json", "{not json", 0o644), StatusOK, "clean", ""},
		{"repo missing", func() *testEnv { te := newTestEnv(); te.repos = []string{"/nope"}; return te }(), StatusFail,
			"repo /nope is not a directory", "--repo"},
		{"not a git repo", cleanRepo().cmd(hooksKey, out{stderr: "fatal: --local can only be used inside a git repository", code: 128}),
			StatusFail, "cannot read git config of /src/proj: exit 128: fatal", ""},
		{"all problems at once", cleanRepo().dir("/src/proj/.beads").cmd(hooksKey, out{stdout: "/x\n"}).
			file("/src/proj/.claude/settings.json", bdHooks, 0o644), StatusFail,
			"contains .beads/; core.hooksPath is set", ""},
		{"store without remote", store(newTestEnv(), noRemotes, bdConfig), StatusOK, "1 store without a Dolt remote", ""},
		{"empty store root", newTestEnv().dir(storeRoot), StatusOK, "0 stores without a Dolt remote", ""},
		{"repo and store", store(cleanRepo(), noRemotes, bdConfig), StatusOK, "1 repo clean, 1 store without a Dolt remote", ""},
		{"store with dolt remote", store(newTestEnv(), oneRemote, bdConfig), StatusFail,
			"Dolt database /home/u/.local/share/drydock/beads/o/r/.beads/embeddeddolt/r has remote origin", "bd dolt remote remove"},
		{"store with sync.remote", store(newTestEnv(), noRemotes, bdSettled), StatusFail,
			"Beads store /home/u/.local/share/drydock/beads/o/r has sync.remote set", "bd dolt remote remove"},
		{"corrupt repo_state", store(newTestEnv(), "{", bdConfig), StatusFail, "cannot read " + stateFile, ""},
		{"no home skips the store", func() *testEnv { te := store(newTestEnv(), oneRemote, bdConfig); te.home = ""; return te }(),
			StatusSkip, "no --repo given", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkBeadsIsolation(context.Background(), tt.te.env())
			assertResult(t, got, tt.wantStatus, tt.wantDetail)
			if tt.wantFix != "" && !strings.Contains(got.Fix, tt.wantFix) {
				t.Errorf("fix = %q, want it to contain %q", got.Fix, tt.wantFix)
			}
		})
	}
}

func TestStoreWalkSkipsDeepAndNoms(t *testing.T) {
	te := newTestEnv().
		// Too deep to be a store's Dolt state: ignored.
		file(storeRoot+"/a/b/c/d/e/f/.dolt/repo_state.json", oneRemote, 0o644).
		// Inside noms: ignored.
		file(storeRoot+"/o/r/.beads/embeddeddolt/r/.dolt/noms/x/.dolt/repo_state.json", oneRemote, 0o644)
	got := checkBeadsIsolation(context.Background(), te.env())
	assertResult(t, got, StatusOK, "1 store without a Dolt remote")
}

func TestSyncRemote(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"absent", "no-git-ops: true\n", ""},
		{"commented", bdConfig, ""},
		{"nested", bdSettled, "file:///x.git"},
		{"nested single quotes", "sync:\n  remote: 'git+ssh://h/r.git'\n", "git+ssh://h/r.git"},
		{"nested empty", "sync:\n  remote: \"\"\n", ""},
		{"flat", "sync.remote: https://h/r.git # note\n", "https://h/r.git"},
		{"other block", "backup:\n  remote: x\nsync:\n  mode: none\n", ""},
		{"crlf", "sync:\r\n  remote: x\r\n", "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			te := newTestEnv().file("/c.yaml", tt.in, 0o644)
			if got := syncRemote(te.fs, "c.yaml"); got != tt.want {
				t.Errorf("syncRemote = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBdHookCommands(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{"bd init hooks", bdHooks, 1},
		{"absolute bd path", `{"hooks":{"Stop":[{"hooks":[{"command":"/usr/local/bin/bd sync"}]}]}}`, 1},
		{"user hooks", userHooks, 0},
		{"bdx is not bd", `{"command":"bdx run"}`, 0},
		{"empty", `{}`, 0},
		{"invalid", `nope`, 0},
	}
	for _, tt := range tests {
		if got := bdHookCommands([]byte(tt.in)); len(got) != tt.want {
			t.Errorf("%s: bdHookCommands = %q, want %d", tt.name, got, tt.want)
		}
	}
}
