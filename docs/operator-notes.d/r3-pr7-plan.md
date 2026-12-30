- **busmon's Plan draws stacked bars, and a click opens a group** (board-plan-chat-r3 PR 7,
  §1.5; since `ux-p2.md` several groups are open at a time; since `ux-p1.md` the plan's bar is 68 cells after its count, and a group has one under 100 columns only): the summary starts with a 40-cell bar of every task's stage, and each group's line has its own
  of 20 cells: green done, blue in review (`▓` once in the merge queue), green `▒` working, cyan ready,
  red blocked, grey `░` waiting, each stage with a task at least one cell. The counts follow in the same
  colours, and the percent is gone. On a narrow terminal the bars give up cells, then go, then the titles
  are no longer aligned, before a count is cut; without colour each stage keeps its own glyph (`█ ▓ ▒ ─ × · ░`, or `# = + - x . _` in ASCII).
  The opened row stays on its screen line,
  unless its first task would be off screen: then the list scrolls by the least that shows that task, on
  its last line (pr7b). A list too short for both keeps the row. `space` no longer
  opens every group. The wheel's scroll in the Plan now holds between two polls.
