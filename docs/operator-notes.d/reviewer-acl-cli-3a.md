- **A reviewer's verdict, gate close, report and reply go through its outbox while broker.acl is
  on.** A process connected as `rev:<p>:<role>` writes `{p}:outbox:<role>` and waits up to 10 s for
  the relay (the dispatch service) to answer: applied prints what the verb printed before and
  exits 0; refused prints `refused by the relay: <reason>` and exits 1; no answer prints
  `queued, not applied yet: entry <id> …` and exits 75 (the entry stays and is applied or
  refused later: check `agentbus verdicts`, never resend blindly). `report --task/--done/--action`,
  the `gate close` sweeps and `--as` are refused for a reviewer; `rev:<p>:-` writes nothing. The
  other writes (status, the turn hooks, hand-off…) still go direct until PR 3b, so
  `broker.reviewers` stays empty by default until 3c. A reviewer's ancestry check now reads its
  own project's agents only (its ACL denies listing the others).
