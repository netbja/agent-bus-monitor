# Retro: role-rules-text (2026-12-10)

Applied by docs on branch `retro/role-rules-text`, from `agentbus retro show role-rules-text`, whose output follows unchanged. Row 1 was accepted by the person's typed yes (`1796943507038-0`) and is applied with its trailers in `75b0cc60`.

```text
retro role-rules-text · routed · owner docs · ask 1796939910918-0
Root cause: reject 1796751392062-0 (same finding in 1796752499895-0): my new rule said to ask the person for a credential's value, and I did not trace that an ask's answer is kept in the broker every agent reads; no rule on questions mentioned secrets.
1. accepted (1796943507038-0) · skill · skills/agent-bus/SKILL.md · 00d4d376229663507361f74618d719400f47286e
   lesson: A question to the person never requests a secret's value.
   change: Add three lines to "Questions to the person: one format"; no conflicting rule.
   evidence: 1796751392062-0, 1796752499895-0
   scope general; class: to the person (a protected file (skills/agent-bus/SKILL.md); protected word: "secret"; protected word: "password"; protected word: "token")
   digest: 06c7a26d5a02b2562757cf465ef1e6565b7472d251ca94e6e044f72f7cb4403f
   | diff --git a/skills/agent-bus/SKILL.md b/skills/agent-bus/SKILL.md
   | --- a/skills/agent-bus/SKILL.md
   | +++ b/skills/agent-bus/SKILL.md
   | @@ -153,6 +153,9 @@ question, 2 to 4 options with a one-line consequence, exactly one recommended; f
   |  report it to master with `--needs answer`: one question per report, the options in the text, one
   |  marked recommended; never inside a status report. It asks master, never the person: busmon's For
   |  you lists only a `--needs` report addressed to the person, and only master writes those.
   | +**Never ask for a secret's value** (a password, a key, a token): the answer is kept in the project
   | +broker, where every agent can read it. Ask the person to run the step that needs it, or to give the
   | +value to the tool that needs it.
   |  
   |  ```bash
   |  agentbus report <self> --to master --needs answer "<the question>. A (recommended): … B: …"
note: skills/agent-bus/SKILL.md has 482 lines, past retro.prune_lines (400): a pruning pass may be due
```
