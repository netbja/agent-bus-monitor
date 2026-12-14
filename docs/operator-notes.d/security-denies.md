- **security's usual command forms of push, commit, reset, redis-cli, curl and wget are denied,
  whatever auto mode would decide.** Its `[roles.security.tool_rules]` deny `git push`,
  `git commit`, `git reset`, `redis-cli`, `curl` and `wget` beside `agentbus deliver`
  (security-denies): a deny wins over any allow and over auto mode's classifier. The denies match
  command text, not effect: another spelling or another program with the same effect matches
  none, so auto mode decides it, as any command no rule names; no person is asked. Examples, not a
  complete list: `git -C <dir> push`, an env prefix (`FOO=1 curl`), a full path to the binary
  (`/usr/bin/curl`), and, for example `sh -c`, `git -c`, `git merge`, `git cherry-pick`,
  `git checkout`, `git restore`, `nc`, a python or bash `/dev/tcp` one-liner. Security also reaches
  the project broker through `agentbus` by design: this is not a sandbox. `agentbus verdict --as security` is not denied: security
  records its verdicts with it, and auto mode decides it. A running security pane takes the rules
  at its next pop.
