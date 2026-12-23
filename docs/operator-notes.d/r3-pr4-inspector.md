- **busmon's Board marks stale blockers and its inspector says what blocks and what to do**
  (board-plan-chat-r3 PR 4, §1.1 "Stale", §1.2, §3 C11 and C12, §6 Q4 A): a card in Blocked for
  more than 48 h shows its age red after `⧗` (`!` without UTF-8). On a Blocked card the Task inspector opens with
  *What blocks* (the card's stage, state and reason, its ⚠ marks, its review count, each item
  waiting on you, the task it waits on; else its owner's message), then *What to do*; a card in progress
  opens with its eight steps, then *What to do*; any other card with *What to do* alone, its words whole
  under its fields. *What to do* is the card's keys exactly as the footer draws them: the card's own keys (`!`, `m`, `y/n/x`, `t`, `w`, `c`, `r`, `v`)
  now lead the footer, so a narrow footer drops general keys first, and they replace the drawer's
  old keys line at the box's bottom. On a retro card, `y`, `n` and `x` open the retro's answer page
  with yes, no or later selected; nothing is sent until you answer there. A retro prompt waiting in
  an agent's terminal (an agent waiting with a message whose first word is `retro`) reads
  `y/n/x in the terminal · t go there`: busmon never answers it, and `t` attaches to that terminal.
  On every other card `y` still copies and `x` still closes an untracked thread.
