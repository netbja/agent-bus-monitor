# busmon: one merge-ready verdict, the popup and the merge detail (merge-ready-ux)

- Status: design note r6, for review (subject `merge-ready-spec`). Not built.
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

## 3. The verdict (`mergequeue.Readiness`, one function)

```go
type Verdict struct {
	Ready   bool
	Reasons []string // amber only, in this order; each a fixed phrase
}
func Readiness(it bus.MergeItem) Verdict
```

- **Ready** when all of these hold:
  - `len(it.Approvers) >= 2`;
  - `it.CI == CIGreen` (§4);
  - `it.ConflictState == ConflictClean` (§4): git judged the head clean against the base in
    this pass. Not conflicting is not enough;
  - not stale;
  - the title has no `[wip]` (any case).
- **Otherwise amber**, with the reasons in this fixed order:
  1. `conflict with <base>`; `conflict not checked: <why>`;
  2. `CI red: <names>`; `CI running`; `CI not read`;
  3. `stale approval: approved at <short head>, now <short head>`;
  4. `1 approval`;
  5. `[wip] in the title`.

  "Two approvals" is the person's rule here. A head with one approval (single-approval) is
  amber, `1 approval`. It stays mergeable by hand outside busmon, as today.
- **Computed once:** the dispatcher's pass calls `Readiness` for each row it writes and stores
  it on the item (`MergeItem.Ready`, `MergeItem.Reasons`, both additive). The popup and the
  detail read those two fields and never re-derive. A record written before them has no `Ready`
  field, and busmon reads it as amber: "verdict not computed yet".

## 4. What the pass adds (all additive in `{p}:mergequeue`)

- **`MergeItem.CI`:**
  - `green`: every check of the head's rollup completed and none failed;
  - `red`: `CIRed` is not empty;
  - `running`: a check is still running and none failed;
  - `unknown`: not read, the rollup cut, or no checks at all.
- **`MergeItem.ConflictState`** (reviewer-codex r3). A successful pass can leave a candidate
  unjudged. `checkConflicts` keeps such an item, with `Judged.Why` or a PR onto another base,
  as an ordinary item and notes it in the record's `ConflictCheck`. That fails nothing, so
  `Reason` stays empty. The state, per item:
  - `clean`: git judged this head clean against the base tip in this pass (the item is in
    `Result.Clean`);
  - `conflict`: git or the forge says it conflicts;
  - `unknown`: anything else. That covers a `Judged.Why`, a PR onto another base, a failed
    conflict check (its `why`, for every candidate), and no git judgement at all.

  Only `clean` can be ready. `unknown` is amber, with the reason `conflict not checked: <why>`.
  `<why>` is kept per item: the pass writes `MergeItem.ConflictWhy`, additive, from the same
  `notes` it joins into the record's one `ConflictCheck` string. That is the note keyed `#<n>`
  (or the branch), a failed check's `why`, or "not checked against <base>". busmon never parses
  `ConflictCheck`.
- **Conflicting approved PRs become rows:** `Flagged` items are written with
  `ConflictState: conflict`, so the person sees them amber ("conflict with dev"), not absent.
  Master still gets them rebased, as today.
- **Stale approvals become rows:** an open PR whose own head is not approved, but whose branch
  has an approved deciding head, is written as an item with `Stale: <that head>`. "Its branch"
  is the subject's recorded branch: the board entry of the request that names the subject
  (Q3).
- **`Title` is already there**, so `[wip]` needs nothing new.

Under the git fallback (no forge), `CI` is `unknown` and nothing is ever green (Q1). So is
every item of a record whose own `CI` field is set: that field says the CI loop's writes
failed (foureyes r4), and an old green rollup must not stand. It is a different field from
the new `MergeItem.CI`.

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
  - **On an amber row:** nothing is sent; the footer says `m: not ready — <first reason>`.
  - **On a green row:** a confirm dialog shows `Merge PR <n> (<head12>)? Type yes`, with a
    text field.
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
       - in that record, the item is present at that head with `Ready` true.

       Any other record refuses with "the merge queue is not current: wait for its next pass".
       Nothing is consumed then. So a push, a new conflict, CI turning red or a close since the
       yes fails it, and so does a queue that could not be read;
    5. one Lua script `SADD`s `ref` to `{p}:merge:used` and returns 0 when the ref is
       already there. The yes is consumed: the same ref passes once, ever. The set is trimmed of
       refs older than a day, which step 3 already makes useless.

    Master merges only after the verb passes, then reports the merge. The person's `m` on a PR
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
- **`p`:**
  - a picker: `conflict`, `CI`, `request changes`, `other`;
  - then the compose window, prefilled `[problem: <kind>] PR <n> (<head12>): `;
  - it goes to the PR's author when the item names one (the request owner of its branch) and
    the kind is `request changes` or `CI`; to master otherwise (Q2);
  - typed=yes, as every busmon directive.
- **`i`** stays as it is. **Enter** (popup) opens the detail, as today.

## 7. Build steps (one PR each, in order)

1. **mergequeue + bus: the verdict.**
   - The work: `Readiness`; `MergeItem.CI`, `.ConflictState`, `.ConflictWhy`, `.Stale`, `.Ready`, `.Reasons`;
     conflicting and stale rows written by the pass.
   - Tests: one per reason and the order of reasons; two approvals green; one approval amber;
     a successful pass with an unjudged candidate (`Judged.Why`, another base, a failed
     check) keeps it amber, `conflict not checked: <its own note>`, and never `Ready`; a
     record whose `CI` field is set makes every item `CI not read`, an old green rollup
     included;
     a cut rollup is `unknown`; a stale branch matched by its board entry; an old record read as
     "not computed".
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
       older `Ready` true is refused and consumes nothing; so is a successful record older
       than 10 minutes;
     - a ref of another PR, or with no nonce, is refused;
     - a reply without typed=yes is not an approval;
     - amber sends nothing;
     - `p` routes per kind.

## 8. Questions for the person (one ask, before step 1)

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
