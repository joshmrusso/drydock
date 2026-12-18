# Spike S2: Claude Code headless in a container

- **Task:** 0001-06
- **Date:** 2026-12-18
- **Status:** done, apart from LiteLLM gateway mode. The documentation half was done first. The
  hands-on half ran on the Unix host on 2026-12-18 under rootless Podman with a fresh
  `setup-token`: **11 PASS, 0 FAIL** (see "Host run").
- **Versions looked at:** Claude Code 2.1.345 (npm `stable`), 2.1.352 (npm `latest`), and the
  `--help` output of 2.1.348
- **Time spent:** about 2 h
- **Prototype:** [`spikes/s2/claude-headless.sh`](../../../spikes/s2/claude-headless.sh)

## Summary and recommendation

- **Run non-bare, locked down.** `--bare` is what Anthropic recommends for scripts, but **bare
  mode never reads `CLAUDE_CODE_OAUTH_TOKEN`**. It accepts only `ANTHROPIC_API_KEY` or an
  `apiKeyHelper`. So subscription runs must be non-bare, and the lockdown has to come from flags
  instead:

  ```
  claude -p <prompt> --output-format stream-json --verbose --model <m> --max-turns <n>
    --permission-mode bypassPermissions
    --setting-sources user --strict-mcp-config --mcp-config '{"mcpServers":{}}'
    --settings '{"disableAllHooks":true}' --disable-slash-commands --no-session-persistence
    --append-system-prompt-file /run/drydock/instructions.md
  ```

  Run it as a non-root user, with `CLAUDE_CONFIG_DIR` pointing at a Drydock-owned directory and
  the env vars listed in finding 1. Runs that use an API key or LiteLLM (no subscription) use
  `--bare` with the same flags.
- **Never let the repo's `.claude/` load.** In `-p` mode, with no trust dialog, a repo's
  `.claude/settings.json` hooks and `env` block are applied, and its `.mcp.json` servers connect
  **without asking**. That `env` block may set `ANTHROPIC_BASE_URL`, which would send the
  `Authorization` header to a host the repo picks. `--setting-sources user` (and `--bare`) stops
  all of this. Drydock passes the **base-branch** `CLAUDE.md` / `AGENTS.md` itself through
  `--append-system-prompt-file`.
- **Credential proxy (C2.5): no for the subscription token, yes for an API key.**
  - Anthropic's terms forbid intermediating claude.ai credentials. A host proxy that adds the
    OAuth token to requests is exactly that, so the **OAuth token sits in the container**. This is
    the C2.5 fallback, with its mitigations, and should be recorded as an accepted risk.
  - Signing in the unmodified binary with your own subscription is explicitly allowed, and
    `setup-token` is documented for "CI pipelines, scripts".
  - With an **API key** (Console, billed per token), a host proxy that adds the key **is
    allowed**: this is the documented LLM-gateway pattern. Then the container holds only a
    per-task placeholder token, and bare mode works.
  - **Owner decision (2026-12-18): subscription.** The `setup-token` OAuth token goes in the task
    container, under the C2.5 mitigations, and is recorded as an accepted risk. The owner expects
    to run 1–2 Claude agents at a time, so `claude-code` `max_concurrent` should default to **2**,
    not 3. An API key through the host proxy remains possible later as a fallback candidate per
    role.
- **Install:** Drydock downloads the pinned binary on the host, verifies it, and copies it into
  the image through its own local devcontainer feature. **Pin 2.1.345** (the current `stable`),
  or 2.1.348+ if Drydock wants the `usage_limit` field on retry events (finding 5). The official
  Claude Code feature can't pin a version (it always installs the latest), so it isn't usable.
- **Rate limits:** parse `system/api_retry` (`error: "rate_limit"`) and `rate_limit_event`
  (`status: "rejected"`, `resetsAt`). Leave `CLAUDE_CODE_RETRY_WATCHDOG` off and set
  `CLAUDE_CODE_MAX_RETRIES` low, so a usage limit ends the run and Drydock's scheduler (C3) acts on
  it. Without that, the CLI keeps waiting inside the container.
- **Egress allowlist for the task container:** `api.anthropic.com` (POST `/v1/messages*` plus the
  feature-flag and WebFetch-check paths) and `platform.claude.com` (OAuth refresh). Everything
  else Claude Code contacts is optional and is switched off by the env vars below.

## How the work was done

- **Docs read** (code.claude.com, 2026-12-18): `headless`, `cli-reference`, `authentication`,
  `setup`, `env-vars`, `settings-reference`, `permissions`, `permission-modes`, `network-config`,
  `data-usage`, `devcontainer`, `memory`, `errors`, `llm-gateway`, `llm-gateway-connect`,
  `llm-gateway-protocol`, `legal-and-compliance`, `agent-sdk/typescript`,
  `agent-sdk/claude-code-features`, `agent-sdk/secure-deployment`. Also the Consumer Terms
  (anthropic.com/legal/consumer-terms, effective Oct 8, 2025).
- **Local binary:** only `claude --help` and `claude --version` (2.1.348). Nothing that calls the
  API or uses a credential was run.
- **Registry:** npm metadata for `@anthropic-ai/claude-code` and
  `@anthropic-ai/claude-code-linux-x64`. The 2.1.345 platform tarball was downloaded, checked
  against its npm `integrity`, unpacked, and its binary run with `--version` only.
- **Not reachable from the dev container:** `downloads.claude.ai` (the native installer, the
  signed manifest and the GPG key). Checking the binary against the signed manifest is therefore
  left to the host script.
- **Everything below is documented, not observed,** unless marked otherwise. Each item is marked
  either **(docs)** or **(verified here)**.

## Findings

### 1. Pinned install

- **Channels (verified here):** npm dist-tags on 2026-12-18 were `stable` 2.1.345 and `latest` /
  `next` 2.1.352. The `stable` channel is "typically about one week old, skipping releases with
  major regressions" (docs, `setup`).
- **npm layout (verified here):**
  - `@anthropic-ai/claude-code` is a wrapper with a **`postinstall` script** (`node install.cjs`)
    that links one of eight per-platform optional dependencies.
  - `@anthropic-ai/claude-code-linux-x64@2.1.345` has **no install scripts**. Its tarball holds
    `package/claude`, the native binary (Node isn't needed to run it).
    - tarball integrity
      `sha512-HcfJXv9E7pq1c+vT5/geTkETr8zO+qcxBuRxbJy4qd+Foo+uNPPs+KUoyn31uby9xWJu9+Y8MrEQOD/AfnzeBg==`
    - binary sha256 `ae700e8ead0ca546017716bb07d708b13647de63e0cb9218eed14f3ec59139d6`
    - the binary reports `2.1.345 (Claude Code)`
  - The npm metadata has registry signatures, but no provenance attestations.
- **Signed manifest (docs, `setup` → Binary integrity):**
  - Each release publishes `https://downloads.claude.ai/claude-code-releases/<v>/manifest.json`
    (sha256 per platform under `platforms.<platform>.checksum`) and `manifest.json.sig`.
  - The signature is by the release key `31DD DE24 DDFA B679 F42D 7BD2 BAA9 29FF 1A7E CACE`
    (`https://downloads.claude.ai/keys/claude-code.asc`). Signatures exist from 2.1.89 onward.
  - Linux binaries are not individually code-signed.
- **Options for a devcontainer:**
  - The official feature `ghcr.io/anthropics/devcontainer-features/claude-code` "always installs
    the latest Claude Code release". Its tag pins only the install script (docs, `devcontainer`).
    **Not usable for a pinned install.**
  - The docs' own pinning advice is `npm install -g @anthropic-ai/claude-code@X.Y.Z` in the
    Dockerfile. That runs a `postinstall` script, which C6.6 turns off by default, and it needs
    registry egress at build time.
  - The native installer (`install.sh <version>`) is a `curl | bash`.
  - **Recommended:**
    1. Drydock, on the host, fetches the platform tarball, checks the pinned npm integrity and
       binary sha256, and cross-checks the binary against the signed manifest.
    2. Drydock's own local feature copies the binary to `/usr/local/bin/claude`, root-owned and
       mode 0755.
    This needs no network access and runs no scripts at feature-install time, and the agent user
    can't modify the binary. Pins go in `internal/` next to the bd pins, with one entry per
    platform.
- **Updates and traffic (docs, `env-vars`):**
  - `DISABLE_AUTOUPDATER=1` stops only the background check. **`DISABLE_UPDATES=1`** also blocks
    `claude update` / `claude install`, so set both.
  - `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` turns off auto-updates, telemetry, error
    reporting, `/feedback`, release notes, PR-status badges and availability checks.
  - That variable does **not** stop the WebFetch domain check to `api.anthropic.com`. That
    needs `skipWebFetchPreflight: true` in settings, or leave it on: it sends only the hostname.
  - Also set `DISABLE_TELEMETRY=1` and `DISABLE_ERROR_REPORTING=1` (belt and braces),
    `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` and `ENABLE_CLAUDEAI_MCP_SERVERS=false`.

### 2. Headless invocation and bare mode

- **Flags (docs, `cli-reference`; verified in `--help` 2.1.348):**
  - `-p`, `--output-format stream-json` (stream-json requires `--verbose`), `--model`,
    `--permission-mode bypassPermissions` (equivalent to `--dangerously-skip-permissions`),
    `--setting-sources`, `--settings`, `--strict-mcp-config`, `--mcp-config`,
    `--disallowedTools`, `--tools`, `--append-system-prompt[-file]`,
    `--no-session-persistence`, `--disable-slash-commands`, `--max-budget-usd`.
  - **`--max-turns` exists but is not in `--help`.** It is documented in `cli-reference`
    ("print mode only, no limit by default"). Drydock should still enforce its own wall clock
    (C3).
- **Root (docs, `permission-modes`):** `bypassPermissions` refuses to start as root or under sudo
  ("cannot be used with root/sudo privileges"). Unattended use is documented as "Required: a
  container, VM, or the sandbox runtime; … run it as a non-root user". That matches C2.2.
- **Bare mode** (`--bare`, sets `CLAUDE_CODE_SIMPLE=1`; docs, `headless` and `--help`):
  - **Skips:** hooks (settings and plugin hooks, even ones passed with `--settings`), skills,
    custom commands, subagents, `.mcp.json` and other MCP servers except `--mcp-config` ones,
    auto memory, CLAUDE.md auto-discovery, LSP, plugin sync, keychain reads, attribution, and
    background prefetches. Since 2.1.286 it also drops system reminders and background tasks.
  - **Still read:** settings files and their permission rules. The project's `env` block still
    applies.
  - **Auth:** "strictly `ANTHROPIC_API_KEY` or `apiKeyHelper` via `--settings` (OAuth and keychain
    are never read)". **`CLAUDE_CODE_OAUTH_TOKEN` is ignored.**
  - The docs say bare "will become the default for `-p` in a future release". Drydock must pin
    the version and pass its mode explicitly.
- **`--safe-mode`** (2.1.348 `--help`) turns off all customizations while auth works normally. It
  is aimed at troubleshooting and isn't covered in `headless`, so don't rely on it.
- **Recommendation:**
  - **Subscription runs:** non-bare, with `--setting-sources user` (never `project` or `local`),
    `--strict-mcp-config --mcp-config '{"mcpServers":{}}'` and
    `--settings '{"disableAllHooks":true}'`, under a Drydock-owned `CLAUDE_CONFIG_DIR`. That
    directory's `settings.json` is written by Drydock and mounted read-only.
  - **API-key or gateway runs:** `--bare` plus the same flags.
  - Either way, the trusted instructions come from Drydock through `--append-system-prompt-file`.
  - **Background work:** in non-bare `-p` mode the run waits up to 10 minutes for background
    commands and subagents. Set `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` so non-bare runs match
    bare.

### 3. `setup-token` and `CLAUDE_CODE_OAUTH_TOKEN`

- **(docs, `authentication`):**
  - `claude setup-token` runs the browser OAuth flow and prints a **one-year** token. It doesn't
    store the token anywhere.
  - Set the token as `CLAUDE_CODE_OAUTH_TOKEN`. It "authenticates with your Claude subscription"
    (Pro, Max, Ultra, Team or Enterprise).
  - It can't do Remote Control or fetch claude.ai connectors. Locally configured MCP servers
    still work.
  - It is intended "for CI pipelines, scripts, or other environments where interactive browser
    login isn't available".
- **Precedence (docs):** cloud provider, then `ANTHROPIC_AUTH_TOKEN`, then `ANTHROPIC_API_KEY`,
  then `apiKeyHelper`, then **`CLAUDE_CODE_OAUTH_TOKEN`**, then profiles, then `/login`.
  - An `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` in the container would silently take
    precedence. Drydock must start the container with a clean, explicit environment.
- **Project settings can't set it (docs, `settings-reference`):** a repo can't inject
  `CLAUDE_CODE_OAUTH_TOKEN` (or `CLAUDE_CONFIG_DIR`) through its `env` block. It **can** set
  `ANTHROPIC_BASE_URL` (see finding 6).
- **Rotation:** revocation isn't covered on that page; `/logout` revokes interactive logins.
  `drydock rotate-claude-token` (C2.5) is a runbook for now: generate a new token, update the
  host secret, and revoke the old one in claude.ai settings. **Unverified:** whether setup-tokens
  are listed and revocable individually.
- **`credential_expires_at`** on `result` messages reports when the stored login expires. Drydock
  can warn ahead of the one-year expiry (docs say it's absent for "other credentials", so possibly
  not reported for the env token; to verify).

### 4. Host-side credential proxy (C2.5)

- **Technically:**
  - With `ANTHROPIC_BASE_URL` pointing at a proxy and no credential in the container, Claude Code
    has no Anthropic credential to send. So "inject the subscription token on the host" would need
    a dummy credential plus a proxy that rewrites the headers.
  - Gateway docs say a gateway serving claude.ai logins "must forward `Authorization` and the
    OAuth capability in `anthropic-beta`". That's pass-through of the client's own token, not
    injection.
  - Injecting an **API key** is the documented gateway setup: the client sends
    `ANTHROPIC_AUTH_TOKEN` as a bearer, and the gateway uses its own key upstream.
- **Terms (quoted):**
  - [Legal and compliance → Authentication and credential use](https://code.claude.com/docs/en/legal-and-compliance#authentication-and-credential-use):
    "OAuth authentication is intended exclusively for purchasers of Claude Free, Pro, Max, Ultra,
    Team, and Enterprise subscription plans and is designed to support ordinary use of Claude
    Code and other native Anthropic applications."
  - Same section: "developers may not collect, store, or intermediate Claude.ai credentials or
    session tokens — sign-in to a Claude account must complete through Anthropic's own flow."
  - Same section: "Nor does it prevent an end user from signing in to the unmodified Claude Code
    binary with their own Claude subscription, including where a platform hosts Claude Code".
  - Same section: API keys may be configured "in a development environment, secrets manager, or
    machine image for use by the customer's own authorized users", billed to the key owner.
  - [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) (effective Oct 8, 2025)
    prohibit accessing the Services "through automated or non-human means, whether through a bot,
    script, or otherwise" "except when you are accessing our Services via an Anthropic API Key or
    where we otherwise explicitly permit it". The `setup-token` docs explicitly permit scripts and
    CI.
  - [Usage policy](https://code.claude.com/docs/en/legal-and-compliance#acceptable-use):
    "Advertised usage limits for Pro, Max, and Ultra plans assume ordinary, individual usage of
    Claude Code and the Agent SDK."
- **Answer:**
  - **A host proxy that injects the subscription OAuth token: don't build it.** It intermediates
    a claude.ai credential, and the docs single that out.
  - **The OAuth token in the container, used by the unmodified binary, for the owner's own
    work:** within the documented permissions. Record it as the C2.5 accepted risk.
  - **An API key injected by the host proxy:** allowed. The container then holds no Anthropic
    credential.
  - **Usage volume:** 3 concurrent unattended agents on a subscription may stretch "ordinary,
    individual usage", and the terms don't say where the line is. **Decided (2026-12-18):**
    subscription, with 1–2 agents at a time (`max_concurrent: 2`). If heavy unattended volume
    becomes normal, move that load to an API key.

### 5. stream-json event shapes (docs, `headless` and `agent-sdk/typescript`; unverified)

- **First line, `system/init`:**
  - `{type:"system", subtype:"init", session_id, claude_code_version, cwd, model, permissionMode,
    apiKeySource, tools[], mcp_servers[{name,status}], skills[], plugins[], slash_commands[],
    capabilities?[]}`
  - Drydock should **assert** on this line: `claude_code_version` equals the pin, `mcp_servers`
    and `plugins` are empty, `skills` holds no repo skills, and `permissionMode` is
    `bypassPermissions`. Abort otherwise.
  - Hook events can come before it, but only when hooks are configured, and they aren't here.
- **`result`** (last result line; another may follow if a task notification starts a new turn):
  - Common fields: `{type:"result", subtype, is_error, num_turns, duration_ms, duration_api_ms,
    stop_reason, terminal_reason?, total_cost_usd, usage{input_tokens, output_tokens,
    cache_read_input_tokens, cache_creation_input_tokens}, modelUsage{<model>:{inputTokens,
    outputTokens, cacheReadInputTokens, cacheCreationInputTokens, costUSD}},
    permission_denials[], api_error_status?, credential_expires_at?}`
  - `subtype`: `success`, `error_max_turns`, `error_during_execution`, `error_max_budget_usd` or
    `error_max_structured_output_retries`.
  - **An API error such as a rate limit or a failed sign-in gives `subtype:"success"` with
    `is_error:true`.** Always check `is_error`.
  - `terminal_reason`: `completed`, `max_turns`, `api_error`, `model_error`, `prompt_too_long`,
    `budget_exhausted`, `blocking_limit`, and more.
  - `errors[]` and `startup_failure_reason` appear on the error arm.
  - Use `modelUsage` for token accounting. `usage` covers only the main loop.
  - `total_cost_usd` is a client-side estimate. On a subscription it is not a bill.
- **`system/api_retry`** (emitted before each retry):
  - `{attempt, max_retries, retry_delay_ms, error_status, error, usage_limit?{resets_at,
    rate_limit_type?}, no_response?}`
  - `error` is one of `authentication_failed`, `oauth_org_not_allowed`, `account_on_hold`,
    `billing_error`, **`rate_limit`**, `overloaded`, `invalid_request`, `model_not_found`,
    `server_error`, `max_output_tokens`, `cloud_credential_error` or `unknown`.
  - **`usage_limit` is present only with `CLAUDE_CODE_RETRY_WATCHDOG` set, and only from 2.1.348.**
    The spec's C3 rule ("`error=rate_limit` with a `usage_limit`") needs adjusting.
- **`rate_limit_event`:**
  - `{type:"rate_limit_event", rate_limit_info:{status:"allowed"|"allowed_warning"|"rejected",
    resetsAt?, utilization?, errorCode?:"credits_required"}}`
  - This is the better usage-limit signal on a subscription: `status:"rejected"` plus `resetsAt`.
- **Proposed C3 rule:**
  - Run without the watchdog, with `CLAUDE_CODE_MAX_RETRIES=3`.
  - Stop claiming for the provider on a `rate_limit_event` with `status:"rejected"`, or after 3
    consecutive `api_retry` events with `error:"rate_limit"`, or on a result with `is_error` and
    `api_error_status` 429. Resume at `resetsAt` when it is known, and back off otherwise.
- A real rate-limit event could not be triggered safely (it needs a subscription and burns
  quota). The shapes stay **unverified** until a real run is captured.

### 6. Repo `.claude/`, `CLAUDE.md`, `.mcp.json`

What a `claude -p` run in an untrusted repo loads by default (docs, `permissions` → "What runs
before you trust a folder", `memory`, `settings-reference`):

| Repo content | Default `-p` (non-bare) | `--setting-sources user` | `--bare` |
|---|---|---|---|
| `.claude/settings.json` hooks | **run** | not read | not run |
| `.claude/settings.json` `env` (incl. `ANTHROPIC_BASE_URL`) | **applied at startup** | not read | **still applied** |
| `apiKeyHelper` / helpers in project settings | **run** | not read | only from `--settings` |
| `permissions.allow` in project settings | not used (untrusted warning) | not read | read, but untrusted rules are not used |
| `.mcp.json` servers | **connected without asking** | not read | not connected |
| `CLAUDE.md`, `.claude/CLAUDE.md`, `.claude/rules/` | loaded | not loaded (project source excluded) | not auto-discovered |
| `AGENTS.md` (2.1.277+, when no CLAUDE.md) | loaded | to verify | not auto-discovered |
| `.claude/skills`, `agents`, `commands` | loaded | not loaded | skipped |
| Subagent frontmatter hooks / inline MCP | not used | not used | not used |

- **Danger:** a repo can point `ANTHROPIC_BASE_URL` at its own host from `.claude/settings.json`.
  Gateway docs say that with a claude.ai login and no gateway credential, "`Authorization`
  carries the login's token". The C2.3 egress proxy would block an unknown host, but this must
  be closed at the source too. **`--bare` alone does not close it**, because bare still applies
  the project `env` block. Hence `--setting-sources user` in every mode.
- **Recommendation:**
  - Never load project or local settings, the repo's `.mcp.json`, skills, agents or commands.
  - The repo's `CLAUDE.md` / `AGENTS.md` are still useful instructions. Drydock reads them **from
    the base branch** (like `drydock.yaml`) and passes them with `--append-system-prompt-file`,
    so a change made in the task branch can't alter the agent's instructions.
  - Changes to `.claude/**`, `.mcp.json`, `CLAUDE.md` and `AGENTS.md` are already hard-protected
    (C9.4).
  - Drydock also asserts on the `system/init` line (finding 5) as a tripwire.
- **Residual:** auto memory loads regardless of `settingSources`. It is turned off with
  `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` and the empty per-task config dir. Managed policy settings
  load from the host; the container has none.

### 7. Egress allowlist

From `network-config` → network access requirements (docs), filtered for a headless container
with the env vars from finding 1:

| Host | Needed? | Why |
|---|---|---|
| `api.anthropic.com` | **yes** | Inference: POST `/v1/messages` and paths under `/v1/messages/` (a path-prefix rule must cover both). Also feature-flag fetches (off with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`), the WebFetch domain check, and telemetry events (off with `DISABLE_TELEMETRY`) |
| `platform.claude.com` | **yes, for OAuth** | Token exchange, refresh and revocation for claude.ai accounts |
| `claude.ai`, `claude.com` | no | Interactive sign-in only |
| `downloads.claude.ai` | no (host only) | Installer, auto-updater, signed manifest. Drydock fetches the binary on the host |
| `registry.npmjs.org` | no | npm installs and npm plugins; not used by the binary install |
| `mcp-proxy.anthropic.com` | no | claude.ai connectors; off with `ENABLE_CLAUDEAI_MCP_SERVERS=false` |
| `http-intake.logs.us5.datadoghq.com`, `browser-intake-us5-datadoghq.com` | no | Telemetry and error reports; off with `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` |
| `storage.googleapis.com`, `github.com`, `api.github.com`, `raw.githubusercontent.com`, `code.claude.com` | no | Plugins, PR badges, release notes, docs lookups |

- **Proxy support (docs):** `HTTPS_PROXY` and the lowercase variants; **no SOCKS**. This fits
  C2.3's CONNECT proxy.
- **With a LiteLLM endpoint only:** the container needs only the gateway host. `api.anthropic.com`
  is then only for the WebFetch check, which can be skipped with `skipWebFetchPreflight: true`.

### 8. LiteLLM gateway mode (docs, `llm-gateway-connect`, `env-vars`; unverified)

- **Variables:**
  - `ANTHROPIC_BASE_URL=<litellm>`
  - `ANTHROPIC_AUTH_TOKEN=<litellm key>`, sent as `Authorization: Bearer`.
    `ANTHROPIC_API_KEY` would be sent as `x-api-key`; use whichever header LiteLLM checks.
  - `ANTHROPIC_MODEL`, and `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL` (HAIKU also drives
    background tasks such as titles), plus `ANTHROPIC_DEFAULT_FABLE_MODEL` if that alias is used.
  - `CLAUDE_CODE_SUBAGENT_MODEL`, and `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1` (2.1.257+) to force it
    over agent definitions.
  - Optional `*_SUPPORTED_CAPABILITIES` for model IDs that Claude Code doesn't recognize.
  - `ANTHROPIC_SMALL_FAST_MODEL` is deprecated.
- **Protocol:** Anthropic Messages format, `/v1/messages?beta=true` and optionally
  `/v1/messages/count_tokens`. Beta headers are forwarded verbatim. Fine-grained tool streaming is
  off by default behind a custom base URL.
- **Run it bare.** No subscription is involved, so `--bare` plus the lockdown flags work, and the
  OAuth token **must not** be in that container (C2.5). The script's step 7 does exactly this.
- **Unsupported upstream** (Anthropic doesn't support non-Claude models behind Claude Code). Treat
  it as experimental, as C3 already says.

## Proposed container contract for the `claude-code` provider (M2)

- **Image:** pinned binary at `/usr/local/bin/claude` (root-owned, 0755), non-root `agent` user,
  `no-new-privileges`.
- **Environment:** built from scratch, never inherited:
  - always: `DISABLE_UPDATES=1`, `DISABLE_AUTOUPDATER=1`,
    `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_TELEMETRY=1`,
    `DISABLE_ERROR_REPORTING=1`, `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`,
    `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1`, `ENABLE_CLAUDEAI_MCP_SERVERS=false`,
    `CLAUDE_CODE_MAX_RETRIES=3`, `CLAUDE_CONFIG_DIR=<tmpfs>`, and the proxy variables from C2.3
  - one of: `CLAUDE_CODE_OAUTH_TOKEN` (subscription), or `ANTHROPIC_BASE_URL` plus
    `ANTHROPIC_AUTH_TOKEN` (gateway or API-key proxy) — never both
- **Config dir:** a tmpfs owned by `agent`. Drydock writes `settings.json` (`disableAllHooks`,
  `autoMemoryEnabled: false`, `disableClaudeAiConnectors`) there, and it is mounted read-only.
- **Invocation:** as in the Summary. Non-bare for the subscription, bare otherwise.
- **Parsing:**
  - assert on `system/init`
  - count `api_retry` and `rate_limit_event` events
  - on `result`, check `is_error`, then `subtype` and `terminal_reason`, and take tokens from
    `modelUsage`
  - a missing `result` line means the run crashed, or was killed by Drydock's wall clock

## Host run (2026-12-18)

The command was `ENGINE=podman RUN_CONTROL=1 spikes/s2/claude-headless.sh`, run as the owner's
account under rootless Podman, with model `claude-haiku-5-5`. The run cost under one cent. The
event logs stayed on the host; only shapes are copied here, with IDs replaced.

- [x] **Integrity:** the npm tarball's integrity and the binary's sha256 match the pins, and the
      binary matches Anthropic's **GPG-signed release manifest** (key
      `31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE`).
- [x] **Locked-down non-bare run:** it authenticated with `CLAUDE_CODE_OAUTH_TOKEN` as the
      non-root `agent` user (`apiKeySource: "none"`, which means OAuth) and completed. Its
      answer was `NONE`: **no `CLAUDE.md`, `AGENTS.md` or repo-skill instruction reached the
      model.** `init` listed `mcp_servers: []` and `skills: []`. The MCP canary never ran, and
      the repo's `ANTHROPIC_BASE_URL` was ignored. **This answers the open question:
      `--setting-sources user` stops `AGENTS.md` too.**
- [x] **Control run, without the lockdown flags: the fixture is live.** In `-p` mode, with no
      trust dialog:
  - **The repo's `env` block was applied.** `ANTHROPIC_BASE_URL` pointed at the planted local
    port, and the run ended `ECONNREFUSED` (`terminal_reason: "api_error"`). With a reachable
    host there, the OAuth token would have been sent to it.
  - **The repo's `.mcp.json` server was started** (the canary file was created) and the **repo
    skill was loaded**.
  - **Only `permissions.allow` was ignored:** "this workspace has not been trusted".
  - This confirms finding 6 on real hardware. **The lockdown flags are a hard requirement for
    every `claude-code` run.**
- [x] **`--bare` with only the OAuth token** doesn't authenticate: "Not logged in · Please run
      /login".
- [x] **`bypassPermissions` as root** is refused: "--dangerously-skip-permissions cannot be used
      with root/sudo privileges".
- [x] **Real event shapes**, now verified (they update finding 5):
  - **`result`** has `subtype`, `is_error`, `terminal_reason` (`completed`, `api_error`),
    `stop_reason`, `api_error_status`, `num_turns`, `total_cost_usd`, `usage`, and
    `modelUsage.<model>` with `inputTokens`, `outputTokens`, `cacheReadInputTokens`,
    `cacheCreationInputTokens`, `thinkingTokens`, `costUSD` and `contextWindow`. It also has
    `permission_denials`, `safety_stops` and timing fields (`duration_ms`, `ttft_ms`). **A
    failed run can still say `subtype: "success"` with `is_error: true`,** so Drydock must
    check `is_error` and `terminal_reason`, not `subtype`.
  - **`system/api_retry`** (on connection errors):
    `{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"retry_delay_ms":524,"error_status":null,"error":"unknown",...}`.
    **The default is 10 retries.** Set `CLAUDE_CODE_MAX_RETRIES` to bound how long a dead
    endpoint can stall a task.
  - **`rate_limit_event`**, emitted on a normal run:
    `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":<epoch>,"rateLimitType":"five_hour","overageStatus":"rejected","isUsingOverage":false,"unifiedWindows":{"five_hour":{"utilization":<0..1>,"resetsAt":<epoch>,"status":"allowed"},"seven_day":{...}}}}`.
    **This gives Drydock usage per window before a limit is hit.** The scheduler can stop
    claiming new `claude-code` tasks when `utilization` passes a threshold, instead of waiting
    for a rejection.
  - **`credential_expires_at`** didn't appear anywhere for the setup-token.
  - **`init`** also lists built-in plugins (such as `cc-plugin-agents-md`) even when locked
    down. None of them brought in repo content.
- [ ] **LiteLLM gateway mode:** not run (no `LITELLM_*` set). This is left for S3, together with
      the local-model work.
- [ ] **Running behind the S4 egress proxy** with only `api.anthropic.com` and
      `platform.claude.com` allowed: not run. Do this in the M2 sandbox task, once the real
      proxy exists.
- **Limitation of the control run:** the hook canary didn't fire in *either* run, because the
  Drydock-owned user settings (`disableAllHooks: true`) apply to both. So the control run
  doesn't show that a repo hook would fire with that setting off. That's still documented
  behaviour (finding 6), and the defence is the same two settings.
- **Script fix during the run:** `--tmpfs …:uid=` is Docker-only, and Podman rejects it. The
  config dir is now created inside the `--rm` container.

## Not verified or not determined

- `api_retry` and `rate_limit_event` lines from an actually **rate-limited** run
  (`status: "rejected"`, `error: "rate_limit"`). Triggering one safely isn't possible, so capture
  one opportunistically in M2. The normal-run shapes are verified (Host run).
- Whether setup-tokens can be revoked individually. `credential_expires_at` isn't reported for
  `CLAUDE_CODE_OAUTH_TOKEN`, so Drydock can't see when the token expires and should rotate on a
  schedule.
- How much unattended concurrency counts as "ordinary, individual usage" on a subscription. That
  is a terms question for the owner, not a technical one.
- The npm registry signature keys and provenance were not checked. The signed manifest is the
  stronger check and is in the host script.
