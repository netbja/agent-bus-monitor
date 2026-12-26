- **busmon's header has an lsp badge, `lsp go`** (dev-review §E2), for the project's code-intel servers. It is hidden
  while `code_intel.enabled` is off, and until the relays' records have been read
  once for every role in `code_intel.roles`. A role taken out loses its record at once, even when that read fails.
  - **Its colour is the first of these that holds:** red, a live relay's record is in error, unreadable or stale (the
    agent page's rules); amber, a server starts or indexes; green, one is ready; dim, none runs and the next call
    starts it. `lsp off`: no relay runs, or the server is not installed on this machine. Without colours it says
    `go:err`, `go:idx`, `go:ok`, `go:idle`.
  - **The pointer on it, or a click, lists the servers:** version, state, agent and worktree, any error first.
  - **It takes only free room:** it is admitted after every other header item, so nothing moves or goes for it.
  - A new pinned server needs its word in `codeintel.Languages`; a test fails without one.
