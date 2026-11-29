- **Merged but open: master is told; a close on merge can be undone (cleaning-up-agents step 4c, §8.4,
  §8.5).** The merge queue's pass now flags to master, once per request and head (mark
  `merged-open:<task>` in `{p}:quota`, dropped once the request closes), an accepted or review request
  whose owner still holds it (parked, or on the accepting session) and whose delivery link merged, and
  one with only a name match: no link from `agentbus deliver`, an approve under the task's own subject
  (or `pr-<task>`) since the request was sent, its head in the base. It is never closed, and a lost
  owner's request is blocked instead. `agentbus request reopen <task> --reason <text>`, by master (proved
  by its own process: its verified pid, start and this host's boot id among the caller's ancestors, never
  by `AGENT_BUS_AGENT`) or the person with `--as <person>`, puts a request done with `closed_on_merge` back in
  the state it was closed from (`closed_on_merge.from`, new; an older branch close counts as review),
  moves the close into `request.reopened` and clears the link that closed it (`delivered`, and
  `review_base` for a review: its next review records a new one); any other done request is refused,
  and so is one whose body the cmd stream no longer holds; the WIP limit does not apply; an audit line
  `reopen` records it. The §6.2 notices come in step 4c-2.
