- **A Codex rules role writes only as itself (codex-auto-approve step 1).** A role on a Codex profile
  with `reviewer_rules = "on"` has its `status`, `report` and `verdict` refused unless the holder
  proves the caller runs in that role's own terminal (exit 1, before the bus); `verdict --as <you>`,
  first after the verb, must equal `AGENT_BUS_AGENT` (exit 2). Passed calls are logged to
  `<state>/codex-rules/<project>.log`. The repository's `roles.toml` does not set it yet: put it in
  your own manifest (`ROLES_TOML`) until the release after this one.
