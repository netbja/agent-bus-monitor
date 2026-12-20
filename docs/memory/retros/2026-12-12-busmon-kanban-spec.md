# Retro: busmon-kanban-spec (2026-12-12)

Applied by docs on branch `retro/busmon-kanban-spec`, from `agentbus retro show busmon-kanban-spec`, whose output follows unchanged. Row 1, its only row, was accepted by the person's typed yes and is applied with its trailers.

```text
retro busmon-kanban-spec · routed · owner architect · ask 1797016694867-0
Root cause: most of busmon-kanban-spec's rejects (1796939109781-0, 1796939676680-0, 1796940031710-0, 1796940158488-0) came from a paste-safety guarantee stated as absolute: it held only where the terminal sends bracketed paste, and the timing guards added to cover the rest let short or slow pastes through, so each revision still promised more than the design gave.
1. accepted (1797016764092-0) · skill · roles/architect.md · b6bb337593e8ba335bde6aa206475cd200ebb828
   lesson: A safety guarantee names the condition it depends on, lists each input it does not cover with a test, and calls a timing heuristic best effort.
   change: add one line after the authority-table rule, before the new-key rule; the premise rules cite code for a claim, none asks a guarantee for its conditions and its uncovered inputs; no conflict
   evidence: 1796939109781-0, 1796939676680-0, 1796940031710-0, 1796940158488-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: 8513fb7ad02b4fde249c5daa75143f7c2122ab7b58f3fb01e3bf15b4e056c2da
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -46,2 +46,3 @@ A claim that something does not exist (a field, a rule, a cap), including one ta
   |  A grant of authority (an allow, an auto-approve, a caller check) carries a table before its challenge: who matches it (each member of a set it names, listed by name, e.g. every entry of bus.ACLRoles), each input that names or proves the caller (argv, env, key, process), who can write that input, and whether the check holds under each planned stage (ACL users, sandbox). An input another agent can write proves nothing.
   | +A safety guarantee ("X never happens") names the condition it depends on (a terminal feature, a timing, a platform), lists each input it does not cover with a test for it, and calls a timing heuristic best effort.
   |  A new key names keys.go's existing bindings for it (global, the panel, an input that is active) and the key test that covers it.
```
