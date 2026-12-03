- **Codex's codegraph MCP server is no longer background work (background-mcp-helper, 2026-12-03).**
  - **What changed:** the holder's census now carries each process's command line (its argv from
    `/proc/<pid>/cmdline`, words joined by spaces, cut at 512 bytes). A client profile may list
    `helper_branch_args` under `[background]`: a direct child whose command line matches one is the
    client's helper, with everything under it, whatever its CPU.
  - **Codex lists codegraph's server:** `…/.codegraph/versions/<v>/node … …/codegraph.js serve --mcp`,
    as seen under codex-cli on this host. Its watcher (`node -e …`, under it) goes with it. This ends
    reviewer-codex's `pop-retire` skipped 2 h on `process 'MainThread'`.
  - **What still counts:** node running anything else (a dev server is `MainThread` too), codegraph
    run as a command (`codegraph index`), and a process whose command line was not read: an older
    holder, until it is restarted, and macOS, whose census reads no tree. `MainThread` is not added to
    `dispatch.background_ignore`.
