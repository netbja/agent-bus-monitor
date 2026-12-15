- **A Board card's bottom row shows its last events (board-plan-refinements §8, PR H: the strip).** Newest on
  the right, one glyph every 3 cells over a dim rule: `·` status, `›` directive, `✓` approve (green only in
  Merge), `✕` challenge or reject (red), `»` column change; the 3 newest whole, older ones faded; at most 10,
  fewer on a narrow card, never wrapped. A card with no event keeps its blank row. A live event slides the
  strip left 3 cells in 1.2 s, the new glyph entering from the right and settling to its colour; a 50 ms
  frame is armed only while a slide runs, none at rest. `display.animations` off, NO_COLOR or 16 colours:
  the strip is drawn at its end state at once. Under ASCII drawing the glyphs are `.` `>` `+` `x` `*`.
