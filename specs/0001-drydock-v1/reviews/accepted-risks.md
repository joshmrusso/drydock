# Accepted risks

Risks the owner has knowingly accepted for spec 0001. Each entry says what could go wrong, what
limits it, and when to look at it again.

## Claude subscription token inside the task container (C2.5)

- **Accepted:** 2026-12-18, by the owner.
- **Why:** Anthropic's terms forbid a proxy that adds a subscription token to requests, and
  `--bare` mode ignores the token (spike S2). An API key through a host proxy would avoid the risk,
  but is billed per token.
- **What could go wrong:** a prompt-injected agent reads the token and gets it out of the container.
- **What limits it:** the egress allowlist, no external DNS, the S2 lockdown flags, a token used only
  by Drydock, and rotation.
- **Look again:** if usage grows beyond 1-2 agents at a time, or if the token leaks.

## Domain-only egress rules (C2.3)

- **Accepted:** 2026-12-22, by the owner, for M2.
- **Why:** filtering by method and path needs the proxy to terminate TLS, with a Drydock CA in every
  container.
- **What could go wrong:** an injected agent sends the Claude token or repo content to
  `api.anthropic.com` using an attacker's API key, or leaks small amounts of data in the paths of
  registry GET requests. Method rules alone wouldn't stop the second one.
- **What limits it:** no domain that accepts writes is allowlisted, apart from inference. In M2 the
  only target repo is Drydock itself, which is public, and the owner merges every PR.
- **Look again:** before the first npm or private repo is opted in, and before auto-merge (M4).
