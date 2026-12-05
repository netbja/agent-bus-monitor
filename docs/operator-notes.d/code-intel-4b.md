- **code-intel's cell, after step 4 (code-intel-4b).** busmon shows the cell only for the roles that
  run the relay, read as the launcher reads them (`rolecfg.CodeIntelRoles`): none while
  `code_intel.enabled` is off for the project (its default), else this machine's `code_intel.roles`
  (the project's value first). It reads them at each slow poll: code-intel turned off, or a role
  taken out of the list, loses its ✓/✗ without a restart, whatever record its relay left.
  `agents forget`, busmon's forget and `retire --forget` (yours or the dispatcher's) delete the
  agent's `{p}:helpers` field with the rest. An agent page lists at most 16 backends, then
  "and N more".
