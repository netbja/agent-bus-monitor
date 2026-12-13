# A declared hand-off is cleared, not voided by the reviews it waits for (handoff-clear)

Status: spec r2, for review. Base: origin/dev `c9337a88`.
r2, foureyes' and security's rejects of r1 (verdicts on `dnjnon0n9g5f` and `dnjnon257ryr`):
- **Holding wakes is dropped (foureyes, blocking).** None of r1's five reasons both held a wake that
  would otherwise go and ended with the clear typed (D4). The `Obligation.Human` field and the
  per-record bound go with it, and so does security's finding 2 (a bound a new record renews).
- D1 changes `ReviewsOfSince` only, whose one caller is the clear. `ReviewsOf`'s five callers keep
  both lists (foureyes).
- D3 prints only fixed tokens, since a gate's field is agent-writable free text. The master notice
  gets the same filter (security 1).
- New D6: the clear re-checks that the record's report is the agent's own, as the declare script
  does. D1 removes a hold a forged record used to meet (security, pre-existing).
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
opened").** `ReviewsOfSince` returns the two lists apart: `Gating`, the gates on the agent, and
`Opened`, the gates it opened. `ClearFacts.Gates` takes `Gating` alone. A reviewer that still owes a
verdict keeps its context: the entry that closes that gate is its own verdict, which it writes, not
one addressed to it, so C1's loop does not apply. The 24 h horizon is unchanged.
- **Callers (foureyes).** `ReviewsOfSince` has one caller, the clear (`dispatch/clear.go:280`).
  `ReviewsOf` is not changed, so an author with open challenges is still refused what it is refused
  today. Its callers, from `git grep -n 'ReviewsOf(' -- '*.go'` at `c1d3c089`, excluding tests:
  - `cmd/agentbus/swap.go:408`: a swap;
  - `cmd/agentbus/popend.go:165`: a pop's end;
  - `bus/presence_read.go:38`: presence;
  - `dispatch/clientupdate.go:279`: a client update's reload;
  - `dispatch/popfacts.go:70`: a pop's facts.

  The client update keeps both lists on purpose: its reload resumes the same session, so a clear's
  loss does not arise there. A test checks that it still waits on a gate the agent opened.
- **The comment.** `ReviewsOf`'s comment calls the gated agent "the author" (`bus/swap.go:98-99`).
  It is the reverse: a gate is keyed by the reviewer it gates (`planVerdict`, `GateKey(e.Owner)`),
  and its challenger is the author. The build corrects the comment.

**D2. An open ask by the agent no longer holds its clear.** This is the same loop as D1 (C2), and
the ask stays in `{p}:asks`: the answer reaches the new session as an entry.

**D3. The new session is told what it waits for.** The resume directive, sent once the clear is
proved (`dispatch/clear.go:377`), gains one clause for each item that no longer holds:
`context cleared: … then read your hand-off: agentbus reports <id>. You wait on: challenge <ref> on
<reviewer>; ask <id>. Their answers wake you.` The lists are read when the directive is sent, and an
empty list adds nothing.
- **Only fixed tokens are printed (security 1).** A gate's field (the ref) and its meta's
  challenger are free text any agent user can write; `ReviewsOfSince` builds its lines from them
  unchecked (`bus/swap.go:170-183`). The directive goes to a session that has just lost its context,
  so an item is printed only when every part is a token:
  - a ref matching `^[A-Za-z0-9._:-]{1,64}$`, through a new `bus.ValidRef`. No ref validator exists
    today: `git grep -n -i 'func valid.*ref' -- 'bus/*.go'` at `c1d3c089` finds none;
  - a reviewer and a challenger passing `ValidName`;
  - an ask id passing `streamIDPattern`.

  Any other item is counted, never printed: `and <n> unlisted: agentbus gate <self>`. The same
  count covers what is past 10 items, so the text stays under `CmdMaxRunes`.
- The master notice (`clearWaits`, `dispatch/clear.go:339`) prints the same lines today. It gets
  the same filter.

**D4. No wake is held (r2, foureyes).** The clear pass runs before the wake pass in each round
(`dispatch/loop.go:506`), and a clear typed in a round keeps that round's wake out
(`dispatch/loop.go:605`, `l.cleared`). With D1 and D2, an idle agent with a standing hand-off is
cleared in the round after it declares, before any wake. The refusals that remain do not end with
the clear typed, so holding a wake for them would only delay a verdict or a directive:
- a pane not ready, an inspection error: `Decide` defers the wake itself (rules 7 and 8);
- a wake being typed: that wake is already in the pane;
- background work: its end re-invokes the agent, a turn;
- a swap or reload: it ends in a new session.

The person's "hold wakes and clear first" is that ordering, plus D1 and D2.

**D5. Every hand-off says, once, why it is not cleared.**
- `ClearDecisions` is keyed by agent **and record** (`rec.At`, `rec.Report`). A new record logs its
  first reason, whatever the last record's was. The void sweep (`dispatch/handoff.go:47`) forgets
  the agent's entry.
- The master notice (`clearWaits`) is once per record: its episode is `rec.Report`, not
  `rec.Session`. With D1 it names only gates on the agent.
- `handoff-void` gains `record` (`rec.Report`) and, when the dispatcher woke the agent after
  `rec.At`, `woken` (that wake's high id). A void caused by a wake then names the wake.

**D6. The clear re-checks the record's report (security, pre-existing).** Agent users write
`{p}:handoff` directly. Only `DeclareHandoff`'s script checks that the report is the agent's own
(`bus/handoff.go:53-57`, an `XRANGE` on `{p}:report`). The dispatcher re-checks neither the report
nor the time: `VoidFor` compares pid, start, session and state, all readable in `{p}:agents`. So a
forged record can get an idle peer cleared, and point it at a report the forger chose. Gates the
victim had opened often held that clear, and D1 removes that hold.

`FencedReserveClear`'s script now reads the record's report with the same `XRANGE`. It refuses, and
the clear logs `clear-deferred "hand-off report is not its own"`, when any of these holds:
- the entry is missing or trimmed;
- its `agent` is not the record's agent;
- the record's `at` is later than Redis `TIME`.

## 4. What stays

- Every other rule of part B: the identity checks, the pane re-inspection before typing, the mark
  and the proof, the background-work skip, pause, swap, held provider, armed, and the client
  allowlist (`clearClients`).
- The dispatcher types `/clear` only, under the same reservation. Nothing new is typed: D3 is cmd
  text.
- An agent that works after declaring still voids its own record ("working since"): a turn the
  hand-off does not cover is never cleared.

## 5. Safety

- **What a cleared author can lose:** the conversation in which it challenged. Its hand-off report
  is the record of what it waits for (the hand-off directive asks for "reviews open",
  `skills/agent-bus/SKILL.md`, "Context almost full"), and D3 restates the gates and asks from the
  bus. The verdicts and answers stay in their streams and wake the new session.
- **Inputs:**
  - A hand-off record is written by `agentbus handoff` and checked against the verified snapshot
    (`VoidFor`), and from r2 against its report (D6).
  - The gate hashes and asks are agent-writable, as today. A forged gate *on* an agent can delay
    its clear, as today. A forged gate *opened by* an agent no longer delays anything.
  - A forged gate's text never reaches a directive (D3's filter).
  - **What remains:** a forger that copies one of the victim's real report ids still passes D6. That
    is the trust class of a forged status (agent-lifecycle: the bus authenticates no local process).

## 6. Build: one PR

`handoff-clear`: D1-D6, in these places:
- `bus/swap.go`: the split, `ValidRef`, the comment;
- the reservation script;
- `dispatch/clear.go` and `dispatch/handoff.go`;
- their tests.

It needs no setting and no new key. It is one PR, since every part reads the same clear decision.
Tests:
- `DecideClear` table:
  - a gate opened by the agent, alone: clears;
  - a gate on the agent: refused, `a review gate is open`;
  - an open ask: clears.
- Loop tests on the fake runtime and a disposable broker:
  - **The incident:** a hand-off with three gates opened by the agent, then a verdict addressed to
    it in the next round. `/clear` is typed before any wake, and the resume directive names the
    remaining gates.
  - **Two records in one session, same reason:** two `clear-deferred` lines and two master notices.
  - **A void after a wake:** the `handoff-void` line carries `record` and `woken`.
  - **D3's filter:** a forged gate field with a space, a newline or 65 characters, and a challenger
    that is not a name, never reach the resume directive or the master notice; they are counted as
    unlisted.
  - **D6:** a record whose report is missing, is another agent's, or has an `at` later than `TIME`
    is never cleared, and logs the reason once.
  - **The client update** still waits on a gate the agent opened.
- The existing rule 4 tests that expect a gate opened by the agent to hold are changed, not
  deleted. Find them with `git grep -n -i 'opened by' -- 'dispatch/*_test.go'`.

## 7. Out of scope

- The context thresholds and the hand-off directive's text.
- `/compact` (auto-compact applies only with no hand-off standing).
- Other clients' `/clear` (still `claude-code` only).
