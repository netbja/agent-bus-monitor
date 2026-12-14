- **busmon has a motion model for Board cards, but no motion on screen yet (board-plan-refinements §8, PR G).**
  Each card keeps its last 12 Activity events (joined by the event's task, else its thread). A live event
  or a column change on a card drawn in its column's scroll window starts one transition per card: the
  strip slides, plus either an ink or a shuttle. At most one shuttle and three inks run at once across the
  Board. The rest, and every card outside the window, go straight to their end state, never queued. A
  resize or a tab, filter or column-window change settles everything. No motion frame is armed yet, so the
  model costs no redraw. The new `display.animations` setting (on by default, under Display on the C page)
  changes nothing on screen today; PRs H to J draw the strip, the ink and the shuttle, and it turns them
  off. NO_COLOR or a 16-colour palette turns motion off too. The strip glyphs `»` `✕` `▐` have ASCII
  fallbacks.
