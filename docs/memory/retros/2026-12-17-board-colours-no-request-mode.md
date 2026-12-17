# Retro: board-colours-no-request-mode (2026-12-17)

Applied by docs on branch `retro/board-colours-no-request-mode`, from `agentbus retro show board-colours-no-request-mode`, whose output follows unchanged. Row 1, its only row, was accepted by the person's typed yes and is applied with its trailers.

```text
retro board-colours-no-request-mode · routed · owner coder · ask 1797485443804-0
Root cause: removing busmon's recap mode, each round fixed only the stale mentions a reviewer named -> the next reviewer found more -> the repo-wide grep was cut by head -30, filtered by loose regexes, and skipped tests -> no rule says a removal's invariant is a whole-repo grep whose remaining hits are named.
1. accepted (1797485527326-0) · context · CLAUDE.md · 96a69f68dde1c8578d057d625a8ce7ea11459342
   lesson: A removal greps the whole repository for the removed names, uncut, and the challenge names every remaining hit as kept on purpose
   change: one bullet in Rules that bite every agent
   evidence: 1797468242211-0, 1797469277272-0, 1797469859710-0, 1797470390478-0, 1797470834602-0
   scope project; class: to the person (a protected file (CLAUDE.md); weakens or names a check: "test")
   digest: 5e550c8ff537d87e50deed6048dcbaa6c820ba73cd3f9153b7689cace418656f
   | --- a/CLAUDE.md
   | +++ b/CLAUDE.md
   | @@ -102,6 +102,10 @@ Short forms; the full text, with the reasons, is in the two documents below.
   |    fails the suite.
   |  - **AGENTS.md carries a copy of the memory index**: edit `docs/memory/INDEX.md`, then run
   |    `agentbus mem sync`.
   | +- **A removal greps the whole repository, uncut.** Before the challenge of a change that removes a
   | +  feature, `git grep -i` its names over everything (docs, `docs/operator-notes.d/` fragments, roles,
   | +  skills, test comments and names), never cut by `head`; the challenge names each remaining hit as
   | +  kept on purpose (board-colours took five rounds, 2026-12-17).
   |  - **No PR edits a shared notes file.** An operator note is a fragment: add
   |    `docs/operator-notes.d/<task>.md` (one bullet), or edit the fragment that holds the bullet you change;
   |    never `docs/operator-notes.md`, which `agentbus mem notes` assembles at a release.
```
