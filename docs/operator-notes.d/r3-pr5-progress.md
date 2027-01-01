- **busmon's In progress cards show a progress bar read from facts** (board-plan-chat-r3 PR 5,
  §3 C13, §3.1): line 2 is `owner · ▰▰▰▱▱▱▱▱ <step under way>` (`#`/`-` without UTF-8) over eight
  steps, each from one field and never inferred: accepted, branch (the one declared at
  `request accept --branch`, the review's or the board entry's), commits (`request.Commit`), PR opened (a merge item of that branch; `?` for the git
  fallback, `Number` 0), CI green (`{p}:cihist` at the head, then the item's CI; else `?`), review,
  approved (the ledger's approvals at the head against the class's count, 2 unclassified), merged
  (`closed_on_merge`; a task closed `done` without it shows `?`). The Task inspector lists the
  steps (✓ · ? ✗, `▸` on the one under way) under its fields (over *What to do* for a card in progress). busmon now
  reads `{p}:cihist` beside the merge queue and the verdict ledger with or without a plan. The bar
  stands still: its filled cells go from a light green on the first step to a dark one on merged, each
  step its own shade in every bar; one green in 16 colours, the glyphs alone under `NO_COLOR`.
