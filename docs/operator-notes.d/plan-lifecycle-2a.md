- **The plan's unplanned work is judged by the merge queue's pass (plan-lifecycle step 2a, spec
  §A3).** It writes `{p}:plan:unplanned`, fenced, dispatcher-only (ACL), one field per item.
  - **`req:<task>`:** a request closed on merge or recorded merged since the plan's load whose
    provenance is no task of the plan, attached to none, and matching no task by board field or
    id. A `--own` request is one; a `--plan` one is not.
  - **`pr:<n>`:** an off-bus PR, merged into the base since the load (gh's `pr list --state
    merged --search merged:>=<load>`, the merge queue's own reader) that no request references by
    number, branch, head or merge commit.
  - **Never listed:** an ignored PR (`plan ignore`), nor one attached to a task.
  - **A failed or cut forge read** keeps the previous off-bus items.
  - **Another forge, or no `gh`:** no forge call, the board only, and the notice "off-bus PRs not
    read: no forge reader for <forge>".
  - **No git history is read.**
  - **The hash belongs to one load:** it names the load it was judged for, so a new load reads
    empty until the next pass replaces it. A sorted item (step 2b) is kept by every pass.
  - **Not shown yet:** the Plan tab shows nothing of it until step 6. The sorts come in step 2b.
