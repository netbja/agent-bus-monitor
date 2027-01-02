# Retro: merge-box-spec (2027-01-02)

Applied by docs on branch `retro/merge-box-spec`, from `agentbus retro show merge-box-spec`, whose output follows unchanged. The one row was accepted (entry `1798879493760-0`) and is applied with its trailers.

```text
retro merge-box-spec · routed · owner architect · ask 1798878053216-0
Root cause: to make room for the new window, two landed tests were changed for both states of the step. With the step off they typed the word and Enter in two writes, and pressed Left twice, so today's behaviour was no longer held.
1. accepted (1798879493760-0) · skill · roles/architect.md · fee1f58a64af88e1697a6964b3db76e1e3433f0a
   lesson: A landed test adapted to a later step can lose, while that step is off, what it held of today's behaviour, and it still passes.
   change: while the step is off, an adapted landed test keeps its exact keys, writes and waits; its diff is compared with the base
   evidence: 1798849519305-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: 0eed46b2be14da2494b601cc813d8c4eeb8a5efad81b6c8a03792e820831621b
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -62,2 +62,4 @@
   |  exact input, and one of its wrong builds is off by the smallest step in the middle only, with both ends right.
   | +A landed test changed for a step not built yet keeps, while that step is off, the exact keys, writes and waits it had: only the
   | +branch where the step is on is new. Compare its diff with the base line by line: a split write, a second key or a longer wait hides a regression.
   |  
```
