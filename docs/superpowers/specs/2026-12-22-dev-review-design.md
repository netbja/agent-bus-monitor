# The person's review of dev, 2026-12-22: Board, For you, envelope, holder drain, lsp badge, merge card

- Status: **r2, for review** (security reviews §D and §F). The person answered §Q on 2026-12-22, A
  to all three (ask `1797950654351-0`); their answers are in C.4, D.3 and D.7.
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
   `boardClip` count an entry with its spacer, so a spacer is never what "↓ n more" counts.
2. **The selected card's frame** is drawn on the spacer above (top border), the card's two lines
   (sides, replacing the `▌`) and the spacer below (bottom border). Selecting moves no cell of any
   other card. Nothing is drawn over the title or the age.
3. **Line 1** is the task id and the age. A row with no task is an agent's: its name. A merge row
   with no task is `PR <n>`. `Row.Subject` is never drawn on a card; the inspector has it.
4. **Inspector:**
   - Blocked, or stale over 48 h (`cardStale`): "What blocks", then "What to do".
   - In progress with a progress record: its 8 steps, then "What to do" when a key applies.
   - Any other card: "What to do" alone, when a key applies.
   - A state word is drawn once. `cardText` builds "state · detail" (`board_view.go:262-275`): when
     the detail is the state word again, only the state is drawn ("working · working").
5. **Columns:** For you, In progress, Review, Merge, Blocked, then Done on `d`. An empty column is
   narrow, not hidden (r3's rule, kept).
   - **Merge** holds what is approved and does not need the person: stage `placeMerge` with no item
     for them (a rebase or CI pending), and a merge they have said yes to (§F).
   - A PR that needs their `m` stays in For you (their answer to r3 §6 Q1).

### A.2 Files and tests

- `cmd/busmon/board_model.go` (`placeCol`), `board_view.go`, `board_todo.go`, goldens.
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
- Two cells act at once: `◆ prompt` opens that agent's terminal, `◆ answer` opens the chat at that
  question. The hit area is the mark's own cells, on line 2.
- Enter is unchanged (`boardEnter`).
- A group's line still folds on a click (r3 §1.1).
- Files: `board_view.go` (`boardClick`, `boardAt` returns the mark hit). Tests: §T.

## C. Envelope and Activity (one PR)

1. **Text:** `✉ 2` in every tier and icon set. The no-Nerd-Font set uses the same U+2709; the ASCII
   fallback also has one space.
2. **Count:** entries addressed to the person by their own fields, unread: `personEntry` or
   `reportToPerson`. `classifyWaits` stops feeding `unread.forPerson`. The waiting agent still shows
   in For you from its own state, so nothing the person must act on is lost.
3. **Click, and `u`:** opens the chat on the sender of the oldest unread entry (master in the usual
   case), scrolled to it. The next click goes to the next unread. With none: the flash "nothing
   unread", as today.
4. **Reading** (§Q1, A): a plain message shown in the open chat is read, as today
   (`chatReadShown`). A report is read once it is unfolded in the chat (`chatOpenReport`,
   `chat_report.go:163`) or its page is opened. One merely on screen, folded, stays unread. `m` still
   marks one read without opening it. Opening one from Activity already marks it read
   (`tea_expand.go:61-65`). This replaces chat-v3 Q1's "unfolding never marks a report read", which
   is also stated in `chat_keys.go:45` (the help's text), `chat_report.go:20`, `chat.go:371` and
   `docs/operator-notes.d/chat-v3-c3.md`: C corrects all four, and its tests.
5. **Filter:** the envelope never sets one. While any filter is on, Activity's title shows
   `filter: <text>  ×` in the accent role. A click on it, or Esc in Activity with no page or window
   open, clears it. Esc is bound globally as "back" (`keys.go:352`) and does nothing on that tab
   today; `TestNoKeyCollisionPerMode` (`reply_key_r_test.go:69`) covers the binding.
- Files: `queue_strip.go`, `unread.go`, `tea_update.go`, `chat.go`, `chat_report.go`, `chat_keys.go`,
  `activity.go`, the note above, goldens.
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
   the unit's new PID that names this build. No agent
   is touched; wakes pause meanwhile. Step 3 comes first, so the new dispatcher finds its holder
   answering. Four cases:
   - its unit is stopped: left stopped. It starts nothing now, and starts on this build later;
   - the restart stops it and cannot start it again (`servicecmd.go:285-304` does one, then the
     other): the drain ends and says that **the dispatcher is down**, with
     `agentbus --project <p> service start dispatch`;
   - the lease is held but this host has no active dispatch unit (started by hand, or on another
     host): the lease is a bare token (`bus/dispatchkeys.go:162-170`), so its build is unknown and the
     drain cannot restart it. It ends: "a dispatcher runs outside this host's services: stop it, then
     run the drain again", with the host and PID of the last service record when there is one;
   - only this project's dispatcher is restarted, never another project's or the conductor.
5. `inventory`, as today, and this build's socket must be among those that answer.

### D.4 One agent

The loop takes the first agent, by name, that can move now. Working, person active, a typed line,
background work running and "busy" are waited for, looked at again every 10 s. Then:

1. Today's checks (`skipWhy`), plus: a resume record with a session, on a client whose resume is
   verified (`rolecfg.ResumeVerified`). Without one the agent is **left**, never moved: "no session
   to resume: moving it would lose its conversation".
2. The intent, with a nonce (`SwapIntent.Nonce` exists), held as D.5 says.
3. A wake being typed is waited out, as today.
4. The same idle process, re-checked, as today.
5. **Check:** the new holder proves it can start this exact launch. A new frame, `Check`, carries
   `Start`'s fields. The holder resolves the launch (`TemplateLaunch.Command`), verifies that the
   launcher is executable and the directory exists, then starts `env true` through the same path as
   `start` (its pty, and its cgroup or scope), and answers once it exited 0, within 5 s. It
   registers no terminal and gives no identity. Both ends are the same build, so no older holder
   ever gets this frame. **Refused or unanswered: nothing is closed and the drain stops.**
6. Renew the intent, then close the old terminal. The holder answers only once the program ended
   (`holder/host.go:193-207`). An error here: nothing is started, the drain stops.
7. Start, then the proof, as today. On a failure:

| What is known | Then |
|---|---|
| the holder refused, or the new program ended before its proof | start again, **once** |
| no answer to the start | the strict look (D.6) at the new holder. A live terminal of this agent: go to the proof. None: start again, once. Unknown: stop, no second start |
| the new program is **alive** but not proved after 3 min | never closed, never started again: stop, and say `agentbus attach <agent>`. It may wait at a login or a trust question |
| the second start fails | stop, and print the recovery command (D.6) |

A stop leaves every other agent in its old terminal.

**Rejected: a held start** (the new terminal created first, its program waiting for a "go" until the
old one ends). It would put one more program between the holder and every client, inside the cgroup
and fence path, to cover the seconds between steps 5 and 7. The one retry covers those already.

### D.5 The intent, held for the whole move

- `bus/swap.go` gains a renew and an end that act only while the stored value is the caller's own
  (compare, then `PEXPIRE` or `DEL`, in one script).
- The drain renews every 60 s, and **a successful renewal comes right before the close and right
  before each start**. A failed one before the close: nothing is closed. After the close: nothing is
  started, and the recovery command is printed.
- `reload` and `swap` keep `EndSwap` in this work. Moving them to the new end is listed as follow-up.

### D.6 Never two live processes for one agent

**The guarantee:** the drain starts an agent only after the holder said its old program ended, and
only while it holds the role's intent.

Every starter of a role, from `git grep -n 'termhost\.Spec{' -- '*.go' ':!*_test.go'` at `71d55e5a4`:

| Starter | Respects the intent today |
|---|---|
| `holderdrain/drain.go:239` | takes it |
| `cmd/agentbus/reload.go:103`, `swap.go:92` | take it (`reload.go:276`, `swap.go:241`) |
| `internal/dispatchsvc/selfrepairact.go:350` | takes it (`bus/selfrepair.go:16-23`) |
| `internal/dispatchsvc/autopop.go:61` | takes it, in its fenced begin (`bus/autopop.go:203`) |
| `cmd/agentbus/upteam.go:108` | skips a role with one, but **starts it when the intent cannot be read** (`:76`) |
| `cmd/agentbus/initstart.go:145` | no; it checks for a live terminal, and runs only at a project's first start |
| `cmd/agentbus/pop.go:34` | **no**, and no check for a live terminal |
| `termhost/contract/contract.go` (2 hits) | test support, excluded |

- **"No live terminal" is a positive answer, never an empty list.** `Host.List` leaves out a holder
  that does not answer and returns no error (`holder/host.go:169-191`), so an empty list also means
  "one was silent". `pop` and the retry of D.4 use one strict look instead (new, in `holder/host.go`;
  `Holders`, `:373`, is near but counts terminals without their roles). For each socket file: refused
  or absent means no holder is there; a timeout or an error means **unknown**. Probed on a throwaway
  socket: a dead listener's file gives `ECONNREFUSED`, a silent one connects and times out. So a
  crashed holder's leftover file never blocks `pop`, and a hung holder always does.
- **`pop` refuses** a role that has a live terminal on any holder of the project, or an intent, or
  when either is unknown (above) or cannot be read. It names the terminal and `agentbus attach <role>`. No flag overrides
  it. The dispatcher's relayed pop runs the same function.
- **Recovery command:** `relaunch.RecoveryHint` is split. `RecoveryCommand` is the exact
  `agentbus --project <p> pop <role> [--profile …] [--resume …]`; `RecoveryHint` keeps its text and
  its callers. The drain prints `RecoveryCommand`, and only when no live terminal of the agent
  exists; otherwise it prints `attach`.

**Not covered**, each said in the operator note: a person who starts a client by hand outside the
holder; `up` with the broker unreadable; a client that outlives a crashed holder (its cgroup or its
recorded groups end it, `holder/pgids.go:16-21`, but whether one in its own systemd scope always ends
was not checked: D1's author tests it). A drain killed with SIGKILL after the close leaves the
agent stopped (none, not two) until self-repair, if on, or the recovery command. The next drain
reads the last run's file (D.7) and prints that command first.

### D.7 Progress, stopping, the table

- One line per agent, in plain words: `waiting: working`, `moving`, `moved`, `moved on the second
  try`, `left: <why>`, `failed: run <command>`.
- **Stopping:** SIGINT, SIGTERM and SIGHUP are caught. A move past its close is finished; then the
  drain ends: "stopped: 3 moved, 2 keep their old terminal".
- **When only agents that waiting cannot free remain** (background unreadable, no session, not
  proved in its terminal, strays): the drain ends, exit 3, with the command for each. Before that, the
  agents whose **only** obstacle is unreadable background work get one question (§Q3, A):
  `codex, kimi: background work cannot be read. Move them too? y/N`.
  - It is asked once per drain, only when stdin and stdout are a terminal. Enter, Ctrl-C and end of
    input mean no.
  - A yes covers the terminals it listed, by id, and nothing else. It sets today's
    `IgnoreUnknownBackground` for them (`holderdrain/drain.go:75-79`), **not** `IgnoreBackground`: an
    agent whose work is known to run is still waited for. Each goes through D.4 whole, so one that
    started to work in the meantime is waited for too.
  - With no terminal, nothing is asked: the drain ends, exit 3, and `drain.ndjson` holds the list.
    busmon shows the same question from it. Its yes, and the command printed otherwise, is
    `agentbus holder drain <p> --unknown-background <agent>[,<agent>]`: the same rule, for the named
    agents. The flag is a person's (D.8), is refused with `--approved` and `--ask`, and does not
    exist on the relay (`bus/hostop.go` carries `IgnoreBackground` alone, refused there already).
- **Terminal output:** on a terminal, each line ends with "erase to end of line" and the last is
  followed by "erase below"; piped output has no escape. This is item D6.
- Each change is also one JSON line in `drain.ndjson` (0600, the project's state directory),
  rewritten at each run. busmon reads it, and so does the next drain.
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
| an agent (any role, master included) | refused | `AGENT_BUS_AGENT`, or a registered agent's pid and start among its ancestors | unsetting the variable alone no longer works |
| the dispatcher's relay (`HostDrain`) | refused | the sender is set as the agent (`getenvAs`, `hostrun.go:109-122`) | no one: it is always set |
| the updater (`--approved`) | allowed for one pass | the person's typed yes (`DrainApproved`), unchanged | not an agent: `drainyes:*` is person-only (`bus/acl.go:57`) |

Broker users (`bus.ACLRoles`: admin, master, dispatcher, agent, busmon, ping, observer, concierge)
decide nothing here: the drain adds **no key**, and its intent key is one agents may already write.

### D.9 busmon's action

- `/drain` in the palette, and the same action on the existing "holder draining" notice
  (`now_shell.go:60-73`). A dialog names the agents and the target build; the person confirms.
- busmon starts `agentbus holder drain <p>` in its own session (so closing busmon does not stop it),
  and draws `drain.ndjson`. A drain started in a shell is drawn the same way, and its last question
  is then answered in that shell: busmon only says that it waits there.
- A busmon on another machine shows the command to run instead.

### D.10 Steps

| Step | Content | Files |
|---|---|---|
| D1 | the `Check` frame; `pop`'s refusals; the owned intent (renew, end); `RecoveryCommand` | `holder/server.go`, `wire.go`, `host.go`, `bus/swap.go`, `cmd/agentbus/pop.go`, `relaunch/choice.go` |
| D2 | the loop, one agent, the retry, the signals, the output, the caller, D.3, the last question | `holderdrain/`, `cmd/agentbus/holderdrain.go`, `commands.go` (the flag) |
| D3 | busmon's action | `cmd/busmon/` (palette, notice, one new view), goldens |

`pop`'s refusal and the owned intent stand alone: D1 is worth merging even if D2 waits.

## E. The lsp badge (two PRs)

1. **E1, the relay says "indexing".** Today it tells gopls it takes no progress
   (`"workDoneProgress": false`, `codeintel/lsp.go:186`), so nobody knows.
   - Set it true and read `$/progress`, which the relay does not do today (`git grep -i progress --
     codeintel` at the base: only this line and the reply to `window/workDoneProgress/create`,
     `lsp.go:109`). A backend is `starting` until `initialized`, `indexing` while a progress token is
     open, else `ready`.
   - `HelperBackend` gains `phase` (optional). An older record has none and reads `ready`, as now.
   - Files: `codeintel/lsp.go`, `backend.go`, `poolstate.go`, `bus/helpers.go`,
     `cmd/agentbus/codeintelcmd.go`.
2. **E2, the badge.** `lsp go`, one abbreviation per language, from a table in `codeintel` keyed by
   pinned server (`gopls` → `go`). A test fails when a pinned server has no entry, so a language
   shows only once the relay can launch it.

| Shown | When, over the project's live relay records |
|---|---|
| red | a record with an error, or stale (`codeIntelLook`'s rules, `codeintel_cell.go:72-101`) |
| yellow | else a backend `starting` or `indexing` |
| green | else a backend `ready` |
| dim | relays on, no backend: it starts at the next call |
| `lsp off`, dim | code-intel enabled, nothing installed or no relay |
| hidden | `code_intel.enabled` is off |

- No colour: `lsp go:ok`, `go:idx`, `go:err`, `go:idle`. The badge is the first to go when the
  header is narrow.
- Hover or click: server, version (from the pins), worktree, state, one line per backend.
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
4. **It comes back to For you** when the yes can no longer merge: the queue says the PR is not
   mergeable, or 10 min passed since the yes ("your yes did not merge: ask master"). A new head is
   another row and needs its own yes, as today.

### F.3 The record

`{p}:mergequeue:asked`, a hash like `mergequeue:said` (`bus/mergesaid.go`): field `<n>@<head>`, value
`<person>|<Redis TIME ms>`. `TypedMergeApproval` and `TypedGuardrailMergeApproval` write it after the
proof and the reply. A failed write changes only what is drawn: the yes stands and the flash says so.

**It is a display fact, never a proof.** `MergeApproved` does not read it: the proof stays
`mergeyes:*`, with its nonce, its single use and `merge.approval_max` (30 min). Two quick `m`:

| Who | Can write `asked` | Effect if forged |
|---|---|---|
| busmon, admin | yes | none beyond their own yes |
| master, dispatcher, agent, observer, ping, concierge, a reviewer's user | no: added to `aclPersonOnly` (`bus/acl.go:57`) | with the broker ACL off, anyone: a card hidden from For you for 10 min at most, never a merge |

- busmon also refuses `m` from the moment the dialog sends, before the record is read back.
- Two busmons that send in the same second each write a yes, and so does a second `m` after a card
  came back. `MergeApproved` judges by the last queue pass (`mergeableAt`), so until the next pass it
  can accept the second one too. The PR is already merged then and both name one head: master finds
  nothing left to merge. No unapproved commit can pass, which is what the yes protects.

### F.4 Steps

- **F1:** `bus/mergeapproval.go`, a new `bus/mergeasked.go`, `bus/acl.go` and
  `bus/testdata/acl-inventory.json`. On a host with the ACL on, the new rule needs the usual
  `acl sync` before busmon can write the key; until then rule 1 holds for that session only.
- **F2:** `cmd/busmon/merge_keys.go`, `merge_said.go`, `mergequeue.go`, `board_model.go`, goldens.

## O. Order: four lanes that share no file

Lane X is `cmd/busmon` with its goldens: one open PR at a time, r3's rule. The others may run beside
it, and beside each other: **H** (`holder/`, `holderdrain/`, `bus/swap.go`, `relaunch/`,
`cmd/agentbus/pop.go`, `holderdrain.go`), **M** (`bus/merge*.go`, `bus/acl.go` and its inventory),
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
Busmon's run as r3's do (`tests/acceptance/busmon`), named `drA`, `drB`, `drC`, `drD`, `drE`, `drF`
in `knownPRs` (`landed_test.go:31`). The drain's are a new package, `tests/acceptance/holderdrain`: the built `agentbus`,
two real holders of two builds, `agentbus fake-client`, the disposable broker.

- **A:** a property over random boards: between two entries, exactly one row without `▌`; selecting
  each card in turn changes no cell outside its own rows and spacers; line 1 is an id or an agent's
  name, then an age. The five columns in order. "↓ n more" equals the cards not drawn. No state word
  twice in the inspector.
- **B:** one click on the preselected prompt card sends no attach; one on `◆ prompt` sends one; one
  on `◆ answer` opens that question; in every column a click only selects.
- **C:** a report between two agents, its author waiting: count 0. One to the person: `✉ 1`. A click
  opens the chat at the oldest unread and sets no filter. The filter's `×` clears it. A folded
  report on screen in the chat still counts; unfolded, it no longer does; same through its page.
- **D**, each on a running drain; after every one, **the number of live client processes per agent
  never exceeded 1**, sampled every 50 ms:
  - no new holder: it is started, then the agents move; it cannot start: nothing is closed;
  - the dispatcher on the old build: it is restarted, no agent's process changes, then the agents
    move and an agent popped now lands on the new holder; a restart that fails: nothing is closed and
    the output says the dispatcher is down; a stopped unit stays stopped;
  - the last question: Enter leaves the agent where it is; `y` moves the listed one, not one whose
    background work runs; without a terminal nothing is asked, exit 3, and the printed command, run
    as printed, moves it;
  - `Check` refused: the old terminal is alive and the drain stopped;
  - the first start fails: moved on the second try; both fail: the printed command, run as printed,
    brings the agent back with its session; the others kept their terminals;
  - the start's answer is lost after the program started: one process;
  - the same, and the holder is then silent: the drain stops with no second start;
  - `pop` with a silent holder: refused; with a crashed holder's leftover socket: started;
  - alive but unproved: not closed, `attach` printed, no `pop`;
  - a working agent moves once idle, with the command run once;
  - `pop <role>` during a move, and on a running role: refused;
  - SIGINT between the close and the start: the move finishes;
  - the intent taken by another after expiry is not deleted by the drain;
  - no resume record: left where it is;
  - run under an agent with its variables unset: refused;
  - piped output holds no escape.
- **E:** each row of the badge table, in colour and without; a server with no table entry fails.
- **F:** the yes: the card is in Merge on the next frame and the count drops; `m` again sends nothing,
  in a second busmon too; the PR leaves the queue: the card goes; 10 min or not mergeable: back in
  For you; a forged `asked` alone does not make `MergeApproved` pass.

## Q. The person's answers (2026-12-22, ask `1797950654351-0`)

1. **Reading a report in the chat (C):** A. It is read once unfolded or opened; one merely on screen
   stays unread. This replaces their choice of 2026-12-20 (only `m` marks a report read). Refused: B,
   everything shown is read; C, `m` only.
2. **A dispatcher still on the old build (D):** A. The drain restarts it and says so. Refused: B, stop
   and print the command.
3. **Agents whose background work cannot be read (D):** A. The drain asks once at the end. Codex,
   Grok, Kimi and agy have no source for it (`authoritative = []` in `agentstate/clients/*.toml`), so
   waiting does not help. Refused: B, end and print the command.

## Out of scope

- The automatic drain (`holder-drain-auto`), and any drain started by an agent or a timer.
- `reload` and `swap` moving to the owned end of the intent (D.5); `up`'s start when the intent
  cannot be read (D.6). Both are follow-ups for master to plan.
- Language servers other than gopls.
