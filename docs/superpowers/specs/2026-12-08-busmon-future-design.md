# busmon, the next Now: one alert, a Flow line, master's line, files, the chat, a typed promotion, the drain (busmon-future)

- Status: design note r2, not built. Subject `busmon-future-spec`. Gate: foureyes, reviewer-codex,
  security.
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
- Questions for the person: §12, five, French-ready, and §11's open points. Nothing here is built before they are answered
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
   3. `holder-draining` at warn or fail: `⚠ holder <old build>: <n> agents on the old build,
      <age> · / drain to new build`. The build, the count and the age come from the health
      record's fields, never parsed from its prose; a field that is missing is left out of the
      line, not guessed;
   4. an escalation joined to no row (today's other System row).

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
| build | tracked request is `accepted` or `working` and is not in review |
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

1. **The proposal**: master opens it with `agentbus promote propose <sha>` (new verb, master's: its
   write to `{p}:promote:open` is refused to every other ACL user). It opens an ask whose qid
   is `promote:<40-hex sha>` and whose context carries the check's lines; it records the ask id and
   sha in `{p}:promote:open` (master-only, added to `aclMasterOnly`, `bus/acl.go:38`).
2. **The yes**: busmon's dialog calls `bus.TypedPromotionApproval(person, askID, sha)`, built like
   `TypedMergeApproval` (`bus/mergeapproval.go:110-145`): `MergeACLEnforced`-style check, proof key
   `{p}:promoteyes:<askID>:<nonce>` (added to `aclPersonOnly`, `bus/acl.go:51`), then a reply to
   master `typed=yes`, `human=yes`, `qid promote:<sha>`, `said yes`, and an audit line.
3. **The act**: master runs `agentbus promote approved <sha> <ref>`: exit 0 only if the proof exists
   for that sha **and** that ask id is the one `{p}:promote:open` holds. Then master pushes `<sha>`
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
| an agent forging an ask with qid `promote:<sha>` | its ask exists, but `{p}:promote:open` is master-only, so `promote approved` refuses an ask id master did not open | master's user | yes | yes |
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

- **The worktree** is found from git, never from an agent's text: `git worktree list --porcelain`
  in the project's repository (`codeintel.ParseWorktrees`, `codeintel/worktree.go:59`), matched by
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
  `-c core.pager=cat`, `--attr-source=<the empty tree's id>` (git ≥ 2.40: attributes then come
  from an empty tree, so no file names a driver);
- and, for each driver name in `git config --get-regexp '^filter\.'` (read under the same flags),
  `-c filter.<x>.clean= -c filter.<x>.smudge= -c filter.<x>.process= -c filter.<x>.required=false`;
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

- **Orphan**: a worktree git lists, other than the main one, whose branch no open board task,
  open request (`Branch`/`WorkBranch`) or merge item names.
- `enter` lists them; `x` on one opens a confirm (`y`), then runs `git worktree remove <path>`
  **without `--force`**. It is refused, with the reason on the line, when:
  - the worktree is dirty (`safeGit status --porcelain -z` not empty, §7.3) or locked;
  - its branch has commits on no remote (`bus.Losable`'s rule, `bus/losable.go:28-33`): removing
    it would lose work that nothing else holds (lesson: worktrees in /tmp);
  - the path is the main worktree, or not in git's list;
  - `agentcaller.Refuse` refuses (an agent runs this busmon), or the project is read-only.
- The branch itself is never deleted. The audit gets one line per removal.

Authority table (the grant: "busmon may remove a worktree"):

| Who | Input that proves it | Who can write it | Holds |
|---|---|---|---|
| the person at busmon | the `x`, then `y` | whoever types in busmon's terminal: the person; the dispatcher types only into agent panes (CLAUDE.md, the one pane writer) | yes |
| an agent running busmon | refused by `agentcaller.Refuse` | — | yes |
| an agent making a live worktree look orphan (clearing its board `Branch`) | the orphan test is only a filter; the dirty and unpushed refusals do not read the board | — | yes: a clean, pushed worktree loses nothing |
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
- **`d`** in the file switches to its diff against the delivery base (§7.2's two parts);
- **`f`** searches: in the file, a plain substring (`n`/`N` next and previous); with the tree
  focused (`tab`), the tracked files' names. `f` is the pages' search already (History, Audit,
  `keys.go:442`); `/` stays the palette on every overlay (`keys.go:418`, three-tabs Q2). No content search across files in this first build (it would read the whole
  tree);
- **syntax colour: not in this build.** busmon has no highlighter (no `chroma` or similar in
  `go.mod`); adding one is a dependency the person did not ask for. The diff keeps its `+`/`-`
  colours.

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

`Ctrl+S` sends through `composeSend` (today), with one change: the message's `ref` is the id of the
last entry from that recipient in the thread, when there is one, so the agent's `subscribe` shows a
reply in a thread (today `ref` is always empty, `bus/intent.go:108`). The modes (`Ctrl+N`) and chips
(`Ctrl+O`) are unchanged. A failed send keeps the text (today, `tea_input.go:241`).

### 8.4 A pending question in the thread

The person: "Enter sur une question en attente l'affiche dans le fil avec ses options numérotées".
- A pending ask from the recipient is drawn in the thread at its time, with a `⚠ pending question`
  mark. `enter` with the input empty on the newest one unfolds its options (from the ask, as
  `askPanelLayout` draws them, `askpanel.go:115-186`).
- With options shown, the person types `1`…`9` then `enter`: `answerCmd(a, q, n)` (today's path,
  `tea_reader.go:858`), so the bus holds exactly what the ask panel writes. Any other text with
  `enter`… is the free answer (`answerMaxRunes`, `compose.go:27`).
- **Typed-proof asks are never answered here**: drain, install, retro, merge and promotion asks.
  `enter` on one opens its own dialog (§6.1 for a promotion; the existing typed dialogs for the
  others). Test (§13 step 4) for each kind.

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
  in a `tea.Cmd`, with the deps `runHolderDrain` builds. The CLI's refusal is kept as a shared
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

## 13. Build steps (small PRs, each into `dev`)

The holder drain CLI (directive part 1 and 2) is **already merged** (#1054); master's "drain CLI
first" is done. Order:

1. **Now: the alert line, master's line, the Flow line, `m` on Now, one row per task** (§3, §4.1,
   §4.2 without the promotion row, §4.4, §5). Tests: the row-key uniqueness and section fixtures
   (§4.4); the alert precedence table, one row each, and `+N alerts`; master's line from a reply, a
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
   `diff.external` to scripts that write markers: `F`, the Health line and `x`'s dirty check leave
   no marker; a file name with `\n` and `\x1b[` is one sanitised name; a symbolic link to `/` is
   not walked; `x` refuses dirty, unpushed, main, unknown paths, and an agent's busmon. Security on
   this step.
5b. **The Code view** (§7.6), the person's "show it quickly": the tree, the file, `d`, `f`,
   `e` with its two warnings. Tests: a link out of the worktree and a `../` path read nothing; a
   2 MiB+ file and a binary file are cut and refused; `e` under `AGENT_BUS_AGENT` is refused; `e`
   runs `editorArgv`'s argv on the file (a fake editor records its argv); the approvals warning
   names the approvers at the head. Security on this step.
6. **Drain from busmon** (§9), and, per Q4's answer, the updater change. Tests: busmon refuses with
   `AGENT_BUS_AGENT` set; the per-agent bypass moves only that agent; retry on one. Security on this
   step (it moves terminals).
7. **Master skill, cross-project section and concierge-2 marked replaced** (§10): docs PR.

Each step adds its `docs/operator-notes.d/<task>.md` fragment.
