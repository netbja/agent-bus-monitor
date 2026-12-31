- **Work that waits 10 minutes for a role that is not running is told, whatever the cause** (undelivered-role R2,
  health `pop-waiting`, master's). It counts a tracked request that the board says `requested`, to any role, and
  a directive, reply or verdict to a pop role of the team that auto-pop would start it for; an open challenge stays
  with `gate-owed`, and an expired request, or one to a person's name, does not count. "Not running" is read from
  the holder's list: while a holder is silent the check is `unknown` and nobody is told.
  - Master is woken at 10 minutes and the person told at 30, once each per episode (the role and its oldest
    waiting entry; marks `pop-waiting:<role>` and `pop-waiting-person:<role>` in `{p}:quota`). When master does not
    run, the person is told at 10 and master when it is back. The person's own hold on the role tells master only.
  - Nobody is told in the 2 minutes after a start began, nor before the dispatcher ended its first pass.
  - Nobody is told while the project is paused or suspended, nor after it until the dispatcher ended a pass that no
    pause stopped, so what auto-pop starts then is not told. The person's name is `identity.as` too, not only the
    names seen in `{p}:cmd`, which is capped.
  - The reason is the auto-pop record's when it is not older than the entry. `no reason recorded: see the
    dispatcher log` means that the dispatcher could not write one either.
  - The check starts nothing: auto-pop stays the only automatic start. It adds a line to busmon's F5, no screen changes.
