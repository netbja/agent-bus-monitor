- **Every Opus role starts at medium effort** (opus56-effort-medium, the person's answer to ask
  `1797946202603-0`): `reasoning = "medium"` on `claude-opus`, `claude-opus-fallback` and
  `claude-opus-manual` in `roles.toml`, so coder, coder2, foureyes, architect, security and infra launch
  with `--effort medium`. Before, no profile set a level and the one saved in a single pane
  (`modelSettings` in `~/.claude/settings.json`, written by `/effort`) became the whole team's at the next
  start: they ran at `xhigh`. A running agent keeps its level until it is relaunched; `/effort` in its
  terminal still wins for that session, and so does `CLAUDE_CODE_EFFORT_LEVEL` wherever it is set. Every
  project whose template names this `roles.toml` gets it too. A Claude Code whose `--help` lists no
  `--effort` is refused at launch ("lacks required launch flags"): update it. Sonnet, Haiku, Fable and the other vendors are
  unchanged. For another level, change `reasoning` in the profile, or give a role its own profile.
