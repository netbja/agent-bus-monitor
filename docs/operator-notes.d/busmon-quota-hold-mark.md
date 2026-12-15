- **busmon's header says when a quota stops the team** (busmon-quota-hold-mark): beside the
  gauges, `‖ held by quota <provider> <pct>% · resets HH:MM` while the dispatcher holds a provider
  (`hold:<provider>` in `{p}:quota`, the held window's use), and `‖ drained by quota <provider>
  <pct>% · resets HH:MM (no new task)` while the run drains for a quota (`{p}:run`, state
  `draining`, why `quota:<provider>`). It is kept as the pause is, before the gauges and the
  pilot; the gauge's own `held HH:MM` is gone, its held figure stays red. A failed read of the run
  keeps the last known drain.
