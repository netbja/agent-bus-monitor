- **Code intelligence from busmon (code-intel-busmon-toggle).** `code_intel.enabled` and `code_intel.roles` are the
  person's to set from busmon's Shift+C (Services), `PersonEdit` like `board.wip_limit`: `agentbus config set` and
  `unset` refuse them. Each has a "this project" row above the machine's: Enter writes the project's own value into
  `[project.<p>]` of config.toml (`config.SetProjectAsPerson`, busmon alone), d removes it and the machine's applies.
  busmon refuses every code_intel write when an agent runs it (its `AGENT_BUS_AGENT`, a registered agent among its
  ancestors, or an ancestry it cannot read). `code_intel.read_only_roles` stays the person's file alone. An unknown key
  in a `[project.<p>]` table now warns `unknown key` (it said "has no per-project value").
