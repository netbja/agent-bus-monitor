- **A plain `subscribe` keeps an open challenge or request (first-request-lost).** With no
  `--since` it floors at the server's now and acknowledges older entries unseen. A review sent to
  a freshly popped reviewer, who then armed a plain `subscribe` as its role's boot step says, was
  acknowledged unseen: the drain after it was empty (exit 64) and the gate stayed open. Below the
  floor, within 24h, it now also delivers a challenge whose gate is still open on the agent and a
  tracked request neither accepted nor answered, as it already did a person's entry. The consumer
  group was never the cause: every path creates it 24h back, and a drain delivers such an entry.
