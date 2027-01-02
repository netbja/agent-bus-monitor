# Retro: code-of-card-spec (2027-01-02)

Applied by docs on branch `retro/code-of-card-spec`, from `agentbus retro show code-of-card-spec`, whose output follows unchanged. The one row was accepted (entry `1798899863463-0`) and is applied with its trailers.

```text
retro code-of-card-spec · routed · owner architect · ask 1798898891043-0
Root cause: a landed test and a fallback of the merge window contradicted the spec (1798887621258-0) because the landed tests were run with the new step off, so no run before the challenge showed the contradiction.
1. accepted (1798899863463-0) · skill · roles/architect.md · e41c85959e3a6946eb98dffe92ccb02811d0297a
   lesson: A new spec can break a landed test that its coder may not edit; only a run with the step on shows it
   change: Add after the rule on landed tests: run them all on the prototype with the step on, before the challenge. No conflict: the rule above it covers the step off
   evidence: 1798887621258-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: 34022e9a09e28af3b5b0ac5c14686875be5eafe316853e27ea404c93546fea5a
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -64,2 +64,4 @@ A landed test changed for a step not built yet keeps, while that step is off, th
   |  branch where the step is on is new. Compare its diff with the base line by line: a split write, a second key or a longer wait hides a regression.
   | +Before the challenge, run every landed acceptance test of the same program on the prototype with the new step on.
   | +One that fails contradicts the spec: adapt the test or the rule in the same branch, since a coder may not edit it.
   |  
```
