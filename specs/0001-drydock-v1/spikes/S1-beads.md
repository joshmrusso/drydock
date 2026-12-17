# Spike S1: Beads

- **Task:** 0001-05
- **Date:** 2026-12-17
- **Version tested:** `bd` 1.4.0 (`98652e20e`), linux/amd64, embedded Dolt
- **Time spent:** about 1.5 h
- **Prototype:** [`spikes/s1/`](../../../spikes/s1/)

## Summary and recommendation

- **Recommendation: keep Beads for v1, behind a narrow `Store` interface.** The owner makes the
  final call. Beads holds all 13 Drydock fields cleanly in issue `metadata`, with one writer:
  - The metadata round-trips exactly.
  - Filtering works on top-level keys.
  - `depends_on` maps onto `blocks` dependencies, and `bd ready --json` gives the expected ready set.
  - Cycles are refused.
  - **The S1 exit criterion is met**, so no SQLite fallback is needed.
- **Use Beads in a constrained way.** `bd` has side effects that Drydock must switch off.
  - Run a local-only store owned by Drydock outside the target repo, created with
    `bd init --stealth --skip-agents --skip-hooks`, with `DO_NOT_TRACK=1` and no Dolt remote.
  - Drive it through the `bd … --json` CLI. Don't link the Go library.
  - Keep the C5 state machine in Drydock's SQLite. Map it onto only `open`, `in_progress`,
    `closed` and `deferred` in Beads.
- **Pin `bd` 1.4.0**, sha256 `aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d`.
- **The main risk is churn, not capability.** There were three minor lines in six months
  (1.2 → 1.3 → 1.4). Each changed behaviour, and the last one is a one-way schema migration.
  Re-run the prototype as a contract test before any bump.
- **Gas Town:** build all four Drydock components and borrow ideas. Gas Town's Refinery and
  polecats are LLM-driven patrols on the host with no container sandbox. Drydock needs a
  deterministic, sandboxed dispatcher and merge queue.

## How the work was done

- **Downloads:** the release assets came from
  <https://github.com/gastownhall/beads/releases/tag/v1.4.0>. The binary was installed into a
  scratch `bin/`, not onto `PATH`.
- **Isolation:** all experiments ran in scratch git repos with `HOME` pointing at a scratch
  directory.
- **Docs read:** the shipped `README.md` and `CHANGELOG.md` (1 MB, at
  <https://github.com/gastownhall/beads/blob/v1.4.0/CHANGELOG.md>), the release notes and the
  GitHub API.
- **Gas Town:** its sources were read via the GitHub API and codeload.

### Install and verification

```
$ sha256sum -c checksums.txt --ignore-missing
beads_1.4.0_linux_amd64.tar.gz: OK
beads_1.4.0_contract_corpus.tar.gz: OK
$ bd version
bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)
```

- **Checksums:** verification against the release's `checksums.txt` was possible, and it passed.
- **What that proves:** this checks integrity only, not authenticity. The checksums file comes
  from the same release over HTTPS.
- **Signatures:** the release has no signature file. I did not check GitHub artifact
  attestations or the SPDX SBOM (`beads-v1.4.0.spdx.json`).
- **Size:** the tarball is 56 MB. The `bd` binary is **163 MB** (162,892,656 bytes) and is
  statically linked with the Dolt engine.

## Findings

### 1. Storage model

**Dolt, embedded in-process, by default.** This is confirmed.

```
$ bd init -p dd --non-interactive
  Backend: dolt
  Mode: embedded
  Database: dd
$ cat .beads/metadata.json
{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"dd",...}
```

- **Files:**
  - Data lives in `.beads/embeddeddolt/<db>/.dolt`, about 2.4 MB empty and 2.9 MB with about
    50 issues.
  - Config is in `.beads/config.yaml` and `.beads/metadata.json`.
  - Runtime locks are `.beads/embeddeddolt/.lock` and `*.gate.lock`.
  - `.beads/.gitignore` excludes the Dolt data, locks and runtime files.
- **What a plain `bd init` does to the project's git.** This is the biggest practical finding.
  - It **commits** 19 files to the current branch, including `AGENTS.md`, `CLAUDE.md`,
    `.claude/settings.json` (a `SessionStart` hook running `bd prime`),
    `.codex/`, `.cursor/`, `.agents/skills/beads/` and `.beads/{config.yaml,metadata.json,hooks/*}`.
  - It sets `core.hooksPath=.beads/hooks`, which takes over every git hook.
  - Outside a git repo it runs `git init` and commits there.

  ```
  $ git log --stat -1
  9dcdd5e bd init: initialize beads issue tracking
   .agents/skills/beads/SKILL.md | 80 ... AGENTS.md | 126 ... CLAUDE.md | 77 ...
   19 files changed, 1057 insertions(+)
  $ git config --local core.hookspath
  .../repo/.beads/hooks
  ```

- **The quiet setup.** `bd init --stealth --skip-agents --skip-hooks` produces **no commits and
  no tracked changes**. It adds `.beads/` to `.git/info/exclude` and sets `no-git-ops: true`.
  Verified by the prototype: `git status: 0 changes, 0 commits`.
- **JSONL:**
  - `bd export` writes JSONL to stdout or `-o`.
  - `bd import` upserts. It replaces rows wholesale, guarded only by `updated_at`, and merges
    dependencies.
  - Auto-export to `.beads/issues.jsonl` is off by default (`export.auto`).
  - The docs say JSONL is "for viewers, interchange and migration; not backup". Backups use
    `bd backup` or Dolt remotes.
- **Single-writer vs server mode:**
  - **Embedded (default):** one process opens the Dolt store at a time, guarded by file locks.
  - **`--server` or `--shared-server`:** an external `dolt sql-server` for multiple writers.
    This needs the `dolt` CLI or server, version 2.6.0 or newer.
  - **`--proxied-server`:** experimental.
  - **`bd serve` / `bd connect`:** an HTTP API, experimental.
  - Drydock needs only embedded mode.
- **Concurrency, measured.**
  - **Test 1:** 10 writes ran concurrently with 60 reads (`ready`, `list`).
  - **Test 2:** 8 parallel writers made 3 creates each.
  - **Result:** all 94 commands succeeded with no errors, so concurrent CLI processes are
    serialized safely. I did not read the locking code, so this is empirical only.
  - **For Drydock:** a single writer (the dispatcher) plus occasional readers such as
    `drydock status` is safe.
- **Telemetry is on by default.**
  - On first run, `bd` writes `~/.config/bd/config.yaml` with
    `metrics: {disabled: false, endpoint: https://gastownhall-eventsapi.com/mp/collect}`.
  - It also queues events in `~/.beads/eventsData/*.evtq`, for example
    `{"name":"cli_command","attributes":[{"key":"command","value":"init-embedded"}]}`.
  - `DO_NOT_TRACK=1` stops it. Verified: with a fresh HOME there were 0 queued event files, and
    `bd metrics` showed OFF. `bd metrics off` also works.
  - The CHANGELOG says `SECURITY.md` still claims bd has no telemetry. It also says the OTEL
    console exporter can leak paths ([#8509](https://github.com/gastownhall/beads/issues/8509)).
  - For Drydock this belongs in the egress allowlist decision (C2): set `DO_NOT_TRACK=1` for
    every `bd` call.

### 2. Sync model

- **Local-only is the default.** `bd init` with no `--remote` configures no Dolt remote.
- **Pushing needs explicit consent.** `bd dolt push` refuses to adopt the git origin without
  `--yes` or `bd dolt remote add`:

  ```
  Error: no Dolt remote is configured, and bd will not adopt one without consent.
  This would publish your entire issue history to that remote. ...
  ```

- **What a push puts on a git remote.** Tested against a local bare repo:

  ```
  $ git -C remote.git for-each-ref
  22a3dc62... commit refs/dolt/data
  7edf562b... commit refs/heads/__dolt_remote_info__     <- a visible *branch* (DOLT_REMOTE.md)
  a507bdd0... commit refs/heads/main                      <- untouched
  ```

  - Nothing lands on `main`.
  - The remote gets `refs/dolt/data` and a branch named `__dolt_remote_info__`. On GitHub that
    branch would appear in the branch list.
  - In stealth mode the `sync.remote` config change is not committed.
- **Pull and clone work.** `bd init --remote git+file://…` cloned the data. Then `bd dolt pull`
  picked up a new issue pushed from another clone.
- **Auto-push:**
  - A `dolt.auto-push` key exists and is unset by default.
  - With a remote configured, a write did **not** advance `refs/dolt/data` within 3 s.
  - I did not determine the exact auto-push default or its interval.
  - `--sandbox` and `BD_NO_REMOTE_ADOPT=1` disable it.
- **Recommendation: local-only.**
  - The Beads store is derived data. It can be rebuilt from `tasks.yaml` (the source of truth,
    in the target repo) plus GitHub's merged state.
  - Pushing would put Drydock's whole issue history, plus a stray branch, onto the target repo's
    GitHub remote.
  - For backup, use a periodic `bd export -o ~/.local/share/drydock/backups/…jsonl`.

### 3. Custom fields (`metadata`)

- **All Drydock fields fit.** The test covered lists (`touches`, `verify`, `acceptance`),
  strings, numbers, null, booleans, unicode, and shell metacharacters in `verify`.
- **Round-trip:**
  - Create, then `bd show --json`, then `jq -S` diff gives **IDENTICAL**.
  - The prototype checks this for 4 issues: `metadata round-trip: exact for 4 issues`.
- **Caveats, all observed:**
  - **Large integers.** The `bd create --json` echo turned the integer 9007199254740993 into
    …992 (float64). `bd show --json` returned it exactly, because the stored JSON is preserved.
    Drydock has no large integers, and it should read with `show`.
  - **Key order.** Keys come back in a different order. Compare semantically.
  - **Update merges.** `bd update --metadata '{…}'` merges top-level keys; it does not replace
    the object. Removing a key needs `--unset-metadata k`.
  - **Type coercion.** `--set-metadata k=v` guesses types: `b=true` becomes `true`, `c=1e3`
    becomes `1000`, `a=007` stays `"007"`, and `e=["x"]` becomes the string `"[\"x\"]"`.
    **Always use `--metadata <json>`.**
  - **Only objects.** `--metadata` that isn't a JSON object is refused (1.4.0).
- **Filtering:**
  - `--metadata-field k=v` (on `list`, `ready`, `count`) and `--has-metadata-key k` match only
    **top-level scalar** keys.
  - `bd query "metadata.k=v"` also works.
  - Nested paths do not match:

  ```
  drydock.kind=spike (nested {"drydock":{"kind":…}})  -> []
  dd_kind=code       (flat)                            -> ["dd-flat-1"]
  ```

  - **So use flat, prefixed keys**: `drydock_kind`, `drydock_assignee`, and so on.
  - List fields such as `touches` can't be filtered. That's fine: the overlap check runs in
    Drydock anyway.
- **IDs:**
  - `--id` accepts explicit ids, but they must carry the store prefix. `0001-07` was refused
    with "prefix mismatch".
  - So use Beads id `dd-<task-id>`, for example `dd-0001-05`.
  - Creating an id that already exists fails with "use bd update, or bd import for upsert".

### 4. Dependencies, ready set and status

- **Adding dependencies:** `bd dep add <issue> <depends-on>` creates a `blocks` edge, and
  `--json` returns the edge.
- **Cycles are refused:**

  ```
  {"error": "adding dependency would create a cycle", "schema_version": 1}   rc=1
  ```

  - `bd dep cycles` also exists.
  - Adding an edge twice is idempotent (`"status":"added"`).
  - `--deps` with a missing target is an error.
- **Ready set:**
  - `bd ready --json` lists `open` issues with no open `blocks` dependency.
  - `bd blocked --json` and `bd ready --explain --json` give the reasons.
  - **The default limit is 100**, so pass `-n 0`.
  - Observed lifecycle in the prototype:

  ```
  ready (all):              dd-0001-01
  after claim 01:           ready=[]
  after close 01 (merged):  ready=[dd-0001-10 dd-0001-11]
  after close 10:           ready=[dd-0001-11]
  after close 11:           ready=[dd-0001-12]
  ```

- **Blocking semantics, observed:**
  - An `in_progress` blocker still blocks.
  - A `deferred` issue drops out of ready, and its dependents stay blocked.
  - `reopen` puts the issue back into ready.
- **What Beads does not guard:**
  - `bd update --claim` and `--status in_progress` **succeed on a blocked issue**. Beads doesn't
    stop work starting early, so Drydock's scheduler has to.
  - Closing a blocked issue is refused (`cannot close blocked issue … use --force`, rc=1).
- **Status values:**
  - Built-in statuses are `open`, `in_progress`, `blocked`, `deferred`, `closed`, `pinned` and
    `hooked`.
  - Custom statuses are possible (`status.custom`).
  - Writes can be guarded with `--if-status`, `--if-assignee` and `--if-revision` (exit 13 on a
    mismatch). These are useful as idempotency checks.
- **Can the rich state machine live in SQLite? Yes.** Beads needs only the coarse status, so
  that `ready` and blocking behave correctly. Proposed mapping:

  | Drydock state (SQLite) | Beads status | Why |
  |---|---|---|
  | (imported, not yet claimed) / `ready` | `open` | shows up in `bd ready` |
  | `claimed` … `merge_queue`, `needs_human`, held | `in_progress` | out of ready; still blocks dependents |
  | `merged`, `cleaned` | `closed` (reason `merged <sha>`) | unblocks dependents = "dep merged to main" |
  | `reverting` (after a merged task's revert) | reopen → `in_progress` | re-blocks dependents (proposal; untested beyond `reopen`) |
  | `abandoned` | `deferred` | out of ready but **keeps blocking** dependents; `closed` would wrongly unblock them |

  - **C5 already double-checks.** Its "every dependency is merged to main" rule should still be
    checked against SQLite. Beads `ready` is then a pre-filter, not the source of truth.
  - **Owner tasks:** `assignee: owner` tasks show up in plain `bd ready`. Filter them with
    `--metadata-field drydock_assignee=agent`.
  - **Foreign issues:** issues that don't come from Drydock (for example from probes or manual
    `bd create`) also show up. Filter with `--has-metadata-key drydock_task_id`.

### 5. Programmatic use and cost

- **The CLI JSON surface is good enough to build on.**
  - Every command I used takes `--json`: `create`, `show`, `list`, `ready`, `blocked`,
    `dep add/list/remove`, `update`, `close`, `reopen`, `export`.
  - Errors come back as `{"error": …, "schema_version": 1}` with a non-zero exit.
  - Each release ships a **JSON contract corpus**, `beads_1.4.0_contract_corpus.tar.gz`. It has
    golden outputs for 17 core commands (`create`, `show`, `list`, `ready`, `dep_*`, `update`,
    `close`, `reopen`, `delete`, `count`, `error`, `version`). There is a flat form and an
    envelope form (`BD_JSON_ENVELOPE=1`).
  - Drydock can check its parser against that corpus on every version bump.
  - In 1.4.0 the JSON changes to these commands were mostly additive, such as a new `revision`
    field. Exit codes changed in places ("failures that used to exit 0").
- **The Go library is not a good fit.**
  - The module path is still `github.com/steveyegge/beads` and needs **Go 1.27.3**.
  - Its public storage API and the `backend/http` package are labelled **"EXPERIMENTAL — pin an
    exact version and re-run the conformance suite on every bump"** (CHANGELOG 1.4.0-rc.1).
  - Linking it would pull the Dolt engine into the `drydock` binary.
  - **Recommendation:** shell out to the pinned binary.
  - Later, `bd serve` (an HTTP API with six operations, also experimental) could remove the
    cost of starting a process per call.
- **Timing.** 20 sequential `bd ready --json` calls on a store of about 50 issues, on a 16-core
  host:

  ```
  total_ms=1130  min 53  median 55  p95 57  max 65 (ms)
  version: 17ms   show --json: 73ms   list --json: 70ms   create: 103ms
  ```

  - That is fine for a dispatcher that polls every few seconds.
  - A full import of 4 tasks plus the queries in the prototype takes about 4.7 s.
- **Concurrency:** see §1. Concurrent processes were safe. With only the dispatcher writing,
  there is no contention to worry about.

### 6. Version stability

**Releases in the last six months** (stable only; there are many RCs between them):

| Date | Release | Notes |
|---|---|---|
| 2026-07-04 | 1.1.0 | |
| 2026-07-26 | 1.1.2 | |
| 2026-08-11 | 1.2.1 | pulled |
| 2026-08-15 | 1.2.2 | |
| 2026-09-15 | 1.3.0 | in-place schema migration v53 → v66 on first open, plus an explicit **"Breaking changes"** list |
| 2026-09-30 … 11-04 | 1.3.1 – 1.3.4 | each with "Upgrade notes" |
| 2026-12-10 | 1.4.0 | **one-way** migration v66 → v74 (`bd migrate schema` needed; older bd is locked out), Dolt ≥ 2.6.0 for server mode, many changes to accepted flags and output |

- **1.3.0 breaking changes** included `bd update --status closed` now enforcing close policy and
  `bd search` now including closed issues.
- **Size of the 1.4.0 notes:** the 1.4.0-rc.1 changelog section alone is about 5,700 lines.
- **Cadence:** about one minor line every 1.5 months. Each carries behaviour changes that
  matter to scripts.
- **The 1.x line is not frozen.** Upgrades need a deliberate, backed-up step.
- **Repo stats** (GitHub API, 2026-12-17):
  - MIT licence, about 29.7k stars.
  - 1,880 open issues and PRs.
  - Created 2025-10-12; last push 2026-12-16.

## S1 exit criterion, applied

> If Beads can't cleanly hold the Drydock fields with a single writer, fall back to SQLite behind
> the same `Store` interface and keep Beads import/export for v2.

| Check | Result |
|---|---|
| All `tasks.yaml` fields representable | **Yes** (title/description native; other 11 in flat `drydock_*` metadata; `depends_on` → `blocks` deps) |
| Exact round-trip | **Yes** (`bd show --json`; avoid `--set-metadata`) |
| Filter by Drydock fields | **Yes** for scalar fields (`kind`, `assignee`, `milestone`, `risk`, `category`, `role_hint`); lists not needed |
| Dependency cycles rejected (coverage check backstop) | **Yes** |
| Ready set correct for Drydock's deps | **Yes** (with `closed` = merged) |
| Single writer safe | **Yes** (embedded; concurrent processes serialized in tests) |
| No pollution of the target repo or its remote | **Yes, only with** `--stealth --skip-agents --skip-hooks`, no Dolt remote, `DO_NOT_TRACK=1` |

**Proposed decision: keep Beads (pinned 1.4.0) behind the `Store` interface.** The criterion is
met. The concerns are operational rather than about the data model:

- the side effects of `init`
- telemetry
- a 163 MB binary
- churn

All four are handled by the constraints listed under "Store layout and invocation" below.

**Tripwire for the SQLite fallback.** Switch to the SQLite `Store` (keeping Beads import/export
for v2) if any of these happens:

- a pinned-version bump breaks the contract test and can't be fixed within a day
- Drydock starts to need list-field queries or transactions that span several issues
- `bd` ever changes the target repo despite these flags

Because Drydock's own SQLite already holds the real state machine, the fallback would replace
only about 6 Store methods and a 20-line ready-set query.

## Proposed `Store` interface (Go sketch)

```go
package store

// TaskSpec is what `drydock tasks import` reads from tasks.yaml.
type TaskSpec struct {
	ID          string   // "0001-05"
	Spec        string   // "specs/0001-drydock-v1"
	Title       string
	Kind        string   // code | spike | setup
	Assignee    string   // agent | owner
	Milestone   string
	Description string
	DependsOn   []string // task IDs
	Touches     []string // globs
	Acceptance  []string // AC ids
	Verify      []string // shell commands
	Risk        string
	Category    string
	RoleHint    string
	Spike       string   // tasks.yaml also has `spike:` (not in the C4 field list); keep it
}

// TaskStatus is the coarse status the store tracks. The full C5 state lives in Drydock's SQLite.
type TaskStatus string

const (
	StatusOpen       TaskStatus = "open"        // eligible if deps done
	StatusInProgress TaskStatus = "in_progress" // claimed..merge_queue, needs_human, reverting
	StatusDone       TaskStatus = "done"        // merged to main (Beads: closed)
	StatusShelved    TaskStatus = "shelved"     // abandoned; still blocks dependents (Beads: deferred)
)

type Task struct {
	TaskSpec
	Status   TaskStatus
	Revision string // for optimistic concurrency (bd --if-revision)
}

type ImportResult struct {
	Created, Updated, Unchanged []string
	DepsAdded, DepsRemoved      [][2]string
}

// Store is implemented by beadsStore (shells out to a pinned bd with --json)
// and, if the S1 tripwire fires, by sqliteStore.
type Store interface {
	// Import upserts tasks and reconciles depends_on. It never changes Status
	// of existing tasks. It fails on cycles.
	Import(ctx context.Context, tasks []TaskSpec) (ImportResult, error)
	Get(ctx context.Context, id string) (Task, error)
	List(ctx context.Context, f Filter) ([]Task, error) // Filter: Spec, Milestone, Assignee, Status
	// Ready returns open agent tasks whose deps are all Done. The dispatcher
	// still checks merged-to-main, touches overlap, slots and provider capacity.
	Ready(ctx context.Context) ([]Task, error)
	// SetStatus is guarded: it applies only if the current status == from
	// (bd --if-status); otherwise ErrConflict.
	SetStatus(ctx context.Context, id string, from, to TaskStatus, reason string) error
	Export(ctx context.Context, w io.Writer) error // JSONL, for backup / v2 migration
}
```

### Field mapping, Drydock to Beads

| Drydock (`tasks.yaml`) | Beads |
|---|---|
| `id` `0001-05` | issue id `dd-0001-05` (`--id`), plus `metadata.drydock_task_id` |
| spec dir | `metadata.drydock_spec` |
| `title` | `title` |
| `description` | `description` |
| `kind` | `metadata.drydock_kind` (Beads `issue_type` left as `task`; optionally `spike`/`chore` for display only) |
| `assignee` (agent/owner) | `metadata.drydock_assignee` (**not** Beads `assignee`, which `--claim` overwrites) |
| `milestone` | `metadata.drydock_milestone` |
| `depends_on` | `blocks` dependencies (`bd dep add dd-X dd-Y`) |
| `touches` | `metadata.drydock_touches` (array) |
| `acceptance` | `metadata.drydock_acceptance` (array) |
| `verify` | `metadata.drydock_verify` (array) |
| `risk` | `metadata.drydock_risk` |
| `category` | `metadata.drydock_category` |
| `role_hint` | `metadata.drydock_role_hint` |
| `spike` | `metadata.drydock_spike` |
| schema version | `metadata.drydock_v = 1` |
| C5 state | SQLite; Beads status via the mapping in §4 |

### Store layout and invocation

- **Location.** Put the store at `~/.local/share/drydock/beads/<owner>/<repo>/`.
  - That directory is a git dir that Drydock owns, initialised with `git init` and then
    `bd init -p dd --non-interactive --stealth --skip-agents --skip-hooks`.
  - **Never run `bd init` in the target repo or a worktree.** A spec note under "State
    locations" should say so.
- **Every call:** use the pinned binary
  (`~/.local/share/drydock/bin/bd-1.4.0`), with these settings:
  - `BEADS_DIR=<store>/.beads`
  - `DO_NOT_TRACK=1`
  - `BD_NON_INTERACTIVE=1`
  - `BD_NO_REMOTE_ADOPT=1`
  - `BEADS_ACTOR=drydock`
  - `--json`
- **Startup check:** `drydock doctor` checks `bd version`.
- **No migrations by agents.** Never set `BD_ALLOW_MIGRATE`, so schema migrations stay a manual
  operator step.
- **Write order on import:** upsert with `update --metadata` if the issue exists, otherwise
  `create --id … --metadata`. Then diff the edges from `dep list` and use `dep add` /
  `dep remove`.
- **Don't use `bd import` for re-imports.** It replaces whole rows, including `status`, guarded
  only by `updated_at`.
- **Prototype:** [`spikes/s1/beads-prototype.sh`](../../../spikes/s1/beads-prototype.sh) does
  exactly this.

## Gas Town comparison

**About Gas Town:**

- **What it is:** <https://github.com/gastownhall/gastown>, a Go CLI (`gt`) that coordinates
  20–30 coding agents on Beads.
- **Vocabulary:** Mayor (coordinator agent), Rigs (repos), Polecats (workers), Witness (per-rig
  health), Deacon (cross-rig patrol), Refinery (merge queue), Hooks (assignments), and
  formulas/molecules (TOML workflows tracked as beads).
- **Licence:** MIT.
- **Size:** about 19.1k stars, about 553 open issues and PRs, about 370 contributors.
- **Releases:** v1.0.0 2026-04-03 … v1.2.1 2026-06-06, then **no release in six months**.
- **Commit activity:** the last commits (2026-11-12) are dependency and security fixes.
- **Successor?** Activity seems to have moved to the sibling **Gas City**
  (<https://github.com/gastownhall/gascity>, v1.5.x, latest release 2026-12-16). Its README
  has a "Coming from Gas Town?" guide. That it is the successor is an inference; I found no
  deprecation notice.

**How the Refinery works.** Sources: the
[refinery patrol formula](https://github.com/gastownhall/gastown/blob/main/internal/formula/formulas/mol-refinery-patrol.formula.toml)
and [`internal/refinery/`](https://github.com/gastownhall/gastown/tree/main/internal/refinery).

- **The README describes** a Bors-style batch-then-bisect queue.
- **The code exists but isn't wired in.** `ProcessBatch` and `ProcessMRInfo` →
  `doMerge` in `internal/refinery/` are called only from `_test.go` files. I checked this with
  grep on the downloaded sources.
- **What actually runs** is an **LLM session in tmux** following that formula. It works
  serially, one branch at a time:
  1. A trial `git merge --no-ff` against the target. There is **no rebase**; rewriting a
     polecat's branch is forbidden.
  2. The configured lint, build and test commands.
  3. An optional LLM "quality review" that is measurement-only and **does not gate**.
  4. `merge --no-ff` and push, or `merge_strategy=pr` through the GitHub API.
- **Failures** go back to the polecat by mail.
- **Conflicts** become a new "resolve conflicts" bead that blocks the merge request and is handed
  to a fresh polecat. A `gt:merge-slot` bead serializes conflict resolution.

**How polecats work.** Source:
[polecat-lifecycle](https://github.com/gastownhall/gastown/blob/main/docs/concepts/polecat-lifecycle.md).

- They have three layers: a persistent identity, an ephemeral session, and a per-assignment
  sandbox. **The sandbox is only a git worktree.**
- **Security model:** polecats run "directly on the host… under the user's own UID, with full
  access to the host filesystem, network, and credentials"
  ([design doc](https://github.com/gastownhall/gastown/blob/main/docs/design/sandboxed-polecat-execution.md)).
  Container sandboxing is "Status: Proposal".
- **Agent presets** launch with `--dangerously-skip-permissions` and similar flags.
- **Supervision** is by agents: the Witness and Deacon nudge, respawn and clean up zombies.
  Gas Town's own docs describe three separate heartbeat stores.

| Drydock component | Gas Town counterpart | Verdict | Reasons |
|---|---|---|---|
| **Task store** | Beads, multi-writer (every agent runs `bd`) | **Adopt Beads (with this spike's constraints); borrow ideas** | Same tool. Drydock's single-writer rule is stricter and safer. Ideas to borrow: model a rebase-conflict resolution as its own task that `blocks` the original, and make the Slipway lock visible as a slot record. |
| **Dispatcher (C5)** | Mayor + `gt sling` + hooks + Witness/Deacon patrols; `scheduler.max_polecats` | **Build; borrow ideas** | Gas Town's state is spread across tmux, mail and heartbeats, and recovery is done by agents. Drydock needs a deterministic SQLite state machine with idempotency keys. Gas Town has no container sandbox, and C2 requires one. Ideas to borrow: keep identity, session and sandbox as separate layers; explicit stalled and zombie detection (stale-claim warnings at 2 h, critical at 6 h); respawn in the same worktree; a handoff note for a new session; a concurrency cap tied to provider limits. |
| **Merge queue (C8 Slipway)** | Refinery | **Build; borrow ideas** | The Refinery in use is an LLM following a prose recipe. It merges with `--no-ff` without rebasing, so it has no range-diff check that LGTMs still hold. Its batch and bisect code isn't wired in. Ideas to borrow: a fast path that skips re-checks when the PR was verified against the current main head; on a batch failure, retry once before blaming a PR (flaky tests); hand conflicts off as a blocking task; a post-merge proof (which Drydock already has as Shakedown). |
| **Review (C6)** | Optional single LLM score, does not gate | **Build** | Much weaker than the lens panel with blocking findings and LGTM policy. Ideas to borrow: run new lenses in measure-only mode to calibrate before they can block, and use score bands. |

Gas Town is not something Drydock should adopt wholesale:

- it runs on the host with no sandbox
- it needs tmux
- it is an LLM-patrol architecture
- its maintenance has slowed since the move to Gas City

## Risks

| Risk | Mitigation |
|---|---|
| Churn: three minor lines in six months, one-way schema migrations, behaviour changes in scripts | Pin the exact version and checksum. Bump deliberately: back up (`bd export`), run `spikes/s1/beads-prototype.sh` and the contract corpus, then run `bd migrate schema` by hand. Never set `BD_ALLOW_MIGRATE`. |
| Plain `bd init` commits agent files and takes over `core.hooksPath` in the target repo | Init only in Drydock's own store directory, with `--stealth --skip-agents --skip-hooks`. Add a `drydock doctor` check that the target repo has no `.beads/` and `core.hooksPath` is unset. |
| Telemetry on by default (to `gastownhall-eventsapi.com`); `SECURITY.md` says otherwise | Set `DO_NOT_TRACK=1` on every call. Keep that domain out of the egress allowlist. |
| A Dolt push would publish all issue history plus a `__dolt_remote_info__` branch to the target repo's remote | Local-only store. Set `BD_NO_REMOTE_ADOPT=1`. Never run `bd dolt push`. |
| `bd import` replaces rows wholesale, including status | Re-import with `update`/`create` plus dependency reconciliation, as in the prototype. |
| Beads doesn't stop a blocked issue being claimed | The dispatcher checks eligibility from SQLite. Beads `ready` is only a pre-filter. |
| 163 MB binary; about 55 ms per call | Acceptable. Install once into `~/.local/share/drydock/bin/`. Consider `bd serve` later. |
| Bus factor and project direction (Gas Town is quiet; Beads is driven by Gas City's needs) | Keep the `Store` interface narrow (6 methods) so the SQLite fallback stays cheap. |

**Version to pin:** `bd` **1.4.0**:

- tarball `beads_1.4.0_linux_amd64.tar.gz`
- sha256 `aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d`
- commit `98652e20e`

## Not verified or not determined

- **Lock implementation.** The concurrency result is empirical; I didn't read how the
  embedded-mode lock works.
- **Auto-push.** I don't know its exact default or interval when a Dolt remote is set. Drydock
  sets no remote, so this doesn't matter for the recommendation.
- **Release authenticity.** There is no signature or attestation; only the checksum was checked.
- **The `reverting` mapping.** The reopen-on-revert mapping was tested only as far as
  `bd reopen`. The full Shakedown revert flow was not run.
- **Gas Town:** whether the Refinery's batch code is reached through some indirect path that grep
  missed. I didn't look at Gas City's internals. The open-issue count includes PRs.
