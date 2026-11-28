- **A draft over an active plan (onboarding step b2, spec §8.1, §8.5, §8.6).** `plan draft` now works while a plan
  is loaded. Its question says what it replaces, the file diff (in both, added, removed) and `STOPS` every task in
  hand that the draft leaves out; the qid binds the active plan's `<path>@<commit>` and those stops. Its context
  holds the state as derived when drafted (done, carried, stops, kept, dropped, added). `plan load` of the approved
  draft refuses when a task it drops came into hand since ("started since the draft: the architect re-drafts"),
  reports a stop that finished, prints each stop for master to wind down, and writes nothing when a dropped task's
  board field, facts, mission, the verdict ledger, the merge queue or the asks changed during the load ("run plan
  load again"). A failed read refuses both ("cannot tell whether <task> is in hand"). `--build none` drafts without
  a build sheet (not for a plan with `checks: required`). An answered adoption ask is kept 7 days; after that the yes
  no longer adopts, and `plan draft` asks again.
