- **The concierge runs manual, as security did until security-auto** (concierge-manual, the person's typed answer):
  profile `claude-sonnet-manual`, and `[roles.concierge.tool_rules]` allows only these
  commands, typed exactly: its boot (`agentbus --project concierge status concierge idle
  "concierge online"`, `agentbus --project concierge subscribe --drain --brief concierge`),
  `agentbus config get` of `person.language`, `concierge.context_recent` and
  `concierge.context_read_max`, `agentbus projects`, `agentbus summary --all` and
  `agentbus mem person list`. No wildcard: a read with a free argument (a project's board, thread,
  asks or merge queue, a memory topic) prompts in its pane. Edits, delivery, merge, push and
  commit stay denied; the Codex fallback stays read-only. `claude-sonnet-manual` now ships in
  `roles.toml`, so `examples/roles.specialists.toml` no longer defines it (appending the old copy
  to a current manifest is a duplicate-key error).
