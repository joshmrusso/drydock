#!/usr/bin/env bash
# Spike S1 prototype: import Drydock-shaped tasks into Beads (bd) with Drydock
# fields in issue metadata, query the ready set, and read the metadata back.
#
# Usage: BD=/path/to/bd spikes/s1/beads-prototype.sh [workdir]
#   BD       bd binary to use (default: bd on PATH). Tested with bd 1.4.0.
#   workdir  scratch directory to create the store in (default: mktemp -d).
#            Must not exist or be empty. Nothing outside it is written, except
#            that bd may create files under $HOME unless ISOLATE_HOME=1 (default).
#
# Requires: bash, git, jq.
set -euo pipefail

BD=${BD:-bd}
WORK=${1:-$(mktemp -d)}
mkdir -p "$WORK"
if [ -n "$(ls -A "$WORK")" ]; then echo "workdir $WORK is not empty" >&2; exit 2; fi
WORK=$(cd "$WORK" && pwd)

# bd writes metrics state and an events queue under $HOME and sends anonymous
# usage metrics by default; DO_NOT_TRACK=1 turns that off. Keep the user's HOME
# untouched unless asked otherwise.
export DO_NOT_TRACK=1
if [ "${ISOLATE_HOME:-1}" = 1 ]; then
  mkdir -p "$WORK/home"
  export HOME="$WORK/home"
  git config --global user.name drydock-spike
  git config --global user.email drydock-spike@localhost
fi
export BD_NON_INTERACTIVE=1 BEADS_ACTOR=drydock

# --- 1. A store Drydock owns: a git dir with .beads kept out of git ---------
# --stealth: nothing is committed (bd excludes .beads via .git/info/exclude).
# --skip-agents/--skip-hooks: no AGENTS.md/CLAUDE.md/.claude/.codex/.cursor
# files and no core.hooksPath rewrite. No Dolt remote: local-only.
STORE="$WORK/store"
mkdir -p "$STORE"
git -C "$STORE" init -q
(cd "$STORE" && "$BD" init -p dd --non-interactive --skip-agents --skip-hooks --stealth -q)
export BEADS_DIR="$STORE/.beads"
bdj() { "$BD" "$@" --json; }

# --- 2. Sample tasks, shaped like specs/0001-drydock-v1/tasks.yaml ----------
# (JSON instead of YAML so the prototype needs only jq.)
SPEC=specs/0001-drydock-v1
TASKS=$(cat <<'EOF'
[
 {"id":"0001-01","title":"Repo scaffold","kind":"setup","assignee":"agent","milestone":"M0",
  "description":"Go module, cmd/drydock, internal/* doc stubs.","depends_on":[],
  "touches":["go.mod","go.sum","cmd/**","internal/**/doc.go"],"acceptance":[],
  "verify":["go build ./...","go vet ./...","go run ./cmd/drydock version"],
  "risk":"low","category":"setup","role_hint":"coder.default"},
 {"id":"0001-10","title":"Check config schema and loader","kind":"code","assignee":"agent","milestone":"M1",
  "description":"drydock.yaml schema, loader and presets.","depends_on":["0001-01"],
  "touches":["internal/config/**"],"acceptance":["AC-1"],
  "verify":["go test ./internal/config/..."],
  "risk":"low","category":"small-fix","role_hint":"coder.default"},
 {"id":"0001-11","title":"Failure model and report writer","kind":"code","assignee":"agent","milestone":"M1",
  "description":"Normalized failure model; report writer.","depends_on":["0001-01"],
  "touches":["internal/check/report*.go","internal/check/failure*.go"],"acceptance":["AC-2"],
  "verify":["go test ./internal/check/...","echo \"quotes\" && test 1 -lt 2"],
  "risk":"medium","category":"feature","role_hint":"coder.default"},
 {"id":"0001-12","title":"Checks runner","kind":"code","assignee":"owner","milestone":"M1",
  "description":"Runs tiers; needs 10 and 11.","depends_on":["0001-10","0001-11"],
  "touches":["internal/check/runner*.go"],"acceptance":["AC-1","AC-2","AC-3"],
  "verify":["go test ./internal/check/..."],
  "risk":"medium","category":"feature","role_hint":"coder.strong"}
]
EOF
)

bead_id() { echo "dd-$1"; }   # Beads ids must carry the store prefix.

# Metadata: flat, top-level, "drydock_"-prefixed keys. bd can filter only on
# top-level scalar keys (--metadata-field k=v); nested paths do not match.
metadata_for() {
  jq -c --arg spec "$SPEC" '{
    drydock_v: 1, drydock_task_id: .id, drydock_spec: $spec,
    drydock_kind: .kind, drydock_assignee: .assignee, drydock_milestone: .milestone,
    drydock_touches: .touches, drydock_acceptance: .acceptance, drydock_verify: .verify,
    drydock_risk: .risk, drydock_category: .category, drydock_role_hint: .role_hint }'
}

# --- 3. Import: upsert issues, then reconcile dependencies -------------------
# Two passes so depends_on can point at tasks later in the file.
n=$(jq length <<<"$TASKS")
for i in $(seq 0 $((n - 1))); do
  t=$(jq -c ".[$i]" <<<"$TASKS")
  id=$(bead_id "$(jq -r .id <<<"$t")")
  meta=$(metadata_for <<<"$t")
  title=$(jq -r .title <<<"$t"); desc=$(jq -r .description <<<"$t")
  if "$BD" show "$id" --json >/dev/null 2>&1; then
    # Update content only; never touch status (Drydock owns lifecycle).
    # Note: --metadata MERGES top-level keys, so removed keys need --unset-metadata.
    bdj update "$id" --title "$title" --description "$desc" --metadata "$meta" >/dev/null
  else
    bdj create "$title" --id "$id" -t task --description "$desc" --metadata "$meta" >/dev/null
  fi
done
for i in $(seq 0 $((n - 1))); do
  t=$(jq -c ".[$i]" <<<"$TASKS")
  id=$(bead_id "$(jq -r .id <<<"$t")")
  want=$(jq -r '.depends_on[]' <<<"$t" | while read -r d; do bead_id "$d"; done | sort)
  have=$(bdj dep list "$id" | jq -r '.[] | select(.dependency_type=="blocks") | .id' | sort)
  for d in $(comm -23 <(echo "$want") <(echo "$have")); do bdj dep add "$id" "$d" >/dev/null; done
  for d in $(comm -13 <(echo "$want") <(echo "$have")); do bdj dep remove "$id" "$d" >/dev/null; done
done

# --- 4. Queries ---------------------------------------------------------------
ready_ids() { bdj ready "$@" | jq -r '[.[].id] | join(" ")'; }
echo "ready (all):              $(ready_ids)"
echo "ready (assignee=agent):   $(ready_ids --metadata-field drydock_assignee=agent)"
echo "list milestone=M1:        $(bdj list --metadata-field drydock_milestone=M1 | jq -r '[.[].id]|sort|join(" ")')"

# A cycle must be refused.
if "$BD" dep add dd-0001-01 dd-0001-12 --json >/dev/null 2>&1; then
  echo "FAIL: cycle accepted"; exit 1
else
  echo "cycle 01->12 refused:     yes"
fi

# --- 5. Round-trip check: metadata read back == metadata written ------------
fail=0
for i in $(seq 0 $((n - 1))); do
  t=$(jq -c ".[$i]" <<<"$TASKS")
  id=$(bead_id "$(jq -r .id <<<"$t")")
  if ! diff <(metadata_for <<<"$t" | jq -S .) <(bdj show "$id" | jq -S '.[0].metadata') >/dev/null; then
    echo "round-trip MISMATCH for $id"; fail=1
  fi
done
[ $fail = 0 ] && echo "metadata round-trip:      exact for $n issues"

# --- 6. Lifecycle as Drydock would drive it -----------------------------------
# Drydock keeps its rich state machine in SQLite and maps it onto three Beads
# statuses: open (ready..needs_human), in_progress (claimed..merge_queue),
# closed (merged/cleaned/abandoned). Closing = "merged to main".
bdj update dd-0001-01 --claim >/dev/null
echo "after claim 01:           ready=[$(ready_ids)]"
bdj close dd-0001-01 --reason "merged abc123" >/dev/null
echo "after close 01 (merged):  ready=[$(ready_ids)]"
bdj close dd-0001-10 --reason "merged def456" >/dev/null
echo "after close 10:           ready=[$(ready_ids)]"
bdj close dd-0001-11 --reason "merged 789abc" >/dev/null
echo "after close 11:           ready=[$(ready_ids)]  (12 is assignee=owner: agent filter -> [$(ready_ids --metadata-field drydock_assignee=agent)])"

# --- 7. Re-import is idempotent --------------------------------------------
before=$(bdj list --all | jq -S '[.[] | {id,status,metadata}]')
# (re-run section 3 body for one task to show update path keeps status)
t=$(jq -c '.[0]' <<<"$TASKS")
bdj update dd-0001-01 --title "$(jq -r .title <<<"$t")" --metadata "$(metadata_for <<<"$t")" >/dev/null
after=$(bdj list --all | jq -S '[.[] | {id,status,metadata}]')
[ "$before" = "$after" ] && echo "re-import of 01:          status and metadata unchanged"

echo
echo "metadata of dd-0001-11 as read back:"
bdj show dd-0001-11 | jq '.[0].metadata'
echo "store: $STORE (git status: $(git -C "$STORE" status --porcelain | wc -l) changes, $(git -C "$STORE" log --oneline 2>/dev/null | wc -l) commits)"
