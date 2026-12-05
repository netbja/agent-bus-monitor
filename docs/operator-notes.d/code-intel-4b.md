- **code-intel's cell, after step 4 (code-intel-4b).** busmon shows the cell only for the roles in
  this machine's `code_intel.roles` (the project's value first), read at each slow poll: a role
  taken out of the list loses its ✓/✗ without a restart, whatever record its relay left.
  `agents forget`, busmon's forget and `retire --forget` (yours or the dispatcher's) delete the
  agent's `{p}:helpers` field with the rest. An agent page lists at most 16 backends, then
  "and N more".
