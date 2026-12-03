# Retro: onboarding-build (2026-12-03)

Applied by docs on branch `retro/onboarding-build`, from `agentbus retro show onboarding-build`, whose output follows unchanged. Row 1 was accepted by the person's typed yes and is applied, in its own commit with its trailers. `skills/agent-bus/SKILL.md` had changed since propose; the proposal's anchor was still there, and the sentences added since are kept.

```text
retro onboarding-build · routed · owner coder · ask 1796255725585-0
Root cause: onboarding's own rejects repeat one fault three times: an approval read from a record any agent can write. b1 let the plan:draft key (every agent writes it) pass without binding it to its adoption ask; c1 carried a cached ask id into a newly read draft unchecked; d2 trusted the grade subject in the architect-written state.json. I checked that the approval existed, never that it was given to this exact record.
1. accepted (1796255779218-0) · skill · skills/agent-bus/SKILL.md · b378db853620648b8f77965e4e11593ded5d20dc
   lesson: An approval or a verdict is bound to the exact thing approved (its id, head or hash), checked when it is used; a record any agent can write (a draft key, a state file) never carries the approval itself.
   change: In the challenge paragraph, after "run or grep the non-test caller of every command, flag or behaviour your notes name.", add: "An approval your code honours is bound to the exact record it approved (id, head, hash) and checked at use; a key or file any agent writes never carries it." No conflicting rule in the file.
   evidence: 1795868951646-0, 1795868973263-0, 1795889787568-0, 1795939712926-0
   changed since propose (7046755b563204261f19cff8e38c1fac5b894aa3 now): re-read the changed part before applying
note: skills/agent-bus/SKILL.md has 672 lines, past retro.prune_lines (400): a pruning pass may be due
```
