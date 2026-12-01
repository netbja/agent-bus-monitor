# The dispatcher wake line: who it reaches, and what to do when it does not

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the drain-first rule.

The line carries no message content — only the command to run. It only reaches an agent
the dispatcher can identify: your last `agentbus status`, run from inside your terminal on the holder,
records the terminal and your client's process (pid + start time). An agent without that record —
or restarted since — is never typed into; it is escalated to master instead. If your commands
do not run under your terminal (Codex runs them through a shared `codex app-server`, whose
environment may even name another terminal), `status` cannot record you: `agent-launch` binds
you at start, and otherwise master runs `agentbus bind <you> --pane <pane> --pid <pid>`. A
later `status` keeps that identity. Do not hand-edit `AGENTBUS_TERM_ID` to work around it. On
a line that starts with `[agentbus#`:

While `dispatch up`, **do not re-arm `subscribe` just to wait for an answer** — a reply, a
`blocked` notice on a request you sent, or a new directive wakes you the same way. Arming
remains valid when you want an answer inside the current turn; the dispatcher leaves an
armed agent alone. A drain that finds you armed elsewhere reports an `error` event (your
receiver is busy) and exits 75 without consuming anything. With `dispatch down`, nothing
types into your pane automatically: the rules below (re-arm while work is in flight, master
wakes you) apply unchanged.

To send a cmd that must reach a peer without waking it — it waits for the peer's next drain
or subscribe — use `agentbus cmd --no-wake <target> <command>`.
