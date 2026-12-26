# Shared memory — agent-bus-monitor

Read this index at session start/recovery; follow only the relevant links.
Notes are shared through reviewed Git changes, not through an agent's private
memory. Check the note's scope, status, verification date and evidence before use.

## How to use it

- [Read/write protocol and note template](PROTOCOL.md)
- [Human access in Obsidian and laptop/remote-host access](ACCESS.md)
- [Project boundaries and cross-project knowledge](PROJECTS.md)
- [Validation and delivery status](VALIDATION.md)

## Decisions

- [Dispatcher relaunches a parked agent on work (active)](decisions/2026-12-25-wake-on-demand.md)
- [Review depth by paths: risky needs 2 with foureyes, else 1 (active)](decisions/2026-12-18-review-depth-by-paths.md)
- [PRs to dev, master promotes with consent (active)](decisions/2026-11-16-dev-branch-flow.md)
- [herdr is gone: the holder hosts every agent's terminal (active)](decisions/2026-11-15-herdr-exit.md)
- [Dispatcher starts a stopped pop on work (active)](decisions/2026-12-08-auto-pop.md)
- [Dispatcher closes finished pops and parked agents (active)](decisions/2026-11-13-dispatcher-ends-done-pop.md)
- [Dispatcher relaunch and login services (active)](decisions/2026-11-09-self-repair-pane-writer.md)
- [Only master and docs deliver and push, on 4-eyes of that head (active)](decisions/2026-11-02-forge-delivery.md)
- [agent-bus is developed as an agent-bus project, on its installed release (active)](decisions/2026-10-20-dogfood-team.md)
- [agent-bus as a herdr plugin (superseded by the herdr exit)](decisions/2026-10-19-herdr-plugin.md)
- [One dispatcher per host, conductor stays per project; decided, not built (active)](decisions/2026-10-26-host-dispatcher.md)
- [After a hand-off the dispatcher may type /clear; reload is sentinel's job (active)](decisions/2026-10-28-agent-lifecycle.md)
- [For you shows only gates that concern the person; a verdict closes the reviewer's gate (active)](decisions/2026-10-27-foryou-gates.md)
- [A pane blocked on its client's prompt rings the desktop once per episode (active)](decisions/2026-10-27-prompt-notify.md)
- [Relaunch closes the old pane once the new agent is proven (active)](decisions/2026-10-27-relaunch-close.md)
- [Context fill as a percentage: from Claude Code's statusLine, published per agent (active)](decisions/2026-10-27-context-fill.md)
- [Project services under systemd/launchd, not tabs (active)](decisions/2026-10-14-project-services.md)
- [Event-driven dispatch: the one automated pane writer (active)](decisions/2026-10-10-event-driven-dispatch.md)
- [Provider-neutral roles and security review](decisions/2026-09-27-provider-neutral-security.md)
- [Markdown reference, Obsidian view, Redis operational state](decisions/2026-09-19-shared-memory.md)
- [A native broker replaces Redis (active)](decisions/2026-12-23-native-broker.md)

## Lessons

- [Inspect pending AND unread addressed commands before choosing a cursor](lessons/2026-09-19-pel-is-not-backlog.md)
- [Delivery, acceptance and completion are separate facts](lessons/2026-09-19-delivery-is-not-acceptance.md)
- [Installed binaries and test endpoints require explicit verification](lessons/2026-09-19-runtime-and-test-endpoints.md)
- [A worktree in /tmp holds work that nothing else holds](lessons/2026-09-19-worktrees-in-tmp.md)
- [Project names can reopen old chats](lessons/2026-12-22-project-archive-reuse.md)

## Open questions and historical checkpoints

- [Adoption and recovery decisions still to verify](open-questions/2026-09-19-adoption.md)
- [DeepSeek prototype ideas, for the person (open)](open-questions/2026-11-03-deepseek-superagent-ideas.md)
- [Journal index](journal/INDEX.md)
- [Ideas waiting for the person, one note each](IDEAS.md)
- [Hot files and config/keys.go (waiting for the person)](open-questions/2026-11-14-hot-files.md)

Current state must be reread from its owner: Git/PR for merge, runtime for deployed
version, board for tracked requests. A dated memory does not certify that state
is still true. This index must stay short; do not paste transcripts or bus dumps.
