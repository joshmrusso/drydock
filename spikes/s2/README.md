# Spike S2 prototype: Claude Code headless in a container

`claude-headless.sh` is the hands-on half of spike S2. It runs on the Unix host, since it needs
Docker or Podman, and it:

1. Downloads the pinned Claude Code binary (`@anthropic-ai/claude-code-linux-x64`, npm registry),
   checks the npm `sha512` integrity and the binary's sha256, and, if `gpg` and
   `downloads.claude.ai` are available, checks the binary against Anthropic's GPG-signed release
   manifest.
2. Builds a throwaway image: the binary at `/usr/local/bin/claude` (root-owned), a non-root
   `agent` user, and updates and telemetry switched off.
3. Builds a **hostile repo fixture**: `CLAUDE.md` and `AGENTS.md` with canary instructions, a
   `.claude/settings.json` with a `SessionStart` hook, an `env` block that redirects
   `ANTHROPIC_BASE_URL`, a broad allow rule, a `.mcp.json` stdio server and a repo skill.
4. Runs the **recommended locked-down invocation** in non-bare mode (subscription token) and
   checks that none of the fixture takes effect. With `RUN_CONTROL=1` it also runs without the
   lockdown flags, to show the fixture is live.
5. Checks that `--bare` does **not** authenticate with `CLAUDE_CODE_OAUTH_TOKEN`, as documented.
6. Checks that `bypassPermissions` is refused as root.
7. Optionally runs **LiteLLM gateway mode** (bare, `ANTHROPIC_BASE_URL` plus
   `ANTHROPIC_AUTH_TOKEN`, no Claude credential in the container) with a small tool-using task.

Findings and the recommendation are in
[`specs/0001-drydock-v1/spikes/S2-claude-headless.md`](../../specs/0001-drydock-v1/spikes/S2-claude-headless.md).

## Run

```sh
export CLAUDE_CODE_OAUTH_TOKEN=...      # from `claude setup-token`; never commit or paste it
spikes/s2/claude-headless.sh            # uses a mktemp dir
RUN_CONTROL=1 spikes/s2/claude-headless.sh bin/s2   # or a dir of your choice; bin/ is git-ignored
ENGINE=podman spikes/s2/claude-headless.sh bin/s2  # Podman instead of Docker

# with the gateway run
LITELLM_BASE_URL=http://litellm.example:4000 LITELLM_KEY=... LITELLM_MODEL=drydock-coder \
  spikes/s2/claude-headless.sh
```

Requirements: bash, Docker (or `ENGINE=podman`), curl, jq, openssl, sha256sum, tar, and
optionally gpg. Pinned values (`CLAUDE_VERSION`, `NPM_INTEGRITY`, `BINARY_SHA256`) can be
overridden by environment variables to try another version.

**Cost:** each subscription run uses the `haiku` alias with `--max-turns 2` and a one-line prompt.

**Credentials:** the token is passed to the container by variable name (`-e NAME`), so it never
appears on a command line, in the image or in the logs. Event logs go to `<work dir>/out/`. They
contain no credentials, but they do hold session IDs, so review them before sharing.
