- **A done request's merge is recorded (plan-lifecycle step 1b).** This team closes requests with `request done` before
  the merge, so nothing was left in review for the close on merge. The merge queue's pass now judges the recorded
  `commit` (`request done --commit`) of each done request with the same Delivered test (ancestor, squash or rebase
  patch-ids) and writes `merged {head, base, pr, at}` on its board entry, fenced, once, waking nobody. A request is
  judged when it becomes done and again on each base move, for 30 days; the first pass goes back over the active
  plan's life, newest first, at most 500. A done request with no recorded commit gets no `merged`. The branch close
  (`closed_on_merge`) records its branch's PR now too, from the forge's list or the queue's last record.
