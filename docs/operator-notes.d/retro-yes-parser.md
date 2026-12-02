- **A retro answer that says yes in more words** ("1 — yes, apply it (typed=yes). …") is now
  `to confirm`: never applied, never put on the rejected list (only a bare `yes` approves). A row
  recorded rejected by the earlier parser is cleared by master with `agentbus retro unreject
  <task> <n>`: one script removes its rejected field and sets its outcome to confirm, refused
  unless the person's answer reads as a yes with words and the rejected list names that row, and
  unless the holder proves the caller runs under master's own terminal (AGENT_BUS_AGENT=master
  alone is refused).
