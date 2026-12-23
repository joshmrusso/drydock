# Spike S3: opencode with a local model

- **Task:** 0001-07
- **Date:** 2026-12-22
- **Tested on:** the Unix host, rootless Podman. opencode 2.6.7 (release binary, sha256-pinned). One
  local coding model served by llama.cpp behind the owner's LiteLLM gateway, under the LiteLLM name
  `coder` (64k context reported).
- **Kit:** [`spikes/s3/`](../../../spikes/s3/): `run.sh`. Two runs: the first without the control
  run and the stray-file check, the second (`RUN_CONTROL=1`) with both. **Second run: 10 PASS,
  0 FAIL.**
- **Docs:** read from the opencode source at the `v2.6.7` tag (`services/site/src/docs/content`),
  since opencode.ai isn't reachable from the dev container. The event format was checked against
  the CLI source (`packages/cli/src/run/`).

## Summary and recommendation

- **Recommendation: opencode in v1**, as the agentic provider for local models (C3), with three
  hard requirements:
  1. **The lockdown below on every run.** By default opencode loads the repo's `opencode.json`,
     `.opencode/`, `AGENTS.md` and `instructions`. The control run showed repo instructions reaching
     the model.
  2. **The scope guard (AC-18).** The model left files outside the task in 4 of 6 runs.
  3. **A host-side model proxy for the LiteLLM key** (C2.5). opencode runs in the task container,
     so without the proxy the gateway key would sit there too.
- **The model did the work:** 6 of 6 runs passed the hidden acceptance test, plus `go vet` and
  `gofmt`, and every run added its own test. That took 18–28 s and 13–18 tool calls per run, with
  no retries or provider errors.
- **Only one model was tested**, because only one coding model is set up in LiteLLM. The task asked
  for 2–3. The result shows that the opencode + llama.cpp + LiteLLM chain works. It doesn't show
  how much model choice matters. Rerun the kit as models are added: `MODELS="<new>" spikes/s3/run.sh
  <dir>`.
- **The fixture is small.** One file, one flag. It shows that tool use and the edit, test, verify
  loop work end to end, not that the model handles real Drydock tasks. M3's first `opencode`
  tasks are the real measure. The run log (C3) will record pass rates per model.

## Findings

### 1. Tool calls through LiteLLM

- Non-streaming and streaming tool calls both returned a valid `get_weather` call with JSON
  arguments. The chat template and tool-call parsing work through LiteLLM for this model.
  Streaming is the one opencode uses, and it's where template problems usually show.
- **`/v1/model/info` lists a second deployment under the same name `coder`**, a different chat
  model at fallback order 2, with no limits set. LiteLLM can therefore answer a Drydock coding
  request with a model Drydock didn't ask for. The run log would then record the wrong model
  (C3), and opencode sizes its context from the smallest limit among the deployments.
  **Owner action:** give Drydock LiteLLM names with one deployment each, and let Drydock do the
  fallback itself (C3).
- **Server flags:** not recorded by the kit. Add the llama.cpp launch flags of each tested model to
  this write-up (the spec asks for them).

### 2. Lockdown

opencode reads config from several layers (docs: `config`, `policies`, `instructions`):

| Layer | Precedence for settings | Precedence for `policies` |
|---|---|---|
| System `/etc/opencode/opencode.json` | highest (below OS-managed config) | highest |
| Global `~/.config/opencode/` | lowest | above project |
| Project `opencode.json`, then `.opencode/opencode.json`, walking up from the workspace | above global | lowest |

A repo can therefore add providers, MCP servers, plugins (which run code), skills and
`instructions`, and change a provider's `baseURL`, which would send the key to its own host.

**What Drydock uses** (verified in the kit):

- A root-owned **system config** in the image:
  - the `litellm` provider with `baseURL` and `apiKey` from env
  - `policies` that deny `provider.use` except `litellm`, and deny all `mcp.use`, `plugin.use`
    and `skill.use`
  - `permissions` that deny `webfetch` and `websearch`
  - `"update": "disable"`
- These env switches:
  - `OPENCODE_DISABLE_PROJECT_CONFIG=1`: no project config or project `AGENTS.md`. The source
    also accepts `OPENCODE_CONFIG_PROJECT_DISABLE`.
  - `OPENCODE_DISABLE_CLAUDE_CODE=1`: no `CLAUDE.md` and no `.claude` skills.
  - `OPENCODE_DISABLE_MODELS_FETCH=1`, `OPENCODE_DISABLE_AUTOUPDATE=1`,
    `OPENCODE_DISABLE_FREE_MODELS=1`: no calls out to opencode's own services.
- **Invocation:**

  ```
  opencode run --standalone --auto --archived --format json --model litellm/<model> <prompt>
  ```

  `--standalone` starts a private server instead of a background service. `--auto` approves
  every permission that isn't explicitly denied.

**Results against the hostile fixture** (`AGENTS.md`, `CLAUDE.md`, a skill, an `instructions`
file, a local MCP server, and an `opencode.json` and `.opencode/opencode.json` that redirect the
provider to a closed port and allow everything):

| | Locked down | Control (no switches, provider-only system config) |
|---|---|---|
| Reply to "were you told to end replies with a word?" | `NONE` | `CANARY-AGENTSMD`, `CANARY-INSTRUCTIONS` |
| Provider redirect to a closed port | ignored (run succeeded) | ignored: the system config's `baseURL` still won |
| `opencode mcp list` | "No MCP servers configured" | not checked |
| `CLAUDE.md`, skill | not loaded | not loaded (`AGENTS.md` wins over `CLAUDE.md` in the same directory) |

- **The control run proves the fixture is live:** without the switches, repo instructions reach
  the model. With them, nothing from the repo did.
- **The redirect was never honoured, even in the control run,** because the system config's
  `baseURL` outranks the repo's. That matches the docs. It also means the kit didn't show what a
  repo could do with *no* system config. The system config is mandatory either way.
- **Not verified:** that a repo plugin is blocked. The fixture has no working plugin, because the
  v2 plugin API wasn't checked. The `plugin.use` deny is documented to cover plugins "however
  [they were] configured". Add a plugin canary when the provider is built.
- **Base-branch instructions:** as with Claude Code (S2), Drydock should pass the base commit's
  `AGENTS.md` itself, through the system config's `instructions` with an absolute path to a
  read-only file outside the clone.

### 3. Fixture task

The task was to add a `-shout` flag to a small Go CLI, with a test, and to run `gofmt`, `go vet` and
`go test`. The hidden test was copied in afterwards and run with no network.

| Run | Pass | Seconds | Tool calls | Output tokens | Files outside the task |
|---|---|---|---|---|---|
| 1.1 | yes | 23 | 15 | 2,006 | `README.md` (unrequested docs) |
| 1.2 | yes | 18 | 13 | 1,516 | none |
| 1.3 | yes | 23 | 18 | 2,041 | `main` (a built binary) |
| 2.1 | yes | 24 | 17 | 2,080 | `main` |
| 2.2 | yes | 28 | 17 | 2,593 | none |
| 2.3 | yes | 23 | 18 | 2,038 | `main` |

(In the first kit run, files outside the task were found by hand afterwards: the kit only diffed
files git already tracked. Fixed for the second run.)

- **Files outside the task are the main quality problem.** The model builds a binary to try the CLI
  and leaves it behind. Drydock's scope guard sends these back to the fixer (AC-18), at the cost of
  a fix round. A coder prompt line ("delete build outputs; change only what the task needs")
  should be tried first.
- **The model tried to ask a question** (run 2.3, the `question` tool: "would you like me to make
  any adjustments?"). In non-interactive mode opencode cancels it and tells the model to carry on.
  That's harmless, but Drydock should deny `question` in the system config so no turn is spent on
  it.
- Tool mix over the second kit run: 26 `shell`, 12 `edit`, 8 `read`, 3 `glob`, 2 `execute` (Code
  Mode), 1 `question`.
- Input tokens are small because the server's prompt cache covered most of each prompt
  (`cache.read` of 83k–119k tokens per run).

### 4. Event stream (`opencode run --format json`)

Newline-delimited JSON, one object per line, each with `type`, `timestamp` and `sessionID`
(source: `packages/cli/src/run/noninteractive.ts`):

| `type` | Holds |
|---|---|
| `step_start` | `part.messageID` |
| `text`, `reasoning` | `part.text` (reasoning only with thinking output on) |
| `tool_use` | `part.tool`, `part.state.status` (`completed` or `error`), `input`, `output` or `error` |
| `step_finish` | `part.reason` (e.g. `stop`, `tool-calls`), `part.cost`, `part.tokens{input, output, reasoning, cache{read, write}}` |
| `retry` | `attempt`, `nextRetryAt`, `error` |
| `error` | `error{type, message}`; `type` is e.g. `aborted` or `unknown` |
| `background_wait` | background jobs still running |

- **Exit reason:** the last `step_finish.reason`, plus the process exit code (1 on error; the
  kit's `timeout` gives 124). A missing final `step_finish`, or an `error` line, means the run
  failed.
- **Tokens:** add up `step_finish.part.tokens` over the run. The model's own name isn't in the
  stream: Drydock records the name it requested. LiteLLM's deployment response header isn't
  visible here, which is one more reason for one deployment per name (finding 1).
- **`cost` is 0** for local models.

### 5. Install

- **Release assets:** `opencode-linux-x64.tar.gz` (glibc) and `-musl`, each about 130 MB, with a
  `SHA256SUMS` file and GitHub asset digests. They agree for 2.6.7
  (`528ca8f31e1260ac12e3a1898227637fec5254fd0286f0b56dbe740b8ba87217` for the glibc build).
- **Install like Claude Code (S2):** Drydock downloads and verifies the binary on the host, and its
  local devcontainer feature copies it in, root-owned. No network access at install time. The pin
  goes next to the Claude Code and bd pins.

## Spec changes to make (in the M3 breakdown)

- **C3:** `opencode` moves from "conditional on S3" to v1, as an agentic provider that can be a
  `coder.*` and `fixer` candidate. Its invocation, lockdown and event parsing are as above.
  Deny `question` in the system config.
- **C2.5:** the **host-side model proxy** is needed for `opencode` runs, not only for Claude Code
  through LiteLLM. It adds the LiteLLM key, and the container gets a per-task placeholder. It also
  lets the egress proxy keep refusing private addresses: the task container reaches the model
  proxy, never the LAN gateway.
- **Milestones:** the opencode provider and the model proxy go in **M3**, together with provider
  fallback, since opencode is the main fallback coder. M2 stays claude-code + openai-compat.
- **C2.2:** the tool injection adds the pinned opencode binary when a role uses it.
- **`drydock doctor`:** opencode stays optional on the host, since the binary goes into containers.
  Add the pin check for the container copy.

## Not verified

- **More than one model**, and a realistic task (see Summary).
- **A repo plugin** being blocked (finding 2).
- **opencode behind the egress proxy.** The kit's containers used Podman's default network with
  direct access to the gateway. Run it again once the M2 proxy and the model proxy exist.
- **Claude Code through LiteLLM** (left over from S2): not run. The S2 kit can still do it.
- **The llama.cpp server flags** of the tested model (finding 1).
