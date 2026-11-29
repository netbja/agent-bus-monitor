# busmon agent detail in two frames (agent-detail-frames)

Status: r2, the person's typed answers to Q1-Q3 (2026-11-29, relayed by master) folded in. Source: the person's typed request,
2026-11-29 (task `agent-detail-frames`). Base: origin/dev.

## 1. What changes

The agent page (`ovAgent`, `tea_reader.go` `buildPage`) is one scrolling body today: the Screen
section (`termPreviewLines`), the open asks, then the facts (`agentDetail`), background work and
quota. It becomes two frames stacked inside the reader's rectangle:

- **Screen** (top, about 60 % of the rows, full width): the read-only terminal, bottom-anchored,
  so its last line is always on the frame's last row; it scrolls up through the last
  `termPreviewRows` (200) lines read. Each line is clipped to the frame's width (§2, Q1).
- **Info** (bottom, the rest, at least 6 rows): the status message, the flags (state, `bgN`,
  quota, blocked), the last report and its age, then the other facts as today. The
  `(turn: …)` note is one dim line.
- Each frame keeps its own scroll. The focused frame's border takes the accent colour; `j`/`k`
  (and the page keys) scroll it, `f` moves the focus (§2, Q2). `y`/`Y`, `t` attach and the prefix + `d` detach are unchanged.
- **Below 30 rows** the Info frame is one line: the status and the flags. `z` opens it to its
  full size, `z` again folds it (§2, Q3).
- Goldens at 80x24, 120x40 and 200x60.

Without a terminal on a holder (no preview), or on a page too short for both frames, the page is
one body as today, its Screen section first.

## 2. The person's answers

- **Q1, no resize.** busmon never writes to the agent's terminal. The screen frame shows the read's
  bottom rows, as many as it has, each clipped to its width. When the terminal is wider than the
  frame, its title says `read-only · <cols>x<rows>` and each clipped row ends in a dim `›`. With the
  screen frame focused, `←`/`→` pan it sideways (read-only); new output resets the pan. The holder's
  screen reply carries the terminal's size (`cols`, `rows`, additive); without it (an older
  holder) the widest line read stands for the width.
- **Q2, Tab unchanged.** Tab and shift-Tab keep choosing links. The focus moves between the frames
  with `f`: `w` is taken on every page (it answers the agent's open question, or writes to master),
  and `f`, the person's fallback, does nothing on the agent page (the filter is History's, Audit's
  and a service log's). A link chosen by Tab gives Info the focus. `j`/`k` and `←`/`→` act on the
  focused frame. The footer shows `f frame`.
- **Q3, `i` unchanged.** `i`, `r` and `I` keep the reply. Below 30 rows the Info frame folds and
  unfolds on `z`, which no page binds (it is Activity's undo). The footer shows `z info` only when
  Info is folded.

## 3. Steps

1. The two frames, their scroll and focus (`f`, Tab's link to Info), the bottom-anchored screen read,
   clipped rows and the size in the title, the sideways pan, the holder's size in its screen reply,
   goldens.
2. The fold below 30 rows on `z`, the one-line Info, its goldens.

Each step is its own PR from origin/dev.
