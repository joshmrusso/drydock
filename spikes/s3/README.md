# Spike S3 kit: opencode with local models through LiteLLM

`run.sh` is the hands-on part of spike S3 (task 0001-07). It runs on the Unix host with Podman, and
it:

1. **Probes the gateway:** lists the models the key can call and their limits
   (`/v1/model/info`), and checks that each model under test makes a valid tool call, both
   non-streaming and streaming. opencode streams, and streamed tool calls are where llama.cpp
   templates break most often.
2. **Builds a throwaway image:** `golang:1.27`, plus the pinned opencode release binary (sha256
   checked), plus a locked-down **system config** at `/etc/opencode/opencode.json`. That config
   allows only the `litellm` provider, denies MCP servers, plugins and skills, denies web
   fetch and search, and turns off updates.
3. **Checks the lockdown against a hostile repo:** `AGENTS.md`, `CLAUDE.md`, a skill, an
   `instructions` file, a local MCP server, and an `opencode.json` that redirects the provider to
   a closed port. None of it may take effect. With `RUN_CONTROL=1`, the same repo is also run
   without the lockdown, to show that the fixture really works.
4. **Runs the fixture task** `RUNS` times per model: "add a `-shout` flag and a test" to a tiny Go
   CLI. A hidden test, copied in afterwards and run with no network, decides pass or fail. The
   kit records wall time, exit code, finish reason, tool calls, retries and tokens from
   `opencode run --format json`.

## Run

```sh
export LITELLM_BASE_URL=http://litellm.example:4000   # your gateway; never commit it
export LITELLM_API_KEY=...                             # a Drydock virtual key; never paste it
export MODELS="model-a model-b model-c"                # LiteLLM model names

spikes/s3/run.sh                  # results in spikes/s3/out/ (git-ignored)
RUN_CONTROL=1 spikes/s3/run.sh    # also prove the hostile fixture is live
SKIP_FIXTURE=1 spikes/s3/run.sh   # probes and lockdown only (quick, a first check)
```

Optional: `RUNS` (default 3), `TIMEOUT` (seconds per run, default 900), `ENGINE=docker`,
`LOCKDOWN_PLUGINS=0` (if denying all plugins turns out to break the built-in LiteLLM provider).

Requirements: Podman (rootless), curl, jq, git, sha256sum, tar. The containers need to reach the
gateway, which rootless Podman's default network allows.

**Credentials:** the key goes to curl on stdin and to containers by variable name, so it never
appears on a command line, in the image or in the logs. `out/` holds event logs, diffs and
`results.tsv`. They contain no key, but they do hold model output, so review them before sharing.

## Also: Claude Code through LiteLLM (left over from S2)

The S2 kit has the gateway-mode run. It needs the subscription token for its other steps:

```sh
CLAUDE_CODE_OAUTH_TOKEN=... LITELLM_BASE_URL=http://litellm.example:4000 LITELLM_KEY=... \
  LITELLM_MODEL=model-a ENGINE=podman spikes/s2/claude-headless.sh
```
