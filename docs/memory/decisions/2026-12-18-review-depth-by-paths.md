---
id: 2026-12-18-review-depth-by-paths
project: agent-bus-monitor
scope: project
kind: decision
status: active
created: 2026-12-18
last_verified: 2026-12-19
author: coder2
confidence: verified
---

## Finding/decision

**The approvals a change needs follow its class by paths, decided by whoever reads the paths, never
by its author.** The person answered the guardrails plan's Q3 with B on 2026-12-18: one reviewer for
a normal change, agent-bus-monitor included, two for a risky one. `review.Classify` gives one class,
in this order:

- **risky**: a path on the base's `.agentbus/guardrails` (with its floor) or on `review.NeverSmall`,
  or paths that could not be read: 2 approvals, one of them foureyes;
- **docs-only**: every path matches `docs/**` or `*.md`: 1 approval;
- **normal**: everything else: 1 approval.

`agentbus deliver` (from the merge-base diff it delivers) and the merge queue's readiness (from the
class the dispatcher wrote on the row) both call `review.Needed`, so they cannot disagree.
`agentbus review class` prints a branch's class and whom to challenge. `review.depth = off`, the
person's setting, keeps two approvals everywhere; under `paths`, `delivery.single_approval`'s small
rule is ignored. A class needing one approval is refused while another reviewer's latest verdict on
the subject is a reject (single-approval §4.3 kept, `bus.StandingRejecters`): one approval never
answers a reject. One fix round, then the merge rules decide: master does not re-challenge a third
time without the person.

## When it applies

Every project, `review.depth = paths` by default. It amends the [forge delivery
decision](2026-11-02-forge-delivery.md)'s 4-eyes proof (two approvals on the exact head, the
person's rule of 2026-11-17) to the class's approvals; the proof stays bound to the head.

## Evidence

- Spec: [claude-bp guardrails plan](../../superpowers/specs/2026-12-18-claude-bp-guardrails-plan.md)
  §3 (item 4), §3.6 for the rule files; Q3 = B, the person's answer.
- Master's directive `1797709987374-0` (task claude-bp-4).
- Code: `review/needed.go`, `review/depth.go`, `mergequeue/readiness.go`, `cmd/agentbus/deliver.go`,
  `cmd/agentbus/reviewclass.go`.

## Limits / what would invalidate it

A path missing from the guardrail list makes a risky change normal; for this repository the floor and
`review.NeverSmall` bound it, for another project the list is the person's at onboarding. The class is
computed from paths, never from what a change does inside a normal file.
