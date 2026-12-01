# Retro: cleaning-up-agents-spec (2026-12-01)

Recorded by docs on branch `retro/cleaning-up-agents-spec`, from `agentbus retro show cleaning-up-agents-spec`, whose output follows unchanged. The person rejected both rows, so nothing is applied: this PR delivers only the record.

```text
retro cleaning-up-agents-spec · routed · owner architect · ask 1796130871958-0
Root cause: the spec took seven reject rounds because each revision fixed the section the reviewer named while other sections and questions still broke the stated invariant ("a running owner is never auto-closed"), and the request then stayed open five days after its merge because r2 to r5 were pushed without a new `request review`, so close-on-merge kept judging r1's head and skipped a tip that differed from it.
1. rejected (1796130936521-0) · skill · roles/architect.md · 1da660dbe8f7493f9fbf68d94d9227c439787998
   lesson: Before each revision of a spec that states an invariant, list every section and question that writes the state it protects and check each one against the invariant. Fixing only the section the reviewer named leaves the same contradiction elsewhere for the next round.
   change: After the hand-off paragraph, add: "A spec that states an invariant ('never X', 'always Y'): before each revision's challenge, list every section, question and build step that writes the state it protects, and check each one against it. A reviewer names one breach; the next round finds the one you did not look for."
   evidence: 1795649393865-0, 1795650163686-0, 1795650306387-0, 1795650393262-0, 1795650515626-0, 1795650643396-0
2. rejected (1796131010107-0) · skill · skills/agent-bus/SKILL.md · b378db853620648b8f77965e4e11593ded5d20dc
   lesson: Every revision pushed for review re-runs `request review` on its branch. Close-on-merge judges only the recorded head and skips a tip that differs from it, so a request reviewed once and revised afterwards stays open after its merge.
   change: In the bullet "Put a delivered branch in review", after "its merge closes it.", add: "Re-run it after every revision you push: the merge queue judges only the head it recorded, and a tip that differs is never judged, so the request stays open after its merge."
   evidence: 1795648670814-0, 1796130794444-0
note: skills/agent-bus/SKILL.md has 672 lines, past retro.prune_lines (400): a pruning pass may be due
```
