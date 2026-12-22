- **Code intelligence in the launcher, and its settings (code-intel step 2, spec §8, §9).** With `code_intel.enabled`
  set (config.toml, `[code_intel]` or `[project.<p>.code_intel]`, off by default) and the role in `code_intel.roles`
  (coder, coder2, foureyes, reviewer-codex by default), a Claude Code launch adds `--mcp-config` declaring
  `code-intel` (`agentbus code-intel mcp --project <p> --agent <role> --role <role>`, agentbus by its full path, the
  person's own MCP servers kept) and allows `mcp__code-intel`; a Codex launch adds `-c mcp_servers.code-intel.command`
  and `.args`. Claude's preflight then needs `--mcp-config` in `claude --help`. With no absolute agentbus path the
  launch says `code-intel: not declared` and the agent starts with grep. Other clients are unchanged. The relay reads
  `code_intel.read_only_roles` (no rename; foureyes, reviewer-codex) at its start, and `idle_stop` (15m),
  `max_backends` (2), `backend_memory` (2G) and `soft_memory_ok` (off) at each backend start and sweep. All seven are
  the person's alone (no env variable, `agentbus config set` refuses them); a value its rule refuses is the default.
  Codex's profile counts the relay as a helper, not background work, only when the holder proves it: its whole argv is
  exactly the relay's and its executable (`/proc/<pid>/exe`) is an agentbus, by the main package Go built into it.
  Any copy will do, the installed one, a checkout's (AGENTBUS_BIN) or one replaced by an update since it started; any
  other `agentbus` command still counts as work. Until code-intel-bg-skip the path had to be the holder's own, which
  runs from its own versioned directory: no relay matched, and an idle Codex agent read `process 'agentbus'`. Now it
  reads `cannot inspect: its client reports none`, as any Codex agent with nothing running: Codex gives no source that
  can prove it idle, so it is still not cleared, relaunched, swapped, suspended or retired. What changes is the reason
  shown, and that the drain ask's second yes (agents whose background state is unknown move too) now moves it. The fix
  is the holder's: an agent has it once its terminal runs on a holder of this version.
  There is no `code_intel.servers`: the server table is code, so a server or a version changes by a reviewed PR.
