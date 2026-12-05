# The subscribe JSON for a request, and the cursor in full

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the cursor rule itself.

Where relevant, a `cmd` event carries `task`, `expires_at`, `delivery`, `duplicate_possible`
and `attempt`. The protocol version stays `1` — these are additive, so **ignore fields you
don't recognise** and never treat a missing one as false.

- **`delivery`** describes the transport, never you. On stdout an ordinary delivery reads
  `uncertain`; `queued` and `output_written` are board observations you read with
  `agentbus request`, and `queued` means no attempt was *recorded*, not that none happened.
- **`duplicate_possible: true`** means this exact entry may have reached you before —
  deduplicate on project + message `id`. An absent flag guarantees nothing, since a producer
  may have retried on its own. When the event carries `task`, check `agentbus request`
  before redoing the work.
- **`expires_at`** is omitted when it is zero, so an absent field means no deadline was
  expressed. Never invent one.

Under `--drain --brief` the same facts are on the line: `[directive <ref> task=<t>
expires=<RFC3339> attempt=<n>]` (each only when present; `attempt` only above 1), and
`(duplicate?)` after the body for `duplicate_possible`. A `task=` makes it a tracked request
(`agentbus request accept <t>`), and the deadline is the one you must not accept past.

Pending entries are recovered before new ones, and **recovery respects your `--since`
floor**: an entry older than the floor is acknowledged *without being delivered to you*. So
arming with no `--since` (which means "start at now") silently drops everything addressed
to you at or below that id, i.e. everything that arrived while you were not armed — and on a
group that already exists, the server cursor has moved past them for good. Since v0.14.2 one
kind survives a plain `subscribe`: what a person wrote to you from busmon (`"human": true`,
an answer to your question or a directive) within the last 24h is delivered, not dropped. So
is, within the same 24h, an obligation still open on you: a challenge whose gate is still open
(`agentbus gate <self>`) and a tracked request neither accepted nor answered. Do not rely on it
for anything else.

Persist the `id` of the last event you handled and pass it back as `--since <id>` on every
re-arm — and keep the same cursor when a fire carries no id (a `heartbeat` or an `error`),
or you move your floor forward for nothing.

That is what stops you eating your own backlog. It is **not** a promise that nothing is
lost: the stream is capped, so a body can age out of it, and an entry is acknowledged before
you act on it, so a crash can lose the execution. The **board record survives both** — there
is no garbage collection, so a tracked request stays visible even once its body no longer
reads back. `--since 0` lifts the floor for what is still deliverable; it does not resurrect
what your group already acknowledged.
