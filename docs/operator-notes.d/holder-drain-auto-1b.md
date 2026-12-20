- **One hook record per process, kept while it lives (holder-drain-auto 1B).** An agent's hook record
  moved from `{p}:bgtasks:<agent>` to `{p}:bgtasks:<agent>:<pid>-<start>`: a duplicate role process
  writes its own, and a reader reads only the process it judges. A local agent's record has no TTL;
  the dispatcher deletes the key of an ended process (its pid gone or reused) once a minute, fenced,
  and logs each deletion (`"op":"bgtasks-drop"`). It deletes the old per-agent keys the same way on
  its first pass. A relayed agent's record keeps a 7-day TTL. A record listing running work is not
  read after an hour, so a lost Stop never holds an agent; an empty one is read at any age, so an
  agent idle for hours no longer reads "background unknown" in `holder drain`. Each record now
  carries the hook's monotonic clock reading (`mono`) and its event's `session`. Until an agent's
  next Stop after the upgrade, it has no record under the new key and reads unknown, as before.
