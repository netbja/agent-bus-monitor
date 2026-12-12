- **holder drain reads the hook records (holder-drain-auto 1A).** The drain's runtime now reads
  each agent's hook record (`{p}:bgtasks:<agent>`, written by its Stop and SubagentStop hooks), as
  the dispatcher always did: one reader, `dispatch.HooksFrom`. A Claude Code agent whose last turn
  ended within the hour with nothing running no longer reads "background unknown: its hooks could
  not be read" in `holder drain`; one idle for longer still does, until the per-process record of
  step 1B. A record listing a running task or sub-agent skips the agent as running work.
