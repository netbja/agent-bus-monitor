# Retro: retro-apply-quiet-update-auto-4 (2026-11-30)

Applied by docs on branch `retro/retro-apply-quiet-update-auto-4`, from `agentbus retro show retro-apply-quiet-update-auto-4`, whose output follows unchanged. Both rows were accepted by the person's typed yes and are applied, one commit each with their trailers.

```text
retro retro-apply-quiet-update-auto-4 · routed · owner docs · ask 1796024212665-0
Root cause: rejects 1796023585200-0 and 1796023670065-0 → the plan file's checks named tests taken from a spec's test list and its titles and links were written in one pass → I never grepped the named tests in the code, never read the titles for a name, and never asked which tasks the release-notes task describes → three flaws a reviewer found on a head I had called ready.
1. accepted (1796024255250-0) · skill · skills/agent-bus-docs/SKILL.md · 1b6611adebca781f382c9bd26586d396cb5bc423
   lesson: A plan file's check that runs `go test -run` names tests that exist, or says they must run; a docs task's `after` lists every task whose PRs it describes.
   change: Add a bullet under "What you never do" or "How to write": "A plan you write: grep each check's test names in the code (or say the check needs at least one of them to run), and put every task whose PRs a docs task describes in its `after`."
   evidence: 1796023585200-0, 1796023670065-0
2. accepted (1796024274684-0) · skill · skills/agent-bus-docs/SKILL.md · 1b6611adebca781f382c9bd26586d396cb5bc423
   lesson: A title in a repository file says "the person", never a name; the scrub does not catch it.
   change: Add one line under "How to write": "Titles and text in repository files say 'the person', never a name; read each title before you challenge."
   evidence: 1796023585200-0
```
