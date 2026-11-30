# busmon: one merge-ready verdict, the popup and the merge detail (merge-ready-ux)

- Status: design note r7, built from step 1a (#906) and step 1b (subject `merge-ready-1b`). r6 merged as #904.
  - r7: the person's answers (§8.1) folded in. They give `m` on `CI not read` alone (§3, §6),
    `none` as green, the routing of `p`, the approval's audit record, and the stale and
    rewritten approvals of step 1b. The field names are as built: `Conflict`, not
    `ConflictState`, and `Blocked`, a list beside `Items`.
  - r6, reviewer-codex r5: the `m` confirm refuses an agent-run busmon with
    `agentcaller.Refuse` (env and ancestry), with a test that it writes nothing (§6).
  - r5, foureyes r4, should-fix and note: §6 step 2 says what `TypedApproval` returns and what it
    does not check; the yes's age is the id's Redis time; `ConflictWhy` is kept per item; a
    record whose `CI` is set makes every item `unknown`.
  - r5, foureyes r4: the typed reply's writer is named. It is a new
    `bus.TypedMergeApproval`, busmon only, held by a guard test; `agentcaller.Refuse` covers
    only master's verb (§6).
  - r4, reviewer-codex r3: a head is ready only when git judged it clean in this pass; an
    unjudged candidate is amber, `conflict not checked` (§3, §4).
  - r3, reviewer-codex r2: master's check reads readiness only from a successful pass at most
    10 minutes old, never from items kept after a failed pass (§6 step 4).
  - r2, reviewer-codex r1: `m`'s yes is single-use. It carries a nonce in its ref, expires after
    `merge.approval_max`, and master's check consumes it and re-reads readiness (§6).
- Date: 2026-11-29. Author: coder2. Base: origin/dev `55cb90e2`.
- Source: the person's typed directive, relayed by master as task `merge-ready-ux`
  (cmd 1795978000581-0). Master's overlap check: PR #899 binds approvals to a head
  (plan-lifecycle 1a) and computes no readiness. The merge queue (`mergequeue/`) already knows
  approvals per head, CI and conflicts, so this reuses it.
- Related: the merge queue (`2026-11-05-merge-queue-design.md`), merge conflicts
  (`2026-11-20-merge-conflicts-design.md`), auto-merge (`2026-11-08-auto-merge-design.md`, not
  built, unchanged by this note).

## 1. What the person asked

- **One verdict per PR, computed once, shared** by the Waiting-for-you popup and the merge
  detail:
  - **green "ready"**: two approvals on the current head, CI green, no conflict with the base;
  - **amber, with reasons**: conflict, CI red, stale approval (an older head), `[wip]` in the
    title.
- **The merge detail:** the verdict line at the top. The reviewers' check lines wrap and are
  never truncated.
- **The popup:** each merge row shows `PR <n>`, the verdict badge and its age, not "you". The
  title wraps to 2 lines at most. Rows sort ready first, then oldest first.
- **The same keys in the popup** (on the selected row) **and in the detail:**
  - **`m` approve & merge:** it needs a typed `yes`, which goes to master as the person's
    approval, typed=yes. It is disabled while the verdict is amber, and says why.
  - **`p` report a problem:** pick conflict, CI, request changes or other, plus free text. It
    goes to master or to the PR's author.
  - **`i` message master:** as today.
  - **Enter** (popup only) opens the detail.
  - The footer lists the keys.
- Goldens for the popup and the detail, green and amber.
- The typed yes goes through `bus.TypedApproval`, and agent callers are refused.

## 2. What exists

- **`mergequeue.Derive`** (pure) gives `Result.Items`, the open PRs whose head is a subject's
  deciding approved head (`bus.RollUp`, the head named). Each item carries:
  - `Approvals`: every independent approve that names the head;
  - `Approvers`: the head's distinct current approvers, `bus.CurrentApprovers`;
  - `CIRed`: the failing checks, by `Classify`.
- **The other Result fields:**
  - approved PRs the forge reports conflicting are **not** items: they are `Conflicting`, with
    their would-be items in `Flagged`;
  - an open PR whose head is not approved is only **counted** (`Unapproved`), with no row.
- **The dispatcher's merge-queue pass** writes `{p}:mergequeue` (`bus.MergeQueueRecord`). busmon
  reads only that record and never runs git or gh. `attention.mergeItems` turns its items into
  For you rows (Agent "you", text "merge PR <n>: <title>"). The popup
  (`tea_dialogs.go` `drawReminder`) and the detail (`mergequeue.go` `mergePage`) draw them.
- **`CIRed` empty** means either "none failed" or "not read": ci.loop is off, the rollup is cut,
  or the git fallback is in use. Green and unknown cannot be told apart today.
- **`bus.TypedApproval(askID, qid, choice)`** returns the id of the last reply entry with typed=yes and no
  intent (`Actionable`), with `ref` askID and `qid` qid, from the cmd stream or the archive, that
  says `choice`. While an ask record with that id is kept, its answer must agree too. A failed
  read is an error, never a yes. typed=yes is written only by busmon's person paths
  (`TypedCmd`, `Answer`). `agentcaller.Refuse` refuses agent callers of the person's CLI verbs.

## 3. The verdict (`mergequeue.Readiness`, one function; the person's answers, §8.1)

```go
type Verdict struct {
	Ready     bool     // green: no reason
	Mergeable bool     // the person's m allowed: ready, or amber on "CI not read" alone
	Reasons   []string // amber, in the fixed order below; each a fixed phrase
	Note      string   // green's dim note: "no CI"
}
func Readiness(it bus.MergeItem, base string) Verdict
func Judge(rec *bus.MergeQueueRecord) // every row's verdict, stored on the row
```

- **Ready (green)** when all of these hold:
  - `len(it.Approvers) >= 2`;
  - `it.CI` is `green`, or `none`: no CI at all is no blocker, and shows a dim `no CI` note
    (Q1);
  - `it.Conflict == clean`: git judged the head clean against the base in this pass. Not
    conflicting is not enough (reviewer-codex r3);
  - not stale, not on a rewritten head (step 1b);
  - the title has no `[wip]` (any case).
- **Otherwise amber**, with the reasons in this fixed order:
  1. `conflict with <base>`; `conflict not checked[: <why>]`;
  2. `CI red: <names>`; `CI not read[: <why>]`, where why is `ci.loop off`, `checks pending`,
     `checks list cut`, `CI read failed` or `no CI reader`;
  3. `stale approval: approved at <short>, now <short>`; `approval on rewritten head` (step 1b);
  4. `<n> approval(s)` under two;
  5. `[wip] in the title`.
- **`m` (Q1):** allowed on green, and on an amber whose only reason is `CI not read`. In that
  case the typed-yes prompt states the reason first. Every other reason disables `m`
  (`Mergeable` false), and the footer says the first one.
- **Computed once:** the pass calls `Judge` on the record just before its write, after the CI
  loop's outcome is known. It stores `Ready`, `Mergeable`, `Reasons` and `Note` on each row.
  The popup and the detail read them and never re-derive. A record written before them has no
  `CI` and no `Conflict` state. It reads amber, `conflict not checked` and `CI not read`, and
  is never mergeable.

## 4. What the pass adds (all additive in `{p}:mergequeue`)

- **`MergeItem.CI` and `CIWhy`** (Q1, green only with evidence):
  - `green`: the rollup was read, and every check of the head finished, none failed;
  - `red`: a check failed (`CIRed`), even while another still runs;
  - `unread`: the rollup was not read, which gh does only for the CI loop (`ci.loop off`),
    or it is cut (`checks list cut`), or a check still runs and none failed
    (`checks pending`). A git-fallback branch has `no CI reader`;
  - `none`: the rollup was read and lists no check at all, so the project configures no CI.
    That is a limit: a push whose checks the forge has not registered yet reads `none` until
    the next pass.
  - **The CI loop's failure:** a record whose own `CI` field is set (the CI loop's writes or
    its base read failed this pass, foureyes r4) makes a `green` or `none` row `unread`,
    `CI read failed`, so an old green rollup never stands. That field is not the new
    `MergeItem.CI`.
- **`MergeItem.Conflict` and `ConflictWhy`** (reviewer-codex r3). A successful pass can leave a
  candidate unjudged, and that fails nothing, so `Reason` stays empty. The state, per item:
  - `clean`: git judged this head clean against the base tip in this pass;
  - `conflict`: git, or the forge's flag, says it conflicts;
  - `unknown`: anything else. That covers a `Judged.Why` (that why), a PR onto another base
    (`onto <b>: not checked against <base>`), the whole check failed (its why, for every
    item), and no checker at all (`conflict check not run`).

  `ConflictWhy` is written per item, so busmon never parses the record's `ConflictCheck`.
- **`MergeQueueRecord.Blocked`:** the conflicting approved PRs, as the items they would be,
  with `Conflict: conflict` and their verdict. The person sees them amber ("conflict with
  dev"), not absent. They are a list of their own, so nothing that reads `Items` today
  changes, and `Conflicting` stays as it is. Master still gets them rebased. Written with
  `Items`, on a success only.
- **Stale and rewritten approvals become blocked rows (step 1b, Q3).** An approval is linked
  to an open PR by the request's branch **and** subject on the board, never the branch alone.
  An approved head that is not the PR's current one is judged in one of two ways:
  - `stale approval` when it is an ancestor of the current head (`git merge-base
    --is-ancestor`), or the merge queue lists it as superseded;
  - `approval on rewritten head` otherwise.

  Both are amber with `m` disabled, and the verdict names the approved head and its reviewers.
  As built (1b):
  - **The link:** a board task whose branch, or its request's review or work branch, is the
    PR's, and whose name is the approval's subject, or `pr-<task>` (docs' subject). The newest
    approved head of such a subject is the one named.
  - **The judgement:**
    - the PR's head is fetched by its branch when absent (objects only, no ref written, as the
      base's fetch);
    - an approved head still absent once the PR's head is here is `rewritten`, because an
      ancestor comes with the head it precedes;
    - when git cannot say, the state is `older` (`approval on an older head … ancestry not
      checked: <why>`), and is just as blocking.
  - **On such a row:** the conflict was never judged and the approvers are the older head's,
    so neither is a reason of its own. CI red and `[wip]` still show.
  - **A board that cannot be read** gives no such rows: those PRs stay counted in
    `Unapproved`, as before.
- **`Title` is already there**, so `[wip]` needs nothing new.

## 5. busmon

- **The popup row** (`drawReminder`, merge rows only):
  - the heading is `PR <n>  ● ready  <age>` or `PR <n>  ▲ <first reason>  <age>`, with the age
    from `ApprovedAt`;
  - the title follows, wrapped to two lines (`wrapIndented`), the second cut with `…`;
  - every row is the same height (3 lines plus a blank), so `reminderItemAt` stays one formula.
  - merge rows sort by ready first, then oldest. Non-merge rows keep today's rank order, above or
    below as today.
- **The detail** (`mergePage`):
  - first line, the verdict: `● Ready to merge` (RoleOK), or `▲ Not ready: <reason>; <reason>`
    (RoleAttention);
  - then today's fields;
  - "What the reviewers checked" draws each line with `wrapIndented` at the pane's width. No
    `Preview` cut.
- **The footer** lists `m merge · p problem · i message master · esc` in both places, and adds
  `enter detail` in the popup.

## 6. The keys

- **`m`** (person only, busmon):
  - **On a row that is not `Mergeable`:** nothing is sent; the footer says
    `m: not ready — <first reason>`.
  - **On a mergeable row:** a confirm dialog shows `Merge PR <n> (<head12>)? Type yes`, with a
    text field. On an amber row whose only reason is `CI not read` (Q1), the dialog first
    states that reason: `CI not read: <why>.`, on its own line above the question.
  - **On `yes`:** busmon writes one reply entry, typed=yes, from the person to master, through
    a new bus writer (foureyes r4: none exists today; `Answer` needs an ask record, and
    `TypedCmd` writes directives, not replies):

    ```go
    // TypedMergeApproval writes the person's typed yes to merge PR n at head: a reply to
    // master, typed=yes, human=yes, ref merge:<n>:<nonce> (16 hex from crypto/rand), qid head,
    // said yes. It returns the ref and the entry id. busmon only (guard test below).
    func (b *Bus) TypedMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error)
    ```

    It refuses a `person` that is not `ValidName`, an `n` under 1, and a `head` that is not a
    full hex sha. The entry carries:
    - `ref merge:<n>:<nonce>`, where the nonce is 16 random hex digits drawn for this
      confirmation;
    - `qid <full head>`;
    - `said yes`;
    - the text `approve & merge PR <n> at <head>`.

    Each confirmation is its own ref, so no earlier yes is ever the one checked.
  - **Master's check, which consumes the yes** (reviewer-codex r1: a stable PR and head pair is
    replayable). A new verb, `agentbus merge approved <n> <head> <ref>`, master's only
    (`agentcaller.Refuse` refuses any other agent, and the person has no use for it). It passes
    only when every step below holds:
    1. `ref` has the form `merge:<n>:<16 hex>` for this `<n>`;
    2. `TypedApproval(ctx, ref, head, "yes")` returns the entry's id: the last reply with that
       ref and qid, typed=yes and no intent. It checks neither the sender nor the target. That
       the yes is the person's rests on its one writer, `TypedMergeApproval`, busmon only (the
       Agents bullet below);
    3. the entry is at most `merge.approval_max` old (30 minutes). Its age is Redis TIME
       minus the id's millisecond part, which Redis wrote;
    4. the readiness is current evidence (reviewer-codex r2). A failed pass keeps the earlier
       `Items` and `ItemsAt`, and only updates `AttemptedAt` and `Reason`, so a stale `Ready`
       must not pass. The verb requires all of these:
       - the record's `Reason` is empty: the last pass succeeded;
       - `AttemptedAt` equals `ItemsAt`: no pass since has failed;
       - `ItemsAt` is at most two passes old (10 minutes, `2 * mergeQueueEvery`) by Redis TIME;
       - in that record, the item is present at that head with `Mergeable` true: green, or
         amber on `CI not read` alone (Q1).

       Any other record refuses with "the merge queue is not current: wait for its next pass".
       Nothing is consumed then. So a push, a new conflict, CI turning red or a close since the
       yes fails it, and so does a queue that could not be read;
    5. one Lua script `SADD`s `ref` to `{p}:merge:used` and returns 0 when the ref is
       already there. The yes is consumed: the same ref passes once, ever. The set is trimmed of
       refs older than a day, which step 3 already makes useless.

    Master merges only after the verb passes, then reports the merge. On a refusal (a new
    head, a used or expired yes, a queue not current, not mergeable), master pushes nothing and
    tells the person why (Q4).
  - **The record (Q4):** each approval is recorded in the audit log, one line per state with
    the PR, the head, the time, `typed=yes`, and `used` or `expired`. That covers the write
    (`TypedMergeApproval`), its use (the verb's consumption) and its expiry (the verb's refusal
    past `merge.approval_max`). For you's history shows them. The person's `m` on a PR
    that has since been reopened, or on a new head, needs a new yes: a new nonce.
  - **Agents** (foureyes r4: `agentcaller.Refuse` guards CLI verbs, not busmon's writes):
    - **The writer is busmon's only.** No `agentbus` verb calls `TypedMergeApproval`, so no
      agent command line reaches it. A guard test, `TestOnlyBusmonWritesMergeApprovals`, holds
      it: an AST walk of every non-test `.go` file fails on a call outside `cmd/busmon/`, the
      way `TestOnlyBusmonWritesAsThePerson` (`config/wiplimit_test.go`) holds `SetAsPerson`.
    - **Busmon only is not "the person"** (reviewer-codex r5): an agent can run busmon with
      `AGENT_BUS_AGENT` set and the person's `identity.as`. So the `m` confirm refuses an agent
      caller before it opens and again before it writes. It uses
      `agentcaller.Refuse(ctx, m.env, m.cfg.ancestor, "approving a merge", "busmon")`, the
      check busmon's memory edits already make (`memoryRefusal`, `memory_actions.go`), stronger
      than `writeIdeaState`'s env-only check. It refuses when `AGENT_BUS_AGENT` is set, or a
      registered agent is among busmon's ancestors. It also refuses when that ancestry cannot be
      read, except on a host with none (`ErrNoAncestry`), where the env rule alone applies. The
      refusal is shown as busmon's flash. Nothing is written and no nonce is drawn.
    - **The trust left** is the same as for busmon's typed directives (`TypedCmd`,
      `TypedCmdIntent`) and ask answers.
    - **What stays:** an agent writing the entry to the broker directly. That is every
      typed=yes's residual risk, closed by the ACL (`broker.acl`), and this adds nothing to it.
    - **The verb is master's.** `agentbus merge approved` is refused to any other agent
      (`agentcaller.Refuse`, the `AGENT_BUS_AGENT` rule). The `{p}:merge:used` set is written
      only by the verb's script, and a forged entry in it can only refuse a merge, never allow
      one.
- **`p` (Q2):**
  - a picker: `conflict`, `CI red`, `request changes`, `other`;
  - then the compose window, prefilled `[problem: <kind>] PR <n> (<full head>): `, followed by
    the person's free text;
  - **`request changes` and `CI red`:** sent to the PR's author, the request owner of its
    branch, woken. A copy goes to master with `wake=no`;
  - **`conflict` and `other`:** sent to master, woken;
  - typed=yes, as every busmon directive. It is the person's message, never a ci-loop
    hand-off.
- **`i`** stays as it is. **Enter** (popup) opens the detail, as today.

## 7. Build steps (one PR each, in order)

1. **mergequeue + bus: the verdict, in two PRs.**
   - **1a** (this PR):
     - the work: `Readiness`, `Judge`; `MergeItem.CI`, `.CIWhy`, `.Conflict`, `.ConflictWhy`,
       `.Ready`, `.Mergeable`, `.Reasons`, `.Note`; `MergeQueueRecord.Blocked` for the
       conflicting rows;
     - tests:
       - one per reason, and their order;
       - two approvals green, one approval amber;
       - `m` allowed on `CI not read` alone, and not beside a blocker;
       - `none` green with its note;
       - each CI state from the rollup;
       - a successful pass with an unjudged candidate (`Judged.Why`, another base, a failed
         check, no checker) keeps it amber, `conflict not checked: <its own why>`, never
         mergeable;
       - a conflicting PR is a blocked row;
       - a failed CI loop makes a green row `CI not read: CI read failed`;
       - an old record reads amber and not mergeable;
       - `Blocked` round-trips, is kept through a failed pass, and a corrupt one is an error.
   - **1b:**
     - the work: stale and rewritten approvals (§4, Q3), linked by branch and subject;
       `git merge-base --is-ancestor`; the approved head and reviewers on the row;
     - tests:
       - an ancestor head is `stale`;
       - a non-ancestor is `rewritten`;
       - a branch match with another subject is no link;
       - `m` is disabled on both.
2. **busmon: the popup row and the detail.**
   - The work: the badge, the 2-line title, the sort, the verdict line, the wrapped checks, the
     footer.
   - Goldens: the popup and the detail, green and amber, at 80 and 120 columns.
3. **`m`, `p` and `agentbus merge approved`.**
   - The work: `bus.TypedMergeApproval` (the typed reply with its nonce) and its guard test,
     the verb and its consuming script,
     `merge.approval_max` in `config/keys.go`, master's skill line.
   - Tests:
     - an agent caller of the verb is refused;
     - `TestOnlyBusmonWritesMergeApprovals` fails on a call of `TypedMergeApproval` outside
       `cmd/busmon/` (a planted caller);
     - an agent-run busmon cannot produce the approval. With `AGENT_BUS_AGENT` set, or a
       registered agent among the faked ancestors, or an unreadable ancestry, `m` on a green
       row shows the refusal and writes no reply: the cmd stream is unchanged, and
       `TypedMergeApproval` is never called. The person's busmon writes it;
     - `TypedMergeApproval` refuses a bad person, PR number or head; two calls give two refs;
     - a yes at another head is refused;
     - the same ref passes once, and the second check is refused (replay);
     - a yes older than `merge.approval_max` is refused;
     - an item no longer ready (CI red, a conflict, a new head, gone) is refused, even with a
       valid yes;
     - an attempted-but-failed pass (`Reason` set, `AttemptedAt` after `ItemsAt`) with an
       older `Mergeable` true is refused and consumes nothing; so is a successful record older
       than 10 minutes;
     - a ref of another PR, or with no nonce, is refused;
     - a reply without typed=yes is not an approval;
     - amber sends nothing;
     - `p` routes per kind: the author woken with master's copy `wake=no`, or master woken;
     - the CI-not-read prompt states the reason first;
     - each approval's write, use and expiry is one audit line.

## 8. Questions for the person (one ask, before step 1)

Answered: see §8.1. The questions as they were asked:

1. **Q1, CI unknown:** a PR whose CI was not read (ci.loop off, no checks, the git fallback)
   reads amber `CI not read` (recommended: green only on proof); or ready on two approvals and
   no conflict.
2. **Q2, where `p` goes:** to the PR's author for `request changes` and `CI`, to master for
   `conflict` and `other` (recommended); or always to master.
3. **Q3, stale approval:** match an older approved head to the PR by the subject's request
   branch, the board entry (recommended); or show nothing for those PRs, as today (`Unapproved`
   count only).
4. **Q4, the `m` yes:** a confirm with a typed `yes`, single-use and valid 30 minutes
   (`merge.approval_max`, recommended, as asked); or the same yes through an ask that master
   opens per ready PR, so it appears in For you's history as an answer.

## 8.1 The person's answers (typed, relayed by master, cmd 1795982916948-0)

1. **Q1, CI: green only with evidence.**
   - CI green is green.
   - CI red is amber, with `m` disabled.
   - CI unread (ci.loop off, the read failed, checks pending) is amber, with `m` still
     allowed. The typed-yes prompt states the reason first.
   - No CI at all (no workflow, no check configured) is not a blocker: green, with a dim
     `no CI` note.
   - The other amber reasons (conflict, `[wip]`, stale approval) keep `m` disabled.
2. **Q2, `p`:** `request changes` and `CI red` go to the PR's author, woken, with a copy to
   master (`wake=no`). `conflict` and `other` go to master, woken. The message carries:
   - the PR number;
   - the head;
   - the category;
   - the person's free text;
   - typed=yes.

   It is not a ci-loop hand-off.
3. **Q3, stale approval:** approvals are linked to a PR by the request's branch **and** subject
   on the board, not the branch alone. An approved head that is not the current one is:
   - `stale` when it is an ancestor of the current head, or the merge queue lists it as
     superseded;
   - otherwise, `approval on rewritten head`.

   Both are amber with `m` disabled, and the verdict shows the approved head and its reviewers.
4. **Q4, `m`:** the typed yes in busmon is a single-use approval bound to the PR number and the
   head, valid `merge.approval_max` (30 minutes). It is void if the head changes, once used, or
   once expired. Master refuses to push on a mismatch and says why. Each approval is recorded
   (PR, head, time, typed=yes, used or expired) in For you's history and the audit log.
