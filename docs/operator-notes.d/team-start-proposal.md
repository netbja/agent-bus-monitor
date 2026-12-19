- **busmon offers to start the team (reboot-resume §4, narrowed):** when the project's holder answers
  and no agent has a terminal (after a reboot, typically), busmon asks once "Start the team of <p>?";
  Start runs `agentbus up <p> --resume` as from your shell (its output in the project's suspend.log),
  Not now (the default button) asks nothing more until the team was seen up again and leaves
  "team down" with the command on the alert row. Not after `agentbus down` or a suspend (run.json),
  never in a busmon an agent started or a read-only one. `busmon.propose_team_start` (Attention, on)
  turns it off. `services.start_at_login` is different: it starts dispatch, missions and the holder
  at login, with no agent and no one asked.
