# Retro: concierge-spec (2026-11-30)

Applied by docs on branch `retro/concierge-spec`, from `agentbus retro show concierge-spec`, whose output follows unchanged. Both proposals were accepted by the person's typed yes, and each is one commit with its `Retro:` and `Approved-By:` trailers.

```text
retro concierge-spec · routed · owner architect · ask 1796022640201-0
Root cause: rejects 1795819187443-0, 1795815812309-0, 1795815514292-0 and 1795853198159-0 → each spec rule rested on a claim about existing behaviour ("closed_on_merge is written", "the fields reach the agent", "the rows are broker-only", "the lines already pass --head") → the claim was written from the design, not read from the code's writers and readers or the live board → a premise no one checked before review, found by the reviewer instead.
1. accepted (1796022723545-0) · skill · roles/architect.md · 1da660dbe8f7493f9fbf68d94d9227c439787998
   lesson: Before a spec rule depends on existing behaviour, find its writers and readers in the code (and the live board when it is data) and cite file:line or the count in the spec; a premise the spec does not cite is checked before the challenge.
   change: Add after "Produce specs and domain models…": a paragraph "Premises: every 'X already does Y' a rule relies on cites the writer/reader (file:line) or the live count that shows it; a claim not shown is not a premise." No conflicting rule in the file.
   evidence: 1795819187443-0, 1795815812309-0, 1795815514292-0, 1795853198159-0
2. accepted (1796022743356-0) · skill · roles/architect.md · 1da660dbe8f7493f9fbf68d94d9227c439787998
   lesson: A spec that binds a busmon key lists that key's current bindings in keys.go (global and the panel's) and how typing in an input reaches it, before choosing it.
   change: Add one line under the same paragraph: "A new key names keys.go's existing bindings for it (global, the panel, an input that is active) and the key test that covers it." No conflicting rule.
   evidence: 1795818183842-0, 1795815597488-0, 1795815617947-0, 1795815100388-0
```
