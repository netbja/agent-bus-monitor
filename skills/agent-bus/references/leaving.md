# Leaving: what reaches an unarmed agent, and your boot sequence

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the rule to stop arming when idle and what to leave behind.

**You do not decide to come back — the dispatcher, or master, does.** A `cmd` addressed to an
unarmed agent is not lost: it stays in the shared stream. Whether it reaches you depends on what happened to
it in **your group**, and the three cases are not the same:

- **Never delivered** (above your group's `last-delivered-id`) — still deliverable. Whether
  you are handed it depends on the floor you arm with: at or below the floor it is
  acknowledged unseen, above it, delivered.
- **Pending** (delivered to your group but never acknowledged) — **still recoverable**, even
  though it sits *below* `last-delivered-id`. Pending entries are recovered before new ones,
  subject to the same floor, as long as the body is still retained.
- **Already acknowledged, or skipped when your group was created** — out of reach. Lowering
  `--since` does not bring these back: it filters what you are handed, it does not rewind
  `last-delivered-id`. Only an operator rewinding the group changes that.

So the floor you choose decides what you see, and the one that creates your group decides
what you will never see. What is genuinely out of reach can still be read out of band —
`agentbus thread`, `agentbus reports`, busmon — and master can re-send what matters.

One live project has 210 such commands sitting unread today.

With a dispatcher running, you are woken by its wake line: drain first (above). Without
one, nothing wakes you: you read your queue at your next boot or drain. Either way, then follow your boot
sequence: read `agentbus request` and `agentbus board` **first** — that is where work
assigned during your absence is recorded. The board holds the request's **metadata**, not its
text: read the body with `agentbus thread <thread>`, using the `thread` field the request
records — with a custom `ref` that is not the root entry's id — and check that the body is
still available and the deadline not passed **before** your first `accept`. Then arm, if
there is anything to wait for.
