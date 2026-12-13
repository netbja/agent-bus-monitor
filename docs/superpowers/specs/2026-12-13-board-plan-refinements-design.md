# Board and Plan refinements: workflow stage and attention apart, one diagnosis, motion, chat (board-plan-spec)

- Status: design note r3, not built.
  - r2, foureyes r1 (reject at c3ce6f14): §5.2 drops "a new head" (no record times it); §3.2's
    prompt-first reason; §1.2's approved heads; Q1 phrased as accepting the past. reviewer-codex r1,
    same §5.2 point. security r1 (approve) notes N1-N3: §7 sends only the `<kind>:<id>`; §3.4 a wait
    item acts on its own agent; §3.2 `from` places, never authorizes. reviewer-codex r2 (reject at
    725bf840): §1.2 no longer states approvals; the ledger is the source and B waits for the merge. Subject `board-plan-spec`. Gate: foureyes, reviewer-codex,
  security (§3.3 terminal excerpts, §4 keys and human input, §7 chat).
- Date: 2026-12-13. Author: architect. Base: origin/dev `c9337a88`. Every file:line below is at that
  sha unless it names a branch.
- Source: the person's Board and Plan review package, `/data/projects/agent-bus-monitor-doc/busmon-board-plan/`
  (`MASTER.md`, `AMENDMENT.md`, `ACCEPTANCE.md`, `reference/`), relayed by master in cmd
  `1797171447073-0`. This is PR A of `MASTER.md`'s table: the spec delta and the inventory, no code.
- **Amends** two notes, which stay the reference for everything not named here:
  - busmon-kanban (`2026-12-10-busmon-kanban-design.md`): §3.2's For you placement, §4.3's drawer,
    §5's keys, §9's chat window placement, §11's "no new setting".
  - plan-lifecycle r7 (`2026-11-27-plan-lifecycle-design.md` §B10): §B10.1's bar and For you line,
    §B10.2's columns and widths, §B10.3's `unblocks`, §B10.5's map, §B10.9's rules. r7's build steps
    7 to 10 are **replaced** by PRs D, E and F below, so nothing is built twice.
- Where this note and an older one disagree, this note wins; where the package's `AMENDMENT.md`
  and its `reference/` directives disagree, the amendment wins (its own rule, `MASTER.md`).
- Claims are marked **[code]** (read at the base), **[branch]** (read on a branch in review),
  **[pkg]** (the package), **[inferred]** (reasoning, no probe).

## 1. Inventory: what dev has, what is in review, what is missing

### 1.1 Built on dev (reused, not rebuilt)

| Need | What exists | Where |
|---|---|---|
| Board model and precedence | `boardOf`, `place`, `recordPlace`, `planPlace`; For you > Blocked > Merge > Review > In progress > Queued > Other > Done | `board_model.go:36-49`, `:182-223`, `:227-292`, `:295-322` |
| Card identity | the Now row key, `boardCard.Row.Key`; no other id. Keys: `task:<board>`, `plan:<id>`, `ask:<id>`, `merge:<head>`, `thr:<ref>`, `esc:<id>`, `report:<id>`, `prompt:<agent>:<ms>`, `stuck:<agent>:<ms>`, `wait:<agent>:<ms>` | `now_model.go:223`, `:304`, `:390`, `:452`, `attention/attention.go:185-197` |
| Selection by key | `listState.SetItems` keeps the selected key; a vanished key moves to the nearest item | `listview.go:122-144`; `TestSelectionByKeySurvivesReorder` `listview_test.go:71` |
| Drawer follows selection (#1119) | `u.drawer = l.Selected()` on every draw | `board_view.go:542-547`; `TestBoardDrawerFollowsTheSelection` `board_keys_test.go:499` |
| Modal input before shortcuts | `key()` dialogs first, then `mode()` swaps the binding table for compose, input and filter | `tea_update.go:19-84`, `keys.go:592` |
| Terminal prompt detection | the dispatcher's observe pass writes `{p}:observed` (state, `since`, `pid`, `screen_hash`, `screen_since`; TTL 120 s); busmon's `PromptBlocked` makes a For you item at once | `dispatch/observe.go:99-103`, `bus/observed.go:21-40`, `attention/attention.go:140-142`, `:191-197` |
| Unchanged screen | `screen_since`: the first reading of the current hash by the same pid; reset when the hash changes or is empty (no settled screen) | `dispatch/observe.go:167-179` |
| Stuck screen item | `ScreenStuck`: state `unknown`, own pid, `At − ScreenSince >= StuckAfter`, agent not blocked or waiting, no open ask | `attention/attention.go:148-153`; `dispatch.stuck_after` 3 min, `config/keys.go:408` |
| Terminal text | the holder's `Screen` over its socket, never in Redis; the agent page reads it every 1 s | `termhost/host.go:45-54`, `termpreview.go:34-35`, `:69` |
| Escalation | wake record `escalated`, `esc_cause` (free text), `esc_id`; cmd `type=escalation`; `resolved` cmd with `ref=esc_id` (#1117) | `bus/dispatchkeys.go:28-59`, `:284-312`; placed Blocked, `board_model.go:279` |
| Reports to the person | `{p}:report` with `to`, `needs`, `task`; `--needs` reports become For you rows `report:<id>` | `bus/stream.go:480-560`, `now_model.go:451-454` |
| Read state | busmon's local file `~/.cache/agentbus/busmon/<project>.json` (`read`, `answered`, `last_visit`) | `localcache.go:13-28` |
| Asks | `{p}:asks`, id = the ask's cmd id, `task` field, states open/answered/withdrawn/replaced | `asks.go:52`, `:79-92` |
| Context chip | cmd field `context` = `<kind>:<id>`; `typed=yes` only from `TypedCmdIntent` | `bus/intent.go:39-43`, `:76-100`, `compose.go:170-203` |
| Glyphs | closed set `UIGlyphs`, exactly 64; `‹ › ✓ ┃ ━ ▌ ·` present | `theme.go:572-580`, `theme_test.go:13-15` |
| Ticks | poll `tea.Tick(1s)` after every poll, at rest too; fade 100 ms only while `animated()`; idle breath 1 s in the idle view only | `tea_model.go:391`, `agents.go:647`, `tea_signals.go:96-120` |
| Colour depth | `NO_COLOR` read at `main.go:867`; depth from `colorprofile.Detect`; `Theme.Animated()` true only for the dark and light palettes | `main.go:989-1001`, `theme.go:235` |

### 1.2 In review (the PRs below build on them once merged)

Their review state moves while this note is read: the verdict ledger is the source
(`agentbus verdicts --subject <s>`), not this table. "Unchanged" below means this note asks nothing
of them; PR B waits until both are **merged** into dev, whatever round they land at.


| Branch | What it does | Relation to this note |
|---|---|---|
| `coder2/board-bottleneck` (read at `e8bda7ba`) | board round 2 item 3: `stuckLine(stuckInput)` under the Board title, r7 §B10.9's three rules; `behind()` | unchanged by this note. PR C replaces `stuckLine`'s rules by §5's `diagnose`, keeping its call site and drawing (`stuckLineOf`) |
| `coder2/foryou-inputs` (read at `fbb4c010`; r3 `599523c9` in review when written) | board round 2 item 1: master's reports stay For you until read; a waiting card shows its last 3 terminal lines (`guardian.Redact`, `Preview`) and `t` attaches; `dispatch.stuck_after` 3 min → 2 min | unchanged by this note. §3.2 needs one change it does not make: the threshold is **more than** 120 s (`ScreenStuck` compares `>=`), done in PR B |

### 1.3 Not built (each owned below)

- The r7 matrix: `grep -rn "planStage\|stuckLine\|plan-matrix\|planMatrix" cmd/busmon --include=*.go`
  at `c9337a88` finds nothing; r7 steps 7 to 10 have no branch and no request (`agentbus board`).
- The chat window of busmon-kanban §9: `grep -rn "master is working\|enter_sends\|stickToBottom" cmd/busmon`
  finds nothing; `c` opens the compose window (`now_shell.go:201-215`).
- Any per-card event history or animation type: `grep -rn "type anim\|anim struct\|cardHistory" cmd/busmon`
  finds nothing.
- `display.animations`: `grep -n animation config/keys.go` finds nothing.

### 1.4 Conflicts with what is built or in review

1. **The drawer shows another task when its card vanishes** (#1119). `SetItems` moves the selection
   to the nearest card and the drawer follows it (`board_view.go:542-547`), breaking amendment C's
   "close if the target vanishes. Never briefly show another task". Fixed in PR C (§4.1).
2. **For you is a placement, not an overlay.** `place` keeps only the minimum place
   (`board_model.go:189-222`); `boardCard` has no underlying stage (`:58-65`). r7 §B10.5 maps
   `placeForYou` to a Plan stage `for you`. The amendment makes For you an overlay on a workflow
   stage. Changed in PR B (§2).
3. **r7 draws the blocked column only while a task is blocked** (§B10.2). The amendment includes
   blocked in the matrix, legend, summary and tests: always drawn (§6.1).
4. **r7's stuck-line rules** (review first, §B10.9), built by `board-bottleneck`, differ from the
   amendment's priority by evidence (human dependency, blocker or stall, no eligible reviewer, then
   neutral). §5 replaces them in PR C.
5. **r7's widths have three tiers**, the amendment five (§6.3). **r7's `unblocks`** is transitive
   in-group; the amendment's Impact counts across groups (§6.2).
6. **Requests was retired before the chat replaced it.** kanban-8 (#1116) removed F2, `r` and
   `/requests`; the chat window (kanban §9) is not built. Amendment C says "complete chat replacement
   before retiring Requests. Keep historical access available". That order is already past. What is
   left today: `f all` on the Board (open threads), Activity, and `agentbus thread`. **For master and
   the person** (§9 Q1).
7. **`D` is taken on Plan**: `ActPlanDraft` (`keys.go:324`). P2's dependency explorer needs another
   key, or `D` on the Board only (§4.2).
8. **A report's `task` field is ignored when joining**: a `--needs` report is its own row
   (`now_model.go:451-454`). A1 needs it joined (§3.4).
9. **busmon-kanban §11 said "no new setting"**: this note adds `display.animations` and
   `board.stall_after` (§5, §8).

### 1.5 Data gaps (unresolved; each says what the build does without it)

| Gap | Fact | What the build does |
|---|---|---|
| G1 | No prompt text is stored; a prompt is seen only when a client signature matches (`agentstate/clients/*.toml`; Codex's is a `?` line above `› 1.`, `codex.toml:23`). A menu with no matched signature reads `unknown` | it shows as a possible wait after 120 s (§3.2), not at once. A missed signature is fixed in the client's toml, not in busmon |
| G2 | The holder's last output time (`Activity.OutputAt`, `termhost/host.go:61`) is not in Redis; busmon has `screen_since`, judged once per observe pass | the 120 s clock uses `screen_since`; the item can appear up to one observe pass late. Best effort, stated in help |
| G3 | An escalation's cause is free text (`esc_cause`, from `decide.go:308-309`); no kind | §3.2 does not read it. A kind field is a protocol change left out of this note |
| G4 | No correlation id spans report, ask, escalation, gate and task | joins use only fields a writer sets: `task` (reports, asks), the gate's subject, the agent's declared task (§3.4). Never a shared agent name alone |
| G5 | Read state is per machine (`localcache.go`) | two busmons may disagree on "read"; stated, not fixed |
| G6 | "Closed without merge": the forge reader parses a PR's state, CLOSED included (`mergequeue/prmerged_test.go:23`'s fixture); whether busmon receives that state for a task was not traced | PR B traces it; until a record busmon reads says closed, no `closed` stage is drawn and the task reads from its plan row, never as merged |
| G7 | No count of master's new messages exists; master's line shows only the newest message, `masterLast` (`now_shell.go:109-121`) | PR K adds the count (§7) |
| G8 | r7 §B10.10's open point: six v0.37 tasks read `in review` though merged (Part A's merged record) | every stage count here inherits it until master schedules that fix |
| G9 | No per-task "last progress" time exists | PR B defines it from fields that exist (§5.2) |

## 2. Workflow stage and attention, apart (PR B)

**One task, one workflow stage, zero or more attention items** [pkg A].

- **The workflow stage** is `place`'s minimum over the row's records **with For you records
  left out**: Blocked > Merge > Review > In progress > Queued > Other > Done (`board_model.go:36-49`
  minus `placeForYou`). A mergeable merge record, which today places For you
  (`recordPlace`, `board_model.go:265`), gives the stage Merge. A row whose only records are For
  you records (an ask with no task, a wait, a prompt) has the stage `none`.
- **The attention items** are the row's For you records, each kept with its source key (§3.1).
- `boardCard` gains `Stage boardPlace` and `Attn []attnItem`. `Col` is For you when `Attn` is
  not empty, else `placeCol[Stage]`. When the last item clears, the next poll recomputes `Col`
  from `Stage` (no stored column).
- The card's sub-line in For you names the stage: `review · reviewer-codex`, `merge · rebase
  pending`, `in progress`. The drawer lists every item (§4.1).
- **Counts**: the frame label says cards and actions apart, `7 cards · 9 actions` (an action is an
  item; a card in For you with two asks is one card, two actions). `boardModel.forYou` (busmon-kanban
  §3.4) stays the card count.
- **Plan**: `planStage` (r7 §B10.5) returns the workflow stage only. Its map loses the
  `placeForYou` row; `placeMerge` covers a mergeable approved PR too (r7's "first reading" goes).
  Attention is drawn as the overlay of §6.1.
- **Unlinked items** (a prompt, a wait, an ask with no task) stay Board cards with their source key;
  no Plan task is made for them. The Plan shows them as a count scoped outside the plan (§6.1).
- **Terminal states**: Done stays Done; a closed-without-merge state is drawn only when a source
  states it (G6).

Tests (PR B): one fixture per record kind, each giving one stage and the right items; a mergeable
merge reads stage Merge with item `merge`; a rebase-pending approved PR reads Merge with no item;
a card with an ask and an open review is in For you, sub-line `review`, and back in Review on the
next build once the ask is answered; cards vs actions on a card with two asks; `planStage` never
returns For you; A3 and A4 of the acceptance list.

## 3. Attention items: sources, read and resolved (PR B)

### 3.1 The item

`attnItem{Key, Kind, Agent, Since, Need, Jump, Read}`. `Key` is the source's own id (the ask id,
`prompt:<agent>:<since>`, `report:<id>`, the merge head). `Need` says what to answer; `Jump` is the
key that gets there (`!` an ask, `t` the terminal, `m` a merge, `enter` a report, `c` a reply).
Items are **recomputed from the sources at every poll**, never stored. Only read marks persist,
in the local file. So a reconnect reconciles with the authoritative state by construction.

### 3.2 Sources

| Source [pkg B] | Item | Built from [code] | Clears when |
|---|---|---|---|
| Master's report addressed to the person | For you item, and its Activity line | `{p}:report` `to` = the person, from the pilot (`classifyPilot` [branch] `unread.go:153-164`) | read (local mark) |
| Master's reply while the chat is closed | the header badge and an item on the card the exchange names (§7) | master's cmd or report to the person newer than the chat's last opening | read; opening the chat reads it |
| An explicit ask, from any agent | item at once | `{p}:asks` open (`attention.go:182-186`) | answered, withdrawn or replaced at the source |
| A terminal prompt, from any agent | item at once, `t` | `PromptBlocked` (`attention.go:140-142`) | the observation's state, pid or freshness changes |
| A report `--needs answer`, from any agent | item | `needs=answer` (`now_model.go:451`) | answered |
| An unchanged `unknown` screen, no explicit prompt | "may be waiting for you", with the last lines and `t` | `ScreenStuck` with `screen_since` unchanged **more than** 120 s (`dispatch.stuck_after`, 2 min on `foryou-inputs`), comparing `>` | the hash changes (output resumed), the state leaves `unknown` (ready), the pid changes or the observation ages out (session ended) |
| Another agent's informational report to the person | **none**: Activity only | `needs` empty or `read`, not the pilot | Activity's own marks |

- **Placement only**: "from the pilot" and master's reply count read a cmd's or report's `from`,
  which the shared agent ACL user does not bind. They place an item and count a badge; they never
  grant an action or authority (an action still needs its own proof, as `typed=yes` and the merge's
  typed yes do today).
- The "input not ready" escalation keeps its place (Blocked, `board_model.go:279`) as the card's
  **stage**. It makes no item by itself: the possible wait above does, for the same agent, and both
  show on one card (the agent's, §3.4). A2 is measured on `ScreenStuck` with a fake clock: 119 s and
  120 s show nothing, 121 s shows the item, a new hash resets it, the state leaving `unknown`
  clears it at once.
- A confirmed prompt is never delayed by the 120 s rule. In `Items` `ScreenStuck` is tested before
  `PromptBlocked` (`attention.go:189`, `:192`), but the two never both hold: a prompt is state
  `blocked` (`attention.go:117`) and a stuck screen needs `unknown`; when an inferred wait becomes a prompt, the same card's item changes
  kind (the key changes from `stuck:` to `prompt:`; the card stays).
- **Unknown readiness is never "nothing here"**: when an agent with work on the board has no fresh
  observation (`Obs.Fresh` false, `attention.go:126-128`), the For you column's empty text and the
  Plan's For you line say `nothing confirmed · <agents> not observed`.

### 3.3 Terminal excerpts (security)

- At most 3 last non-blank lines (`foryou-inputs`'s `waitScreenLines` [branch]), read from the holder
  only while the card is on screen, as the branch does.
- Each line through `guardian.Redact` then `Preview` [branch] (`Preview` drops every control,
  `cells.go:40-50`). Redaction is whole-line (`health.Redact`'s rule: the field, never the span,
  `health/health.go:248-256`).
- **Never** copied into the chat, a chip, a report, Activity, the local cache, a log or a golden of
  a real screen. The excerpt lives in the model's view state and is dropped with the card.
- It is display text, untrusted: it never selects a key, an action or a destination.
- Test (A6): a screen holding `\x1b[2J`, an OSC 52 sequence, a bidi control and
  `ghp_` + 36 characters draws no control and no token. The chip and Activity built while that card
  is selected hold none of it. Nothing under `~/.cache/agentbus` holds it after a poll.

### 3.4 One card for one wait: joins

An item joins a card only through a field its writer set (G4):
- an ask or a report with `task` joins `taskKey(task)`. Today a report never does
  (`now_model.go:451-454`): PR B changes that for a report whose `task` names a board row;
- a prompt, stuck or wait item joins the row of the task its agent declared (`{p}:agents` `task`)
  when that row is on the board; else it is its own card. That task is self-declared, so the item
  keeps its own `Agent`: `t`, the excerpt and the drawer act on and name **the item's agent**, never
  the card's owner;
- two asks on one task are two items on one card, never merged (A3);
- the same source seen twice (a report and its notice, an ask and its cmd) is one item, by key.

A1 then holds when master's report carries `--task`. **Master's skill** gains one line: a report
that relays an agent's wait names the task (`--task`). Without it, the report is a second card, by
design (no join on an agent's name).

## 4. Selection, drawer and keys (PR C)

### 4.1 Bound to the card's key

- The Board keeps **one** selected key, `u.selKey`, beside the per-column memory. After every build,
  the column holding `selKey` becomes the active column, so a card that moves (an item cleared, a
  stage changed) keeps the selection.
- The drawer holds a key. It follows the selection **on a movement key only** (`j k h l`, a click).
  After a build where its key is gone, it **closes**. It never takes the nearest card
  (conflict 1).
- After the chat closes, the selection is `selKey`, found again wherever the card now is.
- Tests (B1): goldens with the drawer open over `j k h l`; a reorder by refresh; the selected card
  deleted (drawer closed, no other task drawn); a card moving For you → Review, still selected.

### 4.2 Keys

Checked against `keys.go` at the base. Outside text entry:

| Key | Meaning | Today |
|---|---|---|
| `c` | the master chat (§7) | `ActChat`, global, `keys.go:319`: kept |
| `C` | configuration | `ActSettings`, global, `:327`: kept |
| `enter` | the focused item's action: on a card, the drawer; in the drawer, the selected item's `Jump` | `ActOpen`, `:293`: kept |
| `esc` | the topmost layer | `ActEscape`, `:314`: kept |
| `P` (`p` kept) | Plan full screen, the tab's renderer (r7 §B10.5) | `ActPlan`, `:317`: help text changes in PR F |
| `V` | releases, on Plan | `ActReleases`, `:325`: kept |
| `f` | filter | `ActFilter`, `:295`: kept |
| `t` | the selected card's agent terminal | `foryou-inputs` [branch] on the Board; `ActAttach` on Agents, `:307` |
| `w` | nudge, where the card names an agent | existing (`TestBoardWNudgesOnlyAnAgent`, `board_keys_test.go:455`) |
| `D` | **not free**: Plan draft (`:324`) | P2's explorer, if built, takes `D` on the Board only |

- Plan's `c` fold is already gone (`space`, `keys.go:290`; r7 §B10.7).
- In the chat's text field every key is text: `c`, `P`, `f` are typed (B2). The routing of
  `tea_update.go:19-45` already guarantees it. B2's test pins it with the chip removed by `⌫` and
  `Enter` sending.
- Hints (footer, F1) come from the binding table, so `TestFooterMatchesBindings` and
  `TestHelpListsEveryBinding` (`keys_test.go:8`, `:95`) cover each change.

## 5. One diagnosis for the Board and the Plan (PR C)

### 5.1 The function

```
diagnose(s diagScope, now time.Time) diagnosis
diagnosis{Cause, Scope, Agent, Action string; IDs []string; Oldest time.Duration; Impact int}
```

It is pure. The Board calls it with the project's cards, the Plan with the selected release's
rows. Both call the same formatter at the same width, so equal input gives the same sentence.
The scope is printed when it is not the project (`v0.37 · …`). Local filters (`f`) do not change
its input. Counts under a filter are `visible/total`.

**Causes, first that holds, for one scope** [pkg P1]:

1. **Human dependency**: an attention item that blocks a stage (an ask on a task in Review, a prompt,
   a mergeable merge). `Waits on you · <agent> needs <Need> · <Jump>`.
2. **Explicit blocker or stall**: a Blocked card, or a task whose last progress (§5.2) is older than
   `board.stall_after` (new setting, Duration, default 8h, ReadBy busmon). Age of the card alone is
   not a stall. `Stalled · <task> no progress for 9h · last activity <agent> 20m ago · <action>`.
3. **No eligible active reviewer**: a review or queued task whose expected reviewers (the gate's
   `To`, `nowReview.Asked`, `now_model.go:95`) are each **busy** (working on another task),
   **awaiting approval** (an item of §3 on them), **undispatched** (review asked, no gate), or
   **unknown** (no fresh observation). The sentence names which.
4. **Neutral**: `Reviewing · N with <reviewers>, oldest Xh`, `Next to land · N`, `Moving · P in
   progress · R ready`, `Waiting only`, `Done`, `""` when empty. It never says an idle agent who is
   not an expected reviewer could take the task.

- **Impact** is the count of distinct unfinished descendants of the cause's tasks in the scope,
  across groups, the tasks themselves excluded (§6.2's count).
- **Action** is explicit: `w nudge <agent>` where the card names an agent, `enter` for an item, and
  reassignment shown only when another expected reviewer is eligible. A stale accept shows last
  activity and `w`.
- Warnings clear when the cause clears: nothing is stored.

### 5.2 Progress, not activity

A task's **last progress** is the newest of: its request's state change (`updated`), a gate opened
or closed on its subject, a verdict on it. A new head is not a source of its own: no record busmon
reads times a head change (`MergeItem` has `Head` and `ApprovedAt` only, approved PRs only,
`bus/mergequeue.go:29-47`); the challenge opened at a new head is already "a gate opened". An agent's own activity
(`stateAt`, output) is shown beside it, never used to call a stall. A review gate opened 5 minutes
ago is progress: no false stall (P1).

Tests (PR C): a table test per cause and sub-case, each drawn identically by the Board and the
Plan; P1's sequence (six reviews, queued, past the threshold, approved); B6 (no gate, stale accept,
reassign with unknown and busy reviewers); a filter changes `visible/total` and not the sentence.

## 6. Plan matrix deltas (PRs D, E, F)

### 6.1 Stages, bar, For you overlay (amends r7 §B10.1, §B10.2, §B10.5)

- **Seven workflow stages**, in this column order: merged, merge, review, working, **For you\***,
  blocked, ready, waits. Blocked is **always** drawn, in the matrix, the legend, the summary and the
  tests.
- **For you\*** is an overlay column, not a stage: it lists the steps that have an attention item,
  which also appear in their stage's cell. The help says `* also counted in its stage`. A row with
  an item shows `?` after its state word.
- **The segmented bar** holds the seven stages only (r7's `?` cell goes). Its denominator is the
  task count (P2: nine tasks, the bar sums nine). The orange `?N` is printed right after the bar.
  The bar keeps r7's drawing rule (proportional, at least one cell per non-empty stage, largest
  remainders, total = width).
- **The For you line** (r7 §B10.1 line 3) counts items, not tasks. Unresolved items outside the plan
  show as `· N outside this plan`.

### 6.2 Numbering, dependencies, Impact (amends r7 §B10.2-§B10.4)

- r7 §B10.4's stable numbering stands. Selection is stored by task id.
- A multi-parent task is drawn once (under its first in-group parent, r7). The strip lists **all**
  its unresolved prerequisites.
- **Missing dependencies and cycles**: traversal keeps a visited set and never recurses unbounded.
  A cycle or a missing parent is listed in the strip and in a `plan issues: N` line. The fallback
  order is file order.
- **Impact** (a column, labelled `Impact`): distinct unfinished descendants in the selected release,
  across groups, counted once, self excluded. **`unlocks now`** names only the tasks whose last
  unresolved prerequisite is this one. r7 §B10.3's `unblocks a, b, c` becomes
  `Impact N · unlocks now a, b`.
- Test P3: 3 → 5, 6, 7; 7 → 9; then 5 → 9: Impact of 3 is 4, task 9 drawn once with both parents.

### 6.3 Widths (replaces r7 §B10.2's table)

| Columns | Body |
|---|---|
| 180+ | full matrix, age, dependencies, Impact |
| 160-179 | detailed matrix, Impact when it fits |
| 120-159 | compact step lists, `+N` for the rest |
| 100-119 | counts per stage, details on selection |
| below 100 | group summaries and a compact tree, no mini bars |

Widths are measured after styling (`agreeWidths`). A dependency token is never split. The selected
row stays visible and the strip stays at the bottom. One renderer serves the tab and `P` (r7
§B10.5). Tests: the breakpoints 99/100, 119/120, 159/160, 179/180; the goldens of `ACCEPTANCE.md`
(80×34, 120×40, 160×45, 160×60 full screen, 190×48); P4 to P6.

## 7. The chat (PR K; amends busmon-kanban §9)

busmon-kanban §9 stands (stick-to-bottom, `Enter` sends with the deferred keys, `sending…`, `master
is working…`, `DetailText` and `renderMarkdown`). The animation directive's §4 [pkg] adds:
- a pane on the right, about 60% of the width, full height, over the current tab, which keeps
  drawing behind it; `esc` closes;
- `c` on a card puts a chip `⌗ task · agent · column · last step` above the input, removable by `✕`
  or `⌫` on an empty input. What is sent is only the `<kind>:<id>` the `context` field accepts
  (`bus/intent.go:39-43`; `TypedCmdIntent` refuses anything else). The chip's display text (agent,
  column, last step: agent-written) stays local, never in the message body, never in the
  `typed=yes` text, which is only what the person typed;
- master's replies while the chat is closed: the orange `master N new` badge, counted from the
  replies newer than the chat's last opening (a new `chat_seen` in the local file); the card the
  exchange names (the chip's task) gets a `c` item. Opening the chat clears the badge and those
  items' read marks, never an ask's item (§3.2);
- the drawer shows the card's last exchange, two messages;
- a message sent from a card puts `‹` on its strip (§8).

## 8. Motion (PRs G to J)

The animation directive [pkg] stands, with amendment D:

- **Per card**: the last 12 distinct events (Activity's, joined by `bus.Event.Task`,
  `bus/stream.go:291`, or the card's key), at most 10 drawn. One transition:
  `{EventID, Start, Strip bool, Primary none|ink|shuttle}`. E runs with B or D; D replaces B. Each
  duration is judged apart; the transition ends with the longest. A newer event settles the old one
  first. Motion never changes a card's column or stage.
- **Global limits**: one shuttle and three inks at a time. More are drawn as their end state with
  the strip updated, never queued. Logical changes apply at once; during a flight the column counts
  come from the drawn cards, the card in flight counted once.
- **The tick**: one outstanding `tea.Tick(50ms)` with a generation number, armed only while a
  visible transition lives. A tick whose generation is old (after a resize, a mode change, leaving the
  view) is dropped. The 1 s poll tick (`tea_model.go:391`) is not an animation tick, and the idle
  measurement reports the two apart.
- **Working glyph**: static at rest, spinner frames only during live ticks. Shown only when the
  agent's declared task is this card's and it is working.
- **Off**: `display.animations` (new setting, `on|off`, default `on`, ReadBy busmon, in `C`), off
  under `NO_COLOR` and when `Theme.Animated()` is false (`theme.go:235`). Off draws the end state;
  the strip stays. No motion at startup, replay or for an off-screen card.
- **Glyphs**: `»`, `✕`, `▐` join `UIGlyphs` (64 → 67, `theme_test.go:13`); the rest are there
  (§1.1). Each has an ASCII fallback under `drawCaps().Mode`.
- **Timings**: 1200/2600/1150 ms (strip/ink/shuttle) first. PR J compares them with 800/1600/850 on
  the same captured events and recommends one.
- **Colour**: motion white or grey, accent for the selection and the shuttle, orange only for the
  person's items, red challenge, green ready.

Tests: B3 to B5 of `ACCEPTANCE.md`; no tick returned at rest; a stale generation dropped.

## 9. PRs, owners, dependencies, and questions

`MASTER.md`'s table, adapted to what is built and in review:

| PR | Owner | Deliverable | Depends on | Reviewers |
|---|---|---|---|---|
| A | architect | this note | dev | foureyes, reviewer-codex, security |
| B | coder2 | §2, §3: stage and items apart, sources, joins, excerpt rules, `>` 120 s | A, `foryou-inputs`, `board-bottleneck` merged | foureyes, reviewer-codex, security |
| C | coder | §4, §5: selection and drawer by key, keys, `diagnose`, `board.stall_after` | B | foureyes, reviewer-codex, security (routing) |
| D | coder2 | §6.2 and r7 step 7: `planStage`, numbering, graph, Impact, counts | B | foureyes, reviewer-codex |
| E | coder | §6.1, §6.3 and r7 steps 8-9: header, matrix, widths | C, D | foureyes, reviewer-codex |
| F | coder2 | r7 step 10: one renderer, releases | E | foureyes, reviewer-codex |
| G | coder2 | §8 model: history, transitions, tick, setting, glyphs | C | foureyes, reviewer-codex |
| H | coder | E strip, static fallback | G | foureyes |
| I | coder | B ink and the Activity tint | H | foureyes |
| J | coder | D shuttle, reflow, the timing comparison | I | foureyes, reviewer-codex |
| K | coder2 | §7 chat | J | foureyes, reviewer-codex, security |

D runs beside C; G beside D to F. Every PR keeps the Board, Plan and Activity usable and carries its
operator-notes fragment.

**For master to decide or ask the person**:
- Q1 (conflict 6): Requests is already gone (#1116) and the chat is not built. Accept Activity,
  `f all` and `agentbus thread` as the historical access until K lands (recommended: nothing is
  lost, the threads are on the bus). The alternative only shortens the gap: schedule K earlier.
- Q2 (G8): r7's Part A merged-record fix is still unscheduled; every count here is wrong for those
  tasks until it lands.
- Master's skill: the `--task` line of §3.4.
