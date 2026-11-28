- **Every request names its source (status-summary step 4b).** `agentbus request send` needs exactly one of
  `--ref <id>` (the entry it comes from, the request threaded on it), `--plan <task>` (a task of the loaded plan) or
  `--own "<reason>"` (the sender's own initiative, one line); none or two is the usage line. `--ref` reads the entry,
  and its thread's root, from the cmd stream then the history archive, and refuses one with an intent (the person's
  question or note: `<id> is a question from the person: it starts no tracked work`) or one it cannot read. The
  board entry records `provenance` (`ref:<id>`, `plan:<task>`, `own`) and `reason`; `agentbus board` and busmon's
  request rows show `own: <reason>`. A script or habit that sends requests without a source now fails: add `--ref`
  to the directive, or `--own`.
