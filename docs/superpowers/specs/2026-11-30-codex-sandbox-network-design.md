# reviewer-codex's bus calls without a prompt (codex-sandbox-network)

Status: r1, a choice for the person (Q1) before the build. Source: the person's typed request, relayed
by master on 2026-11-30 (task `codex-sandbox-network`). Base: origin/dev.

## 1. What Codex accepts (codex-cli 0.169, probed on this host)

The reviewer runs `codex --sandbox read-only --ask-for-approval on-request` (`roles.toml`
`[profiles.codex-review.options]`, `rolecfg/launch.go`). Codex's docs
(github.com/openai/codex, `codex-rs/protocol/src/protocol.rs` `SandboxPolicy`;
`codex-rs/skills/.../codex-network.md`) give network to the workspace-write sandbox through
`[sandbox_workspace_write] network_access = true`. The read-only policy has a `network_access`
field in the app-server protocol, but no config key reaches it. Probe (`codex sandbox -c … --
redis-cli -p <disposable broker> ping`, then a write in the working directory):

| config | Redis | write in cwd |
|---|---|---|
| `sandbox_mode=read-only` (today) | refused ("Can't create socket") | denied |
| `read-only` + `sandbox_read_only.network_access=true` (not a Codex key) | refused | denied |
| `workspace-write` + `sandbox_workspace_write.network_access=true` | PONG | allowed |
| `workspace-write` alone | refused | allowed |

So with this Codex, network comes only with workspace-write, which also lets the sandbox write in
its working directory. The request's "workspace-write stays" does not match: the reviewer is
read-only today.

## 2. Q1 for the person

- **A (proposed).** workspace-write with network, the reviewer started with a dedicated empty
  directory as its working directory (`codex -C <state>/codex-sandbox/<project>`, made 0700 by
  the launcher), `/tmp` and `$TMPDIR` excluded from the writable roots
  (`sandbox_workspace_write.exclude_slash_tmp=true`, `exclude_tmpdir_env_var=true`), no extra
  writable roots. It reads everything as today (the checkout, coder's worktrees); its only
  writable place is that empty directory; `.git` and `.codex` stay read-only by Codex's own rule.
  Its bus calls stop prompting. A review worktree or a test run still asks (they write elsewhere).
- **B.** Keep read-only; the bus calls keep their approval (today's prompts), and only part 2's
  health check is built.
- **C.** workspace-write with network in the project checkout: simplest, but the reviewer could
  write in the checkout. Not proposed.

The security role reviews the chosen change (the person's ask). `roles.toml` changes break an
update from an older binary: the release gate (`AGENTBUS_RELEASE_GATE=1`,
`TestReleaseUpdateFromPrevious`) runs before the challenge.

## 3. Part 2: a sandbox-refused bus write

A health check flags an agent whose bus writes its sandbox refuses: the evidence is the agent's own
pane showing Codex's refusal of an `agentbus` call (the holder's screen read: "Operation not
permitted" or Codex's approval prompt on an `agentbus` command), or its recent writes failing. It
reuses the existing health check structure. Its own PR, after part 1.
