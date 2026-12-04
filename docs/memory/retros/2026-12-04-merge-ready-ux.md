# Retro: merge-ready-ux (2026-12-04)

Applied by docs on branch `retro/merge-ready-ux`, from `agentbus retro show merge-ready-ux`, whose output follows unchanged. Row 1 was accepted by the person's typed yes and is applied, in its own commit with its trailers. `roles/coder.md` is not changed: the proposal leaves that edit for master to route.

```text
retro merge-ready-ux · routed · owner coder2 · ask 1796343154500-0
Root cause: rejects on authorization work (1795980407643-0, 1795980722538-0, 1795980994377-0, 1795981271754-0, 1795981670397-0, 1796037355101-0) → each round found one more property of a proof or authority the change trusts (replayable typed yes, freshness of the queue pass, who writes the proof, a fallback wider than its role) → the author checked each read's failure but not, for each trusted proof, its writer, replay and freshness → no rule asks for that enumeration before the first challenge.
1. accepted (1796364612204-0) · skill · roles/coder2.md · d0364e56ca6ab1f20b9bce3e85bf012892e93320
   lesson: Before challenging a change that trusts a proof or an authority (a typed yes, a verdict, a gate, an identity), name for each: who can write it and how the reader knows it was them, whether it can be replayed, how fresh it must be, and the widest fallback a failed check yields; test each
   change: Extend the existing "Fail closed" bullet with that second sentence (no conflict; roles/coder.md has no "Fail closed" bullet, so the same edit there is for master to route)
   evidence: 1795980407643-0, 1795980722538-0, 1795981271754-0, 1795981670397-0, 1796037355101-0
```
