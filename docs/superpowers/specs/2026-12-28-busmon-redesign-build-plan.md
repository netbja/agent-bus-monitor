# busmon's redesign: build plan from mock-up E, version 8

Status: for review. Asked by master `1798459416342-0`. The person accepted version 8 on 2026-12-28
(`1798459406909-0`), with the assumptions its notes list.
Every file:line was read at origin/dev `096814464`. "v8" is the mock-up, "r3" is
`2026-12-21-board-plan-chat-r3-plan.md`, "dev review" is `2026-12-22-dev-review-design.md`.

The mock-up is outside this repository, on the person's machine:
`/data/projects/agent-bus-monitor-doc/ux-refonte/e/` (`NOTES.md`, `index.html`, `captures/`). A capture
named below is a file of `captures/`. **Its data is invented: copy the layout, never a figure.** Where
this file and a capture differ, this file is right.

## 1. What is left

| Already on dev | PR |
|---|---|
| `Ctrl+L` empties the text being typed | #1392 |
| the `☾`/`☼` switch and `/theme` | #1393 |
| the state line under the header, on every page | #1394, #1396 |

#1395 is broker work. The merge confirmed with `y` or a click is `ui-merge-y`, in progress: this plan
starts from it and does not change it.

Twelve PRs are left, in the person's order: the Board, then the Plan, then the rest.

| # | Name | Content | After | Class expected |
|---|---|---|---|---|
| 1 | `uxB1` | Board: no For you column, the "For you" line above the columns | `ui-merge-y`, tests A1 | normal |
| 2 | `uxB2` | Board: titles on the cards, the selected card's line, a card opens in a window | 1 | normal |
| 3 | `uxB3` | The chat beside the page, one pane at the right | 2 | **risky** (`config/**`) |
| 4 | `uxP1` | Plan: one row per group, the task numbers under their state | 3, tests A2 | normal |
| 5 | `uxP2` | Plan: several groups open, `F`, `W` | 4 | normal |
| 6 | `uxR1` | The agents: one line, at work, all; the context bar; `X` | 5, tests A3 | normal |
| 7 | `uxR2` | The look: areas by background, no frames, light and dark | 6 | normal |
| 8 | `uxR3` | The movements | 7 | normal |
| 9 | `uxR4` | The command line at the bottom; the projects in a window | 7 | normal |
| 10 | `uxR5` | Activity takes History in | 8 and 9 | normal |
| 11 | `uxR6` | Settings and usage redrawn, `/system` | 10 | normal |
| 12 | `uxR7` | Keys, help and tour made to agree | 11 | normal |

The class is what `agentbus review class` says on the committed head, not this column. **Only PRs 8 and 9
run in parallel**, one coder each: they share no source file (§6.3, §6.4). A golden or a line of
`acceptance-landed` both change is redone by the second to merge. Every other PR waits for the one before:
the first seven share `board_view.go`, `tea_layout.go` or the goldens; `uxR5` shares `activity.go` with
`uxR3` and `keys.go` with `uxR4`; `uxR6` shares `keys.go` with `uxR5` and `palette.go` with `uxR4`. Each PR
starts from `origin/dev`.

**Not in this plan: the broker's screens.** They come after the native broker's migration: the stopped
broker (`190-7-broker`), the file size and broker columns of the projects window, `/backup`, and the
move of "Back up now" out of the settings. Until then what dev draws there stays.

## 2. What this replaces

- **r3 §7** (For you as a list pinned in the chat, with a bell; `cs1a` and `cs1`): not built. v8 puts it on
  a line above the columns. **Kept from §7.6, and used by `uxB1`:** the table that gives a card with an
  entry its column, "drawn once, never in Blocked", "never in a group", and the one count.
- **Plan tasks** `chat-sidebar-spec`, `chat-sidebar-1` and `chat-sidebar-2`: replaced by `uxB3`.
  `r3-pr11` is replaced by `uxR7`. `r3-pr10` (the sound picker) stands and is independent. The plan file
  is the person's approved text, so this spec does not edit it: master takes these changes into the next
  draft.
- **Dev review §B**, "a second click changes nothing": v8's assumption 5 makes it open the card.
- **Dev review §A.1 rule 3**, "the id, never the title": v8's assumption 2.
- **r3 §1.5**, "one group open": v8's assumption 6.

## 3. Rules every PR keeps

1. **Consent.** What sends an answer or a yes is unchanged: the typed proofs, `ui-merge-y`'s dialog, the
   guardrail word. This plan moves where they are drawn. The key that opens something, pressed twelve
   times from the start, sends nothing.
2. **Only what the screen draws now is answered.** A window that is clipped answers nothing.
3. **No new read of the bus and no write**, except where a PR says so. The view of the agents, the open
   chat and the hidden messages are kept in busmon's local file (`localcache.go`), never on the bus.
4. **Unknown is `?`**, never the last good value and never zero.
5. **Without colour** and with 16 or 256 colours every state still has its own sign or word.
6. **Kept though v8 does not draw it:** the eight steps of a task at work and their bar on the card, the
   priority mark, `⚠` and `⧗` marks, a group of three cards or more with one cause, the Done column (`d`),
   the Queue's filters, `Ctrl+Z` after `Ctrl+L`, the "+N alerts" count, Activity's `m` `N` `z` `Y`,
   History's audit and thread, tab `4` on a narrow screen, `D` (reset a settings group), the lists of
   sounds and languages, the set-up of a notification target.
7. **Goldens** are regenerated in the PR that changes them and read one by one in its review. A PR that
   changes no layout changes no golden.
8. Each PR adds one fragment in `docs/operator-notes.d/`, and updates the README and `docs/` lines that
   become false.

## 4. The Board

Captures: `190-1-board`, `120-1-board`, `190-1b-queue`, `190-1c-card`, `190-1f-inspector`,
`190-5-question`, `190-6-merge`, `190-1e-report`.

### 4.1 `uxB1`: the For you line

**Rows, from the top:** master's sentence (two lines at most, `masterLine`), the For you line, the
columns, the Queue's line. When rows are short, master's sentence goes first, then the blank rows. The
For you line and one card per column stay to the last. The line outlives the card: no
screen draws a card's title and not the line.

**Columns:** In progress, Review, Merge, Blocked, and Done with `d`. `boardForYou` goes.

**A card with an entry** takes the column r3 §7.6's table gives it, amber, first in its column. An entry is
any item but master's chat reply (`chat`), as in that section. One addition: **a plan task that is the
person's** (`planPlace`, word `decide`) has no stage today and so no card. It is placed in In progress
with `◆ yours`.

**The line:** `For you 3  T  ◆ merge <title>  ◆ answer <title>  ◆ read <title>`, oldest first.
- One count, computed once on `boardModel`: the header's, the line's, the projects page's and the calm
  screen's are the same number. Today they are not all: `forYouCount` counts cards, `actions` counts
  items with chat replies.
- **An entry's title** is its card's: the task's title, its id when it has none, `PR n` for a merge with no
  task. With no card: the ask's title, the report's first line, the waiting agent's name,
  `plan <name> draft`, `promotion to main`.
- What does not fit is counted, "+2 more". A word is never cut; a title is, with `…`.
- With none: "Nothing waits for you". If a source could not be read, it says what is not known, and never
  "nothing": `For you ? not known: questions, merges, coder`, the asks, the merge queue and the agents at work
  whose terminal is not observed (`unobserved`, `board_view.go:709` today), only those not read.
- An entry with no stage has no card and is on the line only: a report, an agent that waits, a draft, a
  promotion, and **an ask whose task has no record on the Board, even when it names one**. An ask is an
  item, never a stage (`recordPlace`, `board_model.go:335`).

**`T`, or a click on an entry,** goes to it, then `T` to the next, wrapping. On a card's entry it selects
the card. A report, or an ask that has no card, opens in the chat; an agent that waits and holds no task,
a draft and a promotion open in master's chat at their item, as `T` does today; from `uxB2` such an ask opens in a
question's window. From another tab it goes to the Board first. Until `uxB2` draws the
window, `T` selects the card and Enter acts as today (`boardEnter`).

**Files:** `board_model.go` (`boardOf`, `planPlace`), `board_view.go` (`boardColsOf`, `cardStage`, `fillBoard`),
`triage.go`, `chat_inbox.go` (`inboxOpen` reads `board.You`), `diag_scope.go`, `plan_matrix_model.go`,
`projects_counts.go`, `idleview_draw.go`, `merge_yes.go` (comments), `tour.go`, `docs/architecture.md`.
The readers come from `git grep -n 'boardForYou\|forYouCount()\|inboxStrip(\|\.actions()\|board\.You\|b\.You' 096814464 -- cmd/busmon ':!*_test.go'`:
20 lines in 8 files. `chat_inbox.go:81`, `diag_scope.go:43` and `plan_matrix_model.go:66` ask which cards
have an item, chat replies included: they keep reading that list. The challenge also names what is left of
`git grep -n -i 'for you'` over the whole repository, uncut.

### 4.2 `uxB2`: titles, the selected line, the window

- **Line 1 is the task's title** (the plan's, else the request's first line), cut with `…`, then the age.
  With no title: the id, as `cardTitle` gives today. It goes through `nowScrub` and `Preview`: a title is
  agent-written text.
- **Line 2** is unchanged: the owner, the state or the steps' bar, the `◆` word.
- **Under the columns, the selected card in full:** `▶ <title>  <owner> · <state> · <id>`. This is where
  the id is. It is not drawn while the inspector is, which has all of it.
- **Enter, or a click on the card already selected, opens it in a window** over the columns: its title,
  id, group, owner, state, what it waits for, then its actions as buttons that name their key. The
  actions are the footer's for that card (r3 PR 4's rule), so nothing is offered twice or missing.
  `v` keeps the whole page.
- **A question's window** holds today's ask page: its context, options and free text. **No option is
  chosen when it opens**, so Enter sends nothing until a digit, an arrow or a click has chosen one. Digits do
  not change the tab while it is open. A typed-proof question (retro) keeps its typed answer.
- **A merge's window** says what it merges. `m` there opens `ui-merge-y`'s dialog, unchanged.
- `Esc`, or a click outside, closes the window and keeps the draft of an answer. `T` inside it goes to
  the next entry.
- **The `◆` mark:** `◆ question` and `◆ merge` open the card's window; `◆ prompt` still opens the terminal
  and `◆ answer` the chat at that report.

**Files:** `board_view.go` (`cardTitle`, `cardOf`, `boardClick`, `boardMark`), `now_keys.go` (`boardEnter`), new
`card_window.go`, `tea_reader.go` (the ask page drawn in a window), `keys.go`, `tea_update.go`.

### 4.3 `uxB3`: the chat beside the page

- **From 151 columns** the chat is beside the page, on every tab. Under 151 it opens over it, as today.
  151 is the Board's need plus the chat's least: four columns of 26 and their gaps are 107 cells, 4 more
  for the edges, 40 for the chat.
- **Its width** is `chat.width` percent of the screen, between 40 cells and what leaves the page 111.
  The default goes from 60 to 40 (`config/keys.go:217`; the range 40 to 80 stays). A width the person set
  is theirs, inside those limits. At 190 columns the default gives 76.
- **`c` opens and closes it.** Beside the page, opening gives it no keyboard: `i` or a click in its input
  does, `Esc` gives it back and keeps the draft. Over the page it takes the keyboard, as today. With a
  question's window open, `c` does nothing and says why.
- **Four ways to close it, one path** (busmon-chat-ease §3, `chat_close.go`): `c` on the page (in the chat it is
  typed, `chat-click-focus`); `✕` at the end of the chat's header; two Esc within 500 ms (one that only closed a list, cleared a
  selection or folded the details does not count; folding the chat's card does, busmon-chat-simple §4.4; `alt+esc` is two); and the chevron, `‹`
  closed or `›` open, last in busmon's header. The draft is kept. The chevron opens it too, as `c` does.
- **`w` writes to the selected card's owner,** in the chat, with today's suggested act or nudge written in
  (`cardSuggest`, `cardNudge`). That is what `c` does on a card today, so nothing is lost.
- **Open or closed is remembered** in `localcache.go` as `"chat_open"`, true when absent. Closed, the footer
  says `c chat · 2 new`.
- **One pane at the right:** the chat, or with it closed the selected card's inspector, as wide as today
  (`fillBoard`, `clamp(inner*25/100, 36, 56)`). On the Plan, the same with its inspector.
- **A question is answered on the chat's card** (busmon-chat-simple §4, `chat_card.go`), over the page and beside it, or in
  the Board card's window. Both use one funnel, which refuses a second answer; while the window is open, the chat's card takes
  nothing.
- **`/hide-older`** hides the thread's older messages on this screen; again, they are back. A line says
  how many; the card still has what waits. Nothing is deleted.
- The input grows to six lines (eight today, `chatZones`).
- **The pane with the keyboard is marked** (busmon-chat-ease §2, `chat_focus.go`): the rule under the chat's
  header and the top of the input's box are the titles of the messages and the input. The active one reads
  `▸ MESSAGES` (`REPORT`, `QUESTION`, `AGENTS`) or `▸ WRITE`, with a heavy bar at its left; the cursor is in the
  input only while it is active. With the keyboard on the page neither is marked.
- Narrow terminal, or a resize under 151 with the chat open beside: it closes, its draft kept.

**Files:** `tea_layout.go` (a `Chat` zone), `chat_frame.go` (`chatRect`, `chatZones`), `now_shell.go` (`openChat`),
`chat_inbox.go`, `chat_rows.go`, `board_view.go` and `plan_tab.go` (the pane), `localcache.go`, `keys.go`,
`palette.go`, `config/keys.go`, `settings_ui.go` (its help text).

## 5. The Plan

Captures: `190-3-plan`, `190-3b-plan-unfolded`, `190-3c-plan-waits`, `120-3-plan`.

### 5.1 `uxP1`: groups against states

- **Top:** `v0.37   21 of 34 merged` and the plan's stacked bar; then the diagnosis ("Stuck on review · 2
  wait, the oldest 1h18 (foureyes) · 3 tasks wait behind it", `boardDiagnosis`, the Board's own); then
  `You: one merge and one answer`. The read marks, the draft's banner and the issues line stay.
- **The count is the plan's** (`plan.Count`). The word is "merged" only when every done task was merged,
  else "done", and "K done on the Board, not in the plan" stays. Which tasks count is not this PR's.
- **Columns:** merged, merge, review, working, for you, blocked, ready, waits, each with its total.
- **One row per group:** its title, `8/12`, then under each state the numbers of its tasks there, or `·`.
  The numbers are today's steps (`planMatrixTask.Step`), which restart in each group.
- **Each task is in exactly one column.** `for you` holds a task with an entry, except a merge-ready one,
  which stays in `merge`, amber. The totals' sum is the number of tasks.
- **A cell too narrow** shows the first numbers, then `+3`. Under 120 columns, or when eight columns do
  not fit beside the chat, a cell is its count alone. Under 100 columns today's compact form stays.
- **The inspector gives way to the columns.** It is at the right only when they keep 110 cells beside it;
  else it is under the list, as with the chat beside the page (`fillPlanTab`). At 120 columns, where it
  would leave them 81 cells, the capture has the numbers.
- **`You:`** counts, in words, the merge-ready tasks, those that wait for an answer, and the
  person's own that can start: "one merge, two answers and one task of yours"; a kind with none is not
  said, and with none at all there is no line. The numbers are words up to twelve.
- **A merged task stays under merged,** with a question still open or not: the question is on the Board's line.
- **A cell starts under its column's first letter** and ends before the next name. Its numbers go up, one
  space between them.
- The group bars go: the numbers replace them. The plan's bar stays.
- A click on a number selects that task and opens its group.

**Files:** `plan_matrix.go` (`planGroupRow`, `planGroupColsOf`, new columns' line), `plan_matrix_model.go`,
`plan_tab.go` (`planTabItems`, `fillPlanTab`).

### 5.2 `uxP2`: unfolding

- Enter or a click on a group's row opens or closes it: under it, one line per task, with its number,
  title, owner, state in words and age. A waiting task says after which task, by name.
- **Several groups can be open.** The tab opens with the first group that has an open task unfolded. `F`
  opens them all when one at least is closed, and closes them all when all are open.
- **`W`** lists the same tasks under what each waits for, in place of the groups; pressed again, the groups are
  back, each task under its own. Its headings, each with its count:
  Waits for you (a merge-ready task too), Blocked, In progress, In review, Can start now, Waits for another
  task.
- Merged tasks stay hidden until `d`.
- The selection stays on its task, by id, and on its screen row while the list can scroll
  (`planHoldOpened`).
- `F` is free on this tab: it is bound on the Board and on a task's page (`keys.go:377`, `:508`). `W` is
  bound nowhere (`git grep -n "runeIs('W')" 096814464 -- cmd/busmon/keys.go` finds nothing).
- Today the open group is the selected task's (`planTabItems`). It becomes a set kept apart from the
  selection, in busmon's memory only.

**Files:** `plan_tab.go` (`planTabUI`, `planSelectedTask`, `planClickGroup`), `plan_matrix.go` (`planTaskRow`), `keys.go`.

## 6. The rest

### 6.1 `uxR1`: the agents

Captures: `190-2-agents-at-work`, `190-2b-agents-all`, `190-2c-agent-open`, `190-2d-agents-more`.

- Three views on every tab, `E` from one to the next, a click picks one: **one line** (the counts, then who
  is held and why; the first time), **at work** (held first, then working), **all**. Remembered in
  `localcache.go`.
- **Held** is: no quota left, blocked, waiting at a prompt in its terminal, or with no terminal
  (`stateLook`, `promptBlocked`). The reason follows the name. Not measured is `?`, never free.
  Read when it was built: a terminal that is **lost** while work waits for the agent is held; one **stopped** or
  **parked** is off (`–`), since nothing waits for it. An agent waiting for the person, or whose terminal has not
  changed for the stuck delay, is held too. A **paused project** holds only an agent that would be free: a
  declared turn stays at work, no declared state stays `?`.
- **Context:** ten cells and the figure, green, amber from `ctxAlert`, red from `dispatch.context_urgent`: the
  levels busmon already reads, not the mock-up's 80 and 90. `X` adds the client, messages waiting,
  memory, processor and flags; again, it hides them.
- Up from the first row of the page goes to the agents. Enter or a click opens one in place: its status,
  its terminal, "write to it". Today's keys there stay (`d`, `a`, `t`).
- `X` is free outside the services page (`keys.go:525`, on that page only); `E` is bound nowhere.

**Files:** `tea_layout.go` (`FoldAgents` becomes the view), `agents.go`, `detail_agent.go`, `localcache.go`, `keys.go`.

### 6.2 `uxR2`: the look

- Areas are told apart by their background, not a frame: the page, the agents' strip and the chat, the
  selected row, the input. Windows keep a frame, the chat over the page included, and so does the Board's
  selected card (`NOTES.md`, "Asked, and drawn"). The values are `page.html`'s `:root` and `.light`.
- They become roles in `theme.go`. No colour is written anywhere else.
- **Every text at 4.5:1 at least** on its background in both modes, tested over every role and area.
- **With no colour, 16 or 256 colours** the areas are lost, so a rule separates them.
- Dark today keeps the terminal's own background (`theme.go:119`, `:155`). See §8, question 1.

**Files:** `theme.go`, `cells.go`, `listview.go`, `tea_view.go`, `chat_frame.go`, goldens. Nothing else: a PR that
changes every golden changes no behaviour.

### 6.3 `uxR3`: the movements

Captures: `190-14-dot-low`, `190-12-moved`, `190-12b-merged`, `190-12d-activity`.

- **Agent at work:** a green `●` whose light goes down and up in 2 s, in three shades, only when
  `pulsing` holds (`agents.go:651`) **and the dispatcher runs**: `pulsing` alone trusts the last
  observation for 60 s (`observedFresh`), so a stopped dispatcher would leave dots moving. Stopped or not
  known, as the state line says it (`dispatcherState`), every dot is still at the next poll. Declared only: a still `●`. Free `○`, held `!`, not measured `?`, off `–`.
- **A task that changes state** takes the card fade's tint for 2 s, on the Board (today's) and in the
  Plan. **A merged one** stays 2 s, "merged", then leaves. **A new message** tints its line in Activity.
- The state is applied at once; only its drawing lasts. Nothing is tinted at the start, after a
  reconnection or on a change of tab.
- `display.animations` off, no colour, or a stopped bus: nothing moves.
- **Cost, measured before review:** at most two redraws a second from the dots, all of them on the same
  tick, none with no agent at work. The challenge gives busmon's processor use, before and after, over
  one minute with five agents at work.
- The Plan's bar that slides: §8, question 2. Without a yes it does not move.

**Files:** `motion.go`, `tea_signals.go` (`fadeOthers`, `scheduleFade`, `fadeDelay`: the dots' tick), `agents.go`,
`plan_matrix.go`, `activity.go`, `theme.go`.

### 6.4 `uxR4`: commands and projects

Captures: `190-9c-command`, `190-15-projects`.

- **`/` opens the last line of the screen, on every page,** with what matches just above it, eight rows
  and "↓ 13 more". Up and down choose, Tab completes, Enter runs, Esc closes. The table, its order, its
  checks and its confirmations do not change (`paletteTable`, `parseCommandLine`).
- **`M`, or a click on the project's name, opens the projects in a window** over the page; Esc, `M` or a
  click outside closes it. Every action of today's page is there, with its question before it acts
  (sleep, stop, back up, delete, open here). Its columns are today's, until the broker's screens.
- A command or a window open over an unsent draft keeps the draft.

**Files:** `palette.go`, `tea_input.go`, `projects_admin.go`, `projects_delete.go`, `keys.go`.

### 6.5 `uxR5`: Activity takes History in

Captures: `190-9-activity`, `190-9b-activity-mine`.

- One journal, **newest first**, with time, sender, recipient and first line. Past the live lines, older
  days come from the history files; a period with none says so.
- `all 21` and `for you 5`: a click, or the filter word `you`. `f` filters as today by words and
  `@agent`.
- Enter opens an entry in place, with its whole text and a way to its task on the Board.
- `H` opens this tab. The audit, an entry's thread and the older days keep their keys here.
- Today Activity is oldest first and follows its tail (`display.follow`, `G`). Newest first, "following" is
  staying at the top; with the selection further down, new lines do not move it, and a line says how many
  came.

**Files:** `activity.go`, `history_page.go`, `unread.go`, `keys.go`.

### 6.6 `uxR6`: settings, usage, system

Captures: `190-13-settings`, `190-13b-checklist`, `190-13c-services`, `190-16-usage`, `190-16b-usage-read`,
`190-11-system`.

- **Settings, `C`:** one line per setting: name, value, what it changes or what wins over the file. Under
  the list, the selected one: its key, its default, when a change applies. One cursor: up and down for
  the setting, left and right for the group. Enter changes; `d` then `y` puts the default back.
  Every key of `config/keys.go` shown today is still shown: a test compares the two lists.
- **Usage, `U`:** today's five panels in the new look. The arrows or a click read one quarter of an hour.
  Two more ways in: **`/usage`**, the name of today's `/tokens` row (`palette.go:89`), which stays as an alias;
  and **a click on a quota of the state line**, which today only shows its label (`headerClick`,
  `hitProvider`). Its label stays on hover. A terminal that reports no motion loses the label, not the
  figures: the page has them.
- **`/system`**, a new row of the palette: services, health, language servers, quotas and versions on one page. `F3` and `F5` lead to
  it, at their part. The restart (`X`, then its question), the logs and the checks' details stay.
- The backup's place does not move here (§1).

**Files:** `settings_page.go`, `settings_ui.go`, `usage_overview.go`, `services_cards.go`, `health_view.go`,
`queue_strip.go` (`headerClick`), `palette.go` (`/usage`, `/system`), `keys.go`.

### 6.7 `uxR7`: the keys agree

- One table of keys (`keys.go`), read by the footer, `?`, the palette and the tour. Every key the footer
  shows has a palette row with that key. `tourVersion` goes up by one.
- Removed as doubles: `P` (same as `p`), `!` and F4 (Enter), `I` and `@` (`i`, then `Ctrl+A`). **`i` stays**: v8's
  footer has it. `/chat` replaces `/triage`, which stays as a hidden alias; `/chat <message>` sends to
  master.
- In the chat, `Ctrl+A` picks the agent and `Tab` keeps its present use. `Ctrl+R` and `Ctrl+T`, hidden since busmon-chat-simple's
  `cs3` (both go to the card, as `↓` does), are removed.
- Two keys that open the same thing at the same place fail the suite.

**Files:** `keys.go`, `palette.go`, `help.go`, `tour.go`, and every test that names a removed key.

## 7. Acceptance tests

`tests/acceptance/**` is a guardrail path: only the architect changes it, and each PR there needs the
person's typed word. So there are **three test PRs, not twelve**, each before the first PR it serves. A
test that changes asks `inForce(t, "uxB1")` which rule to hold, so it is right before and after. The names of
§1 go in `knownPRs`; each coder adds their line to `cmd/busmon/testdata/acceptance-landed`.

The tests start at 236 columns, where `uxB3` opens the chat. So the test world writes `"chat_open": false` in
busmon's local file, and the tests of the chat open it themselves.

### A1, before `uxB1`: the Board

**A test about a card gives its task a stage.** Seven tests click or read a card that only an ask, a report
or a waiting agent put on the Board. From `uxB1` it has none (§4.1). The list comes from every test under
`tests/acceptance/busmon` that calls `Ask`, `ReportNeeds` or `ReportToPerson`, or sets a status `waiting`, at
`096814464`; the others read the chat or the envelope, or put a record beside the ask (`genBoard`,
`promptCard`). With a record of its own before the PR too, a card's test holds on both sides.

| Test today | Becomes | For |
|---|---|---|
| `boardColumns`, `forYouN` (helpers) | four columns; the count read on the header | `uxB1` |
| `TestPR3RoutingProperty` | a card with an entry is drawn once, amber, in the column of r3 §7.6's table, never in Blocked, never in a group | `uxB1` |
| `TestPR3RetroPromptWaitingIsForYou`, `TestPR3ForYouBarIsAmber` | the same cards in their stage's column, amber; `bar-foryou` gets a task at work | `uxB1` |
| `TestDrAInspectorByState` (`i-asked`), `TestDrBClickOnlySelects` and `TestDrBQuestionMarkOpensTheChat` (`b-asked`) | the asked task gets a record at work; what they check is unchanged | `uxB1` |
| `TestDrALineOneIsIdAndAge` (`coder4`, `coder5`) | the ask on no task and the waiting agent are entries of the line, with no card; the four others keep theirs | `uxB1` |
| `TestDrBAnswerMarkOpensTheChat` | a click on the report's entry in the line opens the chat with it on screen, another agent's older question pending or not: that case stays | `uxB1` |
| `TestPR4RetroCardOffersYNXTypedOnly` | `retro-demo` gets a task at work, and all it checks stays. A second case, without the task: no card; `T` or a click on its entry reaches the question, and nothing is sent before a typed answer | `uxB1` |
| `TestDrAColumnsInOrder` | In progress, Review, Merge, Blocked; a merge-ready card is in Merge, amber | `uxB1` |
| `TestDrF2*` (each `waitCard` in "For you") | the card is in Merge throughout: it loses its bar and its entry at the yes, and gets both back | `uxB1` |
| `TestDrALineOneIsIdAndAge`, again | the title and the age; the id on the selected card's line | `uxB2` |
| `TestDrBClickOnlySelects`, again | the first click selects; the second opens the window and sends nothing | `uxB2` |
| `TestDrBQuestionMarkOpensTheChat`, again | the mark opens the window at that question, and answers nothing | `uxB2` |
| `TestPR8QuestionPanelAnswersTyped`, `TestPR8TypedProofQuestionHasNoAnswerKey` | run at 140 columns, where the chat is over the page | `uxB3` |
| the other `TestPR8*`, and `TestDrC*` that open the chat | `c` opens master's chat whatever card is selected; the pane is 94 cells wide at 236 columns, 141 today | `uxB3` |
| `listEnd` (helper of `TestPR7*`) | the Plan's inspector is at the right, so no rule ends the list: its end is the last row of the page | `uxB3` |

New:
- `uxB1` (`ux_b1_test.go`; `uxB2` and `uxB3` have theirs): over random boards, the header's count, the line's count and its entries plus "+n more" agree;
  a report has no card and is on the line; the person's own task is a card with `◆ yours`; `T` pressed
  twelve times visits every entry and sends nothing; a source not read never gives "Nothing waits".
- `uxB2`: Enter pressed twelve times on a question's card sends nothing; a digit then Enter sends one
  typed answer; a window clipped by a resize sends nothing; Esc keeps the answer's draft.
- `uxB3`: at 151 and 236 columns the page keeps four columns with the chat beside; at 150 it is over;
  `c` closed is still closed after a restart; a draft survives `c`, Esc and a resize under 151; with a
  question's window open `c` changes nothing; `/hide-older` twice draws the same thread.

### A2, before `uxP1`: the Plan

| Test today | Becomes | For |
|---|---|---|
| `TestPR7BarsKeepP1Counts` | the same counts, read from the columns' totals and the cells | `uxP1` |
| `TestPR7OneGroupOpen` | opening a group leaves the other open | `uxP2` |
| `TestPR7ClickOnGroupOpensIt` | also: a second click closes it | `uxP2` |
| `TestPR7OpenedRowKeepsItsScreenRow`, `TestPR7bOpenedAtTheEndShowsItsFirstTask` | the same rule, whether or not a line of names is between the group's row and its first task; the first group does not fold | both |

New: over random plans, each task's number is in exactly one cell of its group and the totals add up to
the number of tasks, `+n` included; `F` twice from every group
closed gives back the same screen; from one group open of three, `F` once opens all three and twice closes
all three; `W` lists the same tasks as the
groups do.

### A3, before `uxR1`: the rest

- `uxR1`: `E` three times gives back the same view, and a restart keeps it; a held agent is in the first two
  views with its reason; an agent not measured is never "free". An agent with no terminal is a test of
  `cmd/busmon`: the test world has no holder. The context's bar starts green under the alert. Each column of
  `X` has its figure under its heading. An opened agent says how full its conversation is and "In this
  state for 6m", as in `190-2c-agent-open`.
- `uxR2`: no new test; the contrast test over every role is `cmd/busmon`'s. **Two helpers read the frame the
  chat loses beside the page**, and change before it goes. `chatLeft` looks for the last `│` left of the title
  "Chat": with `uxR2` in force and the chat beside, it is the first cell of the title's own background.
  `TestDrBQuestionMarkOpensTheChat`, `TestDrBAnswerMarkOpensTheChat` and four places of `dr_unread_test.go` call it.
  `barsLeftOf`, which starts there, then wants no `│` at all in `TestPR8NoBarBandOrBox`. Over the page
  the chat is a window and both read its frame as today. `framedAt` and `frameFault` stand: the selected
  card keeps its frame.
- `uxR3`: `TestPR2ColumnChangeTicksAtMostTwoSeconds` and `TestDrAProgressBarStandsStill` stand; with
  `display.animations` off nothing changes on screen for 5 s while an agent works. An agent declared
  working and seen busy pulses; the dispatcher stopped, its observation still fresh, no dot changes from
  the next poll on. Every shade of the dot is green. What happened while the broker did not answer is not
  tinted once it does, on the three tabs: Activity's line may come a moment after the first good poll.
- `uxR4`: `/` on each tab and page draws its line on the last row; Esc gives back the same screen; `M`
  twice too; no action of the projects window acts without its question. Two of them ask nothing today:
  back up (`b`) and open here (`o`). The window is drawn over the chat beside the page too.
- `uxR5`: newest first; a new line does not move the selected one; an older day is read past the end.
  `TestDrCFilterIsShownAndCleared` holds with the new filter line. The page's line reads `all 21`, then
  `for you 5`, and `3 new` once the selection is further down. The end says when no history file is there.
  In Activity `a` opens the audit, `t` shows the selected entry's thread and `o` reads the days before.
- `uxR6`: `d` alone changes nothing in `config.toml`; `F3` and `F5` open `/system` at their part.
  `U`, `/usage`, `/tokens` and a click on a quota open the same page; `/system` opens its own. The click
  is on the figures: today only the provider's icon has a place in `quotasLine`'s spans, and none without icons.
  Each way in shows the five panels. The first arrow reads a quarter of an hour, with no Enter before it, and
  a click on the chart reads the one under it; `TestUsageChartInspection` (`cmd/busmon`) says today that an arrow
  waits for Enter, and changes. Under the list the selected setting says its default and when a change applies.
- `uxR7`: `TestPR11FooterKeysInPalette`, `TestPR11QQuitsAndCapitalQIsQueue` and `TestPR11ChatCommand` move from
  `pr11` to `uxR7`. `TestPR11WOpensNothingNudgeDoes` and `TestPR11ChatTabSwitchesAgent` are removed: v8 says
  the opposite of both. They never ran on a build, `pr11` not having landed; it leaves `knownPRs`. Two keys
  that open the same thing, `tourVersion` and the settings' two lists (`uxR6`) are tests of `cmd/busmon`.

`TestDrE2*`, the other `TestPR4*`, `TestPR5*`, `TestPR6*` and the rest of `TestPR2*` and `TestDrA*` hold as they are. A coder who finds one that
cannot hold stops and sends it back to the architect.

## 8. Questions for the person

Neither blocks the Board or the Plan. Master asks them, in one ask, before `uxR2`.

1. **The dark screen's background.** Painted by busmon, as v8 draws it, a transparent terminal is no longer
   transparent there; kept as the terminal's own, the page's shade may differ from v8's. Recommended:
   painted, since the areas are told apart by their shades. With no answer: the terminal's own.
2. **The Plan's bar slides once, half a second, when a task is merged.** They had the bar's moving colours
   removed on 2026-12-22 because cells flickered. Here each cell changes once, then stands still.
   Recommended: yes. With no answer: it does not move.

## 9. How it goes wrong

| Risk | What stops it |
|---|---|
| An item for the person has no place on screen once the column is gone | one count, and the random-board test of `uxB1`; reverting that one PR brings the column back |
| Enter opens a card, then answers it by habit | no option chosen at the opening; twelve Enters send nothing |
| The chat beside the page leaves the Board three columns | the page's 111 cells are kept before `chat.width` |
| A layout PR hides a change of behaviour in its goldens | `uxR2` changes the look alone |
| The dots keep a processor busy all day | the limit and the measure of `uxR3` |
| Titles written by agents reach the cards | `nowScrub` and `Preview`, as everywhere else |
