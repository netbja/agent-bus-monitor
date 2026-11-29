- **The code-intel relay's backends (code-intel step 1f).** The relay can run one backend per worktree, each a child
  under `agentbus code-intel watch` with `GOTOOLCHAIN=local`, in the worktree, spoken to over MCP. It forwards a relay
  tool only to the backend tool its server entry maps; any other tool is refused and never sent, and only the answer's
  text is passed on, with the revision it read. A backend stops when the client ends (stdin closed), when its worktree
  leaves `git worktree list` (checked at each call and every 30 s), after 15 minutes unused, and when a third would start
  (the least recently used first); one that ends, hangs past 2 minutes or fails its handshake in 30 s is stopped and
  started again at the next call. `agentbus code-intel mcp` starts no backend yet: the server table waits for the
  gopls tool mapping (step 0 found gopls's MCP tools take a symbol, not a position) and §6's memory gate.
