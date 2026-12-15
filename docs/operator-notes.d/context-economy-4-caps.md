- **A message body past its cap is sent and warned (context-economy §7.1).** `bus.cap_challenge`
  (4096 bytes), `bus.cap_verdict`, `bus.cap_report` and `bus.cap_directive` (2048 each, the last for
  `cmd`, `reply` and `request send`) measure UTF-8 bytes, below the hard limits (`CmdMaxRunes`,
  `bus.report_full_max`). With `bus.caps = warn` (the default; `off` checks nothing) the command prints
  one line per type on stderr, `challenge: 5,120 bytes, over the 4,096 cap (bus.cap_challenge). …`, and
  sends. The person's entries (human=yes), agentbus's own notices and an ask are never capped. A
  reviewer's relayed verdict, reply or report is warned in its own command, before its outbox write.
  `enforce` comes with step 8.
