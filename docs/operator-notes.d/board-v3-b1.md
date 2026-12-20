- **A Board card is a bordered box of two lines (board-v3-plan §3.2):** its title and age, then
  `owner · state` with `⚠` and `◆ kind`; its strip is the row under the box (five rows per card). The
  keys row is gone: the card's full words, the wait screen and `t terminal` are in the detail pane,
  `clamp(w×25%, 36, 56)` cells wide, and columns are 26 cells at least (`27k-1` cells for `k`
  columns). A selected card says so by its accent border and fill; a fold row keeps its `▌`.
