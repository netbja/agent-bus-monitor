---
id: 2027-01-02-service-modes
project: agent-bus-monitor
scope: project
kind: decision
status: active
created: 2027-01-02
last_verified: 2027-01-02
author: architect
confidence: verified
---

## Finding/decision

**agentbus will have three modes: classic (default, unchanged), simple (one service account) and secure (two).**
The person chose them, then approved r4 of the
[spec](../../superpowers/specs/2027-01-02-server-mode-design.md), on 2027-01-02. Decided, not built.

- In simple and secure a yes is proven by the uid that the kernel gives, looked up in a file of root's.
- **No agent ever runs as the keeper's account.** Simple runs everything as `agentbus-team`; secure adds `agentbus`.
  Promoting an account that had run agents would keep what they left to start later (review of PR 1501).
- **No step S1 code before PR 1456 and PR 1487 are merged and Redis is entirely removed.** The person's rule.
- A person acts on the team through a local socket with a closed list of acts, not through `sudo`.
- After a planned reboot the team comes back by itself in the two service modes; classic still waits.
- `server check` warns about the forge's own merge button; agentbus imposes nothing there.
- One memory of the person for an installation, said when a second person is added.
- Same rights for every person at first; roles may come later through the one function that decides.

- *Why:* under one account, an agent that sets out to deceive can give a yes in the person's place. A broker
  alone under its own account would be weaker still: it could no longer tell an agent from a person.

## When it applies

Any change to who may write on the native broker, to its paths, or to how services start.

## Evidence

- Spec §11 (the person's answers), §10 (what was tried), PR 1501.
- Acceptance tests of S1: `tests/acceptance/servermode`.

## Limits / what would invalidate it

Secure does not keep agents from each other: they share one uid, their secrets, and can write a reviewer's
verdict. One account for each agent was refused as too heavy (2026-12-05).
