# busmon agent detail in two frames (agent-detail-frames)

Status: draft r1, for the person's three answers (Q1-Q3). Source: the person's typed request,
2026-11-29 (task `agent-detail-frames`). Base: origin/dev.

## 1. What changes

The agent page (`ovAgent`, `tea_reader.go` `buildPage`) is one scrolling body today: the Screen
section (`termPreviewLines`), the open asks, then the facts (`agentDetail`), background work and
quota. It becomes two frames stacked inside the reader's rectangle:

- **Screen** (top, about 60 % of the rows, full width): the read-only terminal, bottom-anchored,
  so its last line is always on the frame's last row. The read asks for as many lines as the frame
  has rows (`termPreviewRows` becomes the frame's height), each cut to the frame's width.
- **Info** (bottom, the rest, at least 6 rows): the status message, the flags (state, `bgN`,
  quota, blocked), the last report and its age, then the other facts as today. The
  `(turn: …)` note is one dim line.
- Each frame keeps its own scroll. The focused frame's border takes the accent colour; `j`/`k`
  (and the page keys) scroll it. `y`/`Y`, `t` attach and the prefix + `d` detach are unchanged.
- **Below 30 rows** the Info frame is one line: the status and the flags. `i` opens it to its
  full size, `i` again folds it.
- Goldens at 80x24, 120x40 and 200x60.

Without a terminal on a holder (no preview), Info takes the whole page, as today's body.

## 2. Questions for the person

- **Q1, the PTY resize.** The request says to resize the preview PTY to the frame. The preview
  has no PTY of its own: it reads the agent's own terminal on the holder, the one `t` attaches to
  and the agent's client draws on. Resizing it is a write, which busmon never does to a terminal
  (herdr-exit §4.6); the agent's client would reflow to the frame's size, and back at the next
  attach. **Proposed:** no resize. The read takes the frame's height in lines, the lines are cut
  to its width, and the frame says `read-only, <cols>x<rows> terminal` when the terminal is
  wider than the frame. A resize stays possible as a later choice.
- **Q2, Tab.** Tab already chooses the next link on this page (a PR, a task in the last report,
  status-summary §5.2; shift-tab the one before). **Proposed:** on the agent page Tab switches the
  focus between the frames, and the links move to `]` and `[` there; enter still opens the chosen
  link. Elsewhere Tab keeps its meaning.
- **Q3, `i`.** `i` (with `r` and `I`) opens the reply to the agent on its page today.
  **Proposed:** on the agent page `i` folds and opens the Info frame (below 30 rows, where it is
  folded); the reply keeps `r` and `I`.

## 3. Steps

1. The two frames, their scroll and focus (Tab per Q2), the bottom-anchored screen read at the
   frame's height, goldens.
2. The fold below 30 rows and `i` (Q3), the one-line Info, its goldens.

Each step is its own PR from origin/dev.
