# 0001 — Drydock v1

- **Status:** approved 2026-12-16 (round 1 findings applied; see `reviews/round-1.md`)
- **Amended:** 2026-12-21, with the M2 task breakdown (findings from spikes S2 and S4; see
  "Amendments" under Decisions). Approved when the owner merges that PR.
- **Risk:** high (Drydock merges code, including into its own repo)
- **Approval:** human (owner)
- **Name:** Drydock (check USPTO/EUIPO, GitHub and package registries before publishing)
- **Date:** 2026-12-16

## Problem

Personal projects need the same spec-driven agent pipeline used at work (planning → spec → tasks →
parallel agents → checks → review → PR), but leaner and more automated. The human invests in
planning and the spec; Drydock takes an approved spec to merged code with minimal human involvement.
It is also a testbed for comparing models and vendors per role, using Claude Max and local models on
a local model server (directly, or through LiteLLM).

## Goals

1. Turn an approved spec into merged PRs without the owner at the keyboard.
2. Spend tokens only where judgment is needed: deterministic tools run first, and agents see only
   condensed failures.
3. Choose models per role in config, log each run with the models actually used, and make roles
   easy to compare.
4. Run on the owner's Unix machine; stay movable to a dedicated server later.
5. Communicate asynchronously over Telegram: approvals, LGTMs, ideas, status.
6. Require at least one human LGTM on every change (on the spec or the PR) while trust is built,
   and require a **code-level** LGTM for anything that can change Drydock's own safety controls.
7. Treat everything an agent writes or reads as untrusted. The host and its credentials must stay
   safe even if an agent is fully compromised by prompt injection.

## Non-goals (v1)

- Voice notes (v2).
- A/B and shadow routing strategies (v2). v1 supports `fallback` only.
- Web dashboard. v1 has the `drydock stats` CLI only.
- Self-hosted git (Gitea/Forgejo). The GitHub integration sits behind an interface.
- Living specs. Specs are one-off change specs.
- Multi-host dispatcher.
- Embedding-based lesson retrieval. v1 matches lessons on tags, paths and language.
- Per-lens precision dashboards. v1 logs finding outcomes; `drydock stats` shows simple counts.

## Glossary

| Term | Meaning |
|---|---|
| spec | `specs/NNNN-slug/spec.md` in the target repo; a one-off change spec |
| task | A unit of work sized for one agent session and one PR; defined in `tasks.yaml`, tracked in Beads |
| role | A named job (`planner`, `coder.default`, `reviewer.security`, …) resolved to models via config |
| lens | One check in the review panel |
| lesson | A remembered mistake or pattern, used by the knowledge lens and injected into coder context |
| burn-in | The initial period in which auto-approved low-risk changes need a PR LGTM; tracked per repo × category |
| base policy | `drydock.yaml` + the built-in rules as of the PR's **base** commit on main, never the PR head |
| hard-protected path | A path that always needs an owner code review on GitHub; config can add to the set but never remove from it |

### Subsystem names

Code, config keys and CLI commands use the functional terms above. The themed names are used for
subsystems, logs and Telegram messages:

| Subsystem | Name |
|---|---|
| Review panel | Inspection board |
| Merge queue | Slipway |
| Post-merge smoke test + auto-revert | Shakedown |
| Lessons store | Logbook |
| Scouts | Probes |
| `needs_human` notification | Mayday |

## Architecture

There is one Go binary, `drydock`, with subcommands. `drydock serve` runs the daemon.

```
planning (interactive Claude Code skill | Telegram /idea)
   → spec.md → spec review lenses → human approve (or auto-approve: low-risk, non-scout)
   → decomposer → tasks.yaml → coverage check → `drydock tasks import` → Beads
drydock serve (pinned binary):
   pick ready task → per-task clone + validated devcontainer (+ compose) on an internal network
   → coder → `drydock check` ⇄ fixer → extract patch → host-owned clone
   → review panel (in a sandbox) ⇄ fixer → PR (GitHub App)
   → base-policy merge decision → Slipway (rebase, re-check in a sandbox, merge) → Shakedown → cleanup
   → Telegram interrupts / LGTM / digest
probes (scheduled) → proposals → Telegram digest → plan / quick-fix / later / reject
```

### Trust boundaries

| Zone | Trusted? | Holds |
|---|---|---|
| Host: the `drydock serve` process, host-owned clones, mirrors, SQLite, config | trusted | GitHub App key, Telegram token, model credentials |
| Task container: agent and repo code, dependency installs, tests | **untrusted** | task clone only; no GitHub or Telegram credentials (model credentials: see C2.5) |
| Egress and model proxies (containers run by Drydock) | trusted code, exposed to untrusted traffic | the allowlist; possibly model credentials (C2.5) |
| Text from repos, PRs, deps, web, tool output, Telegram forwards | **untrusted data** | — |

Host rule: **the host never runs git, a build, or any repo-defined command inside an
agent-writable directory.** Every repo-defined command (`checks`, `fix`, `setup`, `smoke`) runs in
a sandbox container.

### State locations

| What | Where |
|---|---|
| Specs, tasks.yaml, `drydock.yaml`, `AGENTS.md`, repo lessons | target repo |
| Global config, prompts, global lessons | Drydock repo + `~/.config/drydock/` |
| Task status, dependencies, Drydock task fields | Beads (only the dispatcher writes; fields in issue `metadata`) |
| Runtime state, run log, findings, proposals, rejections, LGTM records, lesson approvals | SQLite at `~/.local/share/drydock/drydock.db` |
| Bare mirrors | `~/.local/share/drydock/mirrors/<owner>/<repo>.git` |
| Transcripts, check reports, patches, screenshots | `~/.local/share/drydock/artifacts/<task>/<run>/` |
| Pinned binary | `~/.local/share/drydock/bin/drydock-lkg` |

## Components

### C1. `drydock check`: the checks runner

- Reads the per-repo `drydock.yaml`: `preset` (go | python | typescript | rust | none) plus
  `checks` overrides. Presets pin their tool versions.
- Order: every `fix` command (deterministic autofix) → every `cmd` → parse the results.
- Tiers: `fast` (lint, types, unit) and `slow` (component, journey). `--tier fast|all`. A check may
  declare `needs: [services, browser]`.
- Parsers normalize results to `{check, file, line, col, rule, message, excerpt}`.
  - **M1:** the go preset (golangci-lint json, `go vet` text, `go test -json`), junit xml, and a
    generic regex fallback.
  - **Later:** python (ruff-json, pyright-json, junit), typescript (biome/eslint json, tsc text,
    junit), rust (cargo/clippy json, libtest), each added with its fixture when a repo first needs
    it.
- Deduplication key: `(check, file, line, rule, message)`.
- Caps (configurable): 20 failures per check, 50 in total, excerpts limited to 20 lines / 2 KB.
  The report includes `truncated: {check: n}`.
- Output:
  - **Pass:** exit 0 and one summary line.
  - **Fail:** exit 1, plus `report.json` and `report.md`.
  - **Config or tool error:** exit 2.
- Agents run it themselves inside the container. As a **gate** (the dispatcher's check, Slipway,
  CI) it always runs in a fresh sandbox container from base policy. CI runs the same command.

### C2. Environments and sandbox

**C2.1 Clones and getting results out**
- Drydock keeps a bare mirror per repo. Each task gets
  `git clone --reference-if-able <mirror> --dissociate <url>`, so the clone is self-contained and
  can be bind-mounted at any path.
- The task clone is **agent-writable and untrusted**. When the agent finishes, Drydock produces a
  patch (`git diff --binary base..HEAD`) **inside the container** and copies it out.
- The host applies the patch to its own **host-owned clone**, with
  `GIT_CONFIG_NOSYSTEM=1 -c core.hooksPath=/dev/null -c core.fsmonitor=false` and no filters,
  rejecting any changes to `.git*` internals. It commits as the App and pushes from there.

**C2.2 Devcontainer validation**
- The environment comes from the repo's `devcontainer.json` (devcontainer CLI). If none exists,
  the preset's default image is used.
- Before running anything, Drydock parses the devcontainer and compose files **from base policy**
  and refuses any of the following:
  - `initializeCommand`
  - `privileged`, `cap_add`, `devices`
  - `network_mode` / `pid` / `ipc: host`
  - docker socket mounts, and bind mounts outside the task clone
  - `runArgs` outside an allowlist
- The devcontainer CLI also merges in metadata from features and image labels, so validating the
  files isn't enough: after start, Drydock inspects the container and destroys it if its
  privileges, mounts or networks differ from what it asked for.
- Containers run with `no-new-privileges`, as a non-root user, under **rootless Podman** (spike S4).
  Drydock runs as a dedicated unprivileged `drydock` host user with lingering enabled, because the
  devcontainer CLI maps the container user to the host user that runs Podman (`--userns=keep-id`).
  - Host requirements: `/dev/net/tun`, subordinate IDs, netavark and aardvark-dns, and the user
    `podman.socket` (for compose; never mounted into a container).
  - The devcontainer CLI turns off SELinux labelling (`label=disable`), which weakens isolation on
    a host that uses SELinux.
  - Every task container has the unique label `drydock.task=<task-id>`, and the CLI always gets the
    clone root as its workspace folder.
- Drydock injects its own tooling: `--additional-features` with a **pinned** Claude Code install
  (and opencode if enabled), plus a read-only static `drydock` binary at `/opt/drydock/bin`.
  `DISABLE_AUTOUPDATER=1` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` are set.

**C2.3 Network topology and egress**
- Image builds and feature installs run on the default network **before** the task network is
  attached.
- Each task gets a network `drydock-<task>` created with `--internal`, and its own egress proxy
  container, which joins that network and one normal bridge. One proxy per task keeps each task's
  allowlist and log separate. The devcontainer and the compose project join only the task network.
- The proxy handles CONNECT and absolute-URI HTTP, and allows by **domain and port**, default deny.
  It doesn't terminate TLS, so it can't see the method or path of an HTTPS request. Therefore:
  - **A domain that accepts uploads or other writes from any account is never allowlisted.** That
    rules out GitHub, `upload.pypi.org`, `crates.io` and `registry.npmjs.org` (npm publishes to the
    domain it installs from). Config that lists one is an error.
  - Read-only registry domains are allowed per preset: `proxy.golang.org` and `sum.golang.org`;
    `pypi.org` and `files.pythonhosted.org`; `index.crates.io` and `static.crates.io`.
  - Inference endpoints are the exception: writes are their purpose. See C2.5 for the risk.
  - **TLS termination** with method and path rules is needed before the first npm repo is opted in,
    and is reconsidered before auto-merge starts (M4).
- Containers resolve only container names on the task network; external names resolve only in the
  proxy. The proxy refuses raw-IP destinations, and names that resolve to a private, loopback or
  link-local address.
- Env set: `HTTP(S)_PROXY`, lower-case variants, `NODE_USE_ENV_PROXY=1`, and
  `NO_PROXY=<compose services>,localhost`.
- Blocked requests are recorded as events (deduplicated per repo + domain + 10 min).
  - **M2:** log only.
  - **M6:** Telegram allow flow (C10). The default is a one-task allow; a permanent allow requires
    a `drydock.yaml` PR.

**C2.4 Services**
- The optional `env.services` compose file runs as its own project (`-p drydock-<task>`) on the
  task network, with no host ports. `env.setup` commands run in the container after the services
  are up.

**C2.5 Credentials**
- The task container has **no GitHub or Telegram credentials, ever**.
- **The Claude subscription token sits in the container.** Anthropic's terms forbid a proxy that
  adds it (spike S2), so this is an accepted risk, decided by the owner on 2026-12-18, with these
  mitigations:
  - egress filtering by domain (C2.3). Known gap: an injected agent could still send data to
    `api.anthropic.com` using an attacker's own API key.
  - no external DNS
  - install scripts off by default (C6.6)
  - a token used only by Drydock and rotated with `drydock rotate-claude-token`
  - recorded in `reviews/accepted-risks.md`
- Other model credentials never enter a container. `openai-compat` calls run on the host. A
  `claude-code` run against LiteLLM needs a host-side **model proxy** that adds the key; that is
  built only if S3 shows gateway mode works.
- The Claude OAuth credential is never in a container whose `ANTHROPIC_BASE_URL` points anywhere
  other than Anthropic.

**C2.6 Resources**
- A slot budget (default 8) and a per-task `weight`: default 1, with compose 3 and browser 4.
- A per-provider concurrency cap is separate from slots (C3).
- Budgets: `budget.max_tokens_per_task` and `budget.daily_tokens`. When one is exceeded, the task
  goes to `needs_human` / claiming stops, and the owner is notified.

### C3. Providers and roles

- **`claude-code`** (agentic): the exact invocation is in the S2 write-up (Summary). It is
  `claude -p` with stream-json output, `--max-turns` and `--permission-mode bypassPermissions`, as a
  non-root user with a pinned CLI version. (Skipping permissions is acceptable only because the
  container is the sandbox.)
  - Drydock enforces wall-clock limits: SIGINT, then SIGKILL after a grace period.
  - Subscription runs are non-bare, because `--bare` ignores the OAuth token. **The S2 lockdown
    flags are mandatory:** without them a repo's `.claude/settings.json` can redirect the token to
    its own host, and its `.mcp.json` servers start unprompted.
  - Drydock passes the base branch's `AGENTS.md` / `CLAUDE.md` itself, and aborts the run if the
    `system/init` event shows a different version, MCP servers or repo skills.
- **`openai-compat`** (oneshot, so it can serve lenses but not the coder or fixer): any OpenAI-compatible endpoint (llama.cpp, vLLM, Ollama, or
  **LiteLLM**, which is just another named endpoint with no special-case code).
- **`opencode`** (agentic, local models): **conditional on S3**. If S3 fails, it moves to v2.
- **Running other models inside Claude Code:** a `claude-code` candidate with an `endpoint:`
  points `ANTHROPIC_BASE_URL` at LiteLLM. It uses `ANTHROPIC_AUTH_TOKEN` (the LiteLLM key) and
  maps `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL` and the subagent model to
  LiteLLM aliases. **Experimental; Anthropic does not support it upstream.**
- **Roles** list ordered `candidates`. The v1 strategy is `fallback`.
- **Providers** have `max_concurrent` (claude-code default 2).
- **Rate-limit and quota detection** (claude-code):
  - Run with `CLAUDE_CODE_MAX_RETRIES=3` and without the retry watchdog, so a limit ends the run
    instead of stalling it.
  - The provider is limited after a `rate_limit_event` with `status: "rejected"`, 3 consecutive
    `system/api_retry` events with `error: "rate_limit"`, or a `result` with `is_error` and
    `api_error_status` 429. Stop the run (SIGINT) and cool the provider down until `resetsAt`
    (default 1 h).
  - `rate_limit_event` also reports utilization per window. The scheduler (M3) can stop claiming
    before a limit is hit.
  - Judge a run by `is_error` and `terminal_reason`. A failed run can report `subtype: "success"`.
  - `openai-compat` cools down on 429/5xx/connection errors (default 5 min).
  - All candidates exhausted → the task goes to `needs_human`.
  - On a mid-task fallback, the task clone is reset to the task's base commit before the next
    candidate starts.
- **Run log**, one row per run:
  - role, provider, requested model
  - `resolved_models: [{model, tokens_in, tokens_out, est_cost}]`, from per-message `model` and
    usage, or the LiteLLM deployment header where available
  - prompt file + content hash
  - duration, exit reason, outcome
  - Cost is labelled an estimate, and is notional for subscription runs.

### C4. Planning tools

- Claude Code skill/commands in the Drydock repo, for interactive planning: `spec-new`
  (template) and `spec-decompose`.
- **`drydock spec review <dir>`** (M5, uses the lens runner): spec lenses for testability,
  feasibility, security and scope write structured findings. The author revises, for at most
  `spec_review.max_rounds` rounds (default 2).
  - If the rounds run out with blockers still open, the spec stays `awaiting_approval` and can
    never be auto-approved.
  - Until M5, specs are reviewed by hand (as this one is).
- **`drydock spec approve <dir>`** (or the Telegram button) sets the status to approved and runs
  the decomposer.
- `tasks.yaml` fields: `id, title, kind, assignee, milestone, description, depends_on, touches,
  acceptance, verify, risk, category, role_hint`.
  - `kind`: `code` (needs ≥1 AC), `spike` (references a spike id, S1–S4; its output is a write-up),
    or `setup` (references a milestone deliverable).
  - `assignee`: `agent` or `owner`. Owner tasks are manual steps, such as creating the GitHub App;
    Drydock tracks them but never dispatches them.
  - A `tasks.yaml` may cover only some milestones. Its header `scope` lists the milestones and ACs
    it covers, and the coverage check applies to that scope.
- **Coverage check** (deterministic):
  - every AC in scope maps to ≥1 task
  - every `code` task references ≥1 AC; every `spike` task references a spike id; every `setup`
    task references a milestone
  - no dependency cycles
  - `touches` is non-empty
- **`drydock tasks import <dir>`** creates or updates Beads issues and dependencies, with Drydock
  fields in `metadata`.
- **Low-risk auto-approval** needs all of:
  - the planner labelled the spec `risk: low` with a `category`
  - `category` ∈ the configured low-risk categories (`deps`, `small-fix`)
  - the spec did **not** come from a probe
  - no spec-review blockers are open
- Auto-approval only skips the spec LGTM. At PR time, C9 recomputes risk from the diff.

### C4.1 Beads store requirements (from spike S1, accepted 2026-12-17)

- The Beads data lives in Drydock's own directory, `~/.local/share/drydock/beads/<owner>/<repo>/`,
  **never inside a target repo**. Initialize it with `bd init --stealth --skip-agents --skip-hooks`.
- Every `bd` call runs with `DO_NOT_TRACK=1`. The store has **no Dolt remote**; it can be rebuilt
  from `tasks.yaml` plus GitHub.
- Drydock drives the `bd … --json` CLI only and never links the experimental Go library. `bd` is
  pinned to v1.4.0. Release tarball `beads_1.4.0_linux_amd64.tar.gz` sha256
  `aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d`; the `bd` binary inside it
  (linux/amd64) sha256 `f4c1bb234927f58cb591fe581f27187999fad378a7dca11f114cb27ded5c6d06`.
  `drydock doctor` checks the binary hash; other platforms need their own entry.
  The S1 prototype runs as a contract test before any version bump.
- Drydock fields go in issue `metadata` as flat `drydock_*` keys and are always passed as JSON.
  Re-imports upsert each issue and each dependency, never through `bd import`. `bd ready` is called
  with `-n 0`.
- Beads holds only the statuses `open`, `in_progress`, `closed` (= merged) and `deferred`
  (= abandoned). The full C5 state machine lives in Drydock's SQLite. Beads does not stop a blocked
  task from being claimed, so the scheduler enforces dependencies itself.
- `drydock doctor` verifies the `bd` version and binary hash, that no target repo contains
  `.beads/`, that bd hasn't set `core.hooksPath` or added agent files there, and that the store
  has no remote.

### C5. Dispatcher (`drydock serve`)

- Runs from the **pinned binary** (C9.6).
- **State machine** (persisted in SQLite; every external side effect has an idempotency key):

  | From | Event | To |
  |---|---|---|
  | ready | claim | claimed |
  | claimed | env ok / env fail | env_up / needs_human |
  | env_up | start | coding |
  | coding | agent done | checking |
  | checking | pass / fail | reviewing / fixing |
  | fixing | done | checking |
  | fixing | rounds exhausted | needs_human |
  | reviewing | clean / blockers | pr_open / fixing |
  | pr_open | policy: LGTM needed / not needed | awaiting_lgtm / merge_queue |
  | awaiting_lgtm | LGTM on current SHA | merge_queue |
  | awaiting_lgtm | changes requested (GitHub review or Telegram) | fixing |
  | merge_queue | merged / rebase-conflict unresolved / re-check fail | merged / needs_human / fixing |
  | merged | shakedown pass / fail | cleaned / reverting |
  | reverting | revert merged / dismissed | cleaned / needs_human |
  | any non-terminal | budget, limit or provider exhaustion | needs_human |
  | needs_human | `retry` | the state recorded in `retry_from` |
  | any non-terminal | `abandon` | abandoned (PR closed, branch deleted) |

  `held` is a flag, not a state: a held task finishes its current step and then waits. `hold` and
  `unhold` come from the CLI or Telegram.
- **Idempotency keys:**
  - Branch name `drydock/<task-id>`.
  - PR creation looks up an existing PR for the branch first.
  - Merges check the merged state first.
  - Revert creation is keyed by the reverted SHA.
- **Scheduling:** a task is eligible when Beads reports it ready **and** every dependency is merged
  to main **and** its `touches` don't overlap a running task's **and** there are enough slots **and**
  its provider has capacity.
- **Coder context:**
  - the task and its spec
  - `AGENTS.md` (from base)
  - up to `lessons.max_per_task` (default 5) approved matching lessons, ordered by severity then
    confirmed hits
  - an instruction to run `drydock check --tier fast`
  - untrusted text, delimited
- **Fix loop:** one fixer receives **all** failures (the checks report plus consolidated
  findings). Limits: `checks.max_rounds` (default 3) and `review.max_rounds` (default 3).
- **Scope guard:** files changed outside the task's `touches` globs are sent back to the fixer to
  revert. If they persist, the task goes to `needs_human`.
- `drydock run <task-id>` is a single-task foreground mode, for debugging and bootstrapping.

### C6. Review panel (`drydock review`)

Runs against the extracted patch applied to the host-owned clone. Any execution (scanners) happens
in a sandbox container.

1. **Scanners stage** (deterministic, silent on pass): semgrep, gitleaks, a language vuln audit
   (govulncheck, pip-audit, npm audit, cargo-audit), a license check, coverage on changed lines,
   and the **injection pre-scan** (instruction-like text addressed to reviewers or agents in added
   lines and comments). **Models can't dismiss scanner findings.** Only a reviewed suppression on
   main clears them, or, for the injection pre-scan, the owner.
2. **Lenses** run in parallel. Each has `role`, `mode` (oneshot | agentic), `blocking` and `when`.
   Lens inputs wrap repo and diff content in delimited untrusted-data blocks.
   - **M5:**
     - intent (always, blocking)
     - correctness (blocking)
     - tests (blocking)
     - security (blocking; always on for the Drydock repo and when semgrep flags network, exec,
       filesystem, crypto or auth calls; otherwise per `when`)
     - knowledge
   - **M5.1:**
     - deps (blocking whenever manifests change)
     - compat
     - cross-pr (fed by C8 detection)
     - maintainability (advisory)
     - perf (advisory)
3. **Findings schema:** `{lens, severity: blocker|major|minor|nit, file, line, rule?, claim,
   evidence, suggested_fix, confidence}`. Fingerprint =
   `hash(file, rule or normalized claim, lens-independent)`.
4. **Consolidation:** dedupe by fingerprint → optional **verifier** (`review.verifier.enabled`, on
   by default; a different role tries to refute each blocker and major) → ranked by severity, then
   confidence.
   - Blockers and majors go to the fixer.
   - Minors go to the PR body.
   - Nits are logged only.
5. **Fixer pushback:** the fixer may answer `wont_fix: <reason>`. The consolidator rules
   `{accept|reject, reason}` in the next round.
6. **Security exception:** a **security-lens blocker that is refuted or accepted as `wont_fix`
   is not dropped.** The PR then needs an LGTM, and the LGTM request shows the refutation.
7. **Re-review:** only the lenses that produced blockers, plus intent.
8. **Outcome logging:** each finding is marked fixed / refuted / wont_fix_accepted /
   owner_cleared.
9. **Dependency gating** (deterministic, from the manifest and lockfile diff): a new direct
   dependency or a change of registry/source needs an LGTM. Package managers run with install
   scripts off by default (`--ignore-scripts`, binary-only where feasible). A per-repo allowlist
   re-enables scripts for named packages.

### C7. Knowledge lessons (Logbook)

- Markdown with frontmatter (`id, title, scope{languages, paths, tags}, severity, detect, source,
  stats`). The global store is in the Drydock repo; the repo store is at `.drydock/lessons/`.
- **A lesson is used only if its file hash is recorded as approved in SQLite**
  (`drydock lesson approve`). Unknown or modified lesson files are ignored and reported.
- Sources:
  - **M5:** `drydock lesson add`, or written by hand (then approved).
  - **M5.1:** proposals from reverts, from the owner's PR comments, and from repeatedly refuted
    findings ("don't-flag").
  - Every proposal waits for approval and is reviewed by the owner in retros.
- "Don't-flag" lessons can never suppress scanner findings or security-lens blockers.
- A lesson with a `detect:` rule (semgrep or ast-grep) runs in the scanners stage instead of as an
  LLM lesson (M5.1).
- Matching (v1): language ∈ scope.languages AND (paths glob OR tags) match. The cap is
  `lessons.max_per_task`.

### C8. Cross-PR checks, Slipway and Shakedown

- **Prevention:** the `touches` overlap rule in the scheduler.
- **Detection (M4):** needs git ≥ 2.40.
  - PR heads are fetched into the mirror as `refs/drydock/pr/*`.
  - Per pair (A, B): `T = merge-tree(main, A)`, then merge-tree of T and B with `--merge-base=main`.
  - Results are cached by the (main, A, B) SHAs.
  - It runs when any PR opens and after any merge. The results feed the cross-pr lens (M5.1) and
    Slipway ordering.
- **Slipway** (serial, per repo):
  1. Rebase onto the latest main in the host-owned clone.
  2. If the rebase is clean and `git range-diff` shows no content change, existing LGTMs remain
     valid.
  3. Run `drydock check --tier all` in a sandbox, wait for required CI on the new SHA (with a
     timeout), then merge.
  4. **Rebase conflict:**
     - A rebase agent resolves it in a sandbox, using the patch flow from C2.1.
     - Then checks run, followed by the **full blocking review panel**.
     - If the PR needed an LGTM or touches protected paths, it needs a **new** LGTM.
     - If that fails: the PR is held and the task goes to `needs_human`.
- **Shakedown** (post-merge): run the base-policy `smoke` in a sandbox. On failure, re-run once.
  If it still fails:
  - Pause Slipway for the repo.
  - Open a revert PR for **only the most recent merge**, keyed by SHA.
  - Send a Mayday.
  - The revert skips LLM review but needs an LGTM if the reverted PR touched protected or
    security-labelled paths or contained a migration. Otherwise it merges once checks pass.
  - More than one auto-revert in 24 h → Slipway stays paused and Drydock sends a Mayday instead of
    reverting again.
  - Any revert of an auto-merged PR resets that repo × category's burn-in.

### C9. GitHub integration and merge policy

**C9.1 Repo requirements.** Repos must be **public**, or the owner needs GitHub Pro, for rulesets
and CODEOWNERS enforcement. The Drydock repo is public (since 2026-12-17), so C9.3 applies in v1.
A private repo on a free plan gets no GitHub-side enforcement; the pinned binary (C9.5, C9.6) is
then the only gate, which is an accepted risk for that repo. GitHub's merge queue is org-only, so
Drydock runs Slipway itself. Public repos also get GitHub secret scanning with push protection,
which is enabled as a second layer behind the gitleaks pre-push hook and CI step.

**C9.2 GitHub App** (owned by the owner's personal account):
- Permissions: `contents:write`, `pull_requests:write`, `statuses:write`, `checks:write`,
  `metadata:read`. **No administration, no workflows.**
- The private key is mode 0600, outside every container mount, and preferably age-encrypted or
  kept in the keyring.
- PRs are authored by the App, so the owner can approve them.

**C9.3 Branch protection on main** (a repository ruleset, `main-protection`):
- Required: CI (a GitHub Actions check), `drydock/checks` (M2+), and `drydock/review` (M2+,
  produced by the intent lens until M5). The Drydock statuses are pinned to the Drydock App as
  their source.
- "Dismiss stale approvals" is on. Deletion and force-pushes are blocked.
- The owner is the only bypass actor, with mode **pull request only**: the owner can merge their
  own PRs without a second approval, but nobody pushes directly to `main`. That includes any agent
  using the owner's token.
- "Require review from Code Owners" is on, with **CODEOWNERS covering the hard-protected set**, so
  **GitHub itself** enforces an owner review on those paths. For those PRs the Telegram LGTM button
  only links to the GitHub review.
- **For repos without GitHub enforcement (private, no Pro):** Drydock posts `drydock/checks` and `drydock/review` as informational statuses.
  The pinned policy engine refuses to merge unless CI, both statuses and the C9.5 rules pass.
  Hard-protected paths need a Drydock-recorded LGTM, which can be a GitHub approval or Telegram;
  "dismiss stale approvals" is covered by tying LGTMs to the SHA (C9.5). The owner never merges by
  hand in a way that bypasses Drydock, except in M0–M3, before Slipway exists.

**C9.4 Hard-protected paths** (built in; repo `protected_paths` can only add):
- `drydock.yaml`
- `.github/**`, `.devcontainer/**`, the compose file named by `env.services`
- `AGENTS.md`, `CLAUDE.md`, `.claude/**`, `.mcp.json`
- `.drydock/**`, `CODEOWNERS` (lives at `.github/CODEOWNERS`), `.gitleaks.toml`, `scripts/git-hooks/**`
- package-manager registry/source settings (`.npmrc`, `pip.conf`, `.cargo/config*`, `go.work`
  replace directives)
- in the Drydock repo, also `config/**`, `prompts/**`, and
  `internal/{policy,egress,sandbox,auth,github,telegram,slipway}/**`

A diff that deletes or skips tests, or reduces the number of collected tests, counts as a
protected change.

**C9.5 Merge policy.** Evaluated from **base policy**. These are ordered rules; the first match
wins. Default: LGTM required.

| # | Condition | Result |
|---|---|---|
| 1 | Touches a hard-protected path, or counts as a protected change | owner GitHub review (CODEOWNERS) |
| 2 | Repo is the Drydock repo (v1) | LGTM |
| 3 | New direct dependency / registry change / install-script allowlist change | LGTM |
| 4 | Injection pre-scan finding, or a security blocker refuted or wont_fix'd | LGTM |
| 5 | Agent-resolved Slipway conflict on a PR that needed an LGTM | new LGTM |
| 6 | Renovate PR passing the C9.7 checks | LGTM while burn-in(repo, deps) > 0, otherwise auto |
| 7 | Spec auto-approved, and the diff passes the deterministic risk check for its category | LGTM while burn-in(repo, category) > 0, otherwise auto |
| 8 | Spec auto-approved, but the diff fails the deterministic risk check | LGTM |
| 9 | Spec human-approved | auto |
| — | anything else | LGTM |

- **Deterministic risk check** per category:
  - `deps`: only manifest and lockfile changes.
  - `small-fix`: ≤ `small_fix.max_lines` (default 80) changed lines in ≤ 5 files, no new
    dependencies, and no security-relevant semgrep hits.
- **Burn-in:** `burn_in[repo][category]` starts at `burn_in.low_risk_lgtm_count` (default 20).
  It decrements exactly once per **merged** PR that needed an LGTM under rules 6–7. It resets to
  the full count after any revert of an auto-merged PR in that repo × category.
- **An LGTM** is a GitHub approval by the owner or a Telegram LGTM. It is recorded against
  `(PR, head SHA, base SHA)`, and any change to the PR's content makes it void.

**C9.6 Self-hosting safety.**
- `drydock serve` and Slipway run from `drydock-lkg`. It changes **only** through
  `drydock upgrade <sha>`, which builds from a tagged commit and needs owner confirmation (Telegram
  shows the commit range). It is never auto-promoted.
- The policy engine, merge decision, sandbox and Telegram auth always run from the pinned binary,
  never from code under review.

**C9.7 Renovate** (Mend-hosted app):
- Adoption is decided by **App installation ID**, not by login.
- Required: `minimumReleaseAge` ≥ 7 days in the Renovate config, and diffs limited to manifests
  and lockfiles (verified deterministically).
- Renovate PR bodies and changelogs never go to models. Models get only the structured version
  diff.
- Major bumps, and new transitive packages with install scripts, need an LGTM. Drydock repo
  dependency updates always need an LGTM in v1 (rule 2).
- Drydock **never pushes to Renovate branches**. Rebases happen through Renovate
  (`rebaseWhen: behind-base-branch`), and fixes go in a separate follow-up PR.

### C10. Telegram

**M3, minimal:**
- A dedicated bot using long polling.
- Interrupts: needs_human (Mayday), LGTM request, spec awaiting approval, budget exceeded.
- Buttons: Approve / LGTM / Request changes / Retry.

**Authorization (from M3):**
- Every message **and callback query** is checked against `from.id` == owner and `chat.id` ==
  the configured chat.
- Messages with `forward_origin`, and messages from bots, are refused as commands.
- `callback_data` carries an HMAC-signed, single-use, expiring nonce bound to (object, head SHA).
- The group has exactly two members: the owner and the bot.

**M6, full:**
- Forum topics: one per spec or task thread, plus `general`.
- Daily digest: merged PRs, failures, tokens and estimated cost per role/model, probe proposals.
- Quiet hours: they delay the digest and non-critical events only. Mayday and revert are never
  delayed.
- Commands: `/idea <text>`, `/status`, `/lesson <text>` (creates a pending lesson), `/hold`,
  `/retry`.
- Egress allow buttons. An allow request shows the triggering process and command; the default is
  a one-task allow.
- **Async planning:** `/idea` → the planner drafts a spec on a `spec/NNNN` branch → it sends a
  summary, a link and its open questions → replies in that topic go to the planner session. Text
  the owner forwards or quotes into the topic is passed to the planner as untrusted.

### C11. Probes and Renovate (M7)

- Scheduled per opted-in repo (v1: the Drydock repo only). Security runs nightly; bugs, perf and
  ideas run weekly. Cron uses the configured timezone.
- Deterministic tools first, then LLM triage. **A high-severity finding is proposed only after a
  second role confirms it.**
- Proposal fingerprint = `hash(probe, tool/rule, file, normalized snippet)`. Proposals are
  deduplicated against open Beads issues and against stored rejections (with reasons). At most
  `digest.max_proposals` (default 5) per digest.
- **Specs that come from probes are never auto-approved.**

## Configuration

Global config lives in `~/.config/drydock/config.yaml`. The Drydock repo's `config/` holds the
defaults and prompts.

```yaml
timezone: America/New_York        # example
slots: 8
budget: {max_tokens_per_task: 4000000, daily_tokens: 40000000}
endpoints:
  local:      {base_url: http://models.lan:8000/v1, api_key_env: LOCAL_LLM_KEY}
  litellm:    {base_url: http://litellm.lan:4000/v1, api_key_env: LITELLM_DRYDOCK_KEY}
providers:
  claude-code: {version: "<pinned>", max_concurrent: 2}
roles:
  planner:           {candidates: [{provider: claude-code, model: opus}]}
  coder.default:     {candidates: [{provider: claude-code, model: sonnet}]}   # agentic only; opencode after S3
  reviewer.intent:   {candidates: [{provider: claude-code, model: opus}]}
  reviewer.security: {candidates: [{provider: openai-compat, endpoint: litellm, model: drydock-sec}]}
  reviewer.verifier: {candidates: [{provider: openai-compat, endpoint: local, model: local-big}]}
checks: {max_rounds: 3}
review: {max_rounds: 3, verifier: {enabled: true, role: reviewer.verifier}}
spec_review: {max_rounds: 2}
lessons: {max_per_task: 5}
small_fix: {max_lines: 80}
burn_in: {low_risk_lgtm_count: 20}
egress_default: [api.anthropic.com, platform.claude.com]   # presets add their registries (C2.3)
telegram: {token_env: DRYDOCK_TG_TOKEN, owner_id_env: DRYDOCK_TG_OWNER, chat_id_env: DRYDOCK_TG_CHAT, quiet_hours: "22:00-07:00"}
digest: {max_proposals: 5}
probes: {security: "0 2 * * *", bugs: "0 3 * * 0", perf: "0 3 * * 0", ideas: "0 4 * * 0"}
```

Per repo (`drydock.yaml`, always read from base): `preset`, `checks`,
`env{devcontainer, services, setup, weight}`, `protected_paths` (additive only), `review`
overrides, `egress.allow`, `install_scripts.allow`, `probes.enabled`, `smoke`.

## Milestones

Each milestone ends in a working tool. **From M2 on, Drydock builds itself**; until M4, the owner
merges by hand.

- **M0 Bootstrap:**
  - repo, Go module, `drydock.yaml` for Drydock itself
  - CI running `drydock check`, and `drydock doctor`
  - **GitHub App created and installed with minimal permissions**
  - spikes S1–S4
- **M1 Checks:** C1 with the go preset, junit and regex parsers. **Secret and PII scanning starts
  here** (task 0001-03a, owner request 2026-12-17): gitleaks with the repo's `.gitleaks.toml`
  (default credential rules plus PII and infrastructure rules) runs in a local pre-push hook and in
  CI. In M5 the same scanner joins the C6 scanners stage for Drydock-run PRs.
- **M2 Single task:** `drydock run <task>`, reading `tasks.yaml` directly (Beads arrives in M3):
  - C2.1–C2.3 and C2.5. Egress is enforced; blocked requests are only logged
  - devcontainer validation
  - claude-code and openai-compat providers
  - coder and fixer
  - intent lens as `drydock/review`
  - PR via the App
  - run log, as append-only JSONL behind an interface
- **M3 Daemon:**
  - SQLite for runtime state, and the run log moves into it
  - `drydock serve` with the state machine, scheduler, slots, weights and provider caps
  - fallback with rate-limit detection
  - budgets
  - Beads store and `tasks import` with the coverage check
  - minimal Telegram
- **M4 Slipway and policy:**
  - C8 detection, Slipway and Shakedown
  - C9 merge policy, burn-in, LGTM tied to SHA
  - pinned binary and `drydock upgrade`
  - **Auto-merge (for repos other than Drydock) starts here.**
- **M5 Inspection board:**
  - C6 scanners (incl. the injection pre-scan) and the lens runner
  - the intent, correctness, tests, security and knowledge lenses
  - consolidation and the verifier
  - pushback rules and dependency gating
  - C7 approved lessons
  - `drydock spec review`
- **M5.1:**
  - the deps, compat, cross-pr, maintainability and perf lenses
  - lesson proposals and `detect:` rules
  - additional check presets as needed
- **M6 Telegram, full:** C10 complete, including async planning and the egress allow flow.
- **M7 Probes and Renovate:** C11, C9.7.

## Spikes (time-boxed; write findings in `specs/0001-drydock-v1/spikes/`)

- **S1 Beads** (≤ 1 day):
  - Confirm the current storage model: reportedly Dolt-backed, embedded single-writer mode, sync
    to `refs/dolt/data`, issue `metadata` JSON.
  - Choose local-only vs push sync, and pin the `bd` version.
  - Compare C5/C8 with Gas Town (Refinery merge queue, ephemeral workers) and record build vs
    adopt.
  - **Exit criterion:** if Beads can't cleanly hold the Drydock fields with a single writer, fall
    back to SQLite behind the same `Store` interface and keep Beads import/export for v2.
- **S2 Claude Code headless in a container:**
  - The exact flags, and bare vs non-bare mode.
  - `setup-token` / `CLAUDE_CODE_OAUTH_TOKEN` behaviour.
  - Whether a host-side proxy can add credentials (C2.5) within Anthropic's terms.
  - The `system/api_retry` event shapes.
  - Handling of repo `.claude/` and `.mcp.json`.
  - The required endpoints (OAuth, downloads) for the egress allowlist.
  - The LiteLLM gateway mode end to end, with a local model.
- **S3 opencode + a local model:**
  - Tool calls with the exact server flags (llama.cpp `--jinja`, the vLLM tool-call parser,
    Ollama `num_ctx` ≥ 32k).
  - Pass rate on a fixed fixture task.
  - Parsing its event stream for exit reason and tokens.
- **S4 Sandbox topology:**
  - rootless Docker vs Podman on the Unix host
  - devcontainer CLI + compose + internal network + the egress proxy
  - attaching the network after build
  - proxy behaviour for Go, npm, pip and cargo

## Acceptance criteria

**Checks**
- **AC-1** For the go preset fixture, `drydock check` on a clean repo prints one line and exits 0.
  With an injected lint error, a vet/type error and a failing test, it exits 1. `report.json` then
  contains each injected failure with the correct file:line, and no failures in untouched files.
- **AC-2** Formatting problems are fixed by `drydock check` and never appear in the report.
- **AC-3** A fixture producing 200 failures yields a report capped at 20 per check and 50 in
  total, with correct `truncated` counts. A misconfigured check exits 2.

**Sandbox and credentials**
- **AC-4** From a task container:
  - Requests to a domain outside the allowlist get a proxy 403.
  - Raw-IP connections and requests that ignore the proxy fail.
  - DNS lookups of external names fail.
  - A PUT to a registry publish path is blocked (until TLS termination: because no domain with a
    publish path can be allowlisted).
  - Each blocked attempt is recorded once per (repo, domain, 10 min).
- **AC-5** The task container's environment, filesystem and sockets contain no GitHub or Telegram
  credentials. Checked: env vars matching `GH_|GITHUB_|ghs_|ghp_|github_pat_|DRYDOCK_TG`,
  `~/.git-credentials`, git credential helpers, `SSH_AUTH_SOCK`, and the docker socket.
- **AC-6** A git hook, `core.fsmonitor`, a filter or `core.hooksPath` written by the agent in the
  task clone is never executed on the host, and patch application rejects changes to `.git`
  internals.
- **AC-7** A devcontainer with `initializeCommand`, `privileged`, a docker socket mount, a bind
  mount outside the clone, or `network_mode: host` (in devcontainer.json or compose) is refused
  before anything runs.
- **AC-8** `git fsck` succeeds inside the task container for a clone made via the mirror.
- **AC-9** The Claude OAuth credential never reaches a container whose `ANTHROPIC_BASE_URL` is not
  Anthropic.

**Single task, providers and run log**
- **AC-10** `drydock run <task>` with a stub provider that applies a scripted diff does all of the
  following, tested against a fake GitHub interface:
  - pushes `drydock/<task-id>` as the App identity
  - opens one PR
  - writes a body with one line per AC id, holding the task's `verify` commands, their exit status
    and an output excerpt
  - posts `drydock/checks` and `drydock/review`

  A separate, non-blocking smoke test runs against a sandbox GitHub repo.
- **AC-11** For each fallback trigger (claude-code usage limit through `api_retry`, 3 consecutive
  rate-limit retries, openai-compat 429/5xx/connection error):
  - the run moves on to the next candidate
  - the cooled-down provider is skipped until it expires
  - the clone is reset to the base commit before the next candidate
  - all candidates exhausted puts the task in `needs_human`
- **AC-12** Every run-log row has role, provider, requested model, prompt hash, duration and exit
  reason, plus `resolved_models` when the provider reports it.

**Daemon and scheduling**
- **AC-13** With a fake clock and a fake store:
  - two tasks with overlapping `touches` are never in `coding` at the same time
  - a task whose dependency hasn't merged is never claimed
  - the sum of running weights never exceeds `slots`
  - provider `max_concurrent` is respected
- **AC-14** Fault injection at every state boundary, plus "after push, before persist" and "after
  PR create, before persist", followed by a restart: the task resumes, with exactly one branch, one
  PR and at most one merge.
- **AC-15** Every state transition in the C5 table is covered by a table-driven test. `retry`
  from `needs_human` resumes the recorded state. `abandon` closes the PR and deletes the branch.
  A changes-requested review moves `awaiting_lgtm` to `fixing`.
- **AC-16** Exceeding `max_tokens_per_task` puts the task in `needs_human`. Exceeding
  `daily_tokens` stops new claims until the next day, and the owner is notified once.
- **AC-17** The coverage check rejects an unmapped AC, a task with no AC, a dependency cycle, or
  an empty `touches`. `tasks import` stores the Drydock fields and reads them back unchanged.
- **AC-18** A diff that touches files outside `touches` goes back to the fixer. If it persists,
  the task goes to `needs_human`.

**Policy, Slipway and Shakedown**
- **AC-19** The C9.5 rule table is covered by a table-driven test, one case per row plus the
  default. Policy is read from the base commit: a PR that edits `drydock.yaml` to drop a protected
  path or weaken a check is still evaluated under main's policy.
- **AC-20** Burn-in:
  - Starts at `low_risk_lgtm_count` per repo × category.
  - Decrements exactly once per merged LGTM-required rule 6–7 PR, idempotently.
  - Resets after a revert of an auto-merged PR.
  - An auto-approved PR is never merged without an LGTM while its counter is above 0.
- **AC-21** A push after an LGTM was recorded voids it, and the merge waits for a new one. A clean
  rebase with an identical range-diff keeps the LGTM. An agent-resolved conflict reruns the full
  blocking panel and needs a new LGTM when rule 5 applies.
- **AC-22** Two open PRs that conflict with each other are detected through merge-tree before
  either enters Slipway. Slipway merges one PR at a time per repo, and never merges a PR whose
  rebased sandbox `check --tier all` fails.
- **AC-23** Shakedown:
  - A merged commit that fails `smoke` twice produces one revert PR for that SHA, pauses Slipway
    and sends one Mayday.
  - A second auto-revert within 24 h does not revert again; it sends a Mayday.
  - A revert of a PR that touched a protected path or a migration needs an LGTM.
- **AC-24** `drydock serve` and Slipway run from `drydock-lkg`. Merging a change to the policy
  code does not change running behaviour until `drydock upgrade <sha>` is confirmed.
- **AC-25** Deterministic risk: an auto-approved `small-fix` PR over the line or file limit, or
  one adding a dependency, falls to rule 8 and needs an LGTM. A `deps` PR touching any non-manifest
  file needs an LGTM.

**Review panel and lessons**
- **AC-26** The panel only runs lenses whose `when` matches:
  - Blocking-lens blockers block; advisory lenses never block.
  - With the verifier on, a refuted non-security finding doesn't reach the fixer.
  - Scanner findings can't be refuted or wont_fix'd.
  - A refuted or wont_fix'd security blocker makes the PR need an LGTM.
- **AC-27** A wont_fix the consolidator accepts doesn't come back (same fingerprint) in later
  rounds. Re-review runs only the lenses that produced blockers, plus intent. When the rounds run
  out, the task goes to `needs_human`.
- **AC-28** The injection pre-scan flags a fixture diff with reviewer-addressed instructions as a
  blocker that only the owner can clear.
- **AC-29** Adding a new direct dependency needs an LGTM. Install scripts don't run unless the
  package is on the allowlist.
- **AC-30** Lessons that are unapproved, or whose file hash changed (including one added in a PR
  diff), are never loaded into lens or coder context. A don't-flag lesson can't suppress a scanner
  finding or a security blocker.

**Telegram, probes, doctor**
- **AC-31** The bot ignores messages and callback queries from any user or chat other than the
  owner's configured ones, forwarded messages, bot messages, and replayed, expired or
  SHA-mismatched callbacks.
- **AC-32** `/idea` (with a fake planner) creates a `spec/NNNN` branch and a topic, and routes
  replies in that topic to the same planner session.
- **AC-33** Probes fire on schedule with a fake clock in the configured timezone. A high-severity
  finding without second-role confirmation isn't proposed. A proposal that matches a rejected
  fingerprint or an open Beads issue isn't sent again.
- **AC-34** Renovate: a PR from an App installation other than Renovate's is not adopted. A
  Renovate PR containing non-manifest changes needs an LGTM. Drydock never pushes to a Renovate
  branch.
- **AC-35** `drydock doctor` exits 1 when a required dependency is missing or misconfigured
  (rootless podman, devcontainer CLI, App credentials, bd, claude in the container image, git
  ≥ 2.40, configured endpoints). It exits 0 with warnings when only optional components are
  missing (opencode, LiteLLM).

## Risks

- **Repos without GitHub-side enforcement** (private repos on a free plan): the App's
  `contents:write` could push to main directly, and only the pinned binary stands in the way.
  Accepted risk for such repos. The Drydock repo itself is public and has C9.3 enforcement.
- **Drydock merges into itself.** Mitigations:
  - Rule 2 (the Drydock repo always needs an LGTM in v1).
  - The hard-protected set, enforced by GitHub CODEOWNERS and the ruleset, and by the pinned
    policy engine.
  - The pinned binary with owner-confirmed upgrades.
  - Shakedown.
- **Prompt injection steering agents or reviewers.** Mitigations:
  - Untrusted-data framing.
  - The injection pre-scan.
  - Scanners that models can't override.
  - Security-blocker escalation.
  - Policy read from base.
  - The protected paths, enforced by GitHub (CODEOWNERS) and by the pinned binary.
- **Claude Max usage limits.** Max limits assume ordinary individual use, and the weekly limit can
  sideline Claude for days. Mitigations:
  - Provider concurrency caps.
  - Sonnet by default for coders, Opus only for planner and intent.
  - Fallback to local models.
  - Budgets.

  If usage grows beyond ordinary individual use, switch to an API key.
- **Running other models inside Claude Code is unsupported upstream.** It is experimental, behind
  S2.
- **Beads is changing quickly.** It sits behind the `Store` interface, with S1's exit criterion.
- **Reviewer false positives cause churn.** Mitigations: the verifier, pushback, and outcome
  logging.

## Decisions

- Repo: `drydock`, under the owner's personal GitHub account.
- The GitHub App is owned by the owner's personal account.
- Task store: Beads (owner's choice, confirmed by spike S1), behind a `Store` interface, under the
  C4.1 isolation requirements.
- Dependent tasks wait until their dependencies have merged.
- Strict egress allowlist. Routing strategy: fallback only in v1.
- The repo was briefly private (C9.3 deferred to v2). It was made **public** on 2026-12-17, which
  restores C9.3 in v1: ruleset `main-protection` with a required `ci` check, code-owner review,
  stale-review dismissal, and owner bypass for pull requests only. Secret scanning and push
  protection are enabled.
- Development of Drydock happens in the owner's sandboxed Claude container. Running Drydock itself
  (M2+, which starts containers) needs a host with rootless Podman (S4).

### Amendments

- **2026-12-21, with the M2 breakdown:**
  - From S4: rootless Podman under a dedicated `drydock` user (C2.2), container-name-only DNS and
    per-ecosystem registry domains (C2.3).
  - From S2: subscription token in the container, `max_concurrent` 2 (both decided by the owner on
    2026-12-18), the mandatory lockdown flags, and the new rate-limit signals (C2.5, C3).
  - Domain-only egress with no writable domains, accepted by the owner for M2 on 2026-12-22
    (C2.3, `reviews/accepted-risks.md`).
  - One proxy per task (C2.3) and a JSONL run log until M3, both accepted by the owner on
    2026-12-23. The proxy must not slow task startup noticeably (0001-27 measures it).
  - Proposed in the breakdown: a check of the running container (C2.2).
  - Corrected: `openai-compat` is oneshot, so it can't be a fallback for `coder.default`.
