- **busmon opened on a project whose services are down offers `S` at once** (busmon-start-services):
  the row under the header says "services down · dispatch <state>", with `S` (start services) and `M`.
  `S` asks, then `y` runs `agentbus --project <p> service start` (dispatch, then missions; the agents
  stay down), one run at a time, refused in an agent's environment. Unlike a project reached by a
  switch, it is not read-only. A dispatch state not read yet offers nothing.
