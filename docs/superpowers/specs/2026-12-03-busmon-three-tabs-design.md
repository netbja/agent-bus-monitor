# busmon in three tabs: Now, Plan, Activity (busmon-three-tabs)

- Status: design note r4, not built. Subjects `busmon-three-tabs-spec` (r1-r3, merged as #995)
  and `busmon-three-tabs-answers` (r4).
  - r4: the person's six typed answers (§12) folded in: Q1 (§5, §10), Q2 (§6), Q3 (§5), Q4
    (§7.1), Q5 (§3), and Q6, the review counter's 7-40 hex head prefixes, for display only, with
    the approval's binding at merge unchanged on the full SHA (§4.3).
  - r4, foureyes r4: a gate is judged an old head's only against a head the subject is known to
    have had (the ledger's verdict heads, the merge item's `Head`/`ApprovedHead`); any other gate
    gives `a/?`, so a bus id or a date in a challenge never drops it (§4.3, §11).
  - r2, foureyes r1 (reject, three points): only untracked agent-to-agent threads are hidden, so
    tracked tasks between agents stay in In progress and Waiting (§4.2, §4.6, §9); Triage's acts
    move from `R` `A` `X`, which are the recap, About and Services' restart, to one `c` and a
    picker (§7.1); the review count has a rule for when no plan is loaded, since the verdict
    ledger is read only with one (`plan.go:83`) (§4.3).
  - r3, reviewer-codex r1 and foureyes r2's nit: the review count's denominator is per head: a
    gate counts only when its challenge text names the current head, `a/?` when a gate names
    none; a blocked merge row's `Approvers` (the older head's) give no count (§4.3).
- Date: 2026-12-03. Author: architect. Base: origin/dev `92e3e88f`.
- Source: the person's typed directive, cmd `1796333573005-0` (from `bernard`, `human=yes`,
  `typed=yes`, read with `agentbus history --thread 1796333573005-0 --json`), relayed by master as
  task `busmon-three-tabs-spec` (cmd `1796333593981-0`). It replaces the "tab 5 Requests"
  directive, which this note does not build. The directive's last line, the 9 "body lost" tasks,
  went to coder2 as separate work; this note only shows such rows (§4.2).
- Related, and changed by this note (§10): plan-lifecycle §B (the Plan tab,
  `2026-11-27-plan-lifecycle-design.md`), merge-ready (`2026-11-29-merge-ready-design.md`),
  concierge §4 (`2026-11-27-concierge-design.md`), code-intel §8 (`2026-11-26-code-intel-design.md`),
  the Requests view (`2026-10-28-requests-view-design.md`), the Work view
  (`2026-11-30-work-view-polish-design.md`), the triage walk (`2026-11-06-busmon-queue-triage-design.md`).

## 1. Goal and the rule behind it

The person's words: "know where to look without thinking". Today the lower zone has four tabs, and
a fifth was proposed. The redesign keeps three, by what the person is doing:

| Tab | The person's need | Holds |
|---|---|---|
| **1 Now** (default) | operate | everything open that needs a person or an agent to move, one row per task |
| **2 Plan** | organize | today's Plan tab, plus a side pane: Next, Ideas, Releases |
| **3 Activity** | investigate | today's feed, plus quick filters |

The top band (header and queue strip) and the For you panel are unchanged. Board, Work and the
Requests sub-view go, and every feature they hold moves somewhere named in §9.

Three constraints from the directive hold throughout:
- **One view model, independent records.** No record is merged or rewritten; only the rows are.
  A task with a blocked state, an open request and a pending approval is one row, in its highest
  section.
- **No new polling, no agent tokens, no new Redis key.** §8.4 shows that every fact comes from a
  read busmon already does.
- **Nothing lost.** §9 is the migration table; its step-2 test walks it (§11).

## 2. What exists today (facts this note builds on)

- **Layout.** The shell uses `shellLayoutFor` (`cmd/busmon/tea_layout.go:136-155`):
  - wide is 120 columns and up;
  - medium is 80 to 119;
  - narrow is below 80 (`layout.go:47-50`).

  At wide, For you sits top-left (36-56 cells) beside Agents, above one tabbed lower panel
  (`tea_layout.go:161-184`). At medium the three are stacked (`:201-228`). At narrow there is one
  view under a tab bar (`:232-268`).
- **Tabs.**
  - `lowerTabs = {Activity, Board, Work, Plan}` (`tea_layout.go:12`).
  - At narrow, `narrowPanels = {ForYou, Agents, Activity, Board, Work, Plan}` (`:16`).
  - Keys `1-4`, or `1-6` at narrow, pick a tab (`keys.go:316-324`); `←/→` step and wrap
    (`keys.go:264-265`, `tea_update.go:529-540`).
  - The default is focus on For you, with the tab on Activity (`tea_model.go:279`).
- **Requests** is a sub-view drawn under the tab it was opened from (`F2`/`r`,
  `tea_layout.go:9-11`, `tea_update.go:785-793`).
- **Overlays** are a page stack (`tea_reader.go:305-339`). `pop` and `close` never touch
  `ui.focus`, `ui.tab` or a list's state. So tab, row and scroll survive an overlay because nothing
  resets them; nothing saves or restores them.
- **Selection.**
  - `SetItems` keeps the selection by key, and falls back to the old index when the key is gone
    (`listview.go:99-121`).
  - While Activity is live, the viewport is pinned to the bottom (`listview.go:390-391`), so a
    new event moves the selected row up the screen.
  - Once paused, the viewport is anchored by key (`:392-395`).
- **Paging.** PgUp, PgDn, Home and End work in every list and page except the recap: `recapKey`
  (`tea_signals.go:269-292`) handles only esc, the arrows, `j k n p`, tab, enter, `o` and `Y`.
  That is the "Where was I" bug the directive names.
- **Board actions.** Resend, reassign and cancel are not busmon actions. The Board's footer names
  them as text, "resend (dispatch)" and "cancel/reassign (master)" (`board.go:203-209`).
- **No promote act.** busmon has no "promote". The only promote is the CLI's `agentbus promote`
  (dev→main).
- **`/` and `p`.** `/` opens the command palette everywhere (`keys.go:258`). `p` and `P` open the
  plan drawer from any panel (`keys.go:298`).
- **The answer path**, whose behaviour Now must keep identical:
  - an option goes through `Model.answer(n)` → `answerCmd(a, q, choice, "")` (`tea_reader.go:818`,
    `:849`), then `Bus.Answer` (`bus/asks.go:478`). That writes a reply with `human=yes`,
    `typed=yes`, plus an audit line;
  - free text goes through the compose window's `answerCmd(a, q, "", body)` after `followAsk`
    (`tea_compose.go:1043-1066`);
  - a merge yes goes through the typed dialog (`merge_keys.go:157`) and `bus.TypedMergeApproval`
    (`bus/mergeapproval.go:110`);
  - a plan draft is adopted only on its ask's `yes` (`plandraft.go:224`).

## 3. The tabs, the tiers and the keys that switch them

- `lowerTabs = {Now, Plan, Activity}`. `PanelNow` is new. `PanelBoard`, `PanelWork` and
  `PanelRequests` are removed. `PanelReleases` becomes the side pane (§5).
- **Default:** `tab: PanelNow`. Focus stays on For you, as today: the directive keeps For you
  unchanged, and its first row is still what the person answers first.
- **Keys:**
  - `1`, `2`, `3` pick Now, Plan and Activity at every tier;
  - `←/→` step the three and wrap;
  - `tab` and shift-tab cycle the visible panels, as today.
- **Narrow** (the person, Q5, `1796336074737-0`): the views become `{Now, Plan, Activity,
  ForYou, Agents}`, with keys `1-5`. The three
  tabs keep their numbers at every width; For you and Agents follow. This changes the narrow
  order, where For you was `1`. The For you summary in the header still shows its counts.
- **`r` and `F2`** no longer open a Requests sub-view. They select Now with the filter `all`
  (§4.6), so a hand that knows `r` lands on every thread, as today.
- The tab bar reads ` 1 Now  2 Plan  3 Activity `, with the active one in `RoleAccent`, as
  `lowerTitle` draws it today (`tea_view.go:387-404`).

## 4. Now

### 4.1 One view model

A new pure function, `nowOf(in nowInput) nowModel`, in `cmd/busmon/now_model.go`. It has no
reads; its input is the snapshot the poll already holds (§8.4). It replaces `workOf`
(`work_model.go:169`) as the producer of what the person sees. `workOf`'s outputs that others
read are kept as functions over `nowModel`, with the same names and the same answers:
- `youCount` and `decideCount`;
- `strip()`, which feeds the header chips (`tea_view.go:130`);
- `forYouLabel` (`tea_foryou.go:451`);
- the For you empty state (`tea_foryou.go:485`);
- triage (`triage.go:304`);
- the projects counts (`projects_counts.go:42`).

A test (§11, step 1) checks that each one returns the same value as before on the existing
fixtures.

**A row is keyed by its subject:**

| Key | Built from |
|---|---|
| `task:<id>` | a board entry, its tracked request (the board's `request` field), the plan row of the same id (`planLinks`), its gates (by gate subject), its merge items (by `Subjects`), its asks (an ask whose `ref` or task names it) |
| `ask:<id>` | an open ask that names no task |
| `merge:<head>` | a merge item whose subjects name no board task |
| `thr:<id>` | an untracked thread with no task: a directive or challenge root from the cmd stream (the Requests view's classifier, `requests_view.go:223-309`) |
| `esc:<id>` | a dispatcher escalation (`type=escalation`, which carries `agent`, not `ref`: `bus/dispatchkeys.go:290`) |
| `plan:<id>` | a plan task with no board entry yet |

The join is by these keys only, never by text. A record that names a task the model cannot find
(a gate whose subject is no task) gets its own row under its own key. A row lists every record it
joined, and the drawer (§4.4) shows them all.

### 4.2 Sections, in precedence

A row's section is the highest one any of its records qualifies for. Sections are drawn top to
bottom, each foldable (`space`), and each shows its count in its heading.

| Section | A record qualifies when | Folded by default |
|---|---|---|
| **Needs you** | an open ask to the person; a merge item (any verdict: green, amber, blocked); a plan task whose owner is the person (`plan.Person`), `Waiting` or `Blocked`; an untracked thread owed by the person (`secOwed`, challenges excepted, as Work does: `work_model.go:181-187`); a For you `gate` or `wait` item | no |
| **Needs attention** | a tracked request `blocked`, or `ClosedUnaccepted`; availability `missing` ("body lost", `board.go:88-94`); delivery `missing` or `expired` (`bus/delivery.go:392-420`) or an escalation for the owner newer than the owner's last status ("failed dispatch"); a board alert: owner lost, no acceptance after `board.no_accept_after`, no reply after `board.no_reply_after` ("stale", `board.go:95-113`); master down (`board.go:116-127`) | no |
| **In progress** | a tracked request `accepted`, `working` or `review`; an open review gate between agents | no |
| **Waiting** | a plan task `Upcoming` with an open dependency (`WaitingOn`); a tracked request `requested` and not yet accepted, without an alert; a `waits:` tag (the target at its wip limit, `wip.go:71`) | yes |
| **Other open** | every other open row: an untracked directive between agents, a plan task upcoming and free | yes |

- **Done** rows are in no section. `d` shows them in a sixth section, **Done**, at the bottom.
  That is Board's `d` (`keys.go:299`) on the joined rows.
- **The order inside a section:**
  - Needs you uses For you's rank, then age (`tea_foryou.go:25-33`);
  - Needs attention takes the oldest alert first (Board's rule, `board.go:163-178`);
  - In progress and Waiting go by priority, then oldest first (`threadRank`,
    `requests_view.go:448-468`);
  - Other open goes in plan file order.
- **Hidden agent-to-agent threads.** Only an **untracked** thread row (`thr:`, §4.1) whose
  sender and target are both agents is hidden unless the filter shows it (§4.6): a directive or a
  challenge between agents that no board entry tracks, the Requests view's "directives between
  agents" and its gated reviews with no task. This is the directive's "agent-to-agent requests via
  filter f". **Every tracked task is shown**, whoever sent it: master→coder work, accepted or in
  review, stays in In progress, and queued work in Waiting, as Board and Work's TEAM show them
  today. A hidden thread with an alert or an escalation is not hidden.

### 4.3 Columns

| Column | Shows | Dropped below 130 columns |
|---|---|---|
| mark | `▶` the selection; the section's glyph (`!` needs you, `●` attention, `◐` in progress, `○` waiting) | never |
| subject | the plan step and title, else the task id, else the thread's subject (requests_view's subject rule) | never; truncated last |
| owner | the board owner, the ask's sender, the merge item's author | never |
| state | one word: `ask`, `merge`, `decide`, `blocked`, `body lost`, `stale`, `failed`, `review 2/3`, `accepted`, `waits <dep>`, `queued`, `done` | never |
| stage | `build › review › merge`, from `stageLine` (`work_kanban.go:480`), Work's in-progress line | yes, first |
| note | the alert text, `own: …`, `parallel: …`, the plan id | yes, second |
| prio | `high`/`low`; `↑`/`↓` below 130 | shortened, not dropped |
| age | since the row's newest record | never |

**The review count** `review a/n`:
- `a` is the head's current approvers, `CurrentApprovers` (`bus/approvers.go:9`), over the
  verdict ledger the plan reader already keeps (`plan.go:88-175`), for the request's subject and
  its `Branch` head.
- `n` is the distinct reviewers asked **at that head**:
  - those with a verdict (approve or reject) whose `head` is the current head;
  - plus those with an open gate on the subject **whose challenge names the current head**. A
    gate has no head field (`GateMeta` is challenger, subject, text: `bus/gates.go:22`), but its
    text is the whole challenge, stored unchanged (`cmd/agentbus/main.go:527`). A **head token**
    is a whole word of 7 to 40 lowercase hex characters (the person, Q6: git's default short sha
    is 7, this project's challenges use 8, e.g. `42920a63`).
  - A gate counts when one of its head tokens is a prefix of the current head. A text that names
    both an old head and the current one ("supersedes b04cc929") counts.
  - A gate is an old head's, and is not counted, only when one of its tokens prefixes a head the
    subject is **known** to have had other than the current one: a `head` of the subject's
    verdicts in the ledger, or the merge item's `Head` or `ApprovedHead` (both already read,
    §8.4). A hex-looking word is not a head by its shape: a bus id (`1796328686481-0`), a date
    (`20261203`) or a word like `decade` matches no known head (foureyes r4).
  - Any other gate cannot be placed: no token, or tokens that prefix neither the current head
    nor a known old one. The count then shows `review a/?`, and the drawer lists that gate as
    `head not named`.

  So no gate on the subject is silently left out: each is counted, judged old against a head the
  subject had, or makes the count unknown. In the no-ledger branch the known heads are the merge
  item's alone, so an old-head gate there is `a/?` unless the merge item names that head.

  **For display only** (the person, Q6). The prefix match decides one number on one screen, and
  nothing else reads it. **The approval's binding at merge stays on the full SHA:**
  - `a` is not a prefix match: `CurrentApprovers` keeps a verdict only when `v.Head == h`, the
    full head (`bus/approvers.go:20`);
  - the person's merge yes is refused unless its head is a full commit SHA
    (`bus/mergeapproval.go:118`, `:247`), and master's check matches the merge item's full
    `Head` (`:307`).

  None of these changes. No path from the counter reaches them: the counter is computed in
  `nowOf` and drawn, and nothing writes or decides from it. A test pins this (§11, step 1).

  Both reads exist already (the gates in `agentState.gates`, the ledger in §8.4).

There is no setting for a required count; busmon never invents one. With no challenge yet, the
state is `review` alone.

**Without the ledger.** busmon reads the verdict ledger only while a plan is loaded
(`readPlan` returns before `VerdictsAfter` when `!r.has`, `plan.go:83`), and only as far as it
has caught up. The count uses the ledger only when it is current: a plan is loaded, the read
reached the end (`caughtUp`) and returned no error (`vErr`). Otherwise:
- when the row has a merge item for that head **and the item is not a blocked row** (its
  `Approval` is empty), `a` is its `Approvers` (the merge queue's own current approvers, read
  every poll, `poll.go:256`), and `n` is `a` plus the gates counted by the head rule above. A
  blocked row's `Approvers` are the older head's (`bus/mergequeue.go:60-63`, foureyes r2), so it
  gives no count;
- with no merge item, the state is `review` alone, and the drawer says `review count needs the
  verdict ledger, read with a loaded plan`.

The ledger read is not extended to the no-plan case: that would be a new read on every poll,
which §8.4 rules out. A test covers the three cases: ledger current, merge item only, neither.

**The < 130 rule** (the directive): below 130 columns a tab hides its secondary columns, in the
order in the table, before it truncates a subject. Plan and Activity get the same rule (§5, §6),
each with its own list in its section. A test renders each tab at 129 and 130 columns and checks
that the subject is cut only once every droppable column has gone.

### 4.4 The drawer

`enter` on a row opens an inline drawer under it; a second `enter`, or `esc`, closes it. One
drawer is open at a time. It holds, in this order:
1. **The records**, one line each: the board entry (state, owner, changed), the tracked
   request's diagnostics line (next action, delivery, attempts, availability:
   `tracking.go:178-275`), the plan row, each gate, each merge item with its merge-ready verdict
   (§10.4).
2. **The thread**, newest last, at most 6 lines, then `… N earlier (v opens the page)`. It comes
   from the cmd stream busmon already holds (`b.Recent(["cmd"])`, `poll.go:124`). A body outside
   the retained window says `body not retained`, as the request page does (`tracking.go:259`).
3. **Approvals and verdicts** for the row's subjects, from the same ledger as §4.3.
4. **The reply box**, a one-line editor under the records. The drawer opens with the cursor on
   the row, not in the box, so that `enter` closes the drawer again and `1`-`3` still switch
   tabs. `i` (today's `ActCompose`, `keys.go:291`) puts the cursor in the box; `esc` takes it
   out; `esc` again closes the drawer.

   **Sending is the For you path, unchanged** (§2):
   - On a row with an open ask, the box sends the **free answer**: `enter` calls
     `answerCmd(a, q, "", body)` after `followAsk`, as the compose window does
     (`tea_compose.go:1043-1066`). An **option** is picked with `!`, which opens that ask's page
     (`pushAsk(id)`), where `1`-`9` answer through `answer(n)` as today. The drawer does not
     bind digits, because `1`-`3` are the tabs.
   - On a merge row, the box does not send; it says so. `m` opens merge-ready's typed `yes`
     dialog (`merge_keys.go:157`), and only that dialog writes.
   - On any other row, `enter` in the box sends a message to the row's owner (the reply key's
     target, `reply_key.go`). It is the compose path, `human=yes`, with no `typed` proof, exactly
     as `r`/`i` on a page today; a draft to another agent is held as `reply_key.go` holds it.

   `Ctrl+O` in the box moves the text into the compose window for several lines, as the input
   line does. `v` opens the row's full page: `ovRequest`, `ovTask`, `ovPlanTask`, `ovAsk` or
   `ovMerge`, whichever today's `enter` opened (`tea_update.go:301-330`).

While the box has the cursor, printable keys type and the row keys of §4.5 do nothing.

A test drives `!` and the drawer's reply on an ask row. It checks that the bus holds the same
fields as when the same ask is answered from For you (`human`, `typed`, `said`, `qid`, and the
audit line). That is the directive's "answering from Now records the same as For you today".

### 4.5 Keys (Now panel)

| Key | Act | Built from |
|---|---|---|
| `enter` `v` | open or close the drawer; `v` in the drawer opens the full page | `ActOpen` |
| `i` | with the drawer open: the cursor into its reply box; with none open: the input line, as today | `ActCompose`, scoped |
| `!` | on a row with an ask: open that ask (`pushAsk(id)`); elsewhere the global `!` (the oldest ask) | `ActAsk`, scoped |
| `m` | on a merge row: merge-ready's `m` (typed yes); elsewhere nothing, with a flash "no merge on this row" | merge-ready step 3 |
| `p` | on a merge row: merge-ready's `p` (report a problem); elsewhere the global plan drawer | merge-ready step 3 |
| `T` | the triage overlay (§7.1) | `ActTriage` |
| `d` | show or fold the Done section | `ActShowDone` |
| `space` | fold or unfold the selected row's section; on a heading, that section | new, Now only |
| `f` | the filter (§4.6) | `ActFilter`, per tab |
| `x` | on an untracked `thr:` row: close the thread, after `y` (Requests' `d`, `tea_dialogs.go:167-251`, unchanged; refused on challenges and tracked requests) | moved from Requests |
| `+` `-` | priority on a tracked request or a plan task row | `ActPriorityUp/Down` |
| `y` | copy the row (Board's task line, Requests' bodies) | `ActCopy` |
| `pgup` `pgdn` `home` `end` | page, first, last | existing |

`d`/`del` close untracked threads on Requests today. On Now, `d` is the Done section, the
directive's `d done`, so the close moves to `x`. `x` is free in panel scope: its other bindings are
on pages (`keys.go:409`, `432`, `485`, `502`).

### 4.6 The filter

`f` opens the line filter with Activity's syntax (`filter.go:11-38`): `@agent`, words, terms
ANDed. Now adds these words:
- `all`: show the hidden agent-to-agent threads (§4.2);
- `between`: only rows whose records are all between agents, tracked tasks and hidden threads
  alike (the Board's "between agents" filter, `board.go:148-150`, which hides rows to or from the
  person);
- `done`: the Done section alone;
- `notices`: the notice threads, which Requests folded into one line (`requests_rows.go:284-301`),
  as `thr:` rows in Other open.

The filter is per tab, the frame title shows it (`Now · filter: all`), and `esc` clears it.
plan-lifecycle §B7's rule for the Plan tab is the same.

### 4.7 Stable selection (also §8.1)

The Now list keeps the selection by key, as `SetItems` does. Its viewport is anchored on the
selected row's screen line:
- when rows arrive or leave above it, the viewport shifts so that the selected row stays on the
  same line;
- when the selected row changes section, the selection follows its key, and the viewport moves to
  keep it on its line, clamped to the list's ends;
- only when the key is gone does the selection fall back to today's rule, the row now at the old
  index.

A test sends a poll that inserts three rows above the selection and moves the selected row from
In progress to Needs attention. It checks that the same key is selected on the same screen line.

## 5. Plan

The Plan tab is plan-lifecycle §B as it will be built by step 6, with one change: a **side pane**
replaces the Releases column (`PanelReleases`, `releases.go:130-282`). Today that column is shown
from 130 columns and toggled with `V`.

- **The side pane has three views, Next, Ideas and Releases**, which the directive's "tab"
  switches. `tab` already cycles panels, so on the Plan tab, with the side pane shown, `tab` moves
  focus between the list and the pane. Inside the pane, `[` and `]`, or `tab` again, switch the
  view; the frame shows `Next · Ideas · Releases` with the active one in `RoleAccent`.
  - **Next** is Work's NEXT (`work_model.go:207-229`): upcoming plan tasks with no open
    dependency, then tracked `requested` requests that no plan task names. It differs from the
    Plan board's NEXT section on purpose: it lists requests, the section does not.
  - **Ideas** is Work's IDEAS (`work_model.go:232-243`): broker ideas `to discuss` and not
    planned, plus the checkout's idea notes. `enter` opens `ovIdea`; F6 stays the full Ideas page.
  - **Releases** is today's column, unchanged: the next release's decided ideas, the current plan,
    past tags. `enter` opens what it opens today (`releases.go:233-282`).
- **Width.**
  - From 130 columns, the side pane is shown, as the Releases column is today
    (`kanbanMinWidth`, `tea_layout.go:95-111`).
  - Below 130, `V` opens it as an overlay over the list, which is plan-lifecycle's releases
    overlay widened to all three views.
  - Below 130 the list drops, in order, the prio column, then the agent column clipped to 7 cells
    (plan-lifecycle §B7), before it cuts a title.
- **The collision with plan-lifecycle §B7.** §B7 puts the selected task's detail and mini
  timeline in a right pane from 160 columns. The directive's side pane takes the same place. The
  person's answer (Q1, `1796335932858-0`):
  - the side pane takes the right from 130 columns;
  - the detail and timeline stay in §B7's bottom strip at every width;
  - the strip grows from 2 to 6 lines from 160 columns, to hold the timeline's newest four
    events.
- **Keys** (the directive: "enter task, +/- priority, p promote, d done"):
  - `enter`: the task's page, or a group fold (§B9, unchanged);
  - `+` and `-`: priority (unchanged);
  - `d`: show or fold the done rows (unchanged, §B9);
  - `p` (the person, Q3, `1796335980366-0`): busmon has no "promote". On the Plan tab `p`
    shadows the global plan drawer, which is redundant there. `p` on an Ideas row sets the idea
    to `decided`. That is today's `y` on F6 (`SetIdeaState`, `ideas_actions.go:32`), which puts it
    in the Releases view's "next". On a Next or task row it does nothing, with a flash.
  - §B9's other keys are unchanged: `c`, `f`, `D`, `V`, `a n x z`.

## 6. Activity

Today's feed (`activity.go`), with:
- **Quick filters:** All, Reports, Verdicts, Requests, Errors. They are chips in the frame title,
  stepped with `[` and `]` and clicked with the mouse. Each is a preset term ANDed with `f`'s
  filter, so `f @coder` plus the Verdicts chip shows coder's verdicts.

  | Chip | Shows (by the event's kind and cmd type, as `lookEvent1` reads them, `activity.go:32-78`) |
  |---|---|
  | All | everything (today) |
  | Reports | kind `report` (the `auto` ones included), and the cmd report notices (`reportSubject`) |
  | Verdicts | cmd `verdict` |
  | Requests | cmd `directive` (a directive with a task is the feed's `request`), `challenge`, `reply`, `complete` |
  | Errors | cmd `escalation` and `blocked`, and a `status` whose state is `blocked` |

  The feed has no health events and `notify` carries no level, so Errors reads only what the
  feed holds; health stays on F5.
- **`enter`** expands the line in place; a second `enter` opens the page (today,
  `tea_expand.go:39-42`).
- **`G` / `End`** go live (today, `ActLive`).
- **`y`** copies (today).
- **`f`** filters (today).
- **Search is `f`; `/` stays the palette** (the person, Q2, `1796335948520-0`). `/` opens the
  palette on every tab, Activity included (`keys.go:258`), and `f` already matches free words.
  The directive's "/ search" is answered by `f`; nothing new is bound.
- **`t` jump to task:** on a line whose event names a task (a request's task, a report's
  `--task`, a verdict's subject that is a task id), `t` selects Now, unfolds that row's section,
  selects the row, and opens its drawer. A line with no task flashes "no task on this line". `t`
  is free on Activity; its panel binding is Agents' attach (`keys.go:286`).
- **Stable selection while live (§8.1):** in live mode the selection is the newest row. Moving it
  with `↑`, `k`, PgUp or a click pauses live, so the viewport is anchored by key, as it is when
  paused today (`listview.go:392-395`), and new events never move the selected row. `G` resumes.
  Today a selected row stays live until it is pushed out of the window (`listview.go:290-311`);
  this note makes the pause immediate.
- **Below 130 columns** the columns drop in this order before the message is cut: `to` (into the
  message, as narrow does today, `activity.go:80-93`), then `type` shortened to 3 cells.

## 7. Overlays

They are unchanged as a page stack. **Return:** popping an overlay restores tab, row and scroll,
which today holds only because nothing resets them. This note makes it a checked rule. A test
opens each overlay of §7 from each tab, with a row selected and the list scrolled, closes it, and
compares `ui.tab`, the selected key and the viewport top with the values before.

### 7.1 Triage (`T`)

Today's summary and walk (`triage.go`) are unchanged for For you items. A second section,
**Attention**, follows them: the Now rows of the Needs attention section, one line each. `enter`
on one opens its diagnostics page (`ovRequest`, the Board's `enter`). On that page one key acts,
`c` ("to master"). It opens a picker under the page's lead, like the Ideas state picker (`s`,
`ideas_actions.go:47-61`): `←/→` choose, `enter` takes it, `esc` cancels.

| Choice | Opens the compose window to master, prefilled | Writes |
|---|---|---|
| resend | `resend <task>: <the alert's text>` | nothing until the person sends it; then the compose path |
| reassign | `reassign <task> to @`, with the cursor after `@` | the same |
| cancel | `cancel <task>: ` | the same |

Why `c`: `R`, `A` and `X` are taken on pages (the recap, About, and Services' restart, foureyes
r1), and lowercase `r` is the reply key, `x` the Memory page's forget, `a` an act on four pages
(`keys.go:395-452`). `c` is bound only on the ntfy setup page (`keys.go:482`), a different page.
The key test checks that `c` on `ovRequest` opens the picker and that every other page's `c`
is unchanged.

This keeps today's rule that dispatch resends and master cancels and reassigns (`board.go:203-209`),
and that busmon only writes a message the person sends (the person, Q4, `1796336001812-0`: no
direct act). The plan task "start" action, `s`, which prefills a compose to master, is the
precedent (`plan.go:423-433`).

### 7.2 Where was I (`R`, "Shift+R")

It is kept as the recap only. `recapKey` gains:
- `pgup` and `pgdn`, which move the selection by the page's visible rows;
- `home` and `g` for the first row, `end` and `G` for the last;
- `q`, which closes it as on every other page.

This is the directive's paging bug. F5, F6, F7 and `/` keep their global meaning on the recap, as
on any page, instead of being swallowed (`tea_signals.go:269-292`).

### 7.3 Task detail, Health

Unchanged. Task detail is `ovTask`/`ovPlanTask`, reached from the drawer's `v`, from a link, from
the recap. Health is F5 and the header pill.

## 8. Cross-cutting rules

1. **Stable selection.** Incoming events never move the selected row: Now §4.7, Activity §6, and
   Plan by key as today. Each of the three tabs has a test that sends a poll, or an event, while a
   middle row is selected and checks its key and its screen line.
2. **Paging.** PgUp, PgDn, Home and End work in every scrolling view. A table-driven test lists
   every panel and every overlay kind (`types.go:51-79`), presses the four keys on a list taller
   than the view, and checks that the selection or the top moves. Adding an overlay kind without
   a row in the table fails it.
3. **Below 130 columns:** §4.3, §5, §6.
4. **No new polling, agent tokens or Redis keys.** Every fact of §4 comes from a read busmon
   already does:

   | Fact | Read today |
   |---|---|
   | board entries, tracked requests, delivery, availability | `b.Board` (`poll.go:111`, `364`), typed by `boardRequests` (`tracking.go:75`) |
   | threads, escalations, report notices | `b.Recent(["cmd"])` every `requestPoll` (`poll.go:124`) |
   | gates | `agentState.gates`, `snap.personGates` (`poll.go:237-322`) |
   | delivery cursor, held | `a.delivered`, `a.held` (`poll.go:535-538`) |
   | asks | the snapshot's asks |
   | merge items and verdicts | `readMergeQueue` (`poll.go:256`) |
   | the verdict ledger | the plan reader's incremental pages (`plan.go:88-175`) |
   | plan rows, ideas, notes | `readPlan`, `readIdeas` (`plan.go:75`, `work_ideas.go:43`) |

   None of these is new, and their cadence is unchanged. No setting is added. The tab and the
   side pane's view are UI state, not settings.

## 9. Migration: every current feature, and where it goes

**Board**

| Today | Now |
|---|---|
| Board tab, one row per task (task, owner, state, changed) | Now, one row per task (§4.1) |
| State colours | Now's state word, same roles |
| Sort: alerts first, then open by update | Needs attention first, by oldest alert; In progress by priority |
| ALERT column (34 cells, 12 below 100) | Now's note column, and the state word (`body lost`, `stale`, `failed`) |
| body lost, owner lost, no acceptance, no reply | Needs attention (§4.2) |
| closed, nothing delivered | Needs attention |
| `waits:` tag, `parallel:` | Waiting; the note column |
| Master down, its line | a Needs attention row keyed `master`, and the header (unchanged) |
| Footer hints resend, cancel, reassign | Triage's Attention section, `c` and its picker (§7.1) |
| `d` done | Now `d`, the Done section |
| `enter`: diagnostics (`ovRequest`) or task page | the drawer, then `v`; Triage's Attention `enter` |
| `y` copy the task line | Now `y` |
| compose chip `[board: task]` | `[task: <id>]` from a Now row (`compose.go:175`'s chip, renamed) |
| "between agents" filter | Now `f between` |
| Board goldens | replaced by Now goldens (§11) |

**Work**

| Today | Now |
|---|---|
| YOU | Needs you |
| TEAM | In progress, every tracked task shown (the agents' activity line stays on Agents) |
| NEXT | Plan side pane, Next |
| IDEAS | Plan side pane, Ideas |
| Between (folded) | Now `f between` |
| Done (folded) | Now `d`, and Plan `d` |
| Kanban (≥130) and its focus levels | removed; its stage line is Now's stage column |
| verbs answer/merge/decide/review/check/read | Now's state words |
| `+` `-` on a request row | Now `+` `-` |
| `y` | Now `y` |
| `youCount`, `strip()`, `forYouLabel` | kept, computed over `nowModel` (§4.1) |
| decide chip click → Work | decide chip click → Now's first Needs you row |
| `display.work_layout` | read by nothing once Work goes; step 2 removes it from `config/keys.go`, the settings page (`settings_page.go:67`, `settings_ui.go:93`, `:274`, `:1127`) and `settings.go:40`; a config file that still sets it then gets the loader's `unknown key` warning (`config/file.go:192-199`), which is the registry's only way to retire a key; an operator-notes fragment says so |

**Requests** (`F2`, `r`)

| Today | Now |
|---|---|
| Owed by you | Needs you |
| You wait on | In progress or Waiting, by the request's state |
| Tracked between agents | In progress or Waiting, always shown |
| Reviews gated, directives between agents, untracked | Other open, hidden unless `f all` or `f between` |
| Notices, one line | `f notices`; Activity's Requests chip |
| Folded (answered, older than 7 days) | out of Now; Activity and History keep them |
| Open asks ("N questions") | Needs you |
| `+ N older` | gone: each thread is a row |
| `enter` on a notice group (`ovNotices`) | `f notices`, then `enter` |
| `o` show folded | Activity's Requests chip |
| `d` close untracked threads, with `y` | Now `x`, with `y` |
| `+` `-` | Now `+` `-` |
| `y` | Now `y` |
| progress line under one accepted request | Now's stage column and the drawer |
| title counts | the section headings' counts; the header's "N between agents" stays |
| `/retro` on the selected row | `/retro` on the selected Now row (`palette_c.go:147-156`) |
| `F2` `r` | Now, filter `all` |

**Other**

| Today | Now |
|---|---|
| Plan tab, Releases column, `V` | Plan, side pane Releases; `V` the side pane overlay below 130 |
| Activity | Activity, plus chips, `t` |
| For you panel, header, strip | unchanged |
| Triage `T` | unchanged, plus Attention (§7.1) |
| Recap `R` | unchanged, plus paging and `q` (§7.2) |
| `1-4`, `1-6` at narrow | `1-3`; `1-5` at narrow |
| tour pages that name Board, Work or Requests (`tour.go`) | rewritten to Now, Plan, Activity |
| help text, footer, row hints (`help.go`, `rowhint.go`) | the same, for the new panels |

The step-2 test walks this table. Each row of the left column that names a key or an act is
pressed in its new place, and the test checks the act ran.

## 10. What this changes in v0.36's busmon tasks

1. **plan-lifecycle-6** (the Plan tab). It is built as specified, with three changes, which
   master sends with the task:
   - its mock-ups' tab bar becomes ` 1 Now  2 Plan  3 Activity `;
   - its 160-column detail pane moves (the person, Q1): the detail stays in the bottom strip at
     every width, 6 lines from 160 columns, and the right is the side pane;
   - its `V` overlay becomes the side pane's.

   If plan-lifecycle-6 lands before this note's step 5, step 5 changes those goldens.
2. **concierge-2.** Its Ctrl+Space overlay is unchanged, and so are its keys: `Alt` for its own,
   and printable keys type. It is affected in two ways:
   - its §4.2 "`Enter` on a source opens its page" opens the same pages; a source that is a board
     task opens `ovTask`, as today;
   - its goldens at 80x24 and 140x40 draw the dashboard under the overlay, so whichever lands
     second regenerates them.
3. **code-intel-4.** The Agents row and the agent's page are unchanged. Only golden churn, as
   for concierge-2.
4. **merge-ready-2 and -3.** The popup row and the merge detail are unchanged, and so are `m`,
   `p` and the typed yes. Now's merge rows reuse the same verdict (`MergeItem.Ready`, `Mergeable`,
   `Reasons`) and the same keys. This note's step 3 (Now's `m` and `p`) waits for merge-ready-3.
   Until then, `m` on a merge row opens `ovMerge`.
5. **work-view-polish** (done). Its Kanban and stage work goes with the Work tab. The stage line
   survives as Now's stage column, and its tests move with it.

**Hot files.** Every step edits `keys.go`, `tea_layout.go` and goldens. Steps 2 to 6 are
therefore sequential, and none runs beside plan-lifecycle-6 or concierge-2: one at a time, with
the later one rebased.

## 11. Build steps and tests

Each step is one PR, in this order.

0. **Recap paging** (§7.2). It is independent and can go now.
   - Test: `TestRecapPaging` drives `pgdn`, `pgup`, `home`, `end`, `G`, `q` on a recap taller than
     the page.
1. **`nowOf`, the model** (§4.1-§4.2). It is pure, with no UI change.
   - `TestNowOneRowPerTask`: a task that is blocked, with an open request and a pending merge
     approval, is one row, in Needs you.
   - `TestNowSectionPrecedence`: one case per section rule of §4.2.
   - `TestNowHidesOnlyUntrackedThreads`: a master→coder tracked request, accepted, is in In
     progress and another, requested, in Waiting, with no filter; an untracked master→coder
     directive is hidden until `f all`; an untracked one with an escalation is shown.
   - `TestNowKeepsWorkCounters`: `youCount`, `strip()`, `forYouLabel` and triage's count equal
     `workOf`'s on every existing work fixture.
   - `TestNowReviewCount`, a table over both branches, the ledger current and no ledger (no
     plan, with a merge item and its `Approvers`). In each branch:
     - an open gate at an old head H1 beside one at the current head H2: `n` counts only the
       H2 gate (reviewer-codex r1, r2);
     - a gate naming no head: `a/?`;
     - a gate naming H2 by its 8-character prefix, and one by its 40 characters: both counted
       (the person, Q6);
     - a gate naming only a 6-character hex word: no head token, so `a/?`;
     - a gate naming both H1 and H2: counted;
     - a gate whose only hex-like words are a bus id and a date (`1796328686481-0`, `20261203`):
       `a/?`, not judged old (foureyes r4);
     - a gate naming H1 where H1 is a known old head (a ledger verdict's `head`, or the merge
       item's `ApprovedHead`): not counted; the same gate in the no-ledger branch with no merge
       item naming H1: `a/?`.

     Then the cases with no count, `review` alone: no plan with only a blocked merge row; the
     ledger mid catch-up with no merge item.
   - `TestNowNoNewReads`: the poll's reader interface gains no method.
   - `TestReviewCountIsDisplayOnly` (the person, Q6): an open gate whose challenge names H2 by its
     8-character prefix is counted in `nowOf`'s `n`; an approve verdict whose `head` holds only that
     prefix is not in `CurrentApprovers(vs, H2)`, so not in `a`; and `TypedMergeApproval` given
     the prefix as its head is refused ("must be a full commit SHA"). A guard test fails if a
     non-test file other than `now_model.go` and the Now panel's drawing reads the counter's
     fields.
2. **The three tabs** (§3, §4.3, §4.5 without `m` and `p`, §4.6, §4.7, §9). Board, Work and
   Requests are removed; their tests move or are deleted as §9 says.
   - Goldens `now-100x30`, `now-160x45`, `plan-100x30`, `plan-160x45`, `activity-100x30` and
     `activity-160x45`, dark and light, in `TestShellGoldens`.
   - `TestThreeTabsKeys`: `1`, `2`, `3`, `←`, `→`, and `1-5` at narrow.
   - `TestNowDrawer`: `enter`, `v`, `esc`, `esc`.
   - `TestNowAnswerRecordsAsForYou` (§4.4).
   - `TestNowStableSelection` (§4.7).
   - `TestNowBelow130`.
   - `TestMigrationTable` (§9).
   - `TestEveryViewPages` (§8.2).
   - `TestOverlayReturns` (§7).
3. **Now's `m` and `p`**, after merge-ready-3.
   - `TestNowMergeKeys`: `m` writes only through the typed dialog, and `p` routes as merge-ready
     §Q2.
4. **Triage Attention** (§7.1).
   - `TestTriageAttention`: `T` lists the Needs attention rows. `c` on the diagnostics page opens
     the picker; each choice opens the compose window prefilled and writes nothing before the
     send; `R`, `A` and `X` keep their global meaning there.
5. **The Plan side pane** (§5), after plan-lifecycle-6.
   - `TestPlanSidePane`: `tab`, `[` and `]` switch the views, the pane shows from 130 columns, and
     `V` opens the overlay below 130.
   - `TestPlanSidePaneNextIsWorkNext`.
   - `TestPlanPromote`: `p` on an Ideas row writes `decided` through `SetIdeaState`; on a Next
     or task row it writes nothing and flashes.
   - plan-lifecycle-6's goldens are regenerated.
6. **Activity** (§6).
   - `TestActivityQuickFilters`: each chip on a fixture with one event of each kind.
   - `TestActivityJumpToTask`: `t` on a verdict line selects the task's Now row with its drawer
     open.
   - `TestActivitySelectionPausesLive`.
   - `TestActivitySlash`: `/` on Activity opens the palette, as on the other tabs.

The directive's acceptance maps to these steps:
- the goldens at 100 and 160 columns are step 2, then steps 5 and 6;
- the keys `1-3`, `enter`, `!`, `T`, `R` and `PgDn` are step 2's `TestThreeTabsKeys`,
  `TestNowDrawer` and `TestEveryViewPages`, with `T` in step 4 and `R` in step 0;
- answering from Now as from For you is `TestNowAnswerRecordsAsForYou`.

## 12. The person's answers (r4)

Each is a typed reply from `bernard` (`human=yes`, `typed=yes`) to master's ask, relayed as task
`busmon-three-tabs-answers` (cmd `1796336184993-0`). Every one took the proposal.

| Q | The answer | Entry | Where |
|---|---|---|---|
| Q1 | the side pane takes the right from 130 columns; the detail stays in the bottom strip, 6 lines from 160 | `1796335932858-0` | §5, §10 |
| Q2 | `/` stays the palette on every tab; Activity's search is `f` | `1796335948520-0` | §6 |
| Q3 | `p` on a Plan Ideas row sets the idea to decided | `1796335980366-0` | §5 |
| Q4 | `c` on the diagnostics page opens a prefilled compose to master; nothing sent until the person sends it | `1796336001812-0` | §7.1 |
| Q5 | narrow: `1-3` the tabs, `4` For you, `5` Agents | `1796336074737-0` | §3 |
| Q6 | the review counter accepts head prefixes of 7 to 40 hex characters, **for display only**; the approval's binding at merge stays on the full SHA | `1796336130489-0` | §4.3 |

Q6 in the person's words: "review a/n counter: accept 7-40 hex prefixes for display only;
approval binding at merge stays on the full SHA." They give the reason: a 7 or 8 character prefix
finds a commit in a repository of this size and is what git shows by default, and a counter that
reads `?` most of the time is useless; the full SHA at merge is the retro rule "an approval is
bound to the exact object".
