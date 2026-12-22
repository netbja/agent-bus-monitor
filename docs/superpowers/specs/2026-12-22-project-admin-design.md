# Project administration: identity, life cycle, commands (project-lifecycle, steps 3 to 7)

- Status: r1, a design to agree on before its tests. §11 holds the person's questions; their answers change
  some tests, so the acceptance tests (§10) are written step by step after them, each before its code.
- Mission: `docs/mission-master-agentbus-busmon.md`. Test names SEC-, DEL- and CLI-Txx are its §10.
- Follows `2026-12-22-project-lifecycle-design.md` ("part 1"), whose P0a and P0b ship first and alone.
- Base: origin/dev `7f1e1bb31`. The code cited was read there or at `cb920c677`; the cited lines are the same.

## 1. Words

- **Name**: what the person types. It can be used again.
- **Life**: one existence of a project under a name, from its creation to its delete. `{p}:project-id` names
  it (part 1, §2.1). The **current life** is the one the broker names; the others are **past lives**.
- **Set apart**: kept on a disk, read by nothing, until a purge or a recovery by hand.
- **Reset** empties the activity streams of the current life. **Delete** ends the current life and keeps what is
  needed to bring it back. **Purge** erases what Agent Bus holds of one life.

## 2. Identity from the creation on (SEC-02)

- **`create`, `up` and `start` claim the id themselves** when the name has no key on the broker, before they
  write anything: a create-only write by the person's broker user. A name that has keys and no id is an older
  project: its dispatcher claims, as in part 1. Whatever the order, one id wins and all use it (SEC-T11).
  `up` is the person's alone: the relay refuses it in an agent's terminal (`cmd/agentbus/hostrelay.go`).
- **Files bound by the name carry a mark**, `<state>/agentbus/<p>/life`: the id they belong to. `create`, `up`,
  `start` and each service start compare it with the broker's id before they read those files (§5, rows 9 to 11):

  | The mark | The project | Then |
  |---|---|---|
  | the same id | | nothing |
  | another id | has an id | the files move to `past/<that id>/`; the mark is written |
  | none | has no key yet | the files move to `past/unknown-<time>/`; the mark is written |
  | none | older than this change | the mark is written, nothing moves |

  So a leftover is never taken up again: not after a delete made elsewhere or by an older build, nor on a second
  machine. While another service or holder of that name runs here, nothing moves, and `up` stops and says why.
- **A dispatcher or a conductor of a past life stops itself** (SEC-T08). It keeps the id it started with; when the
  broker names another, it exits 0 with the reason, and its unit stays stopped (`Restart=on-failure`,
  `service/systemd.go:52`). It is what it does today when its project is gone (`cmd/agentbus/dispatchcmd.go:173-179`).
  So it cannot serve the new project with the old one's agents; `up` on that machine starts the new life there.
- **Every local file that holds a project's ids or words is bound to the life:** `history/<id>/` (part 1), the
  busmon cache (its `project_id`; another id reads as no cache), and pasted images, in `attachments/<id>/`.
  Today nothing says which project an image belongs to (`cmd/busmon/clipimage.go:172`).

**Not adopted: the mission's `projects/<project_id>/` tree.** Units, logs, holders and restart budgets are
named by the project in the service manager, on disk and in older builds that still run during an update.
Moving them all breaks each of those for no more isolation: they hold no conversation, and §2's mark and
§6's delete take them away from the next life.

## 3. Past lives

`agentbus -p <p> info` lists them, and `agentbus projects --past` for every name: short id, dates, size, where,
its backup. They are found, not registered: `history/<id>/` other than the current one, `history/*.jsonl` (shown
as `legacy`), `past/*/`, and the backups. The current id is never listed, even after a restore. A delete adds
`past/<id>/life.json`: name, id, broker (no password), time, backup, other hosts, and the steps done.

**Recovery by hand** (SEC-04): `agentbus -p <p> history adopt <id|legacy>`, the person's alone. It shows the dates and
the count per stream, no text, and asks for the project's name. It holds the dispatcher's lease meanwhile, so
it is refused while a dispatcher runs. It adds to the current archive the entries it does not have, by stream and
id, in a copy that replaces the archive by one rename. The source stays. A deleted project comes back by
`agentbus restore`, not by this.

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

"By name" is safe only because of the mark (§2) and the delete (§6). Rows 1 to 6 belong to the broker, the others to
the person's account. Shared with other projects: rows 14, 16, 17, 19 and 22. **After a restore**, rows 1 to 3, 5 and 7
come back under the same id, 14 and 15 as `restore` does them today, and nothing else.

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
| 9 | run files: `run.json`, `suspend*.json`, `offers.json`, `*.restarts`, `*.terms`, locks… | state | name | the project's life | kept | to `past/<id>/` | removed | no |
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

**One at a time on a machine.** Delete, purge and adopt hold the lock `up` takes (`relaunch.ProjectLock`,
`relaunch/role.go`) from the checks to the end, so a project made again here meanwhile waits, and its new files are
not taken for the old one's. Step 6 of a delete also moves only files whose mark is the deleted id.

**Paths** (DEL-T08): only the names of §5, opened below the project's directory with `os.Root`, which refuses to leave
it. A link is removed, never followed. A file whose name is not in §5 stays and is listed. The directory goes
only when it is empty.

### 6.2 Reset

Trims row 1, on a running project too, as `busmon --reset` does. Before the question it says what surprises: **the
archive keeps the conversations and busmon still shows them**, and messages an agent has not read yet are lost.

### 6.3 Delete

1. Refuse unless quiet (`realQuiet`, as today) and the caller is the person (§6.5).
2. Show the plan; the person types the project's name.
3. Back up, then read the archive back whole, as `restore` does, and check that it holds this life. A failure
   stops here, with nothing deleted (DEL-T02).
4. Write `past/<id>/life.json`. A project with no id yet, never started since the fix, gets one here; its archive is
   then `legacy`, which the backup leaves out (part 1, §2.5), and the plan says both.
5. Remove this machine's services, then the keys, in the script; then look for keys that came back.
6. Move rows 9 and 10 to `past/<id>/`; remove rows 6, 11, 13, 14; row 15 as set.
7. Record the end in `life.json`, and name the other hosts and what to run there.

**Stopped halfway** (DEL-T06), the same command goes on: keys still there: from 1, with a new backup; no key and an
unfinished `life.json`: from 6. Nothing left: `nothing to delete`, exit 0 (DEL-T12). On another host, where the keys are
already gone, it does step 6 for that host.

Two changes to today's delete: busmon's panel loses `n` (no backup), and `projects.delete_backups` no longer
acts here but in the purge (§11, Q2 and Q4).

### 6.4 Purge

- **`agentbus -p <p> purge`** is a delete, with all of §6.3, then the erasure of that life: rows 7, 9, 10 and 12, and
  `past/<id>/`. The backup it made goes last, and only when backups go at all.
- **`agentbus -p <p> purge --id <id>`** erases a past life of that name on this machine. **It never touches the
  broker, whose keys belong to the current life** (DEL-T13). Eight characters of an id are enough when they name
  one life; `unknown-<time>` is accepted too. The current life's id is refused here: that is the first form.
- With no current life and no `--id`, it is refused with the list of the past ones: it never guesses, even when
  there is one.
- `--id legacy` is row 8. A purge of one life names it under "kept": it may hold that life's entries, and others'.
- **Backups**: only those whose every entry is of this life (DEL-T07). An archive with other projects, one that
  cannot be read, and one made before ids existed are kept and named.
- It ends by looking again for each thing it removed, then lists what stays and why. Another host, or a file that
  could not go: `partial`, exit 3 (DEL-T09).

### 6.5 Who may

| Who | reset, delete, purge, adopt | By what |
|---|---|---|
| the person, from their shell or busmon | yes | |
| any agent, master included | no | `agentcaller.Refuse` with the process ancestry, before any read; the relay has no such operation; new deny rules in `roles.toml` for `agentbus delete`, `reset`, `purge`, `history adopt`, with their `-p` forms |
| a process that hid its ancestry and its name | not stopped | as today: the check is a guard, not a boundary (`internal/agentcaller`) |

`-y`, `--yes` answers the question and nothing else: caller, quiet check, backup and life check stay (DEL-T14).
For a purge it needs `--id` as well. There is no `--force`.

### 6.6 Output

Text as in the mission's §6. `--json` prints the plan or the result: `v`, `op`, `project`, `project_id`, `broker`,
`state`, `remove`, `set_apart`, `keep` (each: `what`, `where`, `why`), `hosts`, `outcome`, `steps`, `left`. Exit: 0 done or
nothing, 1 refused or failed, 2 usage, 3 partial. `--dry-run` writes nothing, not even a log line (DEL-T11).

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
`--unread` in `reports` and a flag of `roles`: `agentbus -u redis://… history -u 2d` has one reading (CLI-T03). After the command only the long
global forms are read, and none in a command whose words are a message (`Text`, `cli/cli.go`): they stay text
(CLI-T04). `Validate` refuses a shadowed global today; it gets those four names as the only exceptions.

`--url` follows busmon's rules (`applyURL`, `cmd/busmon/flags.go`), moved to `cli`: refused with `--host` or against
`REDIS_URL` (CLI-T09); its help says that a password is safer in `REDIS_URL`.

### 7.2 Choosing the project

`-p`, then `AGENT_BUS_PROJECT`, then what a command says of itself. Never the variable for: reset, delete, purge, create,
up, down, restart, suspend, backup, restore, update. A name given twice must be the same.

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
| `-l`, `--list` | `-l`, `--projects`: the chooser on a terminal; piped, today's list | `--list` two releases; then `agentbus projects` |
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

`git grep` at `7f1e1bb31` over `*.sh`, `scripts/`, `setup/`, `tests/`, `.github/`, `roles/`, `skills/`, `*.toml` and the Go
code:
- busmon starts `agentbus --project <p> <verb>` (suspend, resume, backup, service, attach), `backup --project` and
  `up <p>`; units run `agentbus --project <p> service run <kind>`; `scripts/bootstrap` writes `busmon --project <p> [--as <name>]`. None changes.
- No script, workflow, role or skill runs busmon's `-d`, `-r`, `-l`, `-k` or `-y`. `roles.toml:218-219` denies `-d` and `-r`
  to agents; those rules stay as long as the forms.
- Messages that name them, to change in C3: `cmd/agentbus/livecheck.go:115` and `livecheckproject.go:204`,
  `setup/aclreviewers.go:131`, `cmd/busmon/main.go:412` and `:1011`, `projects_delete.go:413`, the examples in `flags.go:40`.
- Documents, in C3 as well: README and OPERATIONAL-GUIDE in both languages, `quickstart.md`, `architecture.md`, `CLAUDE.md`,
  the operator-note fragments.
- busmon's palette runs `suspend --yes` with `--project`, so §11 Q3 does not touch it.

## 8. The pull requests

One at a time per row group; L and C do not touch the same files until C3.

| PR | Step | Content | Needs |
|---|---|---|---|
| L1 | 3 | claim at creation, the mark, a past life's dispatcher stops, `project_id` in `projects`, `info` | P0a |
| L2 | 3 | cache and images by life, past lives, `history adopt`, the `builds` check | L1 |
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
- Two brokers holding a copy of one project share its id (part 1, §2.7).
- A person's process that hides its ancestry passes for the person (§6.5).

## 10. Acceptance tests

In `tests/acceptance/lifecycle/`, on a disposable broker and a home of their own, through the two built binaries. One PR per
step, merged before that step's code, each test gated until then.

| Before | Proves |
|---|---|
| L1 | SEC-T01, T04, T05, T08, T11 from `up`; the four lines of the mark, for each file of rows 9 to 11, on two machines |
| L2 | SEC-T09, T10; adopt: refused to an agent, under a dispatcher, for another name; nothing twice |
| L3 | differential: `busmon --delete` before and after the move, on the same projects, refusals included |
| L4 | an `up` during a delete; DEL-T01 to T06, T08 to T12, T14, T15; reset keeps the archive and says so; the plan of `--dry-run` equals what `delete` then does |
| L5 | DEL-T07, T13; after a purge, no text of the life in any file below the home but the rows it names |
| C1, C2 | CLI-T01 to T10, T12 |
| C3, C4 | CLI-T02, T05, T11: with `--readonly`, every key of the key list leaves the broker unchanged |

Properties, over generated sets of projects: no operation on one name changes a key or a file of another (DEL-T05);
any of the three run twice equals run once.

## 11. Questions for the person

Each has a recommended answer; the design above follows it.

- **Q1. How long is what is set apart kept?** A (recommended): as long as a live archive, `history.keep_days`, 90 days by
  default, then removed. B: until a purge.
- **Q2. Does a purge remove the project's own backups?** A (recommended): only with `--backups`, or with the setting
  `projects.delete_backups` on; else it names them. B: always.
- **Q3. `agentbus suspend` with no project puts every project to sleep today.** A (recommended): `suspend --all` says it; the
  bare form warns for one release, then is refused. B: leave it.
- **Q4. busmon's delete can be done without a backup today (`n`).** A (recommended): always a backup, as the mission
  asks; a delete whose backup fails stops. B: keep `n`.
