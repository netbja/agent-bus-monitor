- **`plan-stale` replaced `plan-drift` (plan-lifecycle step 4, spec §A5, the person's answer to Q3).**
  - **When it warns (never a fail):** two cases only, each silenced by a recorded draft of the next plan
    (`plan draft`). The loaded plan has had no open task for `plan.stale_after`, counted from the
    newest done or the load. Or a release tag `vX.Y.0`, newer than the load, closed the plan that
    long ago. Its tasks' states are derived as `plan show` derives them, and a task whose state is
    unknown counts as open.
  - **What it wakes:** master, once per episode (mark `plan-stale`), with a fixed line: "plan
    v0.34 has no open task: ask the drafter for the next plan". An episode is the cases that hold,
    for that load and that tag, so a reload or a new tag is a new episode.
  - **What it reads:** the broker, at Redis time. Its one git read is `git for-each-ref` of the
    dispatch service's checkout, run with `-c core.fsmonitor=false -c core.pager=cat` and its
    output capped; nothing fetches. Tags it cannot read leave the release case unjudged: the check
    reads unknown unless the open-task case already warns.
  - **`plan.stale_after`:** 24h by default, a duration in `config.toml`, the machine's, read on
    each pass.
  - **The old check:** `plan-drift` is gone, with its git-history reading. `agentbus health` lists
    "plan-drift: replaced by plan-stale" once, for one release. Asked for by name, it refuses
    with that line.
  - **The "stale" label follows it:** `plan show` (its header and `"stale"` in `--json`), busmon's
    header item and the Plan tab's header call the plan stale exactly when the `plan-stale` record
    reads warn (`health.PlanStale`): a warn not measured lately is unknown, not stale. The 7-day
    timer (`plan.StaleAfter`) is gone. The label's hint is now "master: ask the drafter for the
    next plan".
