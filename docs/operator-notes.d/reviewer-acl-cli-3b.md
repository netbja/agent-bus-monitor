- **A reviewer's own writes go through its outbox too (PR 3b).** Under `rev:<p>:<role>`, status,
  the turn hooks' flip, the session proof, `handoff`, `checkback`, `background`, the background
  tasks, the helpers, usage and the resume record are sent by the bus writers themselves to
  `{p}:outbox:<role>` and wait up to 10 s for the relay, so every caller (the CLI, the hooks, the
  peer runner) takes the same path: refused exits 1 with `refused by the relay: <reason>`, no
  answer exits 75 with `queued, not applied yet` (the entry stays and is applied later). A
  write naming another agent is refused before anything is written (`this process writes as
  <role>`); `rev:<p>:-` writes nothing. The relay verifies a status's process on the dispatcher's
  host, so a reviewer's pane is its terminal's, never the payload's. The relay's verdict rule is
  now the CLI's (`bus.ChallengeAuthorOK`): a verdict on a challenge master opened may name the
  change's author. Subscribe on the inbox and the `broker.reviewers` default follow in 3c.
