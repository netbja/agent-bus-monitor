# Retro: retro-build (2026-12-03)

Applied by docs on branch `retro/retro-build`, from `agentbus retro show retro-build`, whose output follows unchanged. Row 1 was accepted by the person's typed yes and is applied, in its own commit with its trailers.

```text
retro retro-build · routed · owner coder · ask 1796252578417-0
Root cause: retro-build took six rounds; its lasting fault recurs in later tasks: a rule checked by a read before a separate write. Concurrent sendRetro calls both passed findRetro (retro-build-1); plan-lifecycle-1c1 checked one open request via Board, then wrote in another Lua call; cleaning-4b's fenced script rechecked state and owner but not the delivered link the read had checked. I tested each call alone, never two at once.
1. accepted (1796255717325-0) · skill · skills/agent-bus/SKILL.md · c771c2b539a5fb4085b30675051aff58e6164d94
   lesson: A uniqueness, one-open or state rule that guards a write is checked inside the same atomic write (the Lua script), re-checking every condition the earlier read checked; the test runs two writers at once.
   change: In the challenge paragraph, after "run or grep the non-test caller of every command, flag or behaviour your notes name.", add: "A rule that guards a write (unique, one open, a state) is checked in the same atomic script, every condition the earlier read checked included; test two writers at once." No conflicting rule in the file.
   evidence: 1795609916623-0, 1795978118965-0, 1795950846831-0
note: skills/agent-bus/SKILL.md has 457 lines, past retro.prune_lines (400): a pruning pass may be due
```
