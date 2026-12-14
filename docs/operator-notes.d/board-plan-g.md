- **busmon has a motion model for Board cards, but no motion on screen yet (board-plan-refinements §8, PR G).**
  Each card keeps its last 12 Activity events (joined by the event's task, else its thread). A live event
  or a column change starts one transition per card: the strip slides, plus either an ink or a shuttle.
  At most one shuttle and three inks run at once across the Board. The rest go straight to their end
  state, never queued. One 50 ms frame is armed only while a transition lives, and a resize, a tab, filter
  or column-window change, or a stale frame settles everything. The new `display.animations` setting
  (on by default, under Display on the C page) turns motion off. NO_COLOR or a 16-colour palette turns it
  off too. The strip glyphs `»` `✕` `▐` have ASCII fallbacks. PRs H to J draw the strip, the ink and the
  shuttle.
