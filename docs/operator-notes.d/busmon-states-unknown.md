- **busmon's plan reads its review ledger on every tick until it has caught up**, not every fifth
  tick: a fresh busmon used to show every review as `?` under "a read failed: states unknown" for
  about 10 s with 4,553 verdicts (5 s more per 2,000), though no read had failed. While that
  first read is the only cause, the board now says "reading the review ledger: states known in a
  moment"; "a read failed" is kept for a read that did fail.
