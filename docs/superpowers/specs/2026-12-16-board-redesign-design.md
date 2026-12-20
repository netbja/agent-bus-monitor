# Board redesign: no For you column, three columns, a detail that follows the cursor, the chat as the inbox (board-redesign)

- Status: design note r7, not built. Subject `board-redesign-spec`.
  - r2, foureyes r1 (reject at `eeede04b6`, verdict `1797461809821-0`): §4.1 lists every For you
    record kind `recordPlace` places, with today's action and proof (was 6 of 13; the "gate" row had
    the wrong source); §4.3 puts the ACL confirm in the chat; §3.2 keeps refinements' "never another
    task" and states the invariant, the choice put to the person (Q6); §5 separates the ask hash's
    7 days from the stream trim, and names the merge outcome's source (none); §6 the `v` alias and
    the context-key note.
  - decisions: Q1-Q5 answered A by the person (§9); Q6 open.
  - r6 (after #1199 merged): Q6 decided by the person, "Stay on slot" (A), relayed by master in
    `1797485167872-0`; two step-1 calls by master with coder2 (`1797466546000-0`) recorded in §3.1
    and §8 step 1: unlinked items stay ◆ cards in the other open fold until step 3; the
    "not observed" notice stays visible on the Board.
  - r8, with step 3 (`board-redesign-3`): unlinked items leaving the Board moves from step 3 to step 4
    (master `1797526223144-0`), with the Board entry points step 4 retargets (§3.1, §8).
  - r7, foureyes r6 (reject at `1b46b944`, verdict `1797485707464-0`): the other open fold is closed
    by default (`board_view.go:570`, `foldOf` `:478` draws one dim count, no `◆`), so an unlinked item
    sat hidden. §3.1 and §8 step 1 now lift a card with an item out of the fold into In progress,
    the rule the code already applies to a marked queued card (`board_model.go:173-177`), with a test.
  - r4, reviewer-codex r1 (reject at `eeede04b6`, verdict `1797462407752-0`): §3.2's pane width;
    `clamp(w*35/100, 40, 64)` left 104 cells at 160, two columns, not the three claimed. Now
    `clamp(w*30/100, 40, 48)` plus a gap, with the worked counts.
  - r5, reviewer-codex r4 (reject at `5574317d`, verdict `1797462951478-0`): `v` is not `enter`'s
    alias on the Board; it opens the row's page today and keeps doing so (§3.2, §6).
  - r3, foureyes r2 and r2+decisions (reject at `122e97f1f` and `d0742af9c`, verdicts
    `1797461986399-0`, `1797462009300-0`): §7 and step 4 no longer remove `tea_foryou.go`; `forYou()`
    and the inputs of `openForYouItem` stay, only the view goes; step 4 tests every §4.1 row still
    opens its page.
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
  *Until step 4 lands* (decided with coder2 on step 1, master `1797466546000-0`; step 4 since master `1797526223144-0`): they stay on the
  Board as `◆` cards (`placeOther`, `board_model.go:45`). The `› N other open` fold is closed by
  default and draws only a dim count (`board_view.go:570`, `foldOf` `:478`), so a card **with an item**
  is never kept in it: like a marked queued card today ("a mark is never hidden in a fold",
  `board_model.go:173-177`), it is drawn in In progress itself, with its `◆`; only cards with no
  item stay in the fold. So nothing the person must answer is unseen before the chat draws it; step 4
  takes them off the Board.
- **The "not observed" notice stays visible** (same decision): the For you column's empty-state text
  `nothing confirmed · <agents> not observed` (`board_view.go:583` at `e58d6eb4b`, refinements §3.2: unknown
  readiness is never "nothing here") does not leave with the column; step 1 draws it on the Board.

Why three and not four: at 120 cells, three columns and the detail pane fit only if one column
goes; Merge is the one whose cards are fewest and whose question Review already asks (Q1).

### 3.2 The detail pane

- Always open on tab 1 at the right of the columns, the width `P = clamp(w*30/100, 40, 48)`, one
  gap cell between it and the columns; the columns share the rest, `w-P-1`, with today's rule
  (`boardShownCols`: `k` columns need `37k-1` cells, `board_view.go:34-38`; `boardWindow`, unchanged).
  Worked: w=80 → P=40, 39 cells, one column; w=120 → P=40, 79 cells, two (73); w=160 → P=48,
  111 cells, three (110); wider, three (all there are). Step 2's goldens at 80×30, 120×40 and
  160×45 pin these counts.
- **It follows the cursor, no `enter`** [dir]: it shows the selected card (`u.selKey`), on every
  selection change and every poll; a card that moves column keeps the selection (refinements §4.1).
- **When the selected card leaves the board** after a build (merged, closed, its item cleared and
  no stage left), refinements §1.4 conflict 1 holds: the selection is **not** moved to another card.
  The pane says `this card left the board` with the last stage it had, and the selection stays on
  the empty slot until the person moves (`j k h l`, a click). Decided by the person (Q6, "Stay on slot").
- **Invariant**: an action key (`enter`/`v`, `!`, `m`, `t`, `w`, `x`, `+`, `-`, `F`, `c`) acts only on
  the card whose key the person last selected by a movement or a click. After a build where that key
  is gone, each of them flashes `the selected card left the board` and does nothing. Test (step 2):
  select card A, a poll removes A and puts B where A was drawn; each action key in turn runs no
  command and draws the flash; `j` then selects B and `m` acts on B.
- **Content**, top to bottom: the task and its owner; the stage line; the attention items (each with
  its `Need` and `Jump` key); the PR (branch, head, reviewers' verdicts); the last exchange (two
  messages, refinements §7); the health marks. The same fields the drawer draws today, moved.
- **Narrow tier** (below 80): no side pane; `enter` opens the detail full width over the list, `esc`
  returns (the narrow tier's existing view switch).
- `enter` on a card no longer toggles a drawer; it runs the
  selected card's first item's `Jump` (an ask: `!`; a merge: `m`; a prompt: `t`), else does nothing.
- `v` is unchanged: on the Board it opens the selected row's page (`ActOpen` remapped to
  `ActNowPage`, `tea_update.go:151-153`, then `nowPage`, `now_keys.go:35-39`), today and after.

## 4. Where asks, merges and alerts go: the chat as the inbox

### 4.1 One place: master's thread

Every record `recordPlace` sends to For you today (`board_model.go:278-346`, including `planPlace`'s
`decide`, `:354`) becomes a **card** in the chat's thread with master (Q2), whatever agent it comes
from. A card is not a message: busmon draws it from the record, at its time in the thread's order,
and it sends nothing. Its head names the source agent and the subject:
`◆ ask · coder · board-plan-k`, then its `say` line (the words For you draws today).

**In the chat every letter is text** (the input owns the keyboard, refinements §4.2), so a card has no
letter keys. One card is the **focused** one (marked `▸`, the oldest open card when the chat opens);
`enter` on an **empty** input runs its action, as `enter` on an empty input unfolds the newest
question today (`chatAnswer`, `chat.go:112`); the cycle key of Q4 focuses the next open card.

**One action path.** A card's action is `nowPage(row)` (`now_keys.go:152-193`) on the row the record
came from: the function `enter` runs on that For you card today. The chat adds no action and no
proof; every proof stays where it is. The table is every kind; the search was
`git grep -n 'placeForYou' origin/dev -- cmd/busmon/board_model.go` and
`git grep -n 'Section: nowNeedsYou\|nowNeedsYou, "' origin/dev -- cmd/busmon/now_model.go cmd/busmon/aclsync_view.go`
at `466b127f1`; every hit is a row below.

| Record (kind/word, writer) | Card | Action today (`nowPage`) | Proof it needs | Clears when |
|---|---|---|---|---|
| `ask`/`ask` (`now_model.go:393`) | the ask's title, its questions | `pushAsk` (the ask page); in the chat the options unfold and a digit answers, as `chatAnswer` does | a typed-proof question: the ask page only (`typedProofQuestion`, `chat.go:102`) | the ask leaves `open` |
| `request`/`ask`: a tracked request to the person still `requested` (`now_model.go:295-298`) | `request to you · <from> · <task>` | the request page (`ovRequest`) | none (the request verbs) | not `requested` |
| `draft`/`decide`: the plan draft (`now_model.go:361`) | `plan <p> draft waits your typed yes` | the Plan tab on the draft (`plan-draft`, `now_keys.go:169-175`); the chat closes | the yes typed on the Plan tab | its ask leaves `open` |
| `promote`/`decide` (`now_model.go:368`) | `release: dev <sha> checked, promotion to main` | `openPromotion` (`now_keys.go:165`) | the promotion dialog's typed yes | its ask leaves `open` |
| `base`/`decide`: the delivery-base offer (`now_model.go:191`) | `delivery base: <offer>` | `openBaseOffer` (`now_keys.go:167`) | the dialog's confirm | the offer is gone |
| `merge`, mergeable (`now_model.go:435`) | `PR #N ready · approvals` | the merge item's page (`openForYouItem`); `m` there | the merge's typed yes, master merges | leaves the queue or not mergeable |
| `foryou`/`review`: a gate holding the person (`now_model.go:476`, `rankGate`) | the gate's subject | the gate's page (`openForYouItem`) | as today | the gate closes |
| `thread`/`review` or `ask`: a challenge or directive the person owes (`now_model.go:526-528`) | the thread's subject | the thread's root (`thr:`, `pushMessage`); the reply is typed in the input | none | answered |
| `report`/`needs` (`now_model.go:486`) | `<agent> needs you: <first line>` | the report's page (`openForYouItem`) | none | answered or read |
| `foryou`/`wait`: a terminal prompt or an unchanged screen (`now_model.go:496`) | `coder waits on its terminal` | `openForYouItem`; attach | none | the observation changes |
| `plan`/`decide`: the person's plan task waiting or blocked, no ask (`now_model.go:340`) | `plan task <id> waits for you, no question asked` | the plan task's page (`ovPlanTask`) | none | the task's state changes |
| `acl`/`confirm` (`aclsync_view.go:152`) | `ACL: confirm <n> lines` | `openACLConfirm` (`now_keys.go:163-164`) | the confirm box | confirmed or the record goes |
| `chat`/`reply`: master's reply on a card's exchange (`now_model.go:653`) | none: it is a message of this thread already | opening the chat reads it | none | read |

- **No excerpt in a card.** Refinements §3.3 forbids a terminal excerpt in the chat; a wait card
  carries the agent and the time only, and attach is the way to see it.
- **Placement grants nothing.** Placement still reads `from`, which grants nothing (refinements §3.2).
- **Test (step 3), table-driven over every kind above**: for each, `enter` on the focused card runs
  the same page as `nowPage` on that row; a `recordPlace` case returning `placeForYou` with no row in
  the test's table fails it, so a kind added later must be placed here.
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

Alerts keep the place their stage gives them; none becomes a chat card unless the table above lists
it:
- an `escalation` record and an `acl`/`blocked` record (`aclsync_view.go:150`, section Attention)
  place the card in **Blocked** (`board_model.go:332-333`, `:338-342`);
- an `acl`/`confirm` record (the person must confirm lines, `aclsync_view.go:151-152`) is a chat card
  (§4.1), and the Board has no card for it (no task);
- `master`/`down` stays off the Board (`board_model.go:334-335`), on the alert line (busmon-future §3).

## 5. History stays readable

The person's complaint is that For you forgets. In the chat:

- A **cleared card stays in the thread**, folded to one line with its outcome:
  `✓ ask · coder · answered "B" by you 14:02`, `✓ merge #1190 · left the queue 14:10`,
  `✓ wait · coder · resumed 14:05`.
- **Where each outcome is read**:
  - an **ask**: the `{p}:asks` hash keeps a closed ask's questions and answers `askRetention` = 7 days
    after it leaves `open` (`bus/asks.go:48-49`, `|e` set at `:305`), longer than the thread's
    window (`chatDays` = 3, `chat.go:28`): inside the window the card is drawn from the hash, whole.
    The ask's `cmd` entry trims with the stream (MAXLEN, about 20 h here) and its archived copy holds
    only the title (`'command', ARGV[3]`, `bus/asks.go:292`): past the hash's 7 days only the title
    and the answer replies remain;
  - a **merge**: no record says "merged". The merge queue is derived and not remembered
    (`bus/mergequeue.go:14-17`); an item that leaves it may have merged or lost an approval. The line
    says `left the queue` with the time busmon saw it, never `merged`, and is kept only while busmon
    runs (Q3);
  - a **wait** (prompt, unchanged screen): no source states it after the fact; the line says
    `resumed` with the time busmon saw it, kept only while busmon runs (Q3);
  - the **dialog kinds** (draft, promote, base, ACL confirm, plan decide): the ask's hash where
    there is an ask (draft, promote), else `resolved` with the time busmon saw it (Q3).
- `H` (history) is unchanged and remains the long-range view.

## 6. Keys

Checked against `keys.go` at the base. `v` shares `enter`'s binding (`ActOpen`, `keys.go:296`), but on the
Board it is remapped to the row's page (`tea_update.go:151-153`): the two keys differ there.

| Key | Today | After |
|---|---|---|
| `T` triage | the Board's first For you card (`keys.go:304`) | opens the chat on master at the oldest open card; hint `inbox` |
| `4` (narrow tier) | the For you view (`keys.go:346`) | removed; `4` becomes Agents, `5` goes |
| `v` on a card | the row's page (`ActNowPage`, `tea_update.go:151-153`, `now_keys.go:35-39`) | unchanged |
| `enter` on a card | toggles the drawer (`keys.go:296`) | runs the card's first item's `Jump`; nothing else |
| `!`, `m`, `t`, `w`, `c` on a card | as today | as today (they act on the selected card's item) |
| `Ctrl+T` in the chat (Q4) | after the open-question hint, answer in its question panel (`keys.go:391`) | focus the next open card; `enter` on an empty input acts on it |

Tests: `TestFooterMatchesBindings`, `TestHelpListsEveryBinding` (`keys_test.go`) cover each change;
the tour (`tour.go:211`) and palette (`palette.go:88`) lines change with `T`.

## 7. What is removed

- The `boardForYou` column, `placeForYou` in `placeCol`, `Col` computed from `Attn`.
- The For you **view** only: `PanelForYou` (13 non-test lines, §2), the narrow tier's For you
  view, and its drawing. **`tea_foryou.go` stays as a source**: `forYou()` (`tea_foryou.go:38`) builds
  the merge, wait, gate and report items (read by `workInput`, `board_model.go:388`, and
  `projects_counts.go:42`; kept as `m.forYou`, `tea_model.go:733`), and `nowPage` reaches those kinds
  only through `m.forYou` → `openForYouItem` (`now_keys.go:181-185`). Kept: `forYou`,
  `attentionInputs`, `attnAgent`, `attnObs`, `fromAttention`, `foldLines` and its helpers,
  `stallItems`, `decisions`, `unreadItems`, `m.forYou`, `openForYouItem` (`tea_update.go:428`). A function of that file is
  removed only when the build finds no non-test caller of it left
  (`git grep -nE '[^A-Za-z]<name>\(' -- 'cmd/busmon/*.go' | grep -v _test.go`); at `466b127f1` that
  search already finds none for `forYouPanelItems`, `forYouLabel` and `forYouEmpty` (step 4 removes
  them with their tests, and `forYouEmptyRows`, `planPointer`, `nextPlanTask` once only they call
  each other).
- The drawer's open/close state (`u.drawer`, `u.open[key]` for drawers); the drawer's rows move into
  the detail pane.
- Plan's For you line becomes the header count; its overlay (refinements §6.1) waits for the Plan
  redesign note.

## 8. Build steps (each a small PR into dev, goldens at 80×30, 120×40, 160×45)

1. **Columns.** For you and Merge removed from the drawn columns; `◆` on a card with items; unlinked
   items kept as `◆` cards until step 4, drawn in In progress (not in the closed other open fold)
   while they hold an item (§3.1); the "not observed" notice kept on the Board (§3.1); Merge's cards in
   Review with their sub-line. Tests: every record kind of refinements §2's fixture lands in one of the
   three columns; a card with an ask stays in its stage column with `◆ ask`; a mergeable card reads
   `merge · ready` in Review; an unlinked prompt (no task) is drawn in In progress with `◆ prompt`
   while the other open fold is closed, and a stageless thread with no item stays in the fold.
2. **Detail pane.** The drawer's content at the right, following `selKey` on every move and poll;
   `enter` runs the first `Jump`. Tests: goldens over `j k h l`; a selected card removed by a poll
   (nothing selected in its place, the pane says it left; the invariant's test of §3.2); the
   narrow tier's full-width detail.
3. **Inbox cards in the chat.** Every record of §4.1's table drawn in master's thread at its time,
   the pending band, the actions, cleared cards folded with their outcome. Tests: §4.1's
   table-driven test (every kind, the same `nowPage`); a cleared line per outcome source of §5; a prompt card holds no screen
   text (the A6 fixture of refinements §3.3, run on the chat); an answered ask whose cmd entry is trimmed is
   drawn whole from the hash.
4. **Removals and keys.** Unlinked items leave the Board (§3.1; moved from step 3 by master, `1797526223144-0`: their Board entry points, `T`, the header's decide chip, the Plan's For you overlay, the row hints, are retargeted in this step, so they leave with them). `PanelForYou` and the For you view (§7: the sources stay), `T`'s new target, narrow `4`, help, tour,
   palette, the header count's click. Tests: the key tests above; `git grep PanelForYou` empty; §4.1's table-driven test still passes
   after the removal: every row opens its page, the merge, wait, gate and report rows through
   `m.forYou`.

Steps 1 and 3 touch disjoint files and may run in parallel; 2 follows 1; 4 follows 1-3.

## 9. Questions: all decided

Q1-Q5 were answered by the person with the recommendation, relayed by master in `1797461889525-0`
(2026-12-16). They were asked at r1; r2 widened Q3 from prompts to every cleared line with no source
(merge, dialogs without an ask): the answer, "not kept after a restart", is applied to all of them
(A). Q6 was added at r2 and answered "Stay on slot" (A) by the person, relayed by master in
`1797485167872-0` (2026-12-17).

1. **Decided: A.** **Columns.** A (recommended): three, In progress · Review (with merge) · Blocked, the detail pane
   at the right. B: four, Merge kept, the detail pane under the columns at 120 cells and less. C: one
   list grouped by stage with section headers, the detail at the right (the lazygit/k9s shape the
   directive cites; drops the column motion of board-plan J).
2. **Decided: A.** **Where an agent's ask goes.** A (recommended): master's thread, every item, one inbox. B: the
   asking agent's thread, master's showing only its own; `Tab` cycles with a per-agent badge.
3. **Decided: A.** **Cleared lines with no source (wait, merge, dialogs without an ask) after a restart.** A
   (recommended): not kept; they are current state, and their history line exists only while busmon
   runs. B: keep them in the local file (`~/.cache/agentbus`): kind, agent, subject and times only,
   never screen text.
4. **Decided: A.** **The key that focuses the next open card in the chat.** Letters are text there; `Ctrl+N` is
   taken (the message mode, `keys.go:400`); `Ctrl+G` and `Ctrl+K` are the `compose.context_key` alternatives
   (`compose.go:124-130`), taken only when the person chooses one. A (recommended):
   `Ctrl+T`, whose meaning today (answer the open question in its panel, `keys.go:391`) widens to
   "the next open card", an ask's card opening that same panel. B: `Tab` on an empty input, which
   today moves to the next agent (board-plan-k K5b) and would change meaning.
5. **Decided: A.** **The chat's width.** A (recommended): keep ~60 %, over the tab, as built. B: a fixed side pane
   that never closes on tab 1, replacing the detail pane when open.
6. **Decided: A ("Stay on slot").** **The selected card leaves the board.** A (recommended): refinements' rule holds; the selection
   stays on the empty slot, the pane says the card left, every action key does nothing until the
   person moves (§3.2's invariant). B: the selection moves to the nearest card in the column, the
   pane follows it; action keys then act on a card the person did not pick, so B needs a one-poll
   guard after any move the person did not make.
