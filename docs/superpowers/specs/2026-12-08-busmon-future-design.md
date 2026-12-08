# busmon, the next Now: one alert, a Flow line, master's line, files, the chat, a typed promotion, the drain (busmon-future)

- Status: design note r5, not built. Subject `busmon-future-spec`. Gate: foureyes, reviewer-codex,
  security.
  - r5, reviewer-codex r4 (reject at dd220822): `team-stall` and `clear-stall` join the alert
    line's candidates (§3), since §4.3 sends them there; `x` refuses a worktree a live process
    works in or written in the last 30 minutes, and asks for its name typed (§7.5).
  - r4, security r2 (approve, N1-N3 to carry) and foureyes r2 (reject at 9ef6c014, F3-F5 already
    answered by r3): attributes from `info/attributes`, `core.attributesFile` and the system file
    closed, the driver race closed by a re-read, and `--attr-source` no longer said to suffice
    alone (§7.3); the editor gets an absolute path, re-checked just before it starts, the target
    named (§7.6); the Code page's own key table, `tab` included (§7.7).
  - r3, foureyes r1 (reject, F1-F4 and five smaller points, read at 1f2edfe3): the promotion's row,
    dialog, sha and check lines all from master-only `{p}:promote:open`, `approved` requires the
    argument, the open record's and the proof's sha to be one (§6.2, §6.3); the holder line from
    the health record's `Detail` and `Since`, no invented fields (§3); busmon on another machine:
    the checkout on this machine or nothing, the drain only beside the holder (§7.1, §9); the
    chat's reply type, `answerCmd`'s signature, the ask page for typed-proof asks, the build
    stage's states, detached review copies never orphans, Health's `a` help (§4.3, §5, §7.5,
    §8.3, §8.4). F2 was already answered by r2's `safeGit`.
  - r3, master's addition (the person, typed `1796752078727-0`): diffs drawn like Claude Code,
    syntax colour by chroma, its checks, and `accept chroma` as question Q6 (§7.7, §12).
  - r2, security r1 (reject, S1-S5): every git call of §7 is one hardened invocation that runs no
    filter driver, hook, fsmonitor or external diff, committed changes are read tree to tree, and a
    test proves no driver runs (§7.3, probe on git 2.56.1); the promotion dialog is drawn only from
    `{p}:promote:open`, its sha from there, the check lines labelled as master's (§6.1-§6.2); refs
    from git's own list, `--end-of-options`, the disk walk follows no link (§7.2, §7.4); a chat line
    busmon did not send itself is marked unverified (§8.2); Q4's automatic drain only on
    authoritative skip sources (§9).
  - r2, master's addition (the person, typed `1796751677702-0`, relayed as cmd
    `1796751703752-0`): the Code view (§7.6), read-only, `$EDITOR` for edits, a built-in editor as
    a question (§12 Q5).
- Date: 2026-12-08. Author: architect. Base: origin/dev `c0497398`.
- Sources, every one the person's own typed words, relayed by master as task `busmon-future-spec`
  (cmd `1796738456767-0`, ref `1796556782160-0`):
  - the Now and Compose-as-chat directive, entry `1796555620546-0`, and its three rounds of
    corrections on the mock-up (claude.ai artifact `3WMSgtcRR4AoVbvH4WCazm`, live version
    `1796556798-64c5`, the one master calls "version 6, final");
  - the worktree overlay directive, entry `1796543708190-0`;
  - the holder drain UX directive, entry `1796543537908-0`;
  - the concierge decision, entry `1796749200878-0` ("oui c est bien cela. Un chat hybrid avec
    master."), relayed as cmd `1796749231349-0`.
- Builds on, and changes where named: busmon-three-tabs
  (`2026-12-03-busmon-three-tabs-design.md`, r4, built), merge-ready
  (`2026-11-29-merge-ready-design.md`), quiet-update-drain (`2026-11-30-quiet-update-drain-design.md`),
  dev branch flow §5 (`2026-11-16-dev-branch-flow-design.md`), concierge
  (`2026-11-27-concierge-design.md`).
- r1 also carries the person's priority change (typed `1796751268632-0`, relayed as cmd
  `1796751280388-0`): this spec goes first; **the validated mock-up (version 6) is the target for
  Now**, which the person dislikes as built; Plan and Activity get a short section each with open
  questions (§11), to be settled with the screenshots and remarks master is collecting.
- Questions for the person: §12, six, French-ready, and §11's open points. Nothing here is built before they are answered
  (memory: spec questions before code).

## 1. Goal

The person operates the team from busmon's Now tab. The mock-up's rule, in their words: "une ligne,
une action", "Needs you d'abord", "une seule alerte en haut". This note makes the Now tab say, top
to bottom:

```
⚠ holder v0.35: 4 agents on the old build, 6 h · / drain to new build      ← one alert line (§3)
1 Now   2 Plan   3 Activity
master ● "Il reste 1 PR à merger…"   2 questions   → c chat               ← master's line (§4)

Flow   build 3 ▸ review 9 ▸ merge-ready 2 ▸ blocked 1    reviews: codex 6 ⚠ 3h · security 3   (§5)

▼ Needs you 8          one row per task, the person's acts: m, answers, typed yes, promotion
▼ Needs attention 2    agents stuck
▼ In progress 5
▶ Waiting 5            folded, grouped by cause
```

and adds four things reached from it: the files overlay (§7), the chat (§8), the typed promotion
(§6) and the drain from busmon (§9). The For you panel goes (§4.3). Master becomes the
cross-project counterpart the concierge was meant to be (§10).

## 2. What exists today (base `c0497398`)

| Fact | Where |
|---|---|
| Now is one pure model, `nowOf(nowInput) nowModel`, rebuilt each refresh | `cmd/busmon/tea_model.go:597`; builders in order `now_model.go:156-165` |
| Sections, in precedence: Needs you, Needs attention, In progress, Waiting, Other open, Done; Waiting and Other open folded | `now_model.go:37-48`, `now_view.go:28` |
| **One row per task id already:** every record of a task joins row `task:<id>`, and the row's section is the most urgent of its records | `now_model.go:175-183`, `:543-545` |
| A merge item is a Needs you record, so a merge-ready task is in Needs you and not in In progress | `now_model.go:353` |
| Two exceptions: a merge item whose subjects name two tasks adds a record to both rows; an escalation joins every row its agent owns | `now_model.go:334-355`, `:491-496` |
| Each row has a `Phrase` (plain words, ids and SHAs scrubbed) and `Actions` (the keys shown on it) | `now_model.go:113-117`, `:590-591`, `nowScrub :781`, `actions :737-753` |
| `actions` writes `m merge` on a merge row, **but `m` is not bound on Now**: it is Activity's read toggle and the merge page's yes | `now_model.go:743-744`; `keys.go:290`, `:434` |
| Now's health line: every `System` row (master down, an unjoined escalation) on one red line | `now_view.go:272-285`, `:329-331` |
| The shell banner row: a paused or switched-to stopped project | `pausebanner.go:26`, `tea_view.go:40-45` |
| No Flow line, no per-reviewer queue, no holder banner in busmon | searched `bottleneck`, `Flow`, `holder` under `cmd/busmon` (survey); holders are only on the Services page, `services_holders.go:88` |
| The holder's old-build state is a health check, `holder-draining`, already read by busmon's poll | `health/health.go:131`; `poll.go:309` |
| For you is a shell panel beside Agents (wide, medium) or view `4` (narrow), fed by `forYou(s, feed)` | `tea_layout.go:181`, `:222`, `:252`; `tea_foryou.go:38`; `tea_view.go:235-277` |
| For you's ranks: ask, health (team-stall, clear-stall only), wait, gate, report `--needs`, merge, unread | `attention/attention.go:20-28`, `:254-269` |
| Now takes from For you only its `gate` and `wait` items; asks and merges come from their own builders | `now_model.go:380-403` |
| For you's medium tier shows 4 rows then `+N more`; Now itself never truncates (it scrolls) | `tea_layout.go:117`, `tea_view.go:246-258` |
| The Compose window: `I`, `^O`, `w` (no open ask), `r`/`i` on a page; recipient field; `Ctrl+S` sends; **it closes after a send**; **no history** | `tea_update.go:266-275`, `:516-526`; `tea_compose.go:1025-1082`, `:775-785`, `drawCompose :1157` |
| Every message the person sends is `TypedCmd`/`TypedCmdIntent` into `{p}:cmd`, ref always empty | `send.go:49-124`; `bus/stream.go:1317`; `bus/intent.go:84-108` |
| Agent → person: `reply --ref` into `{p}:cmd`; `report --to` into `{p}:report`, plus a `ReportNotice` into `{p}:cmd` with ref the report id | `cmd/agentbus/main.go:561-571`; `cmd/agentbus/reports.go:193-203`; `bus/stream.go:474-567` |
| `{p}:cmd` and `{p}:report` are capped at about 1000 entries (≈ 20 h here) | `bus/stream.go:23`, `:397-404`; memory `cmd-stream-rolls-in-a-day` |
| The archive keeps older entries; the History page reads it, then the live stream | `internal/busarchive/busarchive.go:86`; `history_page.go:212-240` |
| busmon's "for the person" classifier | `unread.go:43-55`, `:176-186` |
| Asks: the panel draws numbered options; `answer(n)` → `answerCmd` → `Bus.Answer` | `askpanel.go:115-186`; `tea_reader.go:827-898`; `bus/asks.go:489` |
| Typed proofs only busmon writes: `mergeyes:*`, `drainyes:*`, `installyes:*`, `retroyes:*` | `bus/acl.go:51` |
| busmon refuses a person's act when an agent runs it: `agentcaller.Refuse` (env, a registered agent among its ancestors, an unreadable ancestry) | `merge_keys.go:61-69` |
| The merge yes: dialog where the person types `yes` → `TypedMergeApproval` (proof key + reply to master, `typed=yes`) → master's `agentbus merge approved` | `merge_keys.go:74-95`, `:157-182`; `bus/mergeapproval.go:110-145`; `cmd/agentbus/mergecmd.go:19` |
| **No promotion code:** master promotes by hand on an ask's yes; `agentbus promote` is dev-branch-flow step 4, not built | `skills/agent-bus-master/SKILL.md:1005-1034`; dev-branch-flow §5.1-§5.4 |
| `agentbus holder drain`: report table, `--json`, `--ignore-background`, `--ask`, `--approved`; refused when `AGENT_BUS_AGENT` or `AGENTBUS_TERM_ID` is set | `cmd/agentbus/holderdrain.go:88-133`; `holderdrain/drain.go:336-519` |
| **The drain CLI part of the holder drain directive is merged**: table grouped by reason, one row per agent (docs no longer twice), named unknown background, the broker named, `--json` | PR #1054, squash `7f08f2d5`; `holderdrain/drain.go:358-382`; `agentstate/background.go:179-198`, `:272-286` |
| After an update the drain waits on the person's typed yes to updater's ask | quiet-update-drain §4-§5; `update/drain.go:166-248`; `bus/drainask.go:185-269` |
| busmon never runs a drain | no `holder drain` or `holderdrain.` under `cmd/busmon` (survey) |
| No task records a worktree path: the board has `Branch`, requests `Branch`/`WorkBranch`, all agent-writable | `bus/board.go:26-31`; `bus/requests.go:34-38`; `bus/acl.go:38-68` |
| Worktree listing exists: `mergequeue.Worktrees`, `codeintel.ParseWorktrees` | `mergequeue/worktree.go:13-35`; `codeintel/worktree.go:14-134` |
| The disk check measures `<repo>/.worktrees` only; this project's worktrees are siblings (`/data/projects/agent-bus-monitor-*`), so it misses them | `internal/dispatchsvc/diskcheck.go:96-99`; `git worktree list` on this host |
| No orphan-worktree detector | survey; "orphan" names requests only, `bus/orphans.go:11` |
| Safe rendering of agent text: `Preview` (one line), `DetailText` (keeps newlines), both strip C0, C1, DEL and bidi controls | `cells.go:32-54`; `markdown.go:89` |
| The concierge role is built and dormant: host project `concierge`, ACL reads `%R~*`, writes `concierge:*`; its busmon window (step 2) was never built | `bus/concierge.go:9-25`; `bus/acl.go:94-135`; `roles.toml:339-365` |
| Master already reads every project: ACL `%R~*`; `agentbus projects`, `agentbus summary --all` | `bus/acl.go:79-83`; `cmd/agentbus/projects.go:49`; `summary.go:674-720` |

## 3. The one alert line

The person: "une seule alerte en haut". Today there are two places (the shell banner row and
Now's health line); this note keeps **one row**, the shell banner row, and gives it a precedence.

1. **One line, the most urgent alert, plus a count.** Candidates, in this order:
   1. the pause or stopped-project banner (today's, unchanged text);
   2. master down (today's `master:down` System row);
   3. `holder-draining` at warn or fail: `⚠ <the record's Detail, first line> · <age> · / drain
      to new build`. `health.Record` has no build or count field (`health/health.go:188-195`: ID,
      Status, Detail, ObservedAt, Since, Fingerprint, Reason); the check writes them only in
      `Detail` (`health/holder.go:270-293`: `build <b>: <n> terminal(s), draining for <age>`),
      which the dispatcher writes, not an agent. So the line shows `Detail` through `Preview`
      (`cells.go:40`), cut to the width, and the age from `Since`; nothing is parsed from the
      prose. The count is terminals, as the check says, not agents;
   4. `team-stall` and `clear-stall` at warn, the two health items For you shows today
      (`attention/attention.go:254-268`, `stallItems`: `Reason` `waiting-person` and
      `pane-focused`, status warn): `⚠ stall · <Detail through Preview> · <age>` and
      `⚠ clear · …`, the words `stallItems` already gives them (reviewer-codex r4). §4.3 moves
      them here, so they must be candidates: without this they would show nowhere but Health;
   5. an escalation joined to no row (today's other System row).

   When more than one holds: `… · +2 alerts (F5)`. F5 is Health, which lists all.
2. **The holder drain is only here.** It is not a Needs attention row (the person's correction,
   round 1). No Now builder reads health today (`now_model.go:156-165`), and none will: the line
   is drawn from the poll's health map (`poll.go:309`) and Now's System rows.
3. **No key on the banner.** The mock-up wrote `d drain`, but `d` on Now shows the Done section
   (`keys.go:310`). The banner says where the act is (`/ drain`, §9) instead of binding a key a
   row already uses.
4. Now's own red health line (`now_view.go:329-331`) goes; its rows move to the banner. The test
   of §13 step 1 checks that each System row still shows (in the banner, or counted in it).

## 4. Master's line, and For you's removal

### 4.1 The line

One row under the tab strip, on every tab:

```
master ● "<the first line of master's last message to the person>"   2 questions   → c chat
```

- **Last message**: the newest entry from master that `unread.go`'s classifier marks for the person
  (`personEntry`, `reportToPerson`, `unread.go:43-55`, `:176-186`): a reply to the person, a report
  `--to` the person, an ask. The text is master's: one line, `Preview` (`cells.go:40`), cut to the
  width.
- **The dot** `●` while that entry is unread, by busmon's existing read state (the one `u` and `N`
  move). It clears when the person opens the chat on master (§8), which marks the thread read.
- **Questions**: the count of open asks to the person (any sender). `!` keeps opening the oldest.
- **`c`** opens the chat on `@master` (§8).
- Master down: the line says `master down` (the alert line says why).

### 4.2 Needs you, its rows

Needs you is today's section (`now_model.go:38`), first under the Flow line. The person's
additions, each a record on its task's row (so one row per task, §4.4):

| Row | Phrase (plain words, as `phrase` writes them) | Act on the row |
|---|---|---|
| a merge-ready PR | `<title>: ready to merge, <n> approvals` | `m` opens merge-ready's typed-yes dialog (**new binding on Now**, §12.4) |
| an ask | `asks you: "<question>"` | `!`/`enter` answers (today) |
| a plan draft that waits for the person's typed yes | `plan <version> draft waits your typed yes` | `enter` opens the Plan tab on the draft (`D`'s view, `keys.go:316`) |
| a promotion | `release: dev <sha8> checked, promotion to main` | `enter` opens the typed confirmation (§6) |
| a gate or a wait that holds the person | today's (`addForYou`) | today's |
| a report sent `--needs` | `<sender> needs you: <first line>` | `enter` opens the report (moved from For you's `RankReport`, §4.3) |

Each PR is **its own line in words**, never a list of numbers (round 2). The sha in the promotion
row is the one exception to `nowScrub`: the person reads it to type the confirmation (§6), and
dev-branch-flow §5.1 binds a promotion to its sha.

### 4.3 For you goes

The panel is removed at every tier. Nothing it showed is lost:

| For you item | Where it goes |
|---|---|
| ask (`RankAsk`) | Needs you (today: `addAsks`) and master's line's count |
| health: team-stall, clear-stall (`RankHealth`) | the alert line (§3, after `holder-draining`) |
| wait, stuck screen, client prompt (`RankWait`) | Needs you (today: `addForYou`) |
| gate (`RankGate`) | Needs you (today: `addForYou`) |
| report `--needs` (`RankReport`) | Needs you (new record, §4.2) |
| merge (`RankMerge`) | Needs you (today: `addMerges`) |
| unread (`RankUnread`) | the panel already dropped it (`tea_foryou.go:439`); master's dot and Activity's `u` |

- Health's `a` help (`keys.go:445`) says `y` copies "a For-you check's command": it is rewritten
  to name the alert line.
- `forYou(...)` the function stays: `projects_counts.go:42`, triage (`T`) and `strip()` read it.
  Only the panel and its layout slot go (`tea_layout.go:181`, `:222`, `:252`; `tea_view.go:235-277`).
- **Layout.** Wide and medium: Agents keeps its height and takes the full width; the lower tab gets
  For you's rows minus the master line. Narrow: view `4` was For you (three-tabs Q5); it becomes
  Agents and `5` is dropped. This changes the person's Q5 answer only by the removal they asked for.
- The medium tier's `+N more` goes with the panel. **Now never says "… N more"** on any terminal:
  it already scrolls; folded sections show their count in the heading.

### 4.4 One row per task, ordered by urgency (rule to carry)

Already true for a task (§2). This note writes it down as the rule, with its test, and settles the
two exceptions:
- **A merge item naming two tasks** stays a record on each task's row: each task id is still one
  row. The two rows show the same PR; the `m` on either opens the same dialog.
- **An escalation for an agent** stays joined to each row it owns.
- A **plan draft** and a **promotion** have no task id: rows `plan-draft:<version>` and
  `promote:<sha>`, in Needs you.

Test (§13 step 1): a fixture with a task that has a blocked request, an open gate and a merge-ready
item shows it once, in Needs you; the same fixture without the merge item shows it once, in Needs
attention. No row key appears twice in `nowModel.Rows`.

## 5. The Flow line

```
Flow   build 3 ▸ review 9 ▸ merge-ready 2 ▸ blocked 1    reviews: codex 6 ⚠ 3h · security 3 · foureyes 0
```

All counts come from the rows `nowOf` already built (no read):

| Stage | Counts the open rows whose … |
|---|---|
| build | tracked request is `accepted` (request states: `requested`, `accepted`, `review`, `blocked`, `done`, `bus/requests.go:364-367`, `:461`, `:495`), or the board entry's state is `working` |
| review | state is `review` (an open gate between agents, three-tabs §4.3) |
| merge-ready | merge record is `Mergeable` (`bus/mergequeue.go:56-58`) |
| blocked | Needs attention rows |

**Reviews per reviewer**: for each reviewer role (each agent named by an open gate between agents,
from `agentState.gates`, `poll.go:237-322`), the open gates on it and the oldest one's age. A
reviewer is marked `⚠ <age>` when it has more than 3 open gates, or its oldest is older than 1 h:
the two thresholds the mock-up showed the person ("file de plus de 3, attente de plus d'une heure").
They are constants, not settings: no new key in `config/keys.go`. The reviewers with the warn come
first, then by count. A reviewer with no gate is shown at `0` only if it is in the team's roles
(`roles.toml`) as a reviewer; others are not listed. Below 100 columns the reviews part drops first,
then the stage words shorten to their first letter.

This is the bottleneck the person asked to see **inside** the Flow line: no second alert row.

## 6. The promotion: never one key

### 6.1 What the person sees

The Needs you row (§4.2), then on `enter`:

```
Promote dev 4aa07cdd to main ?                                    esc cancel
check green: 62 packages, release gate, update from v0.35
fast-forward of 122 commits; the tag and the release stay yours

Type yes to confirm:  yes_
```

The question reads **"Promote dev <sha8> to main ?"** (round 3). busmon draws this dialog
**only** for the ask whose id `{p}:promote:open` holds (master-only, §6.2); the sha shown and bound
is the one `{p}:promote:open` holds, never parsed from the ask's qid or text. The check's lines come
from master's ask context and are drawn under a `master says:` label: a claim, not busmon's
measure. An ask with qid `promote:…` that `{p}:promote:open` does not name is an ordinary ask whose
digits are refused, with the line `not master's open promotion`. Only the exact word `yes`, typed,
then `enter`, approves; anything else, or `esc`, closes with nothing written. No digit, no single
key approves: the row has no `m`, the ask panel refuses its digits (§6.3).

### 6.2 Where it comes from

Today master proposes with a plain `agentbus ask` (master skill, `SKILL.md:1019-1022`). This note
gives the ask a recognisable form so busmon can draw §6.1, and gives the yes a proof:

1. **The proposal**: master runs `agentbus promote propose <sha> --check <file>` (new verb,
   master's). It writes **`{p}:promote:open`**, a hash: the ask id, the full sha, the commit count
   `origin/main..<sha>`, and the check's lines (from the file, at most 12 lines of 200 runes). The
   key is added to `aclMasterOnly` (`bus/acl.go:38`), so every other ACL user's write is refused.
   It then opens an ask with qid `promote:<sha>`, to keep the person's other surfaces (the ask's
   page, `!`) pointing at it.
   **`{p}:asks` is agent-writable** (`ACLAgent`, `bus/acl.go:89`, withholds only the master-,
   dispatcher-, person- and reviewer-only kinds; foureyes r1 F1): an agent can rewrite master's
   ask in place, id kept, sha and context changed. So **nothing the person sees or binds comes
   from the ask**: the Needs you row, the dialog's sha, its count and its check lines are read
   from `{p}:promote:open`; the ask is used only to know it is still open, and only when its id
   equals the open record's.
2. **The yes**: busmon's dialog calls `bus.TypedPromotionApproval(person, askID, sha)` with the
   open record's ask id and sha, built like `TypedMergeApproval` (`bus/mergeapproval.go:110-145`):
   the `MergeACLEnforced` check, then one script that re-reads `{p}:promote:open`, refuses unless
   its ask id and sha equal the arguments, and writes the proof key
   `{p}:promoteyes:<askID>:<nonce>` holding that sha (added to `aclPersonOnly`, `bus/acl.go:51`);
   then a reply to master `typed=yes`, `human=yes`, `qid promote:<sha>`, `said yes`, and an audit
   line.
3. **The act**: master runs `agentbus promote approved <sha> <ref>`: exit 0 only if **the
   argument's sha, the open record's sha and the proof's sha are the same full sha** and the
   proof's ask id is the open record's. Then master pushes `<sha>`
   and nothing newer (dev-branch-flow §5.3, unchanged). `promote approved` deletes
   `{p}:promote:open` after it succeeds, so one yes promotes once. The master skill's step 3-4 change to these
   two verbs.

This is not dev-branch-flow's full `agentbus promote` (step 4: the check run by the command and the
`{p}:promotions` ledger). It is the part the person's directive needs; the rest stays that spec's.

### 6.3 Authority table (the grant: "a promotion may be pushed")

| Who could match | Input that names or proves the caller | Who can write that input | Holds under ACL users? | Holds in a sandbox? |
|---|---|---|---|---|
| the person, in busmon | the dialog's typed `yes`; busmon's ACL user writing `promoteyes:*` | busmon's user and admin only (`aclPersonOnly`) | yes: the key is refused to agent, master, services, concierge, reviewer users | yes: a sandboxed agent has its own ACL user |
| an agent running busmon | `agentcaller.Refuse` (env, ancestors) refuses before the dialog opens, as for merge (`merge_keys.go:61-69`) | — | — | — |
| an agent forging an ask with qid `promote:<sha>` | its ask exists, but `{p}:promote:open` is master-only, so busmon draws no promotion from it and `promote approved` refuses an ask id master did not open | master's user | yes | yes |
| an agent rewriting master's ask in place (same id, another sha or other check lines; `{p}:asks` is agent-writable, `bus/acl.go:89`) | busmon reads row, dialog, sha and lines from `{p}:promote:open`, not the ask; the proof script and `approved` compare against the open record's sha | master's user | yes | yes |
| master | `promote propose` and `promote approved` | master's user (`{p}:promote:open`) | yes | n/a (master is not sandboxed) |
| the ask panel's digit `1` on a `promote:` ask | refused: the panel opens §6.1 instead (`askKey`, `tea_reader.go:1288-1340`) | — | — | — |

`bus.TypedApproval` (`bus/typedapproval.go:22`) is **not** used: its proof is a reply entry an agent's
ACL user can forge (memory: typed yes is not a proof).

## 7. The files overlay

### 7.1 Opening it: `F`

The person asked for `f`. `f` is the filter on every panel and on four pages (`keys.go:287`, `:442`),
and the person chose `f` for Activity's search (three-tabs Q2). So this note proposes **`F`** on a
Now task row, on the task detail page (`ovTask`, `ovPlanTask`, `ovRequest`) and in the drawer.
`F` is unbound in every scope today (`keys.go`). Question 1 (§12) confirms it.

### 7.2 What it shows

```
Files · timon-deny-tools                              esc back
worktree  /data/projects/agent-bus-monitor-timon-deny-tools
branch    coder2/timon-deny-tools    +4 ahead -0 behind dev
disk      412M

 M  launch.go                 +38 -2
 M  launch_test.go            +97 -0
 A  docs/operator-notes.d/timon-deny-tools.md   +6

enter open the diff, read-only
```

- **Which repository.** busmon can run on another machine (the README's SSH tunnel). The overlay
  uses the project's checkout **on this machine**, `projectCheckout` (`compose_at_popup.go:56`,
  the one `localNotesOf` reads, `work_ideas.go:23-27`), "nil when none". With none, `F` shows
  `no checkout of <project> on this machine: the files view reads the host's worktrees` and runs
  nothing; the Health line of §7.5 says the same and offers no `x`.
- **The worktree** is found from git, never from an agent's text: `git worktree list --porcelain`
  in that checkout (`codeintel.ParseWorktrees`, `codeintel/worktree.go:59`), matched by
  the row's branch (the board's `Branch`, agent-writable). The branch only **selects** which of
  git's worktrees is shown; a branch that names no worktree shows `no worktree for this branch`.
  A path that git lists is shown as git gives it.
- **Ahead/behind** against the project's delivery base (`dev` here):
  `git rev-list --left-right --count --end-of-options <base>...<ref>`, from the local
  remote-tracking base (no fetch). `<ref>` is the `branch refs/heads/<b>` line of git's own
  porcelain list for that worktree, never the board's `Branch` text (which only selects the row).
- **Changed files**, in two parts (§7.3 for how git is called):
  - committed: tree to tree, `git diff --numstat -z <merge-base> <commit>` where `<commit>` is the
    worktree's `HEAD` sha from git's porcelain list: no working-tree read;
  - uncommitted: `git status --porcelain=v1 -z` and `git diff --numstat -z` in the worktree, under
    the hardening of §7.3.
- **Disk**: a walk of that worktree with `lstat`, following no symbolic link (an agent's link to
  `/` would walk the host), bounded (§7.4).
- **`enter`** on a file opens its diff in a read-only page (`git diff <base>...` for that path,
  then the uncommitted part), scrolled with PgUp/PgDn. busmon never runs `$PAGER`, never an editor,
  never writes a file.

### 7.3 Untrusted text

Branch names, file names and diff lines are agent-written. Every one is drawn through `Preview` (a
name, a path: one line) or `DetailText` (a diff: newlines kept), which strip C0, C1, DEL and the
bidi controls (`cells.go:32-54`). `-z` output is split on NUL, so a file name with a newline is one
name. A diff line is cut at the page width, never interpreted. **git runs no program of the worktree's choosing.** A worktree is agent-controlled, and so are its
`.gitattributes`, its `config.worktree` and the main repository's `.git/config` (an unsandboxed agent
writes them). A filter driver named by an attribute runs inside busmon, with busmon's ACL user, the
one that writes the person-only keys (§6.3): an agent's way around them (security r1, S1). So
**every** git call of §7 (the overlay, the Health line, the dirty check of §7.5, the Code view of
§7.6, the main repository's included) goes through one function, `safeGit`, which:
- runs `exec` with an argument vector (no shell), a 5 s deadline, `--end-of-options` or `--`
  before every ref and path;
- passes, before the subcommand: `--no-optional-locks` (no index write in an agent's tree),
  `-c core.fsmonitor=false`, `-c core.hooksPath=/dev/null`, `-c diff.external=`,
  `-c core.pager=cat`, `-c core.attributesFile=/dev/null`, `--attr-source=<the empty tree's id>`
  (git ≥ 2.40), with `GIT_ATTR_NOSYSTEM=1` in its environment. `--attr-source` replaces only the
  tree's `.gitattributes`: `$GIT_DIR/info/attributes` (the common dir, agent-writable) still
  applies (foureyes r2's probe: a filter named only there RAN with `--attr-source` alone). So
  **the per-driver overrides below are what stop a driver; `--attr-source` is not enough alone,
  and neither may be dropped as redundant**. busmon also refuses the read, with
  `info/attributes names a filter: not read`, when the common dir's `info/attributes` has a
  `filter=` attribute;
- and, for each driver name in `git config --get-regexp '^filter\.'` (read under the same flags;
  it lists drivers from `include.path` files too, foureyes r2's probe),
  `-c filter.<x>.clean= -c filter.<x>.smudge= -c filter.<x>.process= -c filter.<x>.required=false`;
- **the race**: an agent can add a driver between that read and the call. After every call
  `safeGit` reads the driver list again; if it changed, the call's output is discarded and the
  view says `the repository's config changed while reading: not shown` (one retry). A driver added
  and run within the call's window is the residual: its program would run as busmon. The
  `info/attributes` refusal above and the re-read leave it only to a driver named by an attribute
  git reads that the snapshot missed, which the step-5 test pins down;
- passes `--no-ext-diff --no-textconv` to `diff` and `--ignore-submodules=all` to `status` (a
  submodule has its own config).

busmon refuses the overlay, with `git too old for a safe read (needs 2.40)`, when `--attr-source`
is not supported. The probe behind this, on a throwaway repository with git 2.56.1: a
`.gitattributes` naming `filter=evil` whose `clean` touches a marker; a plain `git diff --numstat`
created the marker; the same call with the `-c filter.evil.*=` overrides, and separately with
`--attr-source=<empty tree>`, did not. `--no-optional-locks` is a global option (before the
subcommand); `git status --no-optional-locks` is refused by git.

### 7.4 Cost: no new polling

Nothing runs until `F` is pressed; the overlay reads once per opening (`R` stays the recap). Each git call
has a 5 s deadline; the disk walk stops at 200 000 entries and says `≥ <size>`. These run in a
`tea.Cmd`, never on the UI goroutine.

### 7.5 Health: worktrees and orphans, `x` removes one

The Health overlay (F5) gains one busmon-side line, like `Broker ACL` (`aclsync_view.go:27`,
`health_view.go:200-212`), computed when Health opens:

```
Worktrees  9.4G in 14 · 3 orphan (no live task) → enter lists them
```

- **Orphan**: a worktree git lists, other than the main one, **on a branch** (`branch
  refs/heads/<b>` in the porcelain list), whose branch no open board task, open request
  (`Branch`/`WorkBranch`) or merge item names. A **detached** worktree (a reviewer's review copy:
  `detached` in the porcelain list) is never an orphan: it is clean and pushed, so `x` would
  remove it mid-review (foureyes r1). The Health line lists detached ones apart, `review copies:
  <n>, <size>`, with no `x`.
- `enter` lists them; `x` on one opens a confirm (`y`), then runs `git worktree remove <path>`
  **without `--force`**. It is refused, with the reason on the line, when:
  - the worktree is dirty (`safeGit status --porcelain -z` not empty, §7.3) or locked;
  - its branch has commits on no remote (`bus.Losable`'s rule, `bus/losable.go:28-33`): removing
    it would lose work that nothing else holds (lesson: worktrees in /tmp);
  - the path is the main worktree, or not in git's list;
  - **a live process works in it** (reviewer-codex r4: a coder's unsaved work is in its client's
    memory, and its worktree is clean and pushed): any process of the person's user whose current
    directory is the worktree or under it (Linux: `/proc/<pid>/cwd`, read with `os.Readlink`;
    macOS: `lsof -a -d cwd -u <uid> -Fn`), the agents' own terminals (`holder.Host.List`'s `PID`,
    `termhost/host.go:31-41`) and their shells included. The kernel says this, not the board:
    clearing a board `Branch` changes nothing. busmon names the process (`pid`, its command's
    first word through `Preview`) on the refusal line;
  - any file under it was written in the last 30 minutes (the newest `mtime` of the §7.4 `lstat`
    walk): an agent working from another directory (`git -C`, absolute paths) still shows here;
  - and the confirm is not a `y`: the person types the worktree's directory name (the last path
    element), the line saying `<n> running agent(s) on this project` when any is live. A
    wrong name cancels.
  - `agentcaller.Refuse` refuses (an agent runs this busmon), or the project is read-only.
- The branch itself is never deleted. The audit gets one line per removal.

Authority table (the grant: "busmon may remove a worktree"):

| Who | Input that proves it | Who can write it | Holds |
|---|---|---|---|
| the person at busmon | the `x`, then `y` | whoever types in busmon's terminal: the person; the dispatcher types only into agent panes (CLAUDE.md, the one pane writer) | yes |
| an agent running busmon | refused by `agentcaller.Refuse` | — | yes |
| an agent making a live worktree look orphan (clearing its board `Branch`) | the orphan test is only a filter; the dirty, unpushed, live-process and recent-write refusals do not read the board | — | yes for work on disk and in a process working in it; **residual**: an agent working in that tree only through another directory and idle for 30 minutes, whose unsaved work is in its memory; the typed name is the person's last check |
| an agent hiding its process from the cwd test | the kernel's `/proc/<pid>/cwd` (or `lsof`) | the kernel; a process can change its own cwd | as for the row above: the recent-write refusal and the typed name remain |
| a path an agent wrote | never used: the path is git's | — | yes |

The disk check's `<repo>/.worktrees` measure (`diskcheck.go:98`) stays; this line covers what it
misses.

### 7.6 The Code view (read-only, "a bit like an IDE")

The person (`1796751677702-0`): a code view in busmon. It is the files overlay (§7.2) grown into a
browser, read-only, with one way out to the person's own editor. Nothing is edited inside busmon.

**What it shows**, from a task row's `F` (§7.1), on the selected task's worktree:
- **left, the tree**: the changed files first (§7.2's list, committed and uncommitted), then a
  `── all files ──` heading and the worktree's tracked files, from `safeGit ls-files -z`
  (§7.3), folded by directory. Untracked files show only in the changed part (status's `??`);
- **right, the file**, with line numbers, from the worktree on disk, or, for a committed-only view,
  `safeGit show <commit>:<path>`;
- **`d`** in the file switches to its diff against the delivery base (§7.2's two parts), drawn
  as §7.7;
- **`f`** searches: in the file, a plain substring (`f` again with the same text, or `enter`, for
  the next match; `n`/`N` are the diff's hunks, §7.7); with the tree
  focused (`tab`), the tracked files' names. `f` is the pages' search already (History, Audit,
  `keys.go:442`); `/` stays the palette on every overlay (`keys.go:418`, three-tabs Q2). No content search across files in this first build (it would read the whole
  tree);
- **the diff and the colours** are §7.7.

**Untrusted text, size, links.** Paths and file text are agent-written terminal text:
- every line goes through `DetailText` (`cells.go:54`), every path through `Preview`; a file with a
  NUL in its first 8 KiB is `binary, not shown`;
- a file over 2 MiB, or a line over 4 096 runes, is cut with `cut at <size>`; the tree stops at
  20 000 entries with `… more not listed`;
- **no symbolic link is followed out of the worktree**: busmon opens a file with `lstat` and refuses
  a link, `os.Root` (`openat` beneath the worktree root) for every read, so a path with `..` or a
  link to `/etc/` reads nothing outside; a link is shown as `→ <target>` text, never opened.

**`e`: the person's editor.** `e` on a file opens it in `$VISUAL`, else `$EDITOR`, with busmon
suspended, then resumed: `editorArgv` and `tea.ExecProcess`, as F7's memory topic does today
(`memory_actions.go:73-76`, `:283`; key `keys.go:450`). busmon writes nothing; the editor does.
- **The path is absolute**: the worktree root from git's porcelain list joined with the cleaned
  relative path, so it never starts with `+` or `-`. `editorArgv` appends the path as the last
  word with no `--` (`memory_actions.go:75-81`), and a file named `+!touch x` would be a vim
  command (security r2 N2).
- **Re-checked just before exec**: busmon `lstat`s the path and each parent up to the worktree
  root right before `ExecProcess`; a link anywhere refuses. The confirm line names the resolved
  target. An agent swapping a parent for a link between that check and the editor's open is the
  residual, the editor's trust model like its modelines (security r2 N3).
- **Without a checkout on this machine** (§7.2) `e` is not offered.
Before it opens, one confirm line, `y` to go on:
- **An agent is on this worktree**: when the task's owner is `working`, or its terminal is busy
  (busmon's existing agent state), the line says `<agent> is working in this worktree: your edit
  and theirs can overwrite each other; busmon will not write for you`. It is a warning; the
  person decides.
- **Approvals at this head**: when the head has approvals (`CurrentApprovers`,
  `bus/approvers.go:9`), the line says `approved at <sha8> by foureyes, reviewer-codex: a commit
  of your edit makes these stale`. After the editor returns, the view re-reads `safeGit status`;
  a changed file shows `edited by you, not committed`, and the task's row shows `approvals stale
  once committed` until the head moves (then the review count of three-tabs §4.3 says it).
- `agentcaller.Refuse` refuses `e` in an agent's busmon (an agent's busmon must not open an
  editor as the person), and a read-only project refuses it.
- The editor itself reads the worktree's own project files (a vim modeline or `.exrc`, an
  `.editorconfig`, a `.vscode/`): that is the editor's trust model, not busmon's. The confirm
  line names it: `this worktree is an agent's: your editor may read its project settings`.

**A built-in editor** is out of scope; it is question Q5 (§12).

### 7.7 Diffs drawn like Claude Code, and syntax colour

The person (`1796752078727-0`): the Code view draws diffs as Claude Code does.

**The diff.** Unified, by hunk: a file header (path, `+a -d`), each hunk's `@@` line, then each line
with its **old and new line numbers**, a **green or red background** for added and removed lines,
and an **intra-line highlight** of the changed tokens: for a removed line followed by an added one
in the same hunk, the two are split into words (letters, digits and `_` runs; each other rune
alone) and a longest-common-subsequence over the words marks the changed ones in a stronger shade.
A pair is compared only when both lines are under 500 runes and the hunk under 400 lines; otherwise
whole lines only. The diff comes from `safeGit diff` (§7.3) with `--no-color` (busmon colours it,
git never does).

**Side by side**: `s` toggles unified / side by side, **only at 160 columns and up**; below, `s`
flashes `side by side needs 160 columns`.

**Keys on the Code page.** It is a page opened from a list (Now's row), so the page bindings
apply unless the page claims a key. The Code page has **its own binding table**, looked up before
the page table (as the merge page keeps `m` and `p` over `n`, `keys.go:436`'s comment), so each key
below wins there and only there; `TestFooterMatchesBindings`, `TestHelpListsEveryBinding`
(`keys_test.go:8`, `:95`) and `TestEveryViewPages`' table (a new overlay kind, three-tabs §8.2)
cover it:

| Key | Act | Shadows |
|---|---|---|
| `n` `N` | next, previous hunk | the pages' `n` next item (`keys.go:436`), as the merge page already does (its comment there), and an agent page's `N` (`:448`), neither of which is this page |
| `]` `[` | next, previous file | unbound on pages |
| `s` | unified / side by side | `s` is per page today (Ideas' state, a report's sources, a plan task's start, `keys.go:443`, `:452`, `:457`), none on this page |
| `d` | file / its diff | the plan page's `d` (`keys.go:461`) |
| `e` | `$EDITOR` (§7.6) | the memory page's `e` (`keys.go:450`) |
| `f` | search (§7.6) | the pages' `f` filter, same meaning |
| `tab` | focus between the tree and the file | a report page's next link and Ideas' filter (`keys.go:453-454`), neither this page |
| PgUp PgDn Home End | page, first, last | the same meaning everywhere |

**No act on a hunk.** No accept, reject or stage in busmon: it would stale the reviews and bypass
the coder. `e` is the only way to change a file.

**Bounds**, the same as §7.6: every line through `DetailText`; a file over 2 MiB, or a diff over
5 000 lines, shows its first part and `show more (enter)`; a binary file is `binary, not shown`.
`NO_COLOR` set, or a terminal under 80 columns: plain `+`/`-` prefixes, no background, no colour.

**Syntax colour, by chroma, if the person accepts it (Q6).** What the dependency is, from a probe
in a scratch module (`go get github.com/alecthomas/chroma/v2@latest`, 2026-12-08):

| Fact | Value |
|---|---|
| version, pinned | `github.com/alecthomas/chroma/v2 v2.27.0`, go.sum `h1:FodwmyOBgJULFYmDqibcp9pvfDLWdtPRh9v/r5BXYZs=` |
| licence | MIT (its `COPYING`: "Copyright (C) 2017 Alec Thomas, Permission is hereby granted, free of charge…") |
| runtime dependencies it adds | one: `github.com/dlclark/regexp2/v2 v2.2.1`, MIT. The others in its graph (`alecthomas/assert/v2`, `alecthomas/repr`, `hexops/gotextdiff`) are its tests' |
| size | the module 12 MB on disk; 279 embedded lexers; a minimal program grows from 2.1 MB to 9.3 MB with it (`quick.Highlight`, all lexers); busmon is 24.1 MB at `c0497398`, so up to about +7 MB (+30 %) |
| this repository's dependencies today | 17 direct requires in `go.mod`, all for the terminal, Redis, TOML, compression and QR; none for syntax |
| hostile input | regexp2 is a **backtracking** engine; chroma sets `MatchTimeout` to 250 ms **per match** (`regexp.go:375`), which bounds one match, not a file: a file of many slow matches can take seconds |

The bound busmon adds, so a hostile file costs at most a fixed time:
- highlight only files under 256 KiB, in a goroutine, through chroma's token iterator, with a
  **300 ms deadline per file**; at the deadline, or on any lexer error, the file falls back to
  plain text with `colour off: took too long`, and that path is not tried again this session;
- the lexer is picked by file name only (`lexers.Match`), never by `Analyse` on the content;
- the colours come from busmon's theme palette (`theme.go`), mapped from chroma's token types, not
  from a chroma style, so the person's theme holds;
- only lexers for the languages of the project are linked if the size matters (chroma registers
  lexers per package: importing `lexers/g/go` and a few instead of `lexers` cuts the size; to be
  measured in the build step, step 5c).

**The other option (Q6, 2): no dependency.** A small hand-written highlighter for Go, shell, TOML,
Markdown and JSON (keywords, strings, comments, numbers), single pass, no regex backtracking,
linear in the line. Less colour, nothing new in `go.mod`.

**Acceptance** (the person's): golden files for unified, side by side and `NO_COLOR`; no new
non-Go runtime dependency (chroma and regexp2 are pure Go).

## 8. The chat (Compose becomes a conversation, key `c`)

### 8.1 What changes

The existing Compose overlay (`tea_compose.go`) is the chat; no second window.

```
Chat · @master   Tab next: coder · coder2 · foureyes · architect          esc close
──────────────────────────────────────────────────────────────────────
09:12 you
  Tu me donnes l'état du projet avant la prochaine release ?
09:12 master
  Tout ce qui était « en revue » est mergé dans dev. …
  ⚠ pending question: "Échantillon de 60 ou les 253 ?"
    1 Échantillon de 60 (recommended)   2 Les 253   → type 1 or 2, enter
                                                   ↑ PgUp history · PgDn
──────────────────────────────────────────────────────────────────────
▸ Et pour le Kanban, on en reparle quand ? _
  Ctrl+S send · stays open: the reply appears here live · Tab recipient
```

| Today | The chat |
|---|---|
| opens on `I`, `^O`, `w` (no ask), a page's `r`/`i` | the same, **plus `c` everywhere** (§12 Q2 for Plan's `c`) |
| a `to:` field with completions | the header names the recipient; **`Tab` moves to the next agent** of the team (master first, then the roles in `roles.toml` order) and reloads its history. Today `Tab` moves between the `to:` field and the text (`keys.go:378`); in the chat an agent outside the list is reached by typing `@name` alone and `Tab`, today's `prefixToRecipient` (`tea_compose.go:1007`). `Ctrl+T` keeps its meaning (`keys.go:379`) |
| closes after `Ctrl+S` | **stays open**; the input clears; the sent message appears in the history at once |
| no history | the thread with that recipient, newest at the bottom, `PgUp`/`PgDn` scroll it |
| — | a pending question from that recipient is shown in the thread with its numbered options (§8.4) |

`Esc` closes (the draft is kept, today's rule `keys.go:383`). `Shift+R` stays the recap only
(round 1).

### 8.2 The history: which entries

The thread with agent `A` is, in time order:
- the person's messages to `A`: `{p}:cmd` entries from the person, `human=yes`, target `A`;
- `A`'s messages to the person: `{p}:cmd` replies from `A` to the person, `A`'s reports with the
  person in `to` (`{p}:report`, read **in full**, not the notice's preview), `A`'s asks to the
  person (the snapshot's asks, already read), and their answers.

**Who wrote a line.** `human=yes` and `from` are fields the writer sets, and an agent's ACL user
can write a `{p}:cmd` entry claiming either (memory: typed yes is not a proof). So a line shown as
**you** is one whose entry id busmon got back from its own send (busmon keeps its sent ids in its
local state file); any other entry that says it is the person's is drawn `you? (unverified)`. An
agent's line is drawn under its `from`; when its writer cannot be known to be that agent, the name
is followed by `(unverified)`. The chat never treats a line as an answer or an approval: those
stay the typed dialogs.

Each line is drawn with `DetailText` (agent text is untrusted, §7.3) and the report's Markdown
through `renderMarkdown` (which runs `DetailText` first, `markdown.go:89`).

**Reads.** On open and on `Tab`: the last 3 days from the archive
(`busarchive.Thread`/`history.ReadBack`, `history_page.go:212-240`), then the live streams
from there. While open: the poll's existing `b.Recent(["cmd"])` (`poll.go:124`) brings new replies;
a new report notice (`ReportNotice`, ref = report id) triggers one `XRANGE` of that report id.
**No new polling.** `PgUp` past the loaded start loads the three days before (History's `o`).
Older than the archive: `history not retained before <date>`.

### 8.3 Sending

`Ctrl+S` sends through `composeSend` (today), with one change: when the newest entry in the thread
is the recipient's message to the person (a reply, a report notice, an ask's free answer aside),
the chat sends a **`CmdReply` with `ref` = that entry's id**; otherwise a `CmdDirective` with no ref,
as today (`bus/intent.go:108`). The type matters: the recap counts only a `CmdReply` with a ref as
an answer (`recap_model.go:104`), so a directive would leave "owed an answer" set (foureyes r1). The modes (`Ctrl+N`) and chips
(`Ctrl+O`) are unchanged. A failed send keeps the text (today, `tea_input.go:241`).

### 8.4 A pending question in the thread

The person: "Enter sur une question en attente l'affiche dans le fil avec ses options numérotées".
- A pending ask from the recipient is drawn in the thread at its time, with a `⚠ pending question`
  mark. `enter` with the input empty on the newest one unfolds its options (from the ask, as
  `askPanelLayout` draws them, `askpanel.go:115-186`).
- With options shown, the person types `1`…`9` then `enter`: `answerCmd(a, q, choice, "")`
  (today's path and signature, `tea_reader.go:858`), so the bus holds exactly what the ask panel writes. Any other text with
  `enter`… is the free answer (`answerMaxRunes`, `compose.go:27`).
- **Typed-proof asks are never answered here**: drain, install and retro asks (today the ask
  panel's digit, which `answerCmd` routes to their `Typed*Approval`, `tea_reader.go:866-893`) and
  the promotion. `enter` on one opens **its ask page** (`pushAsk`), where the digit answers as
  today; for the promotion, §6.1's dialog. A merge is not an ask: it stays `m`. Test (§13 step 4) for each kind.

### 8.5 The key `c`, and `w`

- `c` opens the chat: on a row, to the row's owner (master when the owner is the person or none);
  elsewhere to master. Conflicts: Plan's fold-all (`keys.go:311`) and the ntfy setup page's code
  (`keys.go:506`, a page, kept). Question 2 (§12).
- **The directive says "w stays wake"; `w` is not a wake key today.** `w` answers the open question
  or writes to master (`keys.go:294`, `tea_update.go:516-526`); no busmon key wakes an agent, and
  busmon writes only what the person sends (three-tabs Q4). The mock-up's `w wake` on a Needs
  attention row is what the row's `Actions` call `i nudge <owner>` today (`now_model.go:749-750`).
  Question 3 (§12) proposes: `w` on a Needs attention task row opens the chat to its owner with
  `nudge: <the alert's text>` prefilled (sent only on `Ctrl+S`); elsewhere `w` as today.
- The mock-up's `r reassign` and `p pop security` are not adopted: `r` is Requests (`keys.go:306`)
  and `p` the plan drawer; a reassign is a chat to master, as three-tabs §7.1 decided.

## 9. Drain to new build, from busmon

- **Entries**: the `/` palette gains `drain` ("Drain to new build", class C, `palette_c.go:69-95`);
  the Health overlay's `holder-draining` row gains `enter` → the same. The alert line names it (§3).
- **Same code path, no shell-out**: busmon calls `holderdrain.Drain` (`holderdrain/drain.go:385`)
  in a `tea.Cmd`. Its deps are built today inside `cmd/agentbus` (package `main`,
  `holderdrain.go:39-70`, `holder.NewHost` on this host's sockets), which busmon cannot import:
  step 6 moves that construction into package `holderdrain` (`holderdrain.HostDeps(project)`),
  used by both.
- **Only beside the holder.** busmon on another machine (the SSH tunnel) has no holder socket. The
  palette's `drain` and Health's `enter` then do nothing but say `the holder runs on <host>: drain
  there (agentbus holder drain <project>)`, `<host>` from the dispatch service's record in `{p}:services`
  (`ServiceRecord.Host`, `bus/services.go:39`), which the Services page reads (`f.recs`,
  `services_holders.go:98`); `unknown host` when it is empty. Nothing is relayed. The CLI's refusal is kept as a shared
  function: `AGENT_BUS_AGENT`/`AGENTBUS_TERM_ID` set refuses (`holderdrain.go:131-133`), and
  busmon adds `agentcaller.Refuse`.
- **Live status**: `Drain` reports each agent as it is handled (a callback added to its options);
  the overlay shows the CLI's table (`WriteTable`'s columns: agent, moved/skipped, reason, next),
  grouped by reason, the build once.
- **Retry**: `enter` on a skipped agent re-runs `Drain` for that agent alone (`r` on a page is the reply key, `keys.go:469`).
- **`--ignore-background`**: never a global choice in busmon. On a row skipped for background work
  (running or unknown), `b` opens a confirm naming what runs (`background work: <What>` or
  `cannot inspect: …`, `dispatch/decide.go:64-76`) and asks `y`; only that agent is moved with the
  bypass. `IgnoreUnknownBackground` and `IgnoreBackground` stay distinct (`drain.go:199-207`).
- **Done**: the summary line and `service gc`'s outcome, as the CLI prints them.

**The question the person asked for** (Question 4, §12): after an update, today the drain waits for
the person's typed yes to updater's ask (quiet-update-drain §3-§5). Proposed: the updater drains
without asking **only** when, at the pass, no agent is skipped for any reason, i.e. every agent on
the old build is idle with known background state and no review gate is open on it; otherwise it
asks as today. This removes a person gate, so it is a question, not a default. If the person takes it, every
skip reason the automatic pass relies on must come from an authoritative source (the holder's view
of the terminal, the client's hooks, the process tree), never from an agent's declared status
alone; and the "a person is active in its terminal" skip stays (security r1, S5).

## 10. Master as the hybrid (concierge-2 replaced)

The person's decision (`1796749200878-0`): the concierge agent is set aside; master is the hybrid,
reached through the chat (`c`).

- **concierge-2** (the busmon concierge window, concierge spec §7 step 2) **is replaced** by §8.
  The dormant role code stays (`bus/concierge.go`, `ACLConcierge`, `roles.toml:339-365`);
  removing it is a later cleanup, on the person's yes.
- **The cross-project view master offers in the chat**, under the concierge spec's reading rules
  (§5.2: read-only, bounded context per answer, sources cited), with master's existing rights
  (`%R~*`, `bus/acl.go:79-83`) and commands:
  - `agentbus projects --json` (every project of the host, its state);
  - `agentbus summary --all` (`summary.go:674-720`);
  - `agentbus --project <q> board`, `request`, `verdicts`, `plan show` for a named project;
  - the shared memory index of another project, read as a file.

  Master answers about project `q` from `q`'s records, cites them, and **never acts** in `q`: a
  directive to `q`'s agents goes through `q`'s master (the projects are separate teams). The master
  skill gains this section (step 6, a docs PR).
- The chat is per project: busmon's `c` talks to this project's master. A cross-project question is
  asked to any project's master; the answer cites the other project.

## 11. Plan and Activity: the state, and what is open

The person asked for these two tabs to be reviewed too; master is collecting their screenshots and
remarks. This section records what is built, what three-tabs promised and is not, and the points
to settle. It decides nothing; r2 will, from the person's remarks.

**Now's target is the mock-up (version 6)**, §3-§8 above: where this note and the mock-up differ,
the difference is named (the banner's `d`, §3; `f`, §7.1; `w`, §8.5; `r` and `p`, §8.5) and is a
question, not a silent change.

### 11.1 Plan

- Built: the Plan tab redrawn (plan-lifecycle 6a, #1015: step, task, agent, state, prio rows,
  chains, ready-first order, folding group headers, the filter) and its UNPLANNED section (6c,
  #1028).
- Promised by three-tabs §5 and **not found** on dev `c0497398`: the side pane (Next · Ideas ·
  Releases); `p` setting an idea to decided. Search: `grep -n 'sidePane\|planSide\|"Next"'
  cmd/busmon/*.go` (no non-test hit).
- Open, for the person's remarks:
  - P1. Does Plan keep its own copy of what Now already says (a task waiting, a task in review)?
    Now is the operating view; Plan could show only order and dependencies.
  - P2. The side pane: still wanted, or does Now's Waiting group ("3 after cleaning-5") answer
    "what comes next"?
  - P3. `c` (fold all, §12 Q2) moves if `c` becomes the chat.

### 11.2 Activity

- Built: today's feed with `f`, `u`, `m`, `N`, `z`, live with `G` (`keys.go:285-292`).
- Promised by three-tabs §6 and **not found** on dev `c0497398`: the quick-filter chips (All,
  Reports, Verdicts, Requests, Errors) and `t` jump-to-task. Search: `grep -rln -i chip
  cmd/busmon/*.go` finds no Activity file; no jump-to-task action in `keys.go`.
- Open, for the person's remarks:
  - A1. With the chat (§8) holding each conversation in full, is Activity still read, or only
    searched? If only searched, it can start filtered (Errors and Verdicts) instead of All.
  - A2. The chips and `t`: build them as specified, or drop them?
  - A3. The report previews: one line each today; the chat shows them in full. Keep one line?

## 12. Questions for the person

Each one is an ask from master, recommended option first. French-ready text below.

**Q1, the files key.** `f` est déjà le filtre partout dans busmon (et tu l'as choisi pour la
recherche d'Activity). Pour la vue des fichiers :
1. `F` (majuscule) sur une ligne de tâche, dans son détail et dans le tiroir ; `f` reste le filtre
   (recommandé)
2. `f` ouvre les fichiers sur une ligne de tâche, et le filtre passe dans la palette `/filter`
3. Autre

**Q2, `c` everywhere.** `c` sert aujourd'hui à « tout replier » dans l'onglet Plan. Pour que `c`
ouvre le chat partout :
1. Plan : « tout replier » passe sur `space` sur un titre de groupe (comme Now), `c` ouvre le chat
   (recommandé)
2. Plan garde `c` pour replier ; le chat s'ouvre par `I` dans Plan
3. Autre

**Q3, `w` "wake".** Aujourd'hui busmon n'a pas de touche « réveiller » : `w` répond à la question
ouverte ou écrit à master, et busmon n'envoie que ce que tu envoies. Proposition :
1. Sur une ligne de Needs attention, `w` ouvre le chat vers l'agent avec « nudge : <l'alerte> »
   pré-rempli, envoyé seulement par Ctrl+S ; ailleurs `w` comme aujourd'hui (recommandé)
2. `w` garde son sens actuel partout ; le nudge reste `i` dans le tiroir
3. Autre

**Q4, le drain après une mise à jour.** Aujourd'hui il attend ton « yes » tapé. Le rendre
automatique retire une décision que tu prends ; voici ce que je propose :
1. Automatique seulement quand aucun agent de l'ancien build n'est sauté : tous inactifs, travail
   de fond connu et arrêté, aucune revue ouverte sur eux ; sinon la question comme aujourd'hui
   (recommandé)
2. Garder le « yes » tapé à chaque fois
3. Autre

**Q5, un éditeur intégré.** La vue du code est en lecture seule ; `e` ouvre le fichier dans ton
éditeur (`$EDITOR`), busmon se met en pause puis revient. Faut-il aussi un éditeur dans busmon ?
1. Non : lecture seule plus `$EDITOR` suffit ; on en reparle après usage (recommandé)
2. Oui, un éditeur simple dans busmon (spec séparée, plus tard)
3. Autre

**Q6, la couleur syntaxique.** Les diffs s'affichent comme dans Claude Code (fond vert et rouge, mots
changés surlignés, numéros de ligne). Pour la couleur du code lui-même :
1. Accepter chroma v2.27.0 (Go pur, licence MIT, une seule dépendance, regexp2, MIT) ; environ
   +7 Mo pour busmon ; limité à 300 ms par fichier, sinon texte simple (recommandé)
2. Pas de dépendance : un petit coloriseur écrit ici pour Go, shell, TOML, Markdown et JSON
3. Pas de couleur syntaxique : seulement les couleurs du diff
4. Autre

## 13. Build steps (small PRs, each into `dev`)

The holder drain CLI (directive part 1 and 2) is **already merged** (#1054); master's "drain CLI
first" is done. Order:

1. **Now: the alert line, master's line, the Flow line, `m` on Now, one row per task** (§3, §4.1,
   §4.2 without the promotion row, §4.4, §5). Tests: the row-key uniqueness and section fixtures
   (§4.4); the alert precedence table, one row each (`team-stall` and `clear-stall` included, from the
   `stallItems` fixtures), and `+N alerts`; master's line from a reply, a
   report `--to`, an ask, the dot cleared by the chat's open; the Flow counts on a fixture with each
   stage and a reviewer at 4 gates and at 61 min; `m` on a Now merge row opens `mergeDialog` and on
   other rows flashes; `TestFooterMatchesBindings`, `TestHelpListsEveryBinding` (`keys_test.go:8`,
   `:95`). Goldens at 80×30, 120×40, 160×45 updated.
2. **For you removed** (§4.3): layout at the three tiers, narrow `4` = Agents; the migration table
   walked by a test (each For you rank has its row); `+N more` gone.
3. **The typed promotion** (§6): `agentbus promote propose|approved`, `TypedPromotionApproval`,
   `promoteyes:*` and `promote:open` in the ACL lists (with the ACL contract test,
   `aclsync_contract_test.go`), the dialog, the ask panel's refusal, the master skill's steps.
   Security on this step.
4. **The chat** (§8): history, stays open, `Tab`, `c`, `ref` threading, the pending question, the
   typed-proof asks refused in the thread. Tests: an answer from the thread writes the same fields
   as the ask panel's (`human`, `typed`, `said`, `qid`, audit); a report's full text in the thread;
   a control sequence in an agent's reply is stripped; `Shift+R` unchanged. Security on this step
   (agent text rendered at length).
5. **The files overlay and the worktree Health line** (§7.1-§7.5), with `safeGit`. Tests on a
   temporary repository with a worktree whose `.gitattributes` names a filter whose `clean` and
   `process` write a marker, and whose config sets `core.fsmonitor`, `core.hooksPath` and
   `diff.external` to scripts that write markers, plus a filter named only in
   `$GIT_DIR/info/attributes` and one defined after the driver snapshot (security r2 N1): `F`, the
   Health line and `x`'s dirty check leave no marker, and the last two cases are refused or
   discarded; a file name with `\n` and `\x1b[` is one sanitised name; a symbolic link to `/` is
   not walked; `x` refuses dirty, unpushed, main, unknown paths, and an agent's busmon; `x` refuses
   a clean, pushed worktree that a child process (`sleep` started with that directory as its cwd)
   works in, and one with a file written a minute ago, and cancels on a wrong typed name. Security on
   this step.
5b. **The Code view** (§7.6) and its diff (§7.7, without syntax colour), the person's "show it
   quickly": golden files for unified, side by side (160 columns) and `NO_COLOR`; the intra-line
   highlight on a renamed identifier; `n`/`N`/`]`/`[`/`s` in the key tests;
   `e` with its two warnings. Tests: a link out of the worktree and a `../` path read nothing; a
   2 MiB+ file and a binary file are cut and refused; `e` under `AGENT_BUS_AGENT` is refused; `e`
   runs `editorArgv`'s argv on the file's absolute path (a fake editor records its argv), and files
   named `+!touch marker` and `-u NONE` reach it as paths, not options; the approvals warning
   names the approvers at the head. Security on this step.
5c. **Syntax colour**, per Q6's answer. With chroma: `go.mod` pins v2.27.0 with its go.sum hash;
   a test feeds a lexer a pathological input (a long run that backtracks) and checks the 300 ms
   fallback; the binary size before and after is in the PR. Without: the small highlighter and
   its tests per language.
6. **Drain from busmon** (§9): `holderdrain.HostDeps` moved out of `cmd/agentbus`, then the
   palette and Health entries; per Q4's answer, the updater change. A test: with no holder
   socket, the entry names the host and runs nothing. Tests: busmon refuses with
   `AGENT_BUS_AGENT` set; the per-agent bypass moves only that agent; retry on one. Security on this
   step (it moves terminals).
7. **Master skill, cross-project section and concierge-2 marked replaced** (§10): docs PR.

Each step adds its `docs/operator-notes.d/<task>.md` fragment.
