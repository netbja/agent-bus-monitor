---
id: 2026-12-25-wake-on-demand
project: agent-bus-monitor
scope: project
kind: decision
status: active
created: 2026-12-25
last_verified: 2026-12-25
author: coder
confidence: verified
---

## Finding/decision

**The dispatcher itself relaunches a parked agent when work waits for it, on its saved session, in a
terminal it has just created; it then types the wake line there.** The person answered A to Q7 of the
[cleaning-up-agents spec](../../superpowers/specs/2026-11-26-cleaning-up-agents-design.md) (§5,
§12.2) on 2026-12-25. B was to tell master, who would relaunch it.

It **amends in writing** two decisions:

- the [self-repair decision](2026-11-09-self-repair-pane-writer.md): its limit kept an agent whose
  departure was declared from any automatic relaunch. Parking is a declared departure that asks to
  come back, so it alone is taken out of that limit, and not for self-repair, which still leaves a
  parked role alone: only work that waits brings it back;
- "a pop comes back through master only" (the self-repair spec, 4.2), which auto-pop had already
  narrowed: a **parked** pop comes back through the dispatcher too. `required` on a pop is still refused.

What it keeps:

- **The same exception, no wider**: a terminal the dispatcher has just created, the role's own launch
  command, the wake line. Never message text, never an existing terminal, never a fresh session.
- **The same holds as a wake**: nothing while the project is paused or suspended, or the provider or
  the login is held. The work waits. Any other wait reaches master, once per park: no other rule
  escalates about a parked agent. The record of an intentional reboot holds self-repair, not this
  wake: only work that waits starts the agent, and the role's intent keeps a second start out.
- **Self-repair's intent, proof and budget** (1 per 30 min, 3 per 24 h per agent, by default). Only a
  relaunch that fails its proof counts: an agent may park and wake all day. The proof also asks that
  the new process names the parked session. One left without that proof is not the agent back: it
  keeps the park and gets no wake line, until it proves itself or a person starts the role
  (`bus.ParkUnproved`). The mark is on the park record (`tries`), written before the holder is asked:
  it lasts as long as the park, whatever the ledger drops.
- **The profile is the local manifest's**: the park record, which an agent writes, chooses neither the
  profile nor the session; it must agree with the resume record.

- *Why:* a parked agent costs nothing while it waits, and master's turn to bring it back would cost
  what parking saves.

## When it applies

The dispatch service and `agentbus dispatch`, with a holder. It does not depend on
`dispatch.self_repair`.

## Evidence

- Spec §5; Q7 = A, the person's answer, bus entry `1798215195778-0`; master's directive
  `1798215219188-0` (task cleaning-6-wake).
- Code: `dispatch/decide.go` (`ActRelaunch`), `dispatch/park.go`, `internal/dispatchsvc/parkwake.go`.

## Limits / what would invalidate it

Relaunching an agent stopped by any other declared departure (retire, suspend, swap, reload, a
hand-off), or a parked one with nothing waiting for it, breaks the rule instead of extending it.
