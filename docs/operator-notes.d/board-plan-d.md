- **busmon's Plan matrix has its model, not yet its drawing** (board-plan PR D, plan-lifecycle r7 step
  7): each plan task's stage is the Board's placement of the rows carrying its work (its own row and
  every request `plan.Links` finds), so a Plan row never contradicts its Board card; For you is an
  overlay beside that stage. Steps are stable per group (in-group `after` order, then file order), a
  multi-parent task is drawn once, and Impact counts the unfinished tasks behind a task across groups.
  A cycle or a missing prerequisite (which `plan.Parse` refuses) is listed as a plan issue and its
  group falls back to file order instead of looping. Nothing on screen changes until PR E draws it.
