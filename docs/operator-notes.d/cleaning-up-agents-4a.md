- **Requests remember who accepted them and what was delivered (cleaning-up-agents step 4a).** `request accept`
  records `accepted_by` (pid, pid start as a string of digits, proved session) from a verified snapshot,
  again on a resume; an unverified one records none, and clears the one a resume finds. `agentbus deliver` records `delivered` (PR, head, branch, base) on the board
  request whose task is exactly the subject (or `<task>` for `pr-<task>`), whose target authored the approve, in
  `accepted` or `review`; nothing else is touched or refused. Onto an `accepted` request it prints "recorded on
  request <task>: its merge closes it once its owner is gone; if more steps follow, run agentbus request review
  <task> --more". Nothing closes on these yet: the merge queue's pass is step 4b. A failed read of the holder's
  terminals now leaves a gone build's agents "presence unknown" (a warn), never running.
