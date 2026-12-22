- **busmon's Queue is one line under the Board, opened or closed** (board-plan-chat-r3 PR 6, §1.4):
  `▸ Queue  16 waiting · 9 other open · 0 requested   Q or click` is always drawn, at 0 too (not in a
  pane too short for one card and a line, nor over the narrow tier's detail). `Q`, or a click on that
  line, opens it with the focus in it, or closes it. Open, the line stays first, then the filters
  (`[` `]`), the table's header and one row per task (task, agent, state, what it waits for), and the
  Board gives up that height, about 40 % of its rows. The maximized mode is gone. A click on a
  task's row does nothing yet; `j` past the columns' bottom reaches the Queue, `esc` leaves it.
