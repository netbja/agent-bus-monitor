- **The code-intel relay's backends (code-intel step 1f).** The relay can run one backend per worktree, each a child
  under `agentbus code-intel watch` with `GOTOOLCHAIN=local`, in the worktree, spoken to over MCP. It forwards a relay
  tool only to the backend tool its server entry maps; any other tool is refused and never sent, and only the answer's
  text is passed on, followed by the revision it read, as text too: the reply has no `structuredContent`, which Claude
  Code would show the agent in place of the answer. A backend stops when the client ends (stdin closed), when its worktree
  leaves `git worktree list` (checked at each call and every 30 s), after 15 minutes unused, and when a third would start
  (the least recently used first); one that ends, hangs past 2 minutes or fails its handshake in 30 s is stopped and
  started again at the next call. Since step 1h `agentbus code-intel mcp` starts them.
