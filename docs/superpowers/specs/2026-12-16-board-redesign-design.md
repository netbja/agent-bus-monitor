# Board redesign: no For you column, three columns, a detail that follows the cursor, the chat as the inbox (board-redesign)

- Status: design note r1, not built. Subject `board-redesign-spec`.
- Date: 2026-12-16. Author: architect. Base: origin/dev `466b127f1`. Every file:line below is at
  that sha.
- Source: the person's directive `1797460580703-0` §2 (busmon UI/UX), their answers in thread
  `1797461452283-0` (item 2: "the chat with master … more functional and pleasant than this For you
  column, on which I no longer have any history"), relayed by master in the same thread.
- Feature freeze (directive §1): this note **removes and moves**; it adds no new record, stream,
  setting or bus command. Everything it draws comes from a source busmon already reads.
- **Amends** board-plan-refinements (`2026-12-13-board-plan-refinements-design.md`) §2 (`Col` is
  For you when `Attn` is not empty), §4.1 (the drawer), §6.1 (Plan's For you overlay), and
  busmon-kanban (`2026-12-10-busmon-kanban-design.md`) §3.1-§3.2 (the For you column) and §4.3 (the
  drawer). Everything else in those notes stands.
- Out of scope, separate tasks: the Board and Activity colours and the removal of Activity's request
  mode (coder's `board-colours-no-request-mode`); the Plan redesign (directive §2, "Plan", after
  this note); the agent lifecycle and per-project config (directive §3, §5-§8, the second note).
- Claims are marked **[code]** (read at the base), **[dir]** (the directive or the answers),
  **[inferred]** (reasoning, no probe).

## 1. The question each view answers

The directive's principle is "one view answers one question" [dir]. Today tab 1 answers two: what is
the team doing, and what waits for me. The For you column carries the second, and the person reports
two failures with it: it is a column (it costs a fifth of the width for what is often one card), and
it has no history (an item vanishes the poll after it clears, board-plan-refinements §3.1: "items are
recomputed from the sources at every poll, never stored").

After this note:

| Place | Its one question |
|---|---|
| **Board** (tab 1) | Where does each piece of work stand? |
| **Chat with master** (`c`) | What waits for me, and what did I decide? |
| **Header count** | Is anything waiting for me right now? |
| **Activity** (tab 3) | What happened? (unchanged) |

## 2. What exists today (base `466b127f1`)

- **Columns**: `For you, In progress, Review, Merge, Blocked, Done` (`board_model.go:31`), Done shown
  with `d`. A column is 36 cells and a gap of one (`boardShownCols`, `board_view.go:36`); at
  120 cells three columns show and the window scrolls (`boardWindow`, `board_view.go:42`) [code].
- **Placement**: a card goes to For you when it has an attention item (`placeCol`,
  `board_model.go:51`; refinements §2), else to its stage's column [code].
- **Attention items**: `attnItem{Key, Kind, Agent, Since, Need, Jump}` (`board_model.go:60`), built
  by `attnOf` (`board_model.go:68`) from the sources of refinements §3.2: master's report to the
  person, master's reply while the chat is closed, an explicit ask, a terminal prompt, a report
  `--needs answer`, an unchanged `unknown` screen, a mergeable PR, a gate holding the person [code].
- **Drawer**: under the board, opened by `enter`, follows the selection on a movement key only, closes
  when its key is gone (`fillBoard`, `board_view.go:730-740`) [code].
- **Header strip**: `decide · merge · unread`, a partition of For you (`stripOf`,
  `queue_strip.go:22`) [code].
- **Chat** (`chat.go`): a pane on the right, ~60 % of the width, over the current tab; the thread with
  one agent read from the archive (3 days, `chatDays`, `chat.go:28`) and the live streams; `Tab`
  moves to the next agent; the agent's pending ask questions are listed in the thread
  (`chatAsks`, `chat.go:82`) and answered from the input, except a question needing a typed proof,
  which opens its ask page or dialog (`typedProofQuestion`, `chat.go:102`) [code].
- **Keys tied to For you**: `T` triage, "the Board's first For you card" (`keys.go:304`,
  `ActTriage` handled `tea_update.go:356`, palette `palette.go:88`, tour `tour.go:211`); narrow
  tier's view `4 For you` (`keys.go:346`); `PanelForYou` appears in 13 non-test lines
  (`git grep -n PanelForYou origin/dev -- 'cmd/busmon/*.go' | grep -v _test`) [code].
- **History of a decision** exists in the streams already: an ask is a `cmd` entry `type=ask`, each
  answer a reply `cmd` whose `ref` is the ask id (`bus/asks.go:28-32`); the hash keeps the ask's
  state until `|e` expiry (`bus/asks.go:22-27`, `:305`). The archive (`H`) keeps the cmd entries
  after the stream trims them [code].

## 3. The Board: three columns and a detail pane

### 3.1 Columns

**In progress · Review · Blocked** (Done with `d`, as today).

- **For you goes.** A card's column is `placeCol[Stage]` always; the `Attn` items no longer move it.
  A card with an item keeps an orange `◆` in its head (the item's kind as one word: `ask`, `prompt`,
  `merge`, `answer`), so the Board still shows *where* the person is waited on, without a column.
- **Merge folds into Review.** Review and Merge are one question ("is it landing?"); the card's
  sub-line names the step: `review · reviewer-codex`, `merge · ready`, `merge · rebase pending`
  (refinements §2's sub-lines). Precedence inside the column: merge-ready first, then by priority
  and oldest, as `sortNow` orders Review today.
- **Queued** stays the `› N queued` fold under In progress; **other open** the `› N other open` fold.
- **Unlinked items** (a prompt, a wait, an ask with no task: refinements §2 "stage `none`") are no
  longer Board cards. They live in the chat only (§4). The Board shows work, not questions.

Why three and not four: at 120 cells, three columns and the detail pane fit only if one column
goes; Merge is the one whose cards are fewest and whose question Review already asks (Q1).

### 3.2 The detail pane

- Always open on tab 1 at the right of the columns, the width `clamp(w*35/100, 40, 64)`; the columns
  share the rest with today's rule (`boardShownCols`, `boardWindow`, unchanged). At 80 cells: one
  column and the detail; at 120: two; at 160: three [inferred, from 37k-1 + the detail width].
- **It follows the cursor, no `enter`** [dir]: it shows the selected card (`u.selKey`), and is
  redrawn on every selection change and every poll. When `selKey` is gone after a build, the
  selection moves to the nearest card in the same column (or the column's empty text), and the
  detail follows it. Refinements §4.1's "never the nearest card" was about a drawer *opened on* a
  card; a pane that always shows the selection has no stale card to protect.
- **Content**, top to bottom: the task and its owner; the stage line; the attention items (each with
  its `Need` and `Jump` key); the PR (branch, head, reviewers' verdicts); the last exchange (two
  messages, refinements §7); the health marks. The same fields the drawer draws today, moved.
- **Narrow tier** (below 80): no side pane; `enter` opens the detail full width over the list, `esc`
  returns (the narrow tier's existing view switch).
- `enter` on a card no longer toggles a drawer; it runs the selected card's first item's `Jump` (an
  ask: `!`; a merge: `m`; a prompt: `t`), else does nothing.

## 4. Where asks, merges and alerts go: the chat as the inbox

### 4.1 One place: master's thread

Every attention item, whatever agent it comes from, is drawn as a **card** in the chat's thread
with master (Q2). A card is not a message: busmon draws it from the item, at the item's `Since` in
the thread's time order, and it sends nothing. Its head names the source agent and the task:
`◆ ask · coder · board-plan-k`, then `Need` in one line.

**In the chat every letter is text** (the input owns the keyboard, refinements §4.2), so a card has no
letter keys. One card is the **focused** one (marked `▸`, the oldest open card when the chat opens);
`enter` on an **empty** input runs its action, as `enter` on an empty input unfolds the newest
question today (`chatAnswer`, `chat.go:112`); the cycle key of Q4 focuses the next open card.

| Item (refinements §3.2) | Card | Action from the card | Clears when |
|---|---|---|---|
| Explicit ask, any agent | the ask's title and its questions | its options unfold; digit + `enter` answers, as `chatAnswer` does today (`chat.go:112`); a typed-proof question opens its ask page | the ask leaves `open` |
| Report `--needs answer` | the report's first line | the report opens; the reply is typed in the input, on its thread | answered |
| Terminal prompt | `coder waits on its terminal` | attach (today's `t`) | the observation changes |
| Unchanged `unknown` screen | `coder may be waiting (screen unchanged 2 min)` | attach | output resumes |
| Mergeable PR | `PR #N ready · both approved at <short head>` | today's merge confirm (typed yes) | merged or not mergeable |
| Gate holding the person | the gate's subject | the gate opens | the gate closes |
| Master's report to the person | the report, as a message (already in the thread today) | — | read |

- **No excerpt in a card.** Refinements §3.3 forbids a terminal excerpt in the chat; a prompt card
  carries the agent and the time only, and `t` is the way to see it.
- **Authority is unchanged.** A card's keys call the same commands as today's For you keys
  (`answerCmd`, the merge dialog, `agentbus attach`); the chat never writes a typed proof
  (`typedProofQuestion`). Placement still reads `from`, which grants nothing (refinements §3.2).
- **Pending cards stay reachable.** Cards still open are also listed, one line each, in a band above
  the input (`2 waiting: ask coder · merge #1190`), oldest first; the cycle key (Q4) focuses the next one
  and scrolls to it. A card scrolled out of view is never lost.
- **Other agents' threads.** `Tab` to an agent's thread still shows its own asks (today's
  `chatAsks`); the same card appears in both, answered once.

### 4.2 The header count

The strip keeps its partition rule and loses the column it partitioned: `◆ 3 for you`
(`decide + merge`, `stripOf`), and `master 2 new` stays beside it. Clicking it, or `c`, opens the
chat on master, scrolled to the oldest open card. `0` draws nothing. The strip's own test still
holds: its count equals the open cards.

### 4.3 Alerts

An alert (an escalation, the ACL record, an `input not ready`) places a **card** in **Blocked**,
as today (`board_model.go`, refinements §3.2 "keeps its place … as the card's stage"); it is not an
attention item and does not become a chat card. System-wide alerts stay on the alert line
(busmon-future §3). Nothing in this note moves them.

## 5. History stays readable

The person's complaint is that For you forgets. In the chat:

- A **cleared card stays in the thread**, folded to one line with its outcome and who closed it:
  `✓ ask · coder · answered "B" by you 14:02`, `✓ merge #1190 · merged 14:10`,
  `✓ prompt · coder · resumed 14:05`. The outcome is read from the source: the ask's state and its
  answer reply (`bus/asks.go`), the merge from the delivery record, a prompt from the observation's
  change (no source states it after the fact: the line says `resumed` with the time busmon saw it).
- **How far back**: the thread's window, `chatDays` (3 days), read from the archive and the streams
  as today. A card whose source left the window (an ask past `|e`) is drawn from its archived
  `type=ask` cmd and its reply, so an answered ask is readable as long as the archive keeps it.
  A prompt card is not on any stream: it is kept only while busmon runs (Q3).
- `H` (history) is unchanged and remains the long-range view.

## 6. Keys

Checked against `keys.go` at the base.

| Key | Today | After |
|---|---|---|
| `T` triage | the Board's first For you card (`keys.go:304`) | opens the chat on master at the oldest open card; hint `inbox` |
| `4` (narrow tier) | the For you view (`keys.go:346`) | removed; `4` becomes Agents, `5` goes |
| `enter` on a card | toggles the drawer (`keys.go:296`) | runs the card's first item's `Jump`; nothing else |
| `!`, `m`, `t`, `w`, `c` on a card | as today | as today (they act on the selected card's item) |
| `Ctrl+T` in the chat (Q4) | after the open-question hint, answer in its question panel (`keys.go:391`) | focus the next open card; `enter` on an empty input acts on it |

Tests: `TestFooterMatchesBindings`, `TestHelpListsEveryBinding` (`keys_test.go`) cover each change;
the tour (`tour.go:211`) and palette (`palette.go:88`) lines change with `T`.

## 7. What is removed

- The `boardForYou` column, `placeForYou` in `placeCol`, `Col` computed from `Attn`.
- `tea_foryou.go` and `PanelForYou` (13 non-test lines, §2), the narrow tier's For you view.
- The drawer's open/close state (`u.drawer`, `u.open[key]` for drawers); the drawer's rows move into
  the detail pane.
- Plan's For you line becomes the header count; its overlay (refinements §6.1) waits for the Plan
  redesign note.

## 8. Build steps (each a small PR into dev, goldens at 80×30, 120×40, 160×45)

1. **Columns.** For you and Merge removed from the drawn columns; `◆` on a card with items; unlinked
   items off the Board; Merge's cards in Review with their sub-line. Tests: every record kind of
   refinements §2's fixture lands in one of the three columns; a card with an ask stays in its stage
   column with `◆ ask`; a mergeable card reads `merge · ready` in Review.
2. **Detail pane.** The drawer's content at the right, following `selKey` on every move and poll;
   `enter` runs the first `Jump`. Tests: goldens over `j k h l`; a selected card removed by a poll
   (the nearest card selected, the pane follows); the narrow tier's full-width detail.
3. **Inbox cards in the chat.** Every item drawn in master's thread at its `Since`, the pending band,
   the actions of §4.1, cleared cards folded with their outcome. Tests: one per item kind (card
   drawn, action key calls today's command, cleared line's outcome); a prompt card holds no screen
   text (the A6 fixture of refinements §3.3, run on the chat); an answered ask past the stream's
   trim is drawn from the archive.
4. **Removals and keys.** `PanelForYou`, `tea_foryou.go`, `T`'s new target, narrow `4`, help, tour,
   palette, the header count's click. Tests: the key tests above; `git grep PanelForYou` empty.

Steps 1 and 3 touch disjoint files and may run in parallel; 2 follows 1; 4 follows 1-3.

## 9. Open questions (one recommendation each)

1. **Columns.** A (recommended): three, In progress · Review (with merge) · Blocked, the detail pane
   at the right. B: four, Merge kept, the detail pane under the columns at 120 cells and less. C: one
   list grouped by stage with section headers, the detail at the right (the lazygit/k9s shape the
   directive cites; drops the column motion of board-plan J).
2. **Where an agent's ask goes.** A (recommended): master's thread, every item, one inbox. B: the
   asking agent's thread, master's showing only its own; `Tab` cycles with a per-agent badge.
3. **Prompt cards after a restart.** A (recommended): not kept; a prompt is current state, and the
   card's history line exists only while busmon runs. B: keep cleared prompt lines in the local file
   (`~/.cache/agentbus`), the agent and times only, never screen text.
4. **The key that focuses the next open card in the chat.** Letters are text there; `Ctrl+N` is
   taken (the message mode, `keys.go:400`); `Ctrl+G` is bound by `compose.go:130`. A (recommended):
   `Ctrl+T`, whose meaning today (answer the open question in its panel, `keys.go:391`) widens to
   "the next open card", an ask's card opening that same panel. B: `Tab` on an empty input, which
   today moves to the next agent (board-plan-k K5b) and would change meaning.
5. **The chat's width.** A (recommended): keep ~60 %, over the tab, as built. B: a fixed side pane
   that never closes on tab 1, replacing the detail pane when open.
