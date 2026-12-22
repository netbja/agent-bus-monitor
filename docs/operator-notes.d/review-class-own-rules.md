- **A change to what the roles may do is risky: two approvals, one of them foureyes** (review-class-own-rules, security's
  finding on foureyes-verdict-allow). `roles.toml` (at any depth), `roles/**` and `rolecfg/**` are on
  `review.NeverSmall`. Before, `roles.toml` and `rolecfg/**` were normal and a role's prompt, a `.md`, was docs-only, so
  one approval delivered a change to the approving reviewer's own rules. As the rest of that list, it holds in every
  project: a repository whose own code sits in a root `roles/` (Ansible) now needs two approvals there. An open PR on
  these paths is judged by the new list once the dispatcher and the `agentbus` that delivers it are updated.
  The two files that say whose approval counts are on the list too: `cmd/agentbus/rulesbind.go` (the name a verdict is
  recorded under, bound to the caller) and `cmd/agentbus/verdictauthor.go` (the author it judges).
