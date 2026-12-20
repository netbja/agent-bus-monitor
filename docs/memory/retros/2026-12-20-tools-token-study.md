# Retro: tools-token-study (2026-12-20)

Applied by docs on branch `retro/tools-token-study`, from `agentbus retro show tools-token-study`, whose output follows unchanged. The one row was accepted by the person's typed yes and is applied with its trailers, one commit.

```text
retro tools-token-study · routed · owner architect · ask 1797772510252-0
Root cause: three of the four rejects came from a fact repeated without re-reading its owner (reject 1797755012007-0 named a rule set from line numbers and I kept a reviewer's "deny" for a rule that sits in an ask list, reject 1797770010464-0; reject 1797768558098-0: a state read in one project became a recommendation for a machine-wide file) -> the spec stated it as checked -> each cost one review round.
1. accepted (1797783204305-0) · skill · roles/architect.md · 29bda5ff71add2ced8d7412e7ae544614e25eacb
   lesson: Re-read at its owner any fact taken from a reviewer or a line number, and keep a recommendation inside what was measured
   change: add one sentence at the end of the premises block; no existing line changed, no conflict with the "does not exist" rule, which covers absence only
   evidence: 1797755012007-0, 1797770010464-0, 1797768558098-0
   scope general; class: to the person (weakens or names a check: "review"; protected word: "verdict"; protected word: "review")
   digest: a918d5317e5822cd43be94006249c12ae84b19a13a7f1edc1c2eedb898d99bf8
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -66,2 +66,3 @@ A safety guarantee ("X never happens") names the condition it depends on (a term
   |  A new key names keys.go's existing bindings for it (global, the panel, an input that is active) and the key test that covers it.
   | +A fact taken from a reviewer's verdict or from a line number (the list a rule sits in, a count) is re-read at its owner before the spec repeats it; a state read in one project recommends nothing for another project or for a machine-wide file.
   |  
```
