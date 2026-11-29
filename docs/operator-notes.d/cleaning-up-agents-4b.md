- **A gone owner's request is closed or blocked (cleaning-up-agents step 4b).** After close on merge, the merge
  queue's pass looks at each accepted or review request whose owner no longer holds it: lost, stopped, never
  registered, or another process on another session than the one that accepted it (a resume of that session
  is the same owner, and a parked owner never goes). Its request is closed when the link `agentbus deliver`
  recorded merged, judged by its pull request with `gh pr view` (a squash merge counts), or by its head in
  local mode: `closed_on_merge` then says `via: delivery`, its PR and `owner_gone` (a branch close says
  `via: branch`). A lost owner's request that no link closes is blocked, "owner lost: <reason>", with no cmd
  entry and one `request-orphaned` event; the owner's `request accept` resumes it. A required role
  self-repair is relaunching, an unread presence, a PR not read and a `review --more` step close nothing.
  Every write re-checks the state, the owner's registration and the link. The merged-open flag, `request
  reopen` and the notices come in step 4c.
