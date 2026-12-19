- **A cleared agent always resumes** (no-silent-wait S1): after the auto-clear, a proof of the new
  session that comes after the 30 s "not confirmed" hint still sends the resume directive (the hint no
  longer settles the clear). With no proof, master is woken at 2× `dispatch.clear_stall_after`
  (`<agent>'s pane shows no new session …`), and the person gets one notice at 3× naming the step
  (`in <agent>'s pane type: agentbus reports <id>`), which settles the clear. clear-stall no longer
  speaks of a record under a clear reservation for its session. With `clear_stall_after` = 0 the hint
  settles the clear, as before.
