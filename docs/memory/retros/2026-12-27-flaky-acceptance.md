# Retro: flaky-acceptance (2026-12-27)

Applied by docs on branch `retro/flaky-acceptance`, from `agentbus retro show flaky-acceptance`, whose output follows. One edit: a space was added inside the link on a quoted context line of the patch, because `agentbus mem check` reads links in code blocks too. The one row was accepted (entry `1798357109741-0`) and is applied with its trailers.

```text
retro flaky-acceptance · routed · owner architect · ask 1798325154620-0
Root cause: the first head's retry counted a good fade on the way back into another column as a pass (1798312902866-0, 1798313014674-0), because the retry was checked for keeping its time limits and never with a fault limited to the one move the old test judged.
1. accepted (1798357109741-0) · skill · skills/agent-bus/SKILL.md · dab54beadc02ea181f251a61b0a86f3c9b545cd7
   lesson: A retry that may pass on another case loosens the test
   change: add one rule under "Running tests"; no conflict, no rule on retries exists
   evidence: 1798312902866-0, 1798313014674-0
   scope general; class: to the person (a protected file (skills/agent-bus/SKILL.md); weakens or names a check: "test"; weakens or names a check: "mutant")
   digest: b0e821a6a64528831880398fcd29fcc5e5284d864af02bba8f30f2e844ec9bba
   | diff --git a/skills/agent-bus/SKILL.md b/skills/agent-bus/SKILL.md
   | --- a/skills/agent-bus/SKILL.md
   | +++ b/skills/agent-bus/SKILL.md
   | @@ -261,6 +261,10 @@ person's limits. A run killed at a cap (exit 137, or an allocation that fails un
   |  killed, and a looping mutant killed this way counts as killed. `-race` exceeds the memory cap:
   |  ask the person. Exit codes and limits in full: [references/working-rules.md] (references/working-rules.md).
   |  
   | +A retry added to a flaky test repeats the act the test judged before, and nothing else: a pass on
   | +another case hides a fault that always hits the first. Prove it with a mutant that breaks only that
   | +act: every attempt must fail.
   | +
   |  ## Shared working tree — one checkout, several agents
   |  The team usually shares ONE physical checkout. Read-only git (`log`, `diff`, `show`, `status`) is
   |  always safe; anything that moves HEAD or rewrites the tree is a coordination act:
note: skills/agent-bus/SKILL.md has 492 lines, past retro.prune_lines (400): a pruning pass may be due
```
