# The broker's reviewer users (reviewer-acl-user)

- Status: design note r5, for review (subject `reviewer-acl-spec`), and the security role
  reviews it. Not built.
  - r5, reviewer-codex r4: r4 named two places for a reviewer's password file, the standard one
    beside the other ACL files and the dedicated directory. Now one path, built by one function
    (`bus.ReviewerPasswordFile`) that setup, the rotation and `Connect` all call, outside
    `~/.config/agentbus` and outside the sandbox's writable directory, with a path-resolution
    test (§5, §8).
  - r4, foureyes r3:
    - the person's own shell keeps `busmon`. A process in the reviewer's sandbox gets no busmon
      rights because it cannot read that password file (§4, §5);
    - the new keys are classified (§2);
    - reviewer users get no `SCAN`/`KEYS`/`RANDOMKEY`, and the reads outside `<p>:*` are inventoried (§8).
  - r3: the person's typed choice A (2026-12-01), answering reviewer-codex r1:
    - a reviewer writes only its own outbox, and the dispatcher relays each entry, with `from`
      taken from the outbox it came from;
    - reads are limited to the reviewer's project;
    - an empty ancestry maps to a reviewer user, never busmon;
    - a direct write to verdicts, agents or status is tested to fail with NOPERM;
    - found while writing r3 (§5): the user a process gets is chosen by our own client code, so
      the boundary against a hostile reviewer is which password files its sandbox can read.
  - r2, foureyes r1: `helpers`, the unreadable-ancestry fallback, the hidden-ancestry residual,
    `budget`'s caller, deliver's denials from the inventory. Folded into r3 where they still
    apply.
- Date: 2026-12-01 (r1 2026-11-30). Author: coder2. Base: origin/dev `95b54eb1`.
- Source: the person's typed directive, relayed by master as task `reviewer-acl-user`
  (cmd 1796036735425-0). It is pulled forward from broker-hardening step 4
  (`2026-11-21-broker-hardening-design.md`), and it is the precondition of
  codex-sandbox-network step c (coder). The person's order is:
  - a, the health check (coder);
  - b, this;
  - c, the network. **Step c waits until this ships** (the person, 2026-12-01).

## 1. Why r1's table could not hold (reviewer-codex r1)

- **ACL patterns constrain keys, not what goes in them.** A user that may `HSET {p}:agents`
  may write master's field. A user that may `XADD {p}:cmd`, `{p}:verdicts` or `{p}:gate:*` may
  write an entry `from` anyone.
  - **Forged identity:** `agentcaller`'s ancestry trusts the PID and start time registered in
    `{p}:agents`. A forged master snapshot widens whoever claims it.
  - **Forged verdicts:** a verdict line `from foureyes` closes foureyes' gate and counts as
    foureyes' approval in `agentbus verdicts` and in deliver's 4-eyes proof.
- **`%R~*` reads every key of every project** on the broker. With network open, that is every
  project's board, asks, reports and tokens.
- **An empty ancestry gave `busmon`**, which writes every key.
- **The same holds for `agent` today.** Any agent can forge another's entries. That is the
  team's accepted state on a host where every agent is local and none has network. The reviewer
  is different because step c gives it network, and a reviewer reads untrusted PR content.

## 2. The shape (choice A)

```
reviewer process ──XADD──▶ {p}:outbox:<role>       (its only write key)
                 ◀─XREADGROUP/XACK── {p}:inbox:<role>   (its only stream to consume)
                 ──SET/DEL──▶ {p}:receiver:<role>, {p}:armed:<role>
dispatcher (fenced) ─reads outbox─▶ checks from + authority ─▶ the real write
                                                        (verdicts, gate, cmd, agents, report…)
dispatcher (fenced) ─copies cmd entries addressed to <role>─▶ {p}:inbox:<role>
```

- **One ACL user per project and reviewer role:** `rev:<p>:<role>`, for example
  `rev:demo:reviewer-codex`. The outbox, inbox, receiver and armed keys are per role, so a
  user shared by two reviewers could write the other's outbox. Per role and project, the user's
  key patterns name only its own keys.
- **The rules of `rev:<p>:<role>`:**
  - `-@all`, then the commands below. No `@dangerous`, no `CONFIG`, `FLUSH*`, `ACL`, `EVAL`,
    `FUNCTION`, `DEL` on any other key.
  - **Reads:** `%R~<p>:*`, its project only.
  - **Writes, one ACL selector each:**
    - `(+xadd %W~<p>:outbox:<role>)`;
    - `(+xreadgroup +xack +xgroup|create +xautoclaim %RW~<p>:inbox:<role>)`;
    - `(+set +del +expire +pexpire %RW~<p>:receiver:<role> %RW~<p>:armed:<role>)`;
    - read commands for its project: `+@read` on `%R~<p>:*`.
  - Every other write is denied, `{p}:cmd` included.
- **Why an inbox, and not XREADGROUP on `{p}:cmd` (my one departure from the person's
  wording, §6 Q1):** subscribe reads `{p}:cmd` with one consumer group per agent, named after
  the agent (`bus/delivery.go`, `XReadGroupArgs{Group: agent}`). An ACL cannot restrict a group
  name. A reviewer allowed XREADGROUP and XACK on `{p}:cmd` could read with group `master`: it
  would take master's directives into its own pending list and acknowledge them, so master never
  sees them. A per-role inbox, filled by the dispatcher, is consumed only by its owner.
- **The new keys, classified** (foureyes r3; `keyKinds`, so `TestEveryWrittenKeyKindIsClassified`
  covers them):
  - `outbox:<role>`: written only by `rev:<p>:<role>`, read and acked by the dispatcher.
    `agent` and `master` lose it from their write patterns, or an agent could fill a reviewer's
    outbox and the relay would stamp it `from <role>`. `busmon` and `admin` (the person's)
    keep `~*`;
  - `outbox:<role>:result` and `inbox:<role>`: dispatcher-only (`aclDispatcherOnly`), so no
    agent can forge a reviewer's results or its inbox. The reviewer reads the result and runs
    its group commands on the inbox (§2's selector).
- **No `SCAN`, no `KEYS`, no `RANDOMKEY`:** a key pattern does not filter what `SCAN` returns, and
  `scanProjects` runs `SCAN *`. Reviewer users get `-scan -keys -randomkey` (`RANDOMKEY` is `@read`, keyless, not `@dangerous`: foureyes and security on PR 1), so they cannot list other
  projects' key names.
- **The selectors need Redis 7 or later.** The broker is `redis:8-alpine`. A broker older than 7
  gets no reviewer user, and `acl on` says so.

## 3. The relay (dispatcher)

- **A chore of the dispatch service**, event-driven: it blocks on the outboxes of the reviewer
  roles named in `broker.reviewers`, with its own consumer group per outbox.
- **`from` is the outbox's owner.** Any `from`, `agent` or `by` field in the payload is ignored
  and overwritten. The payload carries only the verb and its arguments.
- **Every write is fenced** by the dispatcher's lease token, like every dispatcher write. The
  build adds fenced variants of the writers it needs (`AppendVerdict`, `CloseReviewGates`, the
  report and reply appends, `putSnapshot`), each checking the token in the same Lua script.
- **Authority, per verb:**

| Verb | Relayed only when |
|---|---|
| `verdict approve/reject` | an open challenge on the owner's gate (`{p}:gate:<role>`) has the verdict's ref and subject. A verdict for work not assigned to that reviewer is refused. |
| `gate close` | the gate is the owner's own. |
| `reply` | the entry replied to is addressed to the owner. |
| `report` | always, `from` = owner. The existing size cap applies. |
| `status`, the turn hooks' flip | the owner's own snapshot, through `putSnapshot`, so an unverified status never overwrites a verified identity. The PID and start time are refused when another agent's snapshot holds them, and are verified from `/proc` on the dispatcher's host (same boot id) before they count as verified. |
| `handoff`, `checkback`, `usage`, `context`, `tokens`, `sessions`, `resume`, `background`, `bgtasks`, `helpers`, `audit` | the field or key written is the owner's own. |
| delivery marks (`delivery`, `output_written`) | on inbox entries the owner holds; the relay copies them back to the `{p}:cmd` entry. |
| anything else (`request`, `ask`, `plan`, `deliver`, `merge-queue drop`, `board`…) | never: refused. |

- **The reviewer's CLI** writes the outbox entry and then waits, bounded at 10 s, for the
  relay's result in `{p}:outbox:<role>:result` (a hash keyed by entry id, written by the
  dispatcher, readable by the reviewer).
  - **Applied:** the CLI prints what it printed before and exits 0.
  - **Refused:** the CLI prints the relay's reason and exits non-zero.
  - **No result in time:** the CLI says "queued, not applied yet" and exits non-zero. Unknown is
    never ok. The entry stays in the outbox, and the relay applies or refuses it later. A
    verdict is applied once: the relay keeps the entry id it applied.
- **The relay down** means nothing a reviewer does is applied. The dispatch service's health
  says so (outbox depth, oldest entry age), and the reviewer's CLI says it on every write.
- **A refused entry** is recorded in `{p}:audit` with the outbox owner and the reason, and
  answered in the result hash. It never wakes master by itself.

## 4. Who is a reviewer, and which user a process gets

- **`broker.reviewers`**, a setting and not a manifest key. `roles.toml`'s role tables are
  closed (`rolecfg.checkKeys`), so a new key would break the previous release's `agentbus update`
  (#787).
  - It is a list of role names in `config/keys.go`, machine-only and `PersonOnly`: `config.toml`
    alone, refused by `agentbus config set`.
  - Its default is `reviewer-codex` (§6 Q2), from PR 3 on (§7); empty before.
  - **Checked when read:** master, an observer, or a role whose `delivers` is set is dropped
    with a warning in `agentbus config`.
- **Selection (`aclUserOf`):**
  - **observer** when the identity or its ancestor is an observer;
  - else **`rev:<p>:<role>`** when the identity, or the registered agent among its ancestors,
    is a reviewer role. A process under reviewer-codex is that reviewer whatever identity it
    claims;
  - else the entry's user, as today. The admin entry stays refused to a reviewer.
- **What selection is, and is not.** `aclUserOf` runs in our own client. It is right for an
  honest process. It is no boundary against a hostile one: a process that can read
  `redis-master.env` connects as master with any Redis client. It can also exec `busmon` or
  `agentbus service run`, whose entries pick `busmon` or `dispatcher` on an empty ancestry
  (`ACLUserFor`). That boundary is §5's password wall.
- **The unreadable-ancestry fallback fails closed, to `rev:<p>:-`** (the project's anonymous reviewer user: reads
  `%R~<p>:*`, writes nothing, not even an outbox) whenever `broker.reviewers` names anyone:
  - **an ancestry that cannot be read** (today `agent`, `bus/acl.go` `connectUser`);
  - the admin entry is refused on it, as today;
  - with no reviewer configured, today's fallback stays.
- **An empty ancestry with no identity stays `busmon`** (foureyes r3), as `ACLUserFor` says:
  "the person's shell is busmon". Changing it would make the person's own `agentbus answer`,
  `config set`, `report --to`… read-only, for no gain:
  - **in the reviewer's sandbox, that selection cannot succeed.** The sandbox reads only its own
    password file (§5), and `ConnectAsContext` refuses a user whose file it cannot read, never
    falling back to the default user. So a sandboxed process that drops its identity, or execs
    busmon or `service run`, fails to connect. It never gets busmon's or dispatcher's rights;
  - **an honest process there** carries `AGENT_BUS_AGENT=<role>` from its launch, so it gets its
    own user;
  - **that is the person's "never busmon"**, held by the wall instead of by selection (§6 Q5).
- **The resolving read** (`resolvingAncestry`): the ancestry's own read of `{p}:agents`
  connects as the reviewer's user when the identity is a reviewer, never as `agent`.
- **A sandbox that hides the process tree** (a PID namespace) gives an empty ancestry, so
  `busmon` is selected, and the connection fails for want of its password file (§5). Codex's
  sandbox (Landlock and seccomp on Linux, Seatbelt on macOS) does not hide the tree.

## 5. Passwords, launch, rotation

- **One path for a reviewer's password**, built by one function that every reader and writer
  calls:

  ```go
  // ReviewerPasswordFile is reviewer user rev:<project>:<role>'s password file:
  // $XDG_STATE_HOME/agentbus/reviewer-auth/<project>/<role>/redis.env, with
  // $HOME/.local/state for an unset or relative XDG_STATE_HOME; role "-" for
  // rev:<p>:-. "" without a usable home, or for a project or role that is not
  // a valid name. setup's acl on, the rotation and Connect use it; nothing else
  // names the path.
  func ReviewerPasswordFile(getenv func(string) string, project, role string) string
  ```

  - **Its directory** `reviewer-auth/<project>/<role>` is 0700, the file 0600, both the person's.
    A directory or file of another mode or owner, or a link in its place, is refused by the
    writer and by `Connect` (the rule of step c's `codexSandboxDir`).
  - **Outside `~/.config/agentbus`**, so step c can deny the sandbox every read there and keep
    this one directory readable. **Outside the sandbox's writable directory**
    (`<state>/agentbus/codex-sandbox/<p>/<role>`, step c), so the reviewer cannot replace or
    delete its own credential.
  - **No second place.** `UserPasswordFile` (beside `redis.env`) is never used for a reviewer
    user: it returns "" for `rev:…`, which is no valid name, and `ConnectAsContext` resolves a
    `rev:` user through `ReviewerPasswordFile` alone. A `redis-rev-*.env` left in
    `~/.config/agentbus` is never read. `acl on` writes none there.
- **reviewer-codex's launch gains no secret.** With `broker.acl` `on`, `Connect` picks the
  user (§4) and reads `ReviewerPasswordFile` itself. Nothing goes into argv, the environment or
  Codex's config.
- **The sandbox needs** read access to that one directory and network to the broker's address
  (step c).
- **The password wall, a precondition of step c:** the reviewer's sandbox must not read any
  other password file (`redis-master.env`, `redis-admin.env`, `redis-dispatcher.env`,
  `redis-busmon.env`, `redis-agent.env`, the other reviewers'), and must not read the legacy
  shared password (`REDIS_URL` or `redis.env`, which logs in as `default`). Without that wall,
  §2's rules restrict only an honest reviewer.
  - **This build** places the reviewer's own file at `ReviewerPasswordFile` (above), so the
    sandbox needs no read of `~/.config/agentbus` at all.
  - **Step c** must deny the sandbox's reads of `~/.config/agentbus` and of the
    environment's shared password. It must prove it with a test run inside the sandbox:
    `cat ~/.config/agentbus/redis-master.env` and `AUTH default <shared>` both fail. Whether
    Codex's sandbox can deny a read under the home directory, or the reviewer needs its own OS
    user, is step c's to settle (§6 Q4).
  - **`requirepass` / the `default` user:** with `broker.acl` `on`, the `default` user must be
    off (`acl on` already does this, step 4b). The build checks it and refuses to create
    reviewer users while `default` is on.
- **`./setup.sh acl on`** writes one password file per reviewer user (`broker.reviewers` × the
  projects in the registry, plus `rev:<p>:-`), each at `ReviewerPasswordFile`, 0600 in its 0700
  directory. Run again on an ACL-on
  broker, it adds the missing users and files and keeps the existing passwords.
- **The rotation** (`rotate-redis-password`, `setup.RotateUsers`) walks the reviewer users too,
  admin last, as today, and rewrites each at `ReviewerPasswordFile`.
- **A new project** gets its reviewer users at the next `acl on`. Until then a reviewer there
  connects as `rev:<p>:-`, so it cannot write: fail closed, and `agentbus config` says so.
- **Release gate:** no shipped file changes (`roles.toml` untouched). The build runs
  `AGENTBUS_RELEASE_GATE=1`, and the update-from-previous check must pass.

## 6. Questions for the person (one ask)

1. **Q1, the inbox:** you said "cmd via XREADGROUP/XACK only". An ACL cannot restrict the
   consumer group name, so that lets a reviewer consume master's group (§2). Take the per-role
   inbox the dispatcher fills (recommended); or keep the selector on `{p}:cmd` and accept that a
   compromised reviewer can swallow any agent's directives.
2. **Q2, foureyes:** `broker.reviewers` defaults to reviewer-codex only, since only it gets
   network in step c (recommended); or reviewer-codex and foureyes, which moves foureyes to the
   relay too.
3. **Q3, switching it on:** the restriction holds only with `broker.acl` `on`. Turn it on, with
   `./setup.sh acl on`, before step c (recommended, and step c already waits on this build).
4. **Q4, the password wall (§5):** the ACL holds against a hostile reviewer only if its sandbox
   cannot read the other password files. Step c proves that inside the sandbox before the
   network opens (recommended). If Codex's sandbox cannot deny those reads, reviewer-codex runs
   under its own OS user, which is a bigger step c. Or accept an ACL that restricts only an honest
   reviewer.
5. **Q5, "empty ancestry maps to reviewer, never busmon":** done by the password wall, not by
   selection (§4). Selection would change the person's own shell, which has an empty ancestry
   and no identity too, and make your `agentbus` read-only whenever a reviewer is configured.
   Keep the person's shell on `busmon`, with a sandboxed process failing to connect
   (recommended). Or narrow the selection anyway, accepting a read-only CLI in your own shell.

### The person's answers (typed, 2026-12-03)

Each is the recommended option, as master relayed it with the bus entry of the typed answer:

- **Q1:** the per-role inbox the dispatcher fills (1796330955637-0).
- **Q2:** `broker.reviewers` names reviewer-codex only (1796330973283-0).
- **Q3:** `broker.acl` is turned on, with `./setup.sh acl on`, before step c opens the network
  (1796330994409-0).
- **Q4:** step c proves the password wall inside the sandbox before the network opens
  (1796331010111-0).
- **Q5:** the person's shell keeps full `busmon`; a sandboxed process that cannot read the other
  password files fails to connect (1796331224978-0).

## 7. Build: three PRs, each from origin/dev

1. **The users and selection.** `broker.reviewers`, the `rev:<p>:<role>` and `rev:<p>:-` rules,
   `aclUserOf` and `connectUser`'s fallbacks, the password files, `acl on` and the rotation. No
   relay yet: a reviewer user can write only its outbox, so this PR ships behind the reviewer
   list being empty (the default stays empty until PR 3; the person sets it).
2. **The relay.** The dispatcher chore, the fenced writers, the authority table, the result
   hash, the inbox fill and the delivery marks' copy-back, plus health.
   Split in two (master, 2026-12-04):
   - **2a, built:** the chore, the result hash, applied once, the fence, refusals audited
     (action `relay`), and the verbs `verdict` (approve, reject), `gate-close` and `report`.
     Each entry is planned in Go and applied by one fenced script that re-checks what it read
     (the gate's meta), writes, answers and audits in the same step. Two readings of §3:
     - **No consumer group:** the chore reads each outbox with XRANGE after a cursor and blocks
       with XREAD between passes. A group's XREADGROUP and XACK are writes outside the fence;
       the result hash already records what was applied, and a new dispatcher reads again from
       the start, skipping the answered entries. Answered entries older than a day are pruned
       (fenced).
     - **`gate close`:** the relay applies the CLI's rule, a gate the owner opened (its
       challenger), so it never grants a reviewer more than its CLI has today.
   - **2b, built:** `reply`, `status` and the turn hooks' flip, the owner's own keys (`handoff`,
     `checkback`, `usage`, `context`...), the inconclusive verdict (it reports to master), the
     inbox fill and the delivery marks, and the health (outbox depth, oldest entry age). Each
     verb takes its writer's rule, planned in Go on the values read and applied only while they
     are unchanged (the script re-checks them). Readings of §3:
     - **`reply`:** the entry it answers (`ref`) was addressed to the owner: a cmd entry whose
       target it is, a report to it, or a thread `ref` roots in which one was.
     - **`status`:** a pid and start count as verified only when they are the owner's own: on the
       dispatcher's host, the same boot, the holder shows the owner's live terminal of this project
       whose program is that process or an ancestor of it, both start times matching (the proof
       `closeBoundPane` uses). A process that merely exists proves nothing: a reviewer could
       otherwise claim an ancestor of every agent. The pane is that terminal's, never the payload's.
       Unproved, the status is applied without the identity or a pane (so it never replaces a
       verified one). A pid and start another agent's entry holds are refused.
       The turn flip, the session proof, `handoff` and `resume` need the stored verified process,
       as their CLI writers do.
     - **Not relayed:** `context`, `sessions` and `tokens` (the dispatcher writes them, no agent
       does) and `audit` (an audit line comes with the verb that writes it).
     - **The inbox:** an empty inbox starts where the role's subscribe group stands on `{p}:cmd`
       (else at its end); each copy carries `cmd_id`. The reviewer's subscribe moves to its inbox,
       and its wake count with it, in PR 3: until then the inbox fills unread.
     - **The delivery marks:** sent naming the inbox entry and its `cmd_id`; copied to the request
       on the board as JSON, never through a struct.
3. **The reviewer's CLI.** Verbs run as a reviewer go through the outbox and wait for the result.
   `broker.reviewers` defaults to `reviewer-codex`. This is the one Q3 then switches on.

## 8. Tests, on the disposable broker only

- **Direct writes are NOPERM** (the person): connected as `rev:<p>:reviewer-codex`, each of
  these fails with `NOPERM`:
  - `HSET <p>:agents master …`, `HSET <p>:agents reviewer-codex …`;
  - `XADD <p>:verdicts`, `XADD <p>:cmd`, `XADD <p>:status`, `XADD <p>:report`;
  - `HSET <p>:gate:foureyes`, `HSET <p>:board`;
  - `XADD <p>:outbox:foureyes` (another reviewer's outbox);
  - `XREADGROUP GROUP master … <p>:cmd`, `XACK <p>:cmd master …`;
  - every write `agentbus deliver` makes, taken from `TestACLInventory`'s record for deliver;
  - `EVAL`, `CONFIG SET`, `FLUSHALL`, `ACL`, `DEL` of a key outside its own;
  - a read of another project's key (`GET other:…`);
  - `SCAN 0`, `KEYS *` and `RANDOMKEY`.
- **No read outside `<p>:*`** (foureyes r3): each reviewer verb runs under the ACL recorder
  (`-tags aclrecord`, `TestACLInventory`). A key it touches outside `<p>:*`, such as a registry,
  a version or a host key, fails the test, and is either moved under the project or added to
  the user's read patterns by name.
- **What it may do succeeds:** `XADD` to its own outbox; subscribe's group create, read and ack
  on its inbox; its receiver and armed keys.
- **The relay:**
  - a verdict with no matching open challenge on the owner's gate is refused, and the ledger is
    unchanged;
  - a payload `from: foureyes` from reviewer-codex's outbox is recorded `from reviewer-codex`;
  - a status claiming master's PID is refused, and master's snapshot is unchanged;
  - an entry relayed twice is applied once;
  - the relay without the lease writes nothing (the fence);
  - an unknown verb is refused and audited.
- **The CLI:** applied gives exit 0; refused gives non-zero and the reason; no result in 10 s
  gives non-zero and "queued, not applied yet", never success.
- **Selection:**
  - a reviewer identity gets its own user; a process under it claiming master or nothing gets
    the same user;
  - an observer stays observer; another agent stays agent;
  - an unreadable ancestry gives `rev:<p>:-`, never agent;
  - an empty ancestry with no identity in the CLI gives `busmon`, as today (the person's shell);
  - **the wall at Connect:** with only `ReviewerPasswordFile`'s file readable (the other files
    absent from a faked home), a process selecting `busmon`, `dispatcher` or `agent` fails to
    connect. It is never logged in as the default user, even with `REDIS_URL`'s password set;
  - with no reviewer configured, today's users; with `broker.acl` `off`, every process connects
    as today.
- **The setting:** master, an observer or a delivering role in `broker.reviewers` is dropped
  with a warning; `config set broker.reviewers` is refused.
- **The files:** `users.acl` has the reviewer lines; `acl on` run again adds missing files,
  0600, and keeps the others; the rotation changes the reviewers' passwords.
- **The path (reviewer-codex r4):**
  - `ReviewerPasswordFile` resolves to `$XDG_STATE_HOME/agentbus/reviewer-auth/<p>/<role>/redis.env`;
    to `$HOME/.local/state/...` with `XDG_STATE_HOME` unset or relative; to "" with no absolute
    home, and for a project or role that is no valid name (`..`, `a/b`, empty); `-` for
    `rev:<p>:-`;
  - setup's `acl on`, `RotateUsers` and `ConnectAsContext` reach the same file: each, run in one
    faked home, writes or reads exactly that path (an inventory of the files touched), and none
    writes or reads under `~/.config/agentbus` for a reviewer user;
  - under the wall, in a faked home where `~/.config/agentbus` does not exist and only
    `reviewer-auth/<p>/<role>` is readable, a reviewer identity connects as `rev:<p>:<role>`;
  - a `redis-rev-<p>-<role>.env` placed in `~/.config/agentbus` with a different password is
    never read: the connection uses `ReviewerPasswordFile`'s, or fails when that is absent;
  - a reviewer-auth directory of mode 0755, a file of mode 0644, another owner, or a symlink in
    place of either is refused by `acl on` and by `Connect`, which never falls back to another
    user.
- **The new keys:** `agent` and `master` get NOPERM on `XADD <p>:outbox:reviewer-codex`,
  `<p>:inbox:reviewer-codex` and `<p>:outbox:reviewer-codex:result`.
- **Drift:** `TestEveryWrittenKeyKindIsClassified` stays. A new kind is not in any reviewer's
  key patterns, so it is denied to reviewers until the relay learns it.
- **The password wall:** the reviewer's file is written into its dedicated directory, 0600;
  `acl on` refuses reviewer users while the `default` user is on. The in-sandbox read test is
  step c's, not this build's.
- **Release gate:** `AGENTBUS_RELEASE_GATE=1`.
