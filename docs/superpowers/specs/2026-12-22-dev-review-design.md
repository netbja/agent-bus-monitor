# The person's review of dev, 2026-12-22: Board, For you, envelope, holder drain, lsp badge, merge card

- Status: **r3, for review** (security reviews §D and §F). The person answered §Q on 2026-12-22, A
  to all three (ask `1797950654351-0`); their answers are in C.4, D.3 and D.7.
- r3 answers security's reject of r2 (report `1797951753836-0`, S1 to S10): D.3 step 4, D.4 steps 5
  and 7, D.5 to D.8, F.2 to F.4. It also corrects A.1, B and C with what writing their acceptance
  tests showed on dev.
  Task `dev-review-1222`, master's directive `1797948888842-0`.
- Base: origin/dev `71d55e5a4`. Every file:line was read there. r3 PR 7 has merged since (#1294); it
  changed the Plan tab and none of the rules below.
- **The directive is the reference** and is not restated:
  `/data/projects/agent-bus-monitor-doc/directive-master-dev-review-2026-12-22.md` (items A to E),
  its detail for A in `2026-12-22-directive-master-board-r3-fix1.md` beside it, and item F from
  master's message.
- Amends: board-plan-chat-r3 (`2026-12-21-board-plan-chat-r3-plan.md`, "r3") §1.1 and §1.2;
  herdr-exit §4.4 (the drain). `holder-drain-auto` (`2026-12-11`) is not changed: its automatic
  drain (`updates.drain = auto`) stays unbuilt and separate. Here a person starts the drain.
- Claims: **[code]** read at the base, **[live]** measured on this host on 2026-12-22,
  **[inferred]** reasoned and not shown.
- UI copy is English, as r3 says.
- **Amended 2026-12-25** by r3 §7: once the chat sidebar removes the For you column, §A.1 rule 5's For
  you cards are in their stage's column, amber, and §F.2 reads as r3 §7.6 "Merge" says. Until then
  this note holds as written.

## 0. What dev already does, and what is left

| Item | On dev | Left |
|---|---|---|
| A1 spacer, bar on 2 lines | bar on the card's 2 lines (`cmd/busmon/board_view.go:433-438`), no spacer: r3 §1.1 asked for none | the spacer row |
| A2 selected frame | corners drawn in the card's own cells, no top or bottom border (`drawCardRow`, `:1358-1378`) | the full frame on the spacers |
| A3 overflow | done: "↓ n more" (`boardClip`, `:980`), PgUp/PgDn/Home/End, groups of 3 or more | count an entry with its spacer |
| A4 line 1 | id and age are there, but the text is `Row.Subject` (`cardOf`, `:495`), which can be a title or prose | the task id, else the agent's name |
| A5 inspector | "What blocks" and "What to do" on every card (`:1136-1142`); the steps are drawn lower (`:1187`) | choose the block by state |
| A6 columns | In progress, Review, For you, Blocked (`boardColsOf`, `:228-234`); no Merge column, its stage is drawn in Review (`placeCol`, `board_model.go:51`) | For you first, a Merge column |
| A7 old Review cards | not a UI bug and not lost work: §A.3 | master closes 9 plan tasks |
| B click | a first click selects; a click on the card **already selected** does Enter (`boardClick`, `:1421-1424`), and Enter on a prompt opens its terminal (`boardEnter`, `now_keys.go:383-386`). The first card of a column is selected without a click, so one click can open a terminal | a click never does Enter |
| C space | `✉2` below the wide tier, `✉ 2 unread` in it (`queue_strip.go:68-71`) | the space in both |
| C count | asks, cmds and reports to the person, **and** a waiting agent's newest report to anyone (`classifyWaits`, `unread.go:147-153`) | drop the last |
| C click | filters Activity on `is:unread` (`goNextUnread`, `tea_update.go:615-630`) | open the chat |
| C filter shown | `filter: …` in the muted role, no way to click it away (`activity.go:317`) | accent, `×`, one click |
| D | one pass, no holder check, close then start: §D.1 | §D |
| E | each relay's state is in `{p}:helpers` (`bus/helpers.go:52-71`), and busmon already reads it (`poll.go:212`) for a flag on the agent's row | a readiness state, the badge |
| F | the yes is written, a flash says so, the row stays (`gotMergeYes`, `merge_keys.go:213-220`) | §F |

## A. Board corrective (one PR)

### A.1 Rules (these replace r3 §1.1's "no blank row between cards")

1. **An entry is its lines plus one spacer row under it**; the first entry has a spacer above it
   too. A spacer has no `▌` and no text. A group's line gets one as well. `boardEntryStarts` and
   `boardClip` count an entry with its spacer, so a spacer is never what "↓ n more" counts. The
   spacer over the first entry is not one of the scrolled rows: it stays when the column is scrolled,
   or a selected first card would lose its top border.
2. **The selected card's frame** is drawn on the spacer above (top border), the card's two lines
   (sides, replacing the `▌`) and the spacer below (bottom border). Selecting moves no cell of any
   other card. Nothing is drawn over the title or the age.
3. **Line 1** is the task id and the age. A row with no task is an agent's: its name (for an ask with
   no task, the agent that asks). A merge row with no task is `PR <n>`. `Row.Subject` is never drawn on a card; the inspector has it.
4. **Inspector:**
   - Blocked, stale or not (`cardStale` applies to that column only): "What blocks", then "What to do".
   - In progress with a progress record: its 8 steps, then "What to do" when a key applies.
   - Any other card: "What to do" alone on top, when a key applies. The steps of a card in Review, Merge
     or Done stay under its fields, as today: r3 PR 5's tests read them there.
   - A state word is drawn once. `cardText` builds "state · detail" (`board_view.go:262-275`): when
     the detail is the state word again, only the state is drawn ("working · working").
5. **Columns:** For you, In progress, Review, Merge, Blocked, then Done on `d`. An empty column is
   narrow, not hidden (r3's rule, kept).
   - **Merge** holds what is approved and does not need the person: stage `placeMerge` with no item
     for them (a rebase or CI pending), and a merge they have said yes to (§F).
   - A PR that needs their `m` stays in For you (their answer to r3 §6 Q1).
6. **The progress bar stands still** (the person, 2026-12-22, `1797958563768-0`: its cells flickered
   between green and grey). This replaces r3 §1.3's shimmer.
   - No cell of it changes with time. `shimmerAt`, `cardShimmer`, `shimmerFrame`, `cardWorking`,
     `motionState.shimmer`, `motionCard.Working` and `boardLine.barAt` and `filled` go. The fade of a
     card that changes column stays, so nothing ticks on a Board where no card moves.
   - **Shaded:** the filled cells go from a light green, on the first step, to a dark green, on
     "merged". A cell's shade is its step's, so it keeps it as the bar fills. It is the ramp the gauges
     use: `inked(stepsBar(p), len(p), RoleOK, …)` (`bars.go:280`), its two ends new colours of the theme:
     `#B5F5CF` to `#2E9E5B` in dark, `#349854` to `#0B4A1E` in light. Both ends have 3:1 or more on the
     theme's backgrounds, the selected card's included (`minContrast`'s rule for a mark; computed).
   - **Fewer colours:** the ramp draws from 256 colours up, downsampled below true colour. In 16
     colours the filled cells are the palette's one green. Under `NO_COLOR` they have no colour. There,
     `▰` against `▱` (`#` against `-` without UTF-8) and the step's name say it all, as today.
   - The empty cells, the step's name and the Usage page's own shimmer (a reading on its way) do not change.

### A.2 Files and tests

- `cmd/busmon/board_model.go` (`placeCol`), `board_view.go`, `board_todo.go`, goldens; for rule 6
  `board_progress.go`, `motion.go`, `theme.go` and `docs/operator-notes.d/r3-pr5-progress.md` (its last
  sentence).
- `tests/acceptance/busmon` states today's rules in `board_helpers_test.go:14` (the column list) and
  `pr2_cards_test.go:25` (no blank row), and `TestPR2TwelveOfFourteenVisible` counts cards without
  spacers. The architect changes them (§T) **before** the coder starts, on the person's typed word:
  `tests/acceptance/**` is a guardrail path (`.agentbus/guardrails:1`).

### A.3 The old Review cards: already merged, open only in the plan

Eight of the nine are `done` on the board; `harness-1-boot-status` has no board record [live]. The
active plan v0.37 still says "in review: approved,
check not run": the approving verdict did not quote the plan's check. `place` takes the earliest
stage of a card's records (`board_model.go:254-285`), so the plan's Review wins over the request's
Done. All nine are in the base (`git log 71d55e5a4`, subjects ending in the PR's number):

| Plan task | PR | Commit on dev |
|---|---|---|
| busmon-kanban-spec | #1086 | `68b640278` |
| harness-1-boot-status | #1087 | `563cd745b` |
| kanban-2-header-icons | #1093 | `d3eb2feed` |
| kanban-3-board-model | #1094 | `578d6d7e2` |
| kanban-4-board-renderer | #1098 | `b0a4861cc` |
| model-follow-1-models | #1143 | `f41144557` |
| review-diversity-1-pick | #1145 | `b018f8dc4` |
| auto-pop-2-dispatch | #1153 | `453f653fd` |
| model-follow-2-rolecfg | #1158 | `247160eb3` |

**Action, no PR:** master runs `agentbus plan done <task>` for each, once satisfied that its check
holds. Nobody owes a review. Eight more tasks of that plan wait on these (kanban-5 to 7,
model-follow-3 and 4, auto-pop-3, review-diversity-2, harness-after): master checks each the same way,
as some may be merged too. `/cleanup` (r3 PR 9) must list this case: a plan task in review whose
request is done and whose PR is merged.

## B. For you: a click selects (one PR)

- A click on a card selects it, whether or not it was selected, in every column. It never does Enter.
- The mark on line 2 acts at once, on a selected card or not, over the mark's own cells. Its word is
  one of four (`attnWord`, `board_view.go:369-380`):

| Mark | A click on it |
|---|---|
| `◆ prompt` | opens that agent's terminal, however the wait is known: seen on its screen, declared, or a retro prompt |
| `◆ ask`, `◆ answer` | opens the chat at that question |
| `◆ merge` | selects only: a merge starts from the keyboard (`m`) |

- Enter is unchanged (`boardEnter`).
- A group's line still folds on a click (r3 §1.1).
- The agent is the attention item's own (`attnItem.Agent`). `cardWaitAgent` alone is not enough: it is
  empty for a declared wait, whose key starts with `wait:` (`waitItemAgent`, `foryou_terminal.go:33`).
- Files: `board_view.go` (`boardClick`, `boardAt` returns the mark hit). Tests: §T.

## C. Envelope and Activity (one PR)

1. **Text:** `✉ 2` below the wide tier, `✉ 2 unread` in it, as today with the space added; the same in
   every icon set. The no-Nerd-Font set uses the same U+2709; the ASCII fallback also has one space.
2. **Count:** entries addressed to the person by their own fields, unread: `personEntry` or
   `reportToPerson`. `classifyWaits` stops feeding `unread.forPerson`. The waiting agent still shows
   in For you from its own state, so nothing the person must act on is lost. As today, a sender's newer
   entry for the person supersedes their older plain message (not counted), never a report (`marks`,
   `unread.go:69`).
3. **Click, and `u`:** opens the chat on the sender of the oldest unread entry (master in the usual
   case), scrolled to it. The next click goes to the next unread. With none: the flash "nothing
   unread", as today.
4. **Reading** (§Q1, A): a plain message shown in the open chat is read, as today
   (`chatReadShown`). A report is read once it is unfolded in the chat (`chatOpenReport`,
   `chat_report.go:163`) or its page is opened. One merely on screen, folded, stays unread. `m` still
   marks one read without opening it. Opening one from Activity already marks it read
   (`tea_expand.go:61-65`). This replaces chat-v3 Q1's "unfolding never marks a report read", which
   is also stated in `chat_keys.go:45` (the help's text), `chat_report.go:20`, `chat.go:371` and
   `docs/operator-notes.d/chat-v3-c3.md`: C corrects all four, and its tests. Two more paths on dev
   break this rule, each shown by a test:
   - `c` and "master N new" read master's last line as the chat opens, even a folded report
     (`openMasterChat`, `now_shell.go:223-230`). They must leave a report unread.
   - A click on a report's head does nothing when it is the first entry under a day's line: the rows
     above it share its key, and `chatClickRow` (`chat_keys.go:272`) takes only the key's second row
     as the head. The head must answer wherever it stands.
   - Known limit, kept: read marks go by stream id alone (`unreadState.read`), so a report and a
     message written in the same millisecond, in two streams, share one mark.
5. **Filter:** the envelope never sets one. While any filter is on, Activity's title shows
   `filter: <text>  ×` in the accent role. A click anywhere on it clears it. Esc already does, last in
   its order (`escape`, `tea_update.go:586-598`: an expanded line, the selection, a paused follow, then
   the filter): that order is kept.
- Files: `queue_strip.go`, `unread.go`, `tea_update.go`, `now_shell.go`, `chat.go`, `chat_frame.go`,
  `chat_report.go`, `chat_keys.go`, `activity.go`, the note above, goldens.
- r3's PR 8 acceptance test states the old rules: `tests/acceptance/busmon/pr8_chat_test.go:115-120`
  reads "N unread" in the header and `:145-155` fails when unfolding changes the count. The architect
  changes both with C's tests (§T), before C and PR 8 are coded. r3's row C4 is amended here.

## D. Holder drain: one action the person starts

### D.1 What happened, and the gaps

On 2026-12-22 [live]: agentbus was replaced at 14:09. At 14:48 the drain closed docs' terminal, then
failed to start it: `dial unix …/h-ff60c7ad68e8ba03.sock: no such file`. That is the socket of build
255's holder, which first started at 14:50:14. A second drain at 14:53 moved coder, foureyes and
master. The directive's likely cause is confirmed. Reading the code found more:

| # | Gap | Evidence | Closed by |
|---|---|---|---|
| G1 | The new holder is never checked. `inventory` compares only the socket files that exist | `holderdrain/drain.go:108-131` [code] | D.3 step 3 |
| G2 | The dispatcher may still run the old build. It then never starts the new holder, and starts every new agent on the **old** one: architect at 14:53:49 and reviewer-codex at 15:05 landed on build 225 after the new holder was up [live] | its process ran a deleted binary from 09:22 [live] | D.3 step 4 |
| G3 | The start is not proven possible before the close | `Host.Close`, then `Host.Start` in `move` [code] | D.4 step 5 |
| G4 | The reload intent lives 3 min (`SwapTTL`, `bus/swap.go:25`), and so does the proof wait alone (`DefaultProofWait`, `holderdrain/real.go:15`). It can expire in mid-move, and self-repair may then start a second copy | [code]; the second copy is [inferred] | D.5 |
| G5 | `EndSwap` deletes the key whoever owns it (`bus/swap.go:54`), so a late drain can delete another operation's intent | [code] | D.5 |
| G6 | **`agentbus pop` checks neither the intent nor a live terminal** (`cmd/agentbus/pop.go:18-39`). On a role that runs, or during a move, it starts a second copy | [code] | D.6 |
| G7 | An agent with no resume record is moved with an empty session: its conversation is lost | `move`: `if rec != nil` [code] | D.4 step 1 |
| G8 | Ctrl-C between the close and the start leaves the agent with no terminal: the drain handles no signal | no `signal.Notify` in `cmd/agentbus/holderdrain.go` [code] | D.7 |
| G9 | "The person's command" rests on two environment variables an agent can unset | `holderDrain`'s first lines, `cmd/agentbus/holderdrain.go` [code] | D.8 |
| G10 | The recovery text is `agentbus up <p> --resume`, wrong for a pop role | `drain.go:287` [code] | D.6 |

### D.2 The command

`agentbus holder drain <project>` now waits for working agents and ends by itself. `--once` is
today's single pass. `--approved` (the updater's child) implies `--once` and keeps its exit codes,
its JSON and its `updates.drain_timeout`. Of D.3 it gets the checks without the remedies: it never
starts a holder and never restarts the dispatcher, as now, and closes nothing when either is wrong.
An agent whose conversation cannot be resumed stays, whichever yes was given: it is reported with its
`--new-conversation` command, and the updater's question says so. A `drain.lock` already held is
exit 3 here, tried again at the next tick.

### D.3 Before anything is closed

Each step that fails ends the drain, exit 1, with nothing closed and the command to run.

1. The caller is a person (D.8).
2. One drain per project on the host: a file lock, `drain.lock`, in the project's state directory
   (as `conductor.lock`). Held: "a drain is already running (pid N)", exit 2.
3. **The holder of this build answers.** If not, start it with `up`'s own `startHolder`
   (`cmd/agentbus/up.go`) and wait for its socket. Unlike `up`, "started, not answering yet" is a
   failure here.
4. **The dispatcher runs this build**, by `staleServices`' rule (`cmd/agentbus/servicestale.go:24`).
   If not (§Q2, A), the drain says so, restarts it by the path of `agentbus service restart dispatch`,
   and waits up to 60 s for a `ready` record ("holds the dispatch lease", `servicerun.go:345`) from
   the unit's new process that names this build. No agent
   is touched; wakes pause meanwhile. Step 3 comes first, so the new dispatcher finds its holder
   answering.

   **The unit's process** is the PID its manager gives or, under agentbus's own supervisor
   (`holder.Supervised`, a host with no systemd or launchd), that PID's direct child: there `State`
   gives the supervisor (`holder/supervised_service.go:201-223`), which starts the service as its child
   (`supervisecmd.go:113`), and the record holds the child's own PID (`servicerun.go:165`). Today
   `staleServices` compares the two PIDs alone (`servicestale.go:47`), so on such a host every service
   reads as an unknown build: the drain would restart a dispatcher that is current, never see it ready,
   and say it is down. D2 fixes the rule in `staleServices`, and uses it from there.

   Four cases:
   - its unit is stopped: left stopped. It starts nothing now, and starts on this build later;
   - the restart stops it and cannot start it again (`servicecmd.go:285-304` does one, then the
     other): the drain ends and says that **the dispatcher is down**, with
     `agentbus --project <p> service start dispatch`;
   - the lease is held but this host has no active dispatch unit (started by hand, or on another
     host): the lease is a bare token (`bus/dispatchkeys.go:162-170`), so its build is unknown and the
     drain cannot restart it. It ends: "a dispatcher runs outside this host's services: stop it, then
     run the drain again", with the host and PID of the last service record when there is one;
   - only this project's dispatcher is restarted, never another project's or the conductor.

   **Never in the middle of a replacement.** The dispatcher runs relayed host operations
   (`dispatch/hostops.go`), self-repair, auto-pop and auto-retire in its own process, and a stop
   cancels them: a relayed `reload` cut between the end of the old client and the start of the new
   (`cmd/agentbus/reload.go:332-349`) leaves that role stopped.
   - Before the stop, the drain needs `UnfinishedHostOps` (`bus/hostop.go:337`) empty and no intent in
     the project (`Swaps`). It waits up to 5 min for both ("waiting: the dispatcher is replacing
     coder"), then ends with nothing closed. It looks again right before the stop.
   - An operation accepted between that last look and the stop is **not covered**: from outside, this
     is best effort. So the drain notes the roles with a live terminal before the stop, and once the
     new dispatcher is ready it takes the strict look (D.6). A role that lost its terminal ends the
     drain and is named with its recovery command.
   - A dispatcher that finishes its replacement before it exits would close the gap for every restart,
     not only this one. The one to stop here is the old build, so that is a follow-up.
5. `inventory`, as today, and this build's socket must be among those that answer.

### D.4 One agent

The loop takes the first agent, by name, that can move now. Working, person active, a typed line,
background work running and "busy" are waited for, looked at again every 10 s. Then:

1. Today's checks (`skipWhy`), plus: a resume record with a session, on a client whose resume is
   verified (`rolecfg.ResumeVerified`: Claude Code alone, `rolecfg/clients.go:22-32`). Without one the
   agent keeps its terminal until the person's yes for it (D.7, §Q4): moved, it starts a new
   conversation.
2. The intent, with a nonce (`SwapIntent.Nonce` exists), held as D.5 says.
3. A wake being typed is waited out, as today.
4. The same idle process, re-checked, as today. This only saves a check; step 6 decides.
5. **Check:** the new holder proves it can start this exact launch. A new frame, `Check`, carries
   `Start`'s fields. The holder resolves the launch (`TemplateLaunch.Command`), verifies that the
   launcher is executable and the directory exists, then starts `env true` through the same path as
   `start` (its pty, and its cgroup or scope), and answers once it exited 0, within 5 s. It
   registers no terminal and gives no identity. Both ends are the same build, so no older holder
   ever gets this frame. It runs a program, so it has `Start`'s own limits: refused from inside an
   agent's terminal (`refuseInTree`; `handle` decides frame by frame, so this one must be added there)
   and by `hostProjectRole`. It does not hold the server's lock while it waits, or every `List` would
   wait with it. **Refused or unanswered: nothing is closed and the drain stops.**
6. **Re-check the agent once more, as in step 4:** the check may have taken 10 s, and one that began a
   turn or a background task meanwhile keeps its terminal. The drain ends its intent and waits for it as
   for any agent at work. Else renew the intent, then close the old terminal. The holder answers only once the program ended
   (`holder/host.go:193-207`). An error here: nothing is started, the drain stops.
7. Start, with `sole` (D.6), then the proof. **The proof is the client's own word**, not today's
   (`inTerm`: the agent's recorded process is in the new terminal). The launcher records that process
   itself, with `agentbus bind <role> --pid <self>` (`rolecfg/launch.go:704`, `bus/ident.go:157`),
   before it becomes the client under the same pid: a client that dies at once, or waits at a login,
   passes it. A move is proved when, on that same process, `IdentSession` is set too. Only the client's
   SessionStart hook sets it (`agentbus roles report-resume`, `cmd/agentbus/reportresume.go:290`), and a
   new process starts with none (`bus/ident.go:56-63`). Every client step 1 lets through has that hook:
   it is what `ResumeVerified` means. A client that is not `ResumeVerified`, moved on the person's yes,
   has no such word: its proof is today's, and its program still alive 10 s later. That is best effort
   (it may wait at a login), so its line says
   `moved: a new conversation, not confirmed by its client: agentbus attach <agent>`. On a failure:

| What is known | Then |
|---|---|
| the holder refused, or the new program ended before its proof | start again, **once** |
| no answer to the start | the strict look (D.6) at the new holder. A live terminal of this agent: go to the proof. None: start again, once. Unknown: stop, no second start |
| the second start is refused because the role is live there (the first one was still in the socket and ran late) | go to the proof |
| the new program is **alive** but not proved after 3 min | never closed, never started again: stop, and say `agentbus attach <agent>`. It may wait at a login or a trust question |
| the second start fails | stop, and print the recovery command (D.6) |

**Each request to a holder has a deadline of the drain's own,** and past it the request reads "no answer".
`Host.Start`, `Check` and `Close` have none: they wait as long as their caller's context
(`holder/host.go`, `call`), so a holder that takes the start and then hangs would hold the drain for
ever (seen on a prototype). A start: 30 s. A check: 10 s (the holder's own bound is 5 s). A close: 30 s,
since the holder answers once the program ended, at most its 5 s of grace (`holder/server.go:87`) and a
kill later. What the inventory asks each holder (D.3 step 5: `Describe`, its terminals): 10 s, the old
build's included. A silent old holder hid its agents and held the prototype for ever (foureyes, J4); its
agents are unknown, so the drain ends, exit 1, and never says "nothing left".

A stop leaves every other agent in its old terminal.

**Rejected: a held start** (the new terminal created first, its program waiting for a "go" until the
old one ends). It would put one more program between the holder and every client, inside the cgroup
and fence path, to cover the seconds between steps 5 and 7. The one retry covers those already.

### D.5 The intent, held for the whole move

- `bus/swap.go` gains a renew and an end that act only while the stored value is the caller's own
  (compare, then `PEXPIRE` or `DEL`, in one script).
- The drain renews every 60 s, and **a successful renewal comes right before the close and right
  before each start**. A failed one before the close: nothing is closed. After the close and before
  the start: nothing is started, and the recovery command is printed. **During the proof wait:** the
  new program may be alive, so there is no second start; the drain stops and prints `attach`.
- The drain ends its own intent before it prints a recovery command: `pop` needs to take it.
- **A drain killed outright leaves its intent behind,** for `SwapTTL` (3 min, `bus/swap.go:25`). The
  next drain ends every intent a drain wrote (`By: holder-drain`, `holderdrain/drain.go:89`) right
  after it takes the lock (D.3 step 2), each compared with the value it read. The lock says that no
  other drain of the project runs on this host, so such an intent has no owner. Without this, the
  recovery command it prints is refused for up to 3 min ("a reload of coder is in progress"; seen on a
  prototype), and D.3 step 4 waits for a replacement that nobody does. The intent of any other
  operation is left alone.
- `reload` and `swap` keep `EndSwap` in this work. Moving them to the new end is listed as follow-up.

### D.6 Never two live processes for one agent

**The guarantee:** no start below that carries `sole` gives a role a second client while one is live
in a terminal of the project. Reading first and starting after cannot give it (two `pop`s at once
both read "none"), so it rests on two facts, each decided by its owner:

1. **Within one holder, the holder decides.** `Start` gains `sole`: refused, naming the terminal, while
   that role has a live terminal in this holder (role and `alive`, as `List` reports them). It is
   judged under the server's lock, which `start` already holds from before the fork until the terminal
   is registered (`holder/server.go:464-572`). An older holder would ignore the field, but a start goes
   to the caller's own build only (`Host.Start`, `h.key()`).
2. **Between two holders (an old and a new build), the role's intent and the strict look decide.** One
   caller holds the intent (`SET NX`, `BeginSwap`, `bus/swaplog.go:150`). Every starter that sets
   `sole` first takes the strict look below, the ones that take the intent while they hold it. Two
   starters on the same build meet in one holder, where rule 1 holds without the intent.

Every starter of a role, from `git grep -n 'termhost\.Spec{' -- '*.go' ':!*_test.go'` at `71d55e5a4`:

| Starter | The intent | `sole` |
|---|---|---|
| `holderdrain/drain.go:239` | takes it; owned from D1 (D.5) | yes |
| `cmd/agentbus/pop.go:34` | today neither the intent nor a live terminal is checked. **D1: takes it** | yes |
| `internal/dispatchsvc/autopop.go:61` | takes it, in its fenced begin (`bus/autopop.go:203`) | yes; a refusal ends the attempt as "already running", not as one of the two failures that stop auto-pop |
| `internal/dispatchsvc/selfrepairact.go:350` | takes it (`bus/selfrepair.go:16-23`) | yes |
| `cmd/agentbus/upteam.go:108` | skips a role with one, but **starts it when the intent cannot be read** (`:76`) | yes; a refusal reads "running" |
| `cmd/agentbus/initstart.go:145` | no; it runs only at a project's first start | yes |
| `cmd/agentbus/reload.go:103`, `swap.go:92` | take it (`reload.go:276`, `swap.go:241`) | **no** |
| `termhost/contract/contract.go` (2 hits) | test support, excluded | |

`reload` and `swap` do not set it: they have already seen the old client end, and its terminal may
still read alive for a moment (its launcher's exit) [inferred]. A refusal there would leave the role
stopped. They hold the intent, so no other starter in this table that takes it can run beside them.

- **`pop`, in order:** take the intent (a new kind, `pop`, with a nonce and a begin and an end entry
  in the ledger, as auto-pop's), the strict look, the start with `sole`, then end its own intent, whatever
  the holder answered. It refuses when another holds the intent, when the role has a live terminal on
  any holder of the project, and when either is unknown or cannot be read. It names the terminal and
  `agentbus attach <role>`. No flag overrides it. The dispatcher's relayed pop runs the same function.
- **"No live terminal" is a positive answer, never an empty list.** `Host.List` leaves out a holder
  that does not answer and returns no error (`holder/host.go:169-191`), so an empty list also means
  "one was silent". On dev, `up` (`upteam.go:43`), `init` (`initstart.go:138`) and auto-pop
  (`autopop.go:45`) decide on that list: with the role's holder hung, each starts a second client.
  Self-repair does too (`serviceRepairHost`, `selfrepairchore.go:509-523`: it means a silent holder to be
  a hold, but gets no error), though only after it judged the role's process dead. Every
  starter with `sole` uses one strict look instead (new, in `holder/host.go`; `Holders`, `:373`, is near
  but counts terminals without their roles). Unknown means the role is not started: `up` says so for
  each role and starts none; auto-pop and self-repair wait for their next pass and count no failure. For each socket file: refused
  or absent means no holder is there; a timeout or an error means **unknown**. Probed on a throwaway
  socket: a dead listener's file gives `ECONNREFUSED`, a silent one connects and times out. So a
  crashed holder's leftover file never blocks `pop`, and a hung holder always does.
- **A silent holder is named, with the way out,** since it blocks every start above, the recovery `pop`
  too: its unit
  (`HolderUnitName`, from the key in the socket's name), the PID the service manager gives for it, and
  the command that ends it (`systemctl --user stop <unit>`, or launchctl's). The text says that this
  ends every agent still in that holder, and lists those last seen there. The person runs it; no tool does.
- **Recovery command:** `relaunch.RecoveryHint` is split. `RecoveryCommand` is the exact
  `agentbus --project <p> pop <role> [--profile …] [--resume …]`; `RecoveryHint` keeps its text and
  its callers. The drain prints `RecoveryCommand`, and only when the strict look finds no live terminal
  of the agent; otherwise it prints `attach`.

**Not covered**, each said in the operator note: a person who starts a client by hand outside the
holder; two agentbus builds that start one role at the same moment when one of them is `up` or `init`,
which take no intent; an agentbus older than D1 that still runs (D.3 step 4 replaces the dispatcher before any
close); a client that outlives a crashed holder (its cgroup or its
recorded groups end it, `holder/pgids.go:16-21`, but whether one in its own systemd scope always ends
was not checked: D1's author tests it). A drain killed with SIGKILL after the close leaves the
agent stopped (none, not two) until self-repair, if on, or the recovery command. The next drain
reads the last run's file and prints that command first, rebuilt as D.7 says.

### D.7 Progress, stopping, the table

- One line per agent, in plain words: `waiting: working`, `moving`, `moved`, `moved on the second
  try`, `left: <why>`, `failed: run <command>`.
- **Stopping:** SIGINT, SIGTERM and SIGHUP are caught. A move past its close is finished; then the
  drain ends: "stopped: 3 moved, 2 keep their old terminal", exit 3 (0 when none is left).
- **When only agents that waiting cannot free remain** (background unreadable, no session, not
  proved in its terminal, strays): the drain ends, exit 3, with the command for each. Before that, the
  agents with no other obstacle than unreadable background work, no conversation to resume, or both,
  get one question (§Q3 and §Q4, A). It has a line for each agent, with what is true of it, then the
  question:
  `codex: its background work cannot be read; its conversation cannot be resumed: it starts a new one`,
  `docs: its background work cannot be read`, `Move them too? y/N`.
  - It is asked once per drain, only when stdin and stdout are a terminal. Enter, Ctrl-C and end of
    input mean no.
  - A yes covers the terminals it listed, by id, and nothing else. It sets today's
    `IgnoreUnknownBackground` for them (`holderdrain/drain.go:75-79`), **not** `IgnoreBackground`: an
    agent whose work is known to run is still waited for. Each goes through D.4 whole, so one that
    started to work in the meantime is waited for too.
  - With no terminal, nothing is asked: the drain ends, exit 3, and `drain.ndjson` holds the list.
    busmon shows the same question from it. Its yes, and the command printed otherwise, is
    `agentbus holder drain <p> --unknown-background <agent>=<terminal id>[,…]
    --new-conversation <agent>=<terminal id>[,…]`: the same rule, for those terminals. Each flag is the
    yes to one thing, so an agent with both obstacles is in both, and one listed for its background
    alone is never moved without its conversation: if that is lost since, it is listed again. The id is required, so the yes keeps covering what was listed: a terminal
    replaced since is not moved on it, and is listed again. Both flags are a person's (D.8), are refused with `--approved` and `--ask`, and do not
    exist on the relay (`bus/hostop.go` carries `IgnoreBackground` alone, refused there already).
- **Terminal output:** on a terminal, each line ends with "erase to end of line" and the last is
  followed by "erase below"; piped output has no escape. This is item D6.
- Each change is also one JSON line in `drain.ndjson` (0600, the project's state directory),
  rewritten at each run. busmon reads it, and so does the next drain.
- **That file is never trusted.** Every agent runs as the same user and can write it, so it holds no
  command and none is printed from it. It stores role, profile and session. A reader checks them
  (`ValidName`, `ValidSessionID`), drops a line that fails, and rebuilds the command with
  `RecoveryCommand`, only after the strict look finds no live terminal of that role. All text drawn
  from it, in the terminal and in busmon, goes through a control-character filter (busmon's
  `Preview`, `cells.go:43`). What a forged line can still do: show a well-formed `pop` of a role of this
  project, or a false progress line.
- `--json`'s report gains `retried` and `command`; nothing is removed.
- **No promise that it ends:** an agent that always has work is waited for as long as the drain
  runs. The dispatcher still wakes agents during a drain. Ctrl-C is always safe.

### D.8 Who may run it

`agentcaller.Refuse` (`internal/agentcaller/agentcaller.go:86`) replaces the drain's own test, and
the `AGENTBUS_TERM_ID` test stays. It is defence in depth, not a boundary: that package says so of
itself, and any process of the same local user can already close a terminal through the socket.

| Caller | Result | Proven by | Who can forge it |
|---|---|---|---|
| the person's shell | allowed | no agent among its ancestors, no agent variable | a process of the same user, detached from its agent |
| busmon, on the person's press | allowed | the same test, in busmon and again in its child | the same |
| an agent (any role, master included) | refused | `AGENT_BUS_AGENT`, or a registered agent's pid and start among its ancestors, or **a holder of this host among its ancestors** (new) | unsetting the variables alone no longer works |
| the dispatcher's relay (`HostDrain`) | refused | the sender is set as the agent (`getenvAs`, `hostrun.go:109-122`) | no one: it is always set |
| the updater, opening its ask (`--ask`) | allowed: it closes nothing | unchanged | an agent can open the ask; only the person's typed yes acts on it |
| the updater (`--approved`) | allowed for one pass | the person's typed yes (`DrainApproved`), unchanged | not an agent: `drainyes:*` is person-only (`bus/acl.go:57`) |

**Why the holder test:** `agentcaller.Ancestor` skips an agent with no verified pid (`s.PID == 0`), so
one just popped, before its first status, passes `Refuse` once it unsets its variables. Its holder is
still its ancestor, and on Linux stays so even for a detached process: the holder is a subreaper
(`holder/reap_linux.go:16`). **A holder's PID comes from the kernel**, as the peer of its socket
(`holder.PeerOf`), not from `Describe`: a silent holder gives no answer there, and an older build's
says 0 (security's N4). Probed: a listener stopped with SIGSTOP still takes the connection, and the
peer is its PID. A socket that refuses the connection has no holder; one whose peer cannot be read
refuses the drain, exit 2, as an ancestry that cannot be read does. macOS has no subreaper: a
detached process escapes there.

**Inputs an agent can write, and what forging each one gives:**

| Input | Read by | Forged |
|---|---|---|
| `drain.ndjson` | the next drain, busmon | D.7: no command of its own is ever printed |
| the dispatcher's service record (`ready`, its build) | D.3 step 4 | the PID must be the unit's process (D.3 step 4). A false build name lets the drain go on beside an old dispatcher: later pops land on the old holder and need another drain; never two processes |
| `{p}:agents` | `skipWhy`, the ancestry | an agent can look idle early, or never idle; the same-process re-check and the holder's own screen reading stay |
| `{p}:resume` | D.4 step 1, `RecoveryCommand` | another valid session id of that client |
| the intent | D.5 | the drain refuses to move that role, or stops |

Broker users (`bus.ACLRoles`: admin, master, dispatcher, agent, busmon, ping, observer, concierge)
decide nothing here: the drain adds **no key**, and its intent key is one agents may already write.

### D.9 busmon's action

- **`/drain`** in the palette, and a click on the existing "holder draining" notice (`now_shell.go:60-73`),
  whose hint becomes `/drain`. Both open busmon's one yes/no dialog (`confirm_dialog.go`): each agent
  on an older build, the target build, the command. No starts nothing. With no agent on an older build
  there is no dialog: one line says so. In a busmon that an agent runs, D.8's refusal is shown instead.
- **Yes** starts `agentbus holder drain <p>` in a session of its own, as `realSleepRunner` does
  (`sleep.go:293-320`), so closing busmon does not stop it. busmon draws `drain.ndjson` while it runs:
  a line per agent in D.7's words (`coder: waiting: …`), then its last line.
- **The last question.** Once the drain that busmon started has ended and its list is not empty, the same
  dialog shows it: a line per agent, with its terminal's id and what D.7 says of it. Those lines are
  exactly the pairs the yes passes to `--unknown-background` and `--new-conversation`: a pair whose
  agent (`ValidName`) or id (a build key, `/t`, a number: one parser, the flag's own) is not well
  formed is dropped, not shown and not passed (security's N2). A forged pair that is well formed moves
  nobody: the drain wants that agent in that terminal (D.7).
- **A drain started in a shell** is drawn the same way. Its last question is answered there: busmon
  says `the drain waits for your answer in the shell where it runs`, and opens no dialog.
- **A busmon on another machine** (no holder of the project answers here) shows the command to run,
  and opens no dialog.

### D.10 Steps

| Step | Content | Files |
|---|---|---|
| D1 | `sole` and the strict look; the `Check` frame; `pop` takes the intent and refuses; the owned intent (renew, end); `RecoveryCommand` | `holder/server.go`, `wire.go`, `host.go`, `termhost/`, `bus/swap.go`, `bus/swaplog.go`, `cmd/agentbus/pop.go`, `upteam.go`, `initstart.go`, `internal/dispatchsvc/autopop.go`, `selfrepairact.go`, `relaunch/choice.go` |
| D2 | the loop, one agent, the retry, the signals, the output, the caller, D.3, the last question | `holderdrain/`, `cmd/agentbus/holderdrain.go`, `servicestale.go` (the unit's process, D.3 step 4), `commands.go` (the flags) |
| D3 | busmon's action | `cmd/busmon/` (palette, notice, one new view), goldens |

`sole`, `pop`'s refusals and the owned intent stand alone: D1 is worth merging even if D2 waits.

## E. The lsp badge (two PRs)

1. **E1, the relay says "indexing".** Today it tells gopls it takes no progress
   (`"workDoneProgress": false`, `codeintel/lsp.go:186`), so nobody knows.
   - Set it true and read `$/progress`, which the relay does not do today (`git grep -i progress --
     codeintel` at the base: only this line and the reply to `window/workDoneProgress/create`,
     `lsp.go:109`). A backend is `starting` until `initialized`, `indexing` while a progress token is
     open, else `ready`.
   - `HelperBackend` gains `phase`: `starting`, `indexing`, `ready`, or absent. An older record has none
     and reads `ready`, as now. `Valid` refuses any other word.
   - A backend is in the record from the start of its process, not from the end of the handshake
     (today `Pool.get` lists it once `start` has returned, `codeintel/backend.go:293-308`). The end of a token that never began changes
     nothing.
   - A backend that ends by itself leaves the record at once. Today the pool reports a start, a refused
     start, an idle stop and a memory kill (`backend.go:196,222,540`, `memory.go:171`), so a server that
     died stays in the record until the next call: one that died while it indexed would leave the badge
     yellow for as long.
   - The record is written when a phase changes, not at each report: gopls sends many per second.
   - Files: `codeintel/lsp.go`, `backend.go`, `poolstate.go`, `bus/helpers.go`,
     `cmd/agentbus/codeintelcmd.go`.
2. **E2, the badge.** `lsp go`, one abbreviation per language, from a table in `codeintel` keyed by
   pinned server (`gopls` → `go`). A test fails when a pinned server has no entry, so a language
   shows only once the relay can launch it.

A **live relay record** is one busmon keeps for an agent of the project (its role is in
`code_intel.roles`, `poll.go:214`) and whose state is not `off`: an agent that ended well is not an
error here, though its own row says `no relay`. The first row that holds is shown:

| Shown | When |
|---|---|
| hidden | `code_intel.enabled` is off |
| red | a live record with an error, unreadable or stale (`codeIntelLook`'s rules, `codeintel_cell.go:72-101`) |
| yellow | a backend `starting` or `indexing` |
| green | a backend `ready` |
| dim | a live record, no backend, the server installed: it starts at the next call |
| `lsp off`, dim | no live record, or the server is not installed (its file is not in the pins' folder; busmon does not hash it) |

- No colour: `lsp go:ok`, `go:idx`, `go:err`, `go:idle`.
- The badge takes only free room: at every width the rest of the header is what it is without it.
- Hover or click: one line per backend, with the server, its version (from the pins), its worktree and
  its state; the error when it is red. The worktree and the error are an agent's text: `helperShow`, as
  on the agent's page.
- Files: `cmd/busmon/header.go`, `header_hover.go`, `queue_strip.go` (the hit), goldens.

## F. The merge card leaves at once

### F.1 Why it stays

`m`, then the typed yes, writes the proof and wakes master (`bus/mergeapproval.go:110-156`). busmon
then only flashes (`gotMergeYes`). The row leaves once master has merged **and** a queue pass has
read the forge: a pass every 5 min (`mergequeuechore.go:35`), or within 5 s of a due mark. Only
`deliver`, and busmon while the person looks at a merge page or popup, write that mark. Nothing
remembers the yes, so `m` opens the dialog again and a second yes can be sent.

### F.2 The rule

1. **On the yes, the card leaves For you at once** and is drawn in Merge (A.1) as
   `merging · yes 12s ago`. The header count drops with it.
2. **`m` on it is refused**: "your yes is with master since 12s". This holds in every busmon and
   after a restart, so it is a record on the bus.
3. **It leaves the Board within about 40 s of the merge:** while such a card is listed, busmon marks
   the queue due every 30 s (`mergeLooking`, `merge_said.go:55`, also true for it).
4. **It comes back to For you** when the queue says the PR is not mergeable, or 10 min after the yes,
   in the busmon that sent the yes as in any other.
   The yes may still be good then: `MergeApproved` accepts it for `merge.approval_max` (30 min by
   default, up to 24 h), so the card never calls it void. It reads `not merged yet · your yes holds
   until 14:32`, and after that time `your yes has ended · m to give it again`. busmon reads the setting,
   which is the person's alone (`config/keys.go:347`). The card may cut these words; the inspector has them
   whole. A PR that is not mergeable once its yes has ended is an ordinary row again: in Merge, with its
   reason (A.1), since `m` would be refused. A new head is another row and needs its own yes,
   as today.

### F.3 The record

`{p}:mergequeue:asked`, a hash like `mergequeue:said` (`bus/mergesaid.go`): field `<n>@<head>`, value
`<person>|<Redis TIME ms>`. `TypedMergeApproval` and `TypedGuardrailMergeApproval` write it after the
proof and the reply. A failed write changes only what is drawn: the yes stands, and the flash says that
it went to master and that its card is not marked for another busmon or a restart. A record is kept 25 h, `merge.approval_max`'s
24 h at most and a margin.

**It is a display fact, never a proof.** `MergeApproved` does not read it: the proof stays
`mergeyes:*`, with its nonce, its single use and `merge.approval_max` (30 min). Two quick `m`:

| Who | Can write `asked` | Effect if forged |
|---|---|---|
| busmon, admin | yes | none beyond their own yes |
| master, dispatcher, agent, observer, ping, concierge, a reviewer's user | no: added to `aclPersonOnly` (`bus/acl.go:57`) | with the broker ACL off, anyone, and busmon ignores the record; never a merge |

- A record is ignored when its time is in the future (a bare `now - at < limit`, as in `MergeSaid`,
  `bus/mergesaid.go:95`, would hold it for as long as its writer likes), and when `MergeACLEnforced`
  (`bus/mergeapproval.go:165`) does not pass: anyone could then have written it. No yes can be given
  in that case either: `TypedMergeApproval` refuses first.
- **busmon asks `MergeACLEnforced` only while `asked` has an entry, and keeps its answer for 5 min**
  (security's N5). Each call tries a login as the default user with every password this host knows
  (`bus/mergeapproval.go:165-215`), and the broker logs each refusal: once per refresh would push real
  denials out of its capped ACL log.
- **The busmon that sent the yes adds it to what it reads,** from the moment the dialog sends and for the
  same 10 min: its card moves and `m` is refused before the record is read back, and also when it could
  not be written. It is for that PR at that head, as the record is: a new head is back in For you. If the
  yes itself is refused, that memory goes and the card stays. It is added at each of
  the two places that replace the snapshot, a poll and the live tail (`tea_model.go`): missed in one, the
  card is back in For you at the next poll (seen on a prototype).
- Two busmons that send in the same second each write a yes, and so does a second `m` after a card
  came back. `MergeApproved` judges by the last queue pass (`mergeableAt`), so until the next pass it
  can accept the second one too. The PR is already merged then and both name one head: master finds
  nothing left to merge. No unapproved commit can pass, which is what the yes protects.

### F.4 Steps

- **F1:** `bus/mergeapproval.go`, a new `bus/mergeasked.go`, `bus/acl.go`, `bus/keykinds.go` (a runtime
  key, as `mergequeue:said`) and `bus/testdata/acl-inventory.json`. busmon's own user already holds every key (`~*`), so it writes this
  one at once. The other users are refused it before and after: their rules list each allowed kind, so a
  new one is closed to them, and `aclPersonOnly` keeps the next sync from opening it. No `acl sync` is needed.
- **F2:** `cmd/busmon/merge_keys.go`, `merge_said.go`, `mergequeue.go`, `board_model.go`, goldens. Its
  own unit test, with a set clock: the busmon that sent a yes forgets it after the same 10 min (an
  acceptance test would have to wait them).

## O. Order: four lanes that share no file

Lane X is `cmd/busmon` with its goldens: one open PR at a time, r3's rule. The others may run beside
it, and beside each other: **H** (`holder/`, `holderdrain/`, `bus/swap.go`, `swaplog.go`,
`relaunch/`, `internal/dispatchsvc/`, `cmd/agentbus/pop.go`, `upteam.go`, `initstart.go`, `holderdrain.go`), **M** (`bus/merge*.go`, `bus/acl.go` and its inventory),
**L** (`codeintel/`, `bus/helpers.go`, `cmd/agentbus/codeintelcmd.go`).

| Lane X, in order | Needs | Beside it |
|---|---|---|
| r3 PR 7's scroll follow-up (PR 7 is merged, #1294) | its amended acceptance test | **D1**, then **D2** (H) |
| **A** | its acceptance tests | **F1** (M) |
| checkpoint: a screenshot to the person | A | **E1** (L) |
| **B** | the checkpoint | |
| **C** | B | |
| **F2** | F1, A (the Merge column) | |
| **D3** | D2 | |
| checkpoint: the person runs a real drain | D3 | |
| **E2** | E1 | |
| r3 PR 8, 9, 10, 11, as planned | | |

- A to E goes before r3 PR 8 because the person asked for these fixes on what they use today, and C
  touches the chat files PR 8 restyles: C first means PR 8 restyles the final behaviour.
- D2 can be used from a shell before D3 exists.
- This work adds no key: Enter, `m`, `u` and Esc keep their bindings. `/drain` is a palette row.
- Reviews: D1, D2 and F1 by foureyes and security. Any PR whose acceptance tests change is a
  guardrail change, the person's typed word.

## T. Acceptance tests

Written by the architect on their own branch, merged before each coder starts.
Busmon's run as r3's do (`tests/acceptance/busmon`), named `drA`, `drB`, `drC`, `drE`, `drF`
in `knownPRs` (`landed_test.go:31`). The drain's are a new package, `tests/acceptance/holderdrain`: the built `agentbus`,
two real holders of two builds, `agentbus fake-client`, the disposable broker. Its gate is its own, one name per step
(`drD1`, `drD2`, `drD3`), listed in `holderdrain/testdata/acceptance-landed`.

- **A:** a property over random boards: between two entries, exactly one row without `▌`; selecting
  each card in turn changes no cell outside its own rows and spacers; line 1 is an id or an agent's
  name, then an age. The five columns in order. "↓ n more" equals the cards not drawn. No state word
  twice in the inspector. Bars filled to 1, 3 and 8: no cell changes in 2 s, each filled cell is a darker
  green than the one before it and the same as that step's in another bar, in both themes, and
  no lighter in 256 colours; one green in 16 colours; none, and the same glyphs, under `NO_COLOR`.
- **B:** in every column a click only selects, on the preselected card too; one on `◆ prompt` opens the
  terminal for each of the three waits (seen, declared, retro), on the mark's first and last cell; one
  on `◆ ask` opens the chat at that question, not at another open one, and so does one on master's
  `◆ answer`; one on `◆ merge` selects.
- **C:** a report between two agents, its author waiting: count 0. One to the person: `✉ 1`. A click
  opens the chat at the oldest unread and sets no filter. The filter's `×` clears it. A folded
  report on screen in the chat still counts, also when it is master's last entry; unfolded by a click
  or by Enter, it no longer does, also when it is the first of its day.
- **D**, each on a running drain; after every one, **the number of live client processes per agent
  never exceeded 1**, sampled every 50 ms:
  - two `pop`s of one role at once, `pop` beside auto-pop, `pop` beside `up`: one process, the others
    refused or "running";
  - a relayed `reload` under way when the drain starts: the dispatcher is restarted only once it ended;
  - no new holder: it is started, then the agents move; it cannot start: nothing is closed;
  - the dispatcher on the old build: it is restarted, no agent's process changes, then the agents
    move and an agent popped now lands on the new holder; a restart that fails: nothing is closed and
    the output says the dispatcher is down; a stopped unit stays stopped;
  - the last question: Enter leaves the agent where it is; `y` moves the listed one, not one whose
    background work runs; without a terminal nothing is asked, exit 3, and the printed command, run
    as printed, moves it;
  - `Check` refused: the old terminal is alive and the drain stopped; `Check` from inside an agent's
    terminal: refused; `List` answers while a `Check` waits;
  - the first start fails: moved on the second try; both fail: the printed command, run as printed,
    brings the agent back with its session; the others kept their terminals;
  - the start's answer is lost after the program started: one process;
  - the same, and the holder is then silent, for good or for that look alone: the drain stops with no
    second start;
  - `pop`, `up` and auto-pop with a silent holder: nothing started, its unit, PID and stop command
    named; with a crashed holder's leftover socket: started;
  - alive but unproved: not closed, `attach` printed, no `pop`;
  - a working agent moves once idle, with the command run once; one that begins a turn or a background
    task while the new holder checks its launch: not closed, waited for;
  - `pop <role>` during a move, and on a running role: refused;
  - SIGINT between the close and the start: the move finishes;
  - the intent taken by another after expiry is not deleted by the drain; a renewal that fails during
    the proof wait: no second start, `attach` printed;
  - a forged line in `drain.ndjson` (a command, an escape sequence, an invalid role): none of its text
    is printed;
  - the listed terminal of a `--unknown-background` replaced since: not moved;
  - no resume record: left where it is; moved as a new conversation on the yes that says so, and on no
    other (`--unknown-background` alone, `--new-conversation`
    alone, or either for a terminal replaced since); D2's author tests a client that is
    not `ResumeVerified`, which the fake client is not;
  - run under an agent with its variables unset: refused; the same for one just popped, with no
    status yet;
  - piped output holds no escape.
- **E:** the built relay with a language server the test drives: starting before its `initialized`,
  indexing while one of its tokens is open, else ready; a server that dies leaves no phase; reports are
  no write. Each row of the badge table, in colour and without, as the record changes; a server with no
  table entry fails; at each width the header is the one without the badge.
- **F1:** the yes and the guardrail yes each write the record, dated by the broker; every broker user but
  busmon's and admin's is refused it; a forged `asked` alone does not make `MergeApproved` pass.
- **F2,** on a broker with the project's ACL: the yes: the card is in Merge on the next frames and the
  count drops, in a second busmon and in one started later too; `m` again sends nothing; the queue is
  marked due while the card is listed; the PR leaves the queue: the card goes; not mergeable, or
  10 min: back in For you, saying until when the yes holds, then that it has ended; a record dated in
  the future, of another head or that cannot be read, or with the ACL off: ignored; a record
  that could not be written, and a yes that was refused: the sender's card stays where it belongs when the
  queue is read again; the broker sees no
  refused login before there is a record, and one check's worth after.

## Q. The person's answers (2026-12-22, ask `1797950654351-0`)

1. **Reading a report in the chat (C):** A. It is read once unfolded or opened; one merely on screen
   stays unread. This replaces their choice of 2026-12-20 (only `m` marks a report read). Refused: B,
   everything shown is read; C, `m` only.
2. **A dispatcher still on the old build (D):** A. The drain restarts it and says so. Refused: B, stop
   and print the command.
3. **Agents whose background work cannot be read (D):** A. The drain asks once at the end. Codex,
   Grok, Kimi and agy have no source for it (`authoritative = []` in `agentstate/clients/*.toml`), so
   waiting does not help. Refused: B, end and print the command.
4. **Agents whose conversation cannot be resumed (D)** (ask `1797959441710-0`): A. That same question
   says that the agent starts a new conversation, and a yes moves it. Refused: B, never move it and
   print the command; C, first make Codex's conversation resumable.

## Out of scope

- The automatic drain (`holder-drain-auto`), and any drain started by an agent or a timer.
- `reload` and `swap` moving to the owned end of the intent (D.5); `up`'s start when the intent
  cannot be read (D.6); a dispatcher that finishes a replacement under way before it exits (D.3 step
  4). All three are follow-ups for master to plan.
- Language servers other than gopls.
