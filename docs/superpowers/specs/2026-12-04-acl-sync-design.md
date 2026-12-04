# The broker's ACL kept in sync without the person typing `acl on` (acl-sync)

- Status: design note r4, spec only, approved at r3 by foureyes, reviewer-codex and security
  (subject `acl-sync-spec`, #1006); r4 records the person's answers (subject
  `acl-sync-spec-answers`). PR 1 built (task `acl-sync-1`, §11): Want, Plan, `acl check`, the
  lock, the drift line in `./setup.sh status` and at the end of `agentbus init`, which also
  applies the reviewer additions; PRs 2 and 3 not built.
  - r4: the person answered §12's four questions on ask `1796367607143-0`, each the recommended
    option (§12).
  - r2, foureyes r1 (reject) and security r1 (approve, S1-S5), each checked on a throwaway
    `redis:8-alpine` container:
    - **`~` is compared in the broker's canonical form** (§3, §5): `ACL GETUSER` rewrites rules
      (adds `sanitize-payload`, reorders a selector), so a literal compare drifts forever. The
      Want is canonicalized by the broker itself, through a probe user created and deleted inside
      one `MULTI`. A zero-drift-after-`acl on` test runs on both images (§10);
    - **the guard's narrowing is stated** (§5): it blocks removals only here;
    - **§7's unattended decision is Want against Want**, offline;
    - **`~` keeps the password and the connection** (§6): `ACL SETUSER <u> reset on #<live hash>`,
      no password file read (S3). Probed: an open connection keeps working, and the old password
      still logs in;
    - **the digest covers the full canonical rules and the acting build** (S1);
    - **the admin child is the binary beside busmon only** (S2);
    - **automatic additions are bounded by an invariant**, tested (S4);
    - **names are escaped** in every drift line (S5);
    - foureyes r1's other points: the first switch-on keeps the guard's whole refusal (§5), a
      `broker.reviewers` change is seen by busmon and status (§5), and the `~` test pins that the
      narrower rules apply to an open connection at once (§10);
    - the r2 approvals' nits: the compared flag is the Want's, and a `nopass` user's `~` is
      blocked (§3, §6);
    - reviewer-codex r2 (reject): automatic additions are `rev:` users only; a missing fixed
      role needs the person's yes, and a missing `admin` is blocked, never added (§6, §10); the
      sentence on writing a missing password file now applies to `rev:` users only (foureyes and
      security r3).
- Date: 2026-12-04. Author: architect. Base: origin/dev `d7c2e1d0`.
- Source: the person's typed directive `1796365695183-0` (to master), relayed as task
  `acl-sync-spec` (cmd `1796365710340-0`). Goal, in the person's words: the owner never has to
  remember or type `acl on`.
- Depends on `reviewer-acl-template-guard` (coder2, in flight): its definition of an **active
  project** and its refusal are reused here, not redefined (§5).
- Builds on: [reviewer-acl-user](2026-11-30-reviewer-acl-user-design.md) (§5 passwords,
  `acl on` run again), [broker-hardening](2026-11-21-broker-hardening-design.md) step 4b
  (`acl on|off`), [quiet-update-auto](2026-11-21-quiet-update-auto-design.md) (the unattended
  updater), [merge-ready](2026-11-29-merge-ready-design.md) §6 and quiet-update-drain §3 (how a
  typed yes is proven today).

## 1. Problem

With `broker.acl` on, the broker's users are whatever the last `./setup.sh acl on` made. Three
things move under them, and today each needs the person to remember a shell command:

| Event | What changes | Today |
|---|---|---|
| A new project (`agentbus init`, `busmon --new`) | `rev:<p>:-` and `rev:<p>:<role>` for each reviewer are missing | `acl on` run again; until then the project's reviewer cannot connect |
| `broker.reviewers` changed (config.toml, by hand) | users to add, or to remove | `acl on` run again (it adds **and** deletes) |
| A release whose `ACLRules` differ (a new key kind, a kind moved to dispatcher-only…) | every live user's rules are stale: a new kind is NOPERM until remade | `acl off`, then `acl on`: every password regenerated, the broker recreated |
| A project's template gone from this host | its reviewer users look stale | `acl on` **deletes** them and their files (the template guard now refuses) |

And nothing tells the person that the live users and what this host would make have drifted.

## 2. The person's side

- **They see it.** One line, the same everywhere it is shown:
  `ACL out of sync: +2 to add, -1 to remove, ~3 rules to update`, followed by the exact lines
  (`+ rev:demo:reviewer-codex`, `- rev:old:reviewer-codex`, `~ agent (+~*:outbox:*:result)` …).
  Shown in `./setup.sh status`, busmon's Health page (F5) and a busmon **Needs you** row, and at the
  end of `agentbus init`.
- **Reviewer additions happen on their own.** A new project or a new reviewer: its users are created the
  next time a person-side process looks (§4), no broker cut, no existing password touched. One
  audit line per user, shown in Activity.
- **Removals and rule changes wait for them.** busmon's Needs you row lists them; the person
  presses one key, reads the list again in the confirm box, types `yes`. Nothing to type in a
  shell.
- **The guard stays.** An active project with no template on this host: nothing is removed, and
  the row names the template (`no template for project demo here: ~/.config/agentbus/projects/demo.toml`).
- **`agentbus update` carries it.** A release whose rules differ shows the ACL diff in the
  update's plan; the update's one typed yes covers it. No separate `acl off`/`acl on`.
- **`./setup.sh acl on|off` stays**, documented as the low-level fallback (first switch-on, a
  broker that does not start on `users.acl`, a full remake).

## 3. Vocabulary

- **Want:** the users this host's broker should hold, each with its rules: the fixed roles
  (`bus.ACLRoles`, rules `bus.ACLRules(role)`) and the reviewer users (`ReviewerUsers` with the
  owner checkout's manifest, rules `bus.ReviewerACLRules`). A pure function of the binary, the
  person's config (`broker.reviewers`), the project templates and the roles manifest. No broker.
- **Live:** the broker's users and their rules, read as admin (`ACL LIST`).
- **Drift:** `Plan(want, live)`, three kinds:
  - **`+` addition:** a wanted user the broker lacks;
  - **`-` removal:** a live `rev:` user the host no longer wants. Only `rev:` users are ever
    candidates: a fixed role, `default` or an unknown user is never removed by the sync (an
    unknown user is reported as `? <name>`, left alone);
  - **`~` rule change:** a user in both whose live rules differ from the wanted rules, both in
    the broker's **canonical form** (below). Passwords are never part of the compare.
- **Canonical form:** what `ACL GETUSER` returns for `commands`, `keys`, `channels` and
  `selectors`, plus the `on`/`off` flag. The flag compared is the **Want's** (every wanted user is
  `on`), never the probe's, which is always `off` (foureyes and security r2). Redis rewrites rules on the way in, so a literal rule
  string is never compared. The Want's canonical form comes from the broker itself: in one
  `MULTI`, `ACL SETUSER <probe> off resetpass <wanted rules>`, `ACL GETUSER <probe>`,
  `ACL DELUSER <probe>`. The probe (`aclsync-probe-<16 hex>`) is `off`, has no password, is never
  visible to another client (the transaction is isolated) and never saved (no `ACL SAVE`).
  Probed on `redis:8-alpine`: the probe's and a live user's canonical rules match for the same
  input. A leftover probe (a broker crash mid-`EXEC` cannot leave one, but a later version might)
  is listed as `?`, never acted on.
- **Blocked:** a reason the drift cannot be acted on (§5's guard, `default` user on, Redis < 7,
  not the broker's owner). A blocked drift is still shown.
- **Digest:** the first 16 hex of SHA-256 over the acting build's id and, for each drift line
  sorted, its kind, its user and the **full canonical wanted rules** (none for a removal). The
  shown line is a summary; the digest binds what is applied (security S1). A binary changed
  between the confirmation and the apply gives another digest. A confirmation carries it, and an
  apply whose fresh plan has another digest refuses.

## 4. Who holds the admin password (settled)

**No unattended process ever holds admin.** The admin password file (`redis-admin.env`) is read
only by a process on the **admin entry** (`bus.ACLEntryAdmin`), which `ACLUserFor` already refuses
when the process has an identity or a registered agent among its ancestors. That stays the single
gate. This spec adds **no new reader** of the admin file outside the person's own process tree.

| Process | Holds admin | Acts |
|---|---|---|
| `./setup.sh status`, `acl on/off`, rotation | yes (setup, today) | as today, plus the drift line |
| `agentbus init` (the person's command), `busmon --new` | yes, through the `acl sync` child (below) | additions, at its end |
| busmon on the broker's host | **no**: it spawns `agentbus acl check` / `acl sync` as children | reviewer additions without a key; everything else on the person's key + typed yes |
| `agentbus update` (manual, the person's yes) | yes, through the **target** build's `acl sync` child | the diff shown in the update's plan |
| dispatch, missions, holder, the updater service, sentinel | **never** | none. The unattended updater refuses a release that needs an ACL change (§7) |
| any agent | **never** (refused by the admin entry) | none |

- **The child verbs** (new, `cmd/agentbus`, entry `ACLEntryAdmin`, the same refusal as backup and
  restore): `agentbus acl check [--json]` (read only) and `agentbus acl sync --adds` /
  `agentbus acl sync --all --expect <digest>`. They are busmon's and init's, not the person's daily
  commands; documented, not advertised.
- **Which binary (security S2):** busmon runs only the `agentbus` beside its own executable,
  resolved with `EvalSymlinks`, and refuses otherwise: no `PATH`, no `AGENTBUS_BIN`. `agentbus
  update` runs the target build's child by its absolute install path.
- **Why a child and not busmon itself:** busmon runs for days and is `ACLEntryBusmon`. Keeping the
  admin password out of its memory and its broker user, and the admin login inside a short process
  that re-checks its ancestry on its own, keeps busmon's rights as they are.
- **Residual, stated:** every agent runs as the person's OS user and can read
  `~/.config/agentbus/redis-admin.env` today. The ancestry refusal holds against an honest agent,
  not a hostile one; the hostile case is the sandboxed reviewer, whose wall (reviewer-acl-user §5)
  is unchanged by this spec. Nothing here widens who can read the file.

## 5. Detection and the guard

- **One check, `acl check`:** load Want, log in as admin, canonicalize it (§3's probe), read Live
  with `ACL GETUSER` per user, Plan, and report the drift, its blocked reasons and its digest. It
  writes nothing durable: the probe lives and dies inside one transaction. Password hashes are
  read only by `acl sync` for `~` and never appear in `--json`, Health, the audit or a report.
- **A change to `broker.reviewers`** (foureyes r1, 6): `agentbus config set` refuses that key
  (`PersonOnly`), so the person changes it in `config.toml` by hand. busmon's fingerprint and
  `./setup.sh status` are what see it; any person-side command that does write it in a later
  build prints the drift line at its end.
- **Inputs fingerprint:** busmon re-runs the check when the cheap local fingerprint changes
  (template directory listing, `broker.reviewers`, the owner's roles manifest mtime, its own
  build), at its start, on F5, and otherwise every 10 minutes (a user changed out of band). The
  fingerprint is read without the broker.
- **Where it runs:** only where `BrokerOwner` says this install owns the broker. Elsewhere the
  check answers `managed from <owner dir>` (another checkout on the host) or
  `checked on the broker's host only` (a busmon reached over an SSH tunnel) and never computes a
  Want from the wrong host's templates.
- **The guard (`reviewer-acl-template-guard`):** when an active project, as that PR defines it
  from broker facts, has no template here, the drift is **blocked for removals**: no `-` is ever
  applied, the row names each missing template. Additions and `~` are not blocked by it.
  - **A narrowing, stated:** that PR makes `./setup.sh acl on` refuse **as a whole** on a
    missing template. The sync refuses only its removals, because an addition and a re-rule
    remove nobody's access to a project. `./setup.sh acl on` itself keeps that PR's whole
    refusal: the fallback stays the conservative path.
  - **The first switch-on** (`./setup.sh acl on` on a broker still on `requirepass`) is not
    the sync's: it creates every user from scratch, and that PR's whole refusal applies to it
    unchanged. The sync runs only while the broker's users are live.
- **Other blocks:** `default` user on while `broker.acl` is on (as `acl on` refuses today), a
  Redis older than 7 (reviewer users need selectors), admin not logging in. Each is one row in
  Health, none acts.
- **`broker.acl` off:** there are no users to keep. The check answers `broker ACL off: nothing to
  sync`, no Needs you row, no drift. If config and broker disagree (`broker.acl` on, the `default`
  user still logs in; or off and `users.acl` present), Health shows the mismatch and points to
  `./setup.sh acl on|off`; nothing is fixed automatically.

## 6. Acting

- **Reviewer additions (automatic):** `acl sync --adds` applies only `+` lines of `rev:` users.
  For each such user, its password file is written if missing (an existing file kept,
  `reviewerPasswords`), then `ACL SETUSER` with its rules, then one `ACL SAVE`. No existing user is
  touched, nobody is disconnected. A fixed role's password file is never written by the sync.
  - **The invariant that allows it (security S4):** the Want's inputs (the templates directory,
    `broker.reviewers` in config.toml) are files any process of the person's OS user can write.
    An automatic `+` is therefore bounded: its name is `rev:<ValidName>:<ValidName or ->` and
    nothing else, and its rules are the binary's own (`ReviewerACLRules`), never read from an
    input. A `rev:` user is weaker than any agent user (its project's reads, its own outbox).
    `Plan` emits no automatic `+` outside that set, tested.
  - **A missing fixed role is never added automatically (reviewer-codex r2):** `bus.ACLRoles`
    holds `admin`, which is stronger than any agent. A missing `master`, `dispatcher`, `agent`,
    `busmon`, `ping`, `observer` or `concierge` is a `+` that only the person's key + typed yes
    applies (`--all`), set from its existing password file, refused when the file is missing.
    A missing `admin` is never added by the sync at all: it is a **blocked** line (`admin missing:
    ./setup.sh acl off, then acl on`), and the sync could not log in to add it anyway.
  - **Called:** by busmon when its check shows a reviewer `+` and nothing blocks additions; at the
    end of `agentbus init` and `busmon --new` (the person's commands); inside `./setup.sh acl on`
    run again, as today (`aclReconcileReviewers`, its deletes now behind the guard).
- **Removals and rule changes (the person's):** busmon's Needs you row shows the drift. One key
  opens a confirm box with the exact lines and their digest; the person types `yes`. busmon then
  runs `acl sync --all --expect <digest>` as its child. The child plans again; a different digest
  refuses (`the drift changed since you confirmed: look again`) and busmon shows the new one.
  - `-`: `ACL DELUSER` (Redis closes that user's connections), then its password file removed.
  - `~`: `ACL SETUSER <u> reset on #<hash> … <rules>`, with each SHA-256 hash `ACL GETUSER`
    returned for that user (security S3). The password stays exactly what it was, no password file
    is read.
  - **A `nopass` user is never re-ruled (security r2, n2):** `GETUSER` shows it no hash, and
    `reset on` with none would lock it out. Its `~` is blocked and shown (`nopass: fix by hand`);
    the sync is never the step that keeps or adds a passwordless login. Probed on `redis:8-alpine`: a
    connection authenticated before the re-rule keeps answering, and the old password still logs
    in. Only a connection subscribed to a channel the new rules drop is closed by Redis; no fixed
    role's or reviewer's rules grant channels.
  - one `ACL SAVE` at the end; a failure before it leaves the file as it was (a restart reloads
    the old users) and is reported with what was applied live.
- **Names on screen (security S5):** every user name in a drift line, the confirm box, Health
  and the audit goes through `ValidName` per part, or is shown escaped (`%q`) and marked
  `? (unknown)`. A live user's name is arbitrary text, and the person confirms against it.
- **How the typed yes is proven:** it never leaves the person's process tree. busmon reads the key
  and the typed `yes` from its own terminal and passes the digest to its own child, which checks its
  ancestry before it reads the admin file. No Redis key, no `typed=yes` reply, no ask carries
  this approval, so there is nothing an agent can forge on the bus: unlike the merge yes and the
  drain yes, which cross processes and need busmon's `aclPersonOnly` proof keys. An agent running
  `acl sync --all --expect …` itself is refused by the admin entry.
- **One writer at a time:** `acl sync`, `acl on/off`, the rotation and the update's ACL step take
  one host lock (`<state>/agentbus/acl.lock`, `flock`). A second one waits 10 s, then refuses.
- **Audit and Activity:** every applied line is one `{p}:audit` entry, action `acl-sync`, with the
  user, the kind (`add`, `remove`, `rules`), who confirmed (`auto` for additions) and the digest.
  `rev:<p>:*` lines go to project `p`; fixed-role lines go to every registered project. busmon's
  Activity shows them; a refused or failed sync is audited the same way with its reason.

## 7. `agentbus update`

- **Knowing without the broker (foureyes r1):** both builds compute their Want with no broker,
  as raw rule strings. The update compares the **target's Want against the current build's
  Want**, raw: any difference, while `broker.acl` is on, means the release changes the ACL. This
  is the only test the unattended updater runs (no admin, no broker read). Raw strings may differ
  where the canonical forms agree; that errs towards "needs you", never towards silence.
- **The plan's lines:** the manual update then runs the target build's `acl check --json` (admin
  child, the person's tree), which canonicalizes against the live broker, and shows its drift
  `ACL: ~N rules, +A, -R` and its digest in the plan.
- **Manual update:** after the swap and before it restarts the services, the update runs the
  target build's `acl sync --all --expect <digest>` as its child. The digest is the one computed
  against Live at plan time, so the person's one typed yes covers exactly the lines shown. A
  different digest at that moment stops the update before the restart and rolls back (the
  update's existing rollback), the ACL untouched.
- **Rollback:** runs the previous build's `acl sync --all` for the drift that build computes,
  within the rollback's own yes. A user the update removed comes back as an addition with a new
  password file.
- **A release that needs a full remake** (a change `ACL SETUSER` cannot make: `users.acl`'s
  `default` line, `ping.pass`) carries `docs/releases/<tag>.acl` with the word `remake`. The manual
  update then runs `acl off` then `acl on` inside the same yes, says so in the plan, and restarts
  the services after it. This is the person's point 5; with `~` sync it should be rare.
- **The unattended updater** (`updates.auto = install`) never holds admin: a release with any ACL
  drift, or a `.acl` file, while `broker.acl` is on, is not installed and reported `vX needs you
  (broker ACL rules change)`, as a `.migrate` release is today (Q2).

## 8. Several checkouts and hosts

- **Several checkouts on one host:** the Want reads the person's config and templates, the same
  from any checkout, and the **owner checkout's** roles manifest. Only the owner acts; another
  checkout's status says `managed from <dir>`.
- **The broker on another host than an agent's project** (SSH tunnel): the reviewer's password
  file must be on the reviewer's host, and the admin act on the broker's. Provisioning a reviewer
  user across hosts is out of scope; the guard reports the remote project as an active project
  without a template here, and its users are neither added nor removed.

## 9. Interfaces (seams)

One deep module in `setup` (its package is admin under `ACLRoleOf`), three entry points:

```go
// Want is the users this host's broker should hold, with their rules.
func Want(getenv func(string) string, m *rolecfg.Manifest) (ACLWant, error)
// Plan is the drift between want and live; pure.
func Plan(want ACLWant, live []LiveUser, active ActiveProjects) Drift // Drift{Lines, Blocked, Digest}
// Sync applies drift's lines allowed by scope (AddsOnly or All with the expected digest),
// re-planning first under the host ACL lock.
func (in *Installer) Sync(ctx context.Context, scope SyncScope, dial UsersDialer) (Drift, error)
```

- `ACLUsers` (the existing interface `UsersDialer` returns) gains `Rules(user)` beside `Users`, `SetUser`, `DelUser`, `SaveACL`.
- `aclReconcileReviewers` becomes `Sync` with the guard; `acl on` run again calls it.
- busmon gains a host-local **Needs you** source (not a bus ask: an ask is answerable by agents),
  and a Health line; both from `acl check --json`.

## 10. Tests

- **`Plan`, pure, table-driven:** each of `+`, `-`, `~`, `?`; `default` and fixed roles never `-`;
  the guard blocks `-` only; the digest is stable over order and changes with any line, with any
  wanted rule of a line, and with the build id (S1).
- **The automatic-addition invariant (S4, reviewer-codex r2):** a template named `evil..`, a
  `broker.reviewers` naming `master`, an observer or an invalid name: `Plan` emits no automatic
  `+` outside `rev:<ValidName>:<ValidName or ->`. A live broker missing `admin` gives a blocked
  line and no `+`, under `--adds` and `--all` alike; one missing `agent` gives a `+` that
  `--adds` leaves alone and `--all` applies.
- **Zero drift after `acl on` (foureyes r1), on `redis:8-alpine` and `valkey/valkey:8`:** a fresh
  `acl on` then `acl check` reports no line. The same for a broker whose reviewer users were added
  by `acl sync --adds`. This is the canonical form's proof; a literal compare fails it.
- **`~` keeps what it must, and narrows at once:** a connection authenticated as the user before
  the re-rule answers `PING` after it, and a write the new rules drop is `NOPERM` on that same
  connection at once (Q1's reason); the old password logs in after it; no password file is opened (inventory).
- **The flag and `nopass`:** a wanted user `on` whose live user is `on` with the same canonical
  rules is no drift (the probe's `off` is ignored); a live `nopass` user with other rules is a
  blocked `~`, and `acl sync --all` leaves it untouched.
- **Names (S5):** a live user `"a\nb"` is shown escaped and never as two lines.
- **`Sync`, on the disposable broker only** (`AGENTBUS_TEST_REDIS_URL`, with a test `users.acl`):
  - `--adds` creates the user, keeps an existing password file, disconnects nobody (a connection
    as `agent` opened before still answers `PING` after);
  - `acl check` leaves no probe user and no change in `users.acl`;
  - `--all` with a stale digest changes nothing; with the right one, deletes, re-rules with the
    same password (a login with the old password works after `~`), saves;
  - a removal blocked by a missing active template removes nothing;
  - two syncs at once: the second waits, then refuses (the lock).
- **The entry:** `acl check` and `acl sync` under an agent identity or ancestor are refused before
  any password file is read (an inventory of files opened, as `acl on`'s test). busmon refuses an
  `agentbus` that is not beside it (S2).
- **busmon:** the Needs you row and Health line from a faked `acl check --json`; the confirm box
  passes the digest it showed; a refused digest re-shows. Goldens.
- **update:** a target whose `acl want` differs puts the lines in the plan; the sync runs between
  swap and restart; a digest change rolls back; the auto updater refuses such a release.
- **ACL off:** check reports off and no row; no sync is attempted.
- `AGENTBUS_RELEASE_GATE=1` and the update-from-previous check: the new verbs are additive.

## 11. Build, three PRs from origin/dev

1. **Want, Plan, `acl check`, the lock**, and the drift line in `./setup.sh status` and at the end
   of `agentbus init`. `aclReconcileReviewers` rebuilt on `Plan` behind the guard. Read only, plus
   additions from init.
2. **`acl sync`** (adds, all with digest, `~` with kept passwords, audit) and busmon's Health line,
   Needs you row, confirm box and automatic additions.
3. **`agentbus update`**: the plan's ACL lines, the sync between swap and restart, rollback, the
   `.acl` remake marker, the unattended updater's refusal. Operator-note fragment and the
   `acl on` fallback documented.

## 12. Questions for the person (through master)

1. **Q1, rule changes outside an update** (a `go install`, a hand-installed build): treat `~` like a
   removal, on the person's key + typed yes (recommended: a narrowing can cut a running agent), or
   apply `~` automatically like reviewer additions. A missing fixed role is not in question: it
   always takes the person's yes, and a missing `admin` is never added (§6).
2. **Q2, the unattended updater:** a release that changes the ACL is not installed at night, `vX
   needs you` (recommended: admin is never unattended); or give the updater service the admin
   password, which makes a long-running service admin-equivalent.
3. **Q3, point 5's mechanism:** an update re-rules the live users in place, passwords kept, broker
   not recreated, and runs `acl off`/`acl on` only for a release marked `remake` (recommended); or
   `acl off`/`on` every time the rules change, which regenerates every password and recreates the
   broker.
4. **Q4, a busmon not on the broker's host:** shows `checked on the broker's host only`
   (recommended for now); or the check publishes its result in a host key for remote busmons,
   which needs a new key class and its writer.

### The person's answers (typed, 2026-12-04)

Each is the recommended option, as master relayed it (cmd `1796368018261-0`) with the bus entry
of the typed answer:

- **Q1:** a rule change (`~`) outside an update waits for the person's key + typed yes, like a
  removal (`1796367925973-0`).
- **Q2:** the unattended updater does not install a release that changes the ACL, and tells the
  person (`vX needs you`) (`1796367937867-0`).
- **Q3:** an update re-rules the live users in place, passwords kept, broker not recreated;
  `acl off`/`acl on` only for a release marked `remake` (`1796367949778-0`).
- **Q4:** a busmon not on the broker's host shows `checked on the broker's host only`
  (`1796367965820-0`).

The body above already describes each of these; nothing else changes.
