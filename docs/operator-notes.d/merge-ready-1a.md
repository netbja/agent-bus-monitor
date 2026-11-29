- **The merge queue stores a merge-ready verdict per row (merge-ready step 1a, spec
  2026-11-29-merge-ready-design.md §3, §4).**
  - **Where:** each item of `{p}:mergequeue` now carries its CI state (`green`, `red`, `unread`
    with a why, `none`), its conflict state (`clean` only on git's word this pass, `conflict`,
    `unknown` with a why), and the verdict: `ready`, `mergeable` and the amber `reasons`.
  - **Blocked rows:** a new `blocked` field holds the conflicting approved PRs as amber rows.
    `items` and `conflicting` are unchanged.
  - **Who computes it:** the dispatcher's pass, once, after the CI loop. A CI loop that failed
    this pass turns a green row into `CI not read`.
  - **Not shown yet:** busmon shows none of it until step 2. `agentbus merge-queue` prints the
    record as before.
