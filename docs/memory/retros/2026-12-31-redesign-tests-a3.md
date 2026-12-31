# Retro: redesign-tests-a3 (2026-12-31)

Applied by docs on branch `retro/redesign-tests-a3`, from `agentbus retro show redesign-tests-a3`, whose output follows unchanged. The one row was accepted (entry `1798702766647-0`) and is applied with its trailers.

```text
retro redesign-tests-a3 · routed · owner architect · ask 1798669153948-0
Root cause: two of the four rejects (1798664637694-0, 1798666582827-0) came from one assertion that allowed a margin, first an hour, then one quarter each side; the wrong builds I ran were wrong everywhere or at the ends, so none fell inside the margin, and each round narrowed it without asking which results are right at that exact input. The findings of 1798662196019-0 and 1798661415079-0 are already covered by the rule on one wrong build per sentence, merged after they were given.
1. accepted (1798702766647-0) · skill · roles/architect.md · 93780a56543af9d388b25ce9e9fb995298e3deb3
   lesson: A margin in an acceptance test hides every wrong build that falls inside it.
   change: Extends the wrong-build rule: a test that accepts several results justifies each at that input, and one wrong build is off by the smallest step in the middle only. No conflict.
   evidence: 1798664637694-0, 1798666582827-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: 9b5e172cc8db9228f37653f1c9238b31e40b4fbfb087daa3ba12f9b42466bc57
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -56,6 +56,8 @@ wrong goes back to the architect, who fixes it on a branch of its own. A small t
   |  straight to a coder without a spec, needs no acceptance tests.
   |  Before their first challenge, list each sentence of the spec they cover beside one wrong build that breaks it
   |  alone, and run that build: its test must fail. A sentence with no such build is named in the challenge as not tested.
   | +A test that accepts more than one result (a tolerance, a range, a share of the output) states why each is right at that
   | +exact input, and one of its wrong builds is off by the smallest step in the middle only, with both ends right.
   |  
   |  Premises: every "X already does Y" a rule relies on cites the writer/reader (file:line) or the live count that
   |  shows it; a premise about an external system's output (Redis, git, a CLI) cites a probe run on a throwaway instance; a claim not shown is not a premise.
```
