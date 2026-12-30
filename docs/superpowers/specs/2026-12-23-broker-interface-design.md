# One Go interface in front of Redis (native broker, step 1)

- Status: r3, for review. r1 and r2 were rejected by reviewer-codex and foureyes: r2 completed what the guards
  cover (§2 to §9), r3 a cap's guard and a request's deadline and body (§3, §5, §8, §9). The person agreed to
  the direction on 2026-12-23 (a small native broker, one SQLite file per project, no Redis); this spec is step 1
  only: the same Redis, behind one Go interface.
- Base: origin/dev `1dc700fe`. Every file:line was read there. Figures marked **[measured]** come from the
  adapter and the pilot of the second pull request, on Redis 8.2.3, a unix socket, 4 cores. They were
  taken again there with r3's reads and revisions, except the older build's 50 wins of 50 (§5), taken at r1.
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

A `Key` is a record's name without its project (`ideas`, `gate:coder`). A record is a value, a map, a
journal, a set, a dated set or a list: Redis's string, hash, stream, set, sorted set and list.

**What each leaves room for.** `Hello.Caller` is where a native broker names the process it sees; on Redis
it is empty. `Append` takes `AppendOptions`, so a delivery date can be added with no change to its callers.
A caller names a retention (`KeepActivity`) and gives a number of entries, or an age, only where it is the person's
own setting (the ledger's, the audit's): the body-lost fix, which changes how the cmd journal is trimmed, is then one
line of the adapter.

**Get and one instant.** Every Get, of one record or several, is one `MULTI` with `TIME` in it: the records and
the time are of the same instant. `TIME` followed by a plain read is not: the record could be newer than its
snapshot's time. The observer's ACL user has no `MULTI` (`bus/acl.go`, `+@read +@connection +time`), so its Get
is weaker, and says so: one record at a time, as today, the record first and `TIME` after. The time is then never
before the record it dates, and may be later by the gap between the two commands. That is enough to show an age.
An observer never applies, so no guard rests on such a snapshot.

## 3. Guards and writes

`Apply(Change{Guards, Writes})` checks the guards in order. The first that does not hold ends it with a
`Conflict`, which says which one: a rule can turn "guard 0 failed" into "not the lease holder" with no read.

| Guard | Holds when |
|---|---|
| `ValueIs`, `ValueIsFor` | a value is this one, with at least so long before it expires. **A lease check is this guard** |
| `Absent`, `Present` | there is no such record, there is one |
| `FieldIs`, `FieldAbsent`, `FieldPresent`, `FieldWas` | a map's field, one by one, or as it was read |
| `HasMember`, `NotMember`, `MemberWas` | a set's member, there or not, or as it was read |
| `Unchanged(key, rev)` | a map, a journal or a list is as it was read: nothing added, changed, moved or removed |
| `NotAfter(t)` | the broker's time has not passed `t`: at `t` itself it holds. "Before `t`" is `NotAfter(t-1)`, times being whole milliseconds |

Any guard may be `ReadOnly` (`g.Reading()`): the caller may read its record and perhaps not write it. It holds or fails all the
same. With `broker.acl` on, Redis wants write rights on every key in `KEYS`, so the adapter names this one in `ARGV`, and Redis
checks the read alone. Three rules need it: an approved draft's load, on its inputs; the pass on the unplanned work, on
the plan; `promoteConsume`, on the person's proof (§7.3).

| Write | Does |
|---|---|
| `Put`, `Remove`, `Add` | a map's field: set, delete, add a number |
| `Set`, `Drop`, `Expire` | a value, any record's deletion, its expiry |
| `Append` | a journal entry |
| `AddMember`, `RemoveMember` | a set's member |
| `AddDated`, `RemoveOlder` | a dated set's member, at the broker's time; those of some age or more |
| `Push`, `RemoveItem` | a list's item: at the end, and every one that reads so |

A text to write may hold two things only the broker knows: `Now()`, its time (`Later(d)`, that much after it;
`Seconds()`, in whole seconds), and `Ref(i)`, the result of write `i` of the same change (an entry's id, an
`Add`'s new number). So a request's record names the entry that carries it (`publishRequest`), a time is always
the broker's, and a rule that only stamps needs no read. `Object` builds JSON around them and keeps every member
it does not know, as the board needs.

Each came with the first rules that needed it, not before. They are kinds of guard, read and write, not operations: the count stays eight.

The board (family 11) brought its own: the guard `EntryPresent(journal, id)`, the read `Entries(journal, ids...)`,
`Later` and `Seconds`, the retentions `KeepEvents` and `KeepFor` (an age), and `AppendOptions.Chain` (§7.2).
The small records (family 2) brought the write `ExpireIfNone`. The dispatcher's records (family 3) brought the guards
`NoExpiry(key)`, the record is absent or has no expiry, and `ValueWas(key, found)`, a value as it was read, absent
included; and the retention `KeepReadings`, about 2000 entries. The pause and the run (family 4) brought none. The plan
(family 5) brought sets (`plan:ignore`) and lists (`plan:next`): the reads `Members` and `Items`, the guards `HasMember`,
`NotMember` and `MemberWas`, `Unchanged` on a list, and the writes `AddMember`, `RemoveMember`, `Push` and `RemoveItem`. A set
or a list with nothing left is no record. SQLite keeps members as fields and items as entries: no table changes.
The asks (family 6) brought the dated set (`merge:used`, `promote:used`): each member with the broker's time it was put there, a
sorted set in Redis, a field in SQLite. `HasMember` and `NotMember` guard it as any set, `AddDated` puts a member there, one already
there keeping its time, and `RemoveOlder(age)` takes out those that old. No rule reads the times, so nothing does.
The agents (family 10) brought the reads `Span(journal)`, all its entries, and `Reader(journal, reader)`, where the reader is and the
entries it was handed and has not acknowledged; the guard `ReaderIs(journal, reader, rev)`, that reader as it was read, at the same cursor with the same entries pending (not only as many: a
cursor set back can hand out others); and two facts
in the read `Tail`, the last id the journal gave (`LastID`, there even when its entry is gone) and the entries ever added (`Added`).
SQLite did not keep the last: its table `record` got the column `added`, and its files are of format 2; `scripts/redis-to-sqlite` copies it.
The relay (family 12) brought the write `RemoveEntry(journal, id)`, one entry out of a journal, which stays a journal with none left; and
the retention `KeepLast`, about `AppendOptions.Last` entries, for the ledger of verdicts, whose length the person sets. A change that is one
append to a journal that keeps all, with no guard, is a plain `XADD` on Redis: a reviewer's own user may send that to its outbox, and no script.
The delivery (family 13) brought four writes on a journal's reader: `OpenReader(journal, reader, from)`, which makes it, and the journal, and
leaves one already there where it is; `MoveReader`; `DropReader`; and `Settle(journal, reader, id)`, which takes one entry off what the reader
was handed and, unlike the operation `Ack`, is no error when it was not there. And one guard, `NamesAre(prefix, records)`: the keys under a
prefix are those `List` gave. It compares names, so it has no `Rev`; `drainGoneQueue` alone needs it (`deleteIfQuiet` lists again after its
delete and reports what came back). On Redis it is a `SCAN` in the script; its keys are read, never declared. No SQLite table changes.
The streams' plain commands (after the families) brought the read `Readers(journal)`: every reader's name and cursor, how many entries it has not
acknowledged and how many are past its cursor (`Ahead`, -1 when Redis cannot tell). Three facts more in the read `Tail`: how many
entries the journal has (`Length`), the oldest's id (`FirstID`) and the highest one removed by its id (`Removed`), which tell a journal that lost
some. And the write `Empty(journal)`, for `--reset`: every entry goes, the readers, what they have pending and the last id stay, and its
result is how many there were. SQLite did not keep the removed id: `record` got the columns `gone_ms` and `gone_n`, its files are of
format 3, and `scripts/redis-to-sqlite` copies it. No project is on a native broker yet, so no file is left behind.

**`Unchanged` on Redis.** A map has no version there. The adapter's `Rev` is the number of fields and two
sums of 48 bits of each field's SHA-1, computed in Go from what was read and in the script at the write. It
finds an accident, not a forgery, and whoever could forge it can already write the record. A journal's is
three numbers of `XINFO STREAM`: the last id, the length and the entries ever added. The last id alone misses the
deletion of an earlier entry (`pruneOutbox` does one). An addition raises the entries added, and a deletion or a
trim lowers the length without raising them, so no mix of the two gives the same three back. A list's is its number of
items and the SHA-1 of them all, each after its length. A `Rev` is opaque
and never stored: `runPlanLoadDraft` keeps its own digests.

**Its cost is today's cost [measured].** A script that walks the board decodes every entry; the guard hashes
every entry. Entries of 1.5 KB:

| Board | Today: walk and decode, p50 | `Unchanged` alone, p50 | Get + guarded Apply, p50 |
|---|---|---|---|
| 100 | 0.8 ms | 0.9 ms | 1.3 ms |
| 300 | 2.8 ms | 2.4 ms | 4.1 ms |
| 1000 | 9.9 ms | 8.1 ms | 12.8 ms |

## 4. A refused change writes nothing

Redis does not undo what a script wrote before its error. The adapter's script therefore plans first: guards,
then the type of every written key and the number under every `Add`, then the writes. What Go can see
(`Change.Check`: a bad key, a `Ref` to a later write, an unknown retention) never leaves the process.

Today these can write before they refuse or fail. None is known to have done harm:

- **On purpose, while refusing:** the four asks scripts sweep expired asks first; `mergeConsume` and
  `promoteConsume` trim the used list before they answer "already used". Converted, they do both in the change they apply, and
  a refusal leaves them to the next one: an ask past its expiry counts as gone in the decision either way, and a yes whose use
  could be trimmed has itself expired (its proof lives as long as its use is kept). `beginAutoPop` records why it
  declined; `parkStop` deletes the intent it refuses. Converted, the refusal is the change they apply: one Apply, guarded on
  what refused, so what is recorded or deleted is what was true then.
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
  "Used" is all the script decides on: a record it only reads, an entry that must exist, a member that must not.
  A count is a use of the whole record: a cap is decided under `Unchanged`, or two writers one below it both pass.
  And only where it decides: a check the script makes on one path is a guard on that path alone.
- **A removal is guarded too.** A field chosen for removal from what was read (expired, oldest, over a cap) carries
  `FieldWas` on the value read, unless `Unchanged` covers its record. Otherwise the field another caller, or an
  older build, has just renewed is deleted. A field the same change puts is never also removed: it is put over.
- **The broker's time moves between Get and Apply.** What time can only make truer needs no guard: an expiry
  passed, an entry trimmed. What it can make false does: "not expired yet" is `NotAfter` in the same Apply, with
  the script's own edge. A yes still holds at its last millisecond (`mergeConsume`); a request is expired at
  `expires_at` itself, so its guard is `NotAfter(expires_at-1)`.
- **A lease is a guard of the same Apply**, never a read before it.
- **Contention [measured].** 100 callers at once on one idea: one winner, 99 told, 21 to 98 retries, one each
  at most. With the whole board of 300 as the guard: 8 callers, 20 retries, the slowest 95 ms; 30 callers, 327
  retries, the slowest 1.1 s, none gave up. Thirty agents accepting in the same instant is a bound, not a case seen.
- **An older build wins ties.** Its script takes one trip, ours two. Eight callers racing for one move, all
  at once: the old side won 50 of the last 50. With up to 1 ms of head start to ours: 11 to 20 of 50. Nothing is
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
  Go checks the approval and compares each input with the one derived from, then guards each
  record on what this read saw. The reply entry needs no guard: it never changes, and one trimmed is no refusal.
- **`unplannedSort`**: six verbs in one script become three functions, each an act and its undo. All guard the plan as read, and the
  unplanned hash's `meta` and the item's entry as read (`FieldWas`, absent included): the person's sort is
  refused on them. `attach` and `unattach` add the task's fact as read; `next` and `unnext`, `Unchanged(plan:next)`
  on the list; `ignore` and `unignore`, `HasMember` or `NotMember`, as read, on `plan:ignore` for the PR and for the
  person's mark `<pr>:person`. So master's act never passes a mark the person made between the two trips.
  It needs the set and list writes.
- **`ciStepScript`**: it writes its progress after each message, because a script that fails half way must
  resume. In one Apply all the messages go or none: the letters it keeps (`o`, `m`, `n`) are still written, for an
  older build, but nothing depends on them within a change. Guards: the lease, the field as read, and
  `Absent` on the swap of each recipient a missing part goes to.
- **`relayApply`**: already a plan of guards (`pre`) and writes (`ops`) as data, with `Ref`-like references.
  It maps one to one, under the lease, but for `hdelif`, a removal that tests its field in the middle of the
  writes: that field is read too, guarded as read, and removed only when it holds the plan's value. The
  refusal's reason comes from `Conflict.Guard`; the refusal's own record is a second Apply, guarded on
  `FieldAbsent(result, id)`, as is the first, so an entry is answered once. An entry another pass has answered
  meanwhile gets that answer.
- **`forgetIfClear`**: Get the registration, asks, board, gate, wake; the reader's cursor and pending entries;
  the entries after the cursor. Guards: the retire intent, the registration, `Unchanged` board, gate and
  asks, `ReaderIs`, `Unchanged(cmd)`, and the wake record's `esc_id` as read. The dispatcher's fenced call adds
  its lease and the `resolved:<role>` mark as read; master's unfenced one names neither, as today, for want of
  the right to them. Without these three, a dispatcher that lost its lease could unregister an agent, erase a
  newer escalation with the wake record, or resolve one twice. Any new cmd entry makes it retry.
- **`drainGoneQueue`**: always fenced. Guards: the lease, the registration as read or absent, no swap intent,
  `Unchanged` board, gate and asks, `ReaderIs`, `Unchanged(cmd)`, `Unchanged` wake (it is rewritten), the
  `resolved:<role>` mark as read; plus every gate and mission of the project. Today it finds them with `SCAN`
  and reads keys it never declared. Here: `List`, Get them all, guard each with `Unchanged` and both listings
  with `NamesAre`. The gates and missions are guarded as records it only reads. It is the most guarded change, runs rarely, and gives up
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
   property, `AppendOptions{Keep: KeepFor, For: age, Chain: true}`, computed by the engine at the write, and left out
   when the audit key cannot take it. A native broker is the better place for it anyway. Built so with
   the board, whose merges write one; not yet confirmed by the person.
3. **A proof its reader may not write.** With `broker.acl` on, Redis wants write rights on every key in
   `KEYS`. `promoteConsume` reads the person's proof, which master may only read, so it names the key in
   `ARGV` (`bus/promote.go`, promote-noperm). An ordinary guard on it would be refused, and none at all would let a
   promotion pass on a proof that expired between Get and Apply. Proposal: keep what the script does, as a
   `ReadOnly` guard: two `FieldIs` on the proof (the sha, `yes`), checked in the same script as the writes, its key
   in `ARGV`. Redis checks each command's key against the user's read right, and this bus runs one broker, not a
   Cluster. `NotMember(promote:used, ask)` in that Apply makes the yes good for one promotion. Of the five open ACL
   findings (`aclOpen`, `bus/aclinventory_test.go`), the board's conversion closed one: sending a request only reads the
   run and the plan. The plan's own two are closed since: its writes are master's and the person's. The two others stay as they are.
4. **The latency bound.** The directive allows 20 % more on `subscribe --drain`, `status` and
   `request accept`. This spec reads it as the command's time, as an agent waits for it. The operation inside
   can take longer: an idea's move goes from 0.15 to 0.25 ms, in a command of 24 ms **[measured]**.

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
- Each guard of a §9 row, or of §6, gets a test that changes what it covers between Get and Apply and finds
  nothing written. For a removal, the old script renews the field there and the field stays: `ideaAdd`, an
  expired `req|<id>` renewed by the old writer, then our retry of the same request returns its idea and makes no
  second one; `sayMerged`, a statement said again. For a used yes, two callers at once: one spends it.
- Each cap gets two writers at once, one below it, with different new fields: `seenMark` ends at 512, not 513;
  `sessionsRecord` the same under one lease.
- `requestTransition`: a first accept at `expires_at` is refused, one a millisecond before is taken, one with no
  deadline is taken; an accepted request whose body is trimmed and whose deadline has passed is resumed from
  blocked and from review, and records its work branch.
- `TestNoStructWriterOfTheBoard` must learn `broker.Put` on the board before family 11.
- The ACL inventory records the adapter's script by its keys, and names the rule that sent it. A `ReadOnly` guard's
  key is in `ARGV`, so the inventory does not list it: a test under the role's real rights holds each rule that has one
  (`TestACLPlanGuardsOnWhatTheRoleOnlyReads`).

## 9. Every script

`lease` is `ValueIs` on the lease the rule holds. `audit` is §7.2. "As read" is a guard on the value the Get
returned, or on its absence. "Each removed" is every field the change removes (§5). A script with only `apply`
takes one trip.


**1. Ideas (the pilot)**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `ideaAdd` | `ideas.go:164` | get, apply | the request's field and each removed one as read | Remove old requests, Add seq, Put idea, state and the request | the change's own request is put, never also removed |
| `ideaSet` | `ideas.go:191` | get, apply | agent absent, idea, state and log as read | Put state and log, Append cmd |  |

**2. Small records with no lease**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `setBackground` | `background.go:39` | apply | - | Drop, Put x3, Expire |  |
| `checkbackSet` | `checkback.go:47` | get, apply | the field as read | Put |  |
| `checkPut` | `checks.go:50` | get, apply | the field as read (its `tries`) | Put |  |
| `ciuseCount` | `ciuse.go:84` | get, apply | for a new name: Unchanged, for the cap; else FieldPresent per name | Add per name, or Add to the overflow; ExpireIfNone | counts only, so a retry is cheap |
| `doctorReplace` | `doctor.go:26` | apply | - | Drop, Put per row | today a bad row stops it half done |
| `helperWrite` | `helpers.go:160` | apply | - | Put |  |
| `seenMark` | `seen.go:36` | get, apply | project live (Present), Unchanged seen | Put, Remove the oldest | the cap counts every field |
| `stampedHSet` | `services.go:51` | apply | Present, when asked | Put |  |
| `putHealthNote` | `health.go:297` | apply | FieldPresent installed | Put |  |
| `mergeDrop` | `mergequeue.go:155` | apply | - | Put |  |
| `sayMerged` | `mergesaid.go:39` | get, apply | each removed field as read | Remove old ones, Put, Expire | the change's own statement is put, never also removed |

**Converted (family 2).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| service state, health note, dropped head (one Apply) | 0.05 ms | 0.07 ms |
| check-back, code-intel count (Get, then Apply) | 0.05 ms | 0.12 ms |
| read receipt at the 512 cap | 3.6 ms | 1.4 ms |

New fields of one code-intel day counted all at once, each guarding the whole day, a day of 1000 fields: 8 callers, the
slowest 44 ms; 30 callers, 0.31 s; none gave up. The rules' code went from 1516 lines to 1621 (in characters, 2 % more).
The plain commands on these records moved with them, so nine files no longer import go-redis. No rule needed a ninth
operation or another stored layout. One difference in what is stored: an empty list stays `[]`, which the Lua JSON
encoder wrote as `{}`.

**3. The dispatcher's records**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `contextReplace` | `context.go:76` | apply | lease | Drop, Put per field, Expire |  |
| `losableReplace` | `losable.go:38` | apply | lease | Drop, Put per field, Expire |  |
| `observedReplace` | `observed.go:96` | apply | lease | Drop, Put per field, Expire |  |
| `notifiedSet` | `notified.go:26` | apply | lease | Put per field |  |
| `notifiedClear` | `notified.go:37` | apply | lease | Drop |  |
| `notifiedBaseline` | `notified.go:50` | apply | lease | Put per field |  |
| `sessionsRecord` | `tokens.go:57` | get, apply | lease, Unchanged sessions, NotAfter the oldest kept `last` + `SessionsKeep` | Put, Remove old and over the cap | the cap counts every session; one too old at the write goes |
| `tokensReplace` | `tokens.go:146` | apply | lease | Drop, Put per field |  |
| `tokenQuartersReplace` | `tokens.go:242` | hello, apply | lease, NotAfter the end of the quarter | Drop, Put per field | reads only the time; the window kept is the one at the write |
| `quotaHistAdd` | `tokens.go:317` | apply | lease | Append per row |  |
| `quotaHSet` | `quotakeys.go:24` | apply | lease | Put per field |  |
| `quotaHDel` | `quotakeys.go:30` | apply | lease | Remove per field |  |
| `quotaReplace` | `quotakeys.go:60` | apply | lease | Drop, Put per field |  |
| `fencedSetUsage` | `stream.go:1254` | apply | lease, FieldPresent installed | Put |  |
| `bgTasksWrite` | `bgtasks.go:268` | get, apply | the value as read, absent included | Set |  |
| `fencedDropBgTasks` | `bgtasks.go:433` | apply | lease, Present; NoExpiry when the pass judged it by a local process | Drop | a relayed agent's record has an expiry, and stays; the script used nothing of the value |
| `ciHistPut` | `cihist.go:72` | get, apply | lease, seq as read | Put, Add seq, Remove the oldest | every addition raises seq and no head is ever rewritten, so its guard covers each head and the cap |

**Converted (family 3).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a quota mark (one Apply) | 0.04 ms | 0.07 ms |
| 8 observations published whole | 0.06 ms | 0.12 ms |
| an agent's background tasks (Get, then Apply) | 0.06 ms | 0.14 ms |
| 480 token quarters published whole | 1.1 ms | 3.7 ms |
| a session at the 512 cap | 0.9 ms | 2.8 ms |
| a head in a CI history of 1900 | 0.06 ms | 1.1 ms |

The last three run once a minute at most, in the dispatcher's own passes. The rules' code went from 2513 lines to 2302
(in characters, 5 % less): the lease, the whole replacement and the JSON rows are each written once (`bus/record.go`).
`{p}:held`, written by the same scripts, and the plain commands on these records moved with them, so seven files no
longer import go-redis. No rule needed a ninth operation or another stored layout. Three differences: an empty list
stays `[]`, as in family 2; a row past Lua's 8000 arguments no longer fails the pass after the old record was dropped
(§4); and a key under `{p}:bgtasks:` whose name the broker does not take (a space, a glob), which no build writes, is
left alone instead of deleted.

**4. Pause, suspend, run budget, reboot**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `setPause` | `pause.go:42` | get, apply | the value as read | Set | `at`, and "in the future", from the read's time |
| `resumePause` | `pause.go:99` | get, apply | the value as read | Drop |  |
| `fencedResume` | `pause.go:161` | get, apply | lease, the value as read | Append cmd, Drop | "not before" is read from the broker's time, which only grows |
| `fencedQuotaPause` | `quotakeys.go:66` | get, apply | lease, the value as read | Set, audit | a refresh writes no audit line |
| `fencedQuotaUnpause` | `quotakeys.go:104` | get, apply | lease, the value as read | Drop, Append cmd |  |
| `fencedQuotaRepause` | `quotakeys.go:158` | get, apply | lease, the value as read | Set, audit |  |
| `suspendScript` | `suspend.go:51` | get, apply | the value as read | Set | `at` and `until` from the read's time: the caller is given the record as stored |
| `unsuspendScript` | `suspend.go:108` | apply, or two | ValueIs; NotAfter(until-1) of the previous pause when that is put back | Set; or Drop, Append cmd | with a previous pause, first the change that puts it back; when its guard says it is over, the other |
| `fencedSuspendScript` | `reboot.go:110` | get, apply | lease, the value as read | Set | as `suspendScript`, the same Go |
| `fencedRebootPut` | `reboot.go:60` | apply | lease | Set |  |
| `fencedRebootDel` | `reboot.go:86` | get, apply | lease, the value as read | Drop |  |
| `runPassScript` | `run.go:90` | get, apply | lease, Unchanged run; the pause as read when there is a run | Put | the pause decides whether the interval counts in `paused_ms`; the counts are put, not added: the run is guarded whole |
| `runDrainScript` | `run.go:168` | get, apply | lease, Unchanged run | Put |  |
| `runQuotaReleaseScript` | `run.go:203` | get, apply | lease, Unchanged run | Put x3 | by the same function as the three others on the run |
| `runStopScript` | `run.go:223` | get, apply | lease, Unchanged run, the pause as read | Put, Set |  |
| `runResetScript` | `run.go:251` | get, apply | the pause as read | Drop x2 |  |

**Converted (family 4).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a due pause ended, its directive sent | 0.12 ms | 0.17 ms |
| a quota pause refreshed | 0.10 ms | 0.15 ms |
| the reboot record (one Apply) | 0.07 ms | 0.09 ms |
| a pass on a run of one head | 0.16 ms | 0.24 ms |
| a pass on a run of 300 heads | 1.4 ms | 2.1 ms |
| a run stopped, the project paused | 0.06 ms | 0.20 ms |

The rules' code went from 899 lines to 833 (in characters, 10 % less): one function changes the run for its four rules, and
the suspend of the dispatcher and the person's are the same Go. Five files no longer import go-redis. No rule needed a
ninth operation, a new guard or another stored layout. Three differences: a read that fails is an error of
`FencedQuotaUnpause`, no longer "not this pause"; an empty list in the pause a suspend keeps stays `[]`; and a pass on
a run returns the record it wrote, where it read the run again after its script.

**5. Plan**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `planLoad` | `plan.go:119` | get, apply | Absent draft, Unchanged facts | Set, Remove facts, Drop x2 | shared with `planLoadDraft` |
| `planFactSet` | `plan.go:293` | get, apply | the plan and the fact as read | Put |  |
| `planDraftSet` | `plandraft.go:132` | apply | ValueIs or Absent | Set or Drop |  |
| `planLoadDraft` | `plandraft.go:285` | get, apply | see §6 | Set, Remove facts, Drop x3 | hard |
| `unplannedSort` | `plansort.go:80` | get, apply | see §6 | set and list writes, Put | hard |
| `unplannedPut` | `planunplanned.go:105` | get, apply | lease, the plan as read (ReadOnly), Unchanged unplanned | Put, Remove, or Drop first | another load active: the first two guards, no write |

**Converted (family 5).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a plan loaded | 0.08 ms | 0.26 ms |
| a note on a task, plan file of 0.1 / 60 KB | 0.07 / 0.37 ms | 0.17 / 0.81 ms |
| a draft recorded (one Apply) | 0.07 ms | 0.11 ms |
| an approved draft loaded, 5 inputs | 0.15 ms | 0.36 ms |
| an item attached, ignored | 0.09 ms | 0.25 ms |
| an item for the next plan, which holds none / 100 | 0.09 / 0.30 ms | 0.24 / 0.78 ms |
| a pass on the unplanned work | 0.10 ms | 0.25 ms |

The rules' code went from 962 lines to 982 (in characters, 5 % less). Five files no longer import go-redis. No rule needed a
ninth operation or another stored layout. Three differences: a refusal no longer ends in the script's mark
(`(PLAN_DRAFT_CHANGED)`); an empty list a task's facts hold stays `[]`; and of two questions of one ask with a draft's id,
which only a forged ask has, `plan draft show` too goes by the last, as the load always did.

**6. Asks and the person's proofs**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `askCreate` | `asks.go:280` | get, apply | Unchanged asks | Append cmd, Put, Remove | the new entry's id names the fields: Ref |
| `askAnswer` | `asks.go:320` | get, apply | see §6 | Put, Append cmd, proof Put x3 and Expire | hard |
| `askWithdraw` | `asks.go:368` | get, apply | Unchanged asks | Put, Remove |  |
| `askWithdrawQuestion` | `asks.go:383` | get, apply | Unchanged asks | Put, Append cmd, Remove |  |
| `keepAnswered` | `drainask.go:308` | get, apply | FieldIs state and definition | Put, Expire |  |
| `mergeYesWrite` | `mergeapproval.go:37` | apply | Absent | Put x3, Expire | with a guardrail, both proofs in one Apply |
| `mergeConsume` | `mergeapproval.go:235` | get, apply | NotAfter the yes's end, NotMember of `merge:used` | RemoveOlder, AddDated |  |
| `promoteOpenWrite` | `promote.go:120` | apply | - | Drop, Put x5 |  |
| `promoteConsume` | `promote.go:226` | get, apply | the open record as read, FieldIs x2 on the proof (ReadOnly), NotMember of `promote:used` | RemoveOlder, AddDated, Drop | ACL, see §7.3 |

**Converted (family 6).** The old scripts beside the Go rules, p50 **[measured]**, with no other ask kept / with 30:

| Rule | Old script | Go rule |
|---|---|---|
| a new ask | 0.11 / 0.20 ms | 0.21 / 0.56 ms |
| an ask replacing one | 0.16 / 0.24 ms | 0.26 / 0.64 ms |
| an answer | 0.16 / 0.24 ms | 0.31 / 0.73 ms |
| a question withdrawn by its asker | 0.11 / 0.18 ms | 0.21 / 0.58 ms |
| an ask withdrawn whole | 0.09 / 0.16 ms | 0.18 / 0.49 ms |
| a promotion's yes, with its proof | 0.18 / 0.24 ms | 0.41 / 0.81 ms |
| a promotion's yes consumed | 0.11 / 0.10 ms | 0.28 / 0.27 ms |

The rules' code went from 2119 lines to 2150 (in characters, 3 % less). Seven files no longer import go-redis;
`mergeapproval.go` keeps it for its probe of the ACL, which is Redis administration. No rule needed a ninth operation or
another stored layout. The interface gained the dated set (`TypeDated`, `AddDated`, `RemoveOlder`) for the refs used once.
Differences: a refused rule writes nothing, where a script swept the expired asks or trimmed the used refs before it refused;
an ask past its expiry is "no such ask" to every check, where some scripts first gave another reason,
and is not listed, removed or not; a rule applies only while no ask it kept has expired (`NotAfter` the first expiry);
many callers at once can end in "too many concurrent changes", which no script did; a drain ask that cannot
be kept says "the ask is not answered"; the merge's and the guardrail's proofs of one yes are written together or not at all;
a promotion's ref that no ask can have is refused before the broker is asked.

**7. Retros**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `retroMoveRejected` | `retros.go:178` | get, apply | Unchanged retros, Unchanged retros:rejected | Put, Remove | the mark of a move done is a field of the second |
| `retroStore` | `retros.go:457` | get, apply | Unchanged retros, Unchanged retros:rejected (ReadOnly) | Put | the cap counts every retro; with its `WATCH` transaction, one rule |
| `retroCAS` | `retros.go:479` | apply | FieldIs | Put |  |
| `retroUnrejectScript` | `retros.go:918` | get, apply | FieldIs x2 | Remove, Put | the refusal names the other value, so it is read |

**Converted (family 7).** The old scripts beside the Go rules, p50 **[measured]**, whole rule (an ask or a request it sends
included), with no other retro filed / with 50:

| Rule | Old script | Go rule |
|---|---|---|
| a retro filed, its ask opened | 1.17 / 2.16 ms | 1.25 / 3.42 ms |
| the same, under a day's cap | 1.17 / 2.70 ms | 1.18 / 3.32 ms |
| a retro routed, two rows rejected | 1.53 / 2.28 ms | 1.59 / 2.54 ms |
| a retro closed | 0.18 / 0.24 ms | 0.25 / 0.36 ms |
| a rejection taken back | 0.81 / 0.92 ms | 0.93 / 1.20 ms |
| an earlier release's rejections moved, once | 0.36 / 0.63 ms | 0.28 / 1.04 ms |

The rules' code went from 817 lines to 737 (in characters, 7 % less), and `retros.go` no longer imports go-redis. No rule
needed a ninth operation, another stored layout or an addition to the interface. Differences: a second retro for a task is
refused in the words meant for it, where Redis's `ERR RETRO_EXISTS` came through; a lesson an earlier release rejected is
refused before the task and the cap are looked at, as one on the list was; the rows a route rejects are recorded together;
a user whom the ACL refuses the list is told so by `unreject` before anything else.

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

**Converted (family 8).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a check measured, its status the same | 0.11 ms | 0.21 ms |
| the same, entering fail: the log and sentinel's wake | 0.13 ms | 0.29 ms |
| the daily round, sent / done already | 0.12 / 0.11 ms | 0.24 / 0.10 ms |
| the mining window ended | 0.12 ms | 0.22 ms |
| an entry of an episode, sent / sent already | 0.11 / 0.09 ms | 0.22 / 0.09 ms |
| a CI hand-off / the loop's stop / nothing to do | 0.19 / 0.20 / 0.15 ms | 0.32 / 0.30 / 0.10 ms |
| a conflict counted / forgotten | 0.10 / 0.10 ms | 0.17 / 0.15 ms |
| an audit line alone | 0.08 ms | 0.12 ms |

The files' code went from 1927 lines to 1806 (in characters, 7 % less): the four scripts of an entry sent once are one rule
(`entryOnce`), the three of the health loop share their checks (`healthStep`), and an audit line has one writer. `health.go`, `ci.go`,
`conflict.go`, `once.go` and `audit.go` no longer import go-redis; the two scripts that still write an audit line keep `auditLua`
until their family (relay, auto-pop), and `CmdDeliveryGroups` reads every reader of the journal, which is the archive's. No rule
needed a ninth operation, another stored layout or an addition to the interface. Differences: a CI step's messages, audit lines and
count are written together or not at all, where a script stopped half way left the rest to the next pass; the day of the daily round
is still the day when it is marked; a record of another type is told when a rule reads or writes it (the health rules looked at all of
theirs first), and before a lost lease; an audit line that cannot be written says so in our words; a count or a time that is no plain
whole number (`3.0`, `"5"`), which no build writes, reads as 0; many callers at once can end in "too many concurrent changes".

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
| `hostAccept` | `hostop.go:210` | get, apply | lease, FieldAbsent; NotAfter the directive's limit when it is accepted | Put, Append |  |
| `hostClose` | `hostop.go:262` | get, apply | lease, the operation as read | Put, Append |  |
| `hostRunning` | `hostop.go:316` | get, apply | lease, the operation as read | Put |  |
| `hostWithdraw` | `hostop.go:373` | apply | FieldAbsent | Put |  |
| `hostPrune` | `hostop.go:407` | get, apply | lease, each dropped field as read | Remove |  |

**Converted (family 9).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a mission's request | 0.12 ms | 0.26 ms |
| an attempt's board state | 0.14 ms | 0.20 ms |
| a challenge / its gate closed | 0.12 / 0.09 ms | 0.16 / 0.11 ms |
| a cmd / a mission's record / a batch of two | 0.11 / 0.09 / 0.09 ms | 0.15 / 0.11 / 0.14 ms |
| a signal and the change's record, sent / sent already | 0.12 / 0.10 ms | 0.25 / 0.10 ms |
| an operator command acknowledged | 0.09 ms | 0.11 ms |
| a host directive accepted / seen already | 0.12 / 0.10 ms | 0.24 / 0.09 ms |
| the same marked running / ended | 0.10 / 0.12 ms | 0.20 / 0.25 ms |
| the same withdrawn | 0.10 ms | 0.12 ms |
| ten records looked at, six pruned | 0.11 ms | 0.25 ms |

The files' code went from 1731 lines to 1782 (Lua put several statements on a line: in characters, 2 % less). A mission's request is
published by the board's own rule (`publish`), the two signals are one (`sendWithChange`), and the rules on a directive share their checks
(`hostStep`). `hostop.go` no longer imports go-redis. `conductorkeys.go` still does, for `ReadMissionOps`: it opens a reader, which comes
with the delivery (family 13); the conductor's lease goes with the dispatcher's (family 14), whose scripts it shares. No rule needed a
ninth operation, another stored layout or an addition to the interface. Differences: a directive whose window ends between the read and
the write is expired, not accepted; a board entry that cannot be read is told before a lost lease; an acknowledgement with no reader on
the journal, which nothing does, is an error; a directive's time written as text, which no build does, is no time; many callers
at once can end in "too many concurrent changes".

**10. Agents: hand-off, park, retire, pop, repair, swap**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `handoffDeclare` | `handoff.go:57` | get, apply | the registration as read, EntryPresent report | Append status, Put | `at` becomes Now: the same ms as the id's |
| `handoffDelete` | `handoff.go:161` | get, apply | lease, the hand-off as read | Remove |  |
| `clearReserve` | `handoff.go:268` | get, apply | lease, the hand-off and mark as read, EntryPresent report, Unchanged status | Put | it stores the status journal's last id and entries added |
| `parkIntent` | `park.go:144` | get, apply | EntryPresent report, registration and resume as read, Unchanged board, ReaderIs, Unchanged cmd | Put | reads what the agent still holds, as forgetIfClear |
| `parkStop` | `park.go:255` | get, apply | lease, the intent and the registration as read; when that is still the agent's process: Unchanged board, ReaderIs, Unchanged cmd | Put or Remove | no report nor resume: the intent has them |
| `parkDone` | `park.go:300` | get, apply | lease, the intent as read | Put |  |
| `beginAutoRetire` | `autoretire.go:21` | apply | lease, FieldPresent agent, Absent swap | Set, Append swaps |  |
| `ownAutoRetire` | `autoretire.go:31` | get, apply | lease, the intent as read | Drop or none | a check alone is the Get: the lease and the intent of one instant |
| `fencedRetireSwap` | `autoretire.go:43` | apply | lease | Remove, Append swaps |  |
| `beginAutoPop` | `autopop.go:117` | get, apply | lease, the hold and the intent as read, Unchanged autopop | Set, Append swaps, Put, audit | a refusal's record is guarded by what refused |
| `endAutoPop` | `autopop.go:230` | get, apply | lease, the role's `run`, `pend` and `starts` fields and the intent as read | Remove, Drop, Append swaps, Add or Put, audit |  |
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

**Converted (family 10).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a hand-off declared / deleted / its clear reserved | 0.25 / 0.08 / 0.10 ms | 0.35 / 0.16 / 0.20 ms |
| an agent parks / is stopped / is parked | 0.14 / 0.12 / 0.08 ms | 0.27 / 0.25 / 0.18 ms |
| it parks with 100 / 1000 entries of 400 characters in the cmd journal | 0.25 / 1.5 ms | 0.55 / 3.9 ms |
| a done pop's intent taken / looked at / ended | 0.11 / 0.08 / 0.08 ms | 0.14 / 0.08 / 0.16 ms |
| an auto-pop begun / declined / ended | 0.14 / 0.11 / 0.11 ms | 0.28 / 0.20 / 0.24 ms |
| a self-repair begun / ended / its loop marked / reset | 0.10 / 0.10 / 0.08 / 0.07 ms | 0.20 / 0.21 / 0.10 / 0.15 ms |
| a swap begun / renewed / ended | 0.09 / 0.08 / 0.10 ms | 0.13 / 0.14 / 0.14 ms |
| a gate opened / closed | 0.08 / 0.10 ms | 0.10 / 0.15 ms |

The files' code went from 3339 lines to 3190 (in characters, 7 % less): every rule that takes a role's intent does it with
`takeIntent`, those that hold one end it with `ownIntent` or `ownSwap`, and what an agent still holds is judged once (`heldFor`), for the
intent to park and for the stop. `autopop.go`, `autoretire.go`, `gates.go`, `handoff.go`, `park.go`, `selfrepair.go`, `swap.go` and
`swaplog.go` no longer import go-redis. **A bug goes with the script of the auto-pop:** it declared the person's hold, which the dispatcher
may only read, so with `broker.acl` on every start was `NOPERM`; the guard is `.Reading()` now, and each rule is tested as each role that
calls it. Parking reads the cmd journal whole, as the script did, but over the socket: it is the one rule
here that costs milliseconds, and an agent parks a few times a day. No rule needed a ninth operation or another layout in Redis; the
interface got what §3 says. Differences: a hand-off's `at` is the broker's time, the millisecond of its status entry's id; the members
of a record are in the order of their names; the requests that hold an agent are told in the order of their names; a process is compared by its exact numbers, where a script's
took two neighbours past 2^53 for one in some of them; all of a reader's
unacknowledged entries are counted, where the script stopped at 1000; an auto-pop that fails with a corrupt failure count is an error that
writes nothing, where the script had written half; a challenge's sides whose name no agent can have are not looked up as swapped; many
callers at once can end in "too many concurrent changes".

**11. Board and requests**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `boardMutation` | `board.go:111` | get, apply | the entry as read | Put |  |
| `publishRequest` | `requests.go:292` | get, apply | Absent swap, FieldAbsent task, Unchanged board when it scans | Append, Put with Ref |  |
| `requestTransition` | `requests.go:659` | get, apply | the entry as read; first accept: EntryPresent body, NotAfter(expires_at-1) when it has a deadline, Unchanged board when a limit, a cap or its paths are judged; any accept: the registration as read; accept naming a branch, and branch: Unchanged board | Put, Append cmd | a resume and branch check neither body nor deadline. The longest: 200 lines, 6 verbs; one Go function per verb. After #1322, see below |
| `requestPriority` | `priority.go:117` | get, apply | the entry as read | Put |  |
| `requestParallel` | `steps.go:122` | get, apply | the entry as read | Put |  |
| `requestAbandon` | `steps.go:174` | get, apply | the entry as read | Put |  |
| `reopenScript` | `reopen.go:19` | get, apply | the entry as read, EntryPresent body | Put | after #1322, see below |
| `recordDelivered` | `delivered.go:66` | get, apply | the entries as read | Put |  |
| `requestMergedScript` | `requestmerged.go:34` | get, apply | lease, the entry as read | Put, Append swaps, audit |  |
| `requestDoneMergedScript` | `requestmerged.go:111` | get, apply | lease, the entry as read | Put, Append swaps |  |
| `requestMergedDeliveryScript` | `orphans.go:67` | get, apply | lease, the entry and the owner as read | Put, Append swaps, audit |  |
| `requestOrphanedScript` | `orphans.go:118` | get, apply | lease, the entry and the owner as read | Put, Append swaps |  |

**Converted (family 11 only).** Board entries of 1.5 KB, the old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| send, accept with no limit, block, done | 0.07 to 0.08 ms | 0.17 to 0.24 ms |
| accept under a limit, board of 100 / 300 / 1000 | 1.3 / 3.0 / 8.4 ms | 3.7 / 7.5 / 20.1 ms |
| the command `request accept`, limit 2, board of 100 / 300 | 23.2 / 30.3 ms | 23.7 / 31.1 ms |

Accepts under a limit all at once, board of 300: 8 callers, 20 retries, the slowest 111 ms; 30 callers, 263 retries,
the slowest 1.0 s; none gave up. The board's own code went from 2729 lines to 3029 (Lua put several statements on a
line: in characters, 1 % more), the interface and its adapter gained 119. No rule needed a ninth operation or another
stored layout.

A first accept, a reopening and a done without an accept ask whether the request's body is there. Read at
`1dc700fe`, that is the cmd journal alone. A done without an accept needs no guard on it: a trimmed body does not
come back, and a deadline stays passed. Once #1322 is merged, a body the journal lost may be in the history
archive, which is no broker record: the caller reads it between Get and Apply, for the request's id, and an
archive that cannot be read is an error to retry. The guard is then `EntryPresent` when the journal had the body;
when the archive had it, the entry as read alone, which holds the id, so a task sent again meanwhile is refused.

**12. Relay of the reviewers' outboxes**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `relayApply` | `relay.go:561` | get, apply | see §6 | see §6 | hard; its plan was already data |
| `pruneOutbox` | `relay.go:665` | get, apply | lease, FieldPresent on each removed answer | RemoveEntry and Remove per entry | the thousand oldest at most, as the script |
| `fillInbox` | `inbox.go:116` | get, apply | lease, Unchanged inbox | Append per entry |  |

**Converted (family 12).** The old plans and scripts beside the Go rules, a whole entry relayed, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a verdict / an inconclusive one / a gate closed | 0.40 / 0.40 / 0.21 ms | 0.62 / 0.50 / 0.23 ms |
| a report / the same to two agents | 0.13 / 0.16 ms | 0.16 / 0.25 ms |
| a reply, cmd journal of 5 / 1000 entries | 0.23 / 2.3 ms | 0.22 / 3.0 ms |
| a status / a turn / a session proved / a hand-off | 0.30 / 0.24 / 0.22 / 0.32 ms | 0.30 / 0.22 / 0.23 / 0.29 ms |
| a check-back / background / tasks / helpers / usage / resume | 0.24 / 0.16 / 0.23 / 0.14 / 0.13 / 0.26 ms | 0.21 / 0.16 / 0.24 / 0.15 / 0.14 / 0.22 ms |
| a delivery attempt / its output written | 0.31 / 0.29 ms | 0.24 / 0.21 ms |
| an entry refused | 0.15 ms | 0.18 ms |
| an outbox of 10 / 100 / 1000 pruned | 0.09 / 0.48 / 3.7 ms | 0.31 / 1.6 / 13.3 ms |
| the same with nothing old enough | 0.06 / 0.05 / 0.06 ms | 0.10 / 0.12 / 0.44 ms |
| an inbox filled from 5 / 200 cmds, nothing new | 0.19 / 0.61 / 0.10 ms | 0.32 / 1.4 / 0.12 ms |

The files' code went from 2158 lines to 1932 (in characters, 11 % less): the plan holds the interface's own guards and writes, where it had a small
language of its own, and the relay shares four rules with the direct commands (`nextCheckback`, `backgroundWrites`, `nextBgTasks`,
`stamped`) it had copies of. `relay.go`, `relayown.go`, `relaystatus.go`, `relaydelivery.go`, `inbox.go` and `outboxsend.go` no longer import
go-redis, and `auditLua` is gone with its last script. No rule needed a ninth operation or another layout; the interface got what §3 says.
Differences: a record of another type is told and nothing is written, where the script had written what came before it; the times
in a background work, tasks, helpers, a check-back, a resume and a delivery are the write's, not the read's before it; a field that holds an
empty text, which no build writes, is a field, where the old plan took it for none and its script then refused the entry; a long refusal is
cut in the audit between two characters; the inbox fill looks at its lease before all else; a board entry that is `null` is
refused as no JSON; the members of a record are in the order of their names; many callers at once can end in "too many concurrent changes",
the entry then left for the next pass. **Not changed, seen on the way:** a hand-off that names a report id past 64 bits, which passes
`streamIDPattern`, is an error at each pass, and holds the entries of that outbox behind it.

**13. Delivery, forgetting, draining**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `renewReceiver` | `delivery.go:25` | apply | lease | Expire |  |
| `releaseReceiver` | `delivery.go:28` | apply | lease | Drop |  |
| `claimRetained` | `delivery.go:521` | take | lease | - | with the `XPENDING` before it and the `XREADGROUP` beside it |
| `deliveryRecord` | `delivery.go:475` | get, apply | lease, the entry as read or absent | Put, Settle | `attempt` settles nothing |
| `fencedGroup` | `dispatchkeys.go:340` | get, apply | lease | OpenReader | its start is the broker's time less a length |
| `drainGoneQueue` | `draingone.go:84` | get, apply | see §6 | see §6 | hard |
| `forgetIfClear` | `forgetclear.go:86` | get, apply | see §6 | see §6 | hard |

**Converted (family 13).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| a pending request delivered: taken, its attempt, its output written | 0.22 ms | 0.36 ms |
| two entries delivered | 0.32 ms | 0.39 ms |
| nothing to deliver / no operation for the conductor | 0.08 / 0.12 ms | 0.11 / 0.14 ms |
| a reader there already / made by the dispatcher | 0.08 / 0.05 ms | 0.06 / 0.13 ms |
| an agent forgotten by name | 0.11 ms | 0.27 ms |
| a retired pop forgotten, cmd journal of 5 / 1000 / 5000 entries | 0.09 / 0.13 / 0.37 ms | 0.30 / 2.8 / 12.8 ms |
| a gone queue drained, cmd journal of 5 / 1000 / 5000 entries | 0.14 / 3.0 / 10.7 ms | 0.61 / 3.6 / 12.1 ms |

A forget reads the whole cmd journal, where the script read what follows the reader: it runs once for a pop that ends.

The files' code went from 2913 lines to 2959 (Lua put several statements on a line: in characters, 2 % less). The two hard rules are now
small functions that each name one kind of tie (`ownTies`, `owed`, `entries`, `requests`, `heldElsewhere`), where they were scripts of 90 and
190 lines, and the marks on a tracked request have one function for the direct way and the relayed one (`delivered`). `delivery.go`,
`draingone.go`, `forget.go`, `forgetclear.go` and `conductorkeys.go` no longer import go-redis. The two old rules that ran outside a script,
`ForgetAgent` (a `MULTI`, then the group) and the reading of the conductor's operations, are of this family too: a forget is one change guarded on
all it read, so it says whether it removed something, and
the conductor takes its operations one by one under its lease, 32 at most between two ticks. No rule needed a ninth operation or another layout.
Differences: a record of another type is told and nothing is written (a gate or missions that a drain cannot read stay ties, as is now one whose name is
no valid `Key`, which the old script read); a forget of an
agent on a project with no cmd journal is no error; the drain's bound on `SCAN` rounds is gone, the listing being the broker's; ties found in
the board, the gates and the missions are told in the order of their names; a board state or a mission state that is not a text is told
as Go writes it (`<nil>`); a board entry that is a JSON array is unreadable, so a tie for a drain; a number of a board entry past 53 bits is
kept as written, where cjson rounded it; a new entry on the cmd journal, or a change on the board, makes a forget and a drain decide again, and
64 in a row end in "too many concurrent changes", nothing done; a subscriber whose lease went is told so in Go's words. A conductor that
lost its lease is handed no pending operation again, and one whose body was trimmed is acknowledged, not left pending.

**14. Dispatch lease, wakes, merge queue**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `renewDispatch` | `dispatchkeys.go:97` | apply | lease | Expire |  |
| `releaseDispatch` | `dispatchkeys.go:101` | apply | lease | Drop |  |
| `reserveWake` | `dispatchkeys.go:107` | get, apply | lease with time left, Absent pause, Unchanged wake | Drop, Put per field |  |
| `putWake` | `dispatchkeys.go:119` | apply | lease | Drop, Put per field |  |
| `deleteWake` | `dispatchkeys.go:125` | apply | lease | Drop |  |
| `fencedAdd` | `dispatchkeys.go:131` | apply | lease | Append |  |
| `mergeQueuePut` | `mergequeue.go:330` | get, apply | lease, Unchanged dropped heads | Put per field, Expire, Remove |  |

**Converted (family 14).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| the lease taken / renewed / read | 0.04 / 0.04 / 0.03 ms | 0.07 / 0.06 / 0.04 ms |
| a wake reserved / refused, inside its window | 0.07 / 0.07 ms | 0.22 / 0.05 ms |
| a wake record put / deleted | 0.06 / 0.04 ms | 0.15 / 0.07 ms |
| a cmd entry of the dispatcher | 0.06 ms | 0.09 ms |
| a merge queue pass, 20 rows, 20 dropped heads | 0.17 ms | 0.40 ms |

The files' code went from 1853 lines to 1796. The two leases have the same four functions (`acquire`, `renew`, `release`, `value`), and
a subscriber's lease is taken by the same `acquire`. An entry with no condition but the lease is `fencedAppend`. `dispatchkeys.go` and
`mergequeue.go` no longer import go-redis; `events.go` still does, for its last entries and for what Redis says of itself. No rule needed
a ninth operation, a new guard or another layout.
In `reserveWake`, when the lease has too little time left the
guard fails, and the next read says whether it was lost (`ErrNotHolder`) or short, which reserves nothing, as in the script. A pass guards all the
dropped heads: with a guard per field, a corrupt one put there meanwhile would wait for the next pass.
Differences: a record of another type that a rule reads or adds to is told and nothing is written (`PutWake` and `DeleteWake` read no
wake: they replace or drop whatever is there, as the scripts did); whether a lease is held is read with `GET`, so a lease that is no
text is an error, where `EXISTS` said yes; a lease renewed for less than 1 ms, or taken for more than 0 and less than 1 ms, is an error and changes
nothing, where the renewal said yes and ended the lease, and the taking rounded it up to 1 ms (taken for 0 it has no end, as before);
a wake reserved with `minPTTL` 0 on a lease in its last millisecond is refused, where the script reserved it (no caller asks for any of these); an `at` that Lua read as a number but is no whole one (`1e3`) is no time; a rule raced by
others 64 times in a row ends in "too many concurrent changes", nothing done.

**15. The project itself**

| Script | Where | Operations | Guards | Writes | Note |
|---|---|---|---|---|---|
| `claimProjectID` | `projectid.go:63` | get, apply | lease, Absent | Set |  |
| `heldStreams` | `projectid.go:155` | get | - | - | Get of the lease, the id, the restored mark, and each journal's Tail and Span |
| `projectQuiet` | `deletequiet.go:83` | get | - | - |  |
| `deleteIfQuiet` | `deletequiet.go:90` | list, get, apply | Absent x2, Unchanged services | Drop per key | no NamesAre: the caller lists again after it (§3) |
| `restoreProject` | `backuprestore.go:34` | none | - | - | does not fit, see §6 |

**Converted (family 15).** The old scripts beside the Go rules, p50 **[measured]**:

| Rule | Old script | Go rule |
|---|---|---|
| the project's id read / read under the lease | 0.05 / 0.05 ms | 0.05 / 0.06 ms |
| the id claimed | 0.06 ms | 0.14 ms |
| 100 entries for the archive, under the lease | 0.22 ms | 0.32 ms |
| what 4 streams of 1000 entries hold | 12.4 ms | 11.4 ms |
| is the project quiet | 0.07 ms | 0.07 ms |
| a project of 200 keys deleted | 0.45 ms | 1.5 ms |

The files' code went from 682 lines to 659, and `archive.go` and `projectid.go` no longer import go-redis. No rule needed a ninth operation,
nor a new read, guard or write: `Tail` and `Span` say what `heldStreams` asks. It now brings the entries' bodies too, which the script
kept back; it runs once per project, when its archive is made. `HeldStreamAfter`, a `MULTI` before, reads the entries, then the lease and the id:
the id found after the read was the project's during it, since a name deleted and given again never has it back.
`deleteIfQuiet` lists the keys again at each try. `restoreProject` stays as §6 says, with the backup's `DUMP`.
Differences: a record of another type that a rule reads is told and nothing is written, where the delete took any type of `services`,
`project-id` or `project-copy` and called a lease of any type held; a key whose name the interface does not take (a space in it: no agentbus writes one)
refuses the whole delete and is named; a refusal of the broker's rights says that nothing was deleted, no longer that the outcome is unknown; with two services running, the refusal
names the first by name; a key gone between the list and the delete is counted; `HeldStreams` tells an id of another form as `HeldStreamAfter`
did, not as another project's; a delete raced by others 64 times in a row ends in "too many concurrent changes", nothing deleted.

**After the families: the plain commands.** Every script of `bus/` but `restoreProject` is converted. Some plain commands of §8 were not, and come
before step 4. They need no design, and go in two parts.

**Converted: the agents' snapshots and resumes, the pilot, the armed leases, the gates, the model records.** The plain commands beside the Go
rules, p50 **[measured]**:

| Rule | Before | Go rule |
|---|---|---|
| a snapshot changed / a resume recorded (`WATCH` before) | 0.16 / 0.19 ms | 0.14 / 0.14 ms |
| a resume, the model records, the pilot read | 0.04 ms | 0.05 ms |
| the pilot set | 0.04 ms | 0.07 ms |
| who is armed, 12 leases among 60 keys | 0.54 ms | 0.33 ms |
| a gate closed | 0.04 ms | 0.13 ms |
| an agent's gates / 11 agents read | 0.04 / 0.06 ms | 0.05 / 0.07 ms |

The files' code went from 1470 lines to 1421, and `ident.go` and `resume.go` no longer import go-redis. The two `WATCH` watched the whole of
`{p}:agents`; the change is now guarded on the agent's own field, so another agent's status no longer makes it start again. A gate is
closed by `removeField`, which reads it first.
Differences: a change raced by others gives up after 64 tries, not 50, with "too many concurrent changes"; a pilot lease set for less than 0
or for less than 1 ms is an error, where the first had no end and the second lasted 1 ms; an agent whose name the interface does not take has no
gates to read, and is told so; a key under `armed:` or `receiver:` with such a name is left out; a user to whom the broker
refuses its clock can no longer read who the agents are, since every read asks for the time (no role of `broker.acl` is such a user).

**Converted: the streams.** Their adds (status, report, notice, command, verdict), reads (the last entries, the ledger, a thread, one entry, the
live tail, the events, what an agent owes, the readers' lag, a task's friction) and `--reset`. p50 **[measured]**, on streams of 1000 entries:

| Rule | Before | Go rule |
|---|---|---|
| a notice added / a report, voiding the hand-off | 0.05 / 0.05 ms | 0.09 / 0.09 ms |
| the last 1000 of four streams / the last 25 of one | 21.9 / 0.10 ms | 21.4 / 0.10 ms |
| the whole ledger / a thread searched | 2.8 / 2.7 ms | 3.5 / 3.5 ms |
| the ledger, nothing new | 0.04 ms | 0.04 ms |
| one entry | 0.05 ms | 0.06 ms |
| what an agent owes, 5 entries pending | 0.36 ms | 0.27 ms |
| the readers' lag / with what each has pending, 4 readers | 0.05 / 0.22 ms | 0.06 / 0.16 ms |
| a task's friction, three whole streams | 6.7 ms | 8.4 ms |
| the last 50 events | 0.17 ms | 0.20 ms |
| whether the project has a record | 0.05 ms | 0.11 ms |
| a stream emptied | 0.04 ms | 0.07 ms |

The code of the files changed in `bus/` went from 4370 lines to 4258. `friction.go`, `obligation.go` and `events.go` no longer import go-redis. What an agent owes is now
judged on its reader and the stream's ends of one instant, where they were read one after the other.
Differences: asked for no entry, a read gives none, where it gave the driver's "redis: nil"; a live tail from "now" starts after the last
entry there is as it starts, where a new "now" was taken at each second with nothing new, so one written between two of them could be missed; entries
of one id in several streams come in the order the streams were asked, where they came in any.

`Arm` and `Disarm`, the presence lease of an older agentbus, are gone: nothing called them. `ArmedAgents` still reads such a lease.

**What `bus/` still sends Redis itself** is not a rule on a project's records: the connection and the list of projects, which go together (below); the
backup and `restoreProject`; and what is about Redis and not a project (`INFO`, `CONFIG`, its ACL user, the memory of its keys). `testdata/redis-imports.txt`
has the files.

**The connection (step 4).** `Connect` gives a `bus.Conn` and `Open` takes one; so do the functions on several projects or on a
whole one (`Projects`, `ProjectNames`, `ProjectKeys`, `DeleteProject`, `DumpProject`, `RestoreProject`, `ProjectMemory`...). `*redis.Client` is
in two exported signatures of `bus/`, no more: `Conn.Redis()`, for the snapshot of the broker (`BGSAVE`), and `OnRedis`, for setup, which logs in as
several users to manage them, and for the tests. `TestWhoHoldsTheRedisClient` has the list of who calls them. `Conn` also carries
what two package-wide maps kept beside each client: the password the broker was given with, and the address it reached. No command sent
to Redis changes, so neither do the times. Outside `bus/` and `broker/`, eight files still import go-redis, the test helpers included.
