# The update of the agents, on one line (drain-line)

Status: for review. Task `drain-line-spec`. Base read: `1b3ab97d6` (dev).
The brief and its mock-up, by Timon from the person's request of 1 January 2027: `BRIEF.md` and `index.html` in
`/home/sysnet/.timon/workspace/home/busmon-maquette/drain/`. The mock-up is the look; this text is the rule where they differ (§9).
It replaces what [dev-review](2026-12-22-dev-review-design.md) §D.9 says busmon draws of a drain. Who may start a drain, its question and its yes do not change.

## 1. The short version

While the agents move to a new build, busmon shows **one row**, in the place of the alert that asked for it. It says how many have moved, who moves
now, and whom it waits for. It is amber only when the person can act, red when the update failed. `/drain` or a click opens a window with the rest.

To say "2 of 7", the drain must write who takes part and why each waits: today its record holds neither. So three PRs: the record, the row, the window.

## 2. What is true today

| The brief says | Found at `1b3ab97d6` |
|---|---|
| A record over 1 MiB freezes the screen | **Fixed** by `b042518da` (PR 1474): both ends are read (`recordLines`, `holderdrain/record.go`), and background work is one reason, written once (`sayWaiting`, `loop.go`). Not in this build |
| The alert counts ended terminals | **Fixed** by the same commit (`holderEvidence`, `internal/dispatchsvc/holderhealth.go`) |
| The window lists the programs of the selected agent | **The record can no longer give them**: since that fix it keeps the first list of a wait, and never the next. §3.2 |
| "2 of 7 moved" | **The record does not say 7.** An agent has a line only once its turn in the pass comes, and a move before it can take minutes (`run`, `loop.go`; `DefaultProofWait` is 3 minutes) |
| A wait has no kind, only its text | True. The constants exist (`Kind…`, `drain.go`), and `errSkip` carries one to `sayWaiting` |
| A drain that starts | busmon takes the lock's word that a drain runs, and draws the record. Until the new drain opens its own (`drainOnce` takes the lock, then ends old intents, then `Open`), that is **the last run's** |
| An agent that leaves the old build by another way (a relaunch by hand) | The drain forgets it (`slices.DeleteFunc` in `run`) and writes nothing: it would be waited for on the row until the end |
| A drain that is killed | Its rows vanish (`drainRows`: not running, not ended). An agent it had closed may have no terminal, and only the next drain says so (`Action.Open`) |
| The alert after the end | `holder-draining` is checked every 5 minutes (`health/health.go`). Today it can say "7 terminals still on old build" for that long after all have moved |

## 3. The record (`dl1`)

All in `holderdrain`, plus one reader in `agentstate`. Every addition is a new optional field, a new state or a new file. An older busmon,
which is the usual reader just after an update, drops a state it does not know (`states`, `record.go`) and ignores a field it does not know.

### 3.1 `drain.ndjson`

| Line | New | Written |
|---|---|---|
| `{"state":"started","pid":N}` | the state, `pid` | first in the new file, before it takes the old one's place. `N` is the pid in `drain.lock` |
| `{"role":R,"state":"waiting","kind":"not looked at yet","text":"waiting: not looked at yet"}` | `kind` | for each agent on an old build with no line yet in this run, or only the one carried over from an earlier run, before the first look of a pass. In the record only, never printed |
| `waiting`, `left` | `kind` | as today, with the `Kind…` constant of its reason. An agent left for the person's yes has `background unknown`, or `conversation not resumable` when that is its only reason |
| `{"role":R,"state":"gone"}` | the state | when an agent with a line is no longer on an old build, and this run did not move it. Never while its last line is the one carried over from an earlier run (the next row): it is on no old build from the start. One `perhaps stopped before` that is in fact live on an old build has its own `waiting` line then, is counted in the total, and can be `gone` as any other |
| `closing`, carried over from an earlier run (`Open`, `stoppedBy`) | `kind`: `stopped before`, or `perhaps stopped before` | as today. `stopped before` only when `Open`'s look proved it: it answered, and no holder was left unknown. When the look failed, or a holder gave no answer, `Open` carries the line over all the same and prints nothing, because it does not know: the kind is then `perhaps stopped before`. The next run's look decides again. Without a kind a reader takes that agent for one that moves now |
| `failed`, of an agent that ended before any move (`Record.Failed`: its terminal ended while the drain restarted the dispatcher) | `kind`: `terminal ended` | as today, with its `profile` and `session`. Any other `failed` line has no kind |
| `ended` | `kind` | `drained` (exit 0), `left` (exit 3), `stopped` (exit 3, by the person's Ctrl-C), `failed` (exit 1) |

- **Who may be stopped has one rule, `stoppedBy`**: a `closing`, or a `failed` of the kind `terminal ended`, with no `moved` after it. Today it reads `closing` alone, so the next drain says nothing of an agent
  that ended before any move, and forgets it. Now `Open` prints its command and carries it over as any other. A `failed` line alone is not enough: an agent whose move failed before the close kept its terminal.
- `Open` prints `<agent>: stopped by an earlier drain: run <command>`. Today's words, "by a drain that was cut in its move", are not true of each of them.
- Before `asking`, each agent asked about has its `waiting` line with its kind. Today one that never waited has none.
- A change of `kind` is a change of reason: it writes a line. A change of programs under the same kind writes none, as today.
- What a yes passes is still read from `term`, `unknown_background` and `new_conversation` alone. `kind`, `pid` and `gone` are for display.

### 3.2 `drain.now`, what runs now

A JSON file beside the record, 0600, replaced whole (`files.WriteAtomic`) after each look at all the agents, at most once per `Window`. It is removed when the drain ends.

```json
{"pid": 4242, "at": 1798761264000, "work": {"coder": [{"what": "task", "n": 1}, {"what": "broker", "name": "redis-server", "n": 3}, {"what": "program", "name": "busmon", "n": 31}]}}
```

- `what` is `subagent`, `task`, `broker` or `program`. It comes from the judgement that made the drain wait, through a new method of
  `agentstate.Judgement` that returns these groups. Nobody parses `What()`'s prose.
- Only agents waited for with the kind `background work`. At most 40 names for an agent, the most frequent first; the rest is one group named `others`.
- **Why not read the processes from busmon:** the drain leaves out the clients' own helpers (`dispatch.background_ignore`, helper branches, idle helpers).
  A second reader would show programs the drain does not wait for, and would ask each holder again and again.
- A write that fails stops no drain, as for the record.

### 3.3 `ReadProgress`

`Progress` gains: `PID`; `EndKind`; for each agent its `Kind`, `Since` (the time of its first line in this run), `MovedAt` and `MayBeStopped` (`stoppedBy`'s answer, no second rule); agents `gone` are not in `Agents`.
A record with none of the new fields reads as today. `ReadWork(path)` reads at most 64 KiB of `drain.now`, and drops a name that is not a role's, a `what` it does not
know and a count under 1. Both files can be written by any agent of the project: their texts are drawn through `Preview`, and decide nothing but what is drawn.

## 4. The row (`dl2`)

### 4.1 What it says

```
 ↻ Update  ━━ ━━ ━━ ━━ ━━ ━━ ━━  2 of 7 moved   ✓ docs   moving sentinel…   waiting for 4          /drain why
```

| State | Sign and colour | After the count |
|---|---|---|
| Starting: no agent in this run's record yet | `↻` blue | no marks, no count: `starting…` |
| Running | `↻` blue | `✓ docs` (green) for each agent moved less than 5 s ago; `moving sentinel…`; `waiting for architect, coder`, or `waiting for 4` |
| The person can act | `!` amber | `coder: <reason>`, then the rest of the running row |
| Ended, all moved | `✓` green | `nothing is left on the old version`, for 8 s. Not "every agent runs the new one": an agent whose move failed runs none |
| Ended, some left, or stopped | `↻` muted | `2 stay on the old version`, for 8 s. Then the alert is back |
| Failed, or killed after an agent's `failed` line and before its end | `✗` red | `stopped at coder: <reason>`; with no agent, `stopped: <reason>`. It stays (§4.4) |
| Cut: it does not run, wrote no end, and an agent is `moving` or `closing` | `✗` red | `cut while moving coder: it may be stopped` when it is `MayBeStopped` (§3.3), else `cut while moving coder: before its terminal was closed`. It stays |
| An agent stopped by an earlier run (`stopped before`) | `!` amber while it runs, `✗` red once it does not run, with an end or without one | `coder: stopped by an earlier update`; of the kind `perhaps stopped before`, `coder: may be stopped by an earlier update`. Red, it stays as a failure does |
| busmon's own question after the end (§4.2) | `!` amber | `coder: needs your yes`, until the person answers. It outlives the 8 s, and comes before any red |
| Cut while it only waited, and no agent was stopped before | | no row: the alert is back |

- **The marks:** one for each agent: moved green, moving blue, failed red, the person's amber, the others faint, in that order. `━━` and a space from 100 columns, `━`
  from 70, none under 70. Over 12 agents, one bar of 24 cells. The count says the same in words, so nothing is lost without colour.
- **The total** is the agents of this run that are not `gone`, without those `stopped before` or `perhaps stopped before`: this run does not move them.
- An agent in the state `left` while others are waited for is counted: `1 left`. It is not in "waiting for".
- **A red row has one reason**, the first of these: the agent that failed in this run; the failure with no agent; the move that was cut; the agent stopped before. What an earlier run left is never
  hidden by this run's own failure: it is counted, `stopped at docs: its new terminal did not start, +1 more`.
- "5 s" and "8 s" run from the time in the record. The screen is drawn each second, so a name or the row may stay one second more.
- No slide and no fade, with `display.animations` on or off.

### 4.2 When it is amber

Exactly these, from `kind`, never from the text:

| `state`, `kind` | Reason on the row |
|---|---|
| `closing`, `stopped before` | `stopped by an earlier update` |
| `closing`, `perhaps stopped before` | `may be stopped by an earlier update` |
| `waiting`, `a person active` | `you are in its terminal` |
| `waiting`, `a typed line` | `a line is typed in its terminal, not sent` |
| `left`, `background unknown` or `conversation not resumable`, and busmon's question about this agent waits or is open | `needs your yes` |
| the same kinds in `waiting`, and the drain is `asking` in its shell | `needs your yes, in the shell where the update runs` |

An agent of the last two kinds that waits while others are at work is not amber: its question comes at the end. Several agents: the first, then `+1 more`; those an earlier run
stopped come last, since this run's own can be dealt with at once.

**busmon's question** is the one it asks when a drain it started ends with agents left for a yes (`gotDrainDone`, then `proposeDrainYes`). Today it forgets the agents when the dialog opens, so a row that
read only that would lose its reason while the person reads the question. The row says `needs your yes` from the end of the drain to the answer: while the question waits for a free screen, and while it is open. A yes starts the
next drain; after a no the row is that of an end, or none once its 8 s are over. A busmon that is restarted has no question any more, and the alert is back.

### 4.3 Where it stands

- It takes the place of the `holder-draining` alert, which is not drawn or counted while the row is. So nothing below moves when the update starts.
- Alerts less urgent than that one are counted on the row, as today: `+2 alerts (F5)`.
- An alert **more** urgent than it (the broker, a pause, the missions, no team, master down) keeps its own row above. Then there are two rows. The update itself is never more than one.
- After an end `drained`, the `holder-draining` record is not shown until it was observed after that end (§2, last line).

**What leaves first when it is short of room:** the names waited for become a number; the names just moved go; `/drain why` becomes `/drain`, then goes; then `waiting for 4`, the
alerts' count, the names moving; then the reason is cut with `…`; then `6 of 7 moved` becomes `6/7`. The name of an agent that failed or needs the person is the last thing to be cut, and is
whole at 60 columns, whatever its length (a name has at most 32 characters).

### 4.4 A failure stays

Until the next drain starts, or the person clears it with `x` in its window. What was cleared is kept in busmon's local file (`localcache.go`) as the run's pid and start time, so it stays cleared after a restart,
and the next failure shows. busmon's notice that names `drain.log` stays as it is.

### 4.5 Reading without a false state

- **The record is read between two looks at the lock, and counts only when both looks say the same**: free twice, or held twice by the same pid. Today `readDrain` reads the record, then looks once.
  Otherwise what was drawn stays, and busmon reads again at its next turn (`drainEvery`, 500 ms). So neither a drain that ends during the read (held, then free) nor one that starts during it (free, then
  held, its record already `moving`) is taken for a cut.
- **A lock that cannot be read is not a free lock.** `pidlock.Holder` returns an error while a drain holds the lock and has not written its pid yet; today `readDrain` takes that for "not running". It is
  handled as two looks that differ.
- **Not covered:** a whole drain that starts and ends between the two looks. The next read, 500 ms later, puts it right: nothing is kept of a cut but what the person clears (§4.4).
- A drain runs, and the record's `pid` is not the lock's: it is another run's record. The row says `starting…`. A record with no `pid` is an older agentbus's: it is drawn, unless it has an `ended`.

## 5. The window (`dl3`)

**A failure**, in this section, is any red row of §4.1: a run that failed, one that was cut in a move, and an agent `stopped before` or `perhaps stopped before` once the drain does not run.

```
╭─ Update of the agents, started 00:14 ───────────────────────── esc close ─╮
│ Each agent restarts on the new version when it finishes its work.        │
│ Nothing to do.                                                           │
│                                                                          │
│ Not moved yet 4                                                          │
│▌architect        1 background task, 5 test runs, 47 programs  since 00:14│
│ foureyes         working                                      since 00:14│
│                                                                          │
│ architect runs busmon ×31, bash ×5, go ×4, redis-server ×3, …            │
│                                                                          │
│ Moved 3                                                                  │
│ docs 00:14, master 00:14, sentinel 00:14                                 │
│                                                                          │
│ [↑ ↓ agent]  [t its terminal]  [Esc close]                               │
╰──────────────────────────────────────────────────────────────────────────╯
```

- **What opens it:** a click on the row, at any time. `/drain`, while a drain runs or a failure is shown. In any other state `/drain` is what it is today: a look, then the question.
- It is a page of the reader, in a window (`page.win`, `card_window.go`), so it has that window's close and its mouse, but not its width: a card's window is about 50 columns, which cuts the reasons. This one is 90 columns wide, or the panel's width when that is less, in its middle. It opens in a read-only busmon too.
- **Nothing in it moves an agent or sends a yes.** While it is open no proposal takes the screen (`screenFree`): a yes that is needed is asked once it is closed, and the window says so.
- **The reasons are counted:** tasks, subagents (`2 helper agents`), test runs (a program whose name ends in `.test`, or the cut form the kernel gives at 15 characters, `.tes` or `.te`), test brokers,
  and the other programs. They come from `drain.now`. With none, or one of another `pid` or older than 30 s: `background work`, and no list below.
- A reason too long for its line is cut with `…`. The chosen agent's is then written whole under the list: `architect: 1 background task, 2 helper agents, …`.
- **Keys:** `↑` `↓` choose an agent; `t` attaches to its terminal, as on its page (`attachCmd`, refused in a read-only busmon); `Esc` closes. On a failure, two more: `s` closes the window and does what `/drain` does
  with no drain running (a look, then **the question**, which alone can start one), and `x` clears the row.
- **`s` does not start an agent that has no terminal**: it is on no old build, so there is nothing to move. When no other agent is on one either, `s` says `nothing to drain`, as today, and starts nothing. So the window names what does give
  the way back, under the list, for each agent that failed or may be stopped:
  - one that **failed** in this run and is `MayBeStopped` (§3.3): `coder may have no terminal. Read what to do in drain.log, or in the shell where the update ran.`, then **the fallback**. The run that failed printed its next step there, which is not always a command that starts
    the agent: only `attach` when a holder did not answer (`wayBack`, `move.go`).
  - one that **failed** and is not `MayBeStopped`: `coder failed before the update closed its terminal. Read why in drain.log, or in the shell where the update ran.` No fallback: no drain prints a command for it. A record of an
    older agentbus has no `terminal ended`, so an agent lost in that run reads so too; its text on the line above says that its terminal ended.
  - one that was **cut** in its move and is not `MayBeStopped` (`moving`, no `closing`): `coder was cut before the update closed its terminal.` No fallback, for the same reason.
  - one that was **cut** and is `MayBeStopped`, or is `stopped before` or `perhaps stopped before`: `coder may have no terminal.`, then the fallback. A killed
    drain printed none.
  - **The fallback:** `If it has none, once every holder answers, agentbus holder drain <project> in a shell prints the command that starts it again. It also moves the agents that are free.` While a drain runs it begins with
    `If it has none, once this update has ended and every holder answers,`: a second drain is refused before it reads the record (exit 2), and `Open` prints nothing while a holder is unknown. The command is busmon's own `drainCommand()`. It prints the way back before anything else, with no agent on an old build too: `drainOnce` calls `Open` before `Ready` and `Run`.
  busmon builds no such command itself: the profile and the session would come from the record, which any agent can write.
- The selection follows the agent by name. When it moves, the next one is selected.
- On a low screen the programs leave first, then the times of the moves; then the list scrolls. `Esc close` is always drawn.

| Key | Bound today on a page | In this window |
|---|---|---|
| `t` | an agent's page: attach (`ActTour`'s row, `keys.go:512`) | the same act |
| `s` | a report's sources, an idea's state (`keys.go:524`, `:529`) | start again, on a failure only |
| `x` | a memory topic: forget, after `y` (`keys.go:523`) | clear the row, on a failure only |
| `↑` `↓` | scroll the page | choose an agent |

## 6. The PRs, and what they share with the chat's steps

| PR | Content | Files | Shared with `cs3` to `cs5` |
|---|---|---|---|
| `dl1` | §3 | `holderdrain/` (`record.go`, `loop.go`), `agentstate/background.go`, `cmd/agentbus/holderdrain.go` (the pid) | **none: it can be built now, beside them** |
| `dl2` | §4 | `cmd/busmon/drain.go`, `now_shell.go`, `tea_layout.go`, `tea_model.go` (`refresh`), `tea_view.go` (`baseGrid`), `tea_update.go` (the click), `localcache.go` | `tea_model.go`, `tea_view.go`, `tea_update.go`: `cs3` changes them too, in other functions |
| `dl3` | §5 | `drain_window.go` (new), `tea_reader.go`, `keys.go`, F1's text (`testdata/overlay/help.txt`) | `keys.go` and `help.txt`: `cs3` rewrites the chat's keys in both |

- Read in `coder/chat-simple-3` at `259db3835`, against its base. In `tea_model.go` it changes `uiState` and `update`; in `tea_view.go`, `View`; in `tea_update.go`, `key` and `fieldEdit`; it does not touch `drain.go`, `now_shell.go`,
  `tea_layout.go` or `tea_reader.go`. `cs4` and `cs5` are not written yet: their spec's files (chat-simple §6) are in none of the three lists.
- So for the files alone, `dl2` and `dl3` could start once **`cs3`** has merged. Master has set the order (1798808806343-0): chat-simple to its step 5, then the merge window (`merge-box-spec`), then these two. `dl1` waits for none of them. No golden file shows a drain, so none of the chat's changes again.
- `dl2` also needs `dl1`. Each PR brings its operator note, adds its name to its `acceptance-landed` file (`dl2` and `dl3`: to both packages'), and `dl2` removes `cutDrainRows`, `withDrain`'s quarter of the screen and `drainShown`.
- `uxR2`, the redesign's look, restyles this row with the rest.

## 7. Acceptance tests

Written by the architect, on a branch with this spec, merged before `dl1` starts. Steps `dl1`, `dl2`, `dl3`.

- **`dl1`**, in `tests/acceptance/holderdrain`, on real drains: every agent is in the record before the first one moves, the record starts with the lock's pid, each kind of wait and each end is named, an agent moved by hand is `gone`, a change of programs
  writes no line and changes `drain.now`, which is gone at the end.
- **`dl2`**, in `tests/acceptance/busmon`, on a record the test writes and a lock it holds: §4.1's states, §4.2's table, §4.3's places at 190, 120, 80 and 60 columns, the 5 s and the 8 s, a failure across a restart, §4.5's other run's record, hostile texts. busmon's own question
  needs a drain that busmon started: it is tested in `tests/acceptance/holderdrain`, on real agents.
- **`dl3`**, in the same place, and three tests with real agents, for `t`, `s` and the question that waits, in `tests/acceptance/holderdrain`: §5's ways in, its counts, its keys, `/drain` twelve times, a clear.
- **Landed tests that change:** `TestD3TheActionMovesTheTeam` and `TestD3DrawsADrainStartedInAShell` read today's rows (`coder: waiting: …`). Each asks whether `dl2` is in force. They are the only ones under `tests/acceptance` that read them
  (`grep -rn "waiting: \|: moved\|waits for your answer" tests/acceptance`, at the base; the other hits read the drain's own output). `TestDrainDrawsAShellsDrain`, `TestDrainRowsLayout` and the one that reads `left for your yes`, in `cmd/busmon/drain_test.go`, are the coder's.

## 8. How it goes wrong

Each line is a wrong build that breaks one sentence alone. Each was made from a throwaway prototype, and its test failed for that reason.

| Sentence | Wrong builds | Test |
|---|---|---|
| §3.1 everyone is recorded before the first look, and that is not printed | no such line; the line printed | `TestDl1TheRecordNamesEveryoneFirst` |
| §3.1 `started` has the lock's pid; a wait has its kind | another pid; no kind | the same |
| §3.1 the kinds of a yes, before `asking` too | a lost conversation named as background; no line before `asking` | `TestDl1TheKindsOfAYes` |
| §3.1 the kinds of an end; `stopped before` | a stop, then a failure, ended as `left`; carried over with no kind | `TestDl1TheKindsOfAnEnd` |
| §3.1 `perhaps stopped before` | the look not read; never proved | the same, under a holder that answers nothing |
| §3.1 one that ended before any move keeps its way back | its `failed` line without the kind; the kind not read | `TestDl1AnAgentLostBeforeAnyMoveKeepsItsWayBack` |
| §3.1 a failure before the close stopped nobody | any `failed` line read as stopped | `TestDl1AFailureBeforeTheCloseStoppedNobody` |
| §3.1 `gone`, never of one carried over | written for it | the same |
| §3.1 `gone` | not written | `TestDl1AnAgentThatLeftByItselfIsGone` |
| §3.1 programs write no line; §3.2 `drain.now` follows them and is removed | a line for each change; the file written once; the file left | `TestDl1WhatRunsNow` |
| §4.1 the total is known at once; `left` and `gone` | the total of those looked at; `left` waited for; `gone` still counted | `TestDl2WhoItNamesAndHowLong` |
| §4.1 5 s and 8 s | 4 s, 8 s for a name; 7 s, 11 s for the end | `TestDl2HowLong`, at four points of the second |
| §4.2 the amber table, but for busmon's own question | each reason missing alone; amber from the text; amber before the question is open; no `+1 more` | `TestDl2AmberOnlyWhenThePersonCanAct` |
| §4.3 a name whole at 60 columns | cut by one cell | the same |
| §4.3 one row, in the alert's place; the stale alert | the alert beside it; a second row; the alert back after the end | `TestDl2OneRowInThePlaceOfTheAlert` |
| §4.3 the other alerts | not counted; the replaced one still counted; a pause hidden | `TestDl2TheOtherAlerts` |
| §4.4 a failure stays | gone after 8 s | `TestDl2AFailureStays` |
| §4.1 a cut run | `it may be stopped` said of each; `moving` unseen; `closing` unseen; a cut wait in red; no row for one killed after a `failed` line | `TestDl2ACutDrain` |
| §4.1 `stopped before` | read as one that moves; not sure, and said as sure; named before this run's own | `TestDl2StoppedByAnEarlierRun` |
| §4.1 the one reason of a red row | an earlier run's before a failed agent, before a failure with no agent, before a cut, before a failed agent of a killed run; the others not counted; none shown when the run was killed while it waited | `TestDl2WhichReasonOfARedRow` |
| §4.2 `needs your yes`, until the answer | no reason; gone once the question is open; gone after 8 s; still there after a no | `TestDl2TheRowAsksUntilTheAnswer`, on a real drain |
| §4.2, §5 the question waits for the window | no reason while it waits | `TestDl3TheQuestionWaitsForTheWindow`, on a real drain |
| §5 a failure is any red row; the way back | `/drain` asks on one; no `x` and `s` but for a run that failed; no command for a cut, for a `stopped before`; the same words while a drain runs | `TestDl3TheWayBackOfAStoppedAgent` |
| §4.5 another run's record | its pid not compared; an older one's end drawn; an older one always `starting…` | `TestDl2TheLastRunsRecordIsNotThisOnes` |
| §3.3 a name that is none | counted | `TestDl2HostileTexts` |
| §5 what opens it, once | `/drain` asks while it runs; a click that opens nothing | `TestDl3WhatOpensIt` |
| §5 the counts | `.tes` taken for a program; another run's file; an old one; `others` dropped; the cut reason not repeated | `TestDl3CountsWhatRuns` |
| §5 the selection, the low screen | chosen by place; a list that does not scroll | the same, `TestDl3OnALowScreen` |
| §5 the fallback only for one that may be stopped | promised to each that failed; only after a `closing`; promised to each that was cut | `TestDl3PromisesTheWayBackOnlyWhenThereIsOne`, `TestDl3TheWayBackOfAStoppedAgent` |
| §5 `x`; the way back of one that failed | no fallback; forgotten at a restart; clears every failure; acts while it runs | `TestDl3ClearsAFailure` |
| §5 `s` | acts while it runs; starts without the yes | the same, `TestDl3StartAgainOnlyAsks` |
| §5 `t` | attaches to the first agent | `TestDl3TheTerminalOfTheOneChosen` |

**Not tested from outside**, so the coder's unit tests hold them:

- §4.5, the two looks: from outside, the time between them is microseconds. **`dl2` must bring this unit test**, on a reader that is given the look and the record as functions. It places each step of
  the drain before each of the reader's three calls: free, then held and not named, then named, then its record `moving`; held and `moving`, then `ended`, then free; one run, then the next. No read that
  counts says cut, or names another pid than the second look; a lock that does not change always counts; a real cut is still read as one. Written and run on the prototype, where it
  failed for each of these wrong builds: no second look; the record read first; an unnamed lock taken for a free one; the looks compared without the pid; a free lock never counted.
- §3.1, an agent `perhaps stopped before` that is live on an old build: its `waiting` line, then `gone`. `dl1` brings this unit test.
- §3.2, the 40 names, mode 0600 and at most one write per `Window`; the groups `task` and `broker` on a real drain.
- §3.3, an older busmon reads a new record; the 64 KiB limit.
- §4.1, the marks' glyphs and colours, and the bar over 12 agents; §4.3, the order in which the rest of the row leaves.
- §4.1, busmon's question before a red row, when an earlier run left an agent too; §4.2, no question after a restart of busmon.
- §5, one window for many `/drain`: today no build can break it alone, as the palette closes every page before it runs a command (`palette.go:310`).
- §5, the window in a read-only busmon; the order in which a low window drops its parts.

## 9. Where this differs from the mock-up

- The mock-up's count starts at 7 because it knew the list. Here `dl1` writes it.
- It fades a name in its fifth second. Here it is green, then gone.
- It gives no way to clear a failure and none to start again: `x` and `s`.
- It does not draw a more urgent alert at the same time: §4.3.
- A cut run, an agent that left by another way and one stopped by an earlier run are new.

Nothing is open for the person.
