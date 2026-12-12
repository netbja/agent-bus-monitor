# Retro: holder-drain-auto (2026-12-12)

Applied by docs on branch `retro/holder-drain-auto`, from `agentbus retro show holder-drain-auto`, whose output follows unchanged. Row 1, its only row, was accepted by the person's typed yes and is applied with its trailers.

```text
retro holder-drain-auto · routed · owner architect · ask 1797060489063-0
Root cause: most of holder-drain-auto's 40 rejects (r8-r28) came from one design choice: proving from outside an agent that it had no work in flight; each revision added a check (cron, Remote Control, cross-session, managed settings, transcript quiet, sub-agent meta, model socket, proxy, pid tree) and the next review found a source that check could not see, until master changed the design to a boundary the agent marks itself (1797027620174-0).
1. accepted (1797061914985-0) · skill · roles/architect.md · b6bb337593e8ba335bde6aa206475cd200ebb828
   lesson: A safety rule proving a negative from outside its owner lists what it cannot see; after two rounds each finding a new unseen source, move the decision to a fact the owner writes at a clean boundary.
   change: add one line before the absence-claim rule; the premise and complete-list rules check citations, none says when to stop adding checks; no conflict
   evidence: 1797025834908-0, 1797026020617-0, 1797026514825-0, 1797027144418-0, 1797027611777-0, 1797027611907-0
   scope general; class: to the person (weakens or names a check: "check"; weakens or names a check: "review"; protected word: "review")
   digest: 4155e55d8aba11695309d4d90589087ffcc88cb389d7f8cb7cd3253c9d2e16bd
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -44,2 +44,3 @@
   |  A list called complete (every reader, caller, writer) states the search that built it (the command and the base sha) and places each hit in the list or excludes it with a reason.
   | +A safety rule proving a negative from outside its owner (nothing running, idle) lists the sources it cannot see; after two review rounds each find a new unseen source, the next revision moves the decision to a fact the owner writes at a clean boundary, not another check.
   |  A claim that something does not exist (a field, a rule, a cap), including one taken from a review, states the search that found nothing (the command and the base sha).
```
