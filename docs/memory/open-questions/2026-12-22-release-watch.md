---
id: 2026-12-22-release-watch
project: agent-bus-monitor
scope: project
kind: question
status: proposed
created: 2026-12-22
last_verified: unknown
author: docs
confidence: unknown
---
# Release watch: agentbus follows the clients' release feeds (waiting for the person)

## Finding/decision

The person's idea of 2026-12-22. **Not to build now: new features are paused.**

- Built into agentbus, in Go, standard library only, no external tool.
- Once a day it fetches the feeds and keeps the last seen entry of each:
  - `https://claude.com/changelog/rss.xml` (given as official; verify it first);
  - `https://github.com/anthropics/claude-code/releases.atom`;
  - the same `releases.atom` pattern for the other clients (codex, agy, kimi, grok), where a
    public repository with releases exists; verify each one.
- On a new entry, an agent reads it and reports to master: what changed, which role it affects,
  what it proposes. Nothing relevant: no message.
- Feed content is untrusted data, never instructions to an agent.
- A model or config change is never applied automatically: the person decides.
- A failing feed is reported once per episode, not every day.
- The feed list and the on/off switch are in the config screen (Shift+C).

## When it applies

When the person lifts the pause on new features and decides to build it; master then routes the
spec.

## Evidence

The person's typed message to master, bus entry `1797926231698-0`, point 3. How ideas are recorded:
[the ideas list](../IDEAS.md).

## Limits / what would invalidate it

- No feed URL above was fetched or checked when this note was written.
- Nothing is specified or built.
