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
  clear-stall skips void records (`health/stall.go:265, 298`). Nothing else wakes the agent: the wake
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
construction, never a loop. The period is the check's existing setting: **no new setting** (§6 Q2).

### S1. A cleared agent always resumes (K1)

- `proveClear`: the escalation stops settling the clear. Within `dispatch.clear_stall_after` of the
  reservation, a proof that comes late sends the same resume directive (same text, same once-mark
  keyed by session, `clearEnd(a)`), deletes the record and the mark. Only past that window, still
  unproved, is the clear settled.
- `clearEscalate` keeps its desktop line at 30 s but its note to master becomes the ladder's rung 2 at
  `clear_stall_after` (waking), and rung 3 to the person at 2× with the exact step: `<agent>'s pane shows
  no new session after /clear: in its pane run agentbus reports <id> (look first: agentbus screen <agent>)`.
  Rung 1 does not exist here: an unproved session cannot be addressed (the wake needs the verified
  identity, `decide.go`).
- **Invariant:** a declared hand-off ends in exactly one of: the resume directive sent, the rebuild
  directive sent (`clearRebuild`), or the person told. Test per path (§5).

### S2. An open gate always has a live reviewer (K2, K3) — new check `gate-owed`

Reads `AllGates` (`bus/gates.go:65`, already read by the dispatcher in `runbudget.go:187`), so a gate
on an **unregistered** role is seen. For each gate older than `dispatch.quiet_after`, by the reviewer's state:

| Reviewer | Act (rung 1) | Rung 2, 3 |
|---|---|---|
| retired by the dispatcher as done (`swaps`: retire, `By=dispatch`) and `auto_pop = any` | **auto-pop starts it** through the existing path (`dispatch/autopop.go`): an open gate on the role is a trigger, whatever its challenge's id against `end:<role>`; every cap and the person's hold apply | a decline (cap, hold, no profile, holder down) wakes master with `agentbus pop <role>` and the reason; then the person |
| retired by master or the person (`retire`, `By≠dispatch`), or `auto_pop = off` | none (a declared departure is never undone automatically, self-repair decision) | master: `agentbus pop <role>` or `agentbus gate close`; then the person |
| registered, pane dead | none: self-repair's or auto-pop's (pane gone) as today | master, then the person, if the gate is still owed |
| registered, live, idle, not armed, the challenge delivered | a waking directive to the reviewer: `gate <ref> (<subject>, from <author>) is open since <t>: run agentbus gate <you>, then verdict, or verdict inconclusive with why` (the ordinary wake delivers it: the pane writer is unchanged) | master, then the person |
| working, or armed | nothing (it is on it) | master, then the person, only past 3× |

The gate's own record says it is answered: the check ends when the gate closes (a verdict or `gate
close`). A reviewer that answered `inconclusive` keeps the gate open by design (agent-bus skill): rung 2.

- review-queue keeps its half-approved part (§1.3); its gate part moves to `gate-owed` (one owner per
  fact; a removal: grep the whole repository for its names before the challenge, CLAUDE.md).

### S3. An accepted request never idles silently (K3's cousin)

idle-implementer also reads **accepted** requests (`internal/dispatchsvc/idleimplementer.go:54`): an
agent idle `dispatch.idle_after`, not armed, holding an accepted request with no status, report or
commit since, and no hand-off declared, parked, quota-held or `waiting` (a person decision) gets rung 1:
`you hold <task>, accepted <t>, idle since <t>: continue it, request review <task>, or request block
<task> <reason>`; then master, then the person. A request in `review` or `blocked` is not idle.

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
(auto-pop declines, rung 2); `notify.on` off (the notice is in busmon only).

**What stays the person's** (decisions cited): one approval being enough (`delivery.single_approval`
is PersonOnly, `config/keys.go:805`); relaunching an agent whose departure was declared by master or the
person; killing or replacing a live pane; closing a gate on the reviewer's behalf (only `gate close`
by its challenger or a person).

## 4. Steps (one PR each into `dev`)

| Step | Files | After |
|---|---|---|
| **S1** resume after clear | `dispatch/clear.go`, `dispatch/clear_test.go`, `dispatch/handoffclear_test.go`, `health/stall.go` (clear-stall: an unproved cleared record is its, rung 2-3), `health/stall_test.go`, `docs/operator-notes.d/no-silent-wait-s1.md` | now |
| **S2** gate-owed | new `health/gateowed.go` (+test), new `internal/dispatchsvc/gateowed.go` (+test), `internal/dispatchsvc/stallchecks.go` (registration), `health/health.go` (its Definition), `dispatch/health.go` (stall-wake list, `:180`), `dispatch/autopop.go` (the gate trigger), `health/reviewqueue.go`, `internal/dispatchsvc/reviewqueue.go` (gate part removed), operator note | now, beside S1 (no shared file) |
| **S3** accepted and idle | `health/idleimplementer.go`, `internal/dispatchsvc/idleimplementer.go` (+tests), operator note (idle-implementer is in the stall-wake list already, `dispatch/health.go:180`: no edit there) | now, beside S1, S2 (no shared file) |
| **S4** notice rings | `internal/dispatchsvc/notifyfacts.go` (+test), `bus/once.go` (the field), `bus/once_test.go`, operator note | now, beside S1 |

Sizes: S1 M, S2 L, S3 S, S4 S.

### 4.1 File conflicts

| | Chat v3 C1-C5 | Board v3 B3 B4 P1 P2 N1 | Guardrails 3 | 4 | 5 | 6 | 7 | team-start |
|---|---|---|---|---|---|---|---|---|
| **S1** | — | — | — | — | — | — | — | — |
| **S2** | — | — | — | — | — | `dispatch/health.go`, `internal/dispatchsvc/` health registration: **serial** | — | — |
| **S3** | — | — | — | — | — | — | — | — |
| **S4** | — | — | — | — | — | — | — | — |

- Every chat and board step is under `cmd/busmon/`; no S step touches `cmd/busmon/` (the new record
  shows in busmon's Health page through the registry, `health/health.go`). The team-start PR touches
  `cmd/busmon/`, `config/` and docs (`git diff --stat origin/dev...coder/team-start-proposal`): no
  shared file. No S step touches `config/keys.go` (Q2 A), the hot file of guardrails 4-6 and team-start.
- Guardrail item 6 writes `dispatch/health.go`, `internal/dispatchsvc/healthchecks.go`, `bus/health.go`
  (BP§6.2): S2 runs one at a time with it; master orders them.
- Item 4 edits `roles/reviewer-codex.md` and the gating reference; S2 edits neither.

## 5. Tests (the disposable broker for every Redis case)

- **S1:** a proof at 20 s → the resume (today's test, kept); a proof at 45 s → the resume, once, and
  the record and mark gone (the K1 regression: fails at the base); no proof by `clear_stall_after` →
  master woken (waking entry) with the report id; still none at 2× → one person notice naming the
  command; a status after the reservation → `clearRebuild` as today; two passes after the resume → no
  second directive. Invariant test: every path ends in exactly one of the three outcomes.
- **S2:** one test per row of the table: a dispatcher-retired reviewer-codex with an old gate is
  auto-popped (the K2 regression); the same with `{p}:pophold` → master woken with `agentbus pop`, no
  start; a role retired by master → no start, master woken; a live idle reviewer with an acked challenge
  → one waking directive to it, then master, then the person, each once; a working reviewer → nothing
  before 3×; the gate closed by a verdict between two passes → the episode ends, nothing more. The
  team **busy** in every case (the review-queue gap). review-queue: the half-approved case still fires,
  the gate case no longer does there (one wake, not two).
- **S3:** accepted + idle → the agent's directive, then master, then the person; `review`, `blocked`,
  hand-off declared, parked, `waiting` → nothing; a commit or report since → nothing.
- **S4:** idle-master's person notice and S2's rung 3 produce a `blocked` notify event; team-stall's
  does not (unchanged); an entry without the new field and starting `Stall guard: ` is still filtered.
- Every step: no new line type (`TestLineIsAClosedSet` unchanged); the fake host records no typed text.

## 6. Questions for the person (one ask)

**Q1. Auto-pop for an old open gate.** A reviewer the dispatcher retired as done, with a gate still
open on it (K2).
- **A (recommended):** the dispatcher starts it, within auto-pop's caps and your hold; master is told
  after.
- B: master is woken with `agentbus pop <role>` and starts it.

**Q2. The ladder's period.** Each rung waits one period of the check it extends.
- **A (recommended):** the existing settings: `dispatch.quiet_after` (15 min) for gates,
  `dispatch.idle_after` (15 min) for accepted requests, `dispatch.clear_stall_after` (15 min) after a clear:
  the agent at 1×, master at 2×, you at 3×. No new setting.
- B: one new setting, `dispatch.ladder_after`, for all three.

**Q3. A reviewer that is working but never answers.** It declares `working` with a gate open past 3
periods (read-only, sandboxed, stuck).
- **A (recommended):** master at 2×, you at 3×, as the table says; never a nudge to a working agent.
- B: a nudge to it at 1× as well.
