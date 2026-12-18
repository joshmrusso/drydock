# Spike S4 kit: sandbox topology

`run.sh` checks the C2.2–C2.4 sandbox design on the Unix host, once per container runtime. It needs
Docker or Podman, so it can't run in the dev container. Findings go in
[`specs/0001-drydock-v1/spikes/S4-sandbox.md`](../../specs/0001-drydock-v1/spikes/S4-sandbox.md).

## What it checks

| Section | Checks |
|---|---|
| 1. setup | pull images, build the stub proxy on the default network, create an egress bridge and an `--internal` task network, attach the proxy to both |
| 2. isolation | non-root with `no-new-privileges`; no external DNS; no direct or raw-IP egress; cloud metadata, the host gateway and `host.{docker,containers}.internal` unreachable |
| 3. stub proxy | with `curl -x`: an allowlisted domain passes over CONNECT and as an absolute URI; for other domains, raw IPs and the host gateway the proxy itself answers 403 |
| 4. package managers | `go mod tidy`, `npm ci --ignore-scripts`, Node `fetch()` with `NODE_USE_ENV_PROXY`, `pip download`, `cargo fetch`, all through the proxy |
| 5. attach after create | a container made on the default network (as for image and feature builds) moves to the task network and loses direct egress |
| 6. compose | a service project (`-p drydock-s4`) on the task network: reachable by name, no egress, no host ports |
| 7. devcontainer CLI | `build --additional-features` on the default network, then `up --override-config` on the task network; the injected feature is present, the workspace is writable, and there's no direct egress |

The proxy is a **stub** (tinyproxy, domain allowlist, default deny). Method and path rules, such as
GET/HEAD only on registries, belong to the real M2 proxy and aren't tested here.

## Run

```sh
spikes/s4/run.sh docker     # rootless Docker: DOCKER_HOST must point at the rootless socket
spikes/s4/run.sh podman     # Podman (rootless by default)
```

Each run takes a few minutes, most of it pulling images the first time. It writes
`spikes/s4/out/<runtime>.log`, plus every check's full output in `<runtime>.full.log` (both git-ignored), with RFC 1918 IPs, `$HOME` and the host name masked.
Read the log before sharing it. Everything it creates is named `drydock-s4-*` and removed at the
end; images are kept.

Optional:

- **The devcontainer CLI** for section 7: `npm i -g @devcontainers/cli@0.93.0`. Without it, the
  section is skipped.
- **Image overrides:** `ALPINE_IMAGE`, `GO_IMAGE`, `NODE_IMAGE`, `PY_IMAGE`, `RUST_IMAGE`,
  `REDIS_IMAGE`, and `DEVCONTAINER` for the CLI path.

## Setting up the runtimes

Don't add your user to the `docker` group: that's root-equivalent.

- **Rootless Docker** (Docker Engine already installed): install the rootless extras package, then

  ```sh
  dockerd-rootless-setuptool.sh install
  systemctl --user enable --now docker
  export DOCKER_HOST=unix://$XDG_RUNTIME_DIR/docker.sock
  docker info --format '{{.SecurityOptions}}'    # should include name=rootless
  ```

  For `run.sh`, the Compose v2 plugin must be available to the rootless CLI.
- **Podman:** install `podman` plus `netavark` and `aardvark-dns` (the default network backend), and
  `podman-compose` or the Docker Compose binary for `podman compose`. Check with
  `podman info --format '{{.Host.Security.Rootless}} {{.Host.NetworkBackend}}'`.
