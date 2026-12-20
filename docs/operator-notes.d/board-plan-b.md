- **busmon's Board keeps a card's workflow stage apart from what it asks of you** (board-plan PR B):
  a card is in For you while it has an attention item (an ask, a `--needs` report, a review gate on
  you, a terminal prompt or wait, a ready merge), else in its stage's column, recomputed at each poll.
  Its sub-line in For you names the stage (`review · reviewer-codex`, `merge · rebase pending`); the
  frame label counts cards and actions apart (`7 cards · 9 actions`). A `--needs` report with
  `--task` joins that task's card, and a prompt or stuck screen joins the card of the agent's one
  accepted request (two in hand: its own card). A stuck screen shows after **more than**
  `dispatch.stuck_after` (120 s gives nothing, 121 s the item; the desktop notice alike). An empty
  For you says `nothing confirmed · <agents> not observed` while an agent with work on the board
  has no fresh observation.
