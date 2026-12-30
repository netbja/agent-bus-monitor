# Retro: busmon-future-7-docs (2026-12-30)

Applied by docs on branch `retro/busmon-future-7-docs`, from `agentbus retro show busmon-future-7-docs`, whose output follows unchanged. The one row was accepted (entry `1798615459755-0`) and is applied with its trailers.

```text
retro busmon-future-7-docs · routed · owner docs · ask 1798615368871-0
Root cause: both rejects came from docs that stated more than their sources held: a skill and a decision note gave recommended values as the person's decision and left out what overrides a default, because the check before delivery asks for sourced numbers but not for who decided or what changes a default.
1. accepted (1798615459755-0) · skill · skills/agent-bus-docs/SKILL.md · af881d1a395267ba15385b7cf6d74726f520cf50
   lesson: Write a decision or a default only as far as its record goes
   change: two checks added under "Check before you deliver"; no conflict
   evidence: 1798305240636-0, 1798305760986-0
   scope general; class: to the person (removes or changes a line; a protected file (skills/agent-bus-docs/SKILL.md); weakens or names a check: "overrid")
   digest: 53ac373fe0b5050186acaedf579b8ce84bcb0927de6e10b1360748d6f8a47152
   | diff --git a/skills/agent-bus-docs/SKILL.md b/skills/agent-bus-docs/SKILL.md
   | --- a/skills/agent-bus-docs/SKILL.md
   | +++ b/skills/agent-bus-docs/SKILL.md
   | @@ -40,7 +40,10 @@ merges. You never merge, never push `main`, never touch code outside the docs.
   |  4. **Check before you deliver:**
   |     - every command you document runs;
   |     - every link resolves;
   | -   - every number comes from a source you read.
   | +   - every number comes from a source you read;
   | +   - a decision you give the person is in the entry you cite; a value taken from a recommendation,
   | +     with no answer on record, is written as that and listed under limits;
   | +   - a default is written with what overrides it.
   |     - Run the project's doc checks (here: `go run ./cmd/agentbus mem check`).
   |  5. **Commit** on `pr/<c>` (never `main`), and write the request's description to a file outside
   |     the repository (`/tmp/pr-<c>.md`). It says, in this order:
```
