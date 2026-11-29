- **busmon's agent page is two frames (agent-detail-frames step 1, the person's answers).** With a terminal on a holder,
  the top frame (about 60 %) is the agent's terminal, read-only and bottom-anchored, scrolling up through its last 200
  lines; Info below (at least 6 rows) holds the status message, the report and the facts. Each scrolls on its own; `f`
  moves the focus between them (`w` is the page's answer, Tab keeps choosing links, and a link it chooses focuses
  Info). busmon never resizes or writes to the terminal: a row wider than the frame ends in a dim `›`, the title says
  `read-only · <cols>x<rows>`, and `←`/`→` pan the focused terminal (new output resets it). The holder's screen reply
  carries the terminal's size (`cols`, `rows`, additive). A page too short for both frames is one body, as before.
