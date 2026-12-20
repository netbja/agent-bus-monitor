- **A turn lost to an API error (nsw-api-error).** Claude Code launches register `StopFailure` (run instead of `Stop`
  when an API error ends the turn) to `roles turn end`, never the check gate's `turn stop`: the agent reads idle at once.
  `bus.EffectiveState` also reads a **declared** `working` as idle after `dispatch.turn_stale_after` with the client
  seen ready, only for an agent whose turn hooks are proved to run (`bus.TurnHooksProved`: `claude-code` with its
  SessionStart hook's session proof, `ident_session_at`, for this process): an Esc or a lost end hook after the agent
  declared `working`. Grok, Codex and the other clients keep their declared `working`.
