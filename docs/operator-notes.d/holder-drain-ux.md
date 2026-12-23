- **`holder drain --once` prints a table (holder-drain-ux).** A header names the build the agents move to
  and how many are on an older one; then one row per agent (agent, moved or skipped, why in
  plain words, what to do next), grouped by reason ("skipped: working (1)", "moved (2)"), and
  a last line. Two old terminals under one name are one row, the second noted on it: it holds no
  agent, is never moved, and stays until closed by hand; while its program lives, the agent stays too. `--json` prints the same report as one
  object (build, agents, a result per agent with its kind, reason and next action, exit,
  summary): busmon reads it, and the updater runs `holder drain --approved <ask> --json` and
  reads it, its log keeping the table. The first update to this release is run by the previous
  updater, which reads the drain's old lines: its report to master then lists no agent moved or
  left, while its exit code still decides; the next tick runs the new updater. An unknown background state says what was checked ("its
  process list could not be read") or "cannot inspect: its client reports none". A redis-server
  or valkey-server in an agent's tree still counts, named by the address its process title shows
  ("redis-server on /tmp/review-x/r.sock 2h, a test broker you can stop"): the holder reads that
  title only for those two programs, and only Redis's own form, never an argv.
