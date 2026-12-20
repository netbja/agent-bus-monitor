- **foureyes and security declare their own state without a prompt** (status-allow-wildcard): each
  has one prefix allow, `Bash(agentbus status <role> *)`, and the launch adds
  `agentbus --project <p> status <role> *` for its own project. Another role's status, another verb,
  a chain with a part not allowed, or a `$( )`, backquote, `<( )` or redirect in the text has no
  allow rule (Claude Code 2.1.340, probed): Claude Code's auto mode decides it, for security too
  since security-auto. A "don't ask again" lands in the main checkout's
  `.claude/settings.local.json` and reaches every later pane in the repository, every role's:
  check what it allows before saying yes.
