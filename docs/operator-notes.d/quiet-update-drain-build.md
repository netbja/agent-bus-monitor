- **The drain after an update** (quiet-update-drain): an install (`agentbus update` or `update
  --auto`) that restarted a project's dispatcher runs the installed binary's `holder drain <p> --ask`.
  When terminals are still on an older build, that opens one ask from `updater` in busmon. Its
  question id binds the project, the new holder build and the release tag. Any install voids the
  earlier `auto.json` `drains` records. The updater's loop then runs `update --drains` at every tick
  with a record pending, whatever `updates.auto` says. It reads the answer: `No` drops the record. A
  typed yes runs `holder drain <p> --approved <ask>`, which checks the yes itself: from `updater`,
  this binary's build and tag, typed by the person; exit 2 otherwise; refused for a `dev` build and
  beside `--ignore-background`. The yes is proven by `{p}:drainyes:<ask>`, which busmon writes
  with the answer in one script (`TypedDrainApproval`, busmon's alone: an `aclPersonOnly` kind). The gate
  and the tick require it, matching the answer's question, choice and person, with the broker ACL
  enforced (`MergeACLEnforced`); an agent can forge the answer and its typed reply, never the
  proof. With the ACL off, busmon refuses the yes. Each tick keeps that answered ask readable (`KeepDrainAsk`, its expiry and its proof's pushed a week out): the gate reads who asked, so the yes holds until a newer install. Exit 3 retries the next tick. Exit 0 tells master without a wake.
  Three failures in a row wake master once, and the tries go on. The agents left are reported 24 h
  after the yes, then daily. An ask unanswered past `updates.max_wait` is told once. The second yes
  moves agents whose background state is unknown (nil, or judged unknown), never running work, nor an
  agent whose conversation cannot be resumed (Codex, Grok, Kimi, agy; dev-review D2).
  `holder-draining` stays amber past `limits.holder_drain_stale_after` while that yes is found. `updates.drain = "off"` opens no ask. `updates.drain_timeout` (10m) kills a
  drain child's process group.
