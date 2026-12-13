- **A reject carries its findings** (code-intel-suggest §4.1). `agentbus verdict … --finding
  <kind>[,<kind>...] <author> reject`, the kinds fixed in `bus/findings.go` (`missed-reference`,
  `compile/type`, `test-failure`, `logic`, `design`, `style`, `other`). A reject without one, or with
  an empty or unknown kind, is refused and writes nothing; `--finding` on an approve or an
  inconclusive is refused. The rule is `Verdict.validate`'s, so the relay holds a hand-written outbox
  entry to it too: a reviewer with an older agentbus cannot reject through the relay until it is
  updated. The ledger stores `findings` as a JSON array in the list's order; an older entry, or one
  that does not parse, reads as none.
