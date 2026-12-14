- **`agentbus review pick <subject> --author <agent>` names the code reviewer to challenge**
  (review-diversity §2). It picks the first available role that reviews code, in `roles.toml`
  order (foureyes, then reviewer-codex), whose model family is not the author's. The family is
  the author's snapshot provider, or a reviewer's current profile's provider when it is stopped.
  On the shipped manifest a Claude author gets reviewer-codex and a Codex author gets foureyes.
  When none is available, it names one of the author's family with `same-model review` and why
  each other one is not. "Available" means running, or startable by auto-pop, and not quota- or
  login-held. "Running" is what `agentbus agents` shows (`bus.Presence`): a reviewer with a
  snapshot but no live terminal is stopped or lost, not running, and the line says so. When the
  holder can't be read, the declared state counts as running, and the line says that too. It writes nothing, and master still sends the challenge. A role's `reviews` is
  `code`, `security` or `design`. The ui advisors are `design`, so they are never picked for a
  code PR. The defaults are compiled in: `roles.toml` takes a `reviews` key only once a release
  that reads it is installed (the installed loader refuses keys it does not know), as with
  `auto_pop`. A merge queue row with no current approver that reviews code (`reviews = "code"`) of another
  family than the author's shows `same-model review` in `agentbus merge-queue` and on busmon's merge
  card: a security or design approve never clears it, and with `roles.toml` unread none does. The mark is computed
  from the verdicts' recorded providers, and an unknown provider never counts as another family.
  It blocks nothing. The family is declared by the agent, not proven, so it is advice only.
