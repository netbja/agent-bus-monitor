# Project administration: identity, life cycle, commands (project-lifecycle, steps 3 to 7)

- Status: r10, a design to agree on before its tests (r4: whose files these are is one comparison of two random numbers,
  §2.3, and no longer an address or a folder; a purge erases only what it has proved, §6.4; r6: the person's four
  answers, §11, and the PR each one lands in; r7: with an
  earlier copy, no close erases what cannot be made again, §2.4; an update after a rollback, §2.3; r10: L1 changes no Lua script, §2.2 and §8,
  and what the approvals of r9 asked of L1 and L2). The acceptance tests (§10) are written step by step, each before its
  code.
- Mission: `docs/mission-master-agentbus-busmon.md`. Test names SEC-, DEL- and CLI-Txx are its §10.
- Follows `2026-12-22-project-lifecycle-design.md` ("part 1"), whose P0a and P0b ship first and alone.
- Base: origin/dev `7f1e1bb31`. The code cited was read there or at `cb920c677`; the cited lines are the same.

## 1. Words

- **Name**: what the person types. It can be used again.
- **Life**: one existence of a project under a name, from its creation to its delete. `{p}:project-id` names it
  (part 1, §2.1). The **current life** is the one the broker names.
- **Copy**: one putting of a life on a broker, by its creation or by a restore. A life restored on a second broker is
  the same life in another copy.
- **Past**: what lies in `<state>/agentbus/<p>/past/`: kept on the disk, read by nothing, until its age, a purge or a
  recovery by hand. A life with files here that is neither current nor in `past/` is **unknown**: it may be alive
  on another broker.
- **Reset** empties the activity streams of the current life. **Delete** ends the current life and keeps what is
  needed to bring it back. **Purge** erases what Agent Bus holds of one life.

## 2. Identity from the creation on (SEC-02)

### 2.1 The claim

`create`, `up` and `start` claim the id themselves when the name has no key on the broker, before they write anything:
a create-only write by the person's broker user. On a machine whose broker is down, `up` first starts it, as its
bootstrap does today (`scripts/bootstrap`, `ensure_broker`, before the template is written), then claims; when it still does
not answer, nothing is written. A name that has keys and no id is an older project: its
dispatcher claims, as in part 1. Whatever the order, one id wins and all use it (SEC-T11). The three are the person's:
`create` refuses an agent caller as `up` does (`cmd/agentbus/hostrelay.go`). A new project may not take the name of a
folder that Agent Bus keeps beside the projects': `logs`, `updates`, `codex-rules`, `reviewer-auth`.

### 2.2 What says that a life is over

That the broker shows another id proves nothing: two brokers can each have a project of one name, and share this disk
(SEC-T04). Nor does a record on a broker, since a project can be deleted there and restored on another. So no program
concludes it. **A life is past on a machine because its files were moved to `past/` there**, by an act of the person's:

- **a delete**, or a restore that replaces it, on the machine where it is run, once the keys are gone;
- **`agentbus -p <p> past close <id>`**, for a life deleted elsewhere, or one that this machine no longer serves. The
  delete prints it for each other machine, with `agentbus -p <p> service remove`.

Everything that erases, by hand or by age, works in `past/` alone.

`past close` asks for the project's name, and its question says what comes back and what does not: the conversations do
(`past adopt`, §3); the run files, the missions' worktrees and the logs stay readable in `past/` and nothing takes them
up again. It is refused for the life the broker names (that is a delete), for the mark's life while a service or a
terminal of that name runs here, and while the mark's broker still names it. That broker is asked only when it is the
command's own or one of the person's hosts, never an address read in the file. When it was not asked or does not answer,
the question says so, and the person decides: a dead broker must not hold a name for ever (security, U4). It names the broker of each earlier copy too (§2.3). **No list
of the person's hosts exists today** (`git grep -nE '\[hosts|"hosts?\.|HostsFile|knownHosts' -- '*.go' ':!*_test.go'` at
b33f77add finds none), so in L1 the command's own broker is the only one asked, and the question says that the others were not.
L4, whose question needs them (§2.4), brings that list as a setting.

### 2.3 Whose files are these

Services, run files and logs are bound by the name, so a machine serves one project of a name at a time. Two facts say
which:

- **`{p}:project-copy`**, a random number on the broker. It is drawn when a life is put there: by the claim, which keeps one that is there, and by
  every restore, which never brings one back, even with `--with-runtime` and when the archive holds one. It may be
  written by those who may write the id (part 1, §2.6). A project whose id was claimed before this step gets one from
  the first dispatcher, or command of the person's, that finds none. **It is a write of its own**, after the claim or
  the restore and through the broker interface (`broker.Broker.Apply`): `ValueIs` on `{p}:project-id` with the id just
  read, `Absent` on the copy, and the lease when a dispatcher writes it. No Lua script changes in L1
  (the person, 2026-12-23): `claimProjectID` and `restoreProject` stay as they are, and `backup/restore.go` leaves an
  archive's `project-copy` out of the keys it passes. A backup does not hold one either: an older build's restore with
  `--with-runtime` would write it, and two brokers would show one copy (security, F2). Its class is runtime (`keyKinds`). The person's claim (§2.1) is `Absent` on `project-id` in the same
  way. A stop between the two writes leaves an id and no copy: whoever comes next draws one **before** it reads the
  table below, so a mark that names an earlier copy reads "moved", never "ours".
  With the broker's ACL on, the dispatcher's user cannot write the new kind before `acl sync` has run, as for the id
  (part 1, §2.6), which `agentbus update` does before it restarts a service. A refused write is "the copy could not be
  written" (§2.3), never a reason to stop; busmon's user and admin hold every key.
- **The mark**, `<state>/agentbus/<p>/life`, on the machine: the id and the copy it serves. It also holds the broker
  as it was given, without its password, for messages only. **A mark that goes from one copy to another keeps every
  earlier copy**, each with its broker, until a delete ends that copy or the mark comes back to it: the life may still
  be alive there, and these files were made for it (security, V1).

The broker is read first, then the mark. One that cannot be read is an error, never "no id": a command stops, and a
service fails and is started again, as today (`servicerun.go:207-209`).

| | When |
|---|---|
| **ours** | the mark, pending or not, has the broker's id and copy |
| **moved** | the mark has the broker's id and another copy: this life, restored |
| **free** | no mark, or a pending one that is not the broker's; and `history/` holds no other id than the broker's |
| **another's** | anything else |

| | ours | moved | free | another's |
|---|---|---|---|---|
| `create`, `up`, `start`, `resume`, `init` | go on | go on, write the mark | **take it** | refuse |
| `pop`, `reload`, `swap` | go on | go on | refuse: `up` first | refuse |
| the dispatcher, the conductor, at their start | go on | go on, write the mark | served: go on, write the mark; else stop | stop |
| delete | the keys, then this machine's files | the keys alone; the files stay, and are named | served: take it, then as "ours"; the question says that no mark proves the files to be its. Else the keys alone | the keys alone, as "moved" |

- **Served**, for a free machine: `history/<id>/` is here, or the project is an older one, with keys and no id yet,
  whose dispatcher claims and then writes the mark.
- **Take it**: write the mark, pending, with the id and the copy proposed; claim when the name has no key; write the
  mark with what came back. First, unless this machine served it, **the files of the name are set apart**: rows 9, 10
  and 23 of §5, whose life nobody knows, go to `past/unknown-<time>/`, and rows 11, 24 and 25 are removed. Row 6
  stays: it holds the reviewers' own passwords for that name, `acl sync` writes it (`setup/aclreviewers.go:235`), and
  without it the project's reviewers could not log in until the next one. Refused while a service or a terminal of
  that name runs here, with `down` named. A stop between two of these steps leaves a pending mark: ours if the claim
  was made, else none. With no pending mark at all the next `up` ends the same, so no test tells the two apart.
- **Refuse** names the life that is here, and what to do: use its broker; or `past close <id>`, when that would not be
  refused. A mark whose life has no key on the broker any more may be a broker that lost its data: `agentbus restore`
  is named first.
- **Stop**: exit 0, nothing moved, nothing written on the broker, where the record would replace the live one of another
  machine. The log says `agentbus up <p>`, and `agentbus health` shows it, from the mark. The unit stays stopped
  (`Restart=on-failure`, `service/systemd.go:52`). So no old unit, with the old template and the old `.env`, serves a
  new project (SEC-T08); `up` rewrites both. The check of today, "project gone" (`servicerun.go:212`), stays first.
- **While they run**, the dispatcher and the conductor compare the id at each pass and stop when it changed, as the
  dispatcher does today when its project is gone (`cmd/agentbus/dispatchcmd.go:173-179`). A dispatcher that started
  with no id to compare writes the mark when one appears. The conductor writes nothing: it takes the dispatcher's
  mark.
- **The holder is not in the table.** It connects to no broker, and must keep the terminals when Redis is late or down
  (foureyes, H2). It starts an agent only when one of the commands above, or the dispatcher, asks. busmon starts agents
  through those commands.
- **`resume`** looks before it reads `suspend.json` and before it starts a service, which it does today ahead of `up`
  (`cmd/agentbus/resume.go:215-260`).

**A restore does two things, each by its own line of the table.** What it replaces, a life other than the backup's,
has its files here closed as by a delete, on the same line of the table, and the question of `--force` says so, and
that no backup of it is made, as today. What it writes is taken as by `up`. If the second would be refused, nothing
is done.

- A life that was lost with the broker's data and comes back is "moved": its files here stay, and its archive keeps what
  came after the backup. The mark keeps the lost copy, so a later purge takes two commands (§6.4), and what §2.4 keeps
  is then the person's to remove.
- Keys with no id, which agents still running write after such a loss, are replaced with `--force`, as today, and end
  nothing (foureyes, H3).
- A backup with no id gets one from the restore (part 1, §2.5), so on a machine that has a mark it is refused, with
  `past close <id>` named, then `past adopt <id>` for the conversations (until L2 brings it: they wait in `past/`).
- A restore of a life removes the unfinished `life.json` of its delete (§2.4), if there is one.
- `--files-only` writes `history/<id>/`, and neither the copy nor the mark.

**The update that brings the mark.** `agentbus update` is run by the build before it, which knows nothing of it, and
which rolls back when a service that ran does not come back (`update/run.go:609`, `:696`). So the new build's
**`service restart`**, which the old one calls after it has swapped the binaries, does it: the unit is active and
there is no mark, or **its running build keeps none**, so it writes the copy and the mark, from the broker of the unit's
own `.env`, then restarts. What runs at that moment is what the person uses, standing by included.

- **Which build keeps none:** from L1 a service writes, before it looks at the mark, `<state>/agentbus/<p>/marks-<kind>`:
  its own process id, that process's start (`dispatch.ProcStart`) and the boot id, since the first two name one process
  on one boot only. It writes it before it calls the broker, or a unit that waits for a late one would read as an older
  build (security). The unit's process (`MainPID`, `service/systemd.go:110`; under `services.manager = none` the
  supervisor's child, `unitProcess`, `cmd/agentbus/servicestale.go`) is not the one written there: an older build runs.
  Between two starts systemd gives 0: it is read again until there is one (foureyes). It is a file of this machine and not
  the service's record on the broker, which two machines that serve one project write in turn, so that the one that
  stands by most often finds the other's (foureyes, K1).
- **A mark may be there already:** L1 was rolled back, and the older build deleted the project and made it again. That
  mark protects nothing any more, and to respect it would stop the service, so the update, for every project, each
  time (foureyes, J1). It is written anew, by each of the two services as it restarts. One that names the broker's life and copy
  already stays as it is, with its earlier copies. When it named another life, or another copy, that one and its own earlier copies become earlier copies: its archive
  waits in `history/` for `past close`, its other files are the new life's since the older build, and §2.4 keeps what
  cannot be made again.
- **No id on the broker yet:** it writes a mark that waits: the copy, which it has just written on the unit's own
  broker, and no id. The copy is written only when the project has keys, by the same test as today's "project gone", and
  that test does not count it (`HasKeysBesidesDispatch`, `bus/projects.go:254`, beside `project-id`). **It is "ours" only where the broker holds that copy**, whatever `history/` holds, and
  "another's" everywhere else (security, W2). The claim keeps a copy that is there, and the first service that reads
  the id then writes it in the mark; on a machine that stands by, that is when it takes over, or at the next `up`. When the copy could not be written, the mark serves this unit's own services
  alone, which write it as soon as they can, and every command reads "another's". **A service that fills a mark
  which has no copy keeps an unknown earlier copy in it, whoever wrote the id or the copy**, itself included (security,
  S1): the project may have been deleted and made again from another machine meanwhile, by an older build that draws no
  copy, and §2.4 then erases nothing that cannot be made again. The cost is one question at a delete. A mark whose own copy is the broker's needs none, whoever claimed the id: a delete removes the copy and
  a restore draws another, so it is the same life. `past close` names a waiting mark by
  the first eight characters of its copy, or `waiting` when it has none, and moves its files to `past/unknown-<time>/`.
- An agent of the same account can write that file. The most it gets is a mark for the life that the unit's own broker
  names, with the one before as an earlier copy: nothing is erased.

A project asleep then, or a machine that was off, is "free" or "another's" at its next `up`. After such a rollback the
`past close` which that `up` names moves files by name, the new life's run files and missions' worktrees among them:
its question says so when a file there is newer than the last entry of the life it closes.

### 2.4 Closing a life on a machine

One function, for a delete, a restore that replaces, and `past close`:

1. `past/<id>/life.json`: begun, with the id, the copy, the mark's earlier copies with their brokers, and git's entry for each worktree of row 23.
2. To `past/<id>/`: row 7, then, **only if the mark names that life**, and for a delete that copy, rows 9, 10 and 23.
   To `past/legacy-<time>/`, by a delete alone: row 8.
3. Removed, on the same condition: the folder of row 6, rows 11, 24 and 25, and, by a delete, rows 13, 14 and 15 (as
   set).
4. The mark, on the same condition and after all of them: a stop halfway leaves it, so nobody else has taken the name.
5. `life.json`: ended.

**A delete calls it only when the files are ours**, or free and taken first; `past close` may close a life that is not
the mark's, and then moves row 7 alone. On "moved" and
"another's", a project that another broker has here loses none of its units, settings, template or archive (security,
U1 and U2).

`past close` leaves rows 13 to 15: `up` rewrites the units, and the settings are the person's. When `past/<id>/` is
there already (deleted, restored, deleted again), the new folder is `past/<id>-2/`; `<id>` names them all. A
mission's folder is one that holds `integration`, `check-*` or `logs`; a change may no longer be named `history`,
`past` or `life`.

**While the mark holds an earlier copy, no close erases what cannot be made again** (security, V1 and W1). Rows 7, 9, 10 and 23 are moved,
not erased, and so is row 11: another onboarding key does not read the answers the first one signed
(`onboard/answers.go:53`, `:117`), and busmon's cache holds its snoozes and read marks. What is removed is made again: row 6 by `acl sync` (`setup/aclreviewers.go:232`), row 13 by `up`, row 24 at
the launch of a Codex role (`rolecfg/codexrules.go:58`), row 25 by use. `services/<p>.env` is
moved too, still 0600: it holds the choices of an earlier `up` (`cmd/agentbus/up.go:468-489`), which the next one does
not know, and a password. `past/<id>/` is 0700, `agentbus past` never prints that file, and `purge --id` removes it.
Age leaves it and the onboarding key while `life.json` lists an earlier copy, which may still need them. Rows 14 and 15 and every
backup stay, whatever `projects.delete_files` and `projects.delete_backups` say, and are named with the other
broker. This holds for a delete, a purge, a restore that replaces, and today's delete in busmon from L1 on. **A restore
with `--force` replaces the template, `roles.toml`, the role prompts and the project's settings** when they differ
(`backup/restore.go:361-380`): with an earlier copy, each is first copied to `past/<id>/`, and named (foureyes, K2).
**An earlier copy that this very restore makes counts** (foureyes): X alive on A, restored on B, has none in its mark
here until that restore has written it. When no project is named, `--force` replaces the whole `config.toml` and the
other host files (`backup/gather.go:37`): the file is copied, not the project's table. Age leaves these copies too while
an earlier copy is listed, and never touches a folder that has no `life.json` (L2).

**How a copy is forgotten.** After a data loss the lost copy is no longer anywhere, and only the person can say so.
From L4 the question of the delete and of the purge asks it for each earlier copy: is the one on that broker gone? The
question lists what a yes gives up: rows 14 and 15 and the backups, as set. No is the default, and `--yes` never
answers it. It is not asked when that broker is one of the person's hosts and names that life in another copy than the
mark's own: it is alive there. In the mark's own copy, it is the same project, restored where its data was lost, and
the question is asked. When that broker was not asked or did not answer, the question says so. With every one gone, the mark holds none, and the files are this copy's alone.

**An unfinished `life.json` says that a close began, not that the life is over.** `agentbus past` shows it as "delete
not finished", age removes nothing of it, and `purge --id` refuses it and names the command that finishes it. Each is
finished by its own id and copy.

### 2.5 What else is bound to the life

Every local file that holds a project's ids or words: `history/<id>/` (part 1), the busmon cache (its
`project_id`; another id reads as no cache), and pasted images, in `attachments/<id>/`. Today nothing says which
project an image belongs to (`cmd/busmon/clipimage.go:172`).

**Not adopted: the mission's `projects/<project_id>/` tree.** Units, logs, holders and restart budgets are
named by the project in the service manager, on disk and in older builds that still run during an update.
Moving them all breaks each of those for no more isolation: they hold no conversation, and the mark takes
them away from the next life.

## 3. Past lives

`agentbus past` lists, for every name or with `-p` for one: short id, dates, size, where, its backup, and `past`,
`unknown` or `legacy` (`history/*.jsonl`). They are found, not registered. `past/<id>/life.json` holds: name, id,
broker (as in the mark), the earlier copies with their brokers, time, backup, other hosts, the branch and commit of each worktree moved, and the steps done.

**How long they stay** (the person, §11 Q1): in `past/`, each day file as long as a live archive's,
`history.keep_days`, and the rest of a folder that long after it was closed, **but never a mission's worktree**
(row 23): it may hold work that is nowhere else, so only a purge removes it. Today only a project's own dispatcher prunes (`dispatch/history.go:104`),
and a deleted project has none. So any dispatcher of the machine does it once a day, for every name, under one lock,
as the scheduled backup is made (`backupLock`, `internal/dispatchsvc/backupschedule.go`), and each name under the
lock of §6.1. It reads the machine's file, not its own environment, and at 0 removes nothing, as today. What is not
in `past/` it never touches (security, T3): an unknown life waits for the person, and row 8 is its own project's.
Since P0a nobody prunes row 8: the project's dispatcher does it again, day file by day file, once the copy into
`history/<id>/` is done and never before (foureyes, H4). With no dispatcher on the machine nothing is removed;
`agentbus past` shows the ages.

**The backup a delete made is not removed by age or count.** Today the newest archive is protected per name
(`NewestCovering`, `backup/run.go:292`), so a new project of that name takes the protection away. It becomes per id.

**Recovery by hand** (SEC-04): `agentbus -p <p> past adopt <id|legacy>`, the person's alone, from `past/` or from row
8. It shows the dates and the count per stream, whether that life was deleted, and how many entries are older than
the current life; no text. It asks for the project's name. It holds the dispatcher's lease meanwhile, so it is
refused while a dispatcher runs. It adds to the current archive the entries it does not have, by stream and id, in a
copy that replaces the archive by one rename. The source stays, and the archive's `cursor.json` records it, so that a
purge of the source can tell. A deleted project comes back by `agentbus restore`, not by this.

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

"By name" is safe only because of the mark (§2.3); the columns Delete and Purge hold when the files are ours. Rows 1
to 6 belong to the broker, the others to the person's account. Shared with other projects: rows 14, 16, 17, 19, 22
and 25. **After a restore**, rows 1 to 3, 5 and 7 come back under the same id, 14 and 15 as `restore` does them
today, and nothing else.

| # | Data | Where | Bound by | Kept | Reset | Delete | Purge | In a backup |
|---|---|---|---|---|---|---|---|---|
| 1 | activity: `status` `report` `notify` `cmd` `events`, their groups and pending entries | broker | keys | capped | **emptied**; groups stay, unread is lost | removed | removed | yes |
| 2 | audit: `verdicts`, `gate:*`, `audit`, `swaps`, `health:log` | broker | keys | capped | kept | removed | removed | yes |
| 3 | work: board, plan, asks, ideas, retros, missions, onboarding | broker | keys | the project's life | kept | removed | removed | yes |
| 4 | run state: leases, agents, wakes, services, quota | broker | keys | the project's life | kept | removed | removed | with `--with-runtime` |
| 5 | `project-id`; `project-copy` | broker | key | the project's life | kept | removed | removed | yes; no |
| 6 | reviewers' broker users, `reviewer-auth/<p>/` | broker, state | name | the project's life | kept | folder removed; users at the next `acl sync` | same | no |
| 7 | the archive `history/<id>/` | state | id | `history.keep_days` | **kept, and still shown** | to `past/<id>/` | removed | yes |
| 8 | the archive of older builds `history/*.jsonl` | state | nothing | `history.keep_days`, by its project's dispatcher, after the copy (L2) | kept | to `past/legacy-<time>/` | kept there, said: `partial` | no |
| 9 | run files: `run.json`, `suspend*.json`, `auto-resume.json`, `offers.json`, `*.restarts`, `*.terms`… | state | name | the project's life | kept | to `past/<id>/` | removed | no |
| 10 | logs, `logs/<p>-<kind>.log`, missions' test logs, `codex-rules/<p>.log` | state | name | rotated | kept | to `past/<id>/` | removed | no |
| 11 | busmon cache, onboarding key (`up-<p>.lock` is empty and stays) | cache | id; name | the project's life | kept | removed | removed | no |
| 12 | pasted images | cache | id (new); none (old) | pruned by age | kept | kept | new ones removed with the current life; else by age. Old ones cannot be told | no |
| 13 | services' units, `services/<p>.env` | config | name | installed | kept | removed | removed | env: `--secrets` |
| 14 | `[project.<p>]` in `config.toml` | config | name | the person | kept | removed, unless an earlier copy (§2.4) | same | yes |
| 15 | the template; worktrees | config; checkout | name | the person | kept | only with `projects.delete_files`, as today, and no earlier copy (§2.4) | same | template |
| 16 | backups | `backup.dir` | names, ids (P0b) | `backup.keep` | kept | one added, none removed | on request, §6.4 | |
| 17 | the person's memory: what it cites from the project | data | name and entry id | the person | kept | kept | kept, counted | no |
| 18 | clients' own transcripts (Claude Code, Codex…), code indexes | their folders | working directory | theirs | kept | kept | **kept, said** | no |
| 19 | Redis's own dump on disk, broker snapshots of an update | broker | all projects | next save; update | | until then | **until then, said** | |
| 20 | the Git repository, pull requests, notifications sent, the system journal | outside | | | kept | kept | **kept, said** | |
| 21 | rows 7 to 13 on another host | there | | | kept | kept, named | **kept, named** | |
| 22 | role prompts by hash (`launch/`), context counts by session, the holder's sockets | cache, run folder | nothing | overwritten; logout | kept | kept | **kept, said**: no conversation in them | no |
| 23 | missions' worktrees, `<state>/agentbus/<p>/<change>/integration`, `check-*` | state | name | the mission | kept | the files to `past/<id>/`, uncommitted changes included; git's entry removed | removed; the plan says that uncommitted changes are lost; the commits stay in the repository | no |
| 24 | Codex's rules for the reviewers, `$CODEX_HOME/rules/agentbus-<p>.rules` | Codex's folder | name | the project's life | kept | removed | removed | no |
| 25 | the project's entry in busmon's `last-project` and in `notify-last.json` | cache, state | name | overwritten | kept | removed | removed | no |

- **Row 23** matters to the next life: `ensureIntegrationWorktree` (`mission/integrate.go:20`) takes the folder that
  is there without looking at its branch. **No git is run**: `git worktree move` and `remove` run the program an
  agent may have put in `core.fsmonitor` (security, T1). As `projfiles` does, the worktree is read as text and taken
  only on git's two-way link, here below the state folder. Only the removal of git's entry needs that link, and the
  entry is written in `life.json` first, since the link no longer holds once the folder has moved; the folder itself
  is renamed in every case. The entry is not made to follow: git refuses a branch that another worktree holds
  ("already used by worktree", probe, git 2.56.1), so a later mission on a change of the same name would fail.
- **Row 24** too: it lets the old reviewers' commands run with no question, and is replaced only when a role with
  `reviewer_rules` on starts (`rolecfg/codexrules.go:138`).

Rows 18 to 22 are why a purge never says "everything is erased". It ends with that list. Nothing here is under a duty
to be kept: `audit.retention` is a maximum age, and today's delete removes the audit with the other keys. It
stays in the delete's backup.

## 6. The operations

### 6.1 One core, two faces

`internal/project` holds the only definition; `agentbus` and busmon show it:

- `Plan(ctx, op, target)` reads and changes nothing. It is `--dry-run`, the panel, and the text before the question:
  what is removed, moved to `past/`, kept and why, the other hosts, and the refusal when there is one.
- `Apply(ctx, plan)` checks again everything the plan states, then acts. A plan whose life, keys or paths are no
  longer true is refused, not adapted. It returns a result: `done`, `nothing`, `refused`, `partial` or `failed`, with
  the steps done and what is left.

It takes over, unchanged in behaviour: `deleteProjectNow`, `realQuiet`, `remoteUnitHosts` (cmd/busmon) and
`projfiles`. The scripts stay in `bus`.

**The target** is a name given on the command line, and the life the plan read. No target, or two that differ
(`agentbus -p a delete b`), is refused before any read, exit 2 (DEL-T03, T04). `AGENT_BUS_PROJECT` and the last
project used never count.

**The life is checked where the keys go.** `deleteIfQuiet` and the reset's trim take the id and the copy the plan
read and refuse when the keys say another, in the same script as the lease and service checks (DEL-T15). Nothing else
of `DeleteProjectIfQuiet` changes.

**One at a time on a machine.** Delete, purge, `past close` and `past adopt` hold the lock `up` takes
(`relaunch.ProjectLock`, `relaunch/role.go`) from the checks to the end, so a project made again here meanwhile
waits, and its new files are not taken for the old one's.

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
4. Take the machine if it is free and served (§2.3), then write `past/<id>/life.json`: begun. A project with no id
   yet, never started since the fix, gets one here; its archive is then `legacy`, which the backup leaves out (part
   1, §2.5), and the plan says both.
5. If the files are ours, copy `services/<p>.env` to `past/<id>/`, since removing the services removes it
   (`cmd/busmon/main.go:497`), then remove this machine's services. Then the keys, in the script, and `life.json` says so. Then
   look for keys that came back.
6. If the files are ours, close the life here (§2.4). Else say which files stay, and why.
7. Record the end, and name the other hosts and what to run there.

**What step 5 finds** (`cmd/busmon/main.go:387-418` keeps its words):

| After the script | Then |
|---|---|
| refused: a lease or a service came back | `refused`, `life.json` removed, `services/<p>.env` put back; as today, it says that the services were removed |
| no key left | step 6 |
| keys came back, of this id or with no id | stop: `partial`, the table and the files stay, as today |
| keys came back, with another id or copy | a new life, or this one restored: step 6 for the old one |
| the script's answer was lost | read the broker again. The same id and copy: `failed`, nothing deleted, `life.json` removed, `services/<p>.env` put back as above. No key, or another id or copy: step 6. Keys with no id: `partial`, as above. It cannot be read: `partial`, never "nothing deleted" |

**The same command run again** (DEL-T06) looks first for an unfinished `life.json`:

| On the broker | Then |
|---|---|
| its id and its copy | go on from 1, with a new backup |
| no key, and `life.json` says that the keys are gone | from 6 |
| no key, and it does not | name the broker it began on, as it was given, and ask whether this is that one: an address proves nothing, a tunnel can lead elsewhere the next day. Yes: from 6. No, or `--yes`: stop, the project may be alive there |
| **another id, or another copy: the name is in use again** | finish step 6 for the old life, say so, **and stop**, with or without `--yes`: deleting what is there now is another command |
| keys, but no id | stop, `partial`: name the keys, which something still writes; `past close <id>`, then `up`, make them a project that can be deleted |
| it cannot be read | stop, `failed`: nothing done |

Step 5, taken up again, keeps the copy of `services/<p>.env` that is in `past/<id>/` when the file itself is gone. With no
earlier copy the close removes that copy: it holds a password, and row 13 is removed (security).

Step 6 looks at the mark each time, so it takes nothing from a project that has taken the name since.

No unfinished `life.json` and no key: `nothing to delete`, exit 0 (DEL-T12). If this machine
still has files of a life of that name, it says so, with the `past close` line.

Two changes to today's delete, both the person's (§11):
- **No delete without a backup (Q4, in L4).** busmon's panel loses `n` (`cmd/busmon/keys.go:589`,
  `projects_delete.go:297`): `b` backs up and goes on, `Esc` leaves. `busmon --delete` always makes one already.
- **`projects.delete_backups` acts in the purge, and no longer here (Q2, in L5).** Until L5 it does what it does
  today, or a machine that has it on would have no way to remove a backup between the two; with an earlier copy it
  removes none, from L1 (§2.4).

### 6.4 Purge

- **`agentbus -p <p> purge`** is a delete, with all of §6.3, then the erasure of the folder of `past/` which that
  delete has just filled, and of row 12. The backup it made goes last, and only when backups go at all.
- **It erases in the same run only what it has proved**: the files were ours when it began, the mark held no earlier
  copy, and it saw the keys go itself. Else (the machine was free, an earlier run was taken up again, or X was also
  on another broker) it stops after the move, `partial`, removes no backup, and names `purge --id <id>`. The question
  of the delete and of the purge names each other broker, and the last line says how to keep that life here: `up` there,
  `down`, `past adopt <id>`, `up` (an adoption is refused while a dispatcher runs, §3). On "moved" and "another's" it erases nothing here.
- **`agentbus -p <p> purge --id <id>`** erases from `past/` what that name covers: `<id>` with its `-2` and so on
  (eight characters are enough when they name one life), `unknown-<time>` or `legacy-<time>`. **It touches nothing
  else: no key of the broker, no `history/`, no mark** (DEL-T13). So it reaches no life that is in use, here or on
  another broker, even one restored under the same id.
- An id that is not in `past/` is refused: the current life's, with the first form named; an unknown one, with `past
  close`.
- With no current life and no `--id`, it is refused with the list: it never guesses, even when there is one.
- **The conversations may be elsewhere too.** Every project of today has a second copy in row 8 (part 1 never changes
  the original), which may also hold those of a project of that name on another broker; and an adoption may have
  copied them to another life. When either exists, the outcome is `partial`, on the first line, with the command that
  erases the rest (security, S4).
- **Backups, only on request** (the person, §11 Q2): with `--backups`, or with the setting `projects.delete_backups` on.
  Without it a purge removes none, the one it has just made included, and names each one it leaves: the
  conversations can still be read there. On request, only those whose every entry is of this life (DEL-T07). None
  when that life may be in use: the mark
  held an earlier copy (`life.json` keeps each), the broker or this machine's mark names it, `history/<id>/` is here,
  or the broker cannot be read. An archive with other projects, one that cannot be read, and one made before ids
  existed are kept and named.
- It ends by looking again for each thing it removed, then lists what stays and why. Another host, or a file that
  could not go: `partial`, exit 3 (DEL-T09).

### 6.5 Who may

| Who | reset, delete, purge, `past close`, `past adopt` | By what |
|---|---|---|
| the person, from their shell or busmon | yes | |
| any agent, master included | no | `agentcaller.Refuse` with the process ancestry, before any read; the relay has no such operation; new deny rules in `roles.toml` for `agentbus delete`, `reset`, `purge`, `create`, `past`, **each in the PR that brings its command** (§8), each after `-p x`, `--project x`, `--project=x`, `-H` and `rtk`, as those of `deliver` |
| a process that hid its ancestry and its name | not stopped | as today: the check is a guard, not a boundary (`internal/agentcaller`) |

`-y`, `--yes` answers the question and nothing else: caller, quiet check, backup and life check stay (DEL-T14).
For a purge it works with `--id` alone: the purge of a project in use is always typed. There is no `--force`.

### 6.6 Output

Text as in the mission's §6. `--json` prints the plan or the result: `v`, `op`, `project`, `project_id`, `broker`,
`state`, `remove`, `past`, `keep` (each: `what`, `where`, `why`), `hosts`, `outcome`, `steps`, `left`. Exit: 0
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

`--url` follows busmon's rules (`applyURL`, `cmd/busmon/flags.go`), moved to `cli`: it wins over `REDIS_URL`, and is
refused with `--host`; so is `--host` when `REDIS_URL` is set, which agentbus ignores today without a word (CLI-T09).
`version` and the help still answer then. Its help says that a password is safer in `REDIS_URL`, and an error never
prints the URL's password.

**What C1 settles** (read and probed at `b3c3fcd4e`):
- After the command, `--project=x`, `--host=x` and `--url=x` are read as `--project x` is. Today only the form in two
  words is: `board --project=other` runs on the project of the environment.
- Words after a bare `--` belong to the command that follows it, and are never read (`run --cap`, `agent-enter`).
- `--project`, `--host` or `--url` with an empty value, or with none, is refused by both binaries, exit 2. Today
  `-p "$X"` with `X` empty runs on `AGENT_BUS_PROJECT`, or on every project (`backup`, `suspend`), and
  `busmon -u "$X"` drops `REDIS_URL` and goes to `REDIS_HOST`. A word that starts with `-` is no value.
- `--host` or `--url` given twice must be the same, as a project (§7.2). That refusal names no URL.
- All of this is settled before the first command that `main` answers, `backup` and `suspend` among them: they come
  before its "project required" (`cmd/agentbus/main.go:166`).
- An unknown option before the command, or an unknown command, is refused by its name, exit 2, before any connection,
  with or without a project (CLI-T08).
- **A new way to name the broker is guarded wherever `--host` is.** `auditRulesCall` (`cmd/agentbus/rulesaudit.go:65`)
  refuses `--url` in a call that a Codex rules file allows: it would send the agent's credentials to another broker
  with no prompt. `DeliverProjectDenies` (`rolecfg/toolrules.go:36`) denies `agentbus deliver` after each spelling of
  `--url`, as after each of `--host`. `agentbusVerb` (`rolecfg/dangerous.go:311`) refuses an allow rule with an option
  it does not know, so it stays closed; it learns `-u` and `--url` to read such a rule.
  `notifications setup`, `add`, `remove`, `rename` and `show-topic` refuse any global option, wherever it stands
  (`GlobalFlags`, `cmd/agentbus/notifysetup.go:110`), because their denies name only the plain and the project's
  spellings: `--url` is one more, whatever step of the parser takes it out. `notifications test` refuses `--url` too.
  These six keep their exit 1.
- **`--url` does not move the check of who calls.** `agentcaller.Ancestor` connects with no host
  (`internal/agentcaller/agentcaller.go`), so it reads the agents of the environment's broker, whatever `--host` says.
  It does so with `--url`: otherwise an agent would name a broker where it is not registered, and pass for the person
  in a command that acts on this machine. A person whose environment names no broker that answers is refused there, as
  with `--host` today, and sets `REDIS_URL`. busmon's own `--url` moves the check today; C1 does not change it.
- **`up` and `start` refuse `--url`**, exit 2, and name `REDIS_URL`. They copy the environment's `REDIS_*` into the
  services' env file (`envKeys`, `service/env.go:23`): an option of one call would stay for every service, with its
  password. The test is a unit test: `up` runs docker for real, whatever its home.

### 7.2 Choosing the project

`-p`, then `AGENT_BUS_PROJECT`, then what a command says of itself. Never the variable for: reset, delete, purge,
create, up, down, restart, suspend, backup, restore, update. A name given twice must be the same, in agentbus and in
busmon: two that differ are refused, exit 2, before any connection. `backup` and `restore` are the exceptions: they
take several projects, each with its `--project`. So is `mem person recall`, whose own `--project` is a filter: today
it is read only behind a global one, and C1 leaves that as it is.

### 7.3 agentbus

| Command | State | What it is |
|---|---|---|
| `projects [--json]` | exists | each line gets `project_id` |
| `-p x info [--json]` | new | one project: state, id, hosts, sizes, past lives |
| `-p x create [<path>]` | new | writes the template and claims the id; starts nothing. It is `start --save`, under its own name |
| `-p x up`, `down` | exist as `up x`, `down x` | both forms stay |
| `start` | exists | guesses the project from the folder, asks, then `create` and `up` |
| `-p x restart` | exists as `service restart` | the services, not the agents' terminals |
| `-p x suspend`, `resume`, `health` | exist | none |
| `suspend --all`, `resume --all` | the second exists | below |
| `-p x reset`, `delete`, `purge` | new | §6 |
| `[-p x] past`, `-p x past close <id>`, `past adopt <id>` | new | §2.2, §3 |
| `-p x backup`, `restore <archive>` | exist | none |

`--dry-run`, `--yes` and `--json`: reset, delete, purge; `create` has the first and the last; restore and suspend keep
what they have. `--quiet` on reset, delete and purge. `--verbose` is not added: nothing would read it.

**`suspend --all`** (the person, §11 Q3) puts every project of the machine to sleep, as the bare `suspend` does today. With
`-p` it is refused, exit 2.
- The bare form works in the release that brings `--all`, with one line on stderr that names both forms; from
  the next release it is refused, exit 2, with the same line. `--dry-run` follows the form it is given with.
- **It never takes the project from the environment.** Today it ignores `AGENT_BUS_PROJECT` (`main.go:197-200`). Taking
  it instead of refusing would put one project to sleep where the person asked for all, before a reboot.
- `suspend --status` only reads: it needs neither, and has no warning.
- Inside an agent's terminal the command goes to the dispatcher, for that terminal's project (`hostrelay.go:156`).
  That does not change, and `--all` is refused there, as any other word is.

**What C2 settles** (master's ruling on the architect's report `1798208693269-0`):
- `create` claims the id first, then writes the template, with no `[start]` table: no answer, so the modes of
  `roles.toml`, as with a plain `start`. A run that stops between the two is finished by the next. A template that is
  there, readable or not, is never written over.
- `create` refuses `--url`, exit 2, and `--host` for the same reason: `up` uses the environment's broker, and a claim
  on another one makes two lives.
- Its deny rule is made at launch, for each role that is denied `past`: the plain form, and after `-p x` with the
  project's name, as `deliver`'s. `agentbus -* create*` would deny any message that says "create". The plain form is
  not in `roles.toml`: the shared list there is at `maxRules` (64), and an older agentbus that reads the file refuses
  a longer one whole. So `maxRules` does not change.
- In `-p a up b`, `b` is the folder; when there is none of that name, the command is refused, exit 2. `-p a up a` names
  the project twice, unless a folder `a` is there.
- `info --json` is the project's line of `projects --json`, with `hosts` and `hosts_known`, `sizes` (`broker_keys`,
  `files_bytes`), `past` and `past_known`. `project_id` is `""` for none and `null` when it could not be read. `info`
  reads `AGENT_BUS_PROJECT`; the text of `projects` does not show the id.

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
  writer, whose test calls every method, and `refuseReadOnly` on keys and children (`startRun`, `sleep.go:190`). Its
  two exceptions, starting the services and resume, are off here. The gate is added where a child starts outside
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
- busmon's palette and `Z` run `suspend` with `--project`: Q3 does not touch them. No script, unit, workflow, role or
  skill runs the bare `suspend` (`git grep` at `86627da48`, the same kinds of files); the deny rule `agentbus suspend*`
  (`roles.toml:219`) covers `--all`. The person's documents name it, to change in C2: `README.md:225`,
  `README.fr.md:222`, `OPERATIONAL-GUIDE.md:321`, `:373`, `:407`, `OPERATIONAL-GUIDE.fr.md:310`, `:366`, `:401`,
  the help and its example (`commands.go:850`, `:860`), and `quickstart.md:215`, which gives it for one project: `-p`.

## 8. The pull requests

One at a time per row group; L and C do not touch the same files until C3.

| PR | Step | Content | Needs |
|---|---|---|---|
| L1 | 3 | the claim at creation, the copy, the mark and the table of §2.3 with its restore and its update, `past`, `past close`; today's delete in busmon closes the life (§2.4), or the next `up` would be refused, and keeps rows 14 and 15 and the backups while there is an earlier copy; the kind `project-copy` in the broker's rules (`acl sync`); the deny rule of `past`, which covers L2's `adopt`. **No Lua script changes**: `project-copy` is written by its own step, through the Go broker interface (§2.2) | P0a, P0b (both change `backup/restore.go`) |
| L2 | 3 | cache and images by life, how long `past/` stays, row 8 pruned again, backups protected per id, `past adopt`, the `builds` check | L1, P0b |
| L3 | 4 | `internal/project`: today's delete moved behind Plan and Apply, both faces on it, the life in the script; no new command. `deleteIfQuiet` takes the id and the copy | L1; family 15 of the broker interface (`2026-12-23-broker-interface-design.md`), which converts `deleteIfQuiet` |
| L4 | 4 | `agentbus reset` and `delete`, `--dry-run`, `--json`, their deny rules, `life.json`, the question on an earlier copy, the backup read back; busmon's panel without `n` | L3, P0b |
| L5 | 4 | `purge` and its deny rule; `projects.delete_backups` moves to it | L4, L2 |
| C1 | 5 | `-u`, `-V`, one target, an empty or unknown global refused, `cli`'s exceptions, `--url` in the three guards that hold for `--host`, and never in the check of who calls (§7.1) | |
| C2 | 5 | `create` and its deny rule, `restart`, `info`, `project_id` in `projects`, `-p` with `up` and `down`, `suspend --all`, the bare form with its warning | C1, L1 |
| C3 | 6 | busmon's forms, deprecations, `--projects`, `--page` | L4, C1 |
| C4 | 6 | `--readonly` | C3 |
| C5 | 6 | the bare `suspend` refused | C2 released |
| D | 7 | user and operator documents, migration, the final report | all |

The person chose, on 2026-12-23, that L1 goes ahead with no change to a Lua script and that L3 waits for the conversion.
Behind L3 wait L4, L5, C3, C4 and D; L2, C2 and C5 do not.

P0a, P0b, L1 to L5, C1 (a new way to name the broker) and C4 are risky, with security. `reviewer-codex`, which the mission calls `codex`, reviews each
after its code and before its merge, on its exact head, with the list of facts in the mission's §12.

## 9. Limits

- A purge erases files, not the disk's free blocks, and nothing of rows 18 to 22.
- A machine that is off keeps its files until the command is run there.
- **A machine serves one project of a name.** Where `demo` is alive on two brokers, the second one is refused here,
  and `past close` with it, as long as the first one exists: use another name, another account or another machine.
- A broker cloned whole, its dump copied, has the same id and the same copy: nothing tells the two apart, and a
  delete or a purge on one takes this machine's files from both. A restore by `agentbus` makes no such clone, but one
  by a build before L1, with `--with-runtime` and an archive made since, does: it puts back keys it does not know
  (`backup/restore.go:29`, `:231`).
- A life restored on another broker **from another machine** is not seen from here: a purge with `--backups` can remove
  this machine's backups of it. The plan says so.
- An unknown life stays on the disk until the person closes it.
- At the update that brings the mark, a machine whose old unit already served a project made again under its name
  keeps serving it, as before the update (§2.3).
- A machine that starts for the first time after that update to stand by for a project stops until `up` is run there:
  until then nobody takes over from the other one. `health` shows it.
- A mission of the next life, on a change of the same name, goes on from the branch the old one left in the repository
  (`EnsureBranch`, `mission/git.go:111`, never moves a branch), as it does today.
- A person's process that hides its ancestry passes for the person (§6.5).

## 10. Acceptance tests

In `tests/acceptance/lifecycle/`, on a disposable broker and a home of their own, through the two built binaries. One
PR per step, merged before that step's code, each test gated until then.

| Before | Proves |
|---|---|
| L1 | SEC-T01, T04, T05, T08, T11 from `up`; each cell of the table of §2.3, on two machines and on two brokers, services started at login included, the missions service alone among them; a stop between each two steps of taking, restoring and closing; busmon's delete, then `up` under the same name; the dispatcher with a broker that is late: it comes back; the holder with none: it starts; a mission's worktree and Codex's rules do not reach the next life; a mission on the same change name starts; a repository whose config names an fsmonitor and a filter: neither runs; after a data loss, with agents still writing, the restore keeps the run files and the later archive; one life on A, then B, then C: the mark keeps A's and B's copies, and a delete on one takes that one alone from it; X on A, restored on B from this machine, `projects.delete_files` and `delete_backups` on, busmon's delete on B: the template, the settings, a worktree of the checkout with uncommitted changes and X's older backups are still there, the onboarding key and `services/<p>.env`, 0600, are in `past/`, and the output names A; `past close` names each earlier copy's broker; `agentbus update` from the previous release on a machine that stands by, with and without an id on the broker; that update, a rollback, the project deleted and made again with the older build, then the update: it ends, the new life runs, and the first one's archive is still there, the same with no id on the broker; X on A with a waiting mark, asleep, and a project of its name on B, once with an id and once without: `-H B delete`, both settings on, and `-H B up` change nothing of X here, and X then starts on A, the same when the copy could not be written; two machines on one broker, the update on the one that stands by, with the other's record in place: it ends, with no mark before it and after the rollback above, both services run, and the first life is still among the mark's earlier copies; X on A, restored on B, then another life restored on B with `--force`: X's template, `roles.toml` and prompts can still be read; a delete that a lease coming back refuses: `services/<p>.env` is still there; a service of L1 that finds another's life still stops, also after `service restart`, and when that restart comes before the service has seen the change; `restore --files-only` leaves the copy, the keys and the mark as they are; `past close` from an agent's terminal, each form of the deny rule included, is refused before any read; a stop between the claim, or the restore, and the copy; a waiting mark whose copy could not be written, the project deleted and made again from another machine, then this one's unit: the first life's worktree outlives a delete here, the same when an older build made it again, with an id and no copy; an older build's restore of a backup of L1 brings no copy; X alive on A with no earlier copy in its mark, an older backup restored on B with `--force`: its template, `roles.toml` and prompts as they were can be read; a unit that waits for a late broker does not read as an older build, and one that ends for it fails; `up` refused while a service of the name runs here; a delete on a free machine, which served the life or not; `swap` and `init` refuse another's |
| L2 | SEC-T09, T10; an old day file of row 8 goes at its age after the copy, and stays while the copy fails; what is in `past/` goes at its age, by the machine's setting, and nothing else does, a mission's worktree included, nor what a `--force` set aside while an earlier copy is listed, nor a folder with no `life.json`; a deleted life's backup stays when the name is used again; adopt: refused to an agent, under a dispatcher, for another name; nothing twice |
| L3 | differential: `busmon --delete` before and after the move, on the same projects, refusals included |
| L4 | an `up` during a delete; each line of §6.3's two tables, the new life unchanged with and without `--yes`; begun on broker A, run again on B: nothing moves; X deleted, or its delete stopped at any step, with Y here since, or Y of another broker: Y unchanged, its units, settings and template included; refused at step 5: the life stays, purged from nowhere; in busmon's panel `n` does nothing, and a backup that fails deletes nothing; DEL-T01 to T06, T08 to T12, T14, T15; the case of L1 with both settings on, by `-H B delete`: the same is left; the copy on A said to be gone: they go; with `--yes`, or with A alive among the person's hosts, restored there again too: they stay, and it is not asked; data lost on A and restored on A: it is asked; and the same without an earlier copy removes what the settings say; reset keeps the archive and says so; the plan of `--dry-run` equals what `delete` then does |
| L5 | DEL-T07, T13; with neither `--backups` nor the setting, every backup stays and is named; with either, those of this life alone go; a delete with the setting on removes none; X on A, restored on B: `-H A purge` changes nothing of it here, also when it takes up a delete of X that had stopped on A; and `-H B purge` leaves X's archive and worktrees in `past/`, and its backups, and names A, also with both settings on, where the template, the settings and a worktree of the checkout stay too; the line it gives to keep that life works as written; `partial` while a second copy exists; after a purge, no text of the life in any file below the home but the rows it names |
| C1, C2 | CLI-T01 to T10, T12; `suspend --all` and the bare form put the same projects to sleep, the bare one alone with a line on stderr, `AGENT_BUS_PROJECT` set or not; `--all` with `-p`: exit 2, nobody sleeps |
| C5 | the bare `suspend`, with and without `AGENT_BUS_PROJECT`: exit 2, nobody sleeps; `suspend --status` still reads |
| C3, C4 | CLI-T02, T05, T11: with `--readonly`, every key of the key list leaves the broker unchanged |

Properties, over generated sets of projects, whose names are prefixes of each other (`demo`, `demo-2`): no operation
on one name changes a key or a file of another (DEL-T05); any of the three run twice equals run once.

## 11. The person's answers

Asked on 2026-12-22 (`1797967017191-0`), answered the same day, relayed by master (`1797974965487-0`). The design follows
them.

- **Q1. What is left of a deleted project** is kept for `history.keep_days`, 90 days by default, then removed (§3). At 0
  nothing is removed, as for a live archive. One exception, the design's and not the person's: a mission's worktree
  stays until a purge, since it may hold work that is nowhere else.
- **Q2. A purge removes the project's own backups only on request**: `--backups`, or `projects.delete_backups` on (§6.4).
- **Q3. `suspend --all` is required** to put every project to sleep. The short form works for one release, with a
  warning, then is refused (§7.3).
- **Q4. busmon's `n`, a delete with no backup, goes**: a delete always backs up first, and one whose backup fails
  deletes nothing (§6.3).
