# reviewer-codex's bus calls without a prompt (codex-sandbox-network)

Status: r3, Q1 answered (A), the order set by the person: part 2 first, then a reviewer ACL user,
then part 1 (§0). Source: the person's typed request, relayed by master on 2026-11-30 (task
`codex-sandbox-network`); the answers, typed, relayed by master on 2026-11-30 (§0, §2). Base:
origin/dev.

## 0. Order (the person, typed, 2026-11-30, option 1)

1. **(a) Part 2, the health check** for an agent whose bus calls are refused (§4): built now, its own
   PR (this branch).
2. **(b) A Redis ACL user `reviewer`**, its own password, limited to verdicts, reports, status and
   replies, tested so that push, deliver and merge keys are denied: pulled forward from
   broker-hardening step 4, coder2's request.
3. **(c) Part 1** (§3): workspace-write with network in a dedicated empty 0700 directory, only once
   (b) is merged. Built and held on `coder/codex-sandbox-network-held` (`a9061029`, not delivered).
   Until (b) lands, reviewer-codex stays read-only with an approval per bus call.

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

**Answer (the person, typed, 2026-11-30):** "Ma recommandation reste la même : un dossier vide
dédié, le réseau ouvert (pas seulement vers Redis, à noter pour la relecture sécurité), l'ACL du
broker qui le garde aux actions d'un reviewer, et la vérification de santé construite quand même."
That is A, with part 2 built anyway.

The security role reviews the chosen change (the person's ask). `roles.toml` changes break an
update from an older binary: the release gate (`AGENTBUS_RELEASE_GATE=1`,
`TestReleaseUpdateFromPrevious`) runs before the challenge.

## 3. Part 1 as built (held until (b), §0)

- A Codex option, `network` (`on` or `off`), accepted only with `sandbox = "workspace-write"`
  (`rolecfg/config.go`). `on` adds `-c sandbox_workspace_write.network_access=true`,
  `exclude_slash_tmp=true`, `exclude_tmpdir_env_var=true` and `--cd <dir>`, with `<dir>` =
  `$XDG_STATE_HOME/agentbus/codex-sandbox/<project>/<role>` (`~/.local/state` by default), made
  0700 by the launcher; a directory of another mode, another owner, or a link in its place is
  refused (`codexSandboxDir`). The directory comes with the option, so no profile can have network
  with the checkout as its working directory (option C).
- The launch notice names `network=on` (a swapped `ROLES_TOML` never opens the network silently);
  the preflight requires `--cd` in `codex --help`.
- `roles.toml` `[profiles.codex-review.options]`: `sandbox = "workspace-write"`, `network = "on"`.
  Codex has no session resume here, so a relaunch is a fresh launch with the same flags.

### For the security review

- **The network is open**, not limited to Redis (the person's words): the sandboxed reviewer can
  reach the internet without an approval. Codex 0.169 has no host filter for the sandbox network.
- **The broker ACL does not keep it to a reviewer's actions today.** The ACL users
  (broker-hardening step 4, `bus/acl.go`) apply only with the machine setting `broker.acl = "on"`,
  `off` by default and off on this host (`agentbus config`, 2026-11-30): every client connects with
  the one password and may run any command on any key. With it on, the reviewer connects as
  `agent`, which writes every key kind but master's and the dispatcher's (board, cmd, verdicts,
  gates, asks): not a
  reviewer's actions only. Hence the person's order (§0): the `reviewer` user (b) comes before
  part 1, which then connects as that user.
- Today the same broker rights were reachable through an approved escalation (Codex's automatic
  review); part 1 removes that step for anything the sandbox runs.

## 4. Part 2: a sandbox-refused bus call (built first, §0)

**The evidence is the CLI's own words on the agent's screen**, never a guess at a client's dialog.
A sandbox that denies the broker makes the dial fail with `EPERM` (probed with `codex sandbox`,
read-only: `dial unix …: connect: operation not permitted`, `dial tcp …: socket: operation not
permitted`); no other cause gives that error on a local socket. The agent's own process cannot
report it (it has no broker and, read-only, no writable file), so the dispatcher reads it where it
already reads the screen.

1. **The marker.** When an `agentbus` command's broker connection fails with `EPERM` or `EACCES`,
   the CLI prints one more short line on stderr, fixed and narrow enough never to wrap:
   `agentbus: bus-refused: a sandbox denied the broker connection`. `bus.SandboxRefused(err)`
   classifies the error (`errors.Is` on the syscall errno).
2. **The reading.** The dispatcher's screen inspection (`dispatch/hostruntime.go`) reports
   `BusRefused` when the marker is a line of its own, behind nothing but a client's output gutter,
   among the screen's last lines (`agentstate.BusRefusedOn`, the same window as a blocked menu: a
   refusal scrolled away is over; a grep, a diff or a quote of the marker is none, foureyes on r3).
   A pass that read no settled screen carries the last reading; a settled one without it ends it.
   `EACCES` is also a unix socket whose mode refuses the user, with no sandbox: the remediation
   says so. The observation carries it
   (`{p}:observed`, additive `bus_refused`), with `bus_refused_since`, the Redis TIME of its first
   reading by the same process (one episode, as `since`).
3. **The check** `bus-refused` (`health.EvaluateBusRefused`): warn naming each agent whose fresh
   observation shows a refusal, "bus calls refused by its sandbox: reviewer-codex 4 min"; ok
   otherwise; unknown when no fresh observation exists. It changes nothing and wakes nobody: health
   records it, busmon shows it, as every check.

Not covered: a client that hides its tool output (none of ours today); a refusal by the client's own
approval reviewer (Codex's `auto_review` denying an escalation) prints Codex's words, not the
marker, and is not read.
