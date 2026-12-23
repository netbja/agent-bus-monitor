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

## When it applies

Any new rule or key in `bus/`: do not add a Lua script or a file importing go-redis. Read, decide in
Go, and write with one guarded `Apply`. A rule that seems to need a ninth operation is reported, not added.

## Evidence

- Spec: [one Go interface in front of Redis](../../superpowers/specs/2026-12-23-broker-interface-design.md),
  with the operation each of the 151 scripts becomes.
- The person's words are in the project's Claude Code thread of 2026-12-23, not on the bus.

## Limits / what would invalidate it

The native engine is neither built nor specified here. The person may stop after the pilot: until they
answer, the families not converted keep their scripts, and a fix to one of them stays in Lua.
