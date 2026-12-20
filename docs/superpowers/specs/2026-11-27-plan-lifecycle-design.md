# The plan's lifecycle, and the Plan tab redone (plan-lifecycle)

- Status: spec r7, Part B only, for review (subject `plan-matrix-spec`). Part A is unchanged.
  r6 is the text on dev (#929). Steps 1 to 6 are built (6a #1015, 6b #1021, 6c #1028).
  - r7, the person's Plan matrix directive of 2026-12-13, relayed by master (cmd
    1797163862364-0, plan-matrix step 1). It adds §B10: a groups × stages matrix, a three-line
    header with the stuck line shared with the Board, stable step numbers, one stage resolver (the
    Board's), one renderer for the tab and full screen, releases behind `V`. It lists what of r6 is
    merged (§B10.0) and adds build steps 7 to 10 (the directive's steps 2 to 5). §B10 wins over
    §B2.2's step rule, §B3, §B7's tiers and strip, §B8 and §B9 where they disagree.
  - r7b, foureyes r1: a blocked column, drawn while a task is blocked (§B10.2); the bars scaled,
    and their test about the drawing rule, not the counts (§B10.1, §B10.8); the full `boardPlace`
    order and the Done-beside-Queued case (§B10.5); `enter` on a For you task, `j` into UNPLANNED,
    and "first rule that applies" chosen over "heaviest stage" (§B10.9). Also corrected: the
    v0.37 tasks do not read merged under r7, because their plan record's Review outranks the request's
    Done on the Board too (§B10.5, §B10.10).
  - r6, the person's readability directive of 2026-12-01, relayed by master (task
    `plan-readability-spec`, cmd 1796131848059-0). It rewrites §B2, §B3 and §B5-§B9 and step 6's
    tests:
    - three colours and plain text (§B2.1);
    - the state column returns, and the five coloured glyphs go (§B2);
    - step, task, agent, state and prio columns, and `├─ └─` chains in place of `‖` and the
      `↳ waits on` line (§B2.2);
    - an order that puts a ready task before what waits on it, which fixes Concierge (§B2.3);
    - group headers with a next fact, and folding (§B3);
    - the detail pane from 160 columns, and a full-width list with a bottom strip below that
      (§B4, §B7);
    - the releases overlay with the 5 latest and `–` for no plan file (§B5);
    - the `f` filter (§B7);
    - the keys `c` and `enter` on a header (§B9).

    Q7 and Q8 go to the person (§C).
  - r6b, reviewer-codex r6: the plan header always shows `ready` and `for you`, even at 0 (§B3,
    §B8), as in the person's mock-up.
  - r5, foureyes r4: the lines with no `--head` named and changed in step 1, a mission verdict's
    head taken from its subject, a guard test (§A2); `plan done` allowed when the linked work is
    all done with no commit (§A2, r3's should-fix).
  - r4, the person's answers to ask 1795818074022-0 (§C), folded in: the release recap wakes the
    drafter (§A4); `plan load` takes no path (§A4); master's sorting is recorded, undone from
    busmon, and never overrides the person's, and off-bus PRs come from the forge reader, not
    git history (§A3); `plan draft --from` takes a committed file (§A4); a headless approval counts only on a merged
    request, and a new approval must name its head (§A2); the mini timeline is a list (§B7, §B8).
  - r2, foureyes r1:
    - a task's work is one request, its slices `--more` steps (§A1, §A2);
    - `+` stays priority, and "next plan" is `n` (§A3, §B9);
    - the prerequisites of each step (Build steps), with step 1 sent only after both of its
      prerequisites have merged (reviewer-codex r2);
    - first-pass unplanned and the 11/11 example (§0, §A3).
  - r2, reviewer-codex r1:
    - the Next line is its own function, and `plan.NowNext` is unchanged (§B6);
    - the mock-ups' counts are 9/11, with the shared scale;
    - a manual done is ignored once work is linked (§A2).
  - r3, foureyes r2b: "merged" gets a source today's flow produces (`Request.Merged`, §A2), and
    a manual done is kept unless newer linked work shows the task unfinished (§A2).
- Date: 2026-11-27. Author: architect. Base: origin/dev `a919454e`.
- Source: the person's typed directive to master of 2026-11-27, 23:12, relayed as task
  `plan-lifecycle-spec`, after master's report 1795817303570-0 ("Revoir le plan"). The person's
  words: "aimed at the cause".
- One spec, two parts, one PR. Part A is the lifecycle. Part B is the Plan tab, which draws what
  Part A derives. The person's open questions are in §C, asked in one ask in French.
- It builds on onboarding (`2026-11-27-project-onboarding-design.md`, merged with its amendment):
  the draft, `TypedApproval`, `check`, the evidence bound to a head, and `plan.InHand`. It also
  builds on status-summary (`2026-11-27-status-summary-design.md`): request provenance
  `--plan <task>`, and `plan.NowNext`.

## 0. The cause

`agentbus plan show` reads "v0.34 8/11" while every task of v0.34 is finished. Three things make a
plan drift from what happened:

1. **Done is recorded by hand.** A merge task reaches done only when master runs `plan done`
   (`plan/derive.go:117`, `fact.Done`). The eight done rows all read "merged (recorded 6d ago)".
   The three still "upcoming" have specs merged (`2026-11-21-wip-limit-design.md`,
   `2026-11-14-quiet-update-design.md`) and builds merged since (`wip-limit step 3`, #803;
   `single-approval step 3b`, #806; `quiet-update step 4b`, #817). Nobody recorded them.
   v0.34 will not fix itself when Part A lands. Its requests carry no `--plan` provenance, so
   its three tasks reach done only once the person (or master) attaches their merged work
   (§A3). From the next plan on, requests carry the link.
2. **A task finds its work by name.** A task's board entry is its `board` field, or nothing
   (`derive.go:125`, `in.Board[t.Board]`). A request sent under another task name, as
   `wip-limit-step1` for `wip-limit-spec`, is invisible to it.
3. **Nothing renews the plan, and the alarm is blind.** The plan is a file master loads by hand
   (`plan load`). The `plan-drift` check reads merge commits of `origin/main` only
   (`internal/dispatchsvc/plandrift.go:118`, `:243`). It reads only GitHub's "Merge pull request"
   subject (`health/plandrift.go:33`). This project squash-merges into `dev`, so the check sees
   nothing. The "stale" label is a 7-day timer (`plan.StaleAfter`), not a fact.

Part A removes the three causes. A warning stays only as a safety net (§A5).

# Part A. The lifecycle

## A1. Every task finds its own work

A task's work is found in this order. The first rule that finds one wins:

1. **Provenance.** A request sent with `--plan <task>` (status-summary §4.3) records
   `provenance=plan:<task>` on its board entry. Every request for a plan task is sent that way,
   so the link is written once, by the act that starts the work. **A task's work is one
   request.** A task built in slices uses that request's `--more` steps (`MergedSteps`,
   `OpenSteps`, `bus/requests.go:44-48`): the request stays open until its last step, and
   `ClosedOnMerge` is written only then. So:
   - a second `request send --plan <task>` is refused while another request for that task is
     open: "<task> has request <id> open: add a step to it (request step), or close it first";
   - a `--plan` request sent after the task's request closed is a **rework**. It reopens the
     task, which is not done again until that request closes on merge.
2. **An attachment** made by hand (§A3, `plan attach`): a request or a PR that the person or
   master tied to the task.
3. **The `board` field** (today's rule), then a board entry named exactly as the task id. These
   keep old plans and old requests working.

The task's PR comes from its requests:
- while open, from the merge queue's item for the request's branch (`MergeItem.Number`, read by
  branch);
- once merged, from the merge record (§A2), which gains the field `pr` (additive), written by the
  dispatcher when it closes the request on merge.

`plan link` (master) stays as the manual exception, and busmon shows such a link as "linked by
hand". `plan.Links(task, in)` is the one function that applies these rules. Derive, busmon, `plan
show` and `summary` call it.

## A2. Done is derived, never recorded

The plan file holds **intent only**: titles, order (the file's order), `after`, `owner`, `group`,
`priority`, `check` (the acceptance, onboarding §7), `spec` and `command` (§A6). A task's state
comes from broker events, by these rules (`plan/derive.go`):

- **A merge task** is done when all of these hold:
  - **nothing open:** no request linked to the task is open (§A1: one at a time; a rework
    reopens it);
  - **merged:** its newest request's head is delivered into the base. There are two records of
    that, and either counts:
    - `Request.ClosedOnMerge`, written today by the merge-queue pass for a request still in state
      `review` (`internal/dispatchsvc/closeonmerge.go:37`, `:81`);
    - **`Request.Merged {head, base, pr, at}`**, new and additive, for a request already `done`.
      This team closes its requests with `request done` before the merge, so by then nothing is
      left in `review`. On the live board, 376 entries are done, none carries `closed_on_merge`,
      and 146 have a recorded `commit` (foureyes, r2b). The same pass, in the same fenced script
      family (`requestMergedScript`), writes `Merged` on a `done` request whose recorded
      `Commit` (`request done --commit`) is delivered into the base by
      `mergequeue.Delivery.Delivered` (ancestor, squash patch-id or rebase patch-ids). It takes
      `pr` from the merge-queue item seen for the request's branch, when there was one. A `done`
      request with no recorded commit gets no `Merged`. Such a task relies on its manual done
      (below), or on an attachment.

    A PR attached by hand that the merge queue saw merged counts too.
  - **Backfill, once:** when Part A lands, the pass runs over the `done` requests of the active
    plan's life, newest first, bounded to 500. It writes `Merged` where the commit is delivered.
    After that it judges each request when it becomes `done`, and again on each base move until
    its commit is delivered or 30 days have passed;
  - **reviewed:** its review rolls up `APPROVED` (`bus.RollUp`). The deciding approval names the
    merged head (`Verdict.Head` equals the merged record's `Head`). An approval at another head is "approved,
    head changed" (onboarding §9.2). An older verdict with no head (Q5):
    - counts **only when the request is already merged** (`ClosedOnMerge` or `Merged`), labelled
      "approval names no head" in the detail pane and the task's history;
    - does not count on a request not merged. The task waits for a review that names its head;
    - is never rewritten: the label is computed at read time, and no record is migrated.

    **A new approval must name its head.** `agentbus verdict … approve` with no `--head` is
    refused: "an approval names the head it read: --head $(git rev-parse HEAD)". A reject may
    still omit it. Lines in use today that have no `--head` (foureyes r4), all changed by build
    step 1 in the same PR as the refusal:
    - `mission/conductor.go:595`, the conductor's review challenge, generated in Go: its
      "Answer:" line gains `--head <sha>`, the full sha of the subject
      `mission:<change>/<id>@<sha>`;
    - `skills/agent-bus/SKILL.md:516`, the mission reviewer line;
    - `roles/reviewer-codex.md:51`, the codex reviewer's line;
    - the `verdict -P 12 coder approve` help example (`cmd/agentbus/commands.go:214`);
    - any other `agentbus verdict … approve` line in `skills/`, `roles/` and Go string literals,
      which the guard test below finds.

    **A mission verdict's head is the subject's sha.** For a subject of the form
    `mission:<change>/<id>@<full sha>`, a verdict with no `--head` takes that sha as its head, so
    an approval by a challenge text sent before the upgrade is still accepted, and a mission in
    review never stalls on the change. A `--head` that differs from the subject's sha is refused:
    "the subject names <sha>: --head must match it".

  For a task with a `check`, onboarding §9's evidence rule applies on top.
- **A `merge: false` task:** delivered and approved, as today. With a check, onboarding §9.
- **A person task:** as today, and onboarding §9.4 for one with a check.
- **`plan done`** becomes an exception for a task with no linked work (a step done outside the
  bus). busmon shows it as "recorded by master". It is refused on a task that has linked work:
  "<task> has linked work: its state comes from it". This uses the same guards as onboarding §9.3.
  **One exception (foureyes r3, r4): linked work that cannot be judged.** When every request
  linked to the task is `done` and none carries a recorded commit, nothing can show it merged
  (230 of today's 376 done requests have no commit), so `plan done` is allowed. busmon shows
  "recorded by master: its work has no commit", and the detail pane names the requests. A
  request with a commit, an open request, or an attachment keeps the refusal.
- **A manual done is kept, unless newer linked work shows the task unfinished.** Today derive
  returns `Done` for `fact.Done` before it reads anything else (`derive.go:117`). The new rule:
  - `fact.Done` stands, as today, with its label "recorded by master";
  - it is **overridden** only when the task's linked work shows the task is not finished: a
    linked request still **open**, or a request sent, or an attachment made, **after** the fact
    (`fact.Done` time against the request's `CreatedAt` and the attachment's time). That is a
    rework, and the task's state then comes from that work;
  - the detail pane says "recorded done overridden: newer work <id> is open".

  So the past stays as it is. v0.34's seven tasks recorded "merged (recorded 6d ago)" stay done,
  and gain `Merged` from the backfill where their commit is recorded. An unapproved PR attached
  after a `plan done` is newer than the fact, so the task is "in review", never done.

  Tests:
  - **today's shape:** a request `done` with no `closed_on_merge`, a delivered `commit`, and a
    `fact.Done` stays done, and the backfill writes `Merged`;
  - the same task with a newer open rework request is not done;
  - `Merged` is written for a `done` request whose commit is delivered by squash, and not for one
    whose commit is not delivered;
  - `plan done`, then `plan attach` of an open, unapproved PR, gives "in review". Once that PR is
    merged and approved at its head, the task is done;
  - a fixture of v0.34's board and facts keeps 8/11 before any attachment.

So "merged" is a fact the dispatcher writes, for requests in review as today and for requests
already done (`Merged`). No one records it by hand any more.

**As built (step 1c-2, master's answer of 2026-11-29 to coder's question).** Which verdicts count
for a task's linked request: a request's reviews here carry the step's subject, not the request's
name (request `plan-lifecycle-1` was reviewed as `plan-lifecycle-1a`, `-1b`, `-1c1`). So:
- **an approve counts when its head equals the request's merged head** (`Merged.head` or
  `closed_on_merge.head`), on any subject, as the merge queue matches approvals by head. The
  verdicts at that head roll up as `bus.RollUp` does: the newest decides, a reject at that head
  wins;
- **a verdict at another head does not count.** An approval at another head on the request's own
  subjects reads "approved, head changed";
- **a headless (legacy) approval counts only on the request's own subjects** (its task name, its
  PR's `pr-<n>` and `pr:<n>`), and only once the request is merged, labelled "approval names no
  head".

The rule (and `plan done`'s refusal) applies to work found by provenance or attachment (§A1 rules 1
and 2). A task found by its `board` field or its id (rule 3) keeps today's derivation and its
manual `plan done`, so an old plan reads as before. A PR attached by hand reads "in review" until
the merge queue's judgement of attached PRs is built.

## A3. Unplanned work

**What counts as unplanned:** work that merged into the base while the plan was active, and that
belongs to no task:
- **requests closed on merge** whose provenance is not `plan:<a task of the plan>` and that are
  not attached;
- **off-bus PRs** (the person's answer to the follow-up, ask 1795852308652-0): PRs merged into
  the delivery base (`[delivery] base`, `dev` here) since the plan's load that no request
  references, tagged "off-bus" (a hotfix, the person's own). No git history is parsed. They come
  from the **forge reader the merge-queue pass already runs** for ci-loop
  (`internal/dispatchsvc/mergequeuechore.go:361`, `mergequeue/forge.go`):
  - `mergequeue.ReadGitHubMerged(ctx, dir, env, base, since)` is new, beside `ReadGitHub`, and
    run the same way: the same hardened env, `gh` from env's PATH, no token read, the call
    bounded by `mergeQueueCall`, free text through `cleanText`. It runs `gh pr list --state
    merged --base <base> --search "merged:>=<since>" --json
    number,title,url,headRefName,headRefOid,mergeCommit,mergedAt --limit 1000`. A list of exactly
    the limit is `ErrIncomplete`;
  - it runs in the same pass, after `ReadGitHub`, only when the forge is GitHub with `gh`
    (`case f.Kind == forge.GitHub && c.hasGH(env)`) and a plan is loaded. GitLab and Bitbucket
    get their reader with ci-loop's roadmap step (ci-loop §8 Q7), behind the same function
    shape;
  - **referenced by a request** means any of: the PR number in a request's `Merged.pr` or a
    merge-queue item seen for its branch; the PR's `headRefName` equal to a request's branch; its
    `headRefOid` or merge commit equal to a request's recorded `Commit`. A PR referenced is never
    off-bus;
  - **a failed or cut read** keeps the previous off-bus items, never a partial list read as
    whole, as the merge queue does;
  - **no forge reader** (a local forge, GitLab or Bitbucket today, or `gh` missing): the board
    only, and the section's header carries one line: "off-bus PRs not read: no forge reader for
    <forge>";
- excluding PRs master marked `plan ignore` (notes, a release, a hotfix).

**Where it is kept:** the dispatcher's merge-queue pass writes `{p}:plan:unplanned`, a hash keyed
`pr:<n>` or `req:<task>`, with title, head, merged time and source. It is a fenced write, and the
kind `plan:unplanned` is in `aclDispatcherOnly`. A new load drops it, as it drops
`plan:ignore`.

**The Plan tab's UNPLANNED section** lists them, newest first (§B, the mock-ups). Each item takes
three actions:
- **`a` attach** to a task of the plan, chosen from a picker. It runs `agentbus plan attach
  <task> <item>`, which writes the fact `attached` on the task. A merge task attached to a merged,
  approved PR is then done by §A2.
- **`n` add to the next plan.** It runs `agentbus plan next add <item>`, which appends to
  `{p}:plan:next`, a list (record) that the release draft reads (§A4). The current plan's file
  does not change: a file changes only through a draft and the person's yes.
- **`x` not plan work.** It runs `plan ignore <pr>`, as today.

**Who sorts (Q4):** the person in busmon, and master by the CLI.
- Every sort is a record: `who`, `at` (Redis `TIME`) and `reason` (required from master's CLI,
  optional in busmon), kept on the item in `{p}:plan:unplanned` once sorted, so the detail pane
  shows "attached by master 2h ago: <reason>".
- **Undo from busmon:** `z` (busmon's undo key, as in Activity, `keys.go:269`) on a sorted item (`d` shows sorted items, as it shows done rows)
  reverses it: `plan attach --undo`, `plan next drop`, `plan ignore --undo`. The undo is recorded
  the same way.
- **Master never overrides the person:** a sort by master on an item the person sorted, or
  undid, is refused: "the person sorted <item>: only busmon changes it". The person may change
  master's.
- **`n` feeds only the next draft**, never the active plan; its adoption stays the typed yes (§A4).

**The first pass lists a backlog.** Every request merged during the active plan with no
provenance (all of today's), and matching no task by `board` or id, is unplanned. That is the
intent: it is how `wip-limit-step1` and the work behind v0.34's three open tasks surface, so the
person attaches it. It is not a bug.

## A4. At each release, a draft of the next plan

- **When:** a minor release tag `vX.Y.0` closes plan `vX.Y` (busmon already maps them,
  `releases.go:109`, `planOfTag`). The release checklist gains one step for docs: it publishes
  the **release recap** (the tasks shipped, and the work done off the plan) as a report to the
  architect, the drafter (Q1), which wakes it to "draft v(X.Y+1)". Docs never edits the plan.
- **What the draft holds:**
  - the tasks of the current plan not done, carried with their ids (onboarding §8.6), and the
    recap's off-plan work in the question's context;
  - the first items of `NEXT-DIRECTIONS.md`, when the file exists;
  - the `{p}:plan:next` items, each turned into a task;
  - the unplanned items not yet sorted, listed in the question's context, not as tasks. The
    person sorts them with `a`, `+` or `x`.
- **How:** the same flow as `agentbus init`. The drafter commits the file, runs `plan draft`
  (onboarding §8.1), and the person's typed `yes` adopts it (`TypedApproval`, onboarding §8.4).
  On that yes master runs the load, and only that load works (onboarding §8.5). Nothing else is
  new.
- **`plan load` becomes internal** (Q2). It takes no path: `plan load` (or `plan load <qid>`,
  the draft's id) loads only the recorded draft the person approved. The
  onboarding rule "a plan with `checks: required` is loaded only as a draft" widens to every plan.
  `plan load <path>@<commit>`, the old form, is refused with a migration error: "plans are
  adopted through a draft and the person's yes: agentbus plan draft <path>@<commit>, then
  plan load". There is no bypass flag. The recovery path for a file written by hand is `plan
  draft` itself (onboarding §8.1): the same banner, diff and typed yes.
- **`plan draft --from <file>`** is an alias of `plan draft <file>@HEAD` (follow-up, ask
  1795852308652-0). It is refused when the file has uncommitted changes: "<path> has uncommitted
  changes: commit it on any branch, then run plan draft again". Any branch is accepted, and the
  commit need not be pushed. The draft records the path, the full commit SHA and the file's
  blob hash (`git rev-parse <commit>:<path>`). `plan load` re-reads that blob at that commit and
  refuses when it differs, on top of onboarding §8.5's checks. No copy of the bytes goes to
  Redis. The active v0.34 stays loaded until v0.35's
  draft is adopted.

## A5. The stale warning, only as a safety net

The health check `plan-stale` (warn, never fail) replaces `plan-drift` and the 7-day label (Q3).
`plan-drift` is removed with its help and goldens. It has no registry key in `config/keys.go`, so
there is none to deprecate; `agentbus health` names a removed check once, "plan-drift: replaced by
plan-stale", for one release.
It warns in exactly two cases:
- **a plan is loaded with no open task**: every task done, or none waiting, in hand or upcoming,
  for longer than `plan.stale_after` (default 24 h, in `config/keys.go`), and no draft recorded;
- **a release was tagged without a next draft**: a tag `vX.Y.0` newer than the plan's load that
  closes the loaded plan, with no draft recorded `plan.stale_after` after the tag (the
  person's "N days": the setting, 24 h by default, is how many). The tags are read from the
  checkout, as `releases.go` reads them.

It wakes master once per episode (as `plan-drift` does today, `PlanDriftWakes`), with a fixed line:
"plan v0.34 has no open task: ask the drafter for the next plan". The unplanned work of §A3 is no
longer an alarm. It is a section the person sorts.

## A6. A task for the person shows the command to run (idea i18)

- **`command`** is an additive plan field: one line of at most 200 characters, valid only on a
  `person` task. It holds the exact command, for example `agentbus migrate solana`. The detail
  pane (§B4), the task page, `plan show` and `summary`'s Plan line show it as "Run: …", in
  monospace.
- **A wait on the person that the plan did not write** gets a command derived from its state:
  - **a merge waiting:** `gh pr merge <n>` on GitHub (the project's `[delivery]` forge), with the
    project's merge method when one is set. Other forges get the PR's URL;
  - **an ask waiting:** "answer in busmon: For you, ask <id>", and the equivalent `agentbus answer
    <id> <question> --choice <label>`;
  - **anything else:** no command, and no "talk to master" either.

  `plan.PersonCommand(row, forge)` is the one function.
- i18 is set to `started` by this spec's build, and to `done` with the build of §A6.

# Part B. The Plan tab redone

The tab draws what Part A derives. It reuses the fine-rendering bars (`internal/finedraw`:
`ThinBar`, `Bar`) and `plan/derive.go`'s rows. It uses three of busmon's existing roles and plain
text (§B2.1), so no new colour is introduced.

r6 rewrites §B2, §B3 and §B5-§B9 and step 6's tests, from the person's readability directive of
2026-12-01 (`agent-bus-monitor-doc/directive-archi-plan-lisibilite.md` §1-§9). §B1 and §B4 keep
their rules; §B4 names states in words instead of glyphs.

r7 adds §B10, from the person's Plan matrix directive of 2026-12-13. Where §B2-§B9 and §B10
disagree, §B10 wins; §B10.0 lists each r6 part, its state on dev and what r7 does with it.

## B1. A group's state comes from its tasks

`plan.GroupState(rows)` is the one rule, checked in this order:

1. every task is done: **done**;
2. any task waits for the person: **for you**;
3. any task is blocked: **blocked**;
4. any task is in hand (`InHand`), or some are done and some are not: **in progress**;
5. otherwise: **todo**.

So a group with 2 of 3 done is "in progress", never "not started". Today's `planGroupState`
(`cmd/busmon/plan_r2.go:255`) is replaced by this rule.

## B2. Rows

### B2.1 The colour rule

The person's words: "minimum de couleur, pro mais pas sapin de Noël". The tab uses three roles,
and plain text for everything else:

| Role | Used for, and nothing else |
|---|---|
| `RoleAccent` | the selected row's mark (`▶`) and the active tab |
| `RoleOK` | the word `ready` |
| `RoleMuted` / `RoleDim` | waiting rows, bar tracks, hints, the key bar, separators, the prio column |

- Group titles are **bold** plain text, never coloured.
- Bars: filled cells in plain text, the track dim. The Plan tab stops using `planBarRole`'s
  per-state colours (it stays for the views that still call it).
- No per-agent colour: the agent column is plain text.
- `in progress`, `in review`, `approved` and `done` are plain words. `blocked` is **bold**.
- **The one exception (Q7):** `RoleAttention` on what waits on the person, which is the word
  `for you` and the timeline's wait line (§B7). §C.1 Q6 already puts that line in the warning
  colour.
- A palette test enforces the rule (step 6).

This replaces r5's five coloured glyphs (`○ ◐ ● ⊘ !`). The state column comes back, as the person
approved in the 2026-12-01 mock-up.

### B2.2 Columns

From left to right: the selection mark, **step**, **task**, **agent**, **state**, then **prio**
when the plan has any non-normal priority.

- **Step**, at most 4 cells, derived in busmon from the title, with no change to the plan file
  (`planStepTitle(title, groupTitle) (step, title string)`):
  1. if the title matches `(?i)^(.+?)\s+step\s+(\S+?):\s*(.+)$`, the step is group 2 and the
     title shown is group 3 (`Merge-ready step 1b: stale …` gives `1b`, `stale …`);
  2. else, if the title starts with the group's title followed by `:`, that prefix is stripped
     and the step is blank;
  3. else, the title is shown as it is, with a blank step.

  A step longer than 4 cells is clipped with `…`. The drafter's skill (§A4) is told to write
  titles without the group's name, as `step <n>: <subject>`. An optional additive `step` field is
  left for later, if the pattern proves fragile.
- **Task**: the subject only, so the title gets its width back. It is clipped with `…` only when
  it is still too long.
- **Agent**: the owner's role name as stored (`architect`, `coder`, `coder2`), plain. A person
  task shows `you`.
- **State**: one word, or two, replacing `planStateWord` on this tab only (`planStateWord` keeps
  serving the Board and Work views):
  - `ready`: upcoming with no open dependency (`WaitingOn` empty). It is the only green on screen.
  - `waits <dep>`: upcoming with an open dependency. `<dep>` is the dependency's step when that
    task is in the same group and has a step. Across groups it is `<group id>:<step>`, the id
    clipped to 8 cells. With no step, it is the task id, clipped to 12. With several open
    dependencies, the first one in file order is named, then `+N`. The whole row is muted.
  - `in progress`, `in review`, `approved`, `answered`, `blocked` (bold), `for you` (§B2.1's
    exception), `done`, and `unknown` (muted, when a read failed: §B6's unknown-only case is
    unchanged).
- **Prio**: a dim `high` or `low` in its own column, shown only when some task of the plan has a
  non-normal priority (`planR2Cols.prio`, today's rule). The `↑`/`↓` before the title go away,
  and with them the reading of `↓` as a dependency arrow.
- **The dependency chain**: a waiting row whose first open dependency is in the same group and
  drawn above it gets a tree connector before its title. It is `├─` inside a run of such rows,
  and `└─` on the run's last row. There is one level only, with no nested indent. Without UTF-8
  (`drawCaps().Mode`), it is `|-` and `` `- ``. This replaces the `‖` glyph and r5's extra
  `↳ waits on …` line, so every task keeps one line.
- Done rows stay folded (`DONE 9  d shows`), and the UNPLANNED section is unchanged (§A3).

### B2.3 Order

Inside a group, and inside each section of a plan with no groups:

1. in hand (in progress, in review, answered), then for you, then blocked;
2. ready, by priority (high, normal, low), then file order;
3. waiting, in dependency order (a task always after every task it waits on that is drawn in the
   same list), then file order. The plan has no cycles (`plan.Validate` refuses one), so the order
   is a stable topological sort over the file order.

A low priority never puts a ready task below a task that waits on it. This fixes Concierge: step
1 (low, ready) is drawn before step 2 (low, waiting on step 1). Today's `planSections` puts
`waits` before `low` in LATER (`cmd/busmon/planboard.go:68`).

**For a plan with no groups**, the sections keep their names, and the same rule decides who goes
where:
- NOW is rule 1;
- APPROVED is unchanged;
- NEXT is rule 2, low priority included (sorted last);
- LATER is rule 3, then unknown;
- DONE comes last.

A low-priority ready task therefore moves from LATER to the end of NEXT.

Groups keep `planGroupsOf`'s order: for you first, then in hand, then the rest, with finished
groups last.

## B3. Progress at one shared scale; the group header

- **The plan header**, two lines:
  - `v0.36 ━━━━━━━━╌╌╌╌ 10/25`, drawn by `finedraw.ThinBar`, with the filled cells in plain text
    and the track dim (§B2.1);
  - `9 ready · 1 in progress · 1 for you · Next: 1b → coder2`. The counts are of `ready`,
    `InHand` and person-waiting rows. `ready` and `for you` are always shown, even at 0, because
    `0 for you` says nothing waits on the person (the person's mock-up). `in progress` is left out at
    0. The Next part is
    §B6.
- **The group header** is one line:

  ```
  ▼ <title, bold>  <bar>  done/total  → <next fact>
  ```

  - **The bar** uses one scale for every group: every group gets the same cells per task, so a
    3-task group's bar is shorter than an 11-task one and the bars compare at a glance. The scale
    is `floor(barWidth / largest group's task count)`, at least 1 cell per task. A group too big
    for the width is clipped with `…`.
  - **The next fact** is the first of these that applies, in this order:
    1. `for you: <step or id> <title, clipped>`;
    2. `<step> in progress (<agent>)`, for the first in-hand row in §B2.3's order, never a
       blocked row (a blocked task does not name its group's next fact; a ready one beside it
       does, master's ruling on 6a);
    3. `<step> ready (<agent>)` for the first ready row in §B2.3's order, or `N ready` when
       the ready rows have several agents;
    4. `waits <group id>:<step>` for a group whose every open row waits on another group;
    5. `done <date>` for a finished group: the newest done fact's local date, `2006-01-02`.

    With no step, the task id is used. The fact is dropped first when the line is too narrow, and
    at 80 columns it is shortened to `→ 1b ready`.
- **Folding.** The fact makes a folded group still useful, so groups fold:
  - the header is a selectable item; `enter` on it folds or unfolds that group (`▶` folded, `▼`
    open);
  - `c` folds every group, or unfolds every group when all are folded;
  - every group starts open, except a finished group, which starts folded;
  - the fold state is per session, in busmon's memory only, never persisted.

## B4. The detail pane

The Releases column goes. From 160 columns (§B7), the right pane shows the selected task; below
160 columns, `enter` opens the task's page, which holds the same fields:

- the step, id and title;
- **State:** the derived state in words, with its reason ("approved at 1ca5d19, waits for your
  merge");
- **Owner** and **PR** (a link);
- **Spec:** the task's `spec` field, an additive path to a spec file, as a link;
- **Check:** the acceptance check, and its evidence: "exit 0 at <sha> (reviewer)", or "not run
  yet";
- **Deps:** the `after` list, each with its state word;
- **Unblocks:** the tasks that wait on this one, with their steps;
- **Last:** the newest event about the task, with its age (request, verdict, merge, ask);
- **Run:** the command (§A6), when the task waits on the person.

## B5. Releases move to the header

- The frame's right side holds a compact **selector**, `v0.36 ▾`.
- **`V`** (today's key, now an overlay; its help text changes with it) opens the release list,
  one line per entry:
  - the next release, with its decided ideas;
  - the current plan;
  - the **5 latest** past releases, one per line, newest first;
  - older releases grouped by month, one line each ("Oct 2026: v0.21, v0.20, …"). `enter` on a
    month line opens that month's releases, one per line, in place; `esc` closes it.
- **The task count**, `9/11`, is shown where a plan file exists (`docs/plans/vX.Y.json`,
  `releases.go`'s reader). Where none exists, a dim `–` is shown, never `0`. Counting the PRs
  merged between two tags is out of scope.
- Choosing a past release shows its plan file, read-only, from the checkout (`releases.go`'s
  reader, unchanged). `esc` returns to the active plan.
- There is no `H` key here: `H` is the global History.

## B6. The Next line

The plan header's second line ends with the next task that can start: `Next: <step or id> →
<owner>`.
- **The next task** is `plan.NextFree(rows)`: the first `Upcoming` row with an empty
  `WaitingOn`, so none of its `after` tasks is still open. Which row is first is Q8. The
  recommendation is §B2.3's ready order: priority, then file order.
- With none free, the line reads `Next: none free (<first upcoming> waits on <its first open
  dep>)`.
- **`plan.NowNext` is unchanged** (status-summary §3.2: today's `planInHand`, the first
  upcoming row in file order, deps not read). It keeps feeding the idle view. `NextFree` is a
  second function for a second question. A test fixes the difference: with the first upcoming row
  waiting on an open task, `NowNext` returns it, and `NextFree` returns the next free row, or
  none.
- What waits on the person is the header's `N for you` count. Its command is in the selected
  row's detail (§B4), and the first one is in the bottom strip when nothing else is selected
  (§B7).

## B7. Responsive tiers, the bottom strip, the filter

| Width | Layout |
|---|---|
| under 120 (80 is a golden) | the list alone, with the bottom strip; the agent column clipped to 7 cells, the header's fact shortened (§B3), and the key bar trimmed in this order of keeping: `enter`, `f`, `c`, `V` |
| 120 to 159 | the list at full width, with the bottom strip |
| 160 and wider | the list on the left, and §B4's detail pane with the mini timeline on the right; no strip |

r5 put the detail pane at 120 columns. A list of about 48 % cannot hold step, task, agent and
state without clipping the titles again, which is the problem this revision fixes. So between
120 and 159 the list keeps the full width, as today's tab does.

**The bottom strip**, below 160 columns, has two lines under a dim separator:
1. the selected row's facts: `1b · coder2 · ready · unblocks 2 → 3`. That is the step, the
   agent, the state, then the chain of same-group tasks waiting on it, by step (`unblocks 2, 4`
   when it branches, the longest chain first, at most 4 named, then `+N`). A selected group
   header shows its next fact. A selected UNPLANNED item shows its PR and branch;
2. the keys (§B9).

**The mini timeline** (Q6), from 160 columns, is the selected task's events as a list, **newest
at the bottom**, one per line, each with its relative age. It follows the selection. It reads
from the facts derive already reads, in this order of kinds:
- `◦` requested, `●` accepted, `◇` PR opened;
- `◐` review asked, then `✓` or `✗` per verdict, with the reviewer;
- `!` waiting on the person, with how long ("20h"), in `RoleAttention` (§B2.1's exception);
- CI red or green (`MergeItem.CIRed`), in words;
- `■` merged, `●` done.

Every line but the wait is plain text, with the age dim. When the events do not fit the pane's
height, the oldest go first, behind a line "… N earlier". The plan's progress stays in the header
bar; progress per day belongs to History, not here.

**The filter.** `f` is busmon's global filter key (`ActFilter`, `keys.go:273`). On the Plan tab
it filters the Plan list with Activity's syntax: `@agent` and words, matched case-insensitively
against the step, id and title. Plan adds the word `ready`. Examples: `f ready`, `f @coder2`,
`f @coder ready`, where the terms are ANDed. The filter works like this:
- it is per tab, not shared with Activity;
- a group with no matching row is hidden; the plan header's counts stay those of the whole plan;
- the frame title shows it (`Plan · filter: @coder2 ready`);
- `esc` clears it.

`@coder` matches the role `coder` exactly, not `coder2`.

## B8. Mock-ups (goldens at 80x34, 120x40, 160x45)

These are illustrative. The goldens, built from step 6's fixture, are the reference.

120 columns: the list at full width, the strip at the bottom, the releases in the `V` overlay.

```
 1 Activity  2 Board  3 Work  [4 Plan]                                                                    v0.36 ▾
 v0.36   ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━  0/25
         9 ready · 0 for you · Next: 1b → coder2

 ▼ Merge queue and merge-ready  ────────────  0/4  → 1b ready (coder2)
     #    task                                                       agent      state      prio
 ▶   1b   stale and rewritten approvals, branch and subject          coder2     ready
          output: sections, dropped summary, conflict (i30)          architect  ready
     2    ├─ popup row and busmon detail, goldens 80/120             coder2     waits 1b
     3    └─ m and p, TypedMergeApproval, merge approved             coder2     waits 2
 ▼ Plan lifecycle               ────────────  0/4  → 2 ready (coder2)
     2    unplanned work, plan next add, the sort records            coder2     ready
     3    ├─ release draft and internal load                         coder2     waits 2
     5    ├─ a person task's command                                 coder2     waits 3
     6    └─ the Plan tab (rows, detail, releases, timeline)         coder      waits 5
 ▼ Concierge                    ──────        0/2  → 1 ready (coder)
     1    role, skill, host project, ACL user, person kinds          coder      ready      low
     2    └─ busmon window (Ctrl+Space, conversation)                coder      waits 1    low
 ▶ Cleaning up agents           ────────────  0/4  → 5 ready (coder)
 ▶ Code intelligence            ────────────  0/4  → 1h ready (coder2)
 ▶ Resource limits              ──────        0/2  → 2 ready
 ▶ busmon polish                ──────        0/2  → spec ready (architect)

 UNPLANNED  2 merged, not in the plan
   #835 busmon: the Kanban's column rules (coder)
 ────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
 1b · coder2 · ready · unblocks 2 → 3
 enter page  + - priority  d done  f filter (@agent, ready)  c fold all  V releases
```

80 columns: the same columns, with the agent clipped to 7 cells, the fact shortened and the key
bar trimmed.

```
 v0.36   ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━  0/25
         9 ready · 0 for you · Next: 1b → coder2

 ▼ Merge queue and merge-ready  ────────────  0/4  → 1b ready
 ▶   1b   stale and rewritten approvals, branch and s…  coder2   ready
     2    ├─ popup row and busmon detail, goldens 80/…  coder2   waits 1b
     3    └─ m and p, TypedMergeApproval, merge appro…  coder2   waits 2
 ▼ Concierge                    ──────        0/2  → 1 ready
     1    role, skill, host project, ACL user, pers…  coder    ready     low
     2    └─ busmon window (Ctrl+Space, conversati…   coder    waits 1   low
 ▶ Cleaning up agents           ────────────  0/4  → 5 ready
 ──────────────────────────────────────────────────────────────────────────────
 1b · coder2 · ready · unblocks 2 → 3
 enter page  f filter  c fold all  V releases
```

160 columns: the list on the left, and the detail with its timeline on the right. There is no
strip.

```
 v0.36   ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━  0/25  │ 1b  merge-ready-1b
         9 ready · 0 for you · Next: 1b → coder2             │     stale and rewritten approvals, branch and subject
                                                             │
 ▼ Merge queue and merge-ready  ──────  0/4  → 1b ready      │ State     ready: no open dependency
     #    task                          agent      state     │ Owner     coder2          PR  none yet
 ▶   1b   stale and rewritten approva…  coder2     ready     │ Spec      2026-11-29-merge-ready-design.md
          output: sections, dropped s…  architect  ready     │ Check     not run yet
     2    ├─ popup row and busmon det…  coder2     waits 1b  │ Deps      none
     3    └─ m and p, TypedMergeAppro…  coder2     waits 2   │ Unblocks  2 → 3
 ▼ Concierge                    ───     0/2  → 1 ready       │ Last      requested by master, 2h ago
     1    role, skill, host project…    coder      ready  low│
     2    └─ busmon window (Ctrl+Sp…    coder      waits 1 low│ Timeline  (this task)
 ▶ Cleaning up agents           ──────  0/4  → 5 ready       │ ◦ requested by master            2h
                                                             │
 enter page  + - priority  d done  f filter  c fold all  V releases
```

## B9. Keys

Checked against `cmd/busmon/keys.go` and its bindings in the Plan panel:

| Key | In the Plan panel | Check |
|---|---|---|
| `enter` | the task's page; on a group header, fold or unfold it | `ActOpen`, existing |
| `c` | fold every group, or unfold them all when all are folded | new, Plan panel only. The one other `c` is the ntfy page's (`keys.go:474`, `ActShowCode`, a page binding). |
| `f` | filter the Plan list (§B7) | `ActFilter`, scoped to the tab |
| `+` `-` | the person's priority on a task row (`ActPriorityUp`); onboarding §12 relies on them | unchanged |
| `d` | show or fold the done rows | unchanged |
| `D` | the active plan or the draft | unchanged |
| `V` | the releases overlay (§B5); its help text changes from "column" to "overlay" | existing key |
| `a` `n` `x` | act on an UNPLANNED item, nothing on a task row (§A3) | unchanged |
| `z` | undo the selected sorted item's sort (§A3), Plan panel only | unchanged |

Rejected from the mock-up:
- `a` as an agent filter, because `a` is §A3's attach; `f @agent` does it;
- `z` to collapse all, because `z` is §A3's undo;
- `H` for the release history, because `H` is the global History.

The key test checks every binding of this table in the Plan panel, and that `c` and the Plan
`f` scope do nothing in Activity.

## B10. r7: the groups × stages matrix

Source: the person's directive of 2026-12-13, validated with the words "Oui c'est beaucoup mieux, je
valide tes choix" (`agent-bus-monitor-doc/directive-master-plan-matrix.md`, relayed by master in
cmd 1797163862364-0). The mock-up is option B, `agent-bus-monitor-doc/maquette-plan.html` (the copy
the directive names, `/mnt/project-files/plan/maquette-plan.html`, does not exist on this host). The
person's verdict on the v0.37 tab: "doesn't work, not intuitive, unreadable".

r7 keeps §B1, §B2.1 (the colour rule), the state and priority columns, §B2.3's order *inside a
tree level*, §B4's fields, §B5's overlay, §B6, §B7's filter and the palette and monochrome tests.
It replaces §B2.2's step rule, §B3's group header and fold, §B7's tiers and strip, §B8's mock-ups and
the drawer's own renderer. Where an older section and §B10 disagree, §B10 wins.

Base: origin/dev `8af6d9bc`. Every file:line below is at that sha.

**Amended 2026-12-13** by board-plan-spec (`2026-12-13-board-plan-refinements-design.md` §6): For you
is an overlay column, not a stage; blocked always drawn; the bar holds seven stages; five width tiers;
Impact across groups; the stuck line is that note's `diagnose` (§5). Its PRs D, E and F replace steps
7 to 10 below. That note wins where they differ.

### B10.0 What of r6 (the 2026-12-01 directive) is already merged

Built from the search `git log --oneline origin/dev | grep -i -E 'plan-lifecycle-6|plan tab|busmon-agy-p2'`
at `8af6d9bc`, and each hit read in its operator note (`docs/operator-notes.d/plan-lifecycle-6*.md`).

| r6 part | State at `8af6d9bc` | Where | r7 |
|---|---|---|---|
| §B1 `GroupState` | merged, #1015 (6a) | `plan.GroupState` | kept |
| §B2.1 three colours, palette rule | merged, #1015; the frame's own role `RolePlan`, #1082 | `plan_rows.go:124` `planTabWord` | kept |
| §B2.2 step from the title (regex) | merged, #1015 | `plan_rows.go:31` `planStepTitle` | **replaced** by §B10.4; the prefix strip stays |
| §B2.2 prio column | merged, then changed to an arrow after the state word, #1083 | `plan_rows.go:332` `planPrioArrow` | kept as #1083 built it |
| §B2.2 `waits <dep>`, `├─ └─` one level | merged, #1015 | `plan_rows.go:225` `planTabRows` | **replaced** by the tree of §B10.2 (several levels) |
| §B2.3 order | merged, #1015 | `plan_rows.go:172` `planTabOrder` | kept for roots and siblings (§B10.2) |
| §B3 plan header (`ThinBar`, `N ready · N for you · Next`) | merged, #1015 | `plan_tab.go:116` `planHeaderLines` | **replaced** by §B10.1 |
| §B3 group header with a next fact | merged, #1015 | `plan_rows.go:480` `planGroupHeader`, `:386` `planGroupFact` | **replaced** by the matrix row (§B10.2) |
| §B3 fold: `enter` on a header, fold-all | merged, #1015; fold-all is `space`, not `c`, since the chat took `c` | `keys.go:290` `ActPlanFoldAll`, `plan_tab.go:645` | `enter`-fold **removed**; `space` kept as "expand all" (§B10.7) |
| §B4 detail fields, Spec, Unblocks, Last | merged, #1021 (6b) | `plan.go:377` `planTaskDetail` | kept, on the task page |
| §B5 releases: 5 latest, months, `–` | merged as a **column**, #1021 | `releases.go:148` `releaseItemsOf` | the list kept, moved into the `V` overlay (§B10.6) |
| §B5 selector `v0.36 ▾`, `V` as overlay | **not built**: `V` still toggles the column | `keys.go:325`, `releases.go:279` `releasesShown` | built in step 10 |
| §B6 Next line | merged, #1015 | `plan_tab.go:167` `planNextText` | dropped from the header (§B10.1); `NextFree` stays for the idle view |
| §B7 bottom strip | merged, #1015 | `plan_tab.go:247` `planStripFacts` | **replaced** by §B10.3 |
| §B7 timeline from 160 columns | merged, #1021 | `plan_tab.go:544` `planStripTimeline` | kept on the task page only (§B10.3) |
| §B7 filter `f` | merged, #1015 | `plan_tab.go:62` `parsePlanFilter` | kept |
| §A3 UNPLANNED section, `a n x z` | merged, #1028 (6c) | `plan_unplanned.go` | kept, below the matrix |
| §B8 goldens | merged under other names: `plan-80x24`, `-100x30`, `-140x40`, `-140x60`, `-160x45`, dark and light | `cmd/busmon/testdata/golden/plan-*` | replaced by §B10.8's family |
| the drawer `p`/`P` (NOW, NEXT, LATER, DONE) | merged long before r6 (home-inbox-drawer) | `planboard.go:110` `planBoardOf`, called at `tea_reader.go:638` | **deleted** (§B10.5) |

So nothing of the person's list is built twice: the selector, the overlay form of `V`, the tree,
the matrix, the header and the shared renderer are new; the rest is reused as it stands.

### B10.1 The header: three lines

1. **The segmented bar.** One bar for the release, `finedraw`'s cells, **scaled** to the bar's width:
   each stage gets cells in proportion to its count, at least 1 cell for a stage that holds a task,
   the cells summing to the bar's width (largest remainders take the cells left over). The stages are
   in this order, **the bar's order**, which the matrix's columns follow too: `█` merged, `▓`
   merge queue, `▒` review, `░` in progress, `?` for you, `×` blocked, `·` ready, `─` waiting. Then
   `N/M merged` in bold, then the legend with each count (`█ 0 merged  ▓ 0 merge  ▒ 6 review …`).
   Filled cells plain, waiting cells dim, `?` in `RoleAttention` (§B2.1's one exception). No weighted
   percentage. Without UTF-8 (`drawCaps().Mode`) the glyphs are `# = + - ? x . _`.
2. **The stuck line** (§B10.9): one sentence, computed, never an agent's prose.
3. **The For you line.** When some task is `for you`: in `RoleAttention`, `For you · N question(s):
   <group short> <step> asks <title, clipped> · enter opens it`: `enter` on that task opens its
   page, where the answer is given (`s` starts it with master, `keys.go:449`, or the ask's row answers
   it). Else `For you` in bold, then dim:
   `nothing · no open question in this plan; <the stuck line's subject> waits on <who>, not you`, where
   `<who>` is what the stuck line names (the reviewers, the merge queue), or `nothing · no open
   question in this plan` alone in the moving case.

The legend's counts, the column headers' counts (§B10.2) and the rows are one computation: the
stage of each row (§B10.5's resolver), counted once. A test asserts they are equal (§B10.8). The
bar is drawn from those counts, so its test checks the drawing rule: the stage order, at least one
cell for each stage that holds a task, none for an empty one, and a total equal to the bar's width.

### B10.2 The matrix

- **The column header line**: the stage names with their counts, in the bar's order (§B10.1):
  `merged N · merge N · review N · working N · for you N · blocked N · ready N · waits N`. Labels
  dim, the word `ready` in `RoleOK`, and the stage the stuck line names in bold. The directive's
  §2.2 listed no blocked column, but its bar and its resolver have a blocked stage (§B10.5), so a
  blocked task would have no cell. **The blocked column is drawn only while some task of the plan is
  blocked**. With none blocked it is absent and its count is 0, so the counters test holds both
  ways. It is not the Board's column order (For you, In progress, Review, Merge, Blocked): it is the
  bar's.
- **One row per group**: `▶` folded or `▼` open, the group's title in bold (clipped with `…`), a
  10-cell mini bar (§B10.1's glyphs and scaling rule, the group's own tasks), then one cell per stage listing the
  **step numbers** of the group's tasks in that stage:
  - the review cell adds its oldest age, `1 2 3  11h`, the age bold at 8h or more (the age is the
    oldest open gate's, `nowReview.WaitsAt`, `now_model.go:92`; with no gate, the request's review
    time);
  - the waits cell groups each waiting task with what it waits on: `5 6 7←3 8←4 9←7`. A dependency in
    the same group is its step; in another group it is `<group short>:<step>`, the short name the
    group's id clipped to 8 cells;
  - the merged cell lists steps too; a finished group's row reads `all merged <date>` in that cell;
  - an empty cell is a dim `·`;
  - a cell longer than its width ends with `+N`.
- **Which group is open.** The group holding the selected task is open (`▼`), its tasks listed under
  its row; every other group is folded (`▶`). There is no fold state: moving the selection opens its
  group and folds the one it left. `space` opens every group, and `space` again returns to this
  rule (§B10.7).
- **An open group's rows** keep r6's columns: mark, step, task, agent, state, the prio arrow (#1083).
  They are drawn in **tree order**:
  - a group's roots (tasks with no open dependency inside the group) sorted by §B2.3's order;
  - each followed by its in-group dependents, depth first, siblings in the same order;
  - connectors `├─ └─ │` at every level, several levels allowed, ASCII `|- \`- |` without UTF-8;
  - a task with several in-group dependencies hangs under the first in file order; its other
    dependencies show in its state word (`waits 3 +1`).
- **Navigation**: `j k` and the arrows move through the tasks in the order drawn, group after group in
  the matrix's group order (§B2.3's group order, unchanged). Group rows are not selection stops; `j`
  on a group's last task selects the next group's first task in tree order and opens that group.
  `j` on the last group's last task goes on to the UNPLANNED section's first item, which is
  selectable today (6c); `k` from there comes back. With no UNPLANNED item, `j` stays put.
- **Widths**, the stage cells and the title:

  | Width | Group title | Stage cell | Mini bar |
  |---|---|---|---|
  | 160 and wider | 34 | the width left, shared equally, at most 14 | yes |
  | 120 to 159 | 26 | the width left, shared equally (about 11 with 7 columns, 9 with blocked) | yes |
  | under 120 (80 is a golden) | 18 | the count only (`3`), no steps | no |

  A step list longer than its cell ends with `+N`. Between 120 and 159, if a cell would drop below 8
  cells, the matrix uses the under-120 form.

  At every width the task rows keep r6's columns; the 80-column agent clip of §B7 stays.
- The UNPLANNED section (§A3, 6c) is drawn under the matrix, unchanged.

### B10.3 The bottom strip: two lines and the keys

Below the matrix at every width, under a dim rule (r6's detail pane at 160 columns goes; its fields
are on the task page, `enter`, with the timeline):

1. `<group short> · <step>  <full title>  (<source series>)`, where the source series is the title's
   prefix that §B10.4 stopped showing in the row (`Kanban step 4`), absent when the title had none;
2. `<agent> · <state>`, then **why**, by state:
   - review: `waits for <reviewers> Xh, N PRs in its queue · <idle reviewers> idle`, with the queue
     the count of review rows whose open gate names that reviewer;
   - waits: the chain walked to the first task that does not wait, `which waits 7 → 3 is review ·
     reviewer-codex 11h`;
   - ready: `nobody on it · <agent> has N in hand` (N the in-progress and review rows of that agent in
     the plan);
   - merge queue: the merge queue's reason for that PR (`rebase pending`, `CI red`);
   - for you: the command of §A6, as r6's strip had it;
   - then, for every state, `unblocks a, b, c`: the transitive in-group dependents, by step;
3. the keys: r6's line plus `P full screen`, minus `c fold all`.

### B10.4 Step numbers (amends §B2.2's step rule, the person said yes)

- The step shown is the task's **stable position in its group**: a topological order of the
  group's in-group `after` edges, ties broken by file order, numbered from 1. It is computed when the
  plan is read, from the plan file alone, so a state change (an approve, a merge) never changes it.
- The title's own number (`Kanban step 5`, `busmon-future step 4`) is no longer the step. The prefix
  is still stripped from the row (`planStepTitle`'s stripping is kept), and shown as the source series
  in the strip (§B10.3).
- §B2.2's `waits <dep>` names the dependency by this number.

### B10.5 One stage resolver, one renderer

**The stage of a plan row is the Board's placement, not the plan file's state** (directive §3).
`plan.Row.State` comes from derive (Part A); the Board places a Now row from all its records
(`board_model.go:182` `place`), which reads the request, the merge queue (`approvedHead`,
`now_stage.go:50`), the gates, the asks and the plan record. Step 7 adds one function in busmon:

```
planStage(row plan.Row, b boardModel, nm nowModel) planStageOf  // merged, merge, review, working, forYou, blocked, ready, waits
```

It finds the Now rows that carry this task's work, which are:

- the row keyed `task:<Task.Board>` or `plan:<id>` that holds its plan record (`now_model.go:304`);
- the row of every board entry `plan.Links` finds (`plan/links.go:39`: provenance, attached, board,
  id), since a request sent `--plan` under another name is its own Now row.

It then takes the most urgent placement among those rows and their records, by the `boardPlace` enum's
order (`board_model.go:38`), exactly as `place` does inside one row: For you > Blocked > Merge >
Review > In progress > Queued > Other > Done. Off and None place nothing. So a task with one
`placeDone` row and one `placeQueued` row reads from the queued branch: `waits`, its plan row
saying it still waits on a dependency. The map:

| Board placement (`boardPlace`) | Plan stage |
|---|---|
| `placeForYou` | `for you` |
| `placeBlocked` | `blocked` |
| `placeMerge` | `merge queue` |
| `placeReview` | `review · <reviewer>` |
| `placeInProgress` | `in progress` |
| `placeDone` | `merged` |
| `placeQueued`, `placeOff`, `placeOther`, no row | from the plan row: `merged` if `plan.Done`, else `ready` with no open dependency, else `waits` |

Three readings this table fixes, each with a test:

- **An approved PR the person can merge is `for you`, not `merge queue`.** The Board places a
  mergeable merge item in For you (`recordPlace`, `board_model.go:265`: `merge` with `mergeable`),
  because the merge is the person's `m`. One that is not mergeable (rebase pending, CI red) is
  `merge queue`. Directive §3 says "approved PR is merge queue"; the same directive says the state
  comes from the Board's resolver, and that rule wins, so a Plan row never contradicts its Board
  card. The §B10.8 fixture's approved PR is a rebase-pending one, so it renders `merge queue`.
- **A row placed Done is `merged`.** The Board's Done column takes a request closed `done`
  (`recordPlace`, `board_model.go:232`), but only when nothing more urgent sits beside it (below).
- **`upcoming` is never a word.** Ready and waits come from `WaitingOn`; the word is gone from every
  Plan output (the grep test of §B10.8).

**Why the v0.37 tab read `0/34` (problem 1).** It was not six PRs in review. At `8af6d9bc`,
`gh pr view` gives #1090, #1082, #1086, #1093, #1094 and #1098 all MERGED into `dev` (2026-12-10 to
12-12), and `agentbus board` gives their requests `done`. `agentbus plan show` still lists them `in
review · no verdict yet`. The cause is in Part A, not in the tab:
- the requests were sent `--own` (`provenance: "own"`), so `plan.Links` finds them by board name or id,
  not by provenance, and `newWorkLinks` (`plan/linked.go:30`) returns nil for those rules, so
  `deriveLinked`'s merge rule never runs;
- four of the six carry no `merged` and no `closed_on_merge` record (`kanban-2-header-icons`,
  `kanban-3-board-model`, `kanban-4-board-renderer`, `busmon-kanban-spec`): the merge pass records a
  merge only for a request still in `review` (`bus/requestmerged.go:37`), and these were closed `done`
  first.

**r7 does not fix it, and nor does the Board.** Each of those tasks' plan records carries derive's
`in review` (`now_model.go:314`, `plan: r.State`), which `planPlace` places in Review
(`board_model.go:312`). Review beats Done in the `boardPlace` order. That holds whether the plan
record shares the request's Now row (`task:<Task.Board>`) or has its own (`plan:<id>`), since the
resolver takes the most urgent across both. So the Board shows these six in Review today, and
the matrix will too: the Plan and the Board agree, both wrong, until Part A records the merges. r7
needs that Part A fix to show the person a true count. It is not in r7: it is a fenced write. It
is the open point for master in §B10.10.

**One renderer.** `P` (and `p`) show the Plan tab's renderer full screen: the same header, matrix
and strip, taller. The drawer renderer (`planBoardOf`, `planboard.go:110`) and its callers go. The
search was `grep -n 'planBoard(\|planBoardOf(\|planBoardView' cmd/busmon/*.go` at `8af6d9bc`: the one
non-test caller is `tea_reader.go:638` (twice, `:641`); the test callers in `planchantier_test.go`,
`planboard_test.go` and `overlay_capture_test.go` move to the new renderer or go with it.
`planStateWord` (`plan_r2.go:23`) keeps serving the Board and Work views that call it; the Plan
output no longer calls it.

### B10.6 Releases

The Releases column goes from the tab. The frame title's right side holds the selector `v0.37 ▾`
(the closed glyph set's `▼`, as compose does, `tea_compose.go:1184`). `V` opens §B5's overlay: the
next release, the current one, the 5 latest, older ones by month, `–` with no plan file. That list
is `releaseItemsOf` as #1021 built it, drawn in an overlay instead of a column.
`releasesMinWidth` and the column's automatic display go.

### B10.7 Keys (amends §B9)

Checked against `cmd/busmon/keys.go` at `8af6d9bc`:

| Key | In the Plan panel | Existing bindings and the test |
|---|---|---|
| `j k` `↑ ↓` | the next task in tree order, opening its group | the list's global movement; `TestPlanTabKeys` (`plan_tab_test.go:18`) gains the cross-group case |
| `enter` | the task's page (no more fold on a group row: group rows are not selected) | `ActOpen`, existing |
| `space` | every group open, again back to "the selected task's group" | `ActPlanFoldAll`, `keys.go:290`, Plan panel only; help text changes |
| `P` `p` | the Plan view full screen, the same renderer; `esc` returns | `ActPlan`, `keys.go:317`, global; help text changes from "drawer" to "the Plan tab full screen". The page binding `d` of the drawer (`keys.go:467`) goes with the drawer |
| `V` | the releases overlay | `ActReleases`, `keys.go:325`; help text "column" becomes "overlay"; its binding in `PanelReleases` goes with the column |
| `f`, `+ -`, `d`, `D`, `a n x z` | unchanged | unchanged |

`c` is the chat (`keys.go:119`) and stays so. `TestPlanTabKeyTable` (`plan_tab_test.go:655`) checks
every row of this table, and `TestPlanKeyWordsOnlyOnPlan` (`:798`) that `space` and `V` do nothing
in Activity.

### B10.8 Tests

- Goldens `plan-matrix-80x34`, `-120x40`, `-160x45`, and the full screen `-160x60`, from one fixture
  holding: the v0.37 Kanban group's two title series, a fan-out (3 → 5, 6, 7), a two-level chain (7 →
  9), a cross-group dependency, a rebase-pending approved PR (`merge queue`), a mergeable approved PR
  (`for you`), a `for you` task, an empty stage cell, and a finished group.
- A `NO_COLOR` golden at 120: the selection, the bottleneck stage, `ready` and waiting rows told apart
  by the mark, bold and the words, not by dim alone (§B8's monochrome reason holds).
- The palette test (`plan_tab_test.go`) extended to the header and the matrix with §B2.1's roles.
- The stuck line's table test (§B10.9): the review case, the merge case, the moving case, and each
  one's text identical when drawn by the Board and by the Plan.
- Counters: for every fixture, the legend's counts == the column header's counts == the rows'
  stages, per group and for the plan, with a blocked task in one fixture (its column shown) and none
  in another (its column absent).
- The bars: stage order, at least one cell per non-empty stage, none for an empty one, the total
  equal to the width: 34 tasks on a 40-cell bar, 12 tasks on the 10-cell mini bar, 3 tasks on 40.
- Step numbers stable across an approve and a merge in the fixture.
- `planStage`: each row of §B10.5's table, a Done row beside a Queued row (reads `waits`), a Done
  request beside an `in review` plan record (reads `review`, the v0.37 case), a task whose work is a `--plan` request under another
  name (its stage from that request's row), and a board-`done` request reading `merged`.
- Navigation: `j` from a group's last task selects the next group's first task in tree order and
  opens it.
- No `upcoming` in any Plan golden (a grep test over `testdata/golden/plan-matrix-*`).
- §B10.7's key tests.

### B10.9 The stuck line: one function for the Board and the Plan

Directive §2.1 line 2 and the person's board round 2 item 3 are the same function. coder2 is
building item 3 now. At the time of writing, its worktree `.worktrees/board-bottleneck` holds an
uncommitted `cmd/busmon/board_bottleneck.go` with `stuckLine(in stuckInput) string`, `behind(p
planState, tasks) int` and `(*Model).stuckLineOf()`, already on the directive's three rules and
words. Settled:

- **One function, coder2's `stuckLine`**, drawn by the Board header and the Plan header (§B10.1
  line 2). There is no second function. Plan step 8 calls it and adds no rule of its own.
- **Its rule is the directive's "first rule that applies"**, not the largest stage. Directive §2.1
  also says "the heaviest stage (excluding ready and waits) is the one named". The two disagree when
  the merge queue holds more PRs than review does. This spec chooses the first rule that applies,
  because review is what holds the other tasks back (K behind it). Step 8 does not reopen this:
  1. any card in Review: `Stuck on review · N PRs wait for <reviewers>, oldest Xh · <idle reviewers>
     idle · K tasks wait behind them`;
  2. else any PR to land: `Next to land · N PRs in the merge queue · R tasks ready to start`;
  3. else: `Moving · P in progress · R ready`; `""` when P and R are both 0.
- **Three points this spec fixes**, where the draft differs or is silent:
  - **`<reviewers>`** are the gate records' `To` over the Review cards (`nowRecord` `Kind: "gate"`,
    `now_model.go:522`), deduplicated and sorted, as the draft does. With none, `, no gate open`, as
    the draft does.
  - **`<idle reviewers>`** are every agent in the reviewer set whose own state is `idle`, whether it
    holds a gate or not. The reviewer set is the gate records' `To` **and** the reviewers asked at
    a review head (`nowReview.Asked`, `now_model.go:95`). The draft looks only at gate holders, so
    the directive's own example, `6 PRs wait for reviewer-codex · foureyes idle` (foureyes asked,
    holding no gate), would not print. `broker.reviewers` is empty on this host (`agentbus config` at
    the time of writing), so the set never comes from a role list.
  - **N in rule 2** is the PRs the Board shows to land: its Merge column's cards plus its For you
    merge cards (`boardCard.merge`, the person's `m`), the same two the Board's strip counts
    (`board_model.go:102` `strip`). The draft counts `len(mergeQ.Items)`, which leaves out
    `mq.Blocked` and `mq.Undelivered` (read by `approvedHead`, `now_stage.go:62-67`), so the line's
    N would disagree with the Board's columns and with §B10.1's counters.
- **K** is `behind`: the transitive dependents of the Review cards' plan tasks, deduplicated, the
  given tasks not counted. It is left out at 0.
- Drawn as `stuckLineOf` draws it: the words before the first ` · ` bold, the rest muted.
- **Order.** item 3 may merge first with these three points. Plan step 8 then only calls it.
  If it merges without them, step 8 makes those three changes and regenerates both golden families.

### B10.10 Reviews, and the open point

- **Reviews stay foureyes and reviewer-codex for steps 7 to 10.** The directive allowed foureyes
  alone "if the round-2 low-risk rule is in place". No such rule exists: `git grep -n -i
  'low-risk\|low_risk\|lowrisk' 8af6d9bc -- '*.go' '*.toml' skills/ roles/` finds nothing, and the
  `--risk` flag is v0.37's `review-diversity-2-risk`, not built (`git grep -n '"--risk"' 8af6d9bc --
  '*.go'` finds nothing).
- **Open for master: Part A's merged record (§B10.5).** No step of r7 makes the six v0.37 tasks
  read merged. derive keeps them `in review`, and its plan record outranks the request's `done` on the
  Board and in the matrix. So `agentbus plan show`, the plan's done count, the matrix, the stuck
  line ("Stuck on review · 6 PRs …"), the release recap and plan-stale all stay wrong until it is
  fixed. Its value to the person comes before step 8, since the header would otherwise name a false
  bottleneck. Two gaps, both in Part A: by-board and by-id links
  never reach the merge rule, and a request closed `done` before its PR merged never gets `merged`.
  The fix adds a fenced dispatcher write (a merged PR found by the forge reader recorded on a `done`
  request that delivered it) and a derive change. It needs its own short spec with its writer and
  authority table. It is not part of the person's five steps, so master decides whether to schedule
  it. Until then, master sends plan tasks with `--plan <task>`, which §A1's rule 1 links.

# Build steps, tests

Each step is one PR, in this order. **Prerequisites from other specs**, which master must see
merged before sending the step:
- **Step 1** is sent only after both of these have merged, and is never sent in part:
  - status-summary step 4 (`request send --plan` provenance), which rule 1 of §A1 reads;
  - onboarding step (a) (the evidence rule, `ResultHead`), for tasks with a `check`.

  There is no interim state in which provenance-linked tasks are invisible.
- **Step 3** needs onboarding step (b): `plan draft`, `TypedApproval` and the draft load.
- **Step 6** needs fine-rendering's `finedraw.ThinBar` (merged) and status-summary step 1
  (`plan.NowNext`).

The steps:

1. **Links and derived done** (§A1, §A2):
   - the work: `plan.Links`; `MergeClose.PR`; `Request.Merged` and its pass, with the backfill;
     derive's merge rule; the manual-done rule; the `plan done` refusal and its no-commit
     exception; `plan attach`; the approve-needs-a-head refusal, the mission head from the
     subject, and every verdict line of §A2 changed with it;
   - tests:
     - a task finds its requests by provenance, by attachment, by `board`, and by id;
     - **two requests for one task:** a second `--plan` request is refused while the first is
       open; with the first merged and a rework sent and still open, the task is not done; with
       the rework closed on merge, it is done;
     - a merge task with a request closed on merge and approved at that head is done with no fact;
     - approved at another head, it is "approved, head changed";
     - a verdict with no head counts, with its label, on a merged request, and does not count on
       a request not merged;
     - `agentbus verdict … approve` with no `--head` is refused; a reject with none is recorded;
     - `plan done` is refused with linked work, and allowed when every linked request is `done`
       with no commit (the label says so); once one of them carries a commit, refused again;
     - **verdict heads:** an approve with no `--head` is refused; one on a
       `mission:<c>/<id>@<sha>` subject with no `--head` records that sha; a differing `--head`
       is refused; the conductor's challenge text carries `--head` with the subject's sha, and an
       approve sent by that literal text is accepted;
     - **a guard test** (`TestVerdictLinesNameTheHead`) reads `skills/`, `roles/` and Go string
       literals, and fails on an `agentbus verdict` line that approves with no `--head`
       (mission subjects excepted only in the CLI, never in a line);
     - an 11-task fixture whose requests are `--plan`-linked and merged shows 11/11 with no fact.
2. **Unplanned** (§A3):
   - the work: `mergequeue.ReadGitHubMerged` and its call in the merge-queue pass;
     `{p}:plan:unplanned`, fenced, dispatcher-only; `plan next add`; the sort records and `z`;
   - tests:
     - with a faked `gh` (the merge-queue chore's fake): a PR merged into `dev` that no request
       references is unplanned, tagged "off-bus"; one whose branch, head or number a request
       names is not;
     - a cut list (exactly the limit) and a failed read keep the previous off-bus items;
     - a local forge, or no `gh`: no forge call, the board only, and the header's notice line;
     - no `git log` is run for this section (the fake git records its calls);
     - a `--plan` request is not;
     - an `--own` request is;
     - `plan ignore` removes an item;
     - a sort records who, when and reason; master's CLI sort without `--reason` is refused;
     - `z` undoes a sort, and the undo is recorded;
     - master's sort of an item the person sorted is refused; the person's change of master's
       sort is accepted;
     - a load drops the hash;
     - the ACL refuses the agent user a write to `plan:unplanned`.
3. **Release draft and internal load** (§A4):
   - the work: the checklist step; `plan load` refusing without an approved draft; the
     drafter's skill section;
   - tests:
     - `plan load` with no draft is refused;
     - `plan load <path>@<commit>` is refused with the migration error, approved draft or not;
     - `plan draft --from <file>` with uncommitted changes is refused, naming the path; on an
       unpushed branch commit it records path, SHA and blob hash; a load whose blob differs is
       refused;
     - docs' release recap reaches the architect as a report that wakes it;
     - an approved draft loads;
     - the draft carries the remaining tasks, the `next` items and NEXT-DIRECTIONS items.
4. **`plan-stale`** (§A5), with `plan-drift` retired (Q3):
   - tests:
     - the two cases warn, once per episode;
     - a draft recorded silences both;
     - the release case follows `plan.stale_after` (a fixture at 3 days);
     - `agentbus health` shows "plan-drift: replaced by plan-stale" and no plan-drift check;
     - no other case warns.
5. **The person's command** (§A6):
   - tests:
     - a `command` on a non-person task is refused by `Validate`;
     - the derived commands for a merge (GitHub, another forge) and for an ask.
6. **The Plan tab** (§B):
   - the work: `GroupState`, the colour rule, the rows (step, task, agent, state, prio, the
     chain), the order, the group header with folding, the shared scale, the detail pane, the
     releases overlay, the Next line, the tiers, the bottom strip, the filter, the timeline, the
     keys;
   - tests:
     - goldens `plan-tab-80x34.txt`, `plan-tab-120x40.txt` and `plan-tab-160x45.txt` from one
       fixture with:
       - a prefixed title (`… step 1b: …`) and an unprefixed one;
       - a title prefixed with its group's title;
       - a cross-group dependency and a branching chain;
       - the Concierge low-priority pair;
       - a folded group and a finished one;
       - a person task (`for you`), the UNPLANNED section and the selector;
       - and, in a second golden at 120, a filter active;
     - **a monochrome golden** under `NO_COLOR` at 120. The selection, `ready`, waiting rows and
       folded groups stay distinguishable with no colour, by the mark `▶`, the words, `├─ └─` and
       bold. busmon's no-colour theme (`theme.go:157`) maps every role to the default colour and
       draws no faint attribute, so nothing in the tab may depend on dim alone;
     - **the palette test**: it walks every `Seg` of the rendered tab at each tier and fails on
       any role other than these: text, muted or dim, accent (only on the selected row's mark and
       the active tab), OK (only on a `ready` segment), and attention (only on `for you` and the
       timeline's wait line, while Q7 keeps it);
     - `planStepTitle`'s three cases of §B2.2, a step clipped past 4 cells, and a title whose
       group title is not its prefix;
     - the order of §B2.3: Concierge (step 1 low and ready, step 2 low and waiting on step 1)
       draws 1 then 2, in a group and in a plan with no groups (NEXT, then LATER); a chain of
       three in reverse file order draws in dependency order;
     - `waits <step>` within a group, `<group id>:<step>` across groups, the id with no step,
       `+N` with several;
     - the connector: `├─` inside a run, `└─` on its last row, `|-` and `` `- `` with no UTF-8;
       none for a dependency in another group or drawn below;
     - `GroupState` for each case, with 2/3 done reading "in progress";
     - the group header's next fact, one case per rule of §B3, and its 80-column form;
     - `enter` on a header folds and unfolds it; `c` folds all, then unfolds all; a finished
       group starts folded; the fold is not persisted (a new model starts open);
     - `f ready`, `f @coder2`, `f @coder ready` (`coder` matches, `coder2` does not); a group
       with no match hidden; the header counts unchanged; `esc` clears; Activity's filter
       untouched;
     - the shared scale for a 3-task and an 11-task group;
     - the overlay: next, current, the 5 latest one per line, older ones grouped by month, a
       month opened with `enter`, `–` with no plan file;
     - the strip: `unblocks 2 → 3`, `unblocks 2, 4` on a branch, and a group header selected;
     - `NextFree` with Q8's order, and `NowNext` unchanged (§B6's test);
     - the timeline: newest last, "… N earlier" when it overflows, the wait on the person in
       `RoleAttention` with its duration, and it changes with the selection;
     - the key test of §B9.

**r7's steps (§B10)**, after step 6, one PR each, one owner each, goldens updated in each. They wait
for the Kanban steps in flight that touch the same header code (`board_view.go`, `plan_tab.go`).
Steps 8 and 9 wait on 7; 10 runs beside 8.

7. **The model** (coder2), unit tests only: `planStage` and §B10.5's table, the Now rows a task's
   links reach, the stable step numbers (§B10.4), the tree order (§B10.2), `behind` (shared with the
   stuck line, §B10.9), and the counts derived from the rows. Tests: §B10.8's `planStage`, counters
   and stable-step items.
8. **The header** (coder): the segmented bar, the stuck line from `stuckLine` (§B10.9; its three
   points if item 3 merged without them), the For you line. Goldens of the Plan and the Board; the
   stuck line's table test.
9. **The matrix, the open group's rows and the strip** (coder): §B10.2, §B10.3, the widths 80, 120
   and 160, the navigation. Goldens `plan-matrix-*`, the `NO_COLOR` golden, the palette test, the
   navigation test.
10. **One renderer and the releases** (coder2): `P`/`p` on the tab's renderer full screen, the drawer
    renderer deleted with its callers (§B10.5), the Releases column removed, the selector and the
    `V` overlay (§B10.6), §B10.7's keys. Goldens `plan-matrix-160x60`, the key tests, the `upcoming`
    grep test.
Reviews for steps 7 to 10: foureyes and reviewer-codex (§B10.10).

# What this does not do

- No new store for done: "merged" is the dispatcher's existing record.
- No automatic attach or add-to-plan. The person, or master, sorts unplanned work (Q4).
- No plan change without the person's typed yes.
- No timeline across tasks. The mini timeline is one task's (Q6); progress per day is History's.

# §C. Questions for the person (one ask, in French)

r6 adds Q7 and Q8, from the readability directive's §9, for master to relay:

7. **Q7 The attention colour for what waits on you:** keep `RoleAttention` on the word `for you`
   and on the timeline's wait line only, because it is rare and actionable, and matches your §C.1
   Q6 answer (recommended); or keep strictly three colours, where `for you` is bold and the
   timeline line plain.
8. **Q8 Which ready task the Next line names:** the first ready task by priority, then file
   order (recommended). That is the order the list draws ready rows in (§B2.3). The Next line
   then names a task that its group's header also names as ready, unless that group has a task
   in hand, which the header names first. The other choice is the file order alone, which was r5's §B6
   and the directive's suggestion. With that, a low-priority task can be named Next while a
   high-priority one is ready and drawn above it.

1. **Q1 Who drafts the next plan at a release:** the architect, who wrote the draft flow and owns
   `NEXT-DIRECTIONS.md` (recommended); or docs, who prepares the release.
2. **Q2 `plan load` by hand:** removed, so every plan comes through a draft and your typed yes
   (recommended); or kept as master's emergency path, shown in busmon as "loaded without a draft".
3. **Q3 The `plan-drift` alert:** retired, with the Unplanned section and `plan-stale` replacing
   it (recommended); or kept, fixed to read `dev` and squash merges.
4. **Q4 Sorting unplanned work (attach, next plan, not plan work):** you in busmon, and master
   (recommended); or you only.
5. **Q5 Older approvals that name no head:** count them, labelled "approval names no head", so
   the past tasks are done (recommended); or require a head, so those tasks need a fresh review.
6. **Q6 The mini timeline at 160 columns:** the selected task's events (recommended); or the whole
   plan's progress over time (done per day).

## §C.1 The person's answers (ask 1795818074022-0, typed, 2026-11-28)

All six took the recommended option. What they added is folded in above:
1. **Q1, the architect drafts.** Docs publishes the release recap and wakes the architect; docs
   never edits the plan; the safety net fires when no draft exists some days after a release
   (§A4, §A5).
2. **Q2, `plan load` only loads the approved draft**, by its id, with no bypass flag, and a
   migration error for the old form. The recovery is `plan draft` on the file (§A4).
3. **Q3, `plan-drift` removed**, with its help and goldens, and no git-history heuristics. On the
   follow-up, §A3's second source is the forge reader, not `dev`'s history (below).
4. **Q4, the person in busmon and master by the CLI.** Master's sorting is recorded (who, when,
   reason) and reversible from busmon; master never re-sorts what the person sorted; "next plan"
   feeds only the draft (§A3). The ask's option said `+` for next plan. The key is `n`, because
   `+` stays priority (§B9).
5. **Q5, a headless approval counts only on a merged request**, labelled. On one not merged a
   re-review naming the head is required, every new approval names its head, and no old record
   is rewritten (§A2).
6. **Q6, the selected task's events**, newest at the bottom, relative times, the wait on the
   person in the warning color with its duration (§B7, §B8).

Two follow-ups, ask 1795852308652-0:
- **Does the off-plan section still read `dev`'s history?** Answered: no. The board's requests
  stay; the second source is the forge reader ci-loop's pass uses, for merged PRs no request
  references, tagged "off-bus"; with no forge reader, the board only and a notice (§A3).
- **Must `plan draft --from <file>` take a committed file?** Answered: yes. An alias of `plan
  draft <file>@HEAD`, refused on uncommitted changes, any branch, unpushed accepted; the draft
  records path, commit and blob hash, and the load re-reads the blob (§A4). No Redis copy.
