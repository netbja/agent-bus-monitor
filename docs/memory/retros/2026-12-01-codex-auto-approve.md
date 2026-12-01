# Retro: codex-auto-approve (2026-12-01)

Applied by docs on branch `retro/codex-auto-approve`, from `agentbus retro show codex-auto-approve`, whose output follows unchanged. The one row was accepted by the person's typed yes and is applied, in its own commit with its trailers.

```text
retro codex-auto-approve · routed · owner architect · ask 1796148394324-0
Root cause: rejects 1796146749721-0 to 1796147917611-0 (6) → the note granted an authority (a Codex allow running bus writes unprompted, outside the sandbox) and bound it one input at a time: the positional writer, the shared rules layer, verdict's env author, a check needing SCAN under the planned ACL user, a proof read from a key every agent writes → no input's writer was listed before the challenge → each round a reviewer found the next forgeable input.
1. accepted (1796148614577-0) · skill · roles/architect.md · 1da660dbe8f7493f9fbf68d94d9227c439787998
   lesson: A spec granting an authority (an allow, an auto-approve, a caller check) lists before the challenge who can match it, each input naming or proving the caller (argv, env, key, process), who can write each, and whether the check holds under each planned ACL/sandbox stage.
   change: After the "Premises:" paragraph, add: "A grant of authority (an allow, an auto-approve, a caller check) carries a table before its challenge: who matches it, each input that names or proves the caller (argv, env, key, process), who can write that input, and whether the check holds under each planned stage (ACL users, sandbox). An input another agent can write proves nothing." No conflicting rule in the file.
   evidence: 1796146749721-0, 1796146979345-0, 1796147051630-0, 1796147650164-0, 1796147762966-0, 1796147917611-0
```
