# Spike S4: sandbox topology

- **Task:** 0001-08
- **Date:** 2026-12-18
- **Tested on:** the Unix host (linux/amd64, cgroup v2). Podman 6.2.1, rootless, netavark +
  aardvark-dns, pasta, overlay storage. Docker Compose 5.8.1 as Podman's compose provider.
  devcontainer CLI 0.93.0.
- **Not tested:** rootless Docker (see "Not verified"), and running as a dedicated `drydock`
  user. The run used the owner's account.
- **Kit:** [`spikes/s4/`](../../../spikes/s4/): `run.sh podman`. The final run had 54 checks:
  **54 PASS, 0 FAIL, 0 ERROR.**

## Summary and recommendation

- **Recommendation: rootless Podman for v1.** The C2.2–C2.4 topology works as designed under
  Podman with no workarounds:
  - an `--internal` task network
  - a proxy container on both the task network and an egress bridge
  - non-root containers with `no-new-privileges`
  - a compose service project
  - a devcontainer built on the default network and started on the task network
- **Why Podman and not rootless Docker:**
  - Podman is rootless by default, with no daemon and no setup script.
  - Rootless Docker needs an extra package (`dockerd-rootless-setuptool.sh` isn't in the base
    Docker package on the host's distro), a user daemon and `DOCKER_HOST`.
  - Both depend on the same kernel pieces (`/dev/net/tun`, subordinate IDs), so Docker brings no
    isolation advantage.
  - Rootless Docker wasn't run, so this is a recommendation, not a measured comparison. The kit
    runs unchanged with `run.sh docker` if the owner wants the comparison.
- **Drydock drives Podman's own CLI**, plus the devcontainer CLI with `--docker-path podman`.
  Compose goes through `podman compose`, which hands off to docker-compose over the user's
  `podman.socket`. That socket is a Docker-API socket, so C2.2's ban on mounting the socket
  covers it too. Drydock must never pass it into a container.
- **Run as a dedicated unprivileged `drydock` user** (lingering enabled, its own subordinate ID
  range). The devcontainer CLI starts Podman containers with `--userns=keep-id` (below), so the
  container user *is* the host user that runs Podman. A container escape then lands in an
  account that holds only Drydock's own data, not the owner's. A follow-up run as that user is
  still needed.

## Findings

### 1. Host prerequisites

- **`/dev/net/tun` is required.** pasta (Podman's rootless networking) creates a tap device in the
  container's network namespace. The kernel has TUN as a module (`CONFIG_TUN=m`). On the first
  runs it wasn't loaded: the kernel had been upgraded without a reboot, so the running kernel's
  modules were gone from disk. Every networked container and every `RUN` step in a build then
  failed with `Failed to open() /dev/net/tun: No such device`.
  - **Fix:** load `tun` at boot (`/etc/modules-load.d/tun.conf`) and reboot after kernel
    upgrades.
  - **`drydock doctor`** should check that `/dev/net/tun` exists. If it doesn't, the hint should
    be: "load the tun module; if it's not found, reboot".
- **Compose needs `systemctl --user enable --now podman.socket`.** Without it, `podman compose`
  fails, because docker-compose can't reach `$XDG_RUNTIME_DIR/podman/podman.sock`.
- **Locally built images are `localhost/<name>`** under Podman. A bare short name is looked up
  in remote registries and fails ("short-name did not resolve"). Drydock should use fully
  qualified names everywhere.

### 2. Network topology (C2.3)

| Check | Result |
|---|---|
| `podman network create --internal` | `internal=true` |
| Proxy started on the egress bridge, then `podman network connect` to the task network | works |
| Task container: non-root (uid 1000), `NoNewPrivs: 1` | yes |
| Direct HTTPS or HTTP, to a domain or a raw public IP | fails (no route) |
| Cloud metadata `169.254.169.254`, the egress-bridge gateway, `host.containers.internal` / `host.docker.internal` | unreachable (no route) | <!-- gitleaks:allow (runtime alias names) -->
| `getent hosts example.com` | not found |
| `getent hosts drydock-s4-proxy` | resolves |

- **"No DNS resolver" isn't literally what happens, and that's fine.** On an internal network,
  aardvark-dns answers **container names only** and returns NXDOMAIN for everything else; it
  doesn't forward. Name lookup is needed for the proxy (`HTTP(S)_PROXY=http://<proxy>:8888`) and
  for compose service names (`NO_PROXY`). **Spec change for C2.3:** "containers resolve only
  container names on the task network; external names resolve only in the proxy."
- **No route out:** the task network has only its own subnet route. Raw-IP egress fails at the
  network layer before the proxy is involved, and the proxy refuses IP destinations as well
  (below).
- **The runtime adds host aliases to `/etc/hosts`** (`host.containers.internal`, <!-- gitleaks:allow (runtime alias names) -->
  `host.docker.internal`, pointing at a link-local address). Neither can be reached from the task
  network.

### 3. Egress proxy behaviour (stub)

The stub is tinyproxy with a domain allowlist and default deny. It runs as a non-root user with
`no-new-privileges`. Checked with `curl -x`:

| Request | Result |
|---|---|
| CONNECT to an allowlisted domain (`proxy.golang.org:443`) | tunnel set up |
| Absolute-URI `http://` to an allowlisted domain | forwarded |
| Other domain, over CONNECT or absolute-URI | **403** from the proxy |
| Raw IP (`1.1.1.1`), over CONNECT or absolute-URI | **403** |
| Host gateway IP through the proxy | **403** |

- The stub can't do **method and path rules**: registries limited to GET/HEAD, and publish paths
  and GitHub write APIs blocked. Over CONNECT, the proxy sees only `host:port`. **The M2 proxy
  therefore has to terminate TLS for registry domains**, with a Drydock CA injected into the
  container's trust store, to enforce C2.3's method and path rules. The other option is to
  weaken those rules to domain-only for CONNECT. **This is a design decision for the M2 egress
  task.**
- **busybox `wget` can't use a proxy for HTTPS:** it sends `GET https://…` instead of CONNECT,
  and ignores `https_proxy`. This matters for Alpine-based project images: their scripts that
  use `wget` won't get through. Record it in the troubleshooting docs.

### 4. Package managers through the proxy

All ran as uid 1000 on the task network, with only `HTTP(S)_PROXY`, the lower-case variants,
`NO_PROXY` and `NODE_USE_ENV_PROXY=1` set:

| Tool | Command | Domains | Result |
|---|---|---|---|
| Go 1.27 | `go mod tidy && go build` | `proxy.golang.org`, `sum.golang.org` | ok, checksum DB verified |
| npm (Node 24) | `npm install --package-lock-only`, then `npm ci --ignore-scripts` | `registry.npmjs.org` | ok |
| Node `fetch()` | with `NODE_USE_ENV_PROXY=1` | `registry.npmjs.org` | ok (Node 24.24) |
| pip (Python 3.13) | `pip download` | `pypi.org`, `files.pythonhosted.org` | ok |
| cargo | `cargo fetch` | `index.crates.io`, `static.crates.io` | ok |

The proxy log shows each tool using CONNECT to exactly these domains. These are the minimal
registry entries for `egress_default`, per ecosystem.

### 5. Building on the default network, running on the task network (C2.2/C2.3)

Both ways work:

- **Build first, then start on the task network.** This is the one Drydock should use.
  `devcontainer build --additional-features …` runs on the default network, where feature
  installs need egress. `devcontainer up --override-config <file>` then starts the built image
  with `runArgs: ["--network=drydock-<task>", "--security-opt=no-new-privileges"]` and the
  proxy env in `containerEnv`. The container never has direct egress.
- **Reattach:** a container created on the egress network had direct egress. After
  `podman network disconnect` and `connect` to the task network, it lost direct egress and
  external DNS, and the proxy worked. That's useful if a setup step ever needs network access
  before the task starts, but it's the weaker option: the container did have egress at first.

### 6. devcontainer CLI options (with `--docker-path podman`)

```sh
devcontainer build --workspace-folder <clone> --docker-path podman \
  --image-name localhost/drydock-<task>:latest \
  --additional-features '{"<drydock claude-code feature>":{...}}'
devcontainer up --workspace-folder <clone> --docker-path podman \
  --id-label drydock.task=<task> --override-config <generated.json> --remove-existing-container
devcontainer exec --workspace-folder <clone> --docker-path podman --id-label drydock.task=<task> -- <cmd>
```

- **What the CLI adds to `podman run` by itself:**
  - **`--userns=keep-id`:** the container's remote user (uid 1000, `vscode`) maps to the host
    user that runs Podman. Bind-mounted files appear as that user, so the workspace is writable
    with no chown. This is why the **dedicated `drydock` user** matters: a container escape
    lands as that user.
  - **`--security-opt label=disable`:** turns off SELinux labelling. It has no effect on this
    host (no SELinux), but it would weaken isolation on an SELinux host. Record this in the C2.2
    host requirements.
- **It mounts the git root of the workspace folder,** not only the folder. For Drydock the task
  clone *is* the git root, so nothing more is exposed. Still, Drydock must always pass the clone
  root as `--workspace-folder`, never a subfolder of a bigger checkout.
- **`--id-label` must be unique per task.** With a label shared by other containers,
  `--remove-existing-container` removed the proxy, and `up` tried to reuse the wrong container.
  This was found and fixed during the spike. Use `drydock.task=<task-id>`.
- **The override config replaces the repo's `devcontainer.json` for `up`.** Drydock must build
  it from the policy-checked config (C2.2), so the repo's `runArgs` can't undo the network or
  security options.

### 7. Compose services (C2.4)

- **Setup:** `podman compose -p drydock-s4 -f compose.yaml up -d`, with the service on the
  *external* task network and no `ports:`.
- **Result:** the task container reaches the service by name (`redis` PING/PONG). The service
  has no direct egress, and publishes no host ports.

## Spec changes to make (in the M2 task breakdown)

- **C2.2:**
  - The runtime is rootless Podman, run as a dedicated unprivileged `drydock` user with
    lingering enabled.
  - **Host prerequisites:** `/dev/net/tun`, subordinate IDs, netavark/aardvark-dns, and a user
    `podman.socket` for compose, which is never mounted into containers.
  - **devcontainer CLI flags** as in finding 6, including the per-task `--id-label`.
  - **Note** the CLI's automatic `keep-id` and `label=disable`.
- **C2.3:**
  - **DNS:** containers resolve only container names.
  - **The M2 proxy:** TLS termination for registry domains is needed to enforce method and path
    rules. Either decide that, or downgrade those rules to domain-only.
  - **`egress_default` registry entries** from finding 4.
- **`drydock doctor`:**
  - `/dev/net/tun`
  - `podman info` reports `rootless=true` and `netavark`
  - `podman.socket` active
  - The container-runtime check accepts Podman as the primary runtime.

## Not verified

- **Rootless Docker:** not set up on the host. The kit supports it (`run.sh docker` with
  `DOCKER_HOST` pointing at the rootless socket).
- **The dedicated `drydock` user:** lingering, a session without a login, and its own subordinate
  ID range. Re-run the kit as that user before M2's sandbox tasks.
- **IPv6:** the task network had only IPv4 routes, and `::1` was the only v6 address. Egress over
  IPv6 from an internal network wasn't probed.
- **Method and path rules:** the stub doesn't do them (finding 3).
- **Resource limits** (C2.6) and **browser images** weren't part of this spike.
