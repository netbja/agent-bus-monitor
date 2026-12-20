# Retro: harness-audit (2026-12-10)

Applied by docs on branch `retro/harness-audit`, from `agentbus retro show harness-audit`, whose output follows unchanged. Row 1 was accepted by the person's typed yes (`1796939776693-0`) and is applied with its trailers in `23c46ff3`.

```text
retro harness-audit · routed · owner architect · ask 1796939603681-0
Root cause: two of harness-audit's three rejects (1796855653999-0 F1, 1796888632812-0) were claims that something does not exist (no head in the verdict export, no CI loop of 3), one taken unchecked from a reviewer's own absence claim; each was stated without a search, so the next round had to disprove it.
1. accepted (1796939776693-0) · skill · roles/architect.md · 63813762b8e4e709672f087003bf6a90fee242a7
   lesson: An absence claim, including one adopted from a review, states the search that found nothing.
   change: add one line after the complete-list rule, which covers lists, not absence; no conflict
   evidence: 1796855653999-0, 1796888632812-0
   scope general; class: to the person (weakens or names a check: "review"; protected word: "review")
   digest: 297b0e9068922b165ee795ea01112cf213f1854d244fb7a9952070cdeb40a3ac
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -43,2 +43,3 @@ shows it; a premise about an external system's output (Redis, git, a CLI) cites
   |  A list called complete (every reader, caller, writer) states the search that built it (the command and the base sha) and places each hit in the list or excludes it with a reason.
   | +A claim that something does not exist (a field, a rule, a cap), including one taken from a review, states the search that found nothing (the command and the base sha).
   |  A grant of authority (an allow, an auto-approve, a caller check) carries a table before its challenge: who matches it (each member of a set it names, listed by name, e.g. every entry of bus.ACLRoles), each input that names or proves the caller (argv, env, key, process), who can write that input, and whether the check holds under each planned stage (ACL users, sandbox). An input another agent can write proves nothing.
```
