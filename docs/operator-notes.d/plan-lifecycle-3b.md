- **The next plan's skeleton at a release (plan-lifecycle step 3b, spec §A4).** `agentbus plan next draft <path>`
  (master or the architect) writes the next plan for the drafter to finish: the active plan's tasks not done (ids and
  fields kept, `after` cut of the tasks left behind, unused groups dropped), one task per `plan next` item (`pr:<n>` is
  `pr-<n>`, `req:<task>` the task, suffixed `-2`… when the active plan has that id, its title from the item), and the first section of the repository's
  `NEXT-DIRECTIONS.md`, at most 5 items, the acceptance as the check. The goal and every new task's owner are blank, so
  `plan draft` refuses the file until the drafter fills them. It never writes over a file, and writes nothing with no
  plan loaded, a task whose state it cannot read, a corrupt `plan:next` or an unreadable `NEXT-DIRECTIONS.md` (a
  missing one is no direction). `plan draft` over an active plan adds to the question's context the `plan next` items
  the draft leaves out and the unplanned items nobody sorted (or whose sort was undone); a read that failed says
  "not read". The context is not in the question id.
