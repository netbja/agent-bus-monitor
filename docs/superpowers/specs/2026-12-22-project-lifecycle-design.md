# A project's identity and life cycle (project-lifecycle)

- Status: r3 (r2: the proof of r1 looked at the last entry only; r3: foureyes's four points on the copy;
  r4: two brokers can give one id to two entries, reviewer-codex on P0a's code). Sections 1 and 2 are complete and can be coded: they are the mission's step 2, which ships
  alone. The later steps are listed in §3 and follow in this file.
- Mission: `docs/mission-master-agentbus-busmon.md` (the person's, entry `1797965291042-0`). It is the
  reference and is not restated. Test names SEC-Txx are its §10.
- Task `p0-lifecycle-design`. Base: origin/dev `cb920c677`; every file:line was read there.
- Claims: **[code]** read at the base, **[live]** measured on this host on 2026-12-22, read only.

## 1. The defect

**The archive's identity goes from the disk to the broker.** It must go the other way.

- The archive is one directory per project name, `<state>/agentbus/<project>/history/`
  (`service/paths.go:59`, `history/archive.go:571`). A delete removes the keys, the services and the
  settings table, not this directory (`deleteProjectNow`, `cmd/busmon/main.go`) [code].
- The writer takes the id it finds in `cursor.json` (`recover`, `history/archive.go:209`) and the
  dispatcher publishes it on the broker at every pass, over any other (`dispatch/history.go:93-98`,
  `fencedSetArchiveID`, `bus/archiveid.go:22`). So the first dispatcher of a new project names the old
  project's archive as its own, and appends to it [code].
- Two readers compare the ids: `agentbus history` and `economy` (`history.BelongsTo`). The others open the
  directory by name and compare nothing [code] (`git grep -n 'history\.Read\|history\.Dir'` at the base,
  tests left out; every hit is here or in §2.4):

| Reader | Where | What it can show or decide from another project |
|---|---|---|
| busmon's chat | `cmd/busmon/chat.go:422` | the old conversations (SEC-01) |
| busmon's History, its older days and its gaps | `cmd/busmon/history_page.go:226`, `:305`, `:256` | every archived stream |
| `agentbus thread`, a request's body | `internal/busarchive/busarchive.go:37`, `:94` | an old message or thread, by id |
| the approval checks | `archivedReplies`, `cmd/agentbus/retropropose.go:654`, given to `SetApprovalArchive` by `holderdrain.go:56`, `initcmd.go:54`, `initgrade.go:136`, `initstart.go:348`, `:462`, `plancmd.go:53`, `updatecmd.go:173`, `retropropose.go:448` | an old reply read as an approval. It must answer an ask of the same id, so it is unlikely, but it is an authority read by name |
| onboarding's kept answers | `cmd/agentbus/initanswers.go:56` | an old answer, by id |
| retro's evidence | `cmd/agentbus/retropropose.go:620` | that an old id exists |
| the person's memory | `personmem/source.go:99` | an old entry of any project, by id |

**Neither an id nor the name is enough for the projects that exist.** Five archives on this host have no id
(ids came with #1163, 2026-12-15, in no release yet), and some already hold two lives of one name: a project
deleted, made again, then archived by a released build into the same directory. Measured here, against
each stream's oldest live entry (three names are changed here) [live]:

| Project | Archived | From | Oldest live entry | What the archive is |
|---|---|---|---|---|
| `demo` | 166 | 11-16 | 11-16 | its own |
| `project-a` | 1381 | 08-18 | 07-21 | its own |
| `project-b` | 918 | 11-10 | 11-10 | its own |
| `agent-bus-monitor` | 74205 | 10-20 21:29 | 10-20 23:15 | its own |
| `myproject` | 1387 | 08-19 | 11-15 | **two lives**: 941 entries of the first, 446 of the second |
| `starttest` | 26 | 11-02 | none | a deleted project's |

A fix that only compared ids would hide four real histories. One that asked whether the archive's last entry
is live would keep showing the first `myproject` in the second (security, r1).

## 2. The fix that ships alone (mission step 2)

### 2.1 The rule

1. **The broker names the project; the disk follows.** `{p}:project-id` is 32 hex characters, drawn at
   random, written once, never replaced, and gone with the project's keys. Nothing on a disk sets it.
2. **An archive is `<state>/agentbus/<project>/history/<id>/`, and is reached through that id alone.** Every
   reader and the writer ask the broker for the id first, and check its form before it becomes a path.
3. **Everything else under `history/` is set apart**: never read by a page or a command, never appended to,
   never changed, never deleted by this step. That is today's archive too: what is proved to be the
   project's own is **copied** out of it, once (§2.3).
4. **No id, or an id that cannot be read, reads no archive.** The live streams are shown, with the reason.

A new key, not `archive-id`: a dispatcher of an older build, on this machine or another, writes
`archive-id` whatever it holds. No new code reads it. It is no longer written; it stays in `keyKinds` so
that a delete and a backup still know it.

### 2.2 What the dispatcher does

Steps 1 to 3 are a chore of their own, at once when the lease is taken and then every minute until they are
done, **whatever `history.keep_days` says**: at 0 the history chore does not run (`dispatch/loop.go:297`), and the
project would have no id and lose sight of the archive it has. Steps 4 and 5 are that chore
(`historyPass`, `dispatch/history.go:70`), which waits for them. All under the lease.

1. **Read the lease and the id together.** Not the holder: stop, as today. An id that has another form:
   stop, log it once, write nothing, and never replace it (SEC-T09).
2. **No id: claim one.** `ClaimProjectID(token, id)` is one script: refused without the lease; if the key
   exists, it returns what is there; else it sets the proposed random id and returns it. The dispatcher uses
   what comes back, never its own proposal (SEC-T11). No proof is involved, so none can go wrong here.
3. **No `history/<id>/`: make it**, with what §2.3 copies, or empty. The directory appears by one rename, when
   it is complete. **Any error before that ends the attempt with nothing written** (a broker or a disk error, a
   lock held, a day file that cannot be read, the time limit), and the next one starts again: a failed
   attempt never decides that the history is not the project's (security, S2). A torn last line, which a crash
   leaves, is no error: it is skipped, and the original is not cut. **An error that stays is seen:** nothing is
   archived meanwhile and `cmd` keeps about a day, so a new health check, `history`, warns at the first failed
   attempt, with the reason, and fails after an hour.
4. **Append to it.** `Writer` is given its directory and its id; it draws none, and refuses a `cursor.json`
   that says another. When the id differs from the last pass's, the writer starts again from nothing:
   positions, gaps and turn belong to one id (SEC-T07).
5. **Every read of a stream is fenced:** the lease, the id and the entries (or the oldest entry) come from one
   MULTI. If either has changed, the pass ends there. A dispatcher that slept through a delete and a new
   project so reads none of the new one's entries, and appends none to the old archive (SEC-T08). The same
   check comes right before the rename of step 3.

### 2.3 What is copied from today's archive

`history/*.jsonl` and `history/cursor.json`, the archive of the builds before this one, may be the project's,
another's, or both. Its `archive_id` is not read: an older build publishes it over any other.

- **The bound:** the oldest entry still live on this broker in any of the archived streams (`history.Streams`).
  **An archived entry not older than the bound is copied; an older one is not.** Two lives of one name on a
  broker never overlap, because a delete removes every stream, and an entry's id is the broker's clock. So
  what is not older than an entry of this life is of this life. The name proves nothing.
- **One atomic read** gives, for all the streams, the bound, the ids still live and `XINFO`, with the lease and the
  id. Read apart, a trim in between makes a live entry look gone, and a real history would be refused for good.
  **What the entries say is read before it**, in pages under the same fence: they are megabytes. An entry trimmed
  between the two still judges its line, since its words were read; one added between the two is in no archive of
  before, so a line that has its id is another broker's and refuses the copy.
- **Three checks refuse the whole copy** (the new archive then starts empty, at the streams' oldest entries).
  They catch an archive that two brokers fed under one name (SEC-T04); the first two count distinct ids:
  - an archived entry not older than its own stream's oldest live entry is not live;
  - a stream has more archived entries between the bound and its oldest live entry than the broker has
    removed from it (`XINFO STREAM`: `entries-added` less `length`). A server that does not give it is older than
    the bus supports (7.2, `bus/ideas.go:161`): that is an error of §2.2, never a check passed or failed;
  - an archived line does not say what the entry read under its id says: the same fields, each with the same value.
    That holds for every entry read, also one a trim took since, and also when that trim moved the bound past the
    line. A line whose id is live, with nothing read under it, refuses too.
    An id is a broker's clock, so two brokers can give one id to two entries: an id that is live does not prove
    the line. Every line is compared, a second one of the same id too. Two differences are the writer's own
    and refuse nothing: a field it redacted, always whole (`[redacted]`, `history/archive.go` `redact`), and
    a byte that is not UTF-8, which JSON holds as U+FFFD.
- The lines are copied as they are. **A gap line** is copied when it ends after the bound, and one that starts
  before it is made to start at the bound: at the join of two lives the older writer wrote the first life's last id
  as its start, and the pages show it as a date (`from` `unknown` stays: no date is shown). The copy goes to
  `history/.<id>.tmp/`, then is renamed; one left by a crash is removed and made again. It has 60 s of its
  own, not the pass's budget (44 MB, the largest here, is read and checked in 0.7 s [live]), and holds the old
  directory's `.lock`. The new `cursor.json` records the bound and how many entries stayed behind.
- The original stays whole, so an older build still finds it.

On this host it copies all of `demo`, `project-a` and `project-b`, the 446 entries of the second
`myproject`, 74184 of `agent-bus-monitor`'s 74205 (its first two hours stay behind), and nothing of
`starttest`. The first two checks pass in all six [live]. The third, run by coder on a copy of
`agent-bus-monitor`'s archive: about 11500 live entries compared, none differs.

`entries-added`, on a disposable Redis 7.2.4 (probe, 2026-12-22): 20 entries, trimmed to 5: 20; `XTRIM 0`:
20; `DUMP` and `RESTORE`: kept; `DEL` and a new entry: 1.

**What it does not prove:**
- A clock of the broker set back across the delete. The first check catches it while those entries are live.
- An archive fed by two brokers, whose other broker's entries all fall where a stream was trimmed, and each
  either fits in a hole of this one's or has the id of an entry this broker trimmed before its pages were read. In the second case no hole
  is needed, since the id is counted once, and nothing on the broker says any more what that entry was.
- A broker restored from an older backup before this runs: the entries archived since are no longer live, so the
  first check refuses a real history.
- A project of its own whose seven streams were all trimmed: what is older than their oldest entry stays
  behind. `verdicts` and `swaps` are rarely trimmed, and `busmon --reset` leaves them and `health:log`
  (`bus.ResetKinds`). In these last two cases nothing is lost: the recovery by hand is step 3's (§3).

### 2.4 The readers

- **`history.Open(ctx, root, projectID)` returns an `Archive`, and only an `Archive` reads.** `ReadDays`,
  `ReadBack` and `ReadGaps` become its methods, its directory is not exported, and the zero value reads
  nothing, with no error, as an empty directory does today. A reader that opens an archive by name then
  does not compile. `BelongsTo` and `history.ArchiveID` go.
- The callers: the table of §1, `cmd/agentbus/historycmd.go:174-187` and `economycmd.go:68-70`.
  `personmem` asks the id of the entry's own project, on the client it already has.
- Each load asks for the id again: busmon left open while its project is deleted and made again does not
  read the old archive. What it already shows stays on that screen until it is closed: step 3.
- **`busarchive.Memo` remembers one project's answers, found or not.** It asks for the id at each call, and an id
  other than the one its answers are of empties it: a busmon left open would else say of the new project's request
  what it had read of the deleted one's. An id that cannot be read is an error, never an old answer. While the
  project has no id it does not remember "not found", or an entry would stay unfound after the first pass names it.
- **What is said**, once, by `agentbus history` and the History page: `this project's archive is not ready yet:
  agentbus health history says why`, or `<n> older entries kept under this name are not proved to be this project's:
  set apart in <path>`. No text, id or date of theirs is shown.
- A project that was stopped before this fix and is not started again shows its live streams alone until
  its dispatcher runs once.

### 2.5 Backup and restore

- **A backup takes `history/<id>/` alone**, not all of `history/` (`historyFiles`, `backup/gather.go:137`,
  walks everything below it). Else a new project's backup would hold the old one's conversations. A project
  with no id yet has its archive in the manifest's `LeftOut`, with the reason, and in the command's output.
- **`project-id` is a record** (`keyKinds`): restore writes the records alone unless `--with-runtime`
  (`backup/restore.go:231`), and a restored project is the same project (SEC-T12).
- **Restore puts an archive in `history/<id>/`**, never in `history/`, where today's restore writes and keeps
  a file already there (`restore.go:349`, `restoreFile`). The id is the backup's `project-id`, its form
  checked before it is a path.
- **A backup made before this fix has no `project-id`, and its archive may be two lives as well.** Restore
  draws an id, writes it on the broker if there is none, unpacks the files beside, and copies by §2.3 against
  the streams it has just restored. With `--files-only`, or when the project has no key on the broker, it
  leaves that archive out and says so.

### 2.6 Who can write the id

| Who | Can write `{p}:project-id` | Effect |
|---|---|---|
| the dispatcher's user | yes, through the claim, once | names the project |
| busmon, admin (the person) | yes | their own machine |
| master, an agent, a reviewer, observer, concierge, ping | no: `aclDispatcherOnly` (`bus/acl.go:67`), as `archive-id` today | none |
| anyone, with the broker ACL off | yes | could name an old id and so show that archive. They run under the same account and can already read its files |

An agent cannot write the id, but it can write the archived streams, and could so get an old life past §2.3 on
purpose: delete a stream, add an old id, raise its count (`XSETID`). It gains nothing: it runs under the same
account and can already read those files.

**The dispatcher cannot write a new kind until `acl sync` has run**: its rules list the kinds one by one
(`aclWrites`). Until then the claim is refused, the `history` check says so, and nothing is archived; the streams
keep their entries (`cmd` about a day). `agentbus update` runs the sync before it restarts a service
(`docs/operator-notes.d/acl-sync-3b.md`); after an install from a checkout the person does, from busmon's
row or with `acl sync --all`. P0a's operator note says so, and its author checks that the pass resumes with
no gap line.

Also: `HasKeysBesidesDispatch` (`bus/projects.go:252`) leaves `project-id` out, as `archive-id`, or a
deleted project would look alive to its old dispatcher. And `deleteIfQuiet` (`bus/deletequiet.go`) always names it, as
it does the leases: the delete lists the keys first, and an id claimed in between would pass to the next project.

### 2.7 Not covered by this step

- An older `busmon` or `agentbus` still opens the archive by name: going back to an older build brings the
  defect back, and does not see an archive in `history/<id>/`.
- Two brokers with a copy of the same data have the same id and share an archive on one machine.
- **What is set apart stays on the disk until step 4, past `history.keep_days`, and that is every project's archive
  of before, copied or not.** It holds conversations. The operator note says so; §3, question 1.
- Another local file keyed by the name, `~/.cache/agentbus/busmon/<project>.json`, holds ids and times,
  no text (`cmd/busmon/localcache.go:14-30`). It moves under the id in step 3, with the other files of the
  inventory.

### 2.8 Two PRs, both before any release

| PR | Content | Files |
|---|---|---|
| P0a | §2.1 to §2.4, §2.6 | new `bus/projectid.go`; `bus/acl.go`, `keykinds.go`, `projects.go`, `events.go` (`SurvivesReset`), `deletequiet.go`, `testdata/acl-inventory.json`; `history/`; `dispatch/history.go`, `loop.go`; `health/health.go` and its check; the readers of §2.4; an operator note |
| P0b | §2.5 | `backup/gather.go`, `backup/restore.go` |

Class risky, with security, and `codex` after the code, as the mission asks.

### 2.9 Tests, red first

They are the author's, on the reproduction of `p0-archive-repro`. Each runs on a disposable broker, with a
state directory of its own.

- **SEC-T01, T13 to T16:** a project with a conversation, archived, is deleted by the real delete core, then
  made again under its name. None of its text comes out of: the chat (`w`), History, its older days and its
  gaps, `agentbus history`, `thread <old id>`, a request's body, `economy`, the person's memory, retro's
  evidence, the approval replies. **Both before the new dispatcher's first pass and after it.** One case per
  reader. One more with a busmon left open across the delete: a request's body it had read is not said of the new project.
- **SEC-T02, T03:** a dispatcher that restarts keeps the id, the directory and the positions: no gap line,
  no entry twice. For an archive copied by §2.3 and for a new one.
- **A project made again before the fix** (security, S1): the old build's writer appends the second life to the
  first one's directory, then the new dispatcher runs. Only the second life comes out, from every reader above, and no date
  of the first: the gap line at the join is in the test.
- **The copy:** whole for a project of one life, with and without an `archive_id`; for the same after
  `busmon --reset`; nothing for the name alone. Each check of §2.3 with an archive that only it refuses.
  For the third: another broker's entry under a live id refuses, alone and beside this broker's own line of that id;
  a redacted field and a byte that is not UTF-8 do not. The same with that entry trimmed after its page was read, the
  bound moved past it or not: another broker's line refuses, this broker's own does not.
- **History off** (`history.keep_days` at 0): the project gets its id, and its archive of before is still read.
- **A trim during the copy**, between any two of its reads: the whole history is copied.
- **The copy that fails** (S2): once for each error of §2.2 step 3, and a stop before the rename. Nothing is
  written, the id stays, the health check says why, and the next attempt copies everything. A torn last line is no
  failure.
- **SEC-T04:** two brokers, one name, one state directory: two ids, two directories, neither shown beside
  the other, and an old archive fed by both is refused.
- **SEC-T06, T07:** the leftover archive, id and cursor: no byte of it changes, copied or not, and the new
  archive starts at its streams' oldest entries.
- **SEC-T08:** a pass stopped after its lease check, then the delete and the new project, then resumed: both
  archives and the key are unchanged. A second case where it then takes the free lease. A third where an
  older build's `archive-id` is written on the new project: no reader changes.
- **SEC-T09:** a malformed id, and an id that cannot be read: nothing read, nothing written, the reason said.
- **SEC-T11:** two claims at once: one id, the same for both.
- **P0b:** a backup made beside a set-apart archive holds none of it; one made before the first pass says that
  the archive is left out; a backup from before the fix, of one life and of two, restored over another
  project's leftover, shows its own life alone; a malformed id in a backup writes nothing.

## 3. What follows

Steps 3 to 7 (identity from the creation on, migration and recovery by hand, the inventory, `reset`, `delete` and
`purge`, the two command lines, the PRs) are in `2026-12-22-project-admin-design.md`.

Question 1, for step 4 and not blocking: how long what is set apart stays. Recommended: `history.keep_days`, as for a
live archive, since that is the person's own limit on how long conversations are kept.
