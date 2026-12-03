- **Unplanned work is sorted, and every sort is a record (plan-lifecycle step 2b, spec §A3, Q4).**
  - **The sorts:** `plan attach <task> <item>` (the task's work), `plan next add <item>` (appended to
    `{p}:plan:next`, which only the next plan's draft reads; the active plan never changes) and
    `plan ignore <pr>|pr:<n>|req:<task>` (not plan work; a request item ignores its PR). Each is
    reversed by `plan attach --undo`, `plan next drop` and `plan ignore --undo`, and an undo is a sort.
  - **The record:** on the item in `{p}:plan:unplanned`: the action, who, whether the person, when (Redis
    `TIME`) and why, written in the same script as the act. An item the pass has not listed is acted
    on with no record.
  - **Who:** master by the CLI, `--reason` required; the person with `--as <person>` from a shell no agent
    runs (busmon's keys come with the Plan tab's UNPLANNED section, step 6). Another agent is refused.
  - **The person wins:** master's sort of an item the person sorted or undid is refused, "the person sorted
    <item>: only busmon changes it"; the person changes master's. The mark also rides on the records a load
    keeps: the `plan:next` record and the task's attachment (`by`, `person`). So after a load, master still
    cannot drop the person's next item or undo the person's attachment. The one record with no mark is the
    ignore of an item the pass never listed: `plan:ignore` holds PR numbers only, and a load drops it.
  - **Changed:** `plan attach` and `plan ignore` need `--reason` from master and `--as` from the person;
    master's ACL user may now write `plan:unplanned` (the record), the agent user still not; a load or
    `plan clear` drops `plan:unplanned`; `plan:next` outlives a load (a master-only kind).
  - **A sorted item stays listed** by every pass, with its record, even once attached or ignored.
