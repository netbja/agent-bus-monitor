- **A change to what the roles may do is risky: two approvals, one of them foureyes** (review-class-own-rules, security's
  finding on foureyes-verdict-allow). `roles.toml` (at any depth), `roles/**` and `rolecfg/**` are on
  `review.NeverSmall`. Before, `roles.toml` and `rolecfg/**` were normal and a role's prompt, a `.md`, was docs-only, so
  one approval delivered a change to the approving reviewer's own rules. As the rest of that list, it holds in every
  project: a repository whose own code sits in a root `roles/` (Ansible) now needs two approvals there. An open PR on
  these paths is judged by the new list once the dispatcher and the `agentbus` that delivers it are updated.
  The files that say what the ledger holds of an approval are on the list too, all under `cmd/agentbus/`:
  `verdictcmd.go` (the `verdict` command and the subject it records under), `verdictinconclusive.go` and `relayed.go` (the other two
  ways to the ledger), `verdicthead.go` (the commit it names), `verdictauthor.go` (the author it judges, and both
  providers), `identityguard.go` and `rulesbind.go` (the name it is recorded under, bound to the caller); and the proof
  that binding reads, `dispatch/ident.go` with `ident_*.go`, and `holder/host.go` (the terminals it looks for the caller
  in; the socket paths, wire and server under it are normal). `main.go` still calls `bindRulesCaller` before any command
  and is normal: `TestRulesBindingInMainBeforeTheBus` fails when the call goes. `mission/conductor.go`, which writes a
  skipped review's entry, is on it too. `TestLedgerWritersAreRisky` fails when a new file of the module writes a
  verdict and is not on the list, `TestWhatAnApprovalSaysIsRisky` when a function that decides what an approval says,
  or who says it, moves to a normal file.
