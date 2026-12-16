# Drydock

Drydock is a personal, spec-driven software factory. You plan a change with an agent, then approve
the spec. Drydock breaks it into tasks, runs coding agents in sandboxed containers, gates their
work with deterministic checks and a multi-model review panel, and merges through a serial queue.
It reports to you over Telegram. Models are assigned per role in config, so you can compare
vendors and local models.

Status: early development. Design: [specs/0001-drydock-v1/spec.md](specs/0001-drydock-v1/spec.md).
Agent instructions: [AGENTS.md](AGENTS.md).

```sh
make build && bin/drydock version
make check
```
