- **A review that could not finish records `inconclusive`, never a reject (verdict-inconclusive step 1).**
  `agentbus verdict … <author> inconclusive "<what could not run, and why>"` (the cause and
  `--ref <challenge id>` required, `--head` optional) is in the ledger and the audit trail and counts for nothing: every reader takes a
  reviewer's latest verdict from its approves and rejects only (`bus.Conclusive`), so it never
  replaces an approve (deliver, the merge queue, single approval, the review queue's owed reviews, the
  onboarding grade). It closes no gate and sends nothing on the challenge's thread (busmon would read
  that as the answer): it publishes a report from the reviewer to master, first line
  `<s>: INCONCLUSIVE (challenge <ref>, head <head8>): <cause>`, then what of the reviewer's stands (its
  latest approve or reject, none, or that the ledger could not be read). `verdicts --subject` shows its line
  with `(counts for nothing: <r>'s approve at <head12> stands)`; busmon shows it muted. An older
  binary reads the value as a reviewer's latest (deliver refuses until the update).
