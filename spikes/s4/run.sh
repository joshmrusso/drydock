#!/usr/bin/env bash
# Spike S4: sandbox topology probe (spec C2.2-C2.4, task 0001-08).
#
# Usage: spikes/s4/run.sh docker|podman
#
# Builds a stub egress proxy on the default network, creates an --internal task network, and
# checks from non-root, no-new-privileges containers on that network:
#   - isolation: no external DNS, no direct egress, no raw-IP egress, no route to the host
#   - the stub proxy: allowlisted domains pass, everything else (raw IPs included) is refused
#   - go mod, npm ci, pip and cargo through the proxy
#   - attaching the task network after a container was created on the default network
#   - a compose service project on the task network
#   - devcontainer CLI: build with --additional-features, then up on the task network
#
# Every result line is PASS (matched the expectation) or FAIL. Output is written to
# spikes/s4/out/<runtime>.log with private IPs, $HOME, the host name and path-embedded user name masked.
# Everything it creates is named drydock-s4-* and removed at the end (images are kept).
set -uo pipefail

RT=${1:-}
case "$RT" in docker | podman) ;; *)
	echo "usage: $0 docker|podman" >&2
	exit 2
	;;
esac
command -v "$RT" >/dev/null || {
	echo "$RT not found on PATH" >&2
	exit 2
}

# Preflight: without a reachable engine every "want=fail" check would pass vacuously.
if ! "$RT" info >/dev/null 2>&1; then
	echo "$RT cannot reach its engine:" >&2
	"$RT" info 2>&1 | grep -i -m1 -E 'error|denied|cannot|refused' >&2
	if [ "$RT" = docker ]; then
		echo "For rootless Docker: export DOCKER_HOST=unix://\$XDG_RUNTIME_DIR/docker.sock (see spikes/s4/README.md)." >&2
		echo "DOCKER_HOST is currently: ${DOCKER_HOST:-<unset>}" >&2
	fi
	exit 2
fi

HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-$HERE/out}
mkdir -p "$OUT"
LOG=$OUT/$RT.log

# Images (fully qualified so Podman does not prompt for a short-name registry).
ALPINE_IMAGE=${ALPINE_IMAGE:-docker.io/library/alpine:3.22}
GO_IMAGE=${GO_IMAGE:-docker.io/library/golang:1.27-alpine}
NODE_IMAGE=${NODE_IMAGE:-docker.io/library/node:24-alpine}
PY_IMAGE=${PY_IMAGE:-docker.io/library/python:3.13-alpine}
RUST_IMAGE=${RUST_IMAGE:-docker.io/library/rust:1-alpine}
REDIS_IMAGE=${REDIS_IMAGE:-docker.io/library/redis:7-alpine}
DEVCONTAINER=${DEVCONTAINER:-devcontainer}
export REDIS_IMAGE

P=drydock-s4
NET_TASK=$P-task
NET_EGRESS=$P-egress
PROXY=$P-proxy
PROXY_URL=http://$PROXY:8888
LABEL=drydock.spike=s4
# The dev container gets its own label: devcontainer --id-label must match only that container
# (with the shared label, --remove-existing-container removed the proxy).
DC_LABEL=drydock.s4.devcontainer=1
# Podman stores local builds as localhost/<name>; a bare short name would be looked up remotely.
LOCAL=
[ "$RT" = podman ] && LOCAL=localhost/
PROXY_IMG=${LOCAL}$P-proxy:latest
CLIENT_IMG=${LOCAL}$P-client:latest
DC_IMG=${LOCAL}$P-dc:latest

redact() {
	local host user
	host=$(hostname 2>/dev/null || true)
	user=$(id -un 2>/dev/null || true)
	local args=(-E
		-e 's/\b10(\.[0-9]{1,3}){3}\b/<private-ip>/g'
		-e 's/\b192\.168(\.[0-9]{1,3}){2}\b/<private-ip>/g'
		-e 's/\b172\.(1[6-9]|2[0-9]|3[01])(\.[0-9]{1,3}){2}\b/<private-ip>/g'
		-e "s#${HOME}#~#g")
	[ "${#host}" -ge 3 ] && args+=(-e "s/\\b${host}\\b/<host>/g")
	# The user name where tools embed it in paths (home dirs, devcontainercli-<user> temp dirs).
	[ -n "$user" ] && args+=(-e "s#/home/${user}\\b#/home/<user>#g" -e "s#devcontainercli-${user}\\b#devcontainercli-<user>#g"
		-e "s#\\(${user}\\)#(<user>)#g")
	sed -u "${args[@]}"
}
FULL=$OUT/$RT.full.log
: >"$FULL"
exec > >(redact | tee "$LOG") 2>&1

PASS=0
FAIL=0
ERROR=0
section() { printf '\n=== %s\n' "$*"; }
info() { printf -- '--- %s\n' "$*"; }

# check NAME ok|fail CMD...: runs CMD, compares success with the expectation, shows output tail.
# Exit 125/126/127 means the runtime could not start the container or command at all: that is
# an ERROR, never a PASS, even when a failure was expected. Returns 0 only on PASS.
check() {
	local name=$1 want=$2
	shift 2
	local out rc got res start=$SECONDS
	out=$("$@" 2>&1)
	rc=$?
	got=ok
	[ "$rc" -ne 0 ] && got=fail
	case "$rc" in
	125 | 126 | 127) res=ERROR ;;
	*) if [ "$got" = "$want" ]; then res=PASS; else res=FAIL; fi ;;
	esac
	case "$res" in
	PASS) PASS=$((PASS + 1)) ;;
	FAIL) FAIL=$((FAIL + 1)) ;;
	ERROR) ERROR=$((ERROR + 1)) ;;
	esac
	printf '%-5s %-58s want=%-4s got=%-4s exit=%-3d %3ds\n' "$res" "$name" "$want" "$got" "$rc" $((SECONDS - start))
	if [ -n "$out" ]; then printf '%s\n' "$out" | tail -n "${TAIL:-6}" | sed 's/^/      | /'; fi
	{ printf '### %s %s (exit %d)\n' "$res" "$name" "$rc"; printf '%s\n\n' "$out"; } | redact >>"$FULL"
	[ "$res" = PASS ]
}

summary() {
	section "summary"
	printf 'runtime=%s  PASS=%d  FAIL=%d  ERROR=%d  log=%s  full output=%s\n' "$RT" "$PASS" "$FAIL" "$ERROR" "$LOG" "$FULL"
}

# abort REASON: later checks depend on this step, so stop instead of reporting vacuous results.
abort() {
	printf '\nABORT: %s\n' "$*"
	summary
	exit 1
}

PENV=(-e "HTTP_PROXY=$PROXY_URL" -e "HTTPS_PROXY=$PROXY_URL" -e "http_proxy=$PROXY_URL"
	-e "https_proxy=$PROXY_URL" -e "NO_PROXY=localhost,redis" -e "no_proxy=localhost,redis"
	-e NODE_USE_ENV_PROXY=1)
# A task container: internal network only, non-root, no-new-privileges.
TASK=(run --rm --network "$NET_TASK" --user 1000:1000 --security-opt no-new-privileges
	-e HOME=/tmp --label "$LABEL")

cleanup() {
	section "cleanup"
	if "$RT" compose version >/dev/null 2>&1; then
		"$RT" compose -p "$P" -f "$HERE/compose.yaml" down -v >/dev/null 2>&1
	fi
	local ids
	ids=$({ "$RT" ps -aq --filter "label=$LABEL"; "$RT" ps -aq --filter "label=$DC_LABEL"; } 2>/dev/null)
	# shellcheck disable=SC2086
	[ -n "$ids" ] && "$RT" rm -f $ids >/dev/null 2>&1
	"$RT" rm -f "$PROXY" "$P-reattach" >/dev/null 2>&1
	"$RT" network rm "$NET_TASK" "$NET_EGRESS" >/dev/null 2>&1
	info "removed drydock-s4 containers and networks (images kept; remove with: $RT image rm $PROXY_IMG $CLIENT_IMG $DC_IMG)"
}

# ---------------------------------------------------------------------------------------------
section "environment"
info "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)  os/arch: $(uname -sm)  runtime: $RT"
"$RT" version 2>&1 | head -n 30
if [ "$RT" = docker ]; then
	"$RT" info --format 'server={{.ServerVersion}} security={{.SecurityOptions}} cgroup={{.CgroupVersion}} storage={{.Driver}}' 2>&1
	info "DOCKER_HOST=${DOCKER_HOST:-<unset>}"
else
	"$RT" info --format 'version={{.Version.Version}} rootless={{.Host.Security.Rootless}} netbackend={{.Host.NetworkBackend}} cgroup={{.Host.CgroupsVersion}} storage={{.Store.GraphDriverName}}' 2>&1
	"$RT" info --format 'rootless-network={{.Host.RootlessNetworkCmd}}' 2>&1
fi
info "compose: $("$RT" compose version 2>&1 | head -n 2 | tr '\n' ' ')"
info "devcontainer CLI: $("$DEVCONTAINER" --version 2>&1 | head -n 1)"

cleanup >/dev/null 2>&1
trap cleanup EXIT

# ---------------------------------------------------------------------------------------------
section "1. setup on the default network (images, proxy build, networks)"
for img in "$ALPINE_IMAGE" "$GO_IMAGE" "$NODE_IMAGE" "$PY_IMAGE" "$RUST_IMAGE" "$REDIS_IMAGE"; do
	TAIL=1 check "pull $img" ok "$RT" pull -q "$img"
done
TAIL=3 check "build stub proxy image (default network)" ok \
	"$RT" build -q -t "$PROXY_IMG" --build-arg "ALPINE_IMAGE=$ALPINE_IMAGE" \
	-f "$HERE/proxy/Containerfile" "$HERE/proxy"
TAIL=3 check "build test client image (alpine + curl)" ok \
	"$RT" build -q -t "$CLIENT_IMG" --build-arg "ALPINE_IMAGE=$ALPINE_IMAGE" \
	-f "$HERE/client/Containerfile" "$HERE/client"
check "create egress network (normal bridge)" ok "$RT" network create "$NET_EGRESS"
check "create task network (--internal)" ok "$RT" network create --internal "$NET_TASK"
check "task network reports internal=true" ok \
	sh -c "$RT network inspect $NET_TASK --format '{{.Internal}}' | grep -qx true"
check "default-network container has egress (apk/feature installs)" ok \
	"$RT" run --rm "$ALPINE_IMAGE" wget -q -T 10 -O /dev/null https://example.com/ ||
	abort "containers on the default network cannot start or reach the internet"
"$RT" image exists "$PROXY_IMG" 2>/dev/null || "$RT" image inspect "$PROXY_IMG" >/dev/null 2>&1 ||
	abort "proxy image was not built"
"$RT" image inspect "$CLIENT_IMG" >/dev/null 2>&1 || abort "client image was not built"
check "start proxy on egress network" ok \
	"$RT" run -d --name "$PROXY" --network "$NET_EGRESS" --security-opt no-new-privileges \
	--label "$LABEL" "$PROXY_IMG"
check "connect proxy to task network" ok "$RT" network connect "$NET_TASK" "$PROXY" ||
	abort "proxy is not running on both networks"
sleep 2
check "task-network container starts" ok "$RT" "${TASK[@]}" "$CLIENT_IMG" true ||
	abort "containers on the task network cannot start"

if [ "$RT" = docker ]; then
	GW=$("$RT" network inspect "$NET_EGRESS" --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}' 2>/dev/null)
else
	GW=$("$RT" network inspect "$NET_EGRESS" --format '{{range .Subnets}}{{.Gateway}}{{end}}' 2>/dev/null)
fi
info "egress network gateway (host side): ${GW:-<unknown>}"

# A TCP probe: "connection refused" or any reply means a route to that host exists.
# reach HOST PORT exits 1 only if nothing answered (unreachable, timed out, name not found).
reach() {
	printf 'out=$(wget -q -T 4 -O /dev/null http://%s:%s/ 2>&1); echo "${out:-<answered>}"; case "$out" in *nreachable*|*"timed out"*|*"bad address"*) exit 1;; *) exit 0;; esac' "$1" "$2"
}

# ---------------------------------------------------------------------------------------------
section "2. isolation (task network, no proxy env)"
C=$CLIENT_IMG
check "runs as uid 1000 with NoNewPrivs=1" ok \
	"$RT" "${TASK[@]}" "$C" sh -c 'id; grep NoNewPrivs /proc/self/status; test "$(id -u)" = 1000 && grep -q "NoNewPrivs:[[:space:]]*1" /proc/self/status'
TAIL=12 check "show resolv.conf, hosts and routes" ok \
	"$RT" "${TASK[@]}" "$C" sh -c 'cat /etc/resolv.conf; echo; cat /etc/hosts; echo; ip route'
check "external DNS name does not resolve (getent)" fail "$RT" "${TASK[@]}" "$C" getent hosts example.com
check "proxy container name resolves (getent)" ok "$RT" "${TASK[@]}" "$C" getent hosts "$PROXY"
check "direct HTTPS to a domain fails" fail \
	"$RT" "${TASK[@]}" "$C" curl -sS -m 5 -o /dev/null https://example.com/
check "direct HTTP to a raw public IP fails" fail \
	"$RT" "${TASK[@]}" "$C" curl -sS -m 5 -o /dev/null http://1.1.1.1/
check "cloud metadata IP unreachable" fail \
	"$RT" "${TASK[@]}" "$C" sh -c "$(reach 169.254.169.254 80)"
if [ -n "${GW:-}" ]; then
	check "host via egress gateway IP unreachable (port 22)" fail \
		"$RT" "${TASK[@]}" "$C" sh -c "$(reach "$GW" 22)"
fi
# The runtimes' built-in host aliases (fixed names, not LAN hosts).
HOST_ALIASES="host.docker.internal host.containers.internal" # gitleaks:allow
for h in $HOST_ALIASES; do
	check "$h unreachable" fail "$RT" "${TASK[@]}" "$C" sh -c "$(reach "$h" 22)"
done

# ---------------------------------------------------------------------------------------------
section "3. stub proxy (task network, explicit curl -x)"
# refused URL: exits 1 only when the proxy itself answered 403 (to CONNECT or to the request).
refused() {
	printf 'r=$(curl -sS -m 10 -o /dev/null -w "http=%%{http_code} connect=%%{http_connect}" -x %s "%s" 2>&1); echo "$r"; case "$r" in *403*) exit 1;; *) exit 0;; esac' "$PROXY_URL" "$1"
}
check "allowlisted domain over CONNECT (https)" ok \
	"$RT" "${TASK[@]}" "$C" curl -sS -f -m 15 -o /dev/null -x "$PROXY_URL" \
	https://proxy.golang.org/github.com/google/uuid/@v/list
check "allowlisted domain, absolute-URI (plain http)" ok \
	"$RT" "${TASK[@]}" "$C" curl -sS -f -m 15 -o /dev/null -x "$PROXY_URL" \
	http://proxy.golang.org/github.com/google/uuid/@v/list
check "other domain over CONNECT: proxy answers 403" fail "$RT" "${TASK[@]}" "$C" sh -c "$(refused https://example.com/)"
check "other domain, absolute-URI: proxy answers 403" fail "$RT" "${TASK[@]}" "$C" sh -c "$(refused http://example.com/)"
check "raw IP over CONNECT (1.1.1.1:443): proxy answers 403" fail "$RT" "${TASK[@]}" "$C" sh -c "$(refused https://1.1.1.1/)"
check "raw IP absolute-URI (http://1.1.1.1): proxy answers 403" fail "$RT" "${TASK[@]}" "$C" sh -c "$(refused http://1.1.1.1/)"
if [ -n "${GW:-}" ]; then
	check "host gateway via proxy: proxy answers 403" fail "$RT" "${TASK[@]}" "$C" sh -c "$(refused "http://$GW:22/")"
fi
info "method and path rules (GET/HEAD only on registries, publish paths blocked) are not in the stub: M2 proxy"

# ---------------------------------------------------------------------------------------------
section "4. package managers through the proxy (task network, non-root)"
FX=$HERE/fixtures
TAIL=4 check "go: go mod tidy + build (proxy.golang.org, sum.golang.org)" ok \
	"$RT" "${TASK[@]}" "${PENV[@]}" -e GOPATH=/tmp/go -e GOCACHE=/tmp/gocache -e GOTOOLCHAIN=local \
	-e GOFLAGS=-modcacherw -v "$FX/go:/fx:ro" "$GO_IMAGE" \
	sh -c 'cp -r /fx /tmp/w && cd /tmp/w && go mod tidy && go build -o /tmp/s4 . && /tmp/s4'
TAIL=4 check "npm: install --package-lock-only, then npm ci --ignore-scripts" ok \
	"$RT" "${TASK[@]}" "${PENV[@]}" -v "$FX/npm:/fx:ro" "$NODE_IMAGE" \
	sh -c 'cp -r /fx /tmp/w && cd /tmp/w && npm install --package-lock-only --no-audit --no-fund && npm ci --ignore-scripts --no-audit --no-fund && node -e "require(\"is-number\")"'
check "node fetch() honours NODE_USE_ENV_PROXY" ok \
	"$RT" "${TASK[@]}" "${PENV[@]}" "$NODE_IMAGE" node -e \
	'fetch("https://registry.npmjs.org/is-number").then(r=>{console.log(process.version, r.status);process.exit(r.ok?0:1)}).catch(e=>{console.error(process.version, e.cause||e);process.exit(1)})'
TAIL=4 check "pip: pip download (pypi.org, files.pythonhosted.org)" ok \
	"$RT" "${TASK[@]}" "${PENV[@]}" -e PIP_DISABLE_PIP_VERSION_CHECK=1 -v "$FX/pip:/fx:ro" "$PY_IMAGE" \
	pip download --no-deps -d /tmp/p -r /fx/requirements.txt
TAIL=4 check "cargo: cargo fetch (index.crates.io, static.crates.io)" ok \
	"$RT" "${TASK[@]}" "${PENV[@]}" -e CARGO_HOME=/tmp/cargo -v "$FX/cargo:/fx:ro" "$RUST_IMAGE" \
	sh -c 'cp -r /fx /tmp/w && cd /tmp/w && cargo fetch'

# ---------------------------------------------------------------------------------------------
section "5. attach the task network after creation on the default network"
R=$P-reattach
if check "create + start container on egress network" ok \
	sh -c "$RT create --name $R --network $NET_EGRESS --label $LABEL $CLIENT_IMG sleep 600 >/dev/null && $RT start $R"; then
	check "before: direct egress works (as for feature installs)" ok \
		"$RT" exec "$R" curl -sS -f -m 10 -o /dev/null https://example.com/
	check "disconnect egress network" ok "$RT" network disconnect "$NET_EGRESS" "$R"
	check "connect task network" ok "$RT" network connect "$NET_TASK" "$R"
	check "after: direct egress fails" fail "$RT" exec "$R" curl -sS -m 5 -o /dev/null https://example.com/
	check "after: external DNS fails" fail "$RT" exec "$R" getent hosts example.com
	check "after: allowlisted domain via proxy works" ok \
		"$RT" exec "$R" curl -sS -f -m 15 -o /dev/null -x "$PROXY_URL" \
		https://proxy.golang.org/github.com/google/uuid/@v/list
else
	info "SKIP rest of section 5: the container did not start"
fi

# ---------------------------------------------------------------------------------------------
section "6. compose service project on the task network"
if "$RT" compose version >/dev/null 2>&1; then
	if TAIL=4 check "compose up -p $P (task network, no host ports)" ok \
		"$RT" compose -p "$P" -f "$HERE/compose.yaml" up -d; then
		sleep 3
		check "task container reaches service by name (redis PING)" ok \
			"$RT" "${TASK[@]}" "$CLIENT_IMG" sh -c 'printf "PING\r\n" | nc -w 3 redis 6379 | grep -q PONG'
		check "service has no direct egress" fail \
			"$RT" compose -p "$P" -f "$HERE/compose.yaml" exec -T redis wget -q -T 5 -O /dev/null https://example.com/
		check "service publishes no host ports" ok \
			sh -c "! $RT compose -p $P -f $HERE/compose.yaml ps --format '{{.Ports}}' | grep -q -- '->'"
	else
		info "SKIP rest of section 6: compose up failed"
	fi
	"$RT" compose -p "$P" -f "$HERE/compose.yaml" down -v >/dev/null 2>&1
else
	info "SKIP: '$RT compose' not available"
fi

# ---------------------------------------------------------------------------------------------
section "proxy log (last 30 lines)"
"$RT" logs --tail 30 "$PROXY" 2>&1

# ---------------------------------------------------------------------------------------------
section "7. devcontainer CLI: build with injected features, then up on the task network"
if command -v "$DEVCONTAINER" >/dev/null 2>&1; then
	WS=$HERE/devcontainer
	DC=(--workspace-folder "$WS" --docker-path "$RT" --id-label "$DC_LABEL")
	OVR=$OUT/override.json
	cat >"$OVR" <<EOF
{
  "name": "drydock-s4",
  "image": "$DC_IMG",
  "remoteUser": "vscode",
  "updateRemoteUserUID": true,
  "runArgs": ["--network=$NET_TASK", "--security-opt=no-new-privileges"],
  "containerEnv": {
    "HTTPS_PROXY": "$PROXY_URL", "HTTP_PROXY": "$PROXY_URL",
    "https_proxy": "$PROXY_URL", "http_proxy": "$PROXY_URL",
    "NO_PROXY": "localhost", "no_proxy": "localhost", "NODE_USE_ENV_PROXY": "1"
  }
}
EOF
	if ! TAIL=8 check "devcontainer build --additional-features (default network)" ok \
		"$DEVCONTAINER" build --workspace-folder "$WS" --docker-path "$RT" --image-name "$DC_IMG" \
		--additional-features '{"ghcr.io/devcontainers/features/node:1":{"version":"24"}}'; then
		info "SKIP rest of section 7: build failed"
	elif ! TAIL=8 check "devcontainer up --override-config (task network)" ok \
		"$DEVCONTAINER" up "${DC[@]}" --override-config "$OVR" --remove-existing-container; then
		info "SKIP rest of section 7: up failed"
	else
		check "exec: injected feature present (node), user is not root" ok \
			"$DEVCONTAINER" exec "${DC[@]}" sh -c 'node --version && id && test "$(id -u)" != 0'
		check "exec: workspace is writable by the remote user" ok \
			"$DEVCONTAINER" exec "${DC[@]}" sh -c 'touch .s4-write-test && rm .s4-write-test && ls -ld .'
		check "exec: direct egress fails" fail \
			"$DEVCONTAINER" exec "${DC[@]}" curl --noproxy '*' -sS -m 5 -o /dev/null https://example.com/
		check "exec: allowlisted domain via proxy works" ok \
			"$DEVCONTAINER" exec "${DC[@]}" curl -sS -m 10 -o /dev/null https://registry.npmjs.org/is-number
	fi
else
	info "SKIP: devcontainer CLI not found. Install: npm i -g @devcontainers/cli@0.93.0 (or set DEVCONTAINER)"
fi


summary
