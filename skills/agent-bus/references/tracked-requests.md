# Tracked requests: the detail

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the rules every request needs (accept first, the work-in-progress limit, `request next`, no stacking, never idle on an unmerged PR).

- **Put a delivered branch in review (`request review <task> --branch <b>`, `--more` if steps
  follow); its merge closes it.** Run it in the branch's checkout: it records the head and the
  base it is judged against, and refuses a branch with nothing beyond the base. When the merge
  queue sees that head merged, the dispatcher closes the request ("closed on merge", no reply), or
  with `--more` sends it back to `accepted` for the next step. `request done --branch` is still
  the normal close; close-on-merge is the net under it.

- **One open step per request: while step N is in review, take another task.** A `--more` step
  stays listed on the request until it merges. `request review` of another branch, and your
  `request done`, judge it in your checkout (the dispatcher's own merge test) and are refused
  while it is not merged: `step <N's branch> of <task> is not merged yet`. A review of step N
  itself (a fix, a rebase) passes; name the branch with `--branch` while a step is open. If two
  steps share no file, ask master for `agentbus request parallel <task> <reason>`; a step whose
  PR was closed unmerged is closed by master with `request step <task> <branch> --abandon`.
  Coding the next step locally is fine; do not work around the refusal.

- **A report on a task names it (`report <self> --task <t>`); a final report closes it
  (`--done`).** `--task` notes the report on the request (busmon's "no reply" then counts from
  it); `--done` also runs `request done`, the report's first line as the reply. A refused task
  (not yours, unknown, done; with `--done` not accepted or blocked) publishes nothing.

- **When more than one tracked request waits for you, run `agentbus request next` and accept
  the task it names.** The person may set a request's priority (high, normal, low; absent =
  normal); `next` orders by it, then by age. A request you already accepted comes first
  (`finish first`): nothing overtakes work in hand. A delivered request in review does not hold
  you. You never set a priority: `request priority` is the person's, and it refuses an agent.

- **Name your branch `<role>/<task>`, and close the request with it.** A request whose work opens
  a PR is closed with `agentbus request done <task> --commit <sha> --branch <role>/<task>
  "<reply>"` (`coder/triage-dedupe-3`). The branch names the owner a merge conflict goes back to:
  the dispatcher reads it from the board, else from the branch's `<role>/` prefix when that is a
  registered agent, else it gives the conflict to master.

- **A conflict hand-off from `dispatch`** ("PR #<n> (<branch>) at <head> conflicts with <base> at
  <tip>: <files>. … Hand-off <k> of <N>"): your approved head no longer merges. Rebase it onto
  `origin/<base>`, resolve (rerere replays hunks resolved before), run the suite, and ask your
  reviewers for the new head; it is delivered as usual. Each new head that still conflicts costs
  one hand-off; after `conflict.max_handoffs` (3) of them, or once the conflict is
  `conflict.escalate_after` (2 h) old, master takes it over. A base that moves under the same head
  costs nothing.

- Only the **target** agent can accept, block or complete its own request.
- `block` does not require a prior `accept` — you may refuse work you never took, with a
  reason. After a block, `accept` again before you can complete it.
- `done` requires a prior `accept`, except for a request nobody can accept (its body held neither by the stream
  nor by the history archive, or expired): its target or its sender closes it with `done <task> <why>`. A reply on
  the thread completes nothing, and a second
  `done` returns the first response id without replacing what you already answered.
- A deadline gates the **first** acceptance only: a request you never accepted cannot be
  accepted once `expires_at` has passed — say so on the bus rather than starting work that is
  already out of time. A body the stream trimmed is no obstacle while this host's history archive
  holds it: `accept` takes it, `agentbus thread <id>` shows its text, and `done` still needs the
  accept. "could not be read, try again" is not a lost body: run the command again. Work you had already accepted
  can still be resumed and completed afterwards, deadline or not.
- **`board claim` / `board state` on a tracked task are refused** — the broker tells you to
  use the request verbs. `board drop` is not refused, and it is the sharp edge: it deletes
  the board entry and its request metadata **without cancelling the command already sent or
  the work in flight**. Dropping loses the tracking, not the action.

A request's `blocked` state is not your agent `status`: the first says this one task cannot
move and why, the second is reserved for an open 4-eyes gate. You can be blocked on a
request while you are `working` on something else.
