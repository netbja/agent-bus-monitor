---
id: 2026-12-23-native-broker
project: agent-bus-monitor
scope: project
kind: decision
status: active
created: 2026-12-23
last_verified: 2026-12-23
author: claude-cloud
confidence: verified
---
# A native broker replaces Redis (active)

## Finding/decision

**A small broker of our own, inside the `agentbus` binary, will replace Redis and its Docker container:
one SQLite file per project, eight operations, local by default.** The person decided it on 2026-12-23,
after refusing an embedded Valkey as too heavy. The history files and the backups stay. agentbus never
gets a migration option: a one-shot script outside the binary will copy Redis to SQLite.

Step 1 changes no engine: every rule goes through one Go interface (`broker`), still run by Redis. The
pilot is the ideas; no other family is converted before the person has seen its figures.

**The engine, chosen by the person the same day after a benchmark: one Go process per host on a unix socket, SQLite
through `modernc.org/sqlite`, `synchronous=FULL`.** Their reason: no more Docker. FULL costs a disk flush per
message (6.7 ms on their laptop, where Redis `everysec` answers in 1.2 ms) and loses nothing at a power cut, where
`NORMAL` lost confirmed writes. Embedded NATS, mattn (cgo) and ncruces were measured and set aside. Its design is
written, not built; no project moves before the person says so.

## When it applies

Any new rule or key in `bus/`: do not add a Lua script or a file importing go-redis. Read, decide in
Go, and write with one guarded `Apply`. A rule that seems to need a ninth operation is reported, not added.

## Evidence

- Spec: [one Go interface in front of Redis](../../superpowers/specs/2026-12-23-broker-interface-design.md),
  with the operation each of the 151 scripts becomes.
- Spec: [the native broker](../../superpowers/specs/2026-12-23-native-broker-design.md): figures in §2, order in §10,
  what the person still decides in §11.
- The person's words are in the project's Claude Code thread of 2026-12-23, not on the bus.

## Limits / what would invalidate it

The native engine is specified, not built. No project can run on it while one rule is still a Lua script: until a
family is converted, a fix to it stays in Lua. The figures are a prototype's, on Linux only; macOS, WSL and a power cut
of the whole broker are not measured.
