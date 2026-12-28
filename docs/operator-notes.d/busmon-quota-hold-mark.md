- **busmon's header says when a quota stops the team** (busmon-quota-hold-mark): on the provider's quota,
  `96% back HH:MM` while the dispatcher holds it (`hold:<provider>` in `{p}:quota`, the held window's use;
  ui-state-line), and on the first line `‖ drained by quota <provider> <pct>% · resets HH:MM (no new task)`
  while the run drains for a quota (`{p}:run`, state `draining`, why `quota:<provider>`). The mark is kept
  before the pilot; the held figure is red. A failed read of the run keeps the last known drain.
