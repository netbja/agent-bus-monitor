- **A new rule goes through `Bus.k`, never a new Lua script** (native broker, step 1). Read with `Get`,
  decide in Go, write with one `Apply` guarded on what was read, all inside `broker.Retry`; a lease check is a
  `ValueIs` guard of that same `Apply`. A field removed because of what was read is guarded as read
  (`FieldIs`), and a rule that counts a record's fields guards the whole record (`Unchanged`). `Ack` of an entry
  that is not pending is `broker.ErrNotPending` and writes nothing, where `XACK` answers 0 and says nothing: a rule
  that may acknowledge twice takes it as done. An observer's login has no `MULTI`: `bus.Open` gives it
  `redisbroker.NewReadOnly`, one record per `Get`. `TestRedisImportsOnlyShrink` fails on a new file that
  imports go-redis, and on a listed one that no longer does. A guard that fails is `broker.ErrConflict`, and `Retry` ends in
  `broker.ErrContended` after 64 tries. Beside an older build on the same broker, its one-trip scripts win most
  races against our two trips: nothing is lost, ours read again.
