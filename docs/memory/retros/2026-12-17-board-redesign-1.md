# Retro: board-redesign-1 (2026-12-17)

Applied by docs on branch `retro/board-redesign-1`, from `agentbus retro show board-redesign-1`, whose output follows unchanged. All three rows were accepted by the person's typed yes and are applied with their trailers, one commit each.

```text
retro board-redesign-1 · routed · owner coder2 · ask 1797498272608-0
Root cause: reviewer-codex read a two-dot diff against an origin/dev that had moved on (the spec's r6/r7 merged after the branch's base), so dev's newer spec text looked like the branch rolling it back (git log 7be8d2190 on the spec shows only 3d9f09acb; r6 came with #1203 after the base); foureyes' reject was an invariant (a card with an item never in the fold) tested through one of its two paths, the other-open path's lift surviving a mutant.
1. accepted (1797534563100-0) · skill · roles/reviewer-codex.md · bd4d70b25dac3baffe177de5de31f357bf10de1b
   lesson: Review the diff from the merge-base (three dots); two dots against a moved base show its newer commits reversed
   change: `git diff <base>..<head>` becomes `<base>...<head>`, with the reason
   evidence: 1797488214696-0
   scope general; class: to the person (removes or changes a line; a protected file (roles/reviewer-codex.md); weakens or names a check: "check"; protected word: "merg")
   digest: 5cd8042f01fc119d6fdfa4e73cce273df4654e6c209d57907995129a7d0740eb
   | diff --git a/roles/reviewer-codex.md b/roles/reviewer-codex.md
   | --- a/roles/reviewer-codex.md
   | +++ b/roles/reviewer-codex.md
   | @@ -31,8 +31,10 @@ On boot, once:
   |  A review reaches you as a challenge (or a directive) naming the author, the branch, the commit
   |  and the subject. Then:
   |  
   | -- Read the **actual** diff (`git log`, `git diff <base>..<head>`), not only the author's summary,
   | -  and check it against the task the challenge or its thread states.
   | +- Read the **actual** diff (`git log`, `git diff <base>...<head>`: three dots, from the merge-base),
   | +  not only the author's summary, and check it against the task the challenge or its thread states.
   | +  Two dots against a base that moved on show the base's newer commits reversed, as if the branch
   | +  undid them.
   |  - Look for what breaks: wrong behaviour, a missing case, a test that would pass with the bug,
   |    docs that say something the code does not do. Try a mutation of the rule a test claims to pin
   |    when you doubt it.
2. accepted (1797534574960-0) · skill · roles/foureyes.md · 82a145810767de6cbfa96c3aa3a03df9778ee9f8
   lesson: The same for the other reviewer role, which names no range
   change: a paragraph after the review paragraph: the diff from the merge-base, three dots, with the reason
   evidence: 1797488214696-0
   scope general; class: to the person (a protected file (roles/foureyes.md); protected word: "merg")
   digest: 500a59047f1875fe0cc12f3d877ddad5cd56e0ca3f7c93674939f61ed36052f1
   | diff --git a/roles/foureyes.md b/roles/foureyes.md
   | --- a/roles/foureyes.md
   | +++ b/roles/foureyes.md
   | @@ -38,6 +38,9 @@ check it against the task's Definition of Done, and
   |  `challenge`/`verdict` gate for a genuine blocking risk (money-path, prod migration), not
   |  routine per-task review.
   |  
   | +The diff runs from the merge-base: `git diff <base>...<head>`, three dots. Two dots against a base
   | +that moved on show its newer commits reversed, as if the branch undid them.
   | +
   |  Every claim that a module reads a setting or a field (help text, the registry's `ReadBy`, a
   |  spec's "as built", a doc comment) needs a caller: grep the code outside tests for that read. A
   |  claim with no non-test caller is a finding: the person can change the setting and nothing
3. accepted (1797534576571-0) · context · CLAUDE.md · d8639f3380f7da6246f2832aa140fee08856d130
   lesson: An invariant reached by several paths gets a test per path
   change: one rule in "Rules that bite every agent"
   evidence: 1797488591926-0
   scope project; class: to the person (a protected file (CLAUDE.md); weakens or names a check: "test"; weakens or names a check: "mutant")
   digest: 653ff16d780876fd54578ea2d063a995cc638e460bffdb506ee4e265c64c44b0
   | diff --git a/CLAUDE.md b/CLAUDE.md
   | --- a/CLAUDE.md
   | +++ b/CLAUDE.md
   | @@ -108,2 +108,4 @@ Short forms; the full text, with the reasons, is in the two documents below.
   |    kept on purpose (board-colours took five rounds, 2026-12-17).
   | +- **An invariant gets a test per path into it.** Several branches reach one rule: test each
   | +  (board-redesign-1: one path tested, the other's mutant survived).
   |  - **No PR edits a shared notes file.** An operator note is a fragment: add
```
