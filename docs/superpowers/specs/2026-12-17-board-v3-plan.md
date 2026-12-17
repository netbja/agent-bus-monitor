# Board v3, Queue drawer, Plan v2: build plan (board-v3-plan)

- Status: plan r1, not built. Subject `board-v3-plan`. Five questions open (§9).
- Date: 2026-12-17. Author: architect. Base: origin/dev `4bc7110e4`; every file:line is at that sha.
- **The task is the reference**: `/data/projects/agent-bus-monitor-doc/Baord_Plan_refactor.md` (cited
  "B§n") and its five mock-ups in the same folder. This note does not restate them. It says what
  they change against what is decided and built, where they conflict, and who builds which step in
  which files.
- Source: master's directive `1797547539197-0` (task `board-v3-plan`).
- **Builds on** board-redesign (`2026-12-16-board-redesign-design.md`, "BR§n"): steps 1-3 merged,
  step 4 (`board-redesign-4`, coder) in flight. **Runs beside** chat-ui-v2 (`2026-12-17-chat-ui-v2-plan.md`)
  and chat v2.1 (`chat-v21-visuals`, `chat-inbox-plain-report`, coder2). Nothing here edits a
  `chat*.go` file or `tea_compose.go`.
- Feature freeze: no new record, stream, setting or bus command. Every field drawn comes from a
  source busmon already reads; B§ "no additional Redis polling" holds by construction.
- Claims are **[code]** (read at the base), **[brief]** (B§ or a mock-up), **[inferred]**.

## 1. What the brief changes against the merged design

| B§ | Built today [code] | The brief asks | Kind |
|---|---|---|---|
| 1.1 columns | In progress · Review · Blocked + detail pane `P = clamp(w*30/100, 40, 48)` (`board_view.go:765`), columns ≥ 36 cells (`boardColMin`, `:24`) | the same three + inspector, ~25 % each | **resize**: three columns at 120 need `boardColMin` lowered (§3.1) |
| 1.2 cards | a left bar, a head (title, `owner · age`), up to two detail lines, a keys row, a blank (`cardRows`, `board_view.go:396-444`) | rounded border, two lines: `title  age` / `agent · state`, no keys row | **restyle** |
| 1.3 selected | a cyan bar cell `GlyphCardBar` + selection background (`board_view.go:1004-1007`) | bright blue border, dark blue fill, fixed size | restyle |
| 1.4 blocked | `✗ <state> · <detail>` on the first detail line (`cardText`, `:233-236`) | the same reason on line 2 | already there, kept |
| 1.5 groups | `› owner · N tasks` group card with cause and keys (`groupOf`, `:481`) | the same, two lines, no keys | restyle |
| 1.6 human-action banner | **nothing on the Board by decision**: asks live in master's chat (BR§4.1), the header count `◆ N for you` (BR§4.2), `T` opens the chat at the oldest open card (BR§6) | an amber banner under the tabs, `Enter review` | **conflict** (§2.1, Q1) |
| 1.7 inspector | the detail pane draws `boardDrawer` → `nowDrawer` (`board_view.go:940-969`): task, owner, age, stage, items, PR and verdicts, last exchange, marks | a rounded panel with labelled fields, incl. requested by, started, progress, release, plan group | **restyle + two new lookups** (§3.3) |
| 1.8 footer | already contextual: `footerHintsOn(…, offers, …)` hides what the selection does not offer (`keys.go:682`) | one contextual footer | done; drop the per-card keys row only |
| 2 Queue | `› N queued` and `› N other open` folds inside In progress (`board_model.go:46-47`, `foldOf` `board_view.go:514`), space folds (`keys.go:293`) | a drawer under the three columns, a table, filters | **move + new layout** |
| 3.1-3.4 Plan | rose `RolePlan` `#F08FC0` (`theme.go:138`); header bar `N/M merged` + per-stage counts (`planHeaderBar`, `plan_matrix.go:454`); groups with a per-column matrix (`planCell`, `:244`); the detail **strip under the list** (`planTabDetail`, `plan_tab.go:475`, the person's three-tabs Q1) | violet; one summary line; a tree; the inspector **at the right** | **restyle + reverses an earlier choice** (Q3) |
| 3.8 unplanned | open items listed, sorted ones folded away (`plan_unplanned.go:19-27`); each open item is the person's to sort (`a n x z`, `keys.go:324-327`) | collapsed by default | **behaviour**: §5.2 keeps the to-sort count visible |
| 3.9 releases | the overlay exists on `V` with the next release, the current plan, the 5 latest, older by month (`keys.go:329`) | the same, violet, aligned | restyle; key stays `V` (the mock-up's `R` is not needed) |
| 4 navigation | Plan already resolves a task's cards: `plan:<id>`, `task:<Board>`, every `plan.Links` task (`planStage`, `plan_matrix_model.go:72-80`); nothing jumps between the tabs | `B` show in Board, `P` show in Plan, Esc back | **new**, on the existing resolver (§6) |

Mock-up details the text does not ask for, and this plan leaves out: the per-card **progress bar and
percentage** (B§1.7 itself: "do not fabricate progress"; no record holds one: `git grep -n -i progress 4bc7110e4 -- 'bus/*.go' 'plan/*.go'`, test files and the `InProgress` state left out, finds only unrelated words: audit, background checks, delivery marks, a priority comment), the card's **third
line** (a description: a task has none on the board), the Plan's **"Dependency focus"** mode (mock-up
2 only, `D`, which is the draft switch today, `keys.go:328`).

## 2. Conflicts to settle

### 2.1 The banner (B§1.6) against the chat as the inbox

BR§1 gives each place one question: the Board "where does each piece of work stand?", the chat
"what waits for me?", the header count "is anything waiting right now?". B§1.6 puts the third back on
the Board. The two are reconcilable only if the banner is **the header count, moved, not a second
inbox**: one line, drawn only when the count is not 0, the same number (`stripOf`, the BR§4.2 rule
"its count equals the open cards"), naming the oldest open card (`◆ 1 action · master needs your
answer`), and acting by opening master's chat at that card, the act of `T` (BR§6) and of the
header chip's click. It must not take `enter`: on the Board `enter` runs the selected card's first
item (BR§3.2), and two meanings for one key on one screen is the bug the invariant of BR§3.2 guards.
B§1.6's "never acknowledge or resolve automatically" holds: the banner only opens the chat.
Duplicate: the header chip and the banner say the same thing; B§ "avoid duplicated information"
says one of them goes on the Board tab. Q1.

### 2.2 The detail pane is the Task Inspector

There is one pane, built in BR step 2 and following the cursor. B§1.7 restyles it; it is not a
second pane. What stays from BR§3.2: it follows `selKey` on every move and poll, "this card left
the board" with the selection kept on the slot (Q6 of BR, decided), and the narrow tier's full-width
detail. Fields with no source are left out, not drawn empty (B§1.7: "only display actual available
information").

### 2.3 Colours

- The brief's dark values differ from the theme's (`theme.go:133`): Accent `#7CC4FA`→`#61AFEF`,
  Attention `#E8BC63`→`#E5C07B`, Error `#F08A8A`→`#E06C75`, Muted `#7D8A99`→`#929AA5`, Line
  `#2E3A48`→`#46505E`; OK `#7EE2A8` and Text `#E6EDF3` are equal. `RolePlan` rose → violet `#A78BFA`.
- The brief gives dark values only; the theme has three palettes (dark, light `:144-149`, 16 colours
  `:154-161`) and a contrast test (`theme_contrast_test.go`). Each role change needs a light and a
  16-colour value.
- **Review is violet and so is Plan** (B§ global: Review `#A78BFA`, Plan accent `#A78BFA`). The brief
  asks semantic colours independent of tab colours; equal hues contradict that on the Plan tab, where
  review rows sit inside a violet frame. Q2.
- The Board's frame is Agents' blue, the person's choice merged in #1202 (`e58d6eb4b`); B§'s Board
  accent `#61AFEF` keeps that, only the hue's value moves.

### 2.4 Animations

B§ says "no decorative animations". The Board has two, the person's own (board-plan I ink, J
shuttle: `board_ink.go`, `board_shuttle.go`), already behind `display.animations`. This plan reads
the line as "add none" and keeps them; the bordered card must give the ink its line (the ink paints
a card's changed detail line, `cardInk`, `board_view.go:1011`) and the strip its row
(`cardStrip`, `:1018`). If the person meant "remove them", that is a removal with its own grep (the
CLAUDE.md rule) and a separate PR.

### 2.5 Plan's three counters (B§3.4)

They are two metrics, both called "merged":
- the header item and the release overlay count `plan.Count`: rows whose derived state is `Done`
  (`plan/read.go:201-208`, header `plan.go:261`, overlay `releases.go:171`); `Done` comes from a
  recorded fact (`plan/derive.go:123-139`);
- the Plan's bar counts `stageMerged` (`plan_matrix.go:460`), which also takes a task whose best card
  is in the Board's Done (`placeDone` → `stageMerged`, `plan_matrix_model.go:122-123`): a request
  `done` or a board entry `done`, which is not a merge.
So `2/34 merged` against `0/34` means two tasks are done on the bus and not yet recorded as merged by
the plan. Step P1 keeps both, named: `0/34 merged` (the plan's, same as the header) and, only when
not 0, `2 done, not recorded`. No meaning changes; the label stops claiming a merge it has not seen.

### 2.6 Keys (B§2.6, B§4)

| Brief | Bound today | Proposal |
|---|---|---|
| `Tab` cycle queue filters | `tab` is the frame cycle everywhere (`keys.go:269`) | `[` `]` previous / next filter, Board only (free on the main view at the base) |
| `Space` maximize queue | `space` folds a group / the queued line on the Board (`:293`), opens all groups on Plan (`:294`) | `space` on the Queue line toggles it, as on today's fold line; `Z` is taken (`:309`); maximize = `Q` twice (collapsed → open → maximized → collapsed) |
| `Q` toggle queue | free; `q` quits (`:340`) | `Q`, with the fold line also reachable by `j` past the columns' bottom |
| `B` show in Board | `B` is "back to the project you switched from", global (`:333`) | `o` ("the other view"), both directions; free on the main view (`o` is bound only on pages and the projects screen, `:462`, `:541`) |
| `P` show in Plan | `p`/`P` open the drawer/page (`runeIs('p','P')`) | the same `o` |
| `Esc` back | Esc already closes overlays first | Esc after an `o` returns, once, if no overlay is open (§6.3) |
| `R` releases | `R` is the projects page's re-read (`:545`); releases are `V` on Plan (`:329`) | keep `V` |
| `C`, `V`, `W` in the footer | lowercase `c`, `v`, `w` (`:323`, `:298`, `:308`) | the footer shows the real keys, lowercase |

Every new key: a line in `keys.go`'s table, `TestFooterMatchesBindings` and `TestHelpListsEveryBinding`
(`keys_test.go`), the palette and the tour where they list Board keys. Q5.

## 3. Board (phase 1)

### 3.1 Widths

Bordered two-line cards are shorter than today's (4 rows: border, two lines, border; today up to 5:
head, two details, keys, blank). Widths, inner width `w`:
- `P = clamp(w*25/100, 36, 56)`, a gap cell, the columns the rest, `boardColMin` 36 → **26**
  (`k` columns need `27k-1` cells). Worked: w=120 → P=36, 83 cells, three columns of 27; w=160 →
  P=40, 119, three; w=190 → P=47, 142, three; w=220 → P=55, 164, three. Below 120 the window of
  `boardWindow` scrolls the columns as today; below the narrow tier no pane (BR§3.2, unchanged).
- A title wider than its card ends in `…` (the brief's "safe truncation", `Truncate` exists).
- Goldens at B§'s 120×35, 160×45, 190×50, 220×60, plus 80×30 (the narrow tier), Agents open and
  folded (B§ "test with Agents expanded and collapsed").

### 3.2 Cards

Line 1: title bold, age right. Line 2: `owner · <state word>` in the state's role, then `✗ <reason>`
in Blocked (today's `cardText` first detail), `⚠` when it has a mark (the note goes to the inspector),
`◆ <kind>` when it has an attention item (BR§3.1, kept). The keys row goes (B§1.8). The wait card's
screen lines (`cardOf`, `:470-478`, board round 2 item 1) move to the inspector: a two-line card has no
room for them. Selected: border in Accent, fill in the theme's selection colour (`selection`,
`theme.go:132`), sizes unchanged. Group card: line 1 `› owner · N tasks  age`, line 2 its cause.

### 3.3 Inspector

The pane of BR§3.2, in a rounded border, labelled lines, each drawn only when its source has it:

| Field | Source [code] |
|---|---|
| task, owner, age | `boardDrawer` (`board_view.go:957-969`) |
| requested by, started | the request record of the row (`rec.Kind == "request"`, its `From` and `At`; the records are on `cd.Row.Records`, read the same way in `plan_matrix_model.go:93-96`) |
| state, blocking reason, marks | `cardText`'s words, whole |
| items (ask, merge, prompt) | `c.Attn`, as today |
| PR, head, verdicts | `nowDrawer`, as today |
| last activity | the last exchange (refinements §7), as today |
| plan task, group, release | **new**: the reverse of `planStage`'s keys (§6.1); absent for a card no plan task claims |
| a waiting agent's last screen lines | moved from the card (§3.2) |

### 3.4 Banner

Per Q1. Under the tab row, one line, Attention role, only when the BR§4.2 count is not 0.

## 4. Queue drawer (phase 2)

- **Content**: `b.Queued` (a tracked request still `requested`, or a plan task `Upcoming` waiting on
  another: `planPlace`, `board_model.go:427-431`; the request `queued` word, `:361`) and `b.Other`
  (no stage, `:307`, `:364`). The lift rule stays: a queued or other card **with an item** is drawn
  in In progress, never only in the drawer (`board_model.go:173-187`, BR§3.1 r7) — a collapsed drawer
  must not hide something the person must answer.
- **Filters, only what the data has**: `All · Requested · Waiting · Other open`. *Waiting* is a plan
  task with `WaitingOn` not empty, its "Waiting for" column the first id of `r.WaitingOn`
  (`plan/group.go:50` defines `Ready` as the opposite). **No `Paused`**: a pause is the project's,
  not a task's (`bus/pause.go:18`; `git grep -n -i paused -- plan/ cmd/busmon/` finds no task
  state). **No `Ready`** unless Q4 says otherwise: a ready plan task is not on the Board today
  (`placeOff`, `board_model.go:431`, "next: Plan's").
- **Layout**: collapsed, one line `▸ Queue · 17 queued · 3 other open` under the columns; open, 40 %
  of the Board's rows, the columns above keep at least 8 rows (two cards); maximized, the columns
  shrink to their header and one card row. The inspector spans the full height and follows the
  focused row, in the columns or the drawer.
- **State**: selection by key (`u.selKey`, as the columns), filter, scroll and the drawer's mode in
  `ui.now`, memory only. A poll never moves the cursor (the columns' rule, BR§3.2).

## 5. Plan v2 (phase 3)

### 5.1 Header and summary

Violet frame and tab. One summary line: `0/34 merged ▁▁▁ 0%  13 review  4 ready  15 waiting`, every
stage of `planStageOf` present when not 0 (`plan_matrix_model.go:36`: merged, merge, review, working,
blocked, ready, waits; B§3.4 "do not silently remove merge-ready"), then §2.5's `N done, not
recorded`. The per-group matrix columns (`planCell`) go; each group's line keeps its counts in words
(`0/9 merged · 3 review · 1 ready · 5 waiting`, the mock-up). The release name on the right, `V`
opens the overlay (unchanged).

### 5.2 Tree, inspector, unplanned, attention

- Tree rows as today (`planTaskRow`, `plan_matrix.go:602`, its connectors `planConnectors` `:488`,
  Needs and Impact columns), the long title cut to one line, whole in the inspector.
- Inspector per Q3, the fields of today's strip (`planTabDetail`, `plan_tab.go:475`) plus depends
  on, direct and indirect successors (`planUnblocks`, `plan_tab.go:107`), and "Board: <column>"
  from §6.1. A group selected: its counts and its blocked tasks.
- Unplanned: one line `▸ Unplanned · 33 merged outside plan · N to sort`, the to-sort count in
  Attention when not 0, so the person's open sort is never hidden by the fold.
- The For you line (`planForYouLine`, `plan_matrix.go:361`) is retargeted by BR step 4; after it,
  the Plan's banner shows only a stalled task or the issues line (`planIssuesLine`, `:436`), and
  nothing when none.

## 6. Board ⇄ Plan (phase 4)

### 6.1 One resolver, both directions

The forward map exists: a plan task's cards are `plan:<id>`, `task:<Task.Board>` and each
`plan.Links` task (`plan_matrix_model.go:72-80`). Step N1 extracts that key list into one function
(`planCardKeys(r, p) []string`) that `planStage` calls, and builds the reverse index from it on each
build (card key → plan task ids), in the build, not in `Update` (B§ "no blocking I/O in Update").
No title, agent or position matching (B§4.1): only these keys.

- A plan task with no card: `o` flashes `no Board card for #<n>` and stays.
- A card no plan task claims: `o` flashes `not in the plan`.
- Several cards for one task: the one `planStage` ranks first (the lowest `boardPlace`); the others
  are named in the inspector.
- Several plan tasks for one card: the first in plan order; the inspector names all.
- Historical releases: `o` from a read-only release resolves against that release's rows only; a
  card is never matched to a past release's task id.

### 6.2 The jump

Plan → Board: switch tab, open the group if folded, open the drawer and pick its filter if the card
is queued or other, select by key (`selectCardKey`, `board_view.go:1104`, which `now_keys.go:142`
already calls), scroll. Board → Plan: switch tab, keep the shown release if it holds the task, else
the current plan (never an unrelated one), open the group, select, scroll.

### 6.3 Back

One saved context (tab, release, selected key, drawer mode and filter, folds, scroll), written by
`o`, consumed by Esc when no overlay, page or input holds Esc. No stack: a second `o` replaces it.
Nothing is written to Redis (B§4.4).

## 7. Steps (one PR each into dev)

| Step | Owner (proposed) | Files | After |
|---|---|---|---|
| **T1** palette | coder | `theme.go`, `theme_test.go`, `theme_contrast_test.go` | Q2 |
| **B1** cards + widths | coder | `board_view.go` (`cardRows`, `cardOf`, `groupOf`, `foldOf`, `drawBoard`, widths), `board_ink.go`, `board_shuttle.go`, board goldens | BR step 4 merged, T1 |
| **B2** inspector | coder | `board_view.go` (`boardPane`, `boardDrawer`), `now_view.go` (`nowDrawer` callers only if a field moves) | B1 |
| **B3** banner | coder | `board_view.go` (head), `board_strip.go` | B1, Q1 |
| **B4** queue drawer | coder | `board_view.go` (`fillBoard` layout), `board_model.go` (no placement change unless Q4 B), `keys.go`, `keys_test.go`, `palette.go`, `tour.go` | B2 |
| **P1** Plan header + counters + overlay | coder2 | `plan_matrix.go` (`planHeaderBar`, `planColumnsLine`, `planGroupRow`), `plan_matrix_model.go` (the label only), `releases.go` | T1, BR step 4, chat v2.1 done |
| **P2** Plan tree + inspector + unplanned | coder2 | `plan_tab.go`, `plan_rows.go`, `plan_unplanned.go`, `plan_matrix.go` (`planTaskRow`) | P1, Q3 |
| **N1** navigation | coder | new `board_plan_link.go`, `plan_matrix_model.go` (extract `planCardKeys`), `keys.go`, `tea_update.go`, `tea_model.go` (the saved context) | B4, P2, Q5 |

- Board steps are sequential: they share `board_view.go`. Plan steps run beside them on coder2 once
  chat v2.1 is done: they share no file with the Board steps except `plan_matrix_model.go` (P1 edits a
  label, N1 extracts a function: N1 last).
- `keys.go` is written by B4 and N1 only, never at the same time as BR step 4.
- Not touched by any step: `chat*.go`, `tea_compose.go`, `markdown.go`, `motion.go`, `tea_signals.go`
  (chat v2.1's files).

### Tests per step

- T1: contrast test over the three palettes; `RolePlan` differs from `RoleDone`/review's role (Q2).
- B1: goldens at the five sizes, Agents open and folded; a selected card's size equals an
  unselected one's (B§1.3, "no layout shift"); a title of 40 cells ends in `…` inside its border; the
  ink and the strip still land on the changed line (the existing `board_ink_test.go`,
  `board_shuttle_test.go`, unchanged).
- B2: a field with no source draws no line (a card with no request record has no "requested by");
  BR§3.2's left-the-board invariant test still passes.
- B3: the banner's count equals `stripOf`'s; 0 draws nothing; its key opens master's chat at the
  oldest open card; `enter` on a card still runs the card's first item with the banner shown.
- B4: a queued card with an ask is drawn in In progress with the drawer collapsed (the lift rule); a
  poll that adds a queued row does not move the cursor; each filter shows only its rows; the drawer's
  modes keep the columns' minimum rows at 120×35.
- P1: `0/34 merged` equals the header item's count on the same fixture; `2 done, not recorded` drawn
  only when the matrix and `plan.Count` differ; merge-ready shown when not 0.
- P2: an unplanned item to sort keeps the fold line in Attention; the inspector's successors equal
  `planUnblocks`.
- N1: every §6.1 case (no card, no task, several cards, several tasks, a read-only release); a round
  trip `o`, `o`, Esc, Esc returns to the first selection; a poll between `o` and Esc that removes the
  card leaves the slot selected (BR Q6); no Redis write (the fake client records none).

## 8. What this plan does not do

No progress estimate, no description line, no dependency-focus mode, no change to task lifecycle,
placement (unless Q4 B) or the chat. No new animation.

## 9. Questions for the person

1. **The human-action banner on the Board (B§1.6) against the chat inbox (decided 2026-12-16).**
   A (recommended): a one-line banner, drawn only when something waits, the same count as the header,
   acting like `T` (opens master's chat at the oldest open card); on the Board tab the header chip is
   hidden so the count is said once; `enter` keeps acting on the selected card. B: no banner; the
   header count stays the only signal (the approved design). C: the banner and the header chip both.
2. **Colours.** A (recommended): the brief's values become the dark theme's roles everywhere (Accent,
   Attention, Error, Muted, Line; Plan rose → violet), with light and 16-colour equivalents and the
   contrast test; Review on the Plan tab takes the dispatch blue-violet `#9DA7F5` so it does not merge
   with the violet frame. B: the brief's values exactly, Review and Plan both `#A78BFA`. C: Board and
   Plan only, other tabs unchanged.
3. **The Plan's detail: at the right or under the list.** You chose the strip under the list
   (three-tabs Q1); the brief puts an inspector at the right. A (recommended): at the right from 160
   cells (the tree keeps ≥ 110 cells for its Agent, State, Needs, Impact columns), under the list
   below. B: always at the right (at 120 cells the tree has ~80 cells and titles cut early). C: keep
   it under the list.
4. **Ready plan tasks in the Board's Queue.** Today a plan task with nothing left to wait for is
   Plan's only; the Board's queue holds requested requests and waiting plan tasks. A (recommended):
   keep it so; filters `All · Requested · Waiting · Other open`; no `Paused` (no task has one). B: add
   ready plan tasks to the queue with a `Ready` filter (a placement change, so the Board shows work
   nobody was asked to do yet).
5. **Keys.** `Tab`, `space`, `B` and `P` are taken (frame cycle, folds, project back, page). A
   (recommended): `Q` cycles the Queue (closed → open → maximized), `[` `]` change its filter, `o`
   shows the selection in the other view (Board ⇄ Plan), Esc returns once. B: the brief's keys,
   rebinding `Tab` on the Board (no frame cycle from there) and `B` (project back moves to another key).
