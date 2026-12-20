- **A promotion of `dev` to `main` is a yes typed in busmon, proven, used once (busmon-future
  step 3).** Master runs `agentbus promote propose <sha> --check <file>` (refused unless
  `origin/main` is an ancestor of the sha; at most 12 check lines of 200 runes). That writes
  master's `{p}:promote:open` and opens master's ask, question `promote-<16 hex>`. Busmon draws the
  Needs you row and the dialog from the record only, never from the ask, which agents can rewrite.
  The person presses `v`, types `yes`, then `enter`. busmon then writes the answer and the proof
  `{p}:promoteyes:<ask id>` in one script, which refuses unless the record names that ask and
  sha. The ask panel answers no `promote-` question: master's open one opens the dialog, any
  other is refused. Master then runs `agentbus promote approved <sha> <ask id>`. It exits 0 only
  when the argument's sha, the record's and the proof's are the same; it then deletes both, so a
  yes is used once. Push that sha and nothing newer. `promote:open` is master's alone and
  `promoteyes:*` is busmon's alone, in the broker ACL, **so apply busmon's ACL row (`agentbus acl
  sync`) after installing this build**. Until then master's `promote propose` is refused with
  NOPERM. With the ACL off no yes can be proven: the person promotes from their own shell.
