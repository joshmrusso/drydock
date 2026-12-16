# ADR 0001: CLI framework

- **Status:** accepted
- **Date:** 2026-12-16
- **Task:** 0001-01

## Context

`drydock` needs about 15 subcommands: check, run, serve, doctor, review, spec, tasks, task, lesson,
stats, upgrade, rotate-claude-token, and so on. Some take nested verbs (`task ls`,
`lesson approve`). Drydock is security-sensitive. It holds the GitHub App key, and in v1 its
pinned binary is the only thing enforcing merge policy, so every dependency adds supply-chain
surface (spec C6.9, C9.6). The development sandbox also can't reach proxy.golang.org.

## Options

1. **Stdlib `flag` + a small command table.** No dependencies. Nested verbs need a few lines each.
   No generated shell completion.
2. **cobra.** The de facto standard. Completions, help and nested commands come for free. It
   brings in cobra and pflag (plus mousetrap on Windows).
3. **urfave/cli or kong.** Similar tradeoffs to cobra.

## Decision

Option 1. `cmd/drydock/main.go` keeps a `map[string]command`. Each subcommand lives in its own
file (`cmd/drydock/<name>.go`), registers itself in `init`, and parses its own flags with a
`flag.FlagSet`. Exit codes are shared: 0 ok, 1 problem found, 2 usage or config error.

## Consequences

- No CLI dependencies. One file per subcommand fits task `touches` globs, so parallel tasks don't
  collide.
- No shell completion. If it's wanted later, a small `drydock completion` command can be generated
  from the table.
- If nested verbs grow unwieldy (more than about 3 levels, or shared persistent flags), revisit
  cobra with a new ADR.
