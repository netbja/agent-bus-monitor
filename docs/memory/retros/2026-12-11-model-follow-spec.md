# Retro: model-follow-spec (2026-12-11)

Applied by docs on branch `retro/model-follow-spec`, from `agentbus retro show model-follow-spec`, whose output follows unchanged. Row 1 was accepted by the person's typed yes (`1796943656075-0`) and is applied with its trailers in `75490c61`.

```text
retro model-follow-spec · routed · owner architect · ask 1796943515028-0
Root cause: two of model-follow-spec's three rejects (1796888845430-0 F1, 1796939102299-0) came from building the follow rule on an existing comparison read by its name: it compares the whole suffix, and it drops a bracket tail and a date before comparing, so the spec's variant rule and its authority bound both rested on behaviour the function does not have.
1. accepted (1796943656075-0) · skill · roles/architect.md · 63813762b8e4e709672f087003bf6a90fee242a7
   lesson: A rule built on an existing function cites what it compares and what it drops or normalizes, read in its body.
   change: add one line before the complete-list rule; the premise rule above it asks for a citation, not for what the function drops; no conflict
   evidence: 1796888845430-0, 1796939102299-0
   scope general; class: no rule matched (routing to the peers comes later: you decide)
   digest: 7dc9644b94b0efc49974c32ec701d1646ba832e926ad69aa67a22dba55cb8d11
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -42,2 +42,3 @@ Premises: every "X already does Y" a rule relies on cites the writer/reader (fil
   |  shows it; a premise about an external system's output (Redis, git, a CLI) cites a probe run on a throwaway instance; a claim not shown is not a premise.
   | +A rule built on an existing function cites what that function compares and what it drops or normalizes from its inputs (read in its body, not its name), with an example input for each.
   |  A list called complete (every reader, caller, writer) states the search that built it (the command and the base sha) and places each hit in the list or excludes it with a reason.
```
