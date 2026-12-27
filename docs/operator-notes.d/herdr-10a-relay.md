- **The relay of host commands (herdr exit §4.2, step 10a; wired in 10b).** After the cutover the holder
  refuses `Start`, `Close` and `Submit` from inside an agent's terminal, so a host command run there sends the
  dispatcher a host directive on `{p}:cmd` (`type host`, target `dispatch`, `wake=no`): a closed set of names,
  `{op, agent, profile, ignore_background, from}`, ops `up pop relaunch reload swap suspend resume retire drain`
  (`bus.HostOp.Validate`: an agent exactly when the op takes one, a profile only for swap and pop, every name a
  `ValidName`), never argv or text. The dispatcher's own goroutine (`dispatch/hostops.go`, beside the
  reconciliation) reads them every 250 ms while it holds the lease: one outside the set gets `refused: <why>`;
  otherwise `bus.FencedHostAccept` (one fenced change, Redis `TIME`) accepts it only within 5 s of its entry
  id and writes the `accepted` reply in the same step, or replies `expired`; an id more than 1 s ahead of the
  server clock (an explicit `XADD` id) is `refused` (security S10a-1); a directive already handled is `seen`. Accepted ones go to one serial worker (64 queued at most; a full queue fails the operation), joined
  when the loop ends, which marks the operation `running` under the lease (`bus.FencedHostRunning`, only from
  `accepted`) before it runs `HostOpsConfig.Run`, and runs nothing without the lease; it writes one outcome
  reply, `done` (no wake) or `refused`/`failed` (waking), plus a `host-op` event. `{p}:hostops` (runtime) keeps
  each directive's state; a dispatcher starting replies `not-run` to each `accepted` one (never started) and
  `unknown` to each `running` one (it may have acted: check before asking again), tells master, and never runs
  either late. The command side
  (`relayHostOp`) exits 0 on `accepted` and 1 on anything else; its deadline is 5 s after Redis `TIME` at the
  send (never after its own id: a forged entry ahead of the clock pushes later ids forward); with no reply by
  then, after a last read, it withdraws the directive (`bus.WithdrawHostOp`, a record in
  `{p}:hostops`, written only when there is none, atomic against the accept: a withdrawn directive is `seen` and never acted on, however late the
  dispatcher reads it; withdrawn too late, the dispatcher's reply is there and is the answer), and only then
  prints the spec's "the dispatcher did not answer within 5 s … Nothing was done" text. Since 10b, main sends
  the directive for each of those commands run with `AGENTBUS_TERM_ID` set, and the dispatch service's `Run`
  (`cmd/agentbus/hostrun.go`) runs it with the very command a shell runs, the sender as the caller.
