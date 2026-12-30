# Retro: redesign-tests-a2 (2026-12-30)

Applied by docs on branch `retro/redesign-tests-a2`, from `agentbus retro show redesign-tests-a2`, whose output follows unchanged. The one row was accepted (entry `1798649747842-0`) and is applied with its trailers.

```text
retro redesign-tests-a2 · routed · owner architect · ask 1798649376667-0
Root cause: the acceptance tests were tried only against wrong builds their author thought of (14), not against one per sentence of the spec; the reviewers found eight more that passed, in three rounds.
1. accepted (1798649747842-0) · skill · roles/architect.md · 8ad719779bd02d1ebc08f9a0e2921521ce765a9c
   lesson: A test suite proves a spec sentence only when a build that breaks that sentence alone fails it; mutants chosen freely leave sentences unread
   change: before the first challenge, one wrong build per spec sentence, run, or the sentence named as not tested
   evidence: 1798637559024-0, 1798639456564-0, 1798640212584-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: bfc03537df16ba2b84261278807fb78e06b881ddef7f6c725334d46a0a5907f1
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -54,6 +54,8 @@
   |  touching `tests/acceptance/` is a guardrail change (the person's typed word), so a test that is
   |  wrong goes back to the architect, who fixes it on a branch of its own. A small task, one sent
   |  straight to a coder without a spec, needs no acceptance tests.
   | +Before their first challenge, list each sentence of the spec they cover beside one wrong build that breaks it
   | +alone, and run that build: its test must fail. A sentence with no such build is named in the challenge as not tested.
   |  
   |  Premises: every "X already does Y" a rule relies on cites the writer/reader (file:line) or the live count that
   |  shows it; a premise about an external system's output (Redis, git, a CLI) cites a probe run on a throwaway instance; a claim not shown is not a premise.
```
