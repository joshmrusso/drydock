# Spec review: round 1 (2026-12-16)

There were four lenses, run as parallel agents. Testability and scope ran on Sonnet; feasibility
(with web verification) and security ran on Opus. That produced 56 findings. Disposition key:
**A** = accepted as suggested, **M** = accepted with changes, **D** = deferred, **R** = rejected.

## Security (15)

| # | Sev | Finding | Disp. | Where |
|---|---|---|---|---|
| SE1 | blocker | The host runs git inside the agent-writable clone, so hooks or fsmonitor could execute on the host | A | C2.1, trust boundaries, AC-6 |
| SE2 | blocker | Repo devcontainer/compose files can reach the host (initializeCommand, socket, privileged) | A | C2.2, AC-7; rootless runtime → S4 |
| SE3 | blocker | Policy lives in an agent-editable file, and the protected set is incomplete | A | base policy, C9.4, AC-19 |
| SE4 | blocker | Self-modification and the undefined pinned binary | A | C9.6, rule 2, AC-24 |
| SE5 | blocker | Model token in the container; exfiltration through registries/DNS | M | C2.3, C2.5. The credential-injecting proxy depends on S2; otherwise an accepted risk with mitigations |
| SE6 | blocker | LGTM isn't tied to a SHA; the rebase agent bypasses review | A | C8 Slipway, C9.5 rule 5, AC-21 |
| SE7 | major | Statuses are self-posted and protected paths are enforced only by Drydock | A | C9.2, C9.3 CODEOWNERS |
| SE8 | major | A human-approved spec means no code review; injection into reviewers | M | Untrusted framing, injection pre-scan, security lens always on for Drydock. Rule 2 covers the Drydock repo; other repos keep spec-only approval (owner decision) |
| SE9 | major | The verifier or consolidator can dismiss security blockers | A | C6.1, C6.6, AC-26 |
| SE10 | major | Renovate auto-merge supply-chain risk | A | C9.7, AC-34 |
| SE11 | major | Agents adding dependencies; install scripts | A | C6.9, rule 3, AC-29 |
| SE12 | major | Lessons/AGENTS.md editable through a PR become a lasting injection channel | A | C7 hash approval, C9.4, AC-30 |
| SE13 | major | An LLM risk label decides whether code is reviewed; the burn-in counter never resets | A | Deterministic risk check, burn-in per repo × category with reset, probes never auto-approved |
| SE14 | minor | Telegram auth gaps (callbacks, forwards, replay) | A | C10 authorization, AC-31 |
| SE15 | minor | Auto-revert abuse and loops | A | C8 Shakedown, AC-23 |

## Feasibility (14)

| # | Sev | Finding | Disp. | Where |
|---|---|---|---|---|
| F1 | blocker | `clone --reference` alternates break in containers | A | C2.1 mirror + `--dissociate`, AC-8 |
| F2 | major | Claude Code → LiteLLM needs AUTH_TOKEN and model maps; unsupported upstream; OAuth leak risk | A | C3, C2.5, AC-9 |
| F3 | major | Headless invocation details (permission mode, --verbose, no wall-clock flag, bare mode) | A | C3 baseline, S2 |
| F4 | major | Max limits and the ordinary-use clause | A | Provider caps, Sonnet coder default, Risks |
| F5 | major | Internal network can't reach a host proxy; plain-HTTP endpoints; devcontainer network injection | A | C2.3 topology, S4 |
| F6 | major | GitHub can't count a Telegram LGTM; Pro needed for private repos | A | C9.1, C9.3 |
| F7 | major | Rate limits show up as internal retries (`api_retry`) | A | C3 detection, AC-11 |
| F8 | minor | Beads is Dolt-based now, with a `metadata` field; Gas Town overlaps | M | S1 rewritten. Claims to confirm in the spike |
| F9 | minor | merge-tree pairwise details, git ≥ 2.40 | A | C8 detection |
| F10 | minor | A run uses several models | A | `resolved_models` list |
| F11 | minor | The devcontainer feature installs the latest version; tooling injection | A | C2.2 |
| F12 | minor | opencode needs server tool-call flags | A | S3 |
| F13 | minor | Renovate stops managing branches others push to | A | C9.7 |
| F14 | minor | The parser set is large; "exactly three" is brittle | A | C1 phasing, AC-1 |

## Testability (15)

| # | Sev | Finding | Disp. | Where |
|---|---|---|---|---|
| T1 | blocker | State machine transitions undefined | A | C5 table, AC-15 |
| T2 | major | Crash-resume kill point unspecified | A | AC-14 |
| T3 | major | Shakedown has no AC | A | AC-23 |
| T4 | major | Merge policy table overlaps and is incomplete | A | C9.5 ordered rules, AC-19 |
| T5 | major | AC-3 depends on live GitHub; "evidence" undefined | A | AC-10 |
| T6 | major | Caps and dedupe unquantified | A | C1, AC-3 |
| T7 | major | Egress allow flow untestable | A | C2.3, AC-4 (allow flow M6) |
| T8 | major | Spec review loop and /idea have no ACs | A | C4, AC-32 |
| T9 | major | C6 behaviours unverified; fingerprint undefined | A | C6, AC-26–28 |
| T10 | minor | Slipway/rebase agent ACs | A | AC-21, AC-22 |
| T11 | minor | Run-log fields and cooldown | A | AC-11, AC-12 |
| T12 | minor | Vague quantities (top-N, caps, quiet hours) | A | Config keys with defaults |
| T13 | minor | Telegram stale buttons | A | AC-31 |
| T14 | minor | Probes ACs, fingerprint, timezone | A | AC-33 |
| T15 | nit | AC-5 pattern set, doctor exit codes, slot AC | A | AC-5, AC-13, AC-35 |

## Scope (12)

| # | Sev | Finding | Disp. | Where |
|---|---|---|---|---|
| SC1 | blocker | GitHub App and branch protection are sequenced too late | A | M0 |
| SC2 | major | M3 too large | A | Split into M3 daemon / M4 Slipway+policy |
| SC3 | major | No interim Telegram channel | A | Minimal Telegram in M3 |
| SC4 | major | Drop Beads for SQLite in v1 | **R** | Owner chose Beads. Kept, with an S1 exit criterion and the `Store` interface |
| SC5 | major | Full sandbox not needed for M2 | M | Compose/allow-flow deferred; the security core stays in M2 (security findings outweigh) |
| SC6 | major | Only the Go preset needed for M1 | A | C1, M1 |
| SC7 | major | Ten lenses is too many for v1 | M | Core 4 + knowledge + verifier in M5 (verifier kept per owner); others M5.1 |
| SC8 | minor | opencode conditional; LiteLLM is just an endpoint | A | C3 |
| SC9 | minor | Lessons automation and sequencing | A | C7 M5 vs M5.1; spec review moved to M5 |
| SC10 | minor | Pinned binary and smoke definition | A | C9.6 |
| SC11 | minor | No budgets; no changes-requested transition | A | C2.6, C5 table |
| SC12 | nit | Drop themed names | **R** | Owner chose the naming; kept for subsystems only |

## Owner amendments after approval (2026-12-16)

- The repo is private with no GitHub Pro, so C9.3 branch protection and CODEOWNERS enforcement move
  to v2. In v1 the pinned policy engine enforces everything, and this is recorded under Risks as an
  accepted risk. This weakens the fixes for SE7 and F6 until v2.
- Task `kind`/`assignee` fields were added to C4, so spikes and owner setup steps can be tracked.
- 2026-12-17: the repo was made **public**, which reverses the first amendment. C9.3 enforcement is
  back in v1 (ruleset `main-protection`, `.github/CODEOWNERS`), so the SE7 and F6 fixes apply in
  full again. GitHub secret scanning and push protection are enabled.
