# A declared hand-off is cleared, not voided by the reviews it waits for (handoff-clear)

Status: spec r1, for review. Base: origin/dev `c9337a88`.
Author: architect, from the person's typed request relayed by master (cmd `1797170015423-0`): an
agent at 80 % or more declared its hand-off and was never cleared, and the person had to `/clear`
coder2 by hand. Amends [agent-lifecycle](2026-10-28-agent-lifecycle-design.md) part B. The
dispatcher stays the one automated pane writer (decision 2026-10-28), and nothing here adds a
pane write.

## 1. What happened (coder2, 2026-12-13)

From the dispatch journal (`journalctl --user`, lines whose `agent` is `coder2`) and the cmd
stream (`agentbus history --grep "auto-clear: coder2"`):

| Time | Event | Source |
|---|---|---|
| 11:51 | hand-off `1797159085703-0` declared; the clear waits on 4 gates, **all opened by coder2** on foureyes and reviewer-codex | dispatch → master notice |
| 13:43:25 | hand-off `1797165800569-0`; `clear-deferred "a review gate is open"`; the 3 gates are **all opened by coder2** on security and reviewer-codex | journal; notice |
| 14:18:19 | `prompt` (rule 9): a reviewer's entry wakes coder2 | journal |
| 14:18:24 | `handoff-void "working since"` | journal |
| 14:19:01 | `context-escalate`, 82 % | journal |
| about 14:45 | hand-off declared again; then **no `clear-deferred`, no clear, no notice** | journal (no line); stream (no notice) |
| 14:52:16 | `handoff-void "another session"`: the person's own `/clear` | journal |

## 2. Causes, read in the code

**C1. The gates an agent opened itself hold its clear, and their verdicts void the hand-off.**
`DecideClear` refuses while any gate is listed (`dispatch/clear.go:96`, `case len(f.Gates) > 0`).
`tryClear` fills `Gates` from `ReviewsOfSince` (`dispatch/clear.go:280`), which lists both the gates
**on** the agent and those it **opened** (`bus/swap.go:183`, `case challenger == agent`). The
lifecycle spec chose this on purpose (part B rule 4: "an author waiting for a verdict holds context
worth keeping until that closes"). But the verdict that closes the gate is addressed to the author.
It wakes the author (`Decide`, rule 9, `dispatch/decide.go:281`), the author's turn sets `working`,
and `VoidFor` voids the record (`bus/handoff.go:148-149`, `snap.State == "working" && snap.TS >
h.At`). So the gate closes and voids the hand-off in the same moment, and the clear can never run.
A coder hands off after challenging its reviewers, so this happens on almost every coder hand-off.

**C2. The open ask holds the clear the same way.** `DecideClear` refuses while the agent has an
open ask (`dispatch/clear.go:94`, filled at `:278`). The person's answer is an entry to the agent:
it wakes the agent, and the wake voids the hand-off.

**C3. A second hand-off with the same reason is silent.** `deferClear` logs only when the agent's
reason changes (`dispatch/clear.go:328`; `ClearDecisions.note`, `:147`). It is keyed by agent alone,
in memory, and the void never resets it. The 14:45 record was deferred for the same reason as the
13:43 one, so it logged nothing. The master notice is sent once per **session**
(`clearWaits`, `FencedCmdOnce(…, clearWait(a), rec.Session, …)`, `dispatch/clear.go:346`), and the
14:45 record was in the same session, so master was not told either.

## 3. Decisions

**D1. Only a gate *on* the agent holds its clear (the person: "clear despite gates the agent only
opened").** `ReviewsOfSince` returns the two lists apart (`Gating`: gates on the agent, `Opened`:
gates it opened), and `ClearFacts.Gates` takes `Gating` alone. A reviewer that still owes a verdict
keeps its context: the entry that closes that gate is its own verdict, which it writes, not one
addressed to it, so C1's loop does not apply. The 24 h horizon is unchanged.

**D2. An open ask by the agent no longer holds its clear.** This is the same loop as D1 (C2), and
the ask stays in `{p}:asks`: the answer reaches the new session as an entry.

**D3. The new session is told what it waits for.** The resume directive, sent once the clear is
proved (`dispatch/clear.go:377`), gains one clause for each item that no longer holds:
`context cleared: … then read your hand-off: agentbus reports <id>. You wait on: challenge <ref> on
<reviewer> (…); ask <id>. Their answers wake you.` The lists are read when the directive is sent,
and an empty list adds nothing. The text stays under `CmdMaxRunes`: past 10 items it ends with
`and <n> more: agentbus gate <self>`.

**D4. Wakes are held while a declared hand-off waits for a clear that will come by itself (the
person: "hold wakes and clear first").** The clear pass runs before the wake pass in each round
(`dispatch/loop.go:506`), and a clear typed in a round already keeps that round's wake out
(`dispatch/loop.go:605`, `l.cleared`). So with D1 and D2, an idle agent with a standing hand-off is
cleared in the round after it declares, before any wake. A wake can still void the hand-off only
when the clear is refused for a reason that ends without the agent's turn. `Decide` gains an input,
`ClearPending string`, the reason of this round's clear decision when all of these hold:
- the hand-off stands (`VoidFor` false);
- the reason is one of: background work (`BackgroundSkip`), `a swap or reload is in progress`, `a
  wake is being typed`, `the pane is not ready`, `inspection failed`;
- the record is less than 10 minutes old (`rec.At`, Redis `TIME`);
- the waiting entries include no person's entry: a person is never kept waiting. `bus.Obligation`
  has no such field today (`bus/obligation.go:133`). It gains `Human bool`, true when a
  wake-relevant entry (pending or unread) carries `human=yes`, read where the obligation's entries
  are already read. The one existing reader of `human=yes`, `CmdTargetsAndHumanSenders`
  (`bus/obligation.go:96`), returns senders, not entries, so it does not fit.

With `ClearPending` set, `Decide` returns `ActDefer`, a new rule 8b, reason `hand-off pending,
clear first: <reason>`. It never escalates on this rule. Past 10 minutes the input is empty, the
wake goes as today, and the log says why (D5). The reasons outside the list do not hold a wake:
- the gate on the agent, and a state that is not idle: these need the agent's own turn;
- paused, a held provider, armed: `Decide` already handles each.

**D5. Every hand-off says, once, why it is not cleared.**
- `ClearDecisions` is keyed by agent **and record** (`rec.At`, `rec.Report`). A new record logs its
  first reason, whatever the last record's was. The void sweep (`dispatch/handoff.go:47`) forgets
  the agent's entry.
- The master notice (`clearWaits`) is once per record: its episode is `rec.Report`, not
  `rec.Session`. With D1 it names only gates on the agent.
- New log lines:
  - `wake-held` (agent, reason, record), once per record and reason, when D4 holds a wake;
  - `wake-released` (agent, reason), once, when the 10 minutes end with the clear still refused.
- `handoff-void` gains `record` (`rec.Report`) and, when the dispatcher woke the agent after
  `rec.At`, `woken` (that wake's high id). A void caused by a wake then names the wake.

## 4. What stays

- Every other rule of part B: the identity checks, the pane re-inspection before typing, the mark
  and the proof, the background-work skip, pause, swap, held provider, armed, and the client
  allowlist (`clearClients`).
- The dispatcher types `/clear` only, under the same reservation (`FencedReserveClear`). D4 types
  nothing: it only defers a wake.
- An agent that works after declaring still voids its own record ("working since"): a turn the
  hand-off does not cover is never cleared.

## 5. Safety

- **What a cleared author can lose:** the conversation in which it challenged. Its hand-off report
  is the record of what it waits for (the hand-off directive asks for "reviews open",
  `skills/agent-bus/SKILL.md`, "Context almost full"), and D3 restates the gates and asks from the
  bus. The verdicts and answers stay in their streams and wake the new session.
- **D4 cannot hold a wake forever.** The hold lasts at most 10 minutes from the record, it is
  limited to reasons that end without the agent's turn, and it never applies to a person's entry.
  The 10 minutes are a bound chosen like auto-compact's 10 minutes, not a measured value, and they
  are best effort: a pane that stays not ready longer is woken as today, and the log says so.
- **Inputs:** a hand-off record is written by `agentbus handoff` and checked against the verified
  snapshot (`VoidFor`). The gate hashes and asks are agent-writable, as today. A forged gate *on* an
  agent can delay its clear, as today. A forged gate *opened by* an agent no longer delays anything.

## 6. Build: one PR

`handoff-clear`: D1-D5 in `bus/swap.go` (the split), `bus/obligation.go` (`Human`), `dispatch/clear.go`, `dispatch/decide.go`,
`dispatch/handoff.go` and their tests. It needs no setting and no new key. One PR, since every part
reads the same clear decision. Tests:
- `DecideClear` table:
  - a gate opened by the agent, alone: clears;
  - a gate on the agent: refused, `a review gate is open`;
  - an open ask: clears.
- `Decide` table:
  - each D4 reason with a standing record under 10 minutes: `ActDefer`, rule 8b, no escalation;
  - the same at 10 minutes: rule 9 prompt;
  - a person's entry: rule 9 prompt;
  - a void record: rule 9 prompt.
- Loop tests on the fake runtime and a disposable broker:
  - **The incident:** a hand-off with three gates opened by the agent, then a verdict addressed to
    it in the next round. `/clear` is typed before any wake, and the resume directive names the
    remaining gates.
  - **Two records in one session, same reason:** two `clear-deferred` lines and two master notices.
  - **A void after a wake:** the `handoff-void` line carries `record` and `woken`.
  - **D4's hold:** `wake-held` once, then `wake-released` once at 10 minutes.
- The existing rule 4 tests that expect a gate opened by the agent to hold are changed, not
  deleted. Find them with `git grep -n -i 'opened by' -- 'dispatch/*_test.go'`.

## 7. Out of scope

- The context thresholds and the hand-off directive's text.
- `/compact` (auto-compact applies only with no hand-off standing).
- Other clients' `/clear` (still `claude-code` only).
