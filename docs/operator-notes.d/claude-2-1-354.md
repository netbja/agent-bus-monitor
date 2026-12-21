- **Claude Code draws its input box's rules with REP (`CSI n b`) since at least 2.1.352, when the
  terminal says it repeats characters.** `x/vt` repeated the wrong one for `─` (runs of `ggg` on the
  box), so an idle agent read `unknown`: busmon showed it stuck and the dispatcher did not see it
  ready. `screen/repfilter.go` expands REP before `x/vt`. The holder runs the emulator: a fix there
  reaches an agent only once its holder runs the new build. The folder trust dialog's words changed
  in 2.1.353 ("Trust this folder?"); `agentstate/clients/claude.toml` reads both.
