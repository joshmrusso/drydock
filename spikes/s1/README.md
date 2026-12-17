# Spike S1 prototype: Drydock tasks in Beads

`beads-prototype.sh` checks that Beads (`bd`) can hold Drydock's `tasks.yaml` fields. It:

1. Creates a local-only Beads store in a scratch directory. The store is in stealth mode, so
   nothing is committed, and it has no agent files, no git hooks and no Dolt remote.
2. Imports 4 sample tasks shaped like `specs/0001-drydock-v1/tasks.yaml`. Drydock fields go in
   the issue `metadata`, and `depends_on` becomes `blocks` dependencies.
3. Queries the ready set, filters by metadata, and checks that a dependency cycle is refused.
4. Reads the metadata back and compares it exactly with what was written.
5. Walks the claim and close lifecycle and shows how the ready set changes.

Findings and the recommendation are in
[`specs/0001-drydock-v1/spikes/S1-beads.md`](../../specs/0001-drydock-v1/spikes/S1-beads.md).

## Run

```sh
BD=/path/to/bd spikes/s1/beads-prototype.sh            # uses a mktemp dir
BD=/path/to/bd spikes/s1/beads-prototype.sh /tmp/s1x   # or an empty dir of your choice
```

Requirements: bash, git, jq, and `bd` 1.4.0. Download `beads_1.4.0_linux_amd64.tar.gz` from
<https://github.com/gastownhall/beads/releases/tag/v1.4.0> and check it against that release's
`checksums.txt`.

By default the script sets `HOME` to a directory inside the work dir (`ISOLATE_HOME=1`) and sets
`DO_NOT_TRACK=1`. Otherwise `bd` writes a metrics config and an events queue under your real
`~/.config/bd` and `~/.beads`, and it sends anonymous usage metrics by default.

## Expected output (bd 1.4.0)

```
ready (all):              dd-0001-01
ready (assignee=agent):   dd-0001-01
list milestone=M1:        dd-0001-10 dd-0001-11 dd-0001-12
cycle 01->12 refused:     yes
metadata round-trip:      exact for 4 issues
after claim 01:           ready=[]
after close 01 (merged):  ready=[dd-0001-10 dd-0001-11]
after close 10:           ready=[dd-0001-11]
after close 11:           ready=[dd-0001-12]  (12 is assignee=owner: agent filter -> [])
re-import of 01:          status and metadata unchanged
```

The run takes about 5 s. Each `bd` call takes about 55–100 ms.
