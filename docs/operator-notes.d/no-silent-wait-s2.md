- **An open gate always has a live reviewer** (no-silent-wait S2, health `gate-owed`, master): every open gate
  (`AllGates`, an unregistered role's too) older than `dispatch.quiet_after` climbs a ladder by its reviewer, once per
  episode (the reviewer and its owed refs; marks `gate-owed:`, `gate-owed-master:`, `gate-owed-person:` + the role).
  Declared idle, live, not armed, its challenge read: a waking directive (`gate <ref> (<subject>, from <author>, open
  since <t>) is open: run agentbus gate <you>, then verdict, or verdict inconclusive with why`), master one period
  later, the person one more. Retired by the dispatcher as done with `auto_pop = any`: auto-pop starts it, its
  challenge's id against `end:<role>` aside, every cap and the person's hold applying (the loop re-reads the gate first);
  a decline or a failure, a challenge no longer retained, or still not running at 2x wakes master with `agentbus pop
  <role>`. Working, waiting, blocked, armed, quota-held, retired by master or the person, `auto_pop = off`, or its pane
  gone: never nudged, master at 2x, the person at 3x. A stuck screen (`dispatch.stuck_after`) or a client prompt is left
  to its own rule, said in the detail. Rungs 2 and 3 say what the reviewer is doing: `last tool <name> at <hh:mm>; last
  output <age> ago` (`output moving`, or `unknown` with its reason: no transcript for a non-Claude client, session not
  proved, no fresh reading). The usage snapshot gains `last_tool`, `last_tool_ts` (the transcript's last `tool_use`
  name, never its input). A challenge trimmed from the cmd history is owed, not "not judged"; review-queue keeps only
  its half-approved case.
