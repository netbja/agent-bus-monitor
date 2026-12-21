- **A Board card is two lines with no border (board-plan-chat-r3 §1.1, replacing board-v3-plan
  §3.2's box):** its title and age, then `owner · state` with `⚠` and `◆ kind`, after a `▌` in its
  state's colour on both lines (In progress green, Review blue, Blocked red, amber when an item
  waits on you); no blank row between cards. The selected card alone has an accent frame, drawn in
  cells every card keeps (rounded corners on its title line, sides on its second), so selecting moves
  nothing. An empty column is narrow and says `empty`; a clipped one ends with `↓ n more` (`↑ n more`
  once scrolled to its end); PgUp and PgDn move a page of the focused column's cards. The card's
  full words, the wait screen and `t terminal` are in the detail pane, `clamp(w×25%, 36, 56)` cells
  wide; a full column is 26 cells at least.
