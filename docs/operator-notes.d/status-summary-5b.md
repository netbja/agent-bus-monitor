- **A report's suggested actions (status-summary step 5b).** `agentbus report <self> --action open:<id>` (a PR `#841`,
  an entry or ask id, a board task) or `--action reply:<text>`, up to three, writes the report's additive field `actions`.
  busmon shows them as a bar under the report, `[1] open #841  [2] reply "yes, merge #841"`, on its page and on its For
  you row. On the report's page the number keys run them (its Context lines then open by a click); Enter never does, and
  in For you the digits keep switching tabs. `open` opens at once. `reply` is written only by master (`report master`,
  `AGENT_BUS_AGENT=master`, and from a process under master's verified client, the pid, start and this host's boot id `{p}:agents` holds:
  a variable set by hand in another terminal does not pass; one line, no separator or format character) and offered only on a report
  whose sender is master: it shows the text, the sender and the target, and sends only on `y`, as a directive from the person with
  `human=yes` and `draft_by=master`, never `typed=yes`, so it never passes a typed gate (`TypedApproval`). Each press
  writes one audit line, `open` or `reply` (`draft by master`), with the report's id.
