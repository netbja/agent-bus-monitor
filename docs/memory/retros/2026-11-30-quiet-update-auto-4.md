# Retro: quiet-update-auto-4 (2026-11-30)

Applied by docs on branch `retro/quiet-update-auto-4`, from `agentbus retro show quiet-update-auto-4`, whose output follows unchanged. Rows 2 and 3 were accepted by the person's typed yes and are applied, one commit each with their trailers. Row 1 was rejected and is not applied.

```text
retro quiet-update-auto-4 · routed · owner coder2 · ask 1796023201739-0
Root cause: reviewers rejected my heads again and again for one of two faults -> a read whose failure yielded an empty or ok answer (fail open), or an operator text that named a command or behaviour no code has -> I tested the happy path and the code's own branches, never "what does this read give when it fails" nor "does the named command exist" -> neither question is part of the implementer's checklist before a challenge.
1. rejected (1796023266428-0) · skill · roles/coder.md · 2447ca028e3ab383ab1b2b97d1c750c3f5551362
   lesson: Before a challenge, list every read the change adds (Redis, git, gh, /proc, a file) and what its failure yields: it must be unknown, refused or kept from the last good read, never ok, empty or clean. Test one failure per read.
   change: Add one bullet under the work rules: "Fail closed: for each read your change adds, name what its failure yields and test it; a failed or partial read is unknown, never ok, empty or clean."
   evidence: 1795638151611-0, 1795638855208-0, 1795655733238-0, 1795856716535-0, 1795980722538-0, 1795980994377-0
2. accepted (1796023286040-0) · skill · roles/coder2.md · 15b2dd5dd1d9473803236530db3449af0691e619
   lesson: The same rule for the second implementer, who reads its own role file.
   change: Add the same bullet under "Working beside coder": "Fail closed: for each read your change adds, name what its failure yields and test it; a failed or partial read is unknown, never ok, empty or clean."
   evidence: 1795638151611-0, 1795638855208-0, 1795655733238-0, 1795856716535-0, 1795980722538-0, 1795980994377-0
3. accepted (1796023304654-0) · skill · skills/agent-bus/SKILL.md · b378db853620648b8f77965e4e11593ded5d20dc
   lesson: A command, flag or behaviour named in an operator note, a health remediation, a help text or a spec claim is checked against the code before the challenge: the command exists, the flag is read, the behaviour has a caller.
   change: In the challenge checklist, add: "Every command, flag or behaviour your notes, remediations or help name: run it or grep its non-test caller first; a text never names what the code does not do."
   evidence: 1795648307654-0, 1795656442228-0, 1795656458200-0, 1795867698218-0, 1795981271754-0
note: skills/agent-bus/SKILL.md has 672 lines, past retro.prune_lines (400): a pruning pass may be due
```
