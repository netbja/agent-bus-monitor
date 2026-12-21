- **busmon's In progress cards show a progress bar read from facts** (board-plan-chat-r3 PR 5,
  §3 C13, §3.1): line 2 is `owner · ▰▰▰▱▱▱▱▱ <step under way>` (`#`/`-` without UTF-8) over eight
  steps, each from one field and never inferred: accepted, branch (the board entry's or the
  request's), commits (`request.Commit`), PR opened (a merge item of that branch; `?` for the git
  fallback, `Number` 0), CI green (`{p}:cihist` at the head, then the item's CI; else `?`), review,
  approved (the ledger's approvals at the head against the class's count, 2 unclassified), merged
  (`closed_on_merge`; a task closed `done` without it shows `?`). The Task inspector lists the
  steps (✓ · ? ✗, `▸` on the one under way) under its fields, except on a For you card. busmon now
  reads `{p}:cihist` beside the merge queue and the verdict ledger with or without a plan. While a
  working card's bar is drawn, one filled cell shimmers every 160 ms; `display.animations=off`
  freezes it.
