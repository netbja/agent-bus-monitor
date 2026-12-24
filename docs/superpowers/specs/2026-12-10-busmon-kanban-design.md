# busmon tab 1 becomes one Kanban board; Triage and Where was I go; header icons with hover labels; a real chat window (busmon-kanban)

- Status: design note r3, not built. Subject `busmon-kanban-spec`. Gate: foureyes, reviewer-codex,
  security (§9, the chat).
  - r3, reviewer-codex r2 (reject at aef01a23): an untracked entry's state is a `status` word,
    never `review`; its mapping and fixtures name only those five words (§3.2).
  - r2, foureyes r1 (reject at c7e229fa, F1-F5 and four nits): an unclosed review placed by its
    rewritten record (§3.2); one rule per plan state (§3.2); pointer motion is not input outside
    the idle view (§7.2); the project counts from a snapshot-only `nowInputOf` (§3.4); `space`,
    `x`, `+ -` on the Board (§5); `Enter` sends in every compose, now question Q4; `Y` on Activity
    a new binding (§6); the 184 cells are the board's inner width (§4.2); every message but a
    same-target motion bumps the frame revision (§7.2).
- **Amended 2026-12-13** by board-plan-spec (`2026-12-13-board-plan-refinements-design.md`): For you is
  an overlay on a workflow stage (§3.2), the drawer and selection bound to the card's key (§4.3), keys
  (§5), the chat pane (§9), two new settings (§11). That note wins where they differ.
- Date: 2026-12-10. Author: architect. Base: origin/dev `4ba18f0d`.
- Source: the person's typed directive, relayed by master as task `busmon-kanban-spec` (cmd
  `1796888092612-0`), file `/data/projects/agent-bus-monitor-doc/directive-master-kanban.md`, and
  the mock-up the person approved (claude.ai artifact `SYrojLMkLn2yVfbUNa3yP4`, version
  `1796886675-63ce`, read in full for this note).
- **Amends** busmon-future (`2026-12-08-busmon-future-design.md`, r5): this note **supersedes** its
  Now layout (§4.2's sections, §4.4's sections, §5 the Flow line, §4.1 master's line) and **amends**
  §8 (the chat's look and send key). Its §3 (the one alert line), §6 (promotion), §7 (files, Code
  view), §9 (drain) and §10 stand. Its build steps 5-7 keep their order after this work.
- Hard rule kept: **at most 3 tabs** (1 Board, 2 Plan, 3 Activity). Plan is unchanged.
- Claims are marked: **[code]** read at the base, file:line; **[mock]** the approved mock-up;
  **[dir]** the directive; **[inferred]** reasoning, no probe.
- Questions for the person: §12, four, French-ready. Steps 2 and 3 do not depend on them;
  step 4 waits for Q1-Q3; step 7 for Q4.

## 1. Why

The person, after living with Now (busmon-future steps 1-3, up to #1068) [dir]: Now, Where was I
(`R`) and Triage (`T`) all answer "what waits for me", and in the same minute they disagreed:
Triage's title said "Nothing waits for you" while Needs attention listed 17 rows. In the code they
did not disagree, which is the problem: Triage's title reads only the For you list
(`triage.go:282-283`, `len(m.forYou) == 0`), and Needs attention is agents' trouble, not the
person's; three views, three meanings for "waits" [code]. The board gives one meaning: **a card
is For you when the next act is the person's**; everything else is an agent's stage, with health as
a mark.

## 2. What exists today (base `4ba18f0d`)

| Fact | Where |
|---|---|
| `nowOf(nowInput) nowModel` builds one row per task from records; builders in order | `cmd/busmon/now_model.go:167-196` |
| A row's section is the minimum (most urgent) of its records' sections | `now_model.go:612-614` |
| Sections: Needs you, Needs attention, In progress, Waiting, Other open, Done | `now_model.go:39-50` |
| Request records: `blocked` → Needs attention; boardAlert (`stale`, `body lost`) → Needs attention; delivery `missing`/`expired` → Needs attention `failed`; a request to the person still `requested` → Needs you `ask`; `accepted`/`working` → In progress; `review` → In progress `review`; `requested` → Waiting `queued` | `now_model.go:257-289` |
| An untracked board entry is an Other open record (Done when `done`) | `now_model.go:227-233` |
| Every merge item (ready or not, and the blocked list) is a Needs you record; `Mergeable` sets `row.Mergeable` | `now_model.go:376-410` |
| `Mergeable` = "the person's m allowed: ready, or amber on CI not read alone" | `bus/mergequeue.go:57` |
| `approvedHead`: the queue holds an approved head of the request (item, blocked, or `Undelivered`), by branch or subject | `now_stage.go:48-73` |
| A review held past 24 h at an open gate adds a Needs attention `review` record; a review with no gate, no verdict, no merge becomes `unclosed` in Needs attention | `now_model.go:598-612`, `:704-711`, `:717` |
| Escalation records → Needs attention `failed`; master down → a System row (the alert line's) | `now_model.go:547`, `:592`, `:653` |
| The ACL drift row: Needs attention `blocked` | `aclsync_view.go:150` |
| Gates and threads between agents in review → In progress `review`; a thread owed to the person → Needs you | `now_model.go:481-488`, `:517` |
| Grouping: Waiting by blocker, Needs attention by owner and cause (the phrase up to its first `:`) | `now_view.go:344-364` |
| Row actions are words on the row: `! answer`, `m merge`, `v promote`, `i nudge <owner>`, `i reply <owner>` | `now_model.go:837-855` |
| `nowModel.you` is `youOf(workInput)`, the For you list's items plus owed threads plus plan decisions; it feeds the project counts | `now_model.go:142`, `:189`; `work_model.go:166-191`; `projects_counts.go:50`, `:128` |
| Triage: `T` pushes `ovTriageSummary` and runs the `walk` page stack | `triage.go:19-70`; `keys.go:296` |
| Where was I: `R` opens the recap window, `buildRecap`/`readRecap`, since `cfg.priorVisit` = the cache's `LastVisit` | `keys.go:312`; `recap.go:33`; `tea_signals.go:219`, `:228`; `main.go:885-887` |
| The recap's "history is limited to…" warnings | `recap_model.go:280-281` |
| Header: project, `bus ok` (`healthSeg`), the health pill (`hitHealth`), `dispatch <word>`, `missions <word>` (`serviceSeg`), each a dot glyph + name + word | `header.go:80-111`, `:321-341`, `:383-387`; `services.go:26-55` |
| Header click hit-test: `headerSpan{row,x,w,hit}`; kinds `hitDecide`, `hitMerge`, `hitUnread`, `hitHealth` | `queue_strip.go:38-52`, `:100-120` |
| The Agents panel footer `servicesLine` ("● dispatch ok · ● missions armed · 0 running", paused, held quota, tests n/m) | `services_footer.go:126-181`; `tea_view.go:259` |
| Mouse mode: `MouseModeCellMotion` always; `MouseModeAllMotion` only in the idle view; no `MouseMotionMsg` handler outside it | `tea_view.go:17-20`; `idleview.go:16`; `tea_model.go:515-518` |
| bubbletea calls `View()` after **every** message it processes | `charm.land/bubbletea/v2@v2.1.0/tea.go:907`, `:913-916` |
| `display.icons` (`off` default), `UIGlyphs`, `IconGlyphs` | `config/keys.go:171`; `cmd/busmon/theme.go:490`, `:521` |
| Busmon tiers: wide ≥ 120, medium ≥ 80 columns | `layout.go:32-33` |
| Keys today: `←`/`→` previous/next tab on the tabbed panels; `j`; `m` merge on Now; `enter`/`v`; `f`; `T`; `!`/F4; `w` answer-or-write-master; `F2`/`r` requests (Now, filter all); `R` recap; `d` done; `c` chat with master; `a` dormant agents on Agents | `keys.go:274-277`, `:287-301`, `:310-315` |
| No `h` binding on panels; `l` only on the Services page | `keys.go:466` (`OnPage`); no `runeIs('h')` in `keys.go` |
| Compose: `Enter` inserts a newline, `Ctrl+S` sends; the window closes after a send | `tea_compose.go:936-937`; `keys.go:380`; busmon-future §2 |
| Paste reaches compose as `tea.PasteMsg`, never as key presses, **where the terminal does bracketed paste**: busmon has no paste detection of its own beyond bubbletea's (security r3 K1) | `tea_model.go:505-510` |
| `Alt` is kept on any key (`Key.Alt`); `Ctrl+J` has no mapping (`teaCtrl` lacks `j`) | `tea_key.go:18`, `:21-58` |
| No `bubbles` module in `go.mod` (bubbletea v2.1.0, lipgloss v2.0.6) | `go.mod:6-12` |
| `lineedit.go` (one-line editor) and the compose editor (multi-line, undo, selection, `@` completion, chips, paste) exist | `cmd/busmon/lineedit.go`; `tea_compose.go` |

## 3. The board model (step 3)

### 3.1 Two orders: drawing and placement

The directive's table is titled "left to right", but the approved mock-up and the directive's own
narrow strip (`‹ For you 3 · In progress 4 · Review 3 › Merge 2 · Blocked 2`) draw another order
[dir, mock]. Both hold if they are two different things:

- **Drawn left to right** (mock-up): **For you · In progress · Review · Merge · Blocked**.
- **Placement precedence** (directive's table; the first rule that holds wins):
  **For you > Blocked > Merge > Review > In progress**.

Question Q1 (§12) confirms this reading.

### 3.2 Placement, one column per card

`nowOf` stays; a new pure function `boardOf(nowModel, nowInput) boardModel` places each row. It
reads the row's **records**, not its section or its phrase:

| Column | A row goes here when it has a record that is… |
|---|---|
| **For you** | `Section == nowNeedsYou`, **except** a `merge` record whose item is not `Mergeable` (that one is Merge's). So: an ask to the person, a request to the person still `requested`, a gate or wait holding the person, a report `--needs`, a thread owed, a plan decision, the plan draft, the promotion, the delivery-base offer, a merge the person's `m` may do |
| **Blocked** | a `request` record with word `blocked` or `failed` (delivery `missing`/`expired`), an `escalation` record, the `acl` record |
| **Merge** | a `merge` record whose item is not `Mergeable`, or a tracked request for which `approvedHead` holds (queue item, blocked row, `Undelivered`) |
| **Review** | a `request`, `gate` or `thread` record with word `review`; a `request` record with word `unclosed` (`finish` rewrites an unclosed review's record to `Section nowAttention, Word nowUnclosed`, `now_model.go:604-609`; by definition no gate is left to place it), with its `⚠` |
| **In progress** | a `request` or `plan` record with word `accepted` (accepted, working) |
| folded `› N queued` at the bottom of In progress | a Waiting record (`queued`, a plan task waiting on another) |
| off the board | Done (shown as a 6th column with `d`); plan rows the table below keeps off; System rows (the alert line, busmon-future §3) |

**Plan records**, one rule per state (`addPlan`, `now_model.go:312-326`; states `plan/derive.go:16-23`).
A plan row usually joins its task's board row (`taskKey`), and a request record places it; these
rules decide when the plan record is alone:

| Plan state | Column |
|---|---|
| `done` | Done |
| the person's task, `waiting` or `blocked`, no ask (`decide`) | For you |
| `waiting` with an ask, or not the person's | the ask record places it in For you; with no ask, In progress with `⚠ waits for you, no question asked` |
| `blocked` not the person's, including a mission's block (`plan/derive.go:274-275`, no board record) | Blocked |
| `progress` | In progress |
| `review` | Review |
| `answered` (master to record the person's answer) | In progress, owner master |
| `upcoming` with a blocker | the `› N queued` fold |
| `upcoming` with none (`next`) | off the board: Plan's |
| `?` (a read never succeeded) | off the board; Plan shows it, and Health names the failed read |

The record kinds and words above are every writer's: `grep -ln 'nowRecord{' cmd/busmon/*.go`
(non-test) at `4ba18f0d` finds `now_model.go` and `aclsync_view.go` only, and their `Section:`
assignments are the ones §2 lists (`now_model.go:186-592`, `aclsync_view.go:150`). A record kind
added later must be placed in this table by its PR; step 3's test fails on a record no rule places.

- **Health is a mark** [dir]: the records `stale`, `body lost`, `review` (held > 24 h) and `unclosed`
  never place a card. They put an amber `⚠` and their note on the card, which stays in the column
  its stage gives. An `unclosed` review stays in Review (the mock-up's `› coder · 3 tasks ⚠ review
  with no gate open`) [mock].
- **A queued card with a `⚠`** (not accepted after `board.no_accept_after`) leaves the fold and is
  drawn as a card in In progress, so a mark is never hidden in a fold. The mock-up draws
  `model-follow-spec ⚠ queued, not accepted after 8h` that way [mock].
- **An untracked board entry** (an agent's `status` with a task, no tracked request) today joins
  Other open by any state (`now_model.go:227-233`). Its state is a `status` word, and `status`
  accepts only `working`, `idle`, `blocked`, `waiting`, `done` (`bus/bus.go:65-67`, refused
  otherwise at `bus/stream.go:430-431`): never `review`, so Review is sourced only from request,
  gate and thread records (reviewer-codex r2). On the board: `working`, `idle` and `waiting` →
  In progress (an agent waiting on the person also has its For you wait card, `addForYou`,
  `now_model.go:455-458`, a row of its own); `blocked` → Blocked; `done` → Done. Without this, an agent working
  untracked would vanish from tab 1 [inferred].
- **Filter all** (`F2`, `/requests`): threads between agents (`row.Hidden`, `now_model.go:654`)
  appear in the column their records give (a thread in review → Review); a thread with no stage
  (Other open) folds under a second line at the bottom of In progress, `› N other open`.
- **Order inside a column** keeps `sortNow`'s rule for the section it came from
  (`now_model.go:999-1075`): For you by For you's rank then the oldest first [dir: "oldest
  first"]; Blocked by the oldest alert; Review, Merge, In progress by priority then oldest.

### 3.3 Groups

Cards with the same **owner and cause** in the same column fold into one group card (`› coder · 3
tasks — review with no gate open`) [dir]. The key is today's `attentionGroup(owner, cause)`
(`now_view.go:344`), cause = the phrase up to its first `:`, extended from Needs attention to every
column; queued cards keep the blocker key (`now_view.go:358`). A group needs two or more cards.
`enter` unfolds it in place.

### 3.4 One source of truth for "waits for you"

`boardModel.forYou` is the For you column's **cards** (a group counts its members). Three readers,
one value:
- the For you column's header count;
- the header strip's count (`stripChips`, today `nowModel.strip`, `now_model.go:146`), and the
  project counts (`projects_counts.go:50`, `:128`) — both move from `len(youOf(...))` to
  `len(board.forYou)`;
- Activity's since-left line `N now wait for you` (§6).

`youOf` keeps feeding what reads its items (the walk is gone, §5), but no reader shows its
**length** to the person.

**The project counts read a snapshot, not a Model** (foureyes r1 F4): `workCountsOf(s, self, now)`
(`projects_counts.go:48-56`) has no `Model`, while `nowInput` is a `Model` method reading `m.cfg`
(`now_view.go:64-78`). Step 3 splits it: `nowInputOf(s snapshot, self string, now time.Time,
set nowSettings)` builds the input from the snapshot, `Model.nowInput` calls it with `m.cfg`'s
values, and `workCountsOf` calls it for another project. `readProjectCounts` already runs the full
poll, two ticks (`projects_counts.go:58-62`), so its snapshot holds what For you's records read
(asks, the merge queue with `Mergeable`, the person's gates, the promotion, the base offer, the
draft). The settings `nowSettings` carries (`board.no_accept_after`, `no_reply_after`) only make
`⚠` marks, never a For you card, so the count does not depend on which project's values are used. Test: a fixture with an ask, a ready merge, an amber merge, a blocked
request and a stale task: the three readers say 2 (ask + ready merge), and the amber merge is in
Merge, not counted.

## 4. Drawing the board (step 4)

### 4.1 Cards and columns

As the mock-up draws them [mock, dir]:
- Line 1: the task in bold on the left; `owner · age` dim on the right.
- Lines 2-3: the state detail, dim; coloured words only: `ready`/`green` and `✓ a/n` green, `⚠`
  amber (the glyph alone), `✗` red. The `phrase` builder already makes these words
  (`now_model.go:720`); the card reuses it through `nowScrub`.
- Line 4: the card's own keys, dim (from `actions`, §5's keys).
- A blank line between cards. The selected card: accent bar `▌` plus the selection background.
- Cut on a word (`Fit` cuts on a cell today; step 4 adds the word cut for card lines).
- Column header: the name and its count, For you's in orange, Blocked's in red, the others dim.
- The Flow line and master's line go: the counts are the headers, master's question is a For you
  card, master's history is the chat (§9) [dir]. busmon-future §3's alert line stays.

### 4.2 Width

A column needs **36 cells**, a gap 1: `k` columns need `37k − 1` cells. All five need 184.
- **At 184 or more**: five columns, widths shared.
- **Below** [dir]: the selected column and its neighbour, and the strip
  `‹ For you 3 · In progress 4 · Review 3 › Merge 2 · Blocked 2` beside the tabs, the two shown
  between `‹` and `›`. Q3 (§12) asks whether to show as many columns as fit (3 at 110, 4 at 147)
  instead of two; the recommendation is "as many as fit".
- **One column** below 73 cells (80-column terminals keep two).
- These widths are the board's **inner** width; the panel's border and gutter come on top, so a
  terminal needs a few more columns (step 4 states the exact figure from `layout.go`).
- **The Agents panel folds** to its one-line summary (today's `types.go:373` words) when the board
  is below five columns [dir]. `enter` or a click on that line unfolds it until the next resize;
  `a` keeps its meaning (dormant agents, `keys.go:301`).

### 4.3 The drawer

`enter` on a card opens today's drawer under the board (`nowDrawer`, `now_view.go:536`), not a
page: the board keeps its top rows [mock]. Its content is today's (review line, head, CI, the
thread with two lines per message and `› N older`, the keys). `esc` closes it.

## 5. Keys on the board (step 4), and Triage removed (step 5)

Every binding below is a row in `keys.go`'s `nowBindings` (or the panel list), so
`TestFooterMatchesBindings` and `TestHelpListsEveryBinding` (`keys_test.go:8`, `:95`) cover each.

| Key | Board | Today, and the conflict |
|---|---|---|
| `←` `→`, `h` `l` | previous / next column that is not empty (the person, 2026-12-24; a note with no card counts as empty); with none that way, nothing. A click still selects an empty column | `←`/`→` switch tabs on every tabbed panel (`keys.go:274-275`). They stop doing so **on the Board only**; Plan and Activity keep `←`/`→` for tabs; tabs are `1-3` everywhere. `h` is free; `l` is bound on the Services page only (`keys.go:466`, `OnPage`) |
| `↑` `↓`, `j` `k` | previous / next card in the column | same keys (`keys.go:277`) |
| `enter` | the drawer; on a group or `› N queued`, unfold | `keys.go:289` |
| `!` | answer the card's ask | `keys.go:297` |
| `m` | merge (the typed-yes dialog) on a `Mergeable` card; elsewhere the footer says why | `keys.go:287` |
| `c` | **Q2**: recommended, the chat to the card's owner (master when none or the person), with the card's suggested act prefilled (an unclosed review: `close <task> if merged, else challenge a reviewer`); sent only when the person sends | `c` is "chat with master" today (`keys.go:315`); the directive's `c close/challenge` would take it back. busmon closes nothing itself: a close or a challenge is an agent's act (`agentbus request done`, `challenge`), so the person's `c` can only ask for it |
| `w` | nudge: the chat to the card's owner with `nudge: <the ⚠ text>` prefilled (busmon-future §8.5, Q3 there) | `w` answers the open question or writes to master (`keys.go:298`); off the Board it keeps that meaning |
| `T`, `/triage` | the cursor to the first For you card; after an answer or a merge, to the next For you card by itself | `T` opens the triage summary page (`keys.go:296`) |
| `R` | the Activity tab, filter since-left (§6); `R` there: back to the normal filter | `keys.go:312` opens the recap window |
| `F2`, `/requests` | the Board with filter all (§3.2) | `keys.go:310` |
| `d` | the Done column | `keys.go:314` |
| `f` | filter: agent, task, `⚠ only` | `keys.go:291` |
| `space` | fold or unfold the selected group or `› N queued` line | today it folds a Now section (`keys.go:285`); sections go |
| `x` | close the selected untracked thread, after `y` (filter all shows them, §3.2) | kept (`keys.go:288`) |
| `+` `-` | raise or lower the selected card's request or plan priority | kept (`keys.go:303-304`) |

**Triage removed** (step 5): `ovTriageSummary`, the `walk` type and its page stack
(`triage.go:19-160`) go. What survives is the **order** (For you's rank, then the oldest) and the
**auto-advance**: after a terminal act on the selected For you card (`walkDone`'s triggers today,
`triage.go:143`: an answer, a send, a merge yes), the cursor moves to the next For you card. Help,
footer and palette lose the triage page; `T`'s help says "jump to the first For you card".

## 6. `R`: Activity since-left; the recap window removed (step 6)

- What is **owed to the person** (the recap's For you section, `recap_model.go:127-202`) is already
  For you cards: not repeated [dir].
- Everything else becomes the Activity filter **`since-left`**: one event per line, newest on top,
  `time · who · text`, from the recap's sources (reports, verdicts, master's messages, completed
  changes, resumes, swaps, health transitions, pause and service changes; `recap_model.go:257-316`).
  Health lines dim, except a transition to warn or fail.
- Its header line: `since you left 07:16 → 07:50 · 13 events · 2 now wait for you → For you on tab
  1` [mock]. "Since you left" is `cfg.priorVisit` (`main.go:885-887`), as today. `2` is §3.4's value.
- The "history is limited to…" warnings (`recap_model.go:280-281`) move to F1's help, once.
- `Y` copies the filtered list as text. `Y` is a page binding today (`keys.go:435`, `OnPage`), so
  step 6 adds an Activity panel binding (`Y`, `Panels: activityOnly`) and its help line.
- The recap window's code (`recap.go`, the `ActRecap` overlay) goes; `buildRecap`'s readers stay
  as the filter's source. The Projects page keeps its own `R` "read again" (`keys.go:532`).

## 7. Header icons, hover and click labels; `servicesLine` removed (step 2)

### 7.1 One word per service, an icon

- **`servicesLine` goes** (`services_footer.go:126-181`, its call `tea_view.go:259`). What it said
  that the header does not say moves to the header's word: `paused`, `held (<provider> quota)`,
  `missions running · tests 12/40` while a mission runs. The header keeps **one word per service**:
  `dispatch ready`, `missions armed` (lease live) [dir].
- **Icons** replace the dot and the name, coloured by state, then the word. `display.icons`
  decides (`config/keys.go:171`; no new key):

| Service | `nerd` | `font` / fallback | `off` (today) |
|---|---|---|---|
| bus (Redis) | nf-md-bus U+F00E7 | `⇄` | `● bus ok` |
| health (checks) | nf-md-heart_pulse U+F05F6 | `♥` | the health pill |
| dispatch | nf-md-send U+F048A | `➤` | `● dispatch ready` |
| missions | nf-md-rocket_launch U+F14DE | `⚑` | `● missions armed` |

  The four Nerd glyphs are Material Design icons in the supplementary private-use plane; each is
  measured as the provider icons are (one or two cells, the existing width rule), and all join
  `IconGlyphs` (`theme.go:490`); the fallbacks join `UIGlyphs` (`theme.go:521`), whose closed-set
  test covers them. Narrow header: the icon stays, the word goes first.

### 7.2 Hover labels

- When the mouse rests on a header icon, a provider icon in the gauges or an agent's flag cell,
  busmon draws a one-line label just below it: `bus — Redis broker reachable (ok)`, `health — 3
  checks to do · F5`, `dispatch — delivers messages to agents (ready)`, `missions — mission
  runner: lease live, 0 running`. It goes on a move off the target, any key, or after 4 s.
- **Labels are fixed busmon strings plus the state word**: never agent text, so no `Preview` path
  is needed [dir].
- **Motion is not input outside the idle view** (foureyes r1 F3). `isInput` counts
  `tea.MouseMotionMsg` (`idleview.go:14-16`), and `update` then sets `ui.lastInput`
  (`tea_model.go:333-338`), which gates the idle view (`idleview.go:26`) and Activity's follow
  resume (`idleview.go:56`). Under all-motion a pointer resting over the window would reset both
  forever. So `isInput` takes a motion only while the idle view is up (it wakes it, today's rule);
  in the normal view a motion, even one that changes the hover target, sets no `lastInput`.
  Test: 500 motions over 10 minutes of a fake clock leave the idle view to come and follow to
  resume; one motion in the idle view still wakes it.
- **Motion events.** The normal view switches to `MouseModeAllMotion` (`tea_view.go:17`). A
  `MouseMotionMsg` is hit-tested against the header spans (`headerLayout`'s `[]headerSpan`, with
  new hit kinds per service and per provider icon) and the Agents panel's flag cells; the model
  changes only when the hovered target changes.
- **The cost.** bubbletea calls `View()` after every message (§2), so "redraw only on a change" is
  not free: a burst of motion events would render the whole grid each time. busmon keeps the last
  rendered frame and a revision number in the view cache (`tea_cache.go:15`, a pointer, so the
  value receiver of `View` can use it); a motion event that does not change the target does not
  bump the revision, and `View` returns the cached frame. **Every other message bumps it**
  (keys, ticks, tail batches, fades, resizes), so a cached frame is never shown after anything
  but a same-target motion. Test: 500 `MouseMotionMsg` over one
  icon render the grid once; a move to a second icon renders once more.
- **A click** on an icon shows the same label (terminals and tmux without motion reporting).
  `hitHealth`'s click keeps opening F5 (`queue_strip.go:113`): the label shows and F5 opens.
- **F1** lists the legend (icon, name, what each word means) for keyboard users.

## 8. Authority

No new grant. busmon writes only what the person sends, as today: the board's `c` and `w`
prefill a draft the person sends; `m` keeps merge-ready's typed-yes dialog; `!` keeps the ask
panel. Hover labels read only the poll's snapshot. The one change in sending is the key: `Enter`
sends (§9). Whether a paste can send depends on the terminal (security r3 K1, reviewer-codex r6):
- where the terminal does bracketed paste, it arrives as `tea.PasteMsg` (`tea_model.go:505-510`),
  not as an `Enter`, so pasted text with newlines stays in the input [code];
- where it does not (some SSH or mosh clients, a web or serial console, a multiplexer set without
  it), a paste comes as key presses, each newline as `Enter` and each tab as `Tab`. busmon's own
  **deferred keys** (§9) reduce the risk there, best effort, not a guarantee (reviewer-codex r4):
  `Enter` and `Tab` act only once the input has gone quiet, so a key already queued behind them
  turns them into text [ours].
  - **Guaranteed** without bracketed paste, when the paste reaches busmon with no gap over 50 ms:
    a pasted `Enter` or `Tab` followed by more pasted bytes never sends and never switches agent,
    whatever the line's length (`ab\rcd\r` stays one draft); a key-paste's last `Enter` never
    sends once the paste held an earlier `Enter` or `Tab` (the run, §9).
  - **Not guaranteed**: a one-line paste ending in `Enter` (`yes\r`) sends that line, exactly as
    if the person had typed it, since nothing tells the two apart; a paste the terminal or the
    network delivers with a gap over 50 ms sends the part before the gap as one message, the
    rest stays as a draft (addressed to the next agent if the gap fell after a pasted `Tab`).
  - Only bracketed paste makes a paste never send. Q4 (§12) asks the person whether to accept
    this limit or to have `Enter` insert a newline on such terminals.

The board's `c` and `w` prefill (§5) is drawn from agent-derived text (a task name, a `⚠` text).
Since one `Enter` now sends it, the prefill is built from the card's **displayed** strings: each
agent-derived part through `DetailText`, on one line (newlines and controls become a space), so
the draft the person sees is exactly the text that `Enter` sends.

## 9. The chat window (step 7; amends busmon-future §8)

Everything busmon-future §8 decided stands: the history's sources (§8.2), `you` only for entries
busmon sent itself and `(unverified)` otherwise, `CmdReply` with the ref (§8.3), the pending
question with numbered options and typed-proof asks refused in the thread (§8.4), `Tab` to the
next agent, `c` everywhere, no new polling. Changed [dir]:

- **Window**: a full-height overlay; at 40 rows or more, the bottom two thirds with the board
  visible above. The transcript **sticks to the bottom** while the person is at the bottom; scrolled
  up, a `↓ 2 new` marker shows instead of a jump.
- **Messages**: sender and time on one line (`you` in the accent, the agent in its role colour),
  the text indented under it, wrapped, Markdown through `renderMarkdown` (which runs `DetailText`
  first, `markdown.go:89`). A long report folds to 6 lines with `↵ enter to read all`. A blank line
  between messages; day separators.
- **Input**: 3 lines, grows to 6. **`Enter` sends**; `Alt+Enter` and `Ctrl+J` insert a newline;
  `Ctrl+S` still sends. Placeholder `Write to master…`. A failed send keeps the text
  (`tea_input.go:228`).
  - **Deferred keys** (§8; security r3 K1, foureyes r4 F1-F3 replaced r4's timed burst guard,
    which measured gaps at `Update` and so counted each `View`, 6-20 ms a key on fixtures). In the
    chat's text field (not the `@` list, not `to:`), `Enter` and `Tab` do nothing at once: each
    sets a **pending key** `{kind, seq, inRun}` and returns `tea.Tick(50ms)` carrying `seq`.
    - **Any input message** (a key, a paste) that `Update` handles while a key is pending first
      turns it into text at the cursor, a newline for `Enter` and four spaces for `Tab` (as a bracketed paste's tab becomes, `insertPaste`,
      `tea_compose.go:209`, foureyes r5 nit), sets the **run** (below), then is handled itself; an `Enter` or a
      `Tab` there becomes the next pending key. So `para1\r\rpara2` gives two newlines, and a
      line of 1-3 characters is no different from a long one (F2).
    - **The tick** with the pending `seq`: a key pending since outside a run (`inRun` false, read
      when the key was set, so the order of two ticks due at once does not matter) acts: `Enter`
      sends and `Tab` goes to the next agent, as today. One set inside a run becomes text too: the paste's own last `Enter` (`ab\rcd\r`)
      never sends (F2), its `Tab`s never switch agent (F3). A tick whose `seq` is not pending is
      dropped.
    - **The run** is "keys are arriving as a paste": set when a pending key is turned into text,
      cleared by a quiet tick, a `tea.Tick(50ms)` re-armed (new `seq`) by each input message while
      the run is set, ending it when it fires with no input after it. While set, the input shows
      a dim `pasted as keys · enter sends`. The person's next `Enter`, after the run ended, sends.
    - **Why the order holds, whatever `View` costs** [code]: the input reader decodes one read's
      bytes and sends each event in turn on the program's unbuffered channel
      (`ultraviolet` `terminal_reader.go:231-234`, `StreamEvents(p.ctx, p.msgs)` from `tty.go:88`);
      a tick's message reaches the same channel through `p.Send` (`tea.go:755-756`, `:1211-1215`).
      When `Update` handles the `Enter`, the reader is already blocked sending the next key, and a
      channel's blocked senders are served first-come (Go's `sendq`), so the key goes in before a
      tick started after it, even with a 100 ms `View`. Across reads, the next read is taken as
      soon as the last event of the previous one is handed over.
    - **Residual** (stated, not closed): a key-paste the network splits with a gap over 50 ms
      between packets acts at the gap (the part before it sends as one message); a one-line
      key-paste ending in `Enter` sends that line, as if typed; a person's own key within 50 ms
      after `Enter` turns it into a newline (fails safe: nothing leaves, the hint shows).
      The input always shows its `to:` agent, so a draft moved by a `Tab` after a gap is seen
      before it is sent (security r5 note).
      `Ctrl+S` is not deferred: it turns a pending key into text, then sends. The values are
      constants in the compose, not settings.
    - **On Q4 option 2** only: one setting `compose.enter_sends` (Bool, default true, ReadBy
      busmon) beside `compose.at_path` and `compose.context_key` (`config/keys.go:213`, `:223`; no
      `compose.enter_sends` exists there today, `grep -n enter_sends config cmd` at `2e76e512`).
      False: `Enter` inserts a newline at once (no deferral), `Ctrl+S` sends; the input's
      placeholder says `ctrl+s sends`. Test: with it false, `yes\r` as keys sends nothing.
  - `Alt+Enter` is a `keyEnter` with `Alt` set (`tea_key.go:42-43`): the compose switch at
    `tea_compose.go:936` gains the case. `Ctrl+J` needs `'j'` in `teaCtrl` (`tea_key.go:18`) and a
    `keyCtrlJ` code: a raw LF decodes as `ctrl+j`, since the decoder maps SOH..SUB to the letter
    plus Ctrl (`github.com/charmbracelet/ultraviolet` `decoder.go:1162-1165`, foureyes r1). The test
    feeds the decoded message.
  - In the `@` completion list `Enter` keeps inserting the path (`keys.go:404`); with the `to:`
    field focused it keeps moving to the text (`tea_compose.go:933`).
  - The compose window **is** the chat (busmon-future §8.1), so `Enter` would send in every
    compose, `I`'s long directives included, whose help says "several lines, Ctrl+S sends"
    (`keys.go:308`). The directive asked it for the chat; Q4 (§12) asks the person to choose.
    Recommended: everywhere, one rule, `I`'s help rewritten.
- **Live**: the sent message shows at once, dim `sending…` until the bus id returns; master's
  replies arrive through the existing poll; `master is working…` while master's state is working.
- **No `bubbles` dependency (decided).** busmon draws on its own grid and already has the hard
  part, the compose editor: multi-line editing, undo and redo, selection, the `@` completion,
  chips, image paste, dead keys (`tea_compose.go`, `keys.go:379-394`). `bubbles/v2` textarea has
  none of the chips, completion or undo busmon's users rely on, and its viewport renders strings,
  not busmon's `Line` cells, so either part would be wrapped in an adapter. The transcript is a
  small viewport: a slice of rendered lines, an offset, the stick-to-bottom flag and the new-count;
  Activity's scroll code (`activity_scroll_test.go` covers it) is the model to follow. The binary
  does not grow and `go.mod` does not change.

**Untrusted text at length** (security): every agent line goes through `DetailText` or
`renderMarkdown`; the fold at 6 lines is drawn from the rendered lines, never by cutting the raw
text, so an escape sequence cannot be split across the fold [inferred, the test checks it].

## 10. Build steps (each a small PR into dev, the usual reviewers, goldens at 80×30, 120×40, 160×45)

1. **This spec** (architect).
2. **Header icons, hover and click labels, `servicesLine` removed** (§7). Tests: three icon modes
   × wide, medium, narrow headers (goldens); the paused and held words in the header; a mission run
   shows `missions running · tests n/m`; hover target change renders once (500 events, §7.2); the
   label clears on a key, on moving off and after 4 s (a fake clock); motion in the normal view sets
   no `lastInput` (idle and follow resume still come), and one motion still wakes the idle view; a click shows it, F5's click
   still opens Health; the F1 legend; the new glyphs in `UIGlyphs`/`IconGlyphs`.
3. **Board model** (§3): `boardOf` on top of `nowOf`, no renderer change. Tests: one fixture per
   row of §3.2's table, each placing its card in one column; the precedence (a task with an ask and
   a blocked request is For you; blocked and an amber merge is Blocked; an amber merge and review is
   Merge); a `Mergeable` merge is For you, an amber one Merge; each health record makes a `⚠` and
   leaves the column; an unclosed review in Review with its `⚠`; one fixture per plan state of the
   plan table (a mission-blocked plan task with no board record in Blocked); `nowInputOf` from a
   snapshot gives the Model's count (`workCountsOf` equals the column on the same snapshot); the
   unfolded queued card with a `⚠`; untracked `working`, `idle`, `waiting` in In progress, `blocked` in Blocked, `done` in Done;
   groups (two cards fold, one does not); §3.4's count test (For you column = header strip =
   project counts = Activity's line). No row key appears in two columns.
4. **Board renderer and keys** (§4, §5 without Triage): five columns, the strip below 184 cells,
   the drawer, the Agents fold, tab 1 named "Board", Now's section code removed (`fillNow`'s
   sections, Flow and master lines). Tests: the key table of §5 in `TestFooterMatchesBindings`
   and `TestHelpListsEveryBinding`; `←`/`→` move columns on the Board and switch tabs on Plan and
   Activity; `c` and `w` prefill and do not send; `c` then the send key (`Ctrl+S` until step 7) sends exactly the visible
   draft, on a card whose task and `⚠` text hold a newline, `\x1b[2J` and a bidi control; `space` folds a group, `x` and `+ -` act on a
   card; goldens at the three sizes plus 236×60 (five
   columns).
5. **Triage removed** (§5): `T` and `/triage` jump; the auto-advance after an answer, a send and a
   merge yes; F2 is the Board with filter all.
6. **`R` → Activity since-left** (§6): the filter, its header line, F1's history notes, `Y` copies
   the list; the recap window removed; `Y` bound on the Activity panel. Test: the header's "now wait for you" equals the For you
   column.
7. **The chat window** (§9 = busmon-future step 4, amended). busmon-future §13 step 4's tests,
   plus: `Enter` sends, `Alt+Enter` and `Ctrl+J` insert a newline, a paste with newlines does not
   send; the deferred keys, with ticks delivered by the test after the keys (the order §9
   proves): `line1\rline2`, `para1\r\rpara2`, `ab\rcd\r` and `x\ty` as key messages give one
   draft holding exactly their text and send nothing, the agent unchanged; then the run's quiet
   tick, `Enter`, its tick: one message holding the whole draft; a typed `Enter` alone then its
   tick sends; `Tab` alone then its tick moves to the next agent; a stale `seq` is dropped;
   `Ctrl+S` with a pending `Enter` sends the draft with its newline. One end-to-end test through a
   real `tea.Program` (`tea.WithInput` on a pipe, `options.go:47`), whose `View` sleeps 40 ms:
   `line1\rline2\r` written in one write sends nothing within 500 ms (foureyes r4 F1). The
   residuals of §8 are pinned too, so a change to them is seen (reviewer-codex r5): `yes\r` as
   keys then its tick sends `yes` (the one-line case, default setting); `ab\r`, its tick, then `cd\r`,
   its tick: two messages, `ab` and `cd` (the delayed-packet case: one message per part, the gap
   falling where the tick does); `Enter` in the `@` list inserts; stick-to-bottom versus `↓ N new`; a 200-line report folded
   to 6 lines; a reply holding `\x1b[2J` and a bidi control drawn inert, across the fold; goldens at
   80×30, 120×40, 160×45. **Security on this step.**

Then busmon-future steps 5-7 as planned. Each step adds its `docs/operator-notes.d/<task>.md`
fragment. The person reviews the board live after step 4, before steps 5-7 go in [dir].

## 11. What is not in this note

- Plan (tab 2) is unchanged; busmon-future §11.1's open points stay open.
- busmon-future §11.2's Activity chips and `t` are not built here; the since-left filter is the
  only new Activity filter.
- No new setting, except `compose.enter_sends`, and only if the person picks Q4 option 2 (§9):
  thresholds are today's (`board.no_accept_after`, `no_reply_after`, the 24 h review), the 36-cell
  column, the 4 s label and the 50 ms of the deferred keys are constants.

## 12. Questions for the person

Each one an ask from master, recommended option first.

**Q1, l'ordre des colonnes.** La maquette dessine For you · In progress · Review · Merge · Blocked,
et le texte de la directive les liste For you · Blocked · Merge · Review · In progress. Je propose
de lire la liste de la directive comme l'ordre de priorité (une carte va dans la première colonne
dont la règle s'applique) et de garder l'ordre de la maquette à l'écran :
1. Écran dans l'ordre de la maquette, priorité dans l'ordre de la directive (recommandé)
2. Écran dans l'ordre de la directive (Blocked en deuxième)
3. Autre

**Q2, la touche `c` sur une carte.** Aujourd'hui `c` ouvre le chat avec master partout. La
directive met `c` = « fermer ou relancer ». busmon ne ferme rien lui-même : fermer une demande ou
relancer une revue, c'est un agent qui le fait. Proposition :
1. `c` ouvre le chat vers l'agent de la carte (master s'il n'y en a pas), avec l'action proposée
   déjà écrite (« ferme <tâche> si elle est mergée, sinon relance une revue ») ; rien ne part sans
   Entrée (recommandé)
2. `c` reste le chat avec master, sans texte pré-rempli ; la fermeture passe par le tiroir de la
   carte
3. Autre

**Q3, terminal moyen.** Cinq colonnes demandent 184 colonnes pour le tableau lui-même (un peu plus
de terminal, avec le cadre). En dessous, la directive
montre 2 colonnes (la sélectionnée et sa voisine). Proposition :
1. Autant de colonnes qu'il en tient (3 à 110 colonnes, 4 à 147), la barre ‹ › montre les autres
   (recommandé)
2. Exactement 2 colonnes sous 184, comme la maquette étroite
3. Autre

**Q4, Entrée dans la fenêtre d'écriture.** Dans le chat, Entrée envoie et Alt+Entrée va à la ligne.
La fenêtre d'écriture (`I`, les longues consignes) est la même fenêtre. Une limite à connaître :
un terminal sans « collage entre crochets » (certains clients SSH ou mosh, une console web) livre
un collage comme des frappes, chaque retour à la ligne comme une Entrée. busmon retient alors
Entrée et Tab un court instant, ce qui garde un collage de plusieurs lignes en brouillon, mais un
collage d'une seule ligne qui finit par un retour (`yes` + Entrée) part comme si vous l'aviez
tapé, et un collage coupé par le réseau peut envoyer sa première partie. Seul le collage entre
crochets l'empêche à coup sûr. Proposition :
1. Entrée envoie partout, Alt+Entrée (ou Ctrl+J) va à la ligne, Ctrl+S envoie toujours ; la limite
   ci-dessus est acceptée (recommandé)
2. Comme 1, plus un réglage « Entrée envoie » (oui par défaut) à mettre à non sur un terminal sans
   collage entre crochets : Entrée y va à la ligne et Ctrl+S envoie
3. Entrée envoie seulement dans le chat ; dans `I`, Entrée va à la ligne et Ctrl+S envoie, comme
   aujourd'hui (la limite reste dans le chat)
4. Autre
