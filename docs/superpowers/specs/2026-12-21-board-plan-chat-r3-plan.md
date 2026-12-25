# Board, Plan and Chat round 3: spec amendment and build plan (board-plan-chat-r3)

- Status: **r2, for review**, then the person's answers to §6. Subject `directive-r3-replan`.
  r2 answers reviewer-codex's reject `1797812646385-0` of r1 (`8f1228d8d`): the chat's Tab follows the
  directive (§3 C3); §6 Q4 recommends the directive's y/n/x, typed proof kept (C11, C12); the PR order
  is the directive's (§4); the sound picker keeps three groups and names its events (C15); one field per
  lifecycle step, none inferred, CI `?` without a source (C13, §3.1); the chain rests on the goldens,
  not keys.go (§4). It answers foureyes's reject `1797812650559-0`: PR A adds `.agentbus/guardrails`
  first (§4); `MergeItem.CI` is `bus/mergequeue.go:82`; the `I` key (§1.7). r2b answers reviewer-codex's
  reject `1797814351664-0` of r2 (`504686eda`): "PR opened" needs `Number > 0` (§3.1); `w`'s three
  outcomes (§1.7); `/chat <message>` (§1.7); acceptance tests for For you, the picker and `/chat` (§5).
  r2c answers its reject `1797815334731-0` of r2b (`2ef3d3d3b`): `bus/mergequeue.go:82` in full; the
  PR 5 CI tests name the history entry; the base line says which sha each citation was read at; a
  path rule for bare file names (r2c, after a sweep of every citation). Base: origin/dev `0ca22c300`
  merged in; §3.1 was read there, the rest at `2d822153a`.
  This document *is* the directive's PR 1 (the spec amendment): it is delivered by docs, and no
  coder starts PR 2 before it merges with §6 answered and its acceptance tests merged (§5).
- **Amended 2026-12-25 by §7** (the person's yes `1798221389634-0`): For you leaves the Board for the
  chat, with a bell; §6 Q1 goes from A to B. §7 says when, and what PRs 8, 9 and 11 build meanwhile.
  Where §7 and another section differ, §7 holds.
- Date: 2026-12-21. Author: architect. Base: origin/dev **`2d822153a`** for r1; origin/dev
  **`0ca22c300`** is merged in since r2. Every file:line below was read at `2d822153a`, except these,
  read at `0ca22c300`: §3.1 and C13 (`tracking.go`, `bus/mergequeue.go`, `bus/cihist.go`,
  `now_model.go`, the `cihist` grep); §4's guardrail lines (`guardrail/guardrail.go:29-30`, `:41-53`); §1.7's
  `I` and `w` (`tea_update.go:294`, `:336-345`, `keys.go:333`, `now_shell.go:287`). The files cited at
  both shas are unchanged between them for the lines cited (`git diff 2d822153a 0ca22c300 --
  cmd/busmon/keys.go cmd/busmon/chat_keys.go cmd/busmon/chat_pick.go guardrail/` is empty).
- **The directive is the reference:** `/data/projects/agent-bus-monitor-doc/2026-12-20-directive-master-board-plan-chat-r3.md`
  (cited "D§PRn"; its addendum is PR 11), validated by the person on 2026-12-20, plus the
  mock-up https://claude.ai/artifact/JUVUcHxn1eHmF53BiTNyVd. This note does not restate the
  directive's criteria. It says what they replace in the merged specs, where they conflict with
  what is built, and how the 10 build PRs are ordered.
- Source: master's directive `1797807299965-0` (task `directive-r3-replan`).
- **Amends:** Board v3 (`2026-12-17-board-v3-plan.md`, "BV§n") for the Board and Plan sections,
  Chat v3 (`2026-12-19-chat-v3-plan.md`, "CV§n") for the Chat, and the motion section of the
  board-plan refinements (`2026-12-13-board-plan-refinements-design.md` §8, "R§8"). Where this note
  and one of them disagree, this note wins. Nothing else in those documents changes.
- **UI copy is English.** The directive quotes French screen text ("vide", "↓ n de plus", "Ce qui
  bloque", "Que faire", "Ménage proposé", the footers). That gives the meaning. busmon's strings
  stay English (the person's rule; for example "nothing here" today, `board_view.go:593`): "empty",
  "↓ n more", "What blocks", "What to do", "Cleanup proposed". Reports to the person stay in French.
- Claims are **[code]** (read at the base), **[dir]** (the directive) or **[inferred]**.
- **Paths:** a bare file name (`keys.go`, `mergequeue.go`, `sound.go`, `keys_test.go`) is under
  `cmd/busmon/`; a file of another package carries its path (`config/keys.go`, `bus/mergequeue.go`,
  `guardrail/guardrail.go`). `board_progress.go` and `cleanup.go` are new files there.

## 0. What is built at the base

| Plan | Built (merged into dev) | Not built |
|---|---|---|
| Board v3 | T1 palette #1226, B1 bordered cards #1231, B2 Task inspector #1233, B3 banner #1235, B4 Queue drawer #1241, P1 Plan summary #1247, P2 Plan inspector #1253 | **N1** navigation (Board ⇄ Plan with `o`, Esc back): not started, no board entry |
| Chat v3 | C1 session #1244, C2 person block #1242, C3 states and report cards #1251, C4 Decision card #1262, C5 agent selector #1268 | none |
| Since | chat-pulse-leds #1240, unread envelope #1266, plan-inspector-paths #1265 | none |
| R§8 motion | strip E (`board_strip.go`), ink B (`board_ink.go`), shuttle D (`board_shuttle.go`), behind `display.animations` (`config/keys.go:209-214`) | none |

## 1. The spec amendment (D§PR1)

### 1.1 Board (replaces BV§3.2's card and BV§2.4)

> **Amended** by `2026-12-22-dev-review-design.md` §A.1 (the person's review of dev): a spacer row
> between cards, the selected card's frame drawn on it, the column order with a Merge column, and
> the inspector's block chosen by state (§1.2). Where the two differ, that spec holds.

- **Card.** D§PR2 replaces the bordered five-row card (`cardRows = 5`, `board_queue.go:50`;
  `cardBox`, `board_view.go:444-461`). The new card has two lines and no border, with a left `▌`
  in the state's role on both lines. Only the selected card has a rounded frame, in the colour of
  the `▌` it replaces (the person, 2026-12-24; it was Accent): amber too, on a card with an item
  for the person. There is no strip row and no blank row between cards.
- **Columns.** In progress, Review, **For you** (§6 Q1; it leaves with the chat sidebar, §7), Blocked. Done still appears only on `d`
  (`boardColsOf`, `board_view.go:242-248`). An empty column is narrow: its header plus "empty".
  Today an empty column keeps its width and shows "nothing here" (`board_view.go:593`).
- **Order inside a column:** priority, then age. This is `sortNow`'s order today
  (`now_model.go:1240-1246`), so it is kept. Review's merge-ready-first rule
  (`board_model.go:192-195`) is dropped: merge-ready is the person's action, and §3 C7 routes it
  to For you.
- **A clipped column** ends with "↓ n more". Today the draw loop just breaks
  (`board_view.go:1144-1148`). PgUp, PgDn, Home and End move inside the focused column
  (`tea_update.go:223-230` moves by list rows today).
- **Group.** Three or more cards in one column with the same **structured** cause fold into one
  line, `▸ <cause>  n`. Today the threshold is two (`board_model.go:110`), the key is owner plus
  cause, and the cause is `r.Phrase` cut at the first ":" (`nowCause`, `now_view.go:172-175`). That
  is parsed prose, which D§PR3 forbids. The new key is the card's record word (`nowRecord.Word`:
  `blocked`, `unclosed`, `stale`, `conflict`…), owner-free. A card with no record word never groups.
- **Stale.** A card in a blocking state for more than 48 h shows its age red with `⧗`. No such
  rule exists today (`git grep -n "⧗\|48 \* time.Hour" 2d822153a -- cmd/busmon ':!*_test.go'`
  finds nothing). `⧗` joins `UIGlyphs` with an ASCII fallback.

### 1.2 Board inspector (amends BV§3.3)

B2's labelled fields stay (`inspectorBody`, `board_view.go:977-1061`). D§PR4 adds two blocks on
top, from fields only:

- **What blocks:** the state; the delivery mark; the review gate, or its absence (`unclosedReview`,
  `now_model.go:847-853`); an attention item (`card.Attn`: ask, merge, prompt); a plan dependency.
  With none of these, the agent's first Detail line.
- **What to do:** the keys that card offers, read from the same `offers` the footer reads
  (`footerHintsOn`, `keys.go:716`). The two can never disagree.

### 1.3 Motion (amends R§8 and BV§2.4)

- **Removed:** E, the seismograph strip (`board_strip.go`, `cardStripLine`/`cardStrip`, the strip
  row of `cardBox`), and D, the shuttle (`board_shuttle.go`, `flyBoard`, `railLine`,
  `shuttleRelayout`), with their tests and motion kinds (`motion.go:37-44`, `primaryShuttle`
  `:55-59`).
- **Added:** a card that changes column gets a 2 s fading background on both lines (D§PR2), and a
  working card's progress shimmer runs at 160 ms (D§PR5; removed on 2026-12-22 by the dev review, §A.1
  rule 6: the bar stands still). Both are gated by `display.animations`
  and `Theme.Animated()`, as today.
- **Ink B** (`board_ink.go`, a changed line struck and redrawn) is not in the directive. D§PR5 says
  "No other animation". This note removes it (§3 C10). R§8's limits on shuttles and inks go with
  them. The one-tick-with-a-generation rule stays, for the two remaining effects.
- **The removal grep** (CLAUDE.md, a removal greps the whole repository uncut):
  `git grep -l -i -E "shuttle|seismograph|cardStrip|cardInk|board_ink|board_strip|inkRow|stripRole" 2d822153a`.
  PR 2's challenge names each hit as removed or kept on purpose. At the base the hits are the three
  `board_*` files and their tests (`board_ink_test.go` included), `board_view.go`, `motion.go`,
  `motion_test.go`, `motion_timing_test.go`, `tea_model.go`, `theme.go`, `config/keys.go` (the
  comment at `:209-213`), `docs/operator-notes.d/board-plan-g.md` and `board-plan-j.md`, and the
  four specs (R, BV, chat-ui-v2, CV). The specs are kept as history: this note supersedes them.

### 1.4 Queue (replaces BV§4)

- **Collapsed:** one line, always drawn. D§PR6's wording replaces `queueClosedLine`'s
  (`board_queue.go:104-118`).
- **`Q` toggles** collapsed and open. The third mode, maximized (`queueCycle`,
  `board_queue.go:269-287`), is dropped.
- **Open:** under the Board, which shrinks. It keeps B4's table and its filters `[` `]`.
- A click on the collapsed line toggles it, the same as `Q`.

### 1.5 Plan (amends BV§5)

- **Bars.** P1's summary (`planSummaryLine`, `plan_matrix.go:160-189`) becomes a global stacked bar
  plus one 20-cell bar per group, in the roles T1 set: done, `RolePlanReview` for review, ready,
  blocked, and `░` for waiting.
- **One group open.** That is already the rule (`plan_tab.go:384`), except `space` opens every group
  (`ActPlanFoldAll`, `keys.go:319`). `space` "open all" is removed.
- **Opening a group** keeps the opened row at the same screen row: the scroll offset shrinks by the
  rows that collapsed above it. Today `SetItems` leaves `top` alone (`listview.go:140-160`).
  **Amended 2026-12-22** (the person's answer "yes, by the least"; follow-up `pr7b`, after PR 7): the
  row stays **unless its first task would be off screen**. Then the list scrolls by the least that
  draws it, so the first task is on the list's last line: 2 rows when the group was on the last line
  (its column-header row comes between), 1 on the line before, 0 above. Same rule for Enter and a
  click. A list too short for the three rows keeps the group's row.
- **A click on a group row opens it.** Today a first click only selects (`tea_update.go:793-797`).
- **P2's inspector**, its `L` and its paths line (`plan_tab.go:592-594`) are unchanged.

### 1.6 Chat (amends CV§2.3, CV§2.4, CV§4)

- **Messages.** `● <agent>` head in the agent's role, time and "resolved hh:mm" on the right. The
  latter already exists for reports (`chatReportOutcomes`, `chat_report.go:144-161`). The person's
  lines start with `› `. No bar `│` (`GlyphChatBar`, `chat_rows.go:55`), no band (`BlockPerson`,
  `chat_rows.go:181-183`), no box around a report (`chatReportCard`, `chat_report.go:55`). A folded
  report is one line, `▸ REPORT · <headline>`.
- **Long message:** first lines, then `▸ n more lines`. A click on the message or Enter toggles it.
  No chat message folds today (`git grep -n -i -E "more lines|lines more" 2d822153a -- 'cmd/busmon/chat*.go'`
  finds nothing). Hover highlights a clickable row. All-motion mouse mode is already on
  (`tea_view.go:20`). Today hover feeds only the header (`header_hover.go:51`).
- **The person's answer** is drawn once, `↳ you hh:mm: <words>`, under the question it answers.
  This replaces `chatForm`'s block (`chat_rows.go:227-294`, which says "answers · n answered"
  without its ask record, `:240`, `:257`).
- **Questions with options:** a full-width panel above the input (§6 Q3), replacing C4's card in the
  thread (`chatDecisionCard`, `chat_decision.go:69`). Answering keeps C4's one funnel: Enter calls
  `answerCmd` (`chat_decision.go:286-301`). The panel's selection never sends. A typed-proof question
  (`typedProofQuestion`, `chat.go:128-131`) is still never answered from the chat.
- **The working LEDs** (`chatPulseLEDs`, `chat_status.go:44-52`, three adjacent `●`) get one space
  between them. Their width goes from 3 to 5 cells; `TestChatPulseFixedWidth` keeps its rule at
  the new width.
- **Markdown:** §6 Q2.

### 1.7 Keys and palette (D§PR11)

As the addendum says, with the bindings read at the base:

- `T` and `c` end in `openMessageCompose(…, master)` (`keys.go:331`, `:348`). `w` (`ActAskOrWrite`,
  `keys.go:333`, `askOrWrite` from `tea_update.go:294`) has three outcomes: on a Board card with a
  warning or in Blocked it opens the owner's draft with "nudge: <the warning>" written in
  (`nowNudge`, `now_shell.go:287`); elsewhere it answers the open question, or with none writes to
  master. `I`
  (`keys.go:343`) opens the same window, addressed to the Agents panel's selected agent or to no one
  (`tea_update.go:336-345`). `p` and `P` are one row (`keys.go:346`). `!` and F4 are one row (`keys.go:332`).
- **Removed:**
  - `P` (its action is `p`'s);
  - `!` and F4: Enter on a card with an item for the person answers it, in whatever column it is (§7.5);
  - `w`: its nudge becomes `/nudge` and a "What to do" key on the cards it fits (the same draft,
    `nowNudge`); its answer is that same Enter; its write to master is `c`;
  - `i` and its alias `:` (`keys.go:341`): `c` is the chat;
  - `I` (`keys.go:343`): the addendum does not name it, but it opens the window `c` opens (only the
    addressee differs), and the "one key per action" rule removes it.
  - `@` (`keys.go:342`) opens the one-line input `i` removes, so it goes with it.
- `T` is **kept as it is**: the chat on master at the oldest open item (`forYouJump`, `triage.go:11`).
  Amended 2026-12-25 (§7.5): it was "jumps to the first For you card, with no dialog", a card on a
  column that leaves.
- **Palette** (`palette.go:82-120`):
  - `/triage` becomes `/chat`, with `triage` kept as a hidden alias (`palette.go:88` today);
    `/chat <message>` sends the message to master directly, with no window (D§PR11);
  - added: `/nudge`, `/cleanup`, `/copy` (`/filter` exists, `palette.go:101`);
  - the shortcut column shows one key: `/plan` = `p`, `/help` = `F1`.
- **Footers** show only the keys valid in context, as the addendum lists. Everything else is in F1,
  which lists every key once.
- **The chat footer** follows the addendum: `Tab` and `Shift+Tab` switch to the next and previous agent,
  in the Ctrl+A selector's order; `Ctrl+A` stays the selector (`keys.go:420`). C5's state cycle on
  Tab (`chatTab`, `chat_pick.go:218`) ends; its states stay reachable by other keys (§3 C3).
- **New test:** two keys that open the same overlay **at the same place** fail the suite (the three
  chat keys and their places: §7.5). No test checks that today. The
  closest, `TestNoKeyCollisionPerMode` (`reply_key_r_test.go:69`), checks the opposite.
- `tour.go`'s key pages are rewritten from the tables (`ky()`, `tour.go:79-99`); `tourVersion`
  (`tour.go:26`) goes up by one.

## 2. Board v3 re-planned against the 11 PRs

| Board v3 item | Fate | Where |
|---|---|---|
| N1 navigation (`o`, Esc back) | **dropped for now**. The addendum's footers (6-8 keys) have no `o`, and no PR asks for it. It goes to IDEAS.md with its BV§6 design, to come back after PR 11 as a palette command and a "What to do" key | none |
| B1 bordered cards | **replaced** | PR 2 |
| B2 Task inspector | **kept**, the two blocks added on top | PR 4 |
| B3 banner (the header count moved) | **folded** into the For you column if §6 Q1 is A: the column says it, and the banner goes. If Q1 is B, it stays. PR 3 removed it; it does not come back with §7: the bell says it | PR 3 |
| B4 Queue drawer | **kept, reduced**: the one line, `Q` toggles, maximized dropped | PR 6 |
| P1 summary and counters | **restyled** into the stacked bars, with the same counts (P1's row-by-row K rule kept) | PR 7 |
| P2 tree and inspector | **kept**; `space` open-all removed | PR 7 |
| T1 palette | kept; the colour bars use its roles | PR 2, PR 7 |
| R§8 E strip, D shuttle | **removed** (D§PR1) | PR 2 |
| R§8 B ink | **removed** (§3 C10) | PR 2 |

## 3. Conflicts with what merged, each with a recommendation

| # | Merged | The directive | Recommendation |
|---|---|---|---|
| C1 | **No For you column**: "Not drawn as a column: the header's count, T and the Plan's count read it" (`board_model.go:120-123`), the board-redesign decision; an attention item never moves a card (`board_model.go:302`) | cards whose next action is the person's go to For you (D§PR3), amber bar (D§PR2) | §6 Q1, recommended A: a For you column. Built by PR 3; B since 2026-12-25 (§7) |
| C2 | Chat v3 C4: the Decision card **inside the thread** at its time (`chat_rows.go:121-126`, `chat_decision.go:69`); Ctrl+R gives it the keyboard | a full-width question panel above the input, Ctrl+T next, Esc later (D§PR8) | §6 Q3, recommended A: the panel replaces the card; the thread keeps one line per question (`◆ question · answered hh:mm`), so the history still says what was asked |
| C3 | C5: `Tab` cycles the chat's states, never an agent; `Ctrl+A` and a header click pick the agent (`chat_pick.go:218-226`, Q3 of 2026-12-19) | Chat footer "`Tab agent`" (D§PR11) | Follow the directive: `Tab`/`Shift+Tab` switch agent, in the selector's order. The directive (2026-12-20) is newer than Q3 of 2026-12-19 and both are the person's, so it supersedes C5's Tab; master names this in the report to the person. The states stay reachable: the pending card by `Ctrl+R` (`keys.go:423`), a question by `Ctrl+T` (the panel, PR 8), History by `↑` on Compose's first line (new; `↑` is bound today only in History and a report, `chat_keys.go:30`, `:41`). PR 11 changes `chat_keys.go:34-35`, `:48-49`, `keys.go:421-422`, and rewrites `TestChatTabCyclesTheStates` and `TestChatTabOpensMastersFocusedCard` (`chat_pick_test.go:233`, `:279`) to the new keys |
| C4 | Q1 of 2026-12-19: unfolding a report never marks it read; only `m` or `V` (`chat_report.go:20-21`, `chat_keys.go:152-162`) | a click or Enter toggles a long message (D§PR8) | Compatible. A master plain message is read when shown, as today (`chatReadShown`, `chat.go:373-380`). **Amended** by `2026-12-22-dev-review-design.md` §C.4 (the person's answer of 2026-12-22): unfolding a report, or opening its page, marks it read; a folded one on screen stays unread. That PR changes `TestChatReviewMarkRead`; `TestChatShownMasterMessageIsReadInActivity` stays unchanged |
| C5 | Unread envelope #1266: `✉` badge, `u` to Activity filtered unread (`keys.go:326`, `unread_envelope_test.go`) | footers of 6-8 keys; `u` not listed (D§PR11) | Keep `u` working, listed in F1 only; the badge stays in the header (D: "Header unchanged"). The seven tests of `unread_envelope_test.go` stay unchanged |
| C6 | Plan inspector paths line #1265 (`plan_tab.go:592-594`) | PR 7 does not touch the inspector | No conflict: kept as is |
| C7 | Review shows merge-ready first (`board_model.go:192-195`); `m` merges from the Board (`keys.go:320`) | "merge needing `m`" goes to For you (D§PR3) | With Q1 A, a merge-ready card moves to For you, and `m` stays on it. With §7 it is in Merge, amber, and `m` still works there |
| C8 | C2: the person's block `#23456b` full width (`theme.go:327-330`), on by default (`chat.backgrounds`, `config/keys.go:225`); report and decision boxes (C3, C4) | no boxes, no blue bands (D§PR8) | Stop drawing the bands and boxes; `chat.backgrounds` defaults to **false**, and the setting stays for whoever wants it. That edits `config/**`, a risky path: 2 approvals with foureyes |
| C9 | Busmon renders markdown itself (`markdown.go:90`); glamour was **declined** on 2026-10-26: "it styles outside `theme.go` roles and the glyph set" (`2026-10-26-busmon-charm-design.md:72`) | Markdown through Glamour with the busmon theme (D§PR8) | §6 Q2, recommended A |
| C10 | Ink B is the person's (board-plan I); BV§2.4 kept it | not named; PR 5: "No other animation" | Remove it with E and D in PR 2. With the strip gone it is the last old effect, and "no other animation" reads as all of them. Named in the report to the person, so a "keep it" is a one-line revert of the plan, not of code |
| C11 | Retro questions are **typed-proof**: the chat never answers them (`chat.go:128-131`, `bus.RetroSender`). A retro prompt waiting in a terminal has no field: it is an observed `foryou/wait` item (`now_model.go:491-500`) | "What to do" offers `y/n/x` for a retro; check with retro-visibility (D§PR4) §6 Q4, recommended A, which follows the directive: "What to do" shows `y/n/x` on a retro card. On a retro ask (data), each key opens its answer page with that choice pre-selected, and the answer is sent only once typed, so the typed proof holds. On a prompt seen only in a terminal, busmon cannot answer (it never types into a pane; the dispatcher is the one pane writer): the line reads `y/n/x in the terminal · t go there`. retro-visibility (coder, blocked since 2026-12-13) shows its blocked reason and that line |
| C12 | `y` is copy, `x` closes an untracked thread, `n` and `e` are free on the Board (`keys.go:322-324`) | `y/n/x` in "What to do" (D§PR4); `y/n/e` and `A` in `/cleanup` (D§PR9); `A` is About (`keys.go:364`) | `/cleanup`'s keys live in its own overlay mode, where About cannot be reached, so `A` is free there. On the Board, `y`, `n` and `x` mean the retro choice only on a retro card, while its "What to do" offers them (Q4 A); `y` stays copy and `x` close on every other card. PR 4 adds a test per card kind |
| C13 | Lifecycle facts (§4 PR 5): no commit count (`request.Commit` is one sha, `tracking.go:25`); merge-queue CI only for a head in the queue (`MergeItem.CI`, `bus/mergequeue.go:82`); busmon reads no `{p}:cihist` today (`git grep -n -i cihist 0ca22c300 -- cmd/busmon` finds nothing) | 8 steps: accepted, branch, commits, PR opened, CI green, review, approved, merged (D§PR5), "no guessing" | Each step reads one named field (§3.1); no step is inferred from another, merged included. A step with no fact is `·`, one whose source is silent is `?` (CI with no entry, merged on a task closed with no merge record). The bar fills to the last step with a ✓; the inspector shows each step's ✓/·/?/✗. The order is the directive's. No new record (feature freeze): `{p}:cihist` exists (claude-bp-6, merged) |
| C14 | `display.animations`' comment says "the strip stays" (`config/keys.go:209-213`) | E removed | PR 2 edits the comment: `config/**` is risky (2 approvals with foureyes) |
| C15 | The sound picker: per-event files exist only for `decision` and `prompt` (`sound.file.<event>`, `config/keys.go:1430-1441`; `RaisedSoundEvents`, `config/notify.go:26`); the sounds are embedded by family (request, alert, soft, done; `internal/sound/embed.go:15`); there are no "3 themes" in the code (`git grep -n -i -E "sound\.theme|soundTheme|3 themes" 2d822153a` finds only colour themes) | groups Done / Request / Soft, "Silent", "the 3 themes" (D§PR10) | The groups are the directive's three, Done / Request / Soft, from the embedded families of those names. The alert family is not listed (the directive names no such group); master names it in the report to the person, and adding it is a one-line follow-up if asked. The picker lists the events that have a sound file, `decision` and `prompt` (`sound.file.<event>`, `config/keys.go:1430-1441`): one row each, its sound picked from the three groups; "the 3 themes" are the colour palettes (dark, light, 16): the modal is drawn in each. "Silent" is a value of `sound.file.<event>`, so its validator changes `config/**` (risky) |

### 3.1 PR 5: one field per step (read at `0ca22c300`)

| Step | ✓ when | Field (writer or reader) |
|---|---|---|
| accepted | the target accepted | `request.Accepted` non-zero (`cmd/busmon/tracking.go:37`) |
| branch | a branch is recorded | `request.Branch` non-empty (`tracking.go:24`) |
| commits | a head is recorded | `request.Commit` non-empty (`tracking.go:25`; set by `request review` or `done --commit`) |
| PR opened | a merge item exists for that branch | a merge item with `MergeItem.Branch == request.Branch` (`bus/mergequeue.go:33`) and `Number > 0` (`:30`), the PR shown. `Number == 0` is the git fallback, a branch and not an opened PR: the step is `?` |
| CI green | the head's finished checks | `{p}:cihist[head].result` green, `✗` on red (`bus/cihist.go:40-47`, read by `Bus.CIHist`, `:151`; a new busmon reader); else `MergeItem.CI` green or red (`bus/mergequeue.go:82`); else `?`. The head is `MergeItem.Head` when there is an item, else `request.Commit` |
| review | a reviewer was asked at the head | `nowReview.Waits` or `nowReview.Asked` non-empty (`cmd/busmon/now_model.go:92`, `:96`, built by `review`, `:1110`) |
| approved | the head has the approvals it needs | `len(nowReview.Approvers)` (`now_model.go:95`, from `bus.CurrentApprovers`, `:1167`) ≥ the count `review.Needed` gives for the item's `Class` (2 when unclassified) |
| merged | the dispatcher saw the head delivered | `request.MergedHead` non-empty (`tracking.go:48-50`, set at `:101`); a task closed `done` without it shows `?` |

## 4. The PRs

`keys.go`, `config/keys.go` and the goldens are one queue: one open PR at a time among those that
touch them. Every PR from 2 to 11 regenerates goldens (D: "goldens regenerated"; each changes a
drawing), so the goldens alone make **PRs 2 to 11 one chain** (as Board v3 and Chat v3 were). Most
also touch `keys.go` or `config/keys.go`; PR 3 and PR 5 do not. The order is the directive's: 2 to 8,
the checkpoint with the person after PR 4, then 9, 10 and 11 (11 after 8, as the addendum asks).

**Risky** means a path on `review.NeverSmall` or the guardrail floor (`review/needed.go:40-62`,
`guardrail/guardrail.go:25`). This repository has no `.agentbus/guardrails`, so the floor alone
applies today, and it does not hold `tests/acceptance/**` (only `Default`, doctor setup's content,
does: `guardrail/guardrail.go:29-30`). A risky PR needs 2 approvals, one of them foureyes. **PR A's first act
adds `.agentbus/guardrails`** with the one line `tests/acceptance/**` (the file adds to the floor,
`List`, `guardrail/guardrail.go:41-53`). That file is under the floor's `.agentbus/**`, so PR A is a guardrail
change, the person's typed word. From then on a PR that edits the acceptance tests is one too; no PR
below touches them.

| PR | Content | Files (main) | Size | After | Risky |
|---|---|---|---|---|---|
| 1 | this note | `docs/superpowers/specs/` | S | none | no (docs only) |
| A | `.agentbus/guardrails` (first), then the acceptance tests (§5) | `.agentbus/guardrails` (new, one line), `tests/acceptance/busmon/` (new package) | M | 1, §6 answered | **guardrail** (`.agentbus/guardrails` under the floor's `.agentbus/**`; the person's typed word) |
| 2 | cards, colour bars, selected frame, narrow empty column, order, `↓ n more`, column paging; E, D, B removed; the column-change fade | `board_view.go`, `board_queue.go` (`cardRows`), `board_strip.go`, `board_shuttle.go`, `board_ink.go` (deleted with their tests), `motion.go`, `tea_model.go`, `theme.go` (`UIGlyphs`), `now_keys.go`, `keys.go` (paging help), `config/keys.go` (comment, C14), goldens | **L** | A | **yes** (`config/**`) |
| 3 | routing (For you column, Blocked real blockers only, ⚠ unclosed review stays in Review), groups by record word, threshold 3 | no `keys.go`; `board_model.go` (`place`, `recordPlace`, `cardGroup`), `board_view.go` (column list), the banner (`tea_view.go` chip) per Q1, goldens | M | 2 | no |
| 4 | `⧗` stale, inspector's What blocks / What to do | `board_view.go` (`inspectorBody`, `cardHead`), `keys.go` (offers only), `theme.go` (`⧗`), goldens | M | 3 | no |
| 5 | progress bar from facts (C13), shimmer, inspector steps | new `board_progress.go` (§3.1), `mergequeue.go` (read `{p}:cihist` beside the queue, `:33`), `board_view.go` (line 2), `motion.go` (one effect), goldens; no `keys.go` | M | 4 and the checkpoint | no |
| 6 | queue line, `Q` toggle, click | `board_queue.go`, `keys.go` (`Q` help), `palette.go` (`/queue` text), goldens | S | 5 | no |
| 7 | Plan bars, one group, scroll anchor, click opens | `plan_matrix.go`, `plan_tab.go`, `listview.go` (anchor), `tea_update.go` (click), `keys.go` (`space` row removed), goldens | M | 6 | no |
| 8 | chat restyle, previews, hover, answers once, question panel, spaced LEDs, markdown (Q2) | `chat_rows.go`, `chat_report.go`, `chat_decision.go`, `chat_frame.go`, `chat_status.go`, `chat_keys.go`, `markdown.go` (or a new renderer, Q2), `keys.go` (compose table), `config/keys.go` (`chat.backgrounds` default, C8), `go.mod` if Q2 is B, goldens (120 chat goldens) | **L** | 7 | **yes** (`config/**`) |
| 9 | `/cleanup` and the item "Cleanup proposed" (§7.4) | `palette.go`, new `cleanup.go` (overlay mode), `keys.go` (its table), `skills/agent-bus-master/SKILL.md` (master's pass), goldens | M | 8 | **yes** (`skills/**`) |
| 10 | sound picker modal | `settings_*.go`, `sound.go`, `keys.go` (settings modal table), `config/keys.go` + validator ("Silent"), goldens | M | 9 | **yes** (`config/**`) |
| 11 | keys and `/chat` (§1.7) | `keys.go`, `palette.go`, `tour.go`, `keys_test.go`, `palette_test.go`, `triage.go`, every test naming a removed key (`board_keys_test.go:469-490`, `now_future2_test.go:176`, `triage_test.go`), goldens (every footer) | **L** | 10 | no |

- **Order:** the directive's, unchanged. PR 9 adds `/cleanup`'s palette row in today's style; PR 11
  then rewrites it with every other row. PR 10 is independent of the others' content, but the goldens
  keep it in the chain.
- **PR 9's transport, no new record:**
  1. `/cleanup` sends master a directive.
  2. Master answers with one ask, one question per row (where, since, why, the proposed verdict),
     options `apply` and `keep`; its free answer is `edit`.
  3. busmon draws an ask from master whose questions carry the `cleanup-` id prefix (a question id
     allows no `:`, and an ask holds 6 questions at most, `ValidateAskDef`, `bus/asks.go`) as the table
     overlay: `y` apply, `n` keep, `e` edit, `A` all rows seen after a confirm. Each answer goes
     through `answerCmd`, typed.
  4. Master acts only on answered rows.

  busmon counts the qualifying items itself for the "Cleanup proposed" item (blocked > 48 h, unclosed review,
  plan item without movement for 7 days, from the plan timeline). The first pass after merge is
  master's.
- **Split allowed:** PR 2, PR 8 and PR 11 are L. A coder who finds one past ~800 changed non-golden
  lines may split it in two on its own natural seam (PR 2: the removal of E, D and B; then the
  cards). Each half is a PR of its own in the chain. No other split.

## 5. Acceptance tests

Written by the architect, on a branch of their own, once §6 is answered (the answers change them),
reviewed by one reviewer, and merged before PR 2 starts (PR A, a guardrail change through its `.agentbus/guardrails`, §4). They are
outside-in: busmon's model fed a fixture, driven by key and mouse messages, read through `View()`,
as `tea_golden_test.go` does. They live in `tests/acceptance/busmon/` and name the PR they hold.

- **PR 2:**
  - a card is two lines, no border;
  - only the selected card has a frame, and its size equals an unselected one's;
  - each state's bar role, plus the state word in `PaletteNone`;
  - at 1900×1000 px (the reference geometry, taken as 236×60 cells) a column of 14 cards shows at
    least 12;
  - an empty column is narrower than a full one and says "empty";
  - `↓ n more` equals the hidden count;
  - PgDn in a column moves that column only;
  - with animations on, a column change gives a tick for at most 2 s, then none;
  - no strip row exists in any drawing.
- **PR 3** (property-based over generated boards):
  - a card with a person's item and a stage is never in Blocked;
  - with §6 Q1 A, such a card (retro prompt waiting, merge needing `m`, a question) is in For you
    and in no other column; with Q1 B, it stays in its stage column with the amber bar (since the
    sidebar's PR that removes the column, §7.7);
  - an unclosed review is in Review with `⚠`;
  - a group exists iff ≥3 cards of one column share a record word;
  - a card is drawn exactly once.
- **PR 4:**
  - a 49 h blocked card shows `⧗` and a 47 h one does not;
  - "What to do" equals the footer's offered keys for the same card;
  - a retro ask's card offers `y/n/x`; `y` opens its answer page with yes pre-selected and sends
    nothing until typed (§6 Q4 A);
  - a terminal-only retro prompt reads `y/n/x in the terminal · t go there`, and `y` there sends
    nothing;
  - on any other card `y` still copies.
- **PR 5:**
  - each step's mark from a fixture holding only that fact;
  - a merge item with `Number == 0` leaves "PR opened" `?`; `Number > 0` gives ✓;
  - CI `?` with no `{p}:cihist` entry and no merge item; green from a `cihist` entry alone;
  - a merged task with no merge item and no `{p}:cihist` entry shows merged ✓ and CI `?`;
  - a merged task with no merge item and a red `cihist` entry for its head shows CI `✗`: the
    history alone decides;
  - no tick when no working card is on screen, nor with animations off.
- **PR 6:** the line is drawn when collapsed; `Q` and a click toggle; the board shrinks by the
  queue's height.
- **PR 7:**
  - opening a group closes the other;
  - the opened row keeps its screen row, or moves up by the least that shows its first task (`pr7b`);
  - a click on a group row opens it;
  - the bars' counts equal P1's counts on the same fixture.
- **PR 8:**
  - no `│` bar, band or box in a chat drawing;
  - a 40-line message shows its preview and `▸ n more lines`;
  - a click toggles it, and the report is not marked read;
  - the person's answer appears once;
  - the question panel answers through `answerCmd` with typed, and its selection alone sends
    nothing;
  - a typed-proof question has no answer key.
- **PR 9:**
  - nothing is sent before a row's answer;
  - `A` asks for confirmation and answers only the rows seen.
- **PR 10:**
  - the modal fits 65-75 columns;
  - `/` filters;
  - preview fires once after 200 ms of no movement (fake clock);
  - Esc restores the old value;
  - "Silent" writes the silent value;
  - the configured sound has the green ✓, the previewed one the blue selection, and each event's
    default its "default" mark;
  - `A` toggles auto-preview; with it off, moving previews nothing;
  - Space replays the selected sound; `D` selects the event's default; Enter writes the selection
    and closes; Esc writes nothing;
  - a click selects a row; the wheel moves the selection;
  - the groups are Done, Request and Soft, in that order, and each description appears once.

- **PR 11:**
  - no two keys open the same overlay (the new test);
  - every footer key has a palette row showing that key;
  - `q` quits and `Q` is the Queue;
  - `/triage` still opens what `/chat` opens;
  - `/chat <message>` sends one message to master with that text and opens no window; `/chat`
    alone opens the window;
  - `w` opens nothing; `/nudge` on a card with a warning opens its owner's draft with the nudge
    line;
  - in the chat, `Tab` switches to the next agent in the selector's order and `Shift+Tab` back;
    `↑` on Compose's first line selects History.
## 6. Questions for the person (through master, in French)

1. **A For you column on the Board.** Since 2026-12-16, what waits on you is not a column: the
   header count and `T` open master's chat (board-redesign), and Board v3 moved that count into a
   banner (B3). The directive sends "merge with `m`", retro prompts and questions to For you, with
   an amber bar.
   - **A (recommended):** a fourth column, For you, narrow when empty. The B3 banner goes: the
     column says it. The header count stays.
   - **B:** no column. Those cards stay in their stage column with the amber bar, never in Blocked.
   - **Answered A, built by PR 3 (#1282). Changed to B on 2026-12-25** (`1798221389634-0`), as a trial
     ("on essaie comme ceci"): §7.
2. **Markdown in the chat.** The directive asks for Glamour. It was declined on 2026-10-26 because
   it draws with its own colours and glyphs, not the busmon theme's, and the 16-colour and no-colour
   modes would diverge.
   - **A (recommended):** keep busmon's renderer and add what Glamour would bring here: a background
     behind code blocks, bold, inline code in its own colour, list bullets. Everything comes from the
     theme in all three palettes.
   - **B:** Glamour, with a style built from the theme (a new dependency; the no-colour mode to check).
3. **Questions with options.** Since Chat v3 (C4, merged 2026-12-20), a question is a card inside
   the conversation, at its time.
   - **A (recommended):** as the directive says, a panel above the input (↑↓ Enter, click, Ctrl+T
     next, Esc later). The conversation keeps one line per question, "asked … answered at hh:mm",
     so the history stays readable.
   - **B:** keep the card in the conversation; the panel only for a question not yet answered.
4. **"y/n/x" on a retro card.** The directive asks for them. A retro answer must be typed by you (a
   protection: a key cannot prove it is you), and a prompt seen only in a terminal is not data busmon
   can answer.
   - **A (recommended, as the directive):** y/n/x shown on the retro card. Each opens the answer page
     with that choice pre-selected, sent once you type it. For a prompt only in a terminal, the card
     says "y/n/x in the terminal" and `t` goes there.
   - **B:** no y/n/x; "Enter answer" opens the page as today, `t` for a terminal prompt.

## 7. Amendment 2026-12-25: For you goes into the chat, with a bell

Every file:line in this section was read at origin/dev `30d729cf4`.

### 7.1 What the person decided

Their yes `1798221389634-0` to master's four points (`1798220425767-0`):

1. For you leaves the Board for the top of the chat. The card stays in its column with the amber bar.
2. A bell with a count shows while the chat is folded. It replaces choice 3 of report
   `1798153938062-0` ("no second counter").
3. The chat is folded by default.
4. The plan's order does not change: the sidebar comes after PR 11.

Everything else below is this design's, from an outside assistant's brief (`1798220408850-0`) checked
against the code. The column already left once (board-redesign, #1208) and came back with PR 3 (#1282).
This time the count is a bell in the header on every tab, and the items are a list pinned at the top
of the chat, where one line above the input named only one of them (`inboxPendingLine`).

### 7.2 When: the column leaves with the PR that draws the list

- **The column stays on the Board through PRs 8 to 11.** One PR of the sidebar adds the pinned list and
  removes the column (§7.6), so an item always has a place on screen, and the trial can be undone by
  reverting that one PR.
- Until then the acceptance tests of PR 3, dev review A and F2 hold as they are, and PRs 8, 9 and 11
  need no change under `tests/acceptance/`.
- **PRs 8, 9 and 11 add nothing that reads or draws the For you column** (`boardForYou`). They
  reach an item through the inbox, so they are right before and after it leaves.

### 7.3 PR 8

- The question panel shows the **focused item's** question (`inboxFocus`, `chat_inbox.go:241`), found
  by its ask id. `T`, a click on `◆ ask` and Enter on a card reach it through `openInboxAt` and
  `openItemChat`, and the pinned list will use the same two.
- **The pending line stays** (`inboxPendingLine`): until the sidebar it is the chat's only sign of the
  items that are not questions. PR 8 may restyle it. It draws no list and no bell.
- "Esc later" hides the panel. The question stays open, on the pending line and in the count.

### 7.4 PR 9

- "Cleanup proposed" is an **item**, not a card drawn for a column: a new record kind, `cleanup`, with
  one fixed key, placed by `recordPlace` as an item with no stage. It gets its word in `inboxLabel` and
  its line in `inboxSay` ("N items qualify"). It then shows where every item shows: today the For
  you column, the chat and the header count; after the sidebar, the list and the bell.
- It is there while more than 10 items qualify (D§PR9) and master has no cleanup ask open. Once that ask
  is open, the ask is the one entry: the same work is never counted twice.
- Opening the item (Enter on its card, or Ctrl+R in the chat) opens the `/cleanup` overlay, which says
  how many items qualify. **Opening sends nothing**: Enter there sends master the directive. With
  master's cleanup ask open, `/cleanup` and that ask's item both open the table.
- PR 8's panel leaves out a question whose id starts with `cleanup-`: the table answers it.
- An ask holds 6 rows, so master sends the next ask once the first is answered.

### 7.5 PR 11

- **`T` stays the chat on master at the oldest open item**, with "nothing waits for you" when there is
  none. This departs from the addendum ("`T` only jumps to the first For you card, no dialog"), because
  the person's point 1 moves that list into the chat. Master names it in the report to the person.
- **The new test compares the overlay and the place it opens at.** Three keys open the chat, each at
  its own place, and the test's table names them: `c` on the selected card's agent, else master
  (`openChat`, `now_shell.go:204`); `T` on the oldest item; `u` on the oldest unread message (dev review
  §C). A fourth key on the chat, or two at one place, fails.
- **Enter on an amber card is `boardEnter`'s act, in every column** (`now_keys.go:377`): it answers the
  ask, opens the merge dialog, goes to the terminal, or opens the item's page. The footer and "What to
  do" name it. This is what replaces `!`, F4 and `w`'s answer.
  - With several items it acts on the first that is not master's chat reply (kind `chat`), and the `◆`
    word names that same item. Today both read `Attn[0]`, whatever its kind.
  - `attnOf` gives an ask the jump `!` (`board_model.go`), which `diagnose.go:123` also reads as the
    action. With the key gone it becomes `enter`, and `boardEnter` tells an ask by its kind.
    `plan.go:376` tells the person "! answers": it changes too.
- `m` works on a merge-ready card in every column, as today. In the chat, letters stay text: a merge
  is opened from its item (§7.6), and its typed yes does not change.
- `/chat` alone opens what `/triage` opens today, `T`'s place.

### 7.6 What `chat-sidebar-spec` must contain

The task keeps its place, its owner and its check on `plan/v0.37-refresh`. **The plan file is not
edited:** the person's yes `1798154305134-0` is bound to `docs/plans/v0.37.json@e4b4b79`, and a change
would need a new one. Its title says "six choices"; choices 1, 2, 4, 5 and 6 of report
`1798153938062-0` stand, and choice 3 is §7.1's point 2. The spec cites both.

**Two PRs in `chat-sidebar-1`, one after the other** (`request review --more` on the first), named
`cs1a` and `cs1` in `knownPRs`. The task's check runs `cs1`, and `cs1a` runs with it once landed.

| PR | Content |
|---|---|
| `cs1a` | the chevron, the layout beside the page, focus, and the bell in place of the header's `◆ N for you` |
| `cs1` | the pinned list, the pending line's removal, and the column's removal with its cards back in their stage |

`chat-sidebar-2` (resizing, unread) does not change.

**The bell** (`cs1a`)
- At the right end of the header's first line, before the chevron: `<bell> For you 2 ‹`, on every tab,
  chat folded or open. It is the `hitInbox` chip moved and renamed, not a second one. A click does what
  `T` does; the chevron only folds and unfolds.
- The bell is the theme's own, one cell wide: `nfBell` with Nerd Font icons, else `◆` (`GlyphGate`). The
  mock-up's emoji is two cells wide and ignores the theme. Below 120 columns the words go and the glyph
  and count stay, as the chip does today. At 0 there is neither bell nor words.
- When the header is short of room it is the last item dropped, as the chip is today (priority 0,
  `header.go:139`).

**The list** (`cs1`)
- A zone at the top of the chat, `FOR YOU · 2`, one line per item from every agent: kind, agent,
  subject, age, oldest first. It is `inboxOpen`, not a second list. With no item, no zone.
- It stays when Tab changes agent. It takes a third of the thread's height at most, and 6 lines at most,
  then "↓ n more". A pane too short for one line of it and one of the thread keeps its title line, with
  the count.
- **Ctrl+T focuses the next item, Ctrl+R or a click opens it** (`inboxNext`, `inboxAct`). A question
  opens in PR 8's panel, any other item its page. From another agent's thread, a question goes to
  master's, and the draft left behind is kept. **Enter gets no new meaning in the input:** it would
  answer or merge by accident.
- The pending line goes, so nothing is said twice.

**The Board** (`cs1`)
- **Entry:** an item that `inboxOpen` lists, that is every attention item but master's chat reply, which
  is already a message of the thread. A card is amber when it has an entry.
- **A card with an entry is drawn once, without a key press, and never in Blocked** (Q1 B). Its
  column comes from its stage (`boardPlace`, `board_model.go:38-52`, every value):

  | Stage | Column of a card with an entry |
  |---|---|
  | in progress, review, merge | its own |
  | blocked | Merge or Review when another of its records gives it (Merge first), else In progress; line 2 still says "blocked" |
  | queued, other | In progress: an entry is never hidden in the Queue |
  | done | In progress: Done is drawn only with `d`. Line 2 still says "done" |
  | off, none | no card: the list and the bell are its places |

  `placeForYou` is no stage. Once its last entry goes, a card is placed as any other: back in Blocked,
  Done or the Queue if that is still its stage.
- A card with an entry never folds into a group.
- A card with only master's chat reply keeps its `◆ answer` mark, its stage's column and colour; with no
  stage it has no card. The header's `master N new` counts it.
- **Merge:** a merge-ready card is in Merge, amber. Dev review §F.2's "leaves For you" now reads "loses
  its bar and its entry", and "comes back to For you" reads "gets both back". The card is in Merge
  throughout.
- The inspector of an amber card is today's For you card's: "What to do" on top.

**One count.** The number of entries, computed once on `boardModel`, so that the projects page can
count a project it has not opened. `git grep -n 'boardForYou\|forYouCount()\|inboxStrip(\|\.actions()\|board\.You\|b\.You' 30d729cf4 -- cmd/busmon ':!*_test.go'` lists the readers:

| Reader | Today | After |
|---|---|---|
| the header, and the screensaver (`inboxStrip`: `tea_view.go:180`, `idleview_draw.go:69`) | entries | entries |
| the projects page's FOR YOU (`projects_counts.go:53`, `:132`) | cards | entries |
| the Board's frame, "7 cards · 9 actions" (`board_view.go:994-996`) | items, chat replies included | entries |
| the list's title | none | entries |
| the "not observed" notice (`board_view.go:707`), the diagnosis (`diag_scope.go:43`), the Plan's stages (`plan_matrix_model.go:66`) | cards with an item | unchanged: they ask which cards, not how many |
| `boardForYou` in `boardColsOf`, `cardStage` and the inspector (`board_view.go:261`, `:324`, `:1272`), and in `boardOf` | the column | goes; the inspector's test becomes "has an entry" |

The Plan tab draws no person's count today: `planHeader` ("N for you") has no caller outside tests.

**For that spec to settle:** the pane's width beside the page. `chat.width` takes 40 to 80 percent, 60 by
default (`config/keys.go:217`); the proposal wants about 35 at 160 columns. Choice 6 reuses the setting,
so either its floor goes down, a change of `config/**` (risky), or the Board gets 64 columns at 160.

### 7.7 Acceptance tests

- **PRs 8, 9, 11:** §5's stand unchanged. What §7.3 to §7.5 add is tested in `cmd/busmon` by each PR's
  coder:
  - PR 8: the panel shows the focused item's question, not the oldest one's; Esc leaves the count as
    it was;
  - PR 9: 10 items qualify, no item; 11, one; master's cleanup ask open, that ask alone; opening the
    item sends nothing;
  - PR 11: `T` with two items focuses the oldest; Enter on a card whose first item is a chat reply and
    second an ask answers the ask, and its `◆` says so; the overlay test fails on a second key at `T`'s
    place.
- **The sidebar's**, written with its spec, before `cs1a` starts, on the person's typed word
  (`tests/acceptance/**` is in `.agentbus/guardrails`):
  - folded, 2 items: the bell and 2 are on the three tabs; at 0, no bell; at 80 columns, the glyph and 2;
  - over random boards: the bell's number, the list's title and its lines plus "n more" agree;
  - over random boards that hold every stage of §7.6's table: a card with an entry is drawn once, amber,
    in the column the table gives, Done hidden and shown (`d`), and never in a group;
  - the same card once its entry goes: back in Blocked, Done or the Queue;
  - a card with only a chat reply is not amber and not counted;
  - Tab keeps the list; Ctrl+R on a question from another agent's thread opens it in master's, and the
    draft is still there on the way back; Enter on an empty input sends and answers nothing while no
    question panel is shown;
  - the merge yes: the card stays in Merge and loses its bar and its entry, and gets both back in each
    case of §F.2.
- **Tests that state the column**, changed on that same branch behind `inForce(t, "cs1")`, or `cs1a` for
  the header's words: `pr3_routing_test.go` (all but the group's fold), `dr_board_test.go` (the columns'
  order, the merge-ready card, the prompt cards), `dr_merge_card_test.go` (each `waitCard` in "For you",
  and `forYouN`, which reads `◆ N for you`), and `boardColumns` in `board_helpers_test.go`.

### 7.8 `cs1`'s removal grep

`git grep -n -i 'boardForYou\|for you'` over the whole repository, uncut, on that PR's base. Most hits
name the list, which stays. These state the **column** at `30d729cf4`, outside tests and specs:

- code: `board_model.go`, `board_view.go`, `merge_yes.go`, `projects_counts.go`, `plan_matrix_model.go:40`,
  `tour.go:190` (and `tourVersion`, with the tour's goldens);
- docs: `docs/architecture.md:456`, and the fragments `r3-pr3-routing.md`, `dr-f2.md`, `board-plan-b.md`,
  `kanban-3-board-model.md`, `kanban-4-board-renderer.md`. `cs1a` changes the header's chip in
  `queue_strip.go`, `header.go` and `board-redesign-4.md`.

The challenge names each other hit as kept.
