- **busmon's card drawer says enough that `v` is not needed** (busmon-kanban PR2): a Board
  card's detail is at most ten lines (since `uxB2`, `enter` opens the card's window). The rule shows the card's age. Under it come, in order:
  what the card needs from you (an ask's open question, or an agent stopped in its terminal); its last
  message in full (its thread's newest entry, else that agent's report); its linked PRs
  (number, title, CI, approvals); and its plan's done and remaining (over the task's group, else
  the whole plan, with the next task). A message longer than the drawer ends with
  "… N more lines: v reads it". Older thread entries no longer show in the drawer; `v` still opens
  the full page.
