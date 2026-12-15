- **`agentbus roles doctor` reads as a table, notes and a conclusion.** Its columns are as wide as their
  widest cell. A verdict's why, an agy role's risk and a popping role's rules move under the table as
  `notes:`, each named by its agent. Code-intel marks what the person chose as optional (`–`: a role
  left out of `code_intel.roles`, a client it does not serve). With `code_intel.enabled` off, it shows
  one line, and a missing binary is "needed once code-intel is on", not an error. The last line is the
  `conclusion:` (problems, to check, optional and off), after the host's cgroup line. `--json` and the
  exit codes are unchanged.
