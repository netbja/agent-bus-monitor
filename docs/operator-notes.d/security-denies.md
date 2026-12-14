- **security cannot push, commit, reset, reach a Redis or fetch, whatever auto mode decides.** Its
  `[roles.security.tool_rules]` deny `git push`, `git commit`, `git reset`, `redis-cli`, `curl` and
  `wget` beside `agentbus deliver` (security-denies): a deny wins over any allow and over auto
  mode's classifier. The plain forms only: `git -C <dir> push`, an env prefix (`FOO=1 curl`) or a
  full path to the binary (`/usr/bin/curl`) match no deny, so auto mode decides them, as any command
  no rule names; no person is asked. `agentbus verdict --as security` is not denied: security
  records its verdicts with it, and auto mode decides it. A running security pane takes the rules
  at its next pop.
