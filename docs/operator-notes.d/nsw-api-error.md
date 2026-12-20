- **A turn lost to an API error (nsw-api-error).** Claude Code launches register `StopFailure` (run instead of `Stop`
  when an API error ends the turn) to `roles turn end`, never the check gate's `turn stop`: the agent reads idle at once.
  `bus.EffectiveState` also reads a **declared** `working` as idle after `dispatch.turn_stale_after` with the client
  seen ready, for a client with turn hooks only (`bus.TurnHookClient`: `claude-code`, `grok`), the case of an Esc or a
  lost end hook after the agent declared `working`; Codex and the other clients keep their declared `working`. A Grok
  role on a schema 1 (legacy) manifest has no turn hooks yet is read the same way.
