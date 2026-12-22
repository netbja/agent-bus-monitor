- **No start gives a role a second client while one is live in a terminal of the project** (dev-review step D1).
  `pop`, `up`, `init`, auto-pop, self-repair and `holder drain` first ask every holder of the project, whatever its
  build, then start with `sole`, which the holder judges again in the same step as the start. A role already live is
  refused and named with `agentbus attach <role>`. `reload` and `swap` replace a client they have just closed and are
  as before.
  - **A holder that gives no answer is unknown, never absent**: a silent socket, and one with no valid key file beside
    it, block every start of the project. The refusal names the socket, the unit and process its service manager
    gives, the agents last seen there and the command that ends it, which ends those agents too: you run it, agentbus
    never does. Without a service manager that command is `kill <supervisor>`, which now kills a holder still there
    10 s after its SIGTERM (`service stop holder` too); a supervisor started by an older agentbus still waits for good.
    A socket nobody listens on (a crashed holder's leftover) blocks nothing.
  - **A holder that is stopping still answers**, until its last terminal has ended: its live roles are refused on
    another build, and it starts nothing and takes no wake line. Its terminals end together, within 5 s (they ended
    one after the other). A holder of the same build started meanwhile is refused as beside a running one.
  - **`pop` holds the role's swap intent** (kind `pop`) from its look to its proof, and is refused while another
    operation holds it; `up` skips a role whose intent is held, or cannot be read (that one is a failure). The intent
    carries a nonce, and only its owner renews or ends it; so do `swap`, `retire` and `reload`. A pop's `begin` and
    `failed` lines in `agentbus swaps` are records: readers that ask "was it retired?" look past them.
  - **Auto-pop and self-repair**: a refused start is no failure. Auto-pop gives the start back and records why in
    `{p}:autopop`; a self-repair attempt that ends `nothing started` still counts in its attempts.
  - **Not covered**: a client started by hand outside the holder; two builds that start one role at the same moment
    when one of them is `up` or `init`; an agentbus older than this one, still running (its holder, when it stops,
    drops its socket before its clients end); a holder that runs but whose socket file was deleted; a client that
    outlives a crashed holder. That last one, tried on Linux: a client in its own scope ends with its holder's
    terminal (hangup), but one that ignores the hangup, or a child in its own session, lives on until that build's
    holder is back (2 s) and stops the stale scopes.
