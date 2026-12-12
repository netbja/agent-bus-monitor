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
  escalation's id, `agent` = the agent). The `subscribe` JSON is versioned and additive: a reader
  that does not know a type ignores it (AGENT-BUS-GUIDE §3).
- The dispatcher sends it, once per escalation (`FencedCmdOnce`, mark `resolved:<agent>:<esc id>`):
  - when `Decide` clears a record whose `escalated` is `true` (rule 1: no obligation left, or only
    stale entries);
  - when `forgetIfClear` unregisters an agent whose wake record is escalated. The script already
    reads and deletes that record (KEYS[8]); it returns the escalation id it deleted, and
    `popEnd` sends `resolved` after the ledger write;
  - when §3's drain runs.
- **busmon** hides an escalation when a later `resolved` names it (`ref`), or when the agent spoke
  since (today's test, kept). An escalation for an agent with no snapshot and no `resolved` still
  shows: a pane gone with a queue is a real alarm.

## 3. The drain

### 3.1 When an agent counts as gone

Only these two readings, both in the pass's own facts:
- **(a) registered, no terminal:** `Decide` reaches rule 7 "pane gone". The holder confirms that
  the snapshot's terminal is absent (`Inspection.Gone`, never `Err`: an inspection error proves
  nothing) and the recorded pid has ended or has another start (`ProcGone`). Today's way here: a
  forget held because entries arrived between the end's judgement and its forget (`popEnd`,
  "its registration is kept").
- **(b) not registered and not retired:** rule 6 "no snapshot" with `Retired` false.

A retired-and-forgotten role (rule 6 with `Retired`) is **not** drained. It never escalates
(ActNone), and its kept group is what a later pop of that role reads on from (retire-forget-roster).
Draining it would change that decision; nothing in the person's case needs it.

### 3.2 What ties an entry (any tie keeps the whole queue, and it escalates as today)

Read in the fenced script itself (§3.3), so that no tie appears between the read and the write:

1. an entry with `human = yes` (the person's, whatever its age);
2. an open ask of the agent (`HEXISTS {p}:asks open:<agent>`);
3. a board task the agent owns that is not `done` (`BoardOwes`, as `forgetIfClear`);
4. an open request whose `target` or `from` is the agent, or whose `thread` or `id` is an entry's
   id or `ref` (board JSON, `request` field);
5. a gate on the agent (`HLEN {p}:gate:<agent> > 0`) or by it (a `{p}:gate:*` field whose
   challenger, `GateMeta`, is the agent);
6. a mission that names the agent (`mission.HeldBy`). This one is not readable inside Lua (missions
   live in `{p}:change:*` / `{p}:missions:*` JSON across keys), so it is read just before the
   script. The script then takes `held_by_checked_at` and refuses if any `{p}:missions:*` key
   changed since (the missions' `updated` field) [to confirm in step 2: else a mission tie keeps
   the queue, fail closed];
7. an entry newer than the high id the pass judged (a message landed meanwhile: judged next pass).

Ties 2, 3 and 5 are `forgetIfClear`'s list. The drain shares one Lua helper with it, so the two
can never disagree on what holds an agent.

### 3.3 The write

One script, `drainGoneQueue`, on the dispatch lease (KEYS: lease, cmd, asks, board, the agent's
gate, wake, the gate pattern's keys read by the caller and passed in; ARGV: token, agent, high id,
the pid and start judged gone, or `-` for case (b)). It:

- refuses unless the lease is the caller's (`not the dispatch lease holder`);
- re-reads the registration: it must still be absent (b), or still the same pid and start (a);
- re-checks every tie of §3.2 and returns the first one found, writing nothing;
- `XACK`s the group's pending entries addressed to the agent up to the high id, and moves the
  group's cursor to the high id (`XGROUP SETID`), only when no entry above it is addressed to the
  agent;
- **deletes no entry**: the stream keeps them all until its normal trim, so `history`,
  `thread` and a respawn's `--since` still see them;
- writes the wake record cleared (`escalated` empty, `at` kept, as rule 1's Clear);
- returns the acked ids.

Then, outside the script, under the same pass: one wake=no directive to the escalation target
(as `popEnd`'s ended notice), "drained N message(s) for <agent>, gone (pane gone | not registered), nothing tied:
<ids>", shown in Activity, and `resolved` for the escalation (§2). The ids are in the text, so
nothing is silent. A failed notice is logged and retried (`FencedCmdOnce` on `drained:<agent>:<high
id>`); the drain itself is not undone.

### 3.4 Failure is "tied"

Each read the drain adds, and what its failure yields:
- board, asks, gate, cmd or registration unreadable → the script errors → nothing written, the
  escalation as today;
- `mission.HeldBy` errors → treated as a tie;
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
| holder inspection, `ProcStart` | the holder and the OS, not the broker | not forgeable through the broker |

**What the drain adds to an agent's power: nothing.** Any agent user already writes `{p}:cmd` and
can `XACK` another agent's group or arm a plain `subscribe` under its name (the reason woken agents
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
1. **§2:** the `resolved` cmd, the three senders, busmon's rule. Tests: rule 1 after an escalation
   sends one `resolved`; a forget of an escalated agent sends one; busmon hides an escalation with a
   later `resolved`, and still shows one for a gone pane with no `resolved`; the step 0 test passes.
2. **§3:** the shared tie helper (forget's behaviour unchanged: its tests stay green), the drain
   script, the pass hook in rules 6 and 7. One test per tie of §3.2: each one keeps the queue,
   writes nothing and lets the escalation go out. Then: an untied queue for (a) and for (b) is
   acked up to the high id, the entries are still in the stream, the notice names exactly those
   ids, one `resolved` is sent; an entry landing above the high id is not acked; a retired-forgotten
   role is not drained; a lost lease writes nothing; each failure of §3.4 keeps the queue.

## 6. Questions

None for the person: the retired role's kept group stays as retire-forget-roster decided (§3.1),
and nothing tied to a person is ever drained (tie 1). For the reviewers: whether the mission tie
(§3.2, item 6) is better read outside the script with the change check, or kept as a plain fail
closed tie for any open mission.
