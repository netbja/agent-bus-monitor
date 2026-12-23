# One Go interface in front of Redis (native broker, step 1)

- Status: r1, for review. The person agreed to the direction on 2026-12-23 (a small native broker, one
  SQLite file per project, no Redis); this spec is step 1 only: the same Redis, behind one Go interface.
- Base: origin/dev `1dc700fe`. Every file:line was read there. Figures marked **[measured]** come from the
  adapter and the pilot of the second pull request, on Redis 8.2.3, a unix socket, 4 cores.
- Not here: a native engine, SQLite, TLS, a `broker.engine` setting. No migration code in agentbus, ever:
  the copy to SQLite will be a one-shot script outside the binary.

## 1. What changes

Today a rule is a Lua script: 151 of them in `bus/`, sent by 88 files that import go-redis. A native broker
would have to rewrite each one. After step 1, a rule is Go: it reads, decides, then asks for its writes,
guarded on what it read. Only an adapter knows Redis.

Nothing changes for the person, the agents or the stored data. An agent on the previous build works beside
the new one, on the same keys, its scripts running between our reads and our writes (§5).

| Package | Holds |
|---|---|
| `broker` | the interface, the guards and writes, the errors, `Retry`. No dependency |
| `broker/redisbroker` | the only implementation, over go-redis: one script for every guarded write, one to take a pending entry |
| `bus` | the rules, through `Bus.k`, a `broker.Broker` bound to the project |

## 2. The eight operations

```go
type Broker interface {
	Hello(ctx) (Hello, error)                      // protocol, project, time, and who the broker sees
	Get(ctx, reads ...Read) (Snapshot, error)      // records at one instant, with the broker's time
	List(ctx, prefix string) ([]Record, error)     // the project's keys under a prefix, with their type
	Read(ctx, ReadRequest) ([]Entry, error)        // a journal after a position (waiting or not), a range, the newest
	Apply(ctx, Change) (Applied, error)            // every guard, then every write, or nothing
	Take(ctx, TakeRequest) (*Taken, error)         // a reader's oldest pending entry, else its next one
	Ack(ctx, AckRequest) error                     // confirm one, with the writes that go with it
	Export(ctx) (Copy, error)                      // every record at one instant, in the engine's own format
}
```

A `Key` is a record's name without its project (`ideas`, `gate:coder`). A record is a value, a map or a
journal: Redis's string, hash and stream.

**What each leaves room for.** `Hello.Caller` is where a native broker names the process it sees; on Redis
it is empty. `Append` takes `AppendOptions`, so a delivery date can be added with no change to its callers.
A caller names a retention (`KeepActivity`), never a number of entries: the body-lost fix, which changes how
the cmd journal is trimmed, is then one line of the adapter.

**Get and one instant.** Several reads go in a `MULTI`; one read goes as a plain command after `TIME`. The
observer's ACL user has no `MULTI` (`bus/acl.go`, `+@read +@connection +time`), so an observer's read of
several records stays several Gets, as it is today.

## 3. Guards and writes

`Apply(Change{Guards, Writes})` checks the guards in order. The first that does not hold ends it with a
`Conflict`, which says which one: a rule can turn "guard 0 failed" into "not the lease holder" with no read.

| Guard | Holds when |
|---|---|
| `ValueIs`, `ValueIsFor` | a value is this one, with at least so long before it expires. **A lease check is this guard** |
| `Absent`, `Present` | there is no such record, there is one |
| `FieldIs`, `FieldAbsent`, `FieldPresent`, `FieldWas` | a map's field, one by one, or as it was read |
| `Unchanged(key, rev)` | a map or a journal is as it was read |
| `NotAfter(t)` | the broker's time has not passed `t` |

| Write | Does |
|---|---|
| `Put`, `Remove`, `Add` | a map's field: set, delete, add a number |
| `Set`, `Drop`, `Expire` | a value, any record's deletion, its expiry |
| `Append` | a journal entry |

A text to write may hold two things only the broker knows: `Now()`, its time, and `Ref(i)`, the result of
write `i` of the same change (an entry's id, an `Add`'s new number). So a request's record names the entry
that carries it (`publishRequest`), a time is always the broker's, and a rule that only stamps needs no read.
`Object` builds JSON around them and keeps every member it does not know, as the board needs.

These come with the first family that needs them, not before:

| To add | For |
|---|---|
| guard `EntryPresent`; reads `Entry`, `Span`, `Info` (length, entries added, last id), `Left` (time to expiry) | hand-off, reopening, accepting, the archive's `heldStreams` |
| guard `ReaderIs(journal, reader, cursor, pending)`; reads `Reader` and `Pending`; writes `OpenReader`, `MoveReader`, `DropReader`, and an ack of several ids | parking, draining, forgetting |
| guard `NamesAre(prefix, rev)`, the keys under a prefix as listed | `drainGoneQueue`, `deleteIfQuiet` |
| writes on a set (`plan:ignore`), a list (`plan:next`) and a scored set (`merge:used`, `promote:used`) | four keys; a native engine can store all three as maps |
| `RemoveEntries`, `Trim`, `ExpireIfNone`, a time in seconds | `pruneOutbox`, `--reset`, `ciuseCount`, the board's `updated` |

They are kinds of guard and write, not operations. The count stays eight.

**`Unchanged` on Redis.** A map has no version there. The adapter's `Rev` is the number of fields and two
sums of 48 bits of each field's SHA-1, computed in Go from what was read and in the script at the write. It
finds an accident, not a forgery, and whoever could forge it can already write the record. A journal's is
its last entry's id. A `Rev` is opaque and never stored: `planLoadDraft` keeps its own digests.

**Its cost is today's cost [measured].** A script that walks the board decodes every entry; the guard hashes
every entry. Entries of 1.5 KB:

| Board | Today: walk and decode, p50 | `Unchanged` alone, p50 | Get + guarded Apply, p50 |
|---|---|---|---|
| 100 | 0.8 ms | 1.0 ms | 1.4 ms |
| 300 | 2.8 ms | 2.5 ms | 4.0 ms |
| 1000 | 9.9 ms | 9.2 ms | 12.1 ms |

## 4. A refused change writes nothing

Redis does not undo what a script wrote before its error. The adapter's script therefore plans first: guards,
then the type of every written key and the number under every `Add`, then the writes. What Go can see
(`Change.Check`: a bad key, a `Ref` to a later write, an unknown retention) never leaves the process.

Today these can write before they refuse or fail. None is known to have done harm:

- **On purpose, while refusing:** the four asks scripts sweep expired asks first; `mergeConsume` and
  `promoteConsume` trim the used list before they answer "already used"; `beginAutoPop` records why it
  declined; `parkStop` deletes the intent it refuses. These become a second, separate Apply.
- **A bug, small:** `fencedHealthDaily` (`bus/health.go:175`) marks the day done, then finds no sentinel and
  returns. Its comment says "the next pass checks again"; the next pass sees the day done. A sentinel
  registered later that day gets no daily review. Not changed here.
- **On an error only** (a key of the wrong type, JSON that does not decode, or over about 8,000 arguments to `unpack`):
  `contextReplace`, `observedReplace`, `quotaReplace`, `tokensReplace`, `putWake` and `doctorReplace` have
  already dropped the old record; `publishRequest`, `fencedPublishRequest` and `requestTransition` (block, done)
  have already sent the message; `beginAutoRetire`, `beginAutoPop`, `beginSelfRepair` and `beginSwap` already hold the
  intent; `fencedChallenge` has already opened a gate with no challenge behind it; `hostClose`, `hostAccept`,
  `drainGoneQueue`, `forgetIfClear` and `ideaAdd` (the number) are half done.
  `restoreProject` undoes itself, except after its last step.

## 5. Read, decide, apply: retries and older builds

A rule is one function inside `broker.Retry`: read, decide, `Apply`; on a conflict, a random wait of at most
10 ms, then the whole function again, 64 times at most, then `ErrContended`. The decision is always taken on
what the guards hold, so a retry can end in a refusal ("someone else changed it"), as today.

- **Guard what the decision used, no more.** A rule on one task guards that entry's field. Only a rule that
  counts or searches the board (accepting under a limit, a request's duplicate check) guards the whole.
- **A lease is a guard of the same Apply**, never a read before it.
- **Contention [measured].** 100 callers at once on one idea: one winner, 99 told, 1 to 4 retries. With the
  whole board of 300 as the guard: 8 callers, 22 retries, the slowest 94 ms; 30 callers, 298 retries, the
  slowest 1.2 s, none gave up. Thirty agents accepting in the same instant is a bound, not a case seen.
- **An older build wins ties.** Its script takes one trip, ours two. Eight callers racing for one move, all
  at once: the old side won 50 of the last 50. With up to 1 ms of head start to ours: 12 of 50. Nothing is
  lost, one of them wins and the other is told; but under constant writes by older agents ours retries more.
  It ends when they are restarted.
- **A reply lost.** go-redis sends a command again when its reply is lost. A guarded change then meets its
  own write and reports a conflict, exactly as the scripts do today. A rule that must not do so carries a
  request id, as `AddIdea` has.
- **Numbers.** Lua prints 14 digits and turns `[]` into `{}`; Go keeps both exact. The workarounds for a
  macOS start time (`park.go`, `forgetclear.go`) are not needed in a converted rule. They stay in what an
  older build reads.

**One more trip.** 51 scripts become one Apply, 95 a Get and an Apply. On a local socket the second trip costs
about 0.1 ms. Through an SSH tunnel it costs the tunnel's round trip, once per rule.

## 6. The hard ones

- **`askAnswer`**: Get asks, and the promotion's record when there is one. Guards: `Unchanged(asks)`,
  `FieldIs` on the promotion's ask and sha. Writes: the answer, the person's proof and its expiry, the reply,
  the ask's end. The proof and the answer stay in one Apply, which is the point of the script.
- **`planLoadDraft`**: Get the draft, the active plan, the ask, its answer, the reply entry, and each input.
  Go checks the approval and compares each input's digest with the one the draft kept, then guards each
  record on what this read saw. Up to a dozen records in `KEYS`, as today.
- **`unplannedSort`**: six verbs in one script become one function each. It needs the set and list writes.
- **`ciStepScript`**: it writes its progress after each message, because a script that fails half way must
  resume. In one Apply all the messages go or none: the letters it keeps (`o`, `m`, `n`) are still written, for an
  older build, but nothing depends on them within a change.
- **`relayApply`**: already a plan of guards (`pre`) and writes (`ops`) as data, with `Ref`-like references.
  It maps one to one. The refusal's reason comes from `Conflict.Guard`; the refusal's own record is a second
  Apply, guarded on `FieldAbsent(result, id)`, as is the first, so an entry is answered once.
- **`forgetIfClear`**: Get the registration, asks, board, gate, wake; the reader's cursor and pending count;
  the entries after the cursor. Guards: the retire intent, the registration, `Unchanged` board, gate and
  asks, `ReaderIs`, `Unchanged(cmd)`. Any new cmd entry makes it retry.
- **`drainGoneQueue`**: the same, plus every gate and mission of the project. Today it finds them with `SCAN`
  and reads keys it never declared. Here: `List`, Get them all, guard each with `Unchanged` and both listings
  with `NamesAre`. All its keys are then in `KEYS`. It is the most guarded change, runs rarely, and gives up
  safely: a drain not done now is done at the next pass.
- **`restoreProject`** does not fit. It puts back `DUMP` payloads, which only Redis reads, and undoes itself
  with `RESTORE`. No operation of the eight writes an engine's own copy back. **It needs no ninth one**:
  restoring a native project is replacing its file while the broker does not hold it, which is the engine's
  administration, like `BGSAVE`. Proposal: it goes with the Redis administration, and with it.

## 7. For the person or the reviewers to decide

1. **`restoreProject` as administration, not as a ninth operation** (above).
2. **The audit chain.** Nine scripts write an audit line whose hash includes the previous line's, and a
   failure to write it must not stop the act (`audit_try`). Computed in Go, each act would be guarded on the
   audit's last line and retried whenever anyone else audits. Proposal: the chain is the journal's own
   property, `AppendOptions{Keep: KeepAudit, Chain: true}`, computed by the engine at the write, and left out
   when the audit key cannot take it. A native broker is the better place for it anyway.
3. **A proof its reader may not write.** With `broker.acl` on, Redis wants write rights on every key in
   `KEYS`. `promoteConsume` reads the person's proof, which master may only read, so it names the key in
   `ARGV` (`bus/promote.go`, promote-noperm). A guard on it would be refused. Proposal: Get the proof, then
   Apply without a guard on it: it is written once, by the person's busmon, and `promote:used` still makes it
   good for one promotion. The five open ACL findings (`aclOpen`, `bus/aclinventory_test.go`) stay as they are.
4. **The latency bound.** The directive allows 20 % more on `subscribe --drain`, `status` and
   `request accept`. This spec reads it as the command's time, as an agent waits for it. The operation inside
   can take longer: an idea's move goes from 0.14 to 0.23 ms, in a command of 23 ms **[measured]**.

## 8. Order, and what stays

1. This spec.
2. `broker`, `broker/redisbroker`, and ideas. **Then a stop for the person's answer.**
3. The families of §9 in their order, one pull request each. Leases, delivery and the merge queue come last.
4. The callers outside `bus/`, then `*redis.Client` leaves the exported signatures. `Projects` lists every
   project on a broker, and an interface bound to one project cannot: it goes with the connection.

Each family also moves its plain commands (about 50 `HSET`, `DEL`, `SET` and the like in `bus/`) and the three
`WATCH` transactions (`ident.go`, `resume.go`, `retros.go`), which are already read, decide, write.

**Redis administration stays outside**, in `bus/redisadmin`, to be deleted with Redis: ACL users and
passwords, `INFO`, `CONFIG`, `BGSAVE`, `MEMORY USAGE`, the restore, the test broker.

**Guards for the reviewers:**

- `TestRedisImportsOnlyShrink`: the files that import go-redis are listed in
  `bus/testdata/redis-imports.txt`, 111 now. One more fails, and one listed that no longer does fails too.
- Every converted rule keeps its tests, gets one with many callers at once, and one beside the old script,
  kept word for word in the test.
- `TestNoStructWriterOfTheBoard` must learn `broker.Put` on the board before family 11.
- The ACL inventory records the adapter's script by its keys, and names the rule that sent it.

## 9. Every script

`lease` is `ValueIs` on the lease the rule holds. `audit` is §7.2. "As read" is a guard on the value the Get
returned. A script with only `apply` takes one trip.


**1. Ideas (the pilot)**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `ideaAdd` | `ideas.go:164` | get, apply | the request's field as read | Add seq, Put idea and state, Remove old requests |  |
| `ideaSet` | `ideas.go:191` | get, apply | agent absent, idea, state and log as read | Put state and log, Append cmd |  |

**2. Small records with no lease**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `setBackground` | `background.go:39` | apply | - | Drop, Put x3, Expire |  |
| `checkbackSet` | `checkback.go:47` | get, apply | the field as read | Put |  |
| `checkPut` | `checks.go:50` | get, apply | the field as read (its `tries`) | Put |  |
| `ciuseCount` | `ciuse.go:84` | get, apply | for a new name: Unchanged, for the cap | Add per name, or Add to the overflow; ExpireIfNone | counts only, so a retry is cheap |
| `doctorReplace` | `doctor.go:26` | apply | - | Drop, Put per row | today a bad row stops it half done |
| `helperWrite` | `helpers.go:160` | apply | - | Put |  |
| `seenMark` | `seen.go:36` | get, apply | project live (Present), each field as read | Put, Remove the oldest |  |
| `stampedHSet` | `services.go:51` | apply | Present, when asked | Put |  |
| `putHealthNote` | `health.go:297` | apply | FieldPresent installed | Put |  |
| `mergeDrop` | `mergequeue.go:155` | apply | - | Put |  |
| `sayMerged` | `mergesaid.go:39` | get, apply | - | Put, Remove old ones, Expire |  |

**3. The dispatcher's records**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `contextReplace` | `context.go:76` | apply | lease | Drop, Put per field, Expire |  |
| `losableReplace` | `losable.go:38` | apply | lease | Drop, Put per field, Expire |  |
| `observedReplace` | `observed.go:96` | apply | lease | Drop, Put per field, Expire |  |
| `notifiedSet` | `notified.go:26` | apply | lease | Put per field |  |
| `notifiedClear` | `notified.go:37` | apply | lease | Drop |  |
| `notifiedBaseline` | `notified.go:50` | apply | lease | Put per field |  |
| `sessionsRecord` | `tokens.go:57` | get, apply | lease, each session as read | Put, Remove old and over the cap |  |
| `tokensReplace` | `tokens.go:146` | apply | lease | Drop, Put per field |  |
| `tokenQuartersReplace` | `tokens.go:242` | get, apply | lease | Drop, Put per field | reads only the time |
| `quotaHistAdd` | `tokens.go:317` | apply | lease | Append per row |  |
| `quotaHSet` | `quotakeys.go:24` | apply | lease | Put per field |  |
| `quotaHDel` | `quotakeys.go:30` | apply | lease | Remove per field |  |
| `quotaReplace` | `quotakeys.go:60` | apply | lease | Drop, Put per field |  |
| `fencedSetUsage` | `stream.go:1254` | apply | lease, FieldPresent installed | Put |  |
| `bgTasksWrite` | `bgtasks.go:268` | get, apply | the value as read | Set |  |
| `fencedDropBgTasks` | `bgtasks.go:433` | get, apply | lease, the value as read | Drop | reads Left |
| `ciHistPut` | `cihist.go:72` | get, apply | lease, seq and each head as read | Put, Add seq, Remove the oldest |  |

**4. Pause, suspend, run budget, reboot**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `setPause` | `pause.go:42` | get, apply | the value as read | Set |  |
| `resumePause` | `pause.go:99` | get, apply | the value as read | Drop |  |
| `fencedResume` | `pause.go:161` | get, apply | lease, the value as read | Drop, Append cmd | "not before" is read from the broker's time, which only grows |
| `fencedQuotaPause` | `quotakeys.go:113` | get, apply | lease, the value as read | Set, audit |  |
| `fencedQuotaUnpause` | `quotakeys.go:151` | apply | lease, ValueIs | Drop, Append cmd |  |
| `fencedQuotaRepause` | `quotakeys.go:205` | apply | lease, ValueIs | Set, audit |  |
| `suspendScript` | `suspend.go:51` | get, apply | the value as read | Set | `until` is the broker's time plus a length: from the read's time |
| `unsuspendScript` | `suspend.go:108` | get, apply | the value as read | Set or Drop, Append cmd |  |
| `fencedSuspendScript` | `reboot.go:110` | get, apply | lease, the value as read | Set | as suspendScript |
| `fencedRebootPut` | `reboot.go:60` | apply | lease | Set |  |
| `fencedRebootDel` | `reboot.go:86` | get, apply | lease, the value as read | Drop |  |
| `runPassScript` | `run.go:90` | get, apply | lease, the run's fields as read | Put, Add paused_ms and deliveries |  |
| `runDrainScript` | `run.go:168` | get, apply | lease, state and why as read | Put, Add drains | the reply uses Add's result |
| `runQuotaReleaseScript` | `run.go:203` | apply | lease, FieldIs state and why | Put x3 |  |
| `runStopScript` | `run.go:223` | get, apply | lease, state and the pause as read | Put, Set |  |
| `runResetScript` | `run.go:251` | get, apply | the pause as read | Drop x2 |  |

**5. Plan**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `planLoad` | `plan.go:119` | get, apply | Absent draft, Unchanged facts | Set, Remove facts, Drop x2 |  |
| `planFactSet` | `plan.go:293` | get, apply | the plan and the fact as read | Put |  |
| `planDraftSet` | `plandraft.go:132` | apply | ValueIs or Absent | Set or Drop |  |
| `planLoadDraft` | `plandraft.go:285` | get, apply | see §6 | Set, Remove facts, Drop x3 | hard |
| `unplannedSort` | `plansort.go:80` | get, apply | see §6 | set and list writes, Put | hard |
| `unplannedPut` | `planunplanned.go:105` | get, apply | lease, the plan as read, Unchanged unplanned | Put, Remove, or Drop first |  |

**6. Asks and the person's proofs**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `askCreate` | `asks.go:280` | get, apply | Unchanged asks | Append cmd, Put, Remove | the new entry's id names the fields: Ref |
| `askAnswer` | `asks.go:320` | get, apply | see §6 | Put, Append cmd, proof Put x3 and Expire | hard |
| `askWithdraw` | `asks.go:368` | get, apply | Unchanged asks | Put, Remove |  |
| `askWithdrawQuestion` | `asks.go:383` | get, apply | Unchanged asks | Put, Append cmd, Remove |  |
| `keepAnswered` | `drainask.go:308` | get, apply | FieldIs state | Put, Expire |  |
| `mergeYesWrite` | `mergeapproval.go:37` | apply | Absent | Put x3, Expire |  |
| `mergeConsume` | `mergeapproval.go:235` | get, apply | NotAfter the yes's end, not used yet | scored set: trim, insert |  |
| `promoteOpenWrite` | `promote.go:120` | apply | - | Drop, Put x5 |  |
| `promoteConsume` | `promote.go:226` | get, apply | the open record as read, not used yet | scored set: trim, insert; Drop | ACL, see §7 |

**7. Retros**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `retroMoveRejected` | `retros.go:178` | get, apply | FieldAbsent moved, Unchanged retros | Put, Remove |  |
| `retroStore` | `retros.go:457` | get, apply | Unchanged retros | Put | the cap counts every retro |
| `retroCAS` | `retros.go:479` | apply | FieldIs | Put |  |
| `retroUnrejectScript` | `retros.go:918` | get, apply | FieldIs x2 | Remove, Put | the refusal names the other value, so it is read |

**8. Health, CI, conflicts, one-time notices**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `fencedHealthPut` | `health.go:84` | get, apply | lease, installed, the check and sentinel as read | Put, Append log, Append cmd |  |
| `fencedHealthDaily` | `health.go:175` | get, apply | lease, installed, the day and sentinel as read | Set, Append cmd |  |
| `fencedMiningWake` | `health.go:397` | get, apply | lease, installed, the mark and sentinel as read | Set, Append cmd |  |
| `ciStepScript` | `ci.go:61` | get, apply | see §6 | Put, Append cmd and notify, audit | hard |
| `ciForgetScript` | `ci.go:198` | apply | lease | Remove per field |  |
| `conflictTrackScript` | `conflict.go:55` | get, apply | lease, the field as read | Put |  |
| `conflictForgetScript` | `conflict.go:138` | apply | lease | Remove per field |  |
| `fencedEntryOnce` | `once.go:18` | get, apply | lease, Absent swap, the mark as read | Append, Put |  |
| `fencedEntryOnceMarks` | `once.go:84` | get, apply | lease, Absent swap, the mark as read | Append, Put per mark |  |
| `fencedEntryOnceAt` | `once.go:127` | get, apply | lease, Absent swap, the mark as read | Append, Put, Put Ref |  |
| `cmdOnce` | `swap.go:290` | get, apply | the mark as read | Append, Put |  |
| `auditAppend` | `audit.go:219` | apply | - | audit | see §7 |

**9. Conductor and host operations**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `fencedHSet` | `conductorkeys.go:73` | apply | lease | Put |  |
| `fencedHDel` | `conductorkeys.go:147` | apply | lease | Remove | the reply counts: read first where a caller uses it |
| `fencedXAck` | `conductorkeys.go:234` | apply | lease | ack | `Ack` with a guard |
| `fencedMissionBatch` | `conductorkeys.go:316` | apply | lease | Put per field |  |
| `fencedCmdWithChange` | `conductorkeys.go:342` | get, apply | lease, the record as read | Append, Put |  |
| `fencedCmdsWithChange` | `conductorkeys.go:389` | get, apply | lease, the record as read | Append per entry, Put |  |
| `fencedBoardState` | `conductorkeys.go:114` | get, apply | lease, the entry as read | Put |  |
| `fencedPublishRequest` | `conductorkeys.go:86` | get, apply | lease, Absent swap, FieldAbsent task | Append, Put with Ref |  |
| `fencedChallenge` | `conductorkeys.go:127` | apply | lease, Absent swap x2 | Put gate, Append |  |
| `hostAccept` | `hostop.go:210` | get, apply | lease, FieldAbsent | Put, Append |  |
| `hostClose` | `hostop.go:262` | get, apply | lease, the operation as read | Put, Append |  |
| `hostRunning` | `hostop.go:316` | get, apply | lease, the operation as read | Put |  |
| `hostWithdraw` | `hostop.go:373` | apply | FieldAbsent | Put |  |
| `hostPrune` | `hostop.go:407` | get, apply | lease, each dropped field as read | Remove |  |

**10. Agents: hand-off, park, retire, pop, repair, swap**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `handoffDeclare` | `handoff.go:57` | get, apply | the registration as read, EntryPresent report | Append status, Put | `at` becomes Now: the same ms as the id's |
| `handoffDelete` | `handoff.go:161` | get, apply | lease, the hand-off as read | Remove |  |
| `clearReserve` | `handoff.go:268` | get, apply | lease, the hand-off and mark as read, EntryPresent | Put | reads the status journal's Info |
| `parkIntent` | `park.go:144` | get, apply | registration and resume as read, Unchanged board, ReaderIs, Unchanged cmd | Put | reads what the agent still holds, as forgetIfClear |
| `parkStop` | `park.go:255` | get, apply | lease, the intent, then as parkIntent | Put or Remove |  |
| `parkDone` | `park.go:300` | get, apply | lease, the intent as read | Put |  |
| `beginAutoRetire` | `autoretire.go:21` | apply | lease, FieldPresent agent, Absent swap | Set, Append swaps |  |
| `ownAutoRetire` | `autoretire.go:31` | get, apply | lease, the intent as read | Drop or none | a check alone is an Apply with no write |
| `fencedRetireSwap` | `autoretire.go:43` | apply | lease | Remove, Append swaps |  |
| `beginAutoPop` | `autopop.go:117` | get, apply | lease, no hold, Absent swap, Unchanged autopop | Set, Append swaps, Put, audit | a refusal writes its own record |
| `endAutoPop` | `autopop.go:230` | get, apply | lease, the run and the intent as read | Remove, Drop, Append swaps, Add or Put, audit |  |
| `autoPopEnded` | `autopop.go:305` | apply | lease | Put |  |
| `autoPopDecline` | `autopop.go:360` | apply | lease | Put |  |
| `autoPopRegistered` | `autopop.go:387` | apply | lease | Remove |  |
| `beginSelfRepair` | `selfrepair.go:54` | get, apply | lease, FieldPresent agent, Absent swap, the attempts as read | Set, Append swaps, Put |  |
| `ownSelfRepair` | `selfrepair.go:80` | get, apply | lease, the intent as read | Drop or none |  |
| `fencedLogSwap` | `selfrepair.go:201` | apply | lease | Append swaps |  |
| `finishSelfRepair` | `selfrepair.go:260` | get, apply | lease, the intent and the list as read | Drop, Append swaps, Put, Put named by Ref |  |
| `markCrashLoop` | `selfrepair.go:391` | get, apply | lease, FieldAbsent | Put |  |
| `resetSelfRepair` | `selfrepair.go:416` | get, apply | - | Remove x3 | the reply says whether there was one |
| `ackOwed` | `selfrepair.go:463` | get, apply | lease, FieldIs | Remove |  |
| `ownSwap` | `swap.go:87` | get, apply | the intent as read | Drop or Expire |  |
| `beginSwap` | `swaplog.go:146` | apply | Absent swap, FieldPresent when asked | Set, Append swaps |  |
| `swapDone` | `swaplog.go:208` | apply | - | Put or Remove, Append swaps |  |
| `openGate` | `swap.go:319` | apply | Absent swap x2 | Put | the reply says new or not: read first where used |
| `closeGateIf` | `gates.go:88` | get, apply | FieldIs | Remove, Append cmd |  |

**11. Board and requests**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `boardMutation` | `board.go:111` | get, apply | the entry as read | Put |  |
| `publishRequest` | `requests.go:292` | get, apply | Absent swap, FieldAbsent task, Unchanged board when it scans | Append, Put with Ref |  |
| `requestTransition` | `requests.go:659` | get, apply | the entry as read; accept and branch: Unchanged board, EntryPresent, NotAfter expiry | Put, Append cmd | the longest: 200 lines, 6 verbs; one Go function per verb |
| `requestPriority` | `priority.go:117` | get, apply | the entry as read | Put |  |
| `requestParallel` | `steps.go:122` | get, apply | the entry as read | Put |  |
| `requestAbandon` | `steps.go:174` | get, apply | the entry as read | Put |  |
| `reopenScript` | `reopen.go:19` | get, apply | the entry as read, EntryPresent body | Put |  |
| `recordDelivered` | `delivered.go:66` | get, apply | the entries as read | Put |  |
| `requestMergedScript` | `requestmerged.go:34` | get, apply | lease, the entry as read | Put, Append swaps, audit |  |
| `requestDoneMergedScript` | `requestmerged.go:111` | get, apply | lease, the entry as read | Put, Append swaps |  |
| `requestMergedDeliveryScript` | `orphans.go:67` | get, apply | lease, the entry and the owner as read | Put, Append swaps, audit |  |
| `requestOrphanedScript` | `orphans.go:118` | get, apply | lease, the entry and the owner as read | Put, Append swaps |  |

**12. Relay of the reviewers' outboxes**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `relayApply` | `relay.go:561` | get, apply | see §6 | see §6 | hard; its plan is already data |
| `pruneOutbox` | `relay.go:665` | get, apply | lease | RemoveEntries, Remove |  |
| `fillInbox` | `inbox.go:116` | get, apply | lease, Unchanged inbox | Append per entry |  |

**13. Delivery, forgetting, draining**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `renewReceiver` | `delivery.go:25` | apply | lease | Expire |  |
| `releaseReceiver` | `delivery.go:28` | apply | lease | Drop |  |
| `claimRetained` | `delivery.go:521` | take | lease | - |  |
| `deliveryRecord` | `delivery.go:475` | get, ack | lease, the entry as read | Put, ack | `attempt` is a G with no ack |
| `fencedGroup` | `dispatchkeys.go:340` | get, apply | lease | OpenReader | its start is the broker's time less a length |
| `drainGoneQueue` | `draingone.go:84` | get, apply | see §6 | see §6 | hard |
| `forgetIfClear` | `forgetclear.go:86` | get, apply | see §6 | see §6 | hard |

**14. Dispatch lease, wakes, merge queue**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `renewDispatch` | `dispatchkeys.go:97` | apply | lease | Expire |  |
| `releaseDispatch` | `dispatchkeys.go:101` | apply | lease | Drop |  |
| `reserveWake` | `dispatchkeys.go:107` | get, apply | lease with time left, Absent swap, Unchanged wake | Drop, Put per field |  |
| `putWake` | `dispatchkeys.go:119` | apply | lease | Drop, Put per field |  |
| `deleteWake` | `dispatchkeys.go:125` | apply | lease | Drop |  |
| `fencedAdd` | `dispatchkeys.go:131` | apply | lease | Append |  |
| `mergeQueuePut` | `mergequeue.go:330` | get, apply | lease, each dropped field as read | Put per field, Expire, Remove |  |

**15. The project itself**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `claimProjectID` | `projectid.go:63` | get, apply | lease, Absent | Set |  |
| `heldStreams` | `projectid.go:155` | get | - | - | Get of the lease, the id, and each journal's Info and Span |
| `projectQuiet` | `deletequiet.go:83` | get | - | - |  |
| `deleteIfQuiet` | `deletequiet.go:90` | get, apply | Absent x2, Unchanged services | Drop per key |  |
| `restoreProject` | `backuprestore.go:34` | none | - | - | does not fit, see §6 |
