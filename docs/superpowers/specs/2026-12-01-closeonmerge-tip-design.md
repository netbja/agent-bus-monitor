# Close on merge judges the head that merged, not the first one reviewed

- Status: r1, spec only, for review (subject `closeonmerge-tip-spec`). Not built.
- Date: 2026-12-01. Author: architect. Base: origin/dev `a55bfec1`.
- Source: master's directive for task `closeonmerge-tip-spec` (cmd 1796130947522-0), from the
  person's typed retro follow-up of 2026-12-01, item 2. The person asked for (a), (b) or both, with
  the edge cases, and a regression test of the 5-day case.
- It amends board-drift §3.2 ([2026-11-22](2026-11-22-board-drift-design.md)), as built in
  `internal/dispatchsvc/closeonmerge.go`. It reuses sibling-enforce's rule for a step's head,
  `localOrReviewed` (`cmd/agentbus/requeststeps.go:153`). It adds no new stream, setting or
  pane write, and no unfenced dispatcher write.

## 1. The case

`cleaning-up-agents-spec` (request 1795648670814-0) went to `review` once, at r1:
`request review` recorded `commit = 31824c96`, `review_n = 1` and a `review_base`. Revisions
r2 to r5 were then committed on the same branch and pushed, but nobody ran `request review` again.
origin's tip became `ae28c451`, a descendant of `31824c96`. The PR (#811) squash-merged that tip
into `dev` as `45a21bfa`.

Close on merge never closed the request. It stayed in `review` for 5 days, until the owner closed
it by hand on 2026-12-01. Meanwhile it collected 53 rejects that belonged to other specs, and those
came back as a retro signal.

Two facts of the code caused it:

1. **The pass skips a tip that differs from the recorded commit.**
   `closeonmerge.go:105-117` judges `request.commit` and `continue`s when the branch's tip is
   another commit. The comment gives two reasons:
   - origin's old tip after a squash merge, when the branch is reused for the next step;
   - work pushed after the review with no new review.

   So the r5 tip was never judged. Judging `31824c96` instead would not have helped either.
   `Delivered`'s squash test (`mergequeue/delivered.go`, step 2) compares the patch-id of the
   whole of `fork..head`. r1's range is not the squash of r5's, so a squash merge of any later
   revision never matches the first head reviewed.
2. **Nothing refreshed the recorded head.** `agentbus deliver` pushed r5 with its two approvals,
   but its board write (`RecordDelivered`, `bus/delivered.go:37`) matches the request by verdict
   subject only. The subject was `cleaning-up-agents`; the task was `cleaning-up-agents-spec`. No
   request matched, so nothing was written.

The second reason in the comment is real: a tip that is not the head that was reviewed must not
close a request on the strength of the old head. But the rule as built also drops the commonest
case, a reviewed branch revised on top of itself.

## 2. Decision: both

- **(a) The pass judges the descendant** of the branch tip and the recorded commit (§3). This
  alone closes the 5-day case. It needs no agent to remember anything, and it covers a branch
  revised outside `deliver` (local mode, where the person merges by hand).
- **(b) `deliver` refreshes the recorded head** of the review request on the branch it pushes
  (§4). This covers what (a) cannot judge: a rebase or force-push (the tip no longer descends
  from the recorded commit), and a branch deleted after its merge (no tip at all).
- **No refusal.** `deliver` pushes a head that two reviewers approved. Refusing it because the
  owner forgot a bookkeeping step would hold back reviewed work for a missing board field.
  `deliver` writes the field itself and says so in its output. `request review` stays the
  owner's normal step (agent-bus skill), and the refresh is the safety net under it.

## 3. (a) The head judged

`closeOnMerge`'s choice of head (`closeonmerge.go:98-117`) becomes the rule `localOrReviewed`
already applies to a step:

| tip | recorded commit | head judged |
|---|---|---|
| none (branch deleted) | C | C (unchanged) |
| T | none | T (unchanged) |
| T = C | C | C (unchanged) |
| T, a descendant of C | C | **T** (was: not judged) |
| T, an ancestor of C | C | **C** (was: not judged) |
| T and C diverge | C | not judged; drift reports it (§5) |
| T, C not held in this checkout | C | C, judged as it is: absent, so never delivered (unchanged in effect) |

- **Ancestry is git's:** `git merge-base --is-ancestor`, read in the pass's directory with the
  pass's hardened environment and its per-call timeout (`mergeQueueCall`).
  - A failed call (a timeout, or anything other than exit 0 or 1) judges nothing for that
    request this pass. It never falls back to either head.
  - Exit 1 both ways means the two heads diverge.
- **The guards stay as they are:**
  - A head already in `review_base` is never judged (board-drift §3.2). This applies to the
    head chosen.
  - `FencedRequestMerged` still checks state `review`, the branch, and the `review_n` the pass read.
  - `closed_on_merge.head` records the head judged.
- **Both of the comment's cases stay covered:**
  - *A branch reused for the next step* (`TestMergeQueueChoreCloseOnMergeStaleOriginTip`):
    origin's tip `h1` is the old step and the recorded commit `h2` the new one. `h1` is an
    ancestor of `h2`, or diverges from it after a rebase. Either way `h1` is never the head
    judged, so the request is not closed on `h1`.
  - *Work pushed after the review with no new review:* on a forge, only `deliver` pushes, and
    it pushes only an approved head (decision 2026-11-02, forge delivery), so a descendant tip
    on origin is reviewed work. In local mode, a local descendant that was not delivered is not
    in the base, so `Delivered` says no and nothing closes. That matches today's outcome.
- **One behaviour stays the same:** a `--more` step whose recorded commit merged while the tip
  has moved on to unmerged work. Today the pass skips it; under §3 it judges the tip, which is
  not delivered. Either way the step is not stepped, and `board drift` names the recorded commit
  as merged (§5.1, built). Stepping it automatically would need a second judged head per request,
  which this spec does not add (Q2).
- **Cost:** at most one `merge-base --is-ancestor` per review request whose tip differs from its
  recorded commit, inside the pass's existing 20-second budget. Nothing new is polled.

The same rule replaces the head choice in `driftMerged` (`internal/dispatchsvc/boarddrift.go`),
so the report and the close judge the same head. Today drift judges both heads; it keeps judging
the recorded commit as well, because a merged recorded commit under an unmerged tip is exactly
what drift exists to report.

**One rule, one helper.** `localOrReviewed` moves to `bus` (or to `mergequeue`, next to
`InBase`) as `DescendantHead(tip, commit string, isAncestor func(a, b string) (bool, error))
(head string, diverged bool, err error)`. It takes the ancestry reader as a parameter, so it runs
no git itself. `requeststeps.go`, `closeonmerge.go` and `boarddrift.go` all call it. The CLI's
error text for a step ("its local tip … and the reviewed commit … diverge") stays in the CLI.

## 4. (b) `deliver` refreshes the review head

After a successful push (forge modes), or after its checks in local mode (where it already calls
`record(0)`), `deliver` calls a new bus function:

```
RefreshReviewHead(ctx, branch, author, head string) (task string, err error)
```

It is one Lua script on `{p}:board`, which edits the entry in JSON, never from a Go struct
(`TestNoStructWriterOfTheBoard`). It finds the one open request whose `request.branch` is
`branch`. accept's "one owner per branch among open requests" makes that request unique; if two
match anyway, the script writes nothing and returns an error naming both. The script writes only
when all of these hold:
- the request's state is `review`;
- `request.target` is `author`, the author of the approve that names the head, as
  `RecordDelivered` checks;
- `request.commit` is not already `head`.

It then:
- sets `request.commit = head`;
- increments `review_n`, so a pass that read the old head fails its fenced write and judges
  again;
- sets `updated` from Redis `TIME`;
- appends `{head, at}` to `request.review_heads`, keeping the last 10 for audit.

It leaves `review_base`, `review_more`, `branch` and `delivered` unchanged, and it never changes
the state.

`deliver` prints one line when the script wrote something:
`recorded <head8> as <task>'s review head (it was <old8>)`. A failure is reported like
`record`'s, `deliver: the delivery stands, but …`, and never undoes the push.

**Why a new function, not `RecordDelivered` matched by branch:** `RecordDelivered` writes
`request.delivered`, and cleaning-up-agents §8 closes a gone owner's request on that link's
merge. It matches by subject on purpose: "a step subject is not its build's task, so a step never
records onto the build's request" (`bus/delivered.go:31-34`). Matching it by branch would let one
step's delivery close a whole build. `RefreshReviewHead` writes only the review's own head. On a
`--more` review, that head's merge steps the request back to `accepted` (board-drift §3.4) and
never closes it.

**Who writes:** the CLI of the role that delivers (master or docs), as `RecordDelivered` already
does. This is not the dispatcher, so it is not fenced. The board's ACL already lets those roles
write the board.

**Edge cases:**

| Case | What happens |
|---|---|
| Rebase onto a newer base, then force-push | Through `deliver`: the new head is recorded, and the pass judges it as its own tip. Pushed any other way: the tip diverges from the recorded commit, the pass skips it, and drift reports it (§5). |
| Amend or rewrite, force-pushed | Same as a rebase. |
| Squash merge | The recorded head (refreshed) or the descendant tip is judged; `Delivered` step 2 matches the squash. This is the 5-day case. |
| Rebase merge by the forge | `Delivered` step 3, on the same head. |
| Merge commit | `Delivered` step 1 (ancestor), on the same head. |
| Branch deleted after its merge | No tip: the recorded commit is judged. Since §4, that is the last head delivered, not the first one reviewed. |
| Branch reset to the base, or to an older step | The tip is an ancestor of the recorded commit: the recorded commit is judged, and the old tip never is. |
| Branch reused for the next step, already reviewed with `--more` | Unchanged (`StaleOriginTip`). |
| Request `accepted`, not in review | Neither (a) nor (b) applies. board-drift §3.1: an accepted request is never closed on merge. |
| Approvals by a reviewer of someone else's request on the branch | `author ≠ target`: nothing written. |
| A step subject delivered on a build request's branch | `review_head` refreshed on that request, which is in review for that step. Its merge steps the request (`--more`) or closes it (the last step), as the owner's own `request review` would have. |

## 5. Drift names a diverged review

`board drift` (`cmd/agentbus/boarddrift.go`) gets one finding kind, `diverged`, with this
line:

```
diverged: <task> (review, <owner>): branch <b> tip <t8> and reviewed commit <c8> diverge; close on merge cannot judge it: run agentbus request review <task> --branch <b> in its checkout
```

It comes from `DescendantHead`'s `diverged`, computed from the same reads as the pass. Sentinel's
daily review already forwards drift to master verbatim (board-drift §5), so a diverged request is
named within a day instead of sitting silently.

## 6. Tests

All run on real git in a `t.TempDir()`, as `TestCloseOnMergeRealGit` does. The Redis cases use
`AGENTBUS_TEST_REDIS_URL` only.

1. **`TestCloseOnMergeRevisedAfterReview`, the regression of the 5-day case.** `main` with a
   base commit; `feat/spec` with r1. `request review` records r1, with `review_base` = main.
   r2 and r3 are committed on `feat/spec` (descendants, with no new review). The tip r3 is
   squash-merged into `main`. One pass:
   - the request is `done`, with `closed_on_merge.head = r3`;
   - on today's code the same test leaves it in `review`.

   This must be checked once on `a55bfec1` before the fix, and the failure quoted in the PR.
2. **Same, the branch deleted after the merge, `deliver` having refreshed the head:**
   - the request is `done` on the recorded head;
   - without the refresh, it stays in `review`, and drift names the merged ancestor.
3. **Rebased and force-pushed, refreshed:** done. **Not refreshed:** stays in `review`, and drift
   reports `diverged`.
4. **Tip behind the recorded commit** (branch reset to an older step): judged on the recorded
   commit. Never closed on the tip.
5. **`TestMergeQueueChoreCloseOnMergeStaleOriginTip` unchanged:** it must pass as it stands. Its
   fake ancestry says `h1` is an ancestor of `h2`, and a second case makes them diverge.
6. **A failed ancestry read:** nothing judged for that request, and no fallback to either head.
   The other requests in the same pass are still judged.
7. **`RefreshReviewHead`:**
   - writes on (branch match, `review`, author = target, new head);
   - writes nothing on each failed condition, including state `accepted` and author ≠ target;
   - `review_n` is bumped, so a stale `FencedRequestMerged` returns `MergedNone`;
   - two open requests on one branch are an error, with nothing written;
   - `review_heads` is capped at 10.
8. **`deliver` with subject ≠ task**, the real case (`cleaning-up-agents` vs
   `cleaning-up-agents-spec`): the head is refreshed by branch, and `request.delivered` stays
   unrecorded, as today.
9. **The existing step tests** (`requeststeps_test.go`) pass unchanged on `DescendantHead`.

The mutants to show killed, each by a run that printed `FAIL`:
- judging the recorded commit when the tip descends (test 1);
- judging the tip when the tip is an ancestor (test 4);
- falling back on a failed ancestry read (test 6);
- `RefreshReviewHead` without the author check (test 7);
- the same without the `review_n` bump (test 7).

## 7. Build steps

One PR, `bus` + `dispatchsvc` + `cmd/agentbus`. It is small enough that it does not need splitting:
1. `DescendantHead`, with `requeststeps.go` moved onto it (no behaviour change; tests 9);
2. close on merge and drift on it (§3, §5; tests 1-6);
3. `RefreshReviewHead` and the `deliver` call (§4; tests 7-8);
4. one operator-note fragment, `docs/operator-notes.d/closeonmerge-tip.md`:
   "close on merge judges the newer of a review's branch tip and its recorded commit; `deliver`
   records the head it pushes as the review's head; `board drift` names a diverged one". The
   agent-bus skill's review bullet gains one clause: "`deliver` re-records the head it pushes;
   after a rebase you push yourself, run `request review` again".

Retro proposal 2 of ask 1796130871958-0 asks for a skill line that says "re-run `request
review` after every revision". This spec makes that line a safety net rather than the only fix.
If the person accepts proposal 2, the build's skill clause replaces it instead of adding a
second one.

## 8. Questions for the person

- **Q1. Refresh, not refuse (§2).** Recommended: `deliver` refreshes the head and says so; it
  never refuses an approved push for this. The alternative is that `deliver` refuses until the
  owner runs `request review` on the head being pushed. That is stricter, but it holds back
  reviewed work, and master would have to wake the owner.
- **Q2. A merged step under an unmerged tip (§3).** Recommended: leave it as today, not stepped,
  with drift naming it. The alternative is to judge both heads of a `--more` review and step on
  the recorded one. That adds a second head per request, and a branch reused for the next step
  is already the case sibling-enforce handles.
