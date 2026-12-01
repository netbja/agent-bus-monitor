- **`bus-refused` health check** (codex-sandbox-network part 2, the person 2026-11-30): when a client's
  sandbox denies the broker (`EPERM`/`EACCES` on the dial), the `agentbus` CLI prints one more line,
  `agentbus: bus-refused: a sandbox denied the broker connection`; the dispatcher reads it among the
  last lines of the agent's settled screen, whatever the client, and publishes `bus_refused` (the
  episode's first reading) on `{p}:observed`. The check warns For you naming the agent and how long
  (attach and approve its call, or relaunch it on a profile that reaches the broker). It reads only
  the CLI's own words, as a line of its own (a grep, a diff or a quote of the marker is no refusal): a
  refusal by Codex's automatic review shows Codex's words and is not seen. `EACCES` is also what a
  unix-socket broker whose socket mode refuses the user returns, with no sandbox: the check's
  remediation says so.
