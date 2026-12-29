- **A new rule goes through `Bus.k`, never a new Lua script** (native broker, step 1). Read with `Get`,
  decide in Go, write with one `Apply` guarded on what was read, all inside `broker.Retry`; a lease check is a
  `ValueIs` guard of that same `Apply`. `Ack` of an entry that is not pending is `broker.ErrNotPending` and
  writes nothing, where `XACK` answers 0 and says nothing: a rule that may acknowledge twice takes it as done.
  `TestRedisImportsOnlyShrink` fails on a new file that imports go-redis, and on a listed one that no longer
  does. A guard that fails is `broker.ErrConflict`, and `Retry` ends in
  `broker.ErrContended` after 64 tries. Beside an older build on the same broker, its one-trip scripts win most
  races against our two trips: nothing is lost, ours read again.
  A rule on one board entry goes through `changeTask` (`changeTaskFenced` under the dispatch lease), which guards the entry as
  read and keeps every member it does not know; one that searches the board guards all of it (`Unchanged`).
  A small record uses the helpers of `bus/record.go`: `fields`, `drop`, `removeField`, and `stamped` for its `at`.
  A record the dispatcher writes goes through `fenced` (its lease as guard 0, `ErrNotHolder` when it fails) or `fencedWrite`; one
  it publishes whole is `whole(key, putRows(...), ttl)`.
  A rule that only checks (nothing due, another pause in place) still applies its change, with guards and no write: the lease and what
  was read are judged together. A record whose text the caller keeps to compare later (`Suspend`'s) takes its times from the
  read, not from `Now()`, which only the broker knows.
  Every fact of a plan task goes through `changeFact` (`planFact` when it is progress), which guards the plan and the task's
  facts as read; both loads write through `planLoaded`. A set and a list have their own reads and writes (`Members`, `Items`,
  `AddMember`, `Push`…); a set is guarded by member (`MemberWas`), a list whole (`Unchanged`).
  A dated set (`merge:used`, `promote:used`) keeps each member with the broker's time it was put there: `NotMember` then
  `AddDated` in one `Apply` use something once, `RemoveOlder` forgets the old ones. A rule on the asks goes through `changeAsks`;
  a person's yes that must be proven gives `answer` its `proof`, written with the answer or not at all.
  A retro's record changes through `changeRetro`, which gives the rule the rejected list of the same instant.
  An entry sent once per episode goes through `entryOnce` (its mark in `{p}:quota`, more marks, the lease, the swap), a rule of the health
  loop through `healthStep`. An audit line that goes with an act is `appendAudit` in the act's own change, never a second one.
  A write of the conductor goes through `conducted` (its own lease as guard 0), a rule on a relayed host directive through `hostStep`; a
  cmd entry is `cmdOf`, or `cmdAbout` when it has a ref. A mission's request is published by `publish`, as every other one.
  A rule that takes a role's intent (`{p}:swap:<role>`) does it with `takeIntent`, one that ends its own with `ownIntent` (under the dispatch
  lease) or `ownSwap`; `isIntent` says whose it is. What an agent still holds (requests accepted, entries unread or unacknowledged) is
  `heldFor`, on `parkReads`: its guards, `ReaderIs` among them, make the judgment and the write one instant.
  What a reviewer's outbox entry does is a `relayPlan`: `while` a guard holds (with the refusal's words when it does not), the writes,
  and the answer; `applyRelay` alone applies it, so a new verb plans and never writes. A rule the relay shares with the direct
  command has one Go function for both (`nextCheckback`, `backgroundWrites`, `nextBgTasks`, `mergeSnapshot`).
  A reviewer's user may run no script: what it sends stays one `Append` of `KeepAll` with no guard, which the adapter sends as a plain `XADD`.
  A guard on a record that the rule's role may only read under `broker.acl` is `.Reading()`: Redis asks the right to write every key a
  script declares, so a plain guard there is `NOPERM`. Hold it with a test under that role's rules.
  A reader of a journal is made by `openReader`, which writes nothing when it is there; an entry is delivered by `Take` under the receiver's
  lease and settled with its request's marks in one change (`deliveryUpdate`). Forgetting and draining an agent judge what ties it with the
  same `ownReads`, `ownTies` and `ownGuards`: a new tie goes there, with its guard, or in `heldElsewhere` when it is in another's record.
  A lease is taken, renewed and ended by `acquire`, `renew` and `release` (`bus/record.go`), whichever it is; an entry the dispatcher
  sends with no other condition is `fencedAppend`.
  What only the holder of the dispatch lease of one project may read or write goes through `held` or `heldAs` (`bus/projectid.go`), which read the lease and
  the id together. A delete of the project is `deleteIfQuiet`: what must stop it is a guard there, never a check before it.
  An agent's entry of `{p}:agents` changes through `updateSnapshot` alone, guarded on that entry as read: the change it is given may run again.
  A stream is read with `span` (all of it), `newest` (its last ones, the oldest first) or `entry` (one, by its id), and `event` gives an entry as every
  reader of the bus has it (`bus/stream.go`). An activity entry is `add`; `Empty` clears a stream and keeps its readers. Whether a stream lost entries is in its
  `Tail`: more were `Added` than its `Length`.
  `bus.Connect` gives a `bus.Conn`, not a Redis client: `bus.Open` and the functions on every project take it. A test that also writes on the
  broker beside the bus uses `bustest.Connect`, which gives the client, and `bus.Open(bus.OnRedis(r), project)`.
