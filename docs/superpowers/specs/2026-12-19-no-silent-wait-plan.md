# No silent wait — build plan

- **Request:** `no-silent-wait`, master's directive `1797700613052-0` (the person: this class of stall is
  coded in agent-bus-monitor, mechanical, not left to master's attention).
- **Base:** every `file:line` is read at `origin/dev` **`b8215a9cb`** (2026-12-19).
- **The three cases** (2026-12-19): **K1** coder2 handed off, was cleared, nothing resumed it (~2h);
  **K2** reviewer-codex was retired as done, a challenge was later open on it and nobody relaunched it;
  relaunched, it sat idle with open gates; **K3** an approved head waited hours on a second reviewer
  lost, idle or read-only; only idle-master noticed, and only as "approved, not pushed".
- **Neighbours:** Chat v3 (`2026-12-19-chat-v3-plan.md`, C1-C5), Board v3 (`2026-12-17-board-v3-plan.md`,
  B3, B4, P1, P2, N1), guardrails (`2026-12-18-claude-bp-guardrails-plan.md`, items 3-7), the team-start PR
  (`coder/team-start-proposal`, request `team-start-proposal`, in review).

## 1. What exists (survey)

### 1.1 Hand-off, `/clear` and the resume (K1)

- `agentbus handoff` writes `{p}:handoff <agent>` = `{report, session, pid, pid_start, at}` in one Lua
  script that checks the report is the agent's own and the caller's identity (`bus/handoff.go:57-118`).
- `DecideClear` (`dispatch/clear.go:77-123`) clears only an idle, unarmed, ungated, verified pane; the
  reservation `clear:<agent>` in `{p}:quota` is fenced (`bus/handoff.go:268-293`); the dispatcher types
  `ClearLine` (`clear.go:337`).
- **The resume** is `proveClear` (`clear.go:436-482`): once the same pid and pid start carry a new
  `IdentSession` (set only by the SessionStart hook, `ProveSession`, `bus/ident.go:182-189`) and no
  status was written after the reservation, it sends the agent a **waking** directive `context cleared:
  re-run your boot steps … then read your hand-off: agentbus reports <id>` (`clear.go:464-465`), which
  the ordinary wake delivers. The report id reaches the new session only through that text.
- **The gap.** With no proof in `clearProof()` (30 s, `clear.go:484-489`;
  `internal/dispatchsvc/dispatchconfig.go:357`), `clearEscalate` sends the escalation target a
  **non-waking** note `auto-clear of X not confirmed in 30s` and a desktop line, and writes the
  `clear-end:<agent>` mark for that session (`clear.go:508-523`). From then on `proveClear` returns at
  `:440-445`: **a proof that comes late never sends the resume.** The record is void for
  `handoffPass` ("another session") but kept while a clear is marked (`dispatch/handoff.go:28`), and
  clear-stall skips void records (`health/stall.go:262, 301`). Nothing else wakes the agent: the wake
  needs a pending or unread entry (`bus/obligation.go:170`, `dispatch/decide.go:168-173`). This is
  K1's most likely path (the dispatch log tells `clear-escalated` from `clear-proved`).

### 1.2 Retired reviewers, auto-pop, open gates (K2)

- A pop is closed as done only with **no gate on it** (`dispatch/popdone.go:66-67`, `ReviewsOf`
  `bus/swap.go:104`; again in `cmd/agentbus/popend.go:49, 97` and in the forget script,
  `bus/forgetclear.go:131`). After the close the ledger keeps `retire, By=dispatch, Forgot` (`popend.go:130,
  145`) and `{p}:autopop` keeps `end:<role>` = its last delivered id (`dispatch/autopop.go:384-393`).
- **Auto-pop** starts a retired role in a new pane when an owed entry **newer than `end:<role>`** is a
  directive, challenge, reply or verdict (`dispatch/autopop.go:91-106`), for roles whose `auto_pop` is
  `any` (`rolecfg/config.go:953-957`: security, reviewer-codex, docs, architect, coder2, ui-grok,
  ui-kimi, ui-agy), capped by `dispatch.auto_pop_live_max` (`config/keys.go:613`), one start per role per
  10 min, 8 per 24 h, two failures stop it (`bus/autopop.go:42-47`), and the person's hold `{p}:pophold`.
- **Its declines are silent toward master**: no profile, a quota hold, the holder not answering write
  only `rec:<role>` (busmon "Needs you", `dispatch/autopop.go:199-221`); in the 1-minute retry wait
  `autoPopInput` returns early (`:150-155`) and `Decide` gives rule 6, "retired and unregistered", no
  action, no escalation (`decide.go:257-259`). A challenge sent before `end:<role>` is never a trigger.
- **Self-repair** relaunches only template-tab roles whose snapshot shows a dead pid, never a role with
  no snapshot (`selfrepair/decide.go:166`), never a done pop (`:177`), and only by resuming a proven
  session (`:225-228`).
- **After a (re)launch** nothing reads gates: the wake counts pending and unread entries only
  (`bus/obligation.go:170`). A challenge delivered and acknowledged leaves the obligation at 0, so a
  relaunched reviewer with open gates is never woken again; its boot steps (`roles/reviewer-codex.md:18-27`)
  are prose.

### 1.3 Stall checks (K3 and the rest)

The health loop stores each check's record fenced (`dispatch/health.go:153`); entering fail wakes
sentinel or master once (`bus/health.go:106-131`); the checks in the stall-wake list
(`dispatch/health.go:180`: clear-stall, quiet-agent, review-queue, idle-implementer, idle-master,
plan-stale, person-unanswered) send one `FencedCmdOnce` per episode (`internal/dispatchsvc/stallchecks.go:525`).

| Check | Trigger | Tells | Why it missed K1-K3 |
|---|---|---|---|
| clear-stall `health/stall.go:255` | a hand-off **not cleared** after `dispatch.clear_stall_after` (15m) | the agent (exact `handoff` command) or master | a cleared, unresumed agent is not "not cleared" (§1.1) |
| quiet-agent `stall.go:367-482` | a delivered directive or escalation unanswered `dispatch.quiet_after` (15m) | master | challenges excluded (`:371`) |
| team-stall `stall.go:122` | the whole team idle `dispatch.stall_after` | sentinel, then the person | an open gate or an accepted request **is** open work: ok (`stallchecks.go:362, 390-396`) |
| review-queue `health/reviewqueue.go:59` | the **whole team** idle, nothing else open, a delivered gate older than `dispatch.stall_after`, or a half-approved subject | master | `teamIdle` first (`:66-73`); skips dormant reviewers and unknown deliveries (`:135`); scans registered agents only (`internal/dispatchsvc/reviewqueue.go:58`) |
| idle-implementer `internal/dispatchsvc/idleimplementer.go:48-56` | an implementer idle `dispatch.idle_after` with a **requested** task | master | an **accepted** task is skipped (`:54`) |
| idle-master `health/idlemaster.go:127` | master idle with an undelivered approved head, a request, a due check-back | master, then the person | sees only "approved, not pushed" (K3) |
| agents-lost `health/agentslost.go:37` | a registered agent with no terminal that owes a gate | a record only (not in the stall-wake list) | no wake, no relaunch |
| person-unanswered `health/answerguard.go:90` | the person's directive unanswered `dispatch.answer_after` | the agent (exact command), the person at 2× | — (the model for this plan's ladder) |

**How the person hears.** Person notices go to the notify stream (`FencedNotifyOnceForPerson`,
`bus/once.go:181-186`) and show as unread Activity in busmon. The desktop/phone chore drops **every**
dispatcher person notice whose text starts `Stall guard: ` (`internal/dispatchsvc/notifyfacts.go:27,
135-139`), meant for team-stall's own notices; idle-master's person notices start with the same words
(`health/idlemaster.go:205, 213, 230`) and so never ring. Searches: `grep -rn "Stall guard: "
health/ internal/dispatchsvc/` at `b8215a9cb` (10 hits, all dispatcher texts).

**Searches for "no check exists"** (at `b8215a9cb`): `grep -rn "clear-end\|cleared\|handoff\|stall"
dispatch/ internal/dispatchsvc/` (no "cleared and idle since" check); `grep -rn
"ReviewsOf\|OpenChallenges\|AllGates\|GateKey" dispatch/ internal/ health/ cmd/agentbus/` (no "open gate,
reviewer not running or idle" check: hits are pop-done, pop-end, swap, clear and clientupdate holds,
review-queue, team-stall, agents-lost, runbudget, the gate CLI); `grep -rn "no progress\|progress_after\|
challenge_after\|verdict_after" --include=*.go .` (no accepted-request progress check).

## 2. Gaps and the smallest mechanisms

**One ladder for every rung** (the answer guard's, `health/answerguard.go:90-132`): (1) the stuck agent
gets a waking directive naming the exact command; (2) still stuck after one more period: master is
woken with the exact step; (3) still stuck after another: the person gets one notice, with the exact
missing step, that rings. Each rung is one `FencedCmdOnce` / `FencedNotifyOnceForPerson` per episode
(marks in `{p}:quota`, `<mark>:at` for the next rung, `bus/once.go:141, 172-178`): bounded by
construction, never a loop. The period is the check's existing setting: **no new setting** (§6 D2).

### S1. A cleared agent always resumes (K1)

**One owner: `proveClear`** (`dispatch/clear.go:436-482`). It already holds the cleared record, the
reservation and the marks; clear-stall stops speaking of a cleared record (below), so one wake is sent,
not two. Let **P** = `dispatch.clear_stall_after` (15 min, read as clear-stall reads it,
`readStallSettings`, `internal/dispatchsvc/stallchecks.go:28-31`), passed in a new
`ClearConfig.StallAfter` (`dispatch/clear.go:126-133`, set by `serviceClear`,
`internal/dispatchsvc/dispatchconfig.go:356-358`). Times count from the reservation's `At`.

| When | Act (once-mark in `{p}:quota`, episode = the cleared session) | Rung (§6 D2) |
|---|---|---|
| a proof (same pid and start, a new `IdentSession`, no status after the reservation) at **any** time before the clear is settled | today's resume directive, unchanged text, under `clear-end:<agent>`; record and reservation deleted (`clear.go:458-472`) | 1, the agent's: an unproved session cannot be addressed (the wake needs the verified identity, `decide.go`), so rung 1 is the resume itself, sent the moment it can be, never a timed act |
| `clearProof()` (30 s) | today's non-waking note and desktop line (`clearEscalate`, `clear.go:508-523`), under a **new** mark `clear-late:<agent>`: it no longer writes `clear-end`, so it no longer settles the clear | (a hint, as today) |
| 2×P | a **waking** directive to master: `<agent>'s pane shows no new session <age> after /clear: look at it (agentbus screen <agent>); if it is at its prompt, ask the person to type in it: agentbus reports <id>` (mark `clear-master:<agent>`) | 2 |
| 3×P | one person notice (`FencedNotifyOnceForPerson`, `bus/once.go:181`) with the exact step: `in <agent>'s pane type: agentbus reports <id> (look first: agentbus screen <agent>)`; then the clear is **settled**: `clear-end:<agent>` = the session (`FencedQuotaSet`) | 3 |
| a status after the reservation, or the record gone or replaced | `clearRebuild`, as today (`clear.go:473-474, 480-481`) | none |

- **What keeps the record past the window:** the reservation `clear:<agent>` (`bus.ClearMark`) stays
  until the proof, the rebuild or the settle; while it names the record's session, `handoffPass` skips the
  record (`dispatch/handoff.go:25-29`), and `proveClear` deletes neither before then. After the settle, the
  existing settled branch (`clear.go:440-445`) forgets the reservation once the record is gone, as today.
- **clear-stall gives up the cleared record:** `clearStall` (`internal/dispatchsvc/stallchecks.go:113-137`)
  skips a record whose session a `clear:<agent>` reservation names, the same test as `handoffPass`
  (`bus.ParseClearMark`). Today an unproved record (the snapshot still on the old session, so
  `VoidFor` false, `bus/handoff.go:145-157`) also reaches clear-stall's master wake at 1×P
  (`health/stall.go:255-286`): two owners. A late-proved one is void there (`another session`) and skipped
  (`stall.go:262, 301`): no owner, K1. With the skip, `proveClear` owns both.
- **Invariant:** a declared hand-off that was cleared ends in exactly one of: the resume directive, the
  rebuild directive, or the person told at 3×P. Test per path (§5).

### S2. An open gate always has a live reviewer (K2, K3) — new check `gate-owed`

Reads `AllGates` (`bus/gates.go:65`, already read by the dispatcher in `runbudget.go:187`), so a gate
on an **unregistered** role is seen. For each gate older than `dispatch.quiet_after`, by the reviewer's state:

| Reviewer | Act (rung 1) | Rung 2, 3 |
|---|---|---|
| retired by the dispatcher as done (`swaps`: retire, `By=dispatch`) and `auto_pop = any` | **auto-pop starts it** through the existing path (`dispatch/autopop.go`): an open gate on the role is a trigger, whatever its challenge's id against `end:<role>`; every cap and the person's hold apply | a decline (cap, hold, no profile, holder down) wakes master with `agentbus pop <role>` and the reason; then the person |
| retired by master or the person (`retire`, `By≠dispatch`), or `auto_pop = off` | none (a declared departure is never undone automatically, self-repair decision) | master: `agentbus pop <role>` or `agentbus gate close`; then the person |
| registered, pane dead | none: self-repair's or auto-pop's (pane gone) as today | master, then the person, if the gate is still owed |
| registered, live, idle, not armed, the challenge delivered | a waking directive to the reviewer: `gate <ref> (<subject>, from <author>) is open since <t>: run agentbus gate <you>, then verdict, or verdict inconclusive with why` (the ordinary wake delivers it: the pane writer is unchanged) | master, then the person |
| working (declared), or armed | nothing: never a nudge to a working agent (§6 D3) | master at 2×, the person at 3× (§6 D3), each with S2a's words |

The gate's own record says it is answered: the check ends when the gate closes (a verdict or `gate
close`). A reviewer that answered `inconclusive` keeps the gate open by design (agent-bus skill): rung 2.

- review-queue keeps its half-approved part (§1.3); its gate part moves to `gate-owed` (one owner per
  fact; a removal: grep the whole repository for its names before the challenge, CLAUDE.md).

#### S2a. What the reviewer is doing (§6 D3's condition)

Every rung 2 and 3 of `gate-owed` for a reviewer with a live pane says what it is doing, from two facts
the dispatcher already keeps, so master tells a long review from a real block at once:

`<reviewer>: last tool <name> at <hh:mm>; last output <age> ago` — or `output moving`, or the word
`unknown` for a fact not read, with its reason.

- **Last output: the screen observation, no new read.** `Observation.ScreenSince` (`bus/observed.go:37-40`),
  the Redis TIME of the first reading of the current screen hash by the same pid, carried by
  `carryScreen` (`dispatch/observe.go:165-183`): the same pid and hash keep it; a new hash or pid restarts
  it at this reading; no hash sets it to 0. A hash exists only for a **settled** screen: the terminal's
  `OutputAt` (its last write) unchanged across the read and older than the settle delay
  (`dispatch/hostruntime.go:172-173, 189-192`). So `At - ScreenSince` is how long the output has not
  moved (to within the settle delay), and 0 reads `output moving`. Input example: pid 41, hash `h1` at
  10:00, `h1` at 10:03 → `ScreenSince` 10:00, "last output 3 min ago"; `h2` at 10:04 → 10:04. Screen text
  is never written to Redis (`bus/observed.go:33-35`); only this time leaves.
- **Last tool: the transcript, read where it is read today.** The dispatcher's usage chore
  (`usageRefresh`, `internal/dispatchsvc/healthchores.go:14-36`, a health-pass chore,
  `internal/dispatchsvc/healthchecks.go:54`) calls `usage.CollectAgentUsage` (`usage/agents.go:19-49`):
  for each agent with a proved session (`PID != 0`, `ValidSessionID(IdentSession)`), it reads the
  session's transcript (`ReadTranscript`, `usage/transcript.go:82`: the last 512 KiB, `:16`, the whole
  file if no usable turn is there) and keeps the last main-thread assistant turn with usage
  (`parseEntry`, `:152`: drops a non-`assistant` type, `isSidechain`, no `usage`; keeps model, token
  sum, timestamp). It is extended, not duplicated: `parseEntry` also reads that turn's
  `message.content[]` and keeps the **name** of its last `type: "tool_use"` item, and the scan keeps the
  last turn that had one (a later text-only turn does not erase it). Probe (Claude Code 2.1.353, my own
  session's transcript, 2026-12-19): an assistant entry's tool item has keys `caller, id, input, name,
  type`, e.g. `name: "Bash"`, timestamp `2026-12-19T17:38:41.516Z`. Only `name` is read, never `input`;
  a name that does not match `^[A-Za-z0-9_.:-]{1,80}$` (MCP names included, `mcp__server__tool`) is
  dropped as `unknown`. `Transcript` gains `LastTool string`, `LastToolTS int64`; `bus.UsageSnapshot`
  (`bus/stream.go:242-251`) gains `last_tool`, `last_tool_ts`, additive and omitempty, written by the
  same `FencedSetUsage` (`bus/stream.go:1262`). No hook on every tool call: that sits on the hot path,
  with a 2-second hook budget (`docs/memory/open-questions/2026-11-19-ci-loop-and-status-ideas.md:157`).
- **Not covered, each said in the words, each tested:** a client with no transcript reader (Codex,
  Grok, Kimi, agy: `CollectAgentUsage` skips an agent with no proved session) → `last tool unknown (no
  transcript for <client>)`; an unproved session → `unknown (session not proved)`; no tool in the read
  window → `last tool none in the transcript's tail`; a stale observation (`Fresh` false) or another pid
  → `last output unknown (no fresh reading)`.

**Output still for more than `dispatch.stuck_after`: the stuck rule, not the ladder.** The
"may be waiting for you" rule is `attention.ScreenStuck` (`attention/attention.go:145-155`): it compares
`Obs.OwnPID`, `Obs.State == "unknown"`, `ScreenSince` set, `Obs.Fresh(now)`, `At - ScreenSince >
StuckAfter` (strictly: 120 s shows nothing, 121 s shows it), and the declared state neither `blocked` nor
`waiting`, with no open ask. Its ring is `stuckNotices` (`dispatch/promptnotify.go:180-233`, the same
comparisons, once per `pid:ScreenSince` episode); its words, `stuckWords` (`cmd/busmon/agents.go:727`).
`StuckAfter` is `dispatch.stuck_after`, default **2 minutes** (`config/keys.go:436`): the person's 2
minutes is this setting, no new one. So, for a reviewer owing a gate:

- `ScreenStuck` holds (the same function is called, not re-derived) → `gate-owed` sends no rung of its
  own for that reviewer: the stuck rule has already put it in For you and rung the person. Its health
  detail says `<reviewer>: handed to the stuck rule (screen still since <hh:mm>)`. When the screen moves,
  the stuck episode ends and the ladder goes on from its marks (no rung repeated: the once-marks hold).
- The screen still past `stuck_after` but `ScreenStuck` false because the observation reads a known
  state: **idle** (the client is ready) → the row is still chosen by the **declared** state (the table):
  a reviewer that declares `idle` gets the "live, idle" row's waking directive; one that declares
  `working` gets none (§6 D3: never a nudge to a working agent) and stays on master 2×, person 3×, with the
  words `client ready since <hh:mm>, declares working`. For Claude Code the two agree: its turn hook flips
  a declared `working` to `idle` at the turn's end (`cmd/agentbus/turnhook.go:14-15, 71`,
  `bus.TurnState`, `bus/turnstate.go:20-30`); a declared `working` with a ready client is a client with no
  turn hook (Codex, Grok); **blocked** on a prompt → the prompt rule (`PromptBlocked`, `:141-143`), as
  today; **busy** with a still screen cannot reach the hand-over: a client that writes anything (a spinner,
  a seconds counter) is never settled, so it has no hash and `ScreenSince` 0 (`output moving`); a busy
  signature on a settled, silent screen stays on the 2×/3× ladder with the words above.

### S3. An accepted request never idles silently (K3's cousin)

idle-implementer also reads **accepted** requests (`internal/dispatchsvc/idleimplementer.go:48-58` reads
`requested` only). An agent holding an accepted request gets rung 1 when all of these hold:

- its request is `accepted` on the board; the accept time is the entry's `Updated` (unix seconds,
  `bus/board.go:22-31`; every transition rewrites it, so a later `review` or `blocked` changes state and
  time);
- it is idle (snapshot `State == "idle"`) since `dispatch.idle_after`, not armed;
- **no declaration since the accept:** `DeclaredTS()` (`bus/turnstate.go:68-73`) is not newer than
  `Updated`. A turn hook's flip does **not** count: it writes the snapshot with `Auto = "turn"` and keeps
  the declaration's time in `DeclTS` (`bus/stream.go:74-78`), which `DeclaredTS` returns. Example: accept
  at 10:00, the hook's `idle` at 10:01 (`Auto=turn`, `DeclTS` 09:58) → `DeclaredTS` 09:58: no declaration
  since; a declared `working` at 10:05 → 10:05: moving;
- **no report or cmd written by it since the accept:** read from the retained `report` and `cmd` history
  (`Bus.Recent`, the same read and the same latest-id rule, `health.StreamIDLess`, as quiet-agent,
  `internal/dispatchsvc/stallchecks.go:164-185`), done in `idleimplementer.go` itself so S3 shares no file
  with S1/S2;
- no hand-off declared, not parked, not quota-held, not `waiting` (a person decision).

No commit is read: the dispatcher reads no repository (CLAUDE.md: it never runs repository code), so a
commit without a status or report does not count as moving. The rung-1 text: `you hold <task>, accepted
<t>, idle since <t>: continue it, request review <task>, or request block <task> <reason>`; then master
at 2×, the person at 3× (§6 D2). A request in `review` or `blocked` is not idle.

### S4. The person's notice rings and names the step

`notifyfacts.go:135-139` filters by the check that wrote the notice, not by its text: team-stall's
and holder's notices only. Each person notice of this plan, and idle-master's, then rings (when the
person turned `notify.on` on, `config/keys.go:927`). The filter needs a structured field: the check's
name is added to the notify entry (`fencedEntryOnce`'s field list, `bus/once.go:185`); an entry
without it keeps today's text rule (entries already in the stream).

## 3. Authority and safety

**S2's auto-pop on a gate (a grant: the dispatcher starts a role).**

| Who matches | What names or proves it | Who can write that input | Holds under ACL users / sandbox |
|---|---|---|---|
| each role of `AutoPopDefaults` with `any`: security, reviewer-codex, docs, architect, coder2, ui-grok, ui-kimi, ui-agy (`rolecfg/config.go:953-957`), or roles.toml's override | the gate key `{p}:gate:<role>` | any agent: `agentbus challenge <role>` opens it (as any agent can already send the role a waking challenge, which auto-pops it today, `autopop.go:91-106`) | yes: the start runs in the dispatcher (fenced), the caps (`bus/autopop.go:42-47`, `auto_pop_live_max`) and the person's `{p}:pophold` bound it; an agent cannot write `{p}:swaps`' `By=dispatch` (dispatcher writes only) |
| the "retired by the dispatcher" fact | `{p}:swaps` entry `retire`, `By=dispatch`, `Forgot` (`popend.go:130, 145`) | the dispatcher's `retire --forget` path only | yes |

So a gate grants no more than a challenge already does; what changes is that an **old** open gate
counts, not only a new entry.

**Pane writer and fencing.** No step types anything new: S1-S3 write bus entries through the fenced
`FencedCmdOnce` / `FencedNotifyOnceForPerson`; S2's start is auto-pop's existing new-pane start. The
closed set of typed lines (`termhost/line.go`, `TestLineIsAClosedSet`) is unchanged. No step runs
repository code.

**Safety guarantee:** "no open gate, accepted request or declared hand-off stays unseen past 3 periods".
It depends on the dispatcher running and holding the lease, and on the health loop's pass (best effort
on timing: a period is measured between passes). Not covered, each tested as "rung 3 fires": a reviewer
that answers nothing in a live, working pane (it says working: rung 2-3 only); a role with no profile
(auto-pop declines, rung 2); `notify.on` off (the notice is in busmon only). S2a's words depend on the
observation being fresh and on a transcript reader (Claude Code only); each other case prints
`unknown` with its reason (tested, §5). The hand-over to the stuck rule is as good as the screen hash:
a client whose idle screen keeps changing (a clock) never reads stuck and stays on the ladder.

**What stays the person's** (decisions cited): one approval being enough (`delivery.single_approval`
is PersonOnly, `config/keys.go:805`); relaunching an agent whose departure was declared by master or the
person; killing or replacing a live pane; closing a gate on the reviewer's behalf (only `gate close`
by its challenger or a person).

## 4. Steps (one PR each into `dev`)

| Step | Files | After |
|---|---|---|
| **S1** resume after clear | `dispatch/clear.go` (`proveClear`, `clearEscalate`, `ClearConfig.StallAfter`), `dispatch/clear_test.go`, `dispatch/handoffclear_test.go`, `internal/dispatchsvc/dispatchconfig.go` (`serviceClear`), `internal/dispatchsvc/stallchecks.go` (`clearStall`'s skip) (+test), `docs/operator-notes.d/no-silent-wait-s1.md` | now |
| **S2** gate-owed | new `health/gateowed.go` (+test), new `internal/dispatchsvc/gateowed.go` (+test), `internal/dispatchsvc/stallchecks.go` (registration), `health/health.go` (its Definition), `dispatch/health.go` (stall-wake list, `:180`), `dispatch/autopop.go` (the gate trigger), `health/reviewqueue.go`, `internal/dispatchsvc/reviewqueue.go` (gate part removed), S2a: `usage/transcript.go`, `usage/agents.go` (+tests, a recorded transcript in `usage/testdata/`), `bus/stream.go` (`UsageSnapshot`'s two fields), operator note | after S1 (`internal/dispatchsvc/stallchecks.go`: serial) |
| **S3** accepted and idle | `health/idleimplementer.go`, `internal/dispatchsvc/idleimplementer.go` (+tests), operator note (idle-implementer is in the stall-wake list already, `dispatch/health.go:180`: no edit there) | now, beside S1, S2 (no shared file: its history read is its own) |
| **S4** notice rings | `internal/dispatchsvc/notifyfacts.go` (+test), `bus/once.go` (the field), `bus/once_test.go`, operator note | now, beside S1 |

Sizes: S1 M, S2 L, S3 S, S4 S.

### 4.1 File conflicts

| | Chat v3 C1-C5 | Board v3 B3 B4 P1 P2 N1 | Guardrails 3 | 4 | 5 | 6 | 7 | team-start |
|---|---|---|---|---|---|---|---|---|
| **S1** | — | — | — | — | — | — (`stallchecks.go`, `dispatchconfig.go` are not item 6's `healthchecks.go`) | — | — |
| **S2** | — | — | — | — | — | `dispatch/health.go`, `internal/dispatchsvc/` health registration: **serial** | — | — |
| **S3** | — | — | — | — | — | — | — | — |
| **S4** | — | — | — | — | — | — | — | — |

- Every chat and board step is under `cmd/busmon/`; no S step touches `cmd/busmon/` (the new record
  shows in busmon's Health page through the registry, `health/health.go`). The team-start PR touches
  `cmd/busmon/`, `config/` and docs (`git diff --stat origin/dev...coder/team-start-proposal`): no
  shared file. No S step touches `config/keys.go` (§6 D2), the hot file of guardrails 4-6 and team-start.
- Guardrail item 6 writes `dispatch/health.go`, `internal/dispatchsvc/healthchecks.go`, `bus/health.go`
  (BP§6.2): S2 runs one at a time with it; master orders them.
- Item 4 edits `roles/reviewer-codex.md` and the gating reference; S2 edits neither.

## 5. Tests (the disposable broker for every Redis case)

- **S1:** a proof at 20 s → the resume (today's test, kept); a proof at 45 s, after the 30 s hint → the
  resume, once, record and reservation gone (the K1 regression: fails at the base); a proof at 2.5×P →
  the resume; no proof: the 30 s hint does not write `clear-end` (fails at the base), master's waking
  directive at 2×P and not before (at 1×P: nothing from S1, nothing from clear-stall), one person notice at
  3×P naming the command, then `clear-end` set and a proof after it → nothing; a status after the
  reservation → `clearRebuild` as today; two passes after each act → none repeated. clear-stall: a record
  under a `clear:` reservation for its session → no wake at 1×P (fails at the base for the unproved
  case); a record with a reservation for another session → clear-stall as today. Invariant test: every
  path ends in exactly one of the three outcomes.
- **S2:** one test per row of the table: a dispatcher-retired reviewer-codex with an old gate is
  auto-popped (the K2 regression); the same with `{p}:pophold` → master woken with `agentbus pop`, no
  start; a role retired by master → no start, master woken; a live idle reviewer with an acked challenge
  → one waking directive to it, then master, then the person, each once; a reviewer declaring `working` → no directive ever, master's wake at 2× and not before, the person at 3× (§6 D3); a non-hook reviewer declaring `working` whose client reads ready → the same, never a directive;
  the gate closed by a verdict between two passes → the episode ends, nothing more. The
  team **busy** in every case (the review-queue gap). review-queue: the half-approved case still fires,
  the gate case no longer does there (one wake, not two).
- **S2a, one per path:** a rung-2 note for a Claude reviewer carries `last tool Bash at <t>` and `last
  output N min ago` (recorded transcript; observation with `ScreenSince`); `ScreenSince` 0 → `output
  moving`; a Codex reviewer → `last tool unknown (no transcript for codex)`; unproved session →
  `unknown (session not proved)`; a transcript whose tail has no `tool_use` → `none in the transcript's
  tail`; a text-only turn after a tool turn still names the tool; a `tool_use` with `input` holding a
  secret-looking string → the snapshot holds the name only (grep the written JSON); a name failing the
  pattern → `unknown`; a stale observation → `last output unknown (no fresh reading)`. Stuck hand-over:
  screen still 121 s, state `unknown`, gate open, team busy → no `gate-owed` rung, the detail says
  `handed to the stuck rule`, one stuck notice (`stuckNotices`); 120 s → neither; the screen moves after
  → the next rung fires once, none repeated; screen still with state `idle` → the idle row's waking
  directive; with `PromptBlocked` → the prompt rule only.
- **S3:** accepted, then the hook's `idle` flip (`Auto=turn`), then nothing for `idle_after` → the
  agent's directive (F1's case), then master at 2×, the person at 3×; accepted then a declared status, a
  report, or a cmd from it after `Updated` → nothing; a declaration older than the accept → still fires;
  `review`, `blocked`, hand-off declared, parked, quota-held, `waiting` → nothing; armed → nothing.
- **S4:** idle-master's person notice and S2's rung 3 produce a `blocked` notify event; team-stall's
  does not (unchanged); an entry without the new field and starting `Stall guard: ` is still filtered.
- Every step: no new line type (`TestLineIsAClosedSet` unchanged); the fake host records no typed text.

## 6. Decisions (the person, 2026-12-19, master's directive `1797701738846-0`)

**D1. Auto-pop for an old open gate** (K2). When the dispatcher retired a reviewer as done and a gate is
still open on it, the dispatcher starts it again, within auto-pop's caps and the person's hold; master
is told after.

**D2. The ladder's period.** Each rung waits one period of the check it extends, from the existing
settings: `dispatch.quiet_after` (15 min) for gates, `dispatch.idle_after` (15 min) for accepted requests,
`dispatch.clear_stall_after` (15 min) after a clear: the agent at 1×, master at 2×, the person at 3×.
No new setting.

**D3. A reviewer that is working but never answers** (declares `working` with a gate open past 3
periods: read-only, sandboxed, stuck). Master at 2×, the person at 3×, as the table says; never a nudge
to a working agent. **Condition (the person, 2026-12-19, master's directive `1797701799468-0`):** the alert
says what the reviewer is doing, its last tool and the time of its last output (S2a); if its output
has not moved for more than 2 minutes (`dispatch.stuck_after`), the existing "may be waiting for you"
rule applies, not the 2×/3× delay (S2a, the stuck hand-over).
