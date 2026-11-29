- **The code-intel relay, without backends yet (code-intel step 1d).** `agentbus code-intel mcp --project <p> --agent <a>
  --role <r>` is the MCP server (stdio, JSON-RPC 2.0, one message per line) the launcher will declare. Its role and agent
  come from that argv alone, never from `AGENT_BUS_AGENT`. At start it checks them: its parent process must be the
  agent's verified client (the same pid and start time as `{p}:agents` holds), and the role must be the agent's own name
  and a role of `roles.toml`. Otherwise it offers no tool, says `code-intel: launch identity not verified: <why>` on
  stderr, and refuses every call. It lists `symbols`, `definition`, `references`, `callers`, `implementations` and, for a
  role outside `foureyes,reviewer-codex`, `rename`. A call's `path` must be absolute and lie in one of the project's
  worktrees (the deepest, read from its template's `working_dir` by `git worktree list`), else `not a worktree of <p>`.
  Until the backend step, a call that passes answers `no code-intel backend for this worktree yet: use grep and the
  files` with the revision it read (`worktree`, `branch`, `head`, `dirty`).
