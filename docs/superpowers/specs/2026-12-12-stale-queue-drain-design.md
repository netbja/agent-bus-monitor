# A gone agent's queue: drained when nothing ties it, never a stale alarm

Status: draft for review (coder2, 2026-12-12). Task `stale-queue-drain`, master's directive
1797113867473-0, from the person's typed message 1797113858833-0 ("des messages bloqués doivent
automatiquement être drain si plus rien ne les relie à quelque chose"). Base: `origin/dev`
908ae0bb.

Claims are marked: [code] read at the cited line, [history] read with `agentbus history` or
`agentbus swaps` on this host, [inferred] reasoned and not shown.

## 1. What happened to security on 2026-12-12

1. 10:11: master pops security and sends it a review directive (1797066677494-0) [history].
2. 10:21 and 10:55: the dispatcher escalates to master three times: "security: agent unknown,
   escalating; … 3 waiting, oldest 1797066677494-0" [history]. "agent unknown" is rule 8: the
   pane's state read `unknown`, so security was never woken (`stateWord`, `dispatch/decide.go`)
   [code].
3. 13:01-13:02: security answers both reviews (verdicts, reports) [history].
4. 13:17: the dispatcher ends the pop: `retire … forgot` [history, `agentbus swaps`]. Forgot means
   `forgetIfClear` found no pending entry, no unread waking entry, no open ask, no owned open task
   and no gate (`bus/forgetclear.go`, the script's `held` list) [code]. So **security's queue was
   empty at 13:17**.
5. 23:08: the person asks whether the security request is still current; master answers that these
   are old messages [history].

**The cause [inferred, step 0 proves it]:** busmon's Now shows an agent's newest escalation unless
"the agent spoke since". Its test is `a != nil && !at.After(a.stateAt)`
(`cmd/busmon/now_model.go`, `addEscalations`) [code]. The forget deletes security's registration
(`HDEL {p}:agents`, `forgetIfClear`) [code], so `a` is nil, and the 10:55 escalation came back as
"dispatch failing: security: agent unknown … 3 waiting". The "3 waiting" is the escalation's own
twelve-hour-old text, not the queue.

So the person's case needs **§2**, and the drain of **§3** covers the other way a gone agent
leaves a queue: one that holds unread entries.

## 2. An escalation ends at a fact the dispatcher writes

The rule from today's retro: a safety rule that proves a negative from outside its owner moves to a
fact the owner writes at a clean boundary. The dispatcher owns escalations, so it also writes
their end.

- **A new cmd type, `resolved`** (wake=no, from `dispatch`, to the escalation target, `ref` = the
  escalation's id, `agent` = the agent). `FencedCmdOnce` writes `ref` empty and no `agent` field
  (`bus/once.go:73`, `"ref", ""`), so step 1 adds `FencedResolvedOnce` (the old callers unchanged).
  The `subscribe` JSON is versioned and additive: a reader that does not know a type ignores it
  (AGENT-BUS-GUIDE §3). No swap of the target holds it: nothing in it is for a swap to replay.
- **The escalation's id is kept in the wake record** (`esc_id`, set from the id `FencedEscalation`
  returns). An escalation only notified (the target cannot act, v0.15 §14) wrote no cmd, so it has
  no id and nothing to resolve.
- The dispatcher sends it, once per escalation (`FencedResolvedOnce`, mark `resolved:<agent>` in
  `{p}:quota` whose value is the escalation's id), **whenever one of its writes drops an escalation
  that has ended** (master's ruling on step 1, 2026-12-13, which widened the first list of three):
  - rule 1's clear (no obligation left, or only stale entries);
  - a reset caused by the agent's own progress or by an identity change (another process), and the
    re-arm once a pane cause has ended: `Decide` reports these as `EscEnded`;
  - the dispatcher's own forget (its pop end): the fenced `forgetIfClear` reads the `esc_id` of the
    wake record it deletes (KEYS[8]) and writes that `resolved` to the escalation target **in the
    same script** (with the same mark), so nothing is left for a later pass, whose snapshot is gone,
    and a ledger write that fails after the forget loses nothing (reviewer-codex, step 1 r1);
  - §3's drain (step 2).
  **A reset caused only by a new message is no end** (the agent did nothing): nothing is sent, and
  the record carries `esc_id` so that a later end sends it. If a new escalation replaces a carried
  id, the carried one is resolved first, even when the new one is only notified (the target cannot
  act: no cmd, so the record then keeps no id).
  The send comes before the write that drops `esc_id`, so a failed send keeps the id for the next
  pass; the forget writes both in one script.
- **Not covered:** master's own `retire --forget` (and `forget`) deletes the wake record and sends
  nothing: only the dispatcher writes `resolved` (§4). Such an escalation stays shown in busmon, as
  today; a test shows it (`TestManualRetireForgetSendsNoResolved`).
- **busmon** hides an escalation when a later `resolved` names it (`ref`), or when the agent spoke
  since (today's test, kept). An escalation for an agent with no snapshot and no `resolved` still
  shows: a pane gone with a queue is a real alarm. A `resolved` whose `ref` names no escalation
  busmon holds (trimmed, or never one) is ignored.

## 3. The drain

### 3.1 When an agent counts as gone

**Only where `Decide` escalates today** (the oldest waking entry older than `T`, rules 6 and 7),
and only for these two readings, both in the pass's own facts:
- **(a) registered, no terminal:** `Decide` reaches rule 7 "pane gone". The holder confirms that
  the snapshot's terminal is absent (`Inspection.Gone`, never `Err`: an inspection error proves
  nothing) and the recorded pid has ended or has another start (`ProcGone`). Today's way here: a
  forget held because entries arrived between the end's judgement and its forget (`popEnd`,
  "its registration is kept").
- **(b) not registered and not retired:** rule 6 "no snapshot" with `Retired` false. This is also
  a role between its pop and its first status (security, S1). A plain `pop` writes no swap intent
  (`runPop`, `cmd/agentbus/pop.go:34`, only starts the terminal), so tie 8 does not cover it. Ties
  10 and 11 do: a live terminal named for the role, and any message to it younger than `T`.

A retired-and-forgotten role (rule 6 with `Retired`) is **not** drained. It never escalates
(ActNone), and its kept group is what a later pop of that role reads on from (retire-forget-roster).
Draining it would change that decision; nothing in the person's case needs it.

### 3.2 What ties an entry (any tie keeps the whole queue, and it escalates as today)

The entries judged are those addressed to the agent (`target` = the agent) in its group's pending
list and after its cursor, up to the high id. An `@all` entry is not judged (it ties nothing but a
person's, tie 1, which `human = yes` already marks). **Every tie but 10 is read in the fenced script itself** (§3.3).
A script runs atomically, so no tie can appear between the read and the write, and a tie held in
keys that the caller cannot name in advance is found by scanning inside the script (reviewer-codex,
round 1):

1. an entry with `human = yes` (the person's, whatever its age);
2. an open ask of the agent (`HEXISTS {p}:asks open:<agent>`);
3. a board task the agent owns that is not `done` (`BoardOwes`, as `forgetIfClear`);
4. an open request whose `target` or `from` is the agent, or whose `thread` or `id` is an entry's
   id or `ref` (board JSON, `request` field);
5. a gate on the agent (`HLEN {p}:gate:<agent> > 0`) or by it: the script runs
   `SCAN 0 MATCH {p}:gate:*` to the end, and any field of those hashes whose challenger (the part
   before `|`, `GateMeta`, `bus/gates.go`) is the agent is a tie;
6. a mission that names the agent, as `mission.HeldBy` judges it (`mission/heldby.go`): the script
   runs `SCAN 0 MATCH {p}:missions:*` to the end; any field whose JSON has `state` in requested,
   accepted, delivered or checking and `current.agent` equal to the agent is a tie, and so is a
   field that does not decode. The same rule as `HeldBy`, in Lua; a test holds the two equal on the
   same records;
7. an entry newer than the high id the pass judged (a message landed meanwhile: judged next pass);
8. a swap or retire intent for the role (`GET {p}:swap:<role>`, `SwapKey`): a pop, swap or retire
   in progress (security, S1);
9. an entry whose body is gone (a pending id with no fields: its target and sender are unknown,
   `bus/delivery.go`'s "missing"): it cannot be judged untied;
10. **case (b) only:** a live holder terminal of the project named for the role (`termhost.Host.List`
    for the project, `Term.Name`, as `HostRuntime` reads it, `dispatch/hostruntime.go:106`; read by
    the caller just before the script; a failed read is a tie). It is the one tie not in
    Redis, and tie 11 closes its window;
11. a waking entry addressed to the agent younger than `T`, by Redis `TIME` in the script: someone
    still expects an answer soon. A pop started after tie 10's read is followed by its directive,
    which is fresh, so the queue is kept. With §3.1's rule (the oldest entry older than `T`), the
    drain acts only when every waking entry is older than `T`.

Ties 2, 3 and 5 (on it) are `forgetIfClear`'s list.

**The scans:** `SCAN` is `@keyspace @read @slow`, not `@dangerous`, so the dispatcher's ACL user may
run it (`ACLRules`, `+@all -@dangerous`, `%R~*`). `KEYS` would be refused (it is `@dangerous`) and is
not used. The project is `ValidName`-checked before the glob is built (CLAUDE.md). The script reads
keys it does not declare, which standalone Redis allows and Redis Cluster does not: this bus runs a
single broker. The script's writes replicate as effects (the Redis 7 default), which is what lets
it call `SCAN` and `TIME`. Step 2 proved the scans on a disposable broker under the dispatcher's ACL
user (`TestDrainGoneQueueUnderDispatcherACL`, built). Each scan is bounded (`COUNT 100`, at most
1000 rounds), as are the entries judged (500) and the stream span read (5000): a bound reached is a
tie. The keys scanned are counted and logged with the outcome.

As built, the mission rule reads every `{p}:missions:*` hash, also one whose change record is gone,
which `HeldBy` (through `ChangeNames`) would not read: stricter, a tie.

### 3.2a The guarantee, and its window (master's decision, 2026-12-12)

The drain promises **no tie was visible at the reading**, not that no tie exists afterwards. Ties
1-9 and 11 are read inside the script, so their reading is the write itself. Tie 10 (a live
terminal) is read by the caller just before. A tie that appears after its reading (a mission, a
gate, a request or a terminal created a moment later) does not undo the drain. That is
acceptable because the drain is harmless:
- it only acknowledges: every entry stays in `{p}:cmd` until the stream's normal trim;
- its notice names the target and every acknowledged id;
- **re-reading them:** `agentbus history --thread <id>` (or `agentbus thread <id>`) shows each
  entry. To have them delivered again, the group must first be moved back by hand
  (`XGROUP SETID {p}:cmd <agent> <id before the first>`). `subscribe --since` alone cannot do it:
  it sets a floor, and never moves the group's last-delivered-id back (reviewer-codex, r5);
- a new mission, gate, request or directive for that agent after the drain writes its own new
  entry addressed to it, which is a fresh obligation: it wakes the agent, or escalates as today
  when the agent is still gone. Nothing new is ever acknowledged by an old drain (high id, tie 7).

### 3.3 The write

One script, `drainGoneQueue`, on the dispatch lease (KEYS: lease, cmd, asks, board, the agent's
gate, wake, its swap intent; the gate and mission keys are found by its own scans; ARGV: token, agent, high id,
the pid and start judged gone, or `-` for case (b)). It:

- refuses unless the lease is the caller's (`not the dispatch lease holder`);
- re-reads the registration: it must still be absent (b), or still the same pid and start (a);
- re-checks every tie of §3.2 and returns the first one found, writing nothing;
- `XACK`s **every** entry of the group's pending list up to the high id, whatever its target: the
  group is the agent's own on `{p}:cmd` (`XREADGROUP Group: agent`, `bus/delivery.go`), so its
  pending list holds every entry delivered to it, and `forgetIfClear` counts any `pending > 0` as
  held. Ties are judged only on the entries addressed to the agent (above), plus tie 9 on any;
- moves the group's cursor to the high id (`XGROUP SETID`) **only forward**: to the larger of the
  high id and the group's `last-delivered-id` (`XINFO GROUPS`), never back, since setting it back
  re-delivers entries. It moves at all only when no entry above the high id is addressed to the
  agent;
- **deletes no entry**: the stream keeps them all until its normal trim, so `history`,
  `thread` still show them, and moving the group back re-delivers them (§3.2a);
- writes the wake record cleared (`escalated` empty, `at` kept, as rule 1's Clear);
- returns the acked ids.

In the same script (as built in step 2, the way the fenced forget writes its `resolved`,
reviewer-codex step 1 r1): one wake=no directive to the escalation target (as `popEnd`'s ended
notice), "drained N message(s) for <agent>, gone (pane gone | not registered), nothing tied:
<ids>", shown in Activity, and `resolved` for the wake record's escalation (§2, once, with the
`resolved:<agent>` mark). The ids are in the text, so nothing is silent, and since the notice is
written with the acknowledgement there is no window where the drain happened and its notice did
not: nothing to retry. (The first draft wrote them after the script, with a retry mark.)

### 3.4 Failure is "tied"

Each read the drain adds, and what its failure yields:
- board, asks, gate, cmd or registration unreadable → the script errors → nothing written, the
  escalation as today;
- a scan or a mission field that cannot be read or decoded → a tie (the script returns it);
- the holder's terminal list unreadable (tie 10) → a tie;
- a pending id whose body is gone → a tie (tie 9);
- the holder's inspection errors (`in.Err`) → not gone (rule 7 "inspection error" escalates as
  today);
- `ProcStart` unreadable → not gone;
- the board holds a record that does not parse → `forgetIfClear`'s rule: an unreadable entry is
  skipped there. **The drain treats it as a tie** (stricter), and the shared helper takes a
  flag for it.

## 4. Who writes what the judgement reads (security)

broker.acl off (the default here): every client writes every key, so the list below is what the
ACL users can do when it is on (`bus/acl.go`, `ACLRules`) [code].

| Read | Writers with ACL on | A forged or removed value yields |
|---|---|---|
| `{p}:cmd` entries, `human = yes` | agent, master, dispatcher, concierge (own project); busmon | forged human=yes: a tie, the queue kept (safe) |
| `{p}:asks` `open:<agent>` | agent, master, dispatcher, concierge, busmon | removed: one tie fewer |
| `{p}:board` (requests, tasks) | agent, master, dispatcher, concierge, busmon (fenced scripts or HSETs of raw JSON) | a request closed: one tie fewer |
| `{p}:gate:*` | agent, master, dispatcher, concierge, busmon | a gate closed: one tie fewer |
| `{p}:missions:*`, `{p}:change:*` | agent, master, dispatcher, concierge, busmon | a mission ended: one tie fewer |
| `{p}:agents` (registration) | through `putSnapshot`: any agent's status; the dispatcher's fenced writes | a snapshot removed: case (b) instead of (a), same drain |
| `{p}:swap:<role>` (intent) | agent (its own swap or retire), master, dispatcher, busmon | forged: a tie (safe); removed: one tie fewer |
| `resolved` cmds (§2) | the generic writers refuse the type (`Bus.Cmd`, `agentbus cmd`, `FencedCmd*`): only `FencedResolvedOnce` and the fenced forget; a raw `XADD` by any user with the right to `{p}:cmd` (agent, master, dispatcher, concierge, busmon) | a raw `type=resolved from=dispatch ref=<esc>`: busmon hides that escalation (the known limit below) |
| the drain's notice | as `resolved` | forged: a false "drained" line in Activity, nothing acked |
| holder inspection, `ProcStart`, terminal list (tie 10) | the holder and the OS, not the broker | not forgeable through the broker; a terminal started after its reading: §3.2a's window |

**The window, for every row:** a value written after its reading is not seen by that drain
(§3.2a). Its cost is one acknowledgement, named in the notice and undoable; the new value's own
entry wakes or escalates as today.

**A forged `resolved` hides an alarm** (security, S2). This is parity with today: any agent user can
already hide an escalation by writing a status for the agent (`addEscalations`' "spoke since"), or
by acking its queue. A step can bind `resolved` to its writer only when the dispatcher writes it
under its own ACL user, which no agent user has (`aclDispatcherOnly`, `bus/acl.go:62`). Busmon
could then trust only `resolved` entries that the dispatcher wrote. That needs a key the agent users
cannot write, and the cmd stream is not one. Left as a known limit, stated here, not built in this
task. Step 1 narrows it (reviewer-codex, r2): `resolved` is not a type the generic writers accept
(`validCmdTypes`), so `agentbus cmd` and `Bus.Cmd` refuse it, and busmon counts only a `resolved`
whose `from` is `dispatch`. That field is the writer's word, not a proof: a raw `XADD` still forges
it, as it forges any status today.

**What the drain adds to an agent's power: nothing.** Any agent user already writes `{p}:cmd`
(`ACLAgent` gets `+@all -@dangerous` and every kind not master-, dispatcher-, person- or
reviewer-only, `bus/acl.go:96`; `cmd` is none of these) and can `XACK` another agent's group or arm a plain `subscribe` under its name (the reason woken agents
must use `--drain`). Removing a tie needs the same rights. The drain only acknowledges; it deletes
no entry; it names every id it acknowledged in a notice, so a wrong drain is visible and undoable
(`XGROUP SETID` back, by hand). It never writes the board, and never from a struct.

**Replay and freshness:** the script re-reads every tie at the moment of the write, under the
lease, and acts only up to the high id the pass judged. An old pass cannot drain an entry it never
saw, and a lost lease writes nothing.

## 5. Build steps (each one PR, `go test ./...` capped, Redis tests on a disposable broker)

0. **Prove §1's cause first:** a busmon test (Now, through `takeSnapshot` and the view) where an
   agent is escalated, then speaks, then is forgotten (its snapshot gone): the escalation row comes
   back today. If it does not, §2 is rewritten before any code.
   Step 2's tests add, from round 1: a role popped but not yet registered (an intent in
   `{p}:swap:<role>`) is not drained; a queue younger than `T` is not drained; a group whose
   `last-delivered-id` is above the high id keeps it (forward only); a pending entry for another
   target is acked with the rest; a pending id with no body keeps the queue; a gate by the agent
   keeps it; an open mission of the agent keeps it, and the Lua rule and `HeldBy` agree on the same
   records (a mission of another agent, a closed one, an undecodable field); a gate or mission
   written between the pass's read and the script still keeps the queue (written from the test
   before the script runs); the scans run under the dispatcher's ACL user; case (b) with a live
   terminal named for the role keeps the queue, and a failed terminal list keeps it; a queue
   whose oldest entry is older than `T` and newest younger keeps it (tie 11).
1. **§2:** the `resolved` cmd, its senders, busmon's rule. Tests: rule 1 after an escalation
   sends one `resolved`; so do progress, an identity change, a re-arm and the pop end's forget of
   an escalated agent; a new message alone sends none and carries the id, which the next end or a
   new escalation resolves; a notified-only escalation has no id; a manual `retire --forget` sends
   none; busmon hides an escalation with a later `resolved`, and still shows one for a gone pane
   with no `resolved`; the step 0 test passes.
2. **§3:** the shared tie helper (forget's behaviour unchanged: its tests stay green), the drain
   script, the pass hook in rules 6 and 7. One test per tie of §3.2: each one keeps the queue,
   writes nothing and lets the escalation go out. Then: an untied queue for (a) and for (b) is
   acked up to the high id, the entries are still in the stream, the notice names exactly those
   ids, one `resolved` is sent; an entry landing above the high id is not acked; a retired-forgotten
   role is not drained; a lost lease writes nothing; each failure of §3.4 keeps the queue.

## 6. Questions

None for the person: the retired role's kept group stays as retire-forget-roster decided (§3.1),
and nothing tied to a person is ever drained (tie 1). The mission and gate-by ties are
settled as scans inside the script (reviewer-codex, round 1), with `HeldBy`'s rule for a mission.
