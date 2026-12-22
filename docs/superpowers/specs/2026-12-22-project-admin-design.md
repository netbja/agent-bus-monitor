# Project administration: identity, life cycle, commands (project-lifecycle, steps 3 to 7)

- Status: r2, a design to agree on before its tests (r2: what says that a life is over, §2; a delete run again, §6.3).
  §11 holds the person's questions; their answers change some tests, so the acceptance tests (§10) are written step by
  step after them, each before its code.
- Mission: `docs/mission-master-agentbus-busmon.md`. Test names SEC-, DEL- and CLI-Txx are its §10.
- Follows `2026-12-22-project-lifecycle-design.md` ("part 1"), whose P0a and P0b ship first and alone.
- Base: origin/dev `7f1e1bb31`. The code cited was read there or at `cb920c677`; the cited lines are the same.

## 1. Words

- **Name**: what the person types. It can be used again.
- **Life**: one existence of a project under a name, from its creation to its delete. `{p}:project-id` names
  it (part 1, §2.1). The **current life** is the one the broker names. A **past life** is one whose delete is recorded
  (§2.2). Any other id found on a disk is **unknown**: it may be alive on another broker.
- **Set apart**: kept on a disk, read by nothing, until a purge or a recovery by hand.
- **Reset** empties the activity streams of the current life. **Delete** ends the current life and keeps what is
  needed to bring it back. **Purge** erases what Agent Bus holds of one life.

## 2. Identity from the creation on (SEC-02)

### 2.1 The claim

`create`, `up` and `start` claim the id themselves when the name has no key on the broker, before they write anything:
a create-only write by the person's broker user. A name that has keys and no id is an older project: its
dispatcher claims, as in part 1. Whatever the order, one id wins and all use it (SEC-T11). The three are the person's:
`create` refuses an agent caller as `up` does (`cmd/agentbus/hostrelay.go`). A new project may not take the name of a
folder that Agent Bus keeps beside the projects': `logs`, `updates`, `codex-rules`, `reviewer-auth`.

### 2.2 What says that a life is over

**The delete says it, where it happens.** The script that removes the keys writes, in the same step, the id and the
time in `_agentbus:deleted`, a hash of the broker outside every project (a name starts with a letter). Only the
person's users can write it: every other user's rules list the kinds it writes (`aclWrites`, `bus/acl.go`), and this
is none of them. The delete also records it on its machine, in `past/<id>/life.json`. A restore of that id removes both.

**A life is past only when one of the two names it.** That the broker shows another id proves nothing: two brokers can
each have a project of that name, and share this disk (SEC-T04; security, S1).

### 2.3 The mark

Services, run files and logs are bound by the name, so a machine serves one life of a name at a time. A mark,
`<state>/agentbus/<p>/life`, says which. It is compared with the broker's id before those files are read:

| The mark | On the broker | `create`, `up`, `start` | A service that starts |
|---|---|---|---|
| the id | the same id | go on | goes on |
| an id | another id or none; the mark's id is past | close that life here (§2.4), then go on | stops |
| an id | another id or none; the mark's id is unknown | refuse: it may be alive on another broker | stops |
| none | no id, and no other key | set the files apart in `past/unknown-<time>/`, claim, mark | claims, marks (part 1) |
| none | no id, but keys: an older project | mark after its claim | claims, marks |
| none | an id, and `history/<id>/` is here: this machine served it | mark | marks |
| none | an id, and `history/<id>/` is not here | set the files apart in `past/unknown-<time>/`, mark | stops |

- **Stops**: it exits 0, moves nothing, and says `agentbus up <p>`. Its unit stays stopped (`Restart=on-failure`,
  `service/systemd.go:52`), even one started at login. Only the dispatcher writes a mark; a conductor or a holder with
  no mark goes on as today. A running service does the same when the id changes under it, as the dispatcher does today
  when its project is gone (`cmd/agentbus/dispatchcmd.go:173-179`). So no old unit, with the old template and the old
  `.env`, serves the new project (SEC-T08); `up` rewrites both.
- **Refuse** names the other life and two ways on: use its broker, or `up --set-apart <id>`, which closes it here and
  erases nothing. It is also what a broker that lost its data gets, with `agentbus restore` named first.
- While a service or a holder of that name runs here, `up` moves nothing: it stops and says why.
- `agentbus restore` follows the column of `up`, with the backup's id.

### 2.4 Closing a life on a machine

One function, for a delete, for a delete made elsewhere, and for `up`: rows 9, 10 and 23 of §5 move to `past/<id>/`;
the folder of row 6 and rows 11, 24 and 25 are removed; `history/<id>/` stays where it is, under its id. `up` rewrites
row 13 and keeps row 14, the person's settings for that name. A mission's folder is one that holds `integration`,
`check-*` or `logs`; a change may no longer be named `history`, `past` or `life`.

### 2.5 What else is bound to the life

Every local file that holds a project's ids or words: `history/<id>/` (part 1), the busmon cache (its
`project_id`; another id reads as no cache), and pasted images, in `attachments/<id>/`. Today nothing says which
project an image belongs to (`cmd/busmon/clipimage.go:172`).

**Not adopted: the mission's `projects/<project_id>/` tree.** Units, logs, holders and restart budgets are
named by the project in the service manager, on disk and in older builds that still run during an update.
Moving them all breaks each of those for no more isolation: they hold no conversation, and the mark takes
them away from the next life.

## 3. Past lives

`agentbus -p <p> info` lists what this machine has under a name, and `agentbus projects --past` does for every name:
short id, dates, size, where, its backup, and `deleted <date>`, `unknown` or `legacy` (`history/*.jsonl`). They are
found, not registered: `history/<id>/` other than the current one, `history/*.jsonl`, `past/*/`, and the backups.
`past/<id>/life.json` holds: name, id, broker (no password), time, backup, other hosts, and the steps done.

**How long they stay** (§11, Q1): each day file as long as a live archive's, `history.keep_days` (90 days when it is
0), a `past/` folder that long after its delete. Today only a project's own dispatcher prunes
(`dispatch/history.go:104`), and a deleted project has none. So **any dispatcher of the machine does it once a day,
for every name**, under one lock, as the scheduled backup is made (`backupLock`,
`internal/dispatchsvc/backupschedule.go`). It goes by age alone, so it needs no proof that a life is over: a sleeping
project's own dispatcher would remove the same files at its next start. With no dispatcher on the machine nothing is
removed; `--past` shows the ages.

**The backup a delete made is not removed by age or count.** Today the newest archive is protected per name
(`NewestCovering`, `backup/run.go:292`), so a new project of that name takes the protection away. It becomes per id.

**Recovery by hand** (SEC-04): `agentbus -p <p> history adopt <id|legacy>`, the person's alone. It shows the dates and
the count per stream, whether that life was deleted, and how many entries are older than the current life; no text.
It asks for the project's name. It holds the dispatcher's lease meanwhile, so it is refused while a dispatcher runs.
It adds to the current archive the entries it does not have, by stream and id, in a copy that replaces the archive by
one rename. The source stays, and the archive's `cursor.json` records it, so that a purge of the source can tell. A
deleted project comes back by `agentbus restore`, not by this.

## 4. Migration (SEC-04)

| What | From → to | By | Run twice, or stopped halfway |
|---|---|---|---|
| the id | none → claimed | the dispatcher's first pass | same id |
| the archive | `history/*.jsonl` → a copy of what is proved, in `history/<id>/` | the same pass | done once; started again if incomplete |
| the busmon cache | no id → the id, if one of the stream ids it holds is still live; else it starts empty | busmon, on opening | same result. Cost: read marks may be lost once |
| anything else | stays where it is | | |

**Older builds.** None can bring an old conversation into a new build: a new build never reads what they write.
- An older dispatcher appends to `history/*.jsonl` and writes `archive-id`; an older restore writes to `history/`.
- An older busmon or agentbus still shows by name: update every machine. The health check `builds` warns when a
  service record shows a build older than P0a (`bus.ServiceRecord` has its build).
- Nothing on the broker can refuse an older reader, so none is claimed.

**Going back.** `agentbus update --rollback` as today. The older build finds its archive as it was, without what was
archived since, and the defect is back. After the next update the new archive goes on where it was.

## 5. Inventory (SEC-03), and what each operation does to it

"By name" is safe only because of the mark (§2.3). Rows 1 to 6 belong to the broker, the others to
the person's account. Shared with other projects: rows 14, 16, 17, 19, 22 and 25. **After a restore**, rows 1 to 3, 5
and 7 come back under the same id, 14 and 15 as `restore` does them today, and nothing else.

| # | Data | Where | Bound by | Kept | Reset | Delete | Purge | In a backup |
|---|---|---|---|---|---|---|---|---|
| 1 | activity: `status` `report` `notify` `cmd` `events`, their groups and pending entries | broker | keys | capped | **emptied**; groups stay, unread is lost | removed | removed | yes |
| 2 | audit: `verdicts`, `gate:*`, `audit`, `swaps`, `health:log` | broker | keys | capped | kept | removed | removed | yes |
| 3 | work: board, plan, asks, ideas, retros, missions, onboarding | broker | keys | the project's life | kept | removed | removed | yes |
| 4 | run state: leases, agents, wakes, services, quota | broker | keys | the project's life | kept | removed | removed | with `--with-runtime` |
| 5 | `project-id` | broker | key | the project's life | kept | removed | removed | yes |
| 6 | reviewers' broker users, `reviewer-auth/<p>/` | broker, state | name | the project's life | kept | folder removed; users at the next `acl sync` | same | no |
| 7 | the archive `history/<id>/` | state | id | `history.keep_days` | **kept, and still shown** | set apart where it is | removed | yes |
| 8 | the archive of older builds `history/*.jsonl` | state | nothing | §11, Q1 | kept | kept | only with `--id legacy` | no |
| 9 | run files: `run.json`, `suspend*.json`, `auto-resume.json`, `offers.json`, `*.restarts`, `*.terms`… | state | name | the project's life | kept | to `past/<id>/` | removed | no |
| 10 | logs, `logs/<p>-*.log`, missions' test logs, `codex-rules/<p>.log` | state | name | rotated | kept | to `past/<id>/` | removed | no |
| 11 | busmon cache, onboarding key (`up-<p>.lock` is empty and stays) | cache | id; name | the project's life | kept | removed | removed | no |
| 12 | pasted images | cache | id (new); none (old) | pruned by age | kept | kept | new ones removed, old ones cannot be told | no |
| 13 | services' units, `services/<p>.env` | config | name | installed | kept | removed | removed | env: `--secrets` |
| 14 | `[project.<p>]` in `config.toml` | config | name | the person | kept | removed | removed | yes |
| 15 | the template; worktrees | config; checkout | name | the person | kept | only with `projects.delete_files`, as today | same | template |
| 16 | backups | `backup.dir` | names, ids (P0b) | `backup.keep` | kept | one added, none removed | §11, Q2 | |
| 17 | the person's memory: what it cites from the project | data | name and entry id | the person | kept | kept | kept, counted | no |
| 18 | clients' own transcripts (Claude Code, Codex…), code indexes | their folders | working directory | theirs | kept | kept | **kept, said** | no |
| 19 | Redis's own dump on disk, broker snapshots of an update | broker | all projects | next save; update | | until then | **until then, said** | |
| 20 | the Git repository, pull requests, notifications sent, the system journal | outside | | | kept | kept | **kept, said** | |
| 21 | rows 7 to 13 on another host | there | | | kept | kept, named | **kept, named** | |
| 22 | role prompts by hash (`launch/`), context counts by session, the holder's sockets | cache, run folder | nothing | overwritten; logout | kept | kept | **kept, said**: no conversation in them | no |
| 23 | missions' worktrees, `<state>/agentbus/<p>/<change>/integration`, `check-*` | state | name | the mission | kept | to `past/<id>/`, by `git worktree move` | removed when clean; one with uncommitted changes **is kept, said** | no |
| 24 | Codex's rules for the reviewers, `$CODEX_HOME/rules/agentbus-<p>.rules` | Codex's folder | name | the project's life | kept | removed | removed | no |
| 25 | the project's entry in busmon's `last-project` and in `notify-last.json` | cache, state | name | overwritten | kept | removed | removed | no |

- **Row 23** matters to the next life: `ensureIntegrationWorktree` (`mission/integrate.go:20`) takes the folder that is
  there without looking at its branch. `git worktree move` keeps git's link and uncommitted changes, where a plain move
  leaves the entry `prunable`; `git worktree remove` refuses a tree with changes (probe, git 2.56.1).
- **Row 24** too: it lets the old reviewers' commands run with no question, and is replaced only when a role with
  `reviewer_rules` on starts (`rolecfg/codexrules.go:138`).

Rows 18 to 22 are why a purge never says "everything is erased". It ends with that list. Nothing here is under a duty
to be kept: `audit.retention` is a maximum age, and today's delete removes the audit with the other keys. It
stays in the delete's backup.

## 6. The operations

### 6.1 One core, two faces

`internal/project` holds the only definition; `agentbus` and busmon show it:

- `Plan(ctx, op, target)` reads and changes nothing. It is `--dry-run`, the panel, and the text before the question:
  what is removed, set apart, kept and why, the other hosts, and the refusal when there is one.
- `Apply(ctx, plan)` checks again everything the plan states, then acts. A plan whose life, keys or paths are no
  longer true is refused, not adapted. It returns a result: `done`, `nothing`, `refused`, `partial` or `failed`, with
  the steps done and what is left.

It takes over, unchanged in behaviour: `deleteProjectNow`, `realQuiet`, `remoteUnitHosts` (cmd/busmon) and
`projfiles`. The scripts stay in `bus`.

**The target** is a name given on the command line, and the life the plan read. No target, or two that differ
(`agentbus -p a delete b`), is refused before any read, exit 2 (DEL-T03, T04). `AGENT_BUS_PROJECT` and the last
project used never count.

**The life is checked where the keys go.** `deleteIfQuiet` and the reset's trim take the id the plan read and refuse
when the key says another, in the same script as the lease and service checks (DEL-T15). Nothing else of
`DeleteProjectIfQuiet` changes.

**Its end is written there too** (§2.2), in that same script.

**One at a time on a machine.** Delete, purge and adopt hold the lock `up` takes (`relaunch.ProjectLock`,
`relaunch/role.go`) from the checks to the end, so a project made again here meanwhile waits, and its new files are
not taken for the old one's. Closing a life moves only files whose mark is its id.

**Paths** (DEL-T08). Only the names of §5, each opened below its own folder with `os.Root`, which refuses to leave it:
the project's folder, and each shared one (`logs`, `codex-rules`, `services`, the caches, Codex's rules). `os.Root`
follows a link at its own root, so that is checked first with `Lstat`. In a shared folder a name is **exact, built
from the known kinds** (`SuperviseLog`, `service/paths.go:70`), never a pattern: `demo-*.log` is also a log of
`demo-2`. A link is removed, never followed. A file whose name is not in §5 stays and is listed. A folder goes only
when it is empty.

### 6.2 Reset

Trims row 1, on a running project too, as `busmon --reset` does. Before the question it says what surprises: **the
archive keeps the conversations and busmon still shows them**, and messages an agent has not read yet are lost.

### 6.3 Delete

1. Refuse unless quiet (`realQuiet`, as today) and the caller is the person (§6.5).
2. Show the plan; the person types the project's name.
3. Back up, then read the archive back whole, as `restore` does, and check that it holds this life. A failure
   stops here, with nothing deleted (DEL-T02).
4. Write `past/<id>/life.json`: begun. A project with no id yet, never started since the fix, gets one here; its
   archive is then `legacy`, which the backup leaves out (part 1, §2.5), and the plan says both.
5. Remove this machine's services, then the keys, in the script; then look for keys that came back.
6. Close the life here (§2.4); remove rows 13 and 14; row 15 as set.
7. Record the end in `life.json`, and name the other hosts and what to run there.

**What step 5 finds** (`cmd/busmon/main.go:387-418` keeps its words):

| After the script | Then |
|---|---|
| refused: a lease or a service came back | `refused`; as today, it says that the services were removed |
| no key left | step 6 |
| keys came back, of this id or with no id | stop: `partial`, the table and the files stay, as today |
| keys came back, with another id | a new life: step 6 for the old one |
| the script's answer was lost | read the broker again: `_agentbus:deleted` names the id: step 6. It does not: `failed`, nothing deleted. It cannot be read: `partial`, never "nothing deleted" |

**The same command run again** (DEL-T06) looks first for an unfinished `life.json`, and compares its id with the
broker's:

| On the broker | Then |
|---|---|
| the same id | go on from 1, with a new backup |
| no key | from 6 |
| **another id: the name is a new project** | finish step 6 for the old life, say so, **and stop**, with or without `--yes`: deleting the new one is another command |

No unfinished `life.json` and no key: `nothing to delete`, exit 0 (DEL-T12). On another machine, where the mark names a
past life, the same command does step 6 for that machine, and leaves a new life alone.

Two changes to today's delete: busmon's panel loses `n` (no backup), and `projects.delete_backups` no longer
acts here but in the purge (§11, Q2 and Q4).

### 6.4 Purge

- **`agentbus -p <p> purge`** is a delete, with all of §6.3, then the erasure of that life: rows 7, 9, 10, 12 and 23,
  and `past/<id>/`. The backup it made goes last, and only when backups go at all.
- **`agentbus -p <p> purge --id <id>`** names the life. The current one: as above. A past one: its files on this
  machine, and **never the broker's keys, which belong to the current life** (DEL-T13). Eight characters are enough
  when they name one life; `unknown-<time>` is accepted.
- **An unknown life is refused**, and so is any id while the broker cannot be read: it may be alive on another broker.
  The refusal says so, and when its files go by age (§3).
- With no current life and no `--id`, it is refused with the list: it never guesses, even when there is one.
- `--id legacy` is row 8. Before the question it says that these files may hold the history of any project that had this
  name, one on another broker included that has not run since the update.
- **The conversations may be elsewhere too.** Every project of today has a second copy in row 8 (part 1 never changes
  the original), and an `adopt` may have copied them to another life. When either exists, the outcome is `partial`, on
  the first line, with the command that erases the rest (security, S4).
- **Backups**: only those whose every entry is of this life (DEL-T07). An archive with other projects, one that
  cannot be read, and one made before ids existed are kept and named.
- It ends by looking again for each thing it removed, then lists what stays and why. Another host, or a file that
  could not go: `partial`, exit 3 (DEL-T09).

### 6.5 Who may

| Who | reset, delete, purge, adopt | By what |
|---|---|---|
| the person, from their shell or busmon | yes | |
| any agent, master included | no | `agentcaller.Refuse` with the process ancestry, before any read; the relay has no such operation; new deny rules in `roles.toml` for `agentbus delete`, `reset`, `purge`, `create`, `history adopt`, `up --set-apart`, each after `-p x`, `--project x`, `--project=x`, `-H` and `rtk`, as those of `deliver` |
| a process that hid its ancestry and its name | not stopped | as today: the check is a guard, not a boundary (`internal/agentcaller`) |

`-y`, `--yes` answers the question and nothing else: caller, quiet check, backup and life check stay (DEL-T14).
For a purge it needs `--id` as well, so that a script never erases a life it did not name. There is no `--force`.

### 6.6 Output

Text as in the mission's §6. `--json` prints the plan or the result: `v`, `op`, `project`, `project_id`, `broker`,
`state`, `remove`, `set_apart`, `keep` (each: `what`, `where`, `why`), `hosts`, `outcome`, `steps`, `left`. Exit: 0
done or nothing, 1 refused or failed, 2 usage, 3 partial. `--dry-run` writes nothing, not even a log line (DEL-T11).

## 7. The command lines

### 7.1 Global arguments

| Short | Long | agentbus today | busmon today | Change |
|---|---|---|---|---|
| `-p` | `--project` | yes | yes | none |
| `-H` | `--host` | yes | yes | none |
| `-u` | `--url` | **no** | yes | added to agentbus |
| `-h` | `--help` | yes | yes | none |
| `-V` | `--version` | `-v`, `--version` | yes | `-V` added; `-v` still works |

**The rule that removes every collision: a short global argument is read before the command, never after.** It is what
the parser does today (`expandArgs`, `cmd/agentbus/help.go:21`). `-u` is also `--until` in `history` and `pause`,
`--unread` in `reports` and a flag of `roles`: `agentbus -u redis://… history -u 2d` has one reading (CLI-T03). After
the command only the long global forms are read, and none in a command whose words are a message (`Text`,
`cli/cli.go`): they stay text (CLI-T04). `Validate` refuses a shadowed global today; it gets those four names as the
only exceptions.

`--url` follows busmon's rules (`applyURL`, `cmd/busmon/flags.go`), moved to `cli`: refused with `--host` or against
`REDIS_URL` (CLI-T09); its help says that a password is safer in `REDIS_URL`.

### 7.2 Choosing the project

`-p`, then `AGENT_BUS_PROJECT`, then what a command says of itself. Never the variable for: reset, delete, purge,
create, up, down, restart, suspend, backup, restore, update. A name given twice must be the same.

### 7.3 agentbus

| Command | State | What it is |
|---|---|---|
| `projects [--json] [--past]` | exists | `--past` added; each line gets `project_id` |
| `-p x info [--json]` | new | one project: state, id, hosts, sizes, past lives |
| `-p x create [<path>]` | new | writes the template and claims the id; starts nothing. It is `start --save`, under its own name |
| `-p x up`, `down` | exist as `up x`, `down x` | both forms stay |
| `start` | exists | guesses the project from the folder, asks, then `create` and `up` |
| `-p x restart` | exists as `service restart` | the services, not the agents' terminals |
| `-p x suspend`, `resume`, `health` | exist | none |
| `suspend --all`, `resume --all` | the second exists | §11, Q3 |
| `-p x reset`, `delete`, `purge` | new | §6 |
| `-p x backup`, `restore <archive>` | exist | none |

`--dry-run`, `--yes` and `--json`: reset, delete, purge; `create` has the first and the last; restore and suspend keep
what they have. `--quiet` on reset, delete and purge. `--verbose` is not added: nothing would read it.

### 7.4 busmon

| Today | Becomes | Until |
|---|---|---|
| `-d`, `--delete <p>` | `agentbus -p <p> delete` | works two releases, through the same core |
| `-r`, `--reset` | `agentbus -p <p> reset` | same |
| `-y`, `--yes` | with the two above | same |
| `-k`, `--new` | `--projects`, or `agentbus -p <p> create` | same |
| `-l`, `--list` | `-l`, `--projects`: the chooser on a terminal (the one form that changes at once: a line in the release notes); piped, today's list | `--list` two releases; then `agentbus projects` |
| `-f`, `--from` | hidden from the help | stays |
| | `--page board\|chat\|history\|plan` | new |
| | `--readonly` | new |

- A deprecated form writes one line on stderr, never on stdout, so a script's output does not change (CLI-T05).
- Everything the page `M` and the keys do today stays.
- **`--readonly` turns on the gate busmon already has for a stopped project** (`cmd/busmon/readonly.go`): the guarded
  writer, whose test calls every method, and `refuseReadOnly` on keys and children (`startRun`, `sleep.go:190`). Its two
  exceptions, starting the services and resume, are off here. The gate is added where a child starts outside
  `startRun`: `memory_actions.go:284`, `pick.go:126`, `main.go:186`. `--readonly` with a deprecated `-d` or `-r` is
  refused. Nothing goes to the broker, not even a read receipt (`tea_signals.go:233`); busmon still writes its own
  local cache, and the help says so (CLI-T11).

### 7.5 Who uses these forms today

`git grep` at `7f1e1bb31` over `*.sh`, `scripts/`, `setup/`, `tests/`, `.github/`, `roles/`, `skills/`, `*.toml` and
the Go code:
- busmon starts `agentbus --project <p> <verb>` (suspend, resume, backup, service, attach), `backup --project` and
  `up <p>`; units run `agentbus --project <p> service run <kind>`; `scripts/bootstrap` writes
  `busmon --project <p> [--as <name>]`. None changes.
- No script, workflow, role or skill runs busmon's `-d`, `-r`, `-l`, `-k` or `-y`. `roles.toml:218-219` denies `-d`
  and `-r` to agents; those rules stay as long as the forms.
- Messages that name them, to change in C3: `cmd/agentbus/livecheck.go:115` and `livecheckproject.go:204`,
  `setup/aclreviewers.go:131`, `cmd/busmon/main.go:412` and `:1011`, `projects_delete.go:413`, the examples in
  `flags.go:40`.
- Documents, in C3 as well: README and OPERATIONAL-GUIDE in both languages, `quickstart.md`, `architecture.md`,
  `CLAUDE.md`, the operator-note fragments.
- busmon's palette runs `suspend --yes` with `--project`, so §11 Q3 does not touch it.

## 8. The pull requests

One at a time per row group; L and C do not touch the same files until C3.

| PR | Step | Content | Needs |
|---|---|---|---|
| L1 | 3 | the claim at creation, `_agentbus:deleted`, the mark and the closing of a life, `project_id` in `projects`, `info` | P0a |
| L2 | 3 | cache and images by life, past lives and how long they stay, backups protected per id, `history adopt`, the `builds` check | L1, P0b |
| L3 | 4 | `internal/project`: today's delete moved behind Plan and Apply, both faces on it, the life in the script; no new command | L1 |
| L4 | 4 | `agentbus reset` and `delete`, `--dry-run`, `--json`, deny rules, `life.json`, the backup read back | L3, P0b |
| L5 | 4 | `purge`, `--past` | L4, L2 |
| C1 | 5 | `-u`, `-V`, one target, `cli`'s exceptions | |
| C2 | 5 | `create`, `restart`, `-p` with `up` and `down`, `suspend --all` | C1, L1 |
| C3 | 6 | busmon's forms, deprecations, `--projects`, `--page` | L4, C1 |
| C4 | 6 | `--readonly` | C3 |
| D | 7 | user and operator documents, migration, the final report | all |

P0a, P0b, L1 to L5 and C4 are risky, with security. `reviewer-codex`, which the mission calls `codex`, reviews each
after its code and before its merge, on its exact head, with the list of facts in the mission's §12.

## 9. Limits

- A purge erases files, not the disk's free blocks, and nothing of rows 18 to 22.
- A machine that is off keeps its files until the command is run there.
- Two brokers holding a copy of one project share its id (part 1, §2.7): deleted on one, it reads as past on this
  machine for the other as well.
- `_agentbus:deleted` keeps an id and a date per deleted project, with no name.
- With the broker's ACL off, any process of the account can write that a life is over, and so let a purge of the person's
  reach it. It could erase those files itself, and the plan still shows the person what goes.
- A person's process that hides its ancestry passes for the person (§6.5).

## 10. Acceptance tests

In `tests/acceptance/lifecycle/`, on a disposable broker and a home of their own, through the two built binaries. One
PR per step, merged before that step's code, each test gated until then.

| Before | Proves |
|---|---|
| L1 | SEC-T01, T04, T05, T08, T11 from `up`; each line of the mark's table, for `up` and for a service that starts at login, on two machines and on two brokers; a mission's worktree and Codex's rules do not reach the next life |
| L2 | SEC-T09, T10; a deleted life's files go at their age, and its backup stays when the name is used again; adopt: refused to an agent, under a dispatcher, for another name; nothing twice |
| L3 | differential: `busmon --delete` before and after the move, on the same projects, refusals included |
| L4 | an `up` during a delete; each line of §6.3's two tables, the new life unchanged with and without `--yes`; DEL-T01 to T06, T08 to T12, T14, T15; reset keeps the archive and says so; the plan of `--dry-run` equals what `delete` then does |
| L5 | DEL-T07, T13; X alive on broker A, purged from B: refused, nothing changed; `partial` while a second copy exists; after a purge, no text of the life in any file below the home but the rows it names |
| C1, C2 | CLI-T01 to T10, T12 |
| C3, C4 | CLI-T02, T05, T11: with `--readonly`, every key of the key list leaves the broker unchanged |

Properties, over generated sets of projects, whose names are prefixes of each other (`demo`, `demo-2`): no operation
on one name changes a key or a file of another (DEL-T05); any of the three run twice equals run once.

## 11. Questions for the person

Each has a recommended answer; the design above follows it.

- **Q1. How long is what is set apart kept?** A (recommended): as long as a live archive, `history.keep_days`, 90 days
  by default, then removed (§3). B: until a purge.
- **Q2. Does a purge remove the project's own backups?** A (recommended): only with `--backups`, or with the setting
  `projects.delete_backups` on; else it names them. B: always.
- **Q3. `agentbus suspend` with no project puts every project to sleep today.** A (recommended): `suspend --all` says
  it; the bare form warns for one release, then is refused. B: leave it.
- **Q4. busmon's delete can be done without a backup today (`n`).** A (recommended): always a backup, as the mission
  asks; a delete whose backup fails stops. B: keep `n`.
