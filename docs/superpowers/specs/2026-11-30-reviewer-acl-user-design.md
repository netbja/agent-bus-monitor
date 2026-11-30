# The broker's `reviewer` user (reviewer-acl-user)

- Status: design note r2, for review (subject `reviewer-acl-spec`), and the security role
  reviews it.
  - r2, foureyes r1:
    - `helpers` is written;
    - an unreadable ancestry falls back to `reviewer`;
    - the hidden-ancestry residual is stated;
    - `budget`'s caller is named;
    - deliver's denials come from the inventory.
  Not built.
- Date: 2026-11-30. Author: coder2. Base: origin/dev `7137460a`.
- Source: the person's typed directive, relayed by master as task `reviewer-acl-user`
  (cmd 1796036735425-0). It is pulled forward from broker-hardening step 4
  (`2026-11-21-broker-hardening-design.md`), and it is the precondition of
  codex-sandbox-network step c (coder). The person chose option 1, in this order:
  - a, the health check (coder);
  - b, this user;
  - c, the network (coder).
- Related: coder's report 1796036662619-0 (the gap this closes).

## 1. What exists, and the gap

- **The users are built and off.** Broker-hardening step 4b is built:
  - `bus.ACLRoles` holds admin, master, dispatcher, agent, busmon, ping and observer;
  - `bus.ACLRules` gives each user its rules;
  - `./setup.sh acl on` writes one password file per role, `~/.config/agentbus/redis-<user>.env`,
    0600, and `users.acl` from `ACLRules`;
  - `setup.RotateUsers` rotates every user of `ACLRoles`, admin last;
  - `bus.Connect` logs in as the user `connectUser` names, from its own password file
    (`ConnectAsContext`).

  All of it is behind `broker.acl`, default `off`, and every broker runs with it off today.
- **Without this user,** a reviewer would connect as `agent` (`ACLUserFor`). `agent` writes every
  kind except the master-only and dispatcher-only ones: board, asks, ideas, plan drafts, and so
  on. That is not "a reviewer's actions".
- **The precedent:** the `observer` user (observer-role). Its role carries a manifest kind, and
  `SetObservers` tells `bus` which identities are observers. `aclUserOf` then logs such an
  identity, or any process under it, in as `observer`, the least rights, whatever its entry
  would give. The reviewer user follows the same shape.

**What this does not change, said plainly:** while `broker.acl` is `off`, the reviewer user
exists in code only, and a reviewer's sandbox reaches the broker with the one shared password and
every right. The restriction holds only once the person runs `./setup.sh acl on` (§6 Q1).

## 2. Who is a reviewer

- **A setting, not a manifest key.** `roles.toml`'s role tables are closed: `rolecfg.checkKeys`
  refuses an unknown field. So a new key such as `broker_user` would make the previous release's
  `agentbus update` fail to load the new manifest, which is #787's failure. The reviewers are
  instead `broker.reviewers`:
  - a list of role names in `config/keys.go`;
  - machine-only and `PersonOnly`: `config.toml` alone, and `agentbus config set` refuses it,
    so no agent widens or narrows it;
  - default `reviewer-codex`, plus `foureyes` if the person says so (§6 Q2);
  - no shipped file changes.
- **Checked when read:** a name that is master, an observer of the manifest, or a role whose
  `delivers` is set is dropped from the list, with a warning in `agentbus config`. A reviewer
  never delivers, and master is never narrowed.
- **Selection, as observers:** `cmd/agentbus` calls `bus.SetReviewers(isReviewer)` next to
  `SetObservers`. `isReviewer` reads `broker.reviewers` and the manifest's checks. `aclUserOf`
  narrows the user:
  - **observer** when the identity or its ancestor is an observer (fewer rights than reviewer);
  - else **reviewer** when the identity, or the registered agent among its ancestors, is a
    reviewer. A process under reviewer-codex is a reviewer whatever identity it claims;
  - else the entry's user, as today.
  - **The admin entry stays refused** to a reviewer, as to any agent.
- **The resolving read** (`resolvingAncestry`): the ancestry's own read of the agents connects as
  `reviewer` when the identity is a reviewer, as an observer's does today, never as `agent`.
- **An ancestry that cannot be read** (foureyes r1). Today `connectUser` makes the CLI and busmon
  `agent`, "the least rights", on a read error. With this user, `agent` is no longer the least:
  it writes board, asks and ideas.
  - **The fallback becomes `reviewer`** whenever `broker.reviewers` names anyone. That is the new
    least of the writing users, and it fails closed for everyone: an agent whose ancestry
    cannot be read loses board and asks writes until it can be read, and says why.
  - **The admin entry** stays refused on that error, as today.
- **A residual, for security (foureyes r1):** a sandbox that hides its parents (a PID namespace)
  gives no read error but an empty ancestry. A process in it that drops `AGENT_BUS_AGENT` then
  has no identity and no ancestor, and connects as `busmon`, with every key.
  - **Not the case for reviewer-codex:** Codex's sandbox (Landlock and seccomp on Linux,
    Seatbelt on macOS) does not hide the process tree, so its ancestry reads as reviewer-codex.
  - **A sandbox that does** must not be paired with an open broker until the identity comes from
    something the process cannot drop. That is out of this note: §6 Q1 asks it.

## 3. The rules (`ACLRules(ACLReviewer)`)

- **Commands:** those of `agent`: `+@all -@dangerous`. Reads of every key: `%R~*`.
- **Writes:** read-write patterns for these kinds only (`~*:<kind>`). They are what a reviewer's
  verbs and its client's hooks write:

| Kind | Written by |
|---|---|
| `verdicts` | `agentbus verdict` (the ledger) |
| `gate:*` | a verdict closing the reviewer's gate; `gate close` |
| `cmd` | `reply`; the verdict's and report's notices; `subscribe`'s group (`XGROUP CREATE`, `XREADGROUP`, `XACK`) |
| `report` | `report` |
| `status`, `agents` | `status`, and the turn hooks' flip (`putSnapshot`) |
| `receiver:*`, `armed:*` | `subscribe`'s lease and armed presence |
| `handoff`, `checkback` | the reviewer's own hand-off and reminder |
| `usage`, `context`, `tokens`, `sessions`, `resume` | the client's status line and session record |
| `background:*`, `bgtasks:*` | the client's background-work notices |
| `audit` | the audit lines its verdicts and reports append |
| `helpers` | its own code-intel relay's state (`agentbus code-intel mcp`, `bus.WriteHelper`; foureyes r1) |

- **Denied, on purpose:**
  - every master-only kind (`plan`, `plan:facts`, `plan:ignore`, `pilot`, `mergequeue:dropped`);
  - every dispatcher-only kind (`dispatch`, `mergequeue`, `mergequeue:due`, `ci`, `conflicts`,
    `run`, `reboot`, `missionops*`, `plan:unplanned` when 2a merges);
  - `board` (requests, claims and done; `request accept` is not a reviewer's act);
  - `asks`, `ideas`, `retros`, `plan:draft`, `onboarding:answers`, `swaps`, `quota`, `pause`,
    `services`, `health*`, `selfrepair`, `hostops`, `events`;
  - every other kind not listed above.

  `agentbus deliver` writes `board`, `plan:facts` and `mergequeue:due`, all three denied, so a
  reviewer's deliver fails at the broker. That is on top of its tool rule
  (`deny = ["Bash(agentbus deliver *)"]`).
- **The table is proven, not trusted (§5):** the first build step runs each verb as the user. A
  kind a verb needs and the table lacks fails that test. A kind added to it is a reviewed change.

## 4. The launch, the password and the rotation

- **reviewer-codex's launch gains no secret.** Its environment already names its identity
  (`AGENT_BUS_AGENT=reviewer-codex`) and the broker's host (`REDIS_URL` or `REDIS_HOST`).
  - **With `broker.acl` `on`:** `Connect` picks `reviewer` (§2) and reads
    `~/.config/agentbus/redis-reviewer.env` itself. No password goes into argv or the
    environment, and none into Codex's config.
  - **With `off`:** it connects as today.
  - **What the sandbox needs:** read access to that one file (Codex's workspace-write sandbox
    reads the home directory), and network to the broker's address (step c, coder).
- **The password file:** `./setup.sh acl on` writes it, 0600, with the others, because it walks
  `ACLRoles`. On a broker where the ACL is already on, the new user does not exist yet. It is
  added by `./setup.sh acl on` run again, which rewrites `users.acl` and the missing password
  files and keeps the existing ones (§5 tests it).
- **The rotation:** `./setup.sh rotate-redis-password` with the ACL on rotates every user of
  `ACLRoles` (`setup.RotateUsers`), reviewer included, admin last. It writes the new file
  before `ACL SETUSER … resetpass` and runs `ACL SAVE` after. Nothing new.
- **The release gate:** no shipped file changes (`roles.toml` untouched, §2), so the previous
  release's `agentbus update` reads this release's files as before. The build still runs
  `AGENTBUS_RELEASE_GATE=1`, and the gate's update-from-previous check must pass.

## 5. Build (one PR) and its tests

- **The work:**
  - `ACLReviewer` and its rules;
  - `broker.reviewers` in `config/keys.go`, checked against the manifest;
  - `SetReviewers` and `aclUserOf`'s narrowing;
  - an operator fragment.
- **Tests, on the disposable broker only:**
  - **Each verb as the user:** `ACL SETUSER reviewer` with `ACLRules(ACLReviewer)` on the
    disposable broker, then the reviewer's verbs run through a connection logged in as it:
    - `subscribe --drain` (the group created on a fresh stream);
    - `status`, `report`, `reply`, `verdict approve --head` and `reject`, `gate close`;
    - `handoff`, `checkback`;
    - the turn hooks' flip, the status line's publish, the background notice;
    - the code-intel relay's helper write (`bus.WriteHelper`);
    - for each reviewer client (Codex, and Claude Code for foureyes if Q2 says so), its status
      line and hooks as installed, so a write they make that §3 lacks fails here. `budget`
      (`agentbus budget <provider> <json>`) has no caller in the repository but the command
      itself, so it is not listed; this test settles it.

    Each must succeed.
  - **Denied, by `ACL DRYRUN` as `reviewer`:**
    - a write to each master-only and dispatcher-only kind;
    - `board`, `asks`, `ideas`, `plan:draft`;
    - every Redis write `agentbus deliver` makes, taken from `TestACLInventory`'s record for
      deliver's caller, never from §3's prose (foureyes r1);
    - `request accept`'s script;
    - `merge-queue drop`;
    - `CONFIG SET`, `FLUSHALL`, `ACL`.
  - **Selection:**
    - an identity in `broker.reviewers` connects as `reviewer`;
    - a process under it, claiming master or nothing, connects as `reviewer`;
    - an observer stays `observer`;
    - another agent stays `agent`;
    - the admin entry is refused;
    - an unreadable ancestry gives `reviewer`, never `agent`, while `broker.reviewers` names
      anyone; the admin entry is refused on it;
    - with `broker.acl` `off`, every process connects as today.
  - **The setting:**
    - master, an observer or a role that delivers, named in `broker.reviewers`, is dropped with
      a warning;
    - `agentbus config set broker.reviewers` is refused (`PersonOnly`);
    - the default holds with no `config.toml`.
  - **The files:**
    - `users.acl` has the reviewer line;
    - `./setup.sh acl on` run again on an ACL-on broker adds `redis-reviewer.env`, 0600, and
      keeps the others' passwords;
    - the rotation changes the reviewer's password.
  - **The guard against drift:** `TestEveryWrittenKeyKindIsClassified` stays. A new kind is
    denied to the reviewer until listed, the safe default, unlike `agent`'s.
  - **Release gate:** `AGENTBUS_RELEASE_GATE=1`; `roles.toml` unchanged.

## 6. Questions for the person (one ask)

1. **Q1, the switch:** the restriction holds only with `broker.acl` `on`. Turn it on for the team
   once this merges, with `./setup.sh acl on`, before step c opens reviewer-codex's network
   (recommended). Or keep it off and open the network anyway, accepting full rights from the
   sandbox, which is today's state with a prompt removed.
2. **Q2, foureyes:** `broker.reviewers` defaults to reviewer-codex and foureyes, since foureyes
   is a reviewer with the same actions (recommended); or to reviewer-codex only, the one with a
   sandboxed network.
3. **Q3, asks:** a reviewer opens no ask today. Keep `asks` denied (recommended); or allow it,
   for a reviewer that needs the person's decision.
