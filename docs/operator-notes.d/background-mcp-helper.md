- **Codex's codegraph MCP server is no longer background work (background-mcp-helper, 2026-12-03).**
  - **What changed:** a client profile may list `helper_branch_args` under `[background]`: a direct child whose
    command line matches one is the client's helper, with everything under it, whatever its CPU. The holder reads each
    process's command line (`/proc/<pid>/cmdline`, cut at 512 bytes) and matches it against the shipped profiles. It
    sends only the matching clients' names (`helper_of`), never the command line: any process of the same user may ask
    the holder for a terminal's tree. The dispatcher counts the match only for the terminal's own client.
  - **Codex lists codegraph's server:** `…/node [--liftoff-only] …/.codegraph/versions/<v>/lib/dist/bin/codegraph.js
    serve --mcp`, as seen under codex-cli on this host. Its watcher (`node -e …`, under it) goes with it. This ends
    reviewer-codex's `pop-retire` skipped 2 h on `process 'MainThread'`.
  - **What still counts:** node running anything else (a dev server is `MainThread` too), node with another flag
    (`--require`, `--eval`), codegraph run as a command (`codegraph index`), and a process whose command line was not
    read: an older holder, until it is restarted, and macOS, whose census reads no tree. `MainThread` is not added to
    `dispatch.background_ignore`.
