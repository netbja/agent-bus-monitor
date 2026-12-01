- **A retro counts only its task's rejects** (retro-friction-subject): `TaskFriction` (the retro's
  friction, `agentbus retro`) keeps a reject verdict only when its subject is the task name or
  `pr-<task>`; the owner's rejects on other work inside a long-open request's window no longer count
  (a retro once listed 61 where about 8 were its own). A step's own subject (`<task>-1`, `cleaning-5a`)
  is not the task's either. CI hand-offs and stalls are counted as before.
