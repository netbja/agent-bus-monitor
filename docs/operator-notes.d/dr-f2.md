- **After your yes to merge, the card stops waiting for you at once** (dev review F2): it is in Merge as `merging · yes 12s
  ago`, in every busmon and after a restart, and `m` on it says `your yes is with master since 12s` instead of asking
  again. While it waits, busmon has the merge queue read every 30 s, so a merged PR goes soon after its merge. If it is
  not merged 10 minutes later, or is no longer mergeable (CI red, a conflict), the card waits for you again, amber and on the For you line, with `not
  merged yet · your yes holds until 14:32`, then `your yes has ended · m to give it again`; `merge.approval_max` (30m)
  sets that time, and one under 10 minutes brings the card back sooner. The inspector shows the words whole. With `broker.acl`
  off there is no yes to give and no card moves. When the flash says `its card is not marked for another busmon or a
  restart`, your yes did go to master: only the busmon you used knows it, for 10 minutes. The `other:` count of the other
  projects does not read these yeses.
