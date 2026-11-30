- **The docs describe `agentbus init` (onboarding step g).** The operational guide (English and French) has a section
  "A new project: `agentbus init`" and a row in its commands table, and the quickstart points to it. They were written
  from `agentbus init --help` and the onboarding-* fragments, not from a live onboarding. The one line "new project?
  `agentbus init`" on busmon's first tour page (spec §12.7) needs a `tourVersion` bump, so it is Go code: it is not in
  this PR.
