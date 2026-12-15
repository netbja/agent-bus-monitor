- **An event that changes a Board card's line inks it (board-plan-refinements §8, PR I: fresh ink).** Over 2.6 s
  the old text is struck left to right with `─` (the first 12%), then the new text shows on a background
  tinted with the event's colour (red for a challenge or reject, grey otherwise) that dries back in 8 steps;
  a `┃` takes the card's left cell on that row and fades with it. The event's Activity row takes the same
  tint at the same pace (the Activity tab shares the lower panel with the Board, so it is seen only when a
  layout shows both). The ink also runs when the board's new line arrives after its event (the poll behind
  the stream), or within 2 s before it. True colour only: `display.animations` off, NO_COLOR, 256 or 16 colours draw the new line
  at once, no strike, no tint. At most three inks run at a time; more are drawn at their end state.
