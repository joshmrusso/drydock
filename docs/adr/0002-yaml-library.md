# ADR 0002: YAML library

- **Status:** proposed (needs owner approval per spec C6.9)
- **Date:** 2026-12-16
- **Task:** 0001-10

## Context

`drydock.yaml` must be parsed with unknown keys rejected (to catch typos) and every validation
error reported with file:line. The Go stdlib has no YAML package, and the development sandbox
can't reach gopkg.in or golang.org/x, so only GitHub-hosted modules can be fetched.

## Options

1. **github.com/goccy/go-yaml.** Pure Go, no dependencies of its own, hosted on GitHub. Exposes
   a positioned AST (`parser`, `ast`) and positioned syntax errors; supports strict decoding.
2. **gopkg.in/yaml.v3.** The long-time default; `yaml.Node` carries line/column. Unmaintained
   since 2022 (archived), and gopkg.in is unreachable from the sandbox.
3. **sigs.k8s.io/yaml.** Converts YAML to JSON and decodes with `encoding/json`, so line numbers
   are lost; it also depends on a yaml.v2/v3 fork.

## Decision

Option 1, pinned at v1.19.2. Justification: the only maintained, dependency-free, fetchable YAML
library that gives node positions for file:line errors.

`internal/config` walks the parsed AST itself (instead of decoding into structs) so it can reject
unknown keys and collect all errors in one pass, each with its position.

## Consequences

- One new module in go.mod with no transitive dependencies.
- Config loading depends on goccy's AST types; they are confined to `internal/config/load.go`.
- YAML aliases and tags are rejected in `drydock.yaml` to keep the format plain.
