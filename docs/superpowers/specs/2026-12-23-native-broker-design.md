# The native broker: one Go process, one SQLite file per project

- Status: r11. The person chose to build steps 1 to 5 on 2026-12-23; no project is moved. r2 follows what step 2 taught
  (§5.2, §5.4). r3 adds what the person asked for on 2026-12-24: a live view of every project (§8.1), files that cannot be
  committed (§3.2) and a bounded size on the disk (§5.6). r4 is the wire as step 3 built it (§4), and what
  each client's sandbox lets through (§8). r5 is the service as step 4 built it (§3.1): what is left to step 6, and the
  sandboxes tried on the person's laptop (§8). r6 is a project taken whole as step 5 built it: its copy, its
  restore, the projects from outside (§4, §7, §8). r7 is `agentbus backup` and `restore` as step 5 built them (§7).
  r8 is busmon's view of every project as step 5 built it (§8.1). r9 is the first part of the script that moves a project (§9).
  r10 is step 6 in parts (§10), and how a project is found by its file (§9).
  r11 is who may write the person's own records (§3.3).
- Base: origin/dev `b33f77ad`. File names were read there. Figures marked **[measured]** come from a throwaway
  prototype, never from this repository's code; the conditions are in §2.
- The person chose this engine on 2026-12-23, after a study of Redis, three SQLite drivers, embedded NATS JetStream
  and this one, and a run on their own laptop. The reason they gave: no more Docker.
- It follows [the interface, step 1](2026-12-23-broker-interface-design.md), whose eight operations it implements.
  "Step 1 §n" below is that document.
- The study, its raw results and the prototype's source are in the project's Claude Code files, not in this repository.
- Not here: TLS and devices, search in the history, delayed messages, rules moved into the broker (§12).

## 1. What changes for whom

| For | Today | With the native broker |
|---|---|---|
| Installing | Docker or podman, an image, a volume, a port, a password file | the `agentbus` binary alone |
| Running | a container | `agentbus broker run`, a user service like the others |
| The data | one Redis for every project, in a volume | one file per project, `<data>/agentbus/broker/<project>.db` |
| Reaching it | `127.0.0.1:6380`, any local account that has the password | a unix socket that only this account can open |
| Agents, `busmon`, `agentbus` commands | | the same commands and the same words |
| Power cut | up to about a second of confirmed writes lost (`everysec`) | none lost |

**One process per host serves every project**, as the [host dispatcher](../../memory/decisions/2026-10-26-host-dispatcher.md)
does. A process per project would add a unit, a socket and a log for each, and isolates nothing more that matters:
each project already has its own file and its own writer.

## 2. Why, in figures

Eight agents, the person's usual six or seven rounded up. End to end is from a send to the moment the agent it
addresses has the message.

| On the person's laptop [measured] | p50 | p95 | Messages/s | CPU idle | Memory |
|---|---|---|---|---|---|
| Redis as installed, `everysec` | 1.23 ms | 1.72 ms | 5,748 | 0.36 % | 22.5 MB |
| Redis, a flush at every write | 8.77 ms | 17.33 ms | 169 | 0.25 % | 22.5 MB |
| Native, `FULL`, first prototype | 15.75 ms | 30.20 ms | 268 | 0.00 % | 9.2 MB |

One flush of that disk takes 6.7 ms (p50). agentbus was at work on the machine during the run, so its disk was busy.
The native broker is slower than today's Redis, and that is the price of losing nothing: at equal safety the two
are close. The first prototype waited for two flushes, one for the send and one for the hand-out. §5.3
does both in one. On an emulated disk of 6.5 ms a flush, that took the p50 from 16.3-17.8 ms to **8.4-8.6 ms**
[measured]; it has not been run again on the laptop.

- **Killed, `kill -9`:** 24 kills of the corrected prototype under load, 71,256 confirmed messages, none lost, none
  given twice after its ack; back in 7 to 9 ms (median) [measured].
- **Power cut**, simulated on the laptop, 50 cuts a mode, SQLite alone: `NORMAL` lost 10,033 of 217,692 confirmed
  writes, `FULL` none of 86,904, no damaged file [measured]. So **`synchronous=FULL` is fixed, not a setting.**
- **The driver** is `modernc.org/sqlite`: no cgo, about 4.2 MB more in the binary [measured]. `mattn/go-sqlite3`
  needs cgo, and gained nothing where the flush dominates. `ncruces/go-sqlite3` has no FTS5 by default.
- **Not measured:** macOS, WSL, a power cut of the whole broker rather than of SQLite.

## 3. The process

### 3.1 Life

- `agentbus broker run` is the process: in the foreground, its log on stderr. The unit runs it. It prints what it
  serves and answers only once the socket listens.
- **Who starts it: the system's own manager**, through `service/`, as for dispatch: `agentbus-broker.service`
  (systemd user unit) or `dev.agentbus.broker` (launchd). `service.Kinds` are per project, so this is a host unit,
  as the updater's is (`service/updater.go`). With `services.manager = none`, `service.Supervisor` runs it, with the same
  restart rule as the holder's. No client starts a broker by itself: never a hidden process.
- **`agentbus up` starts it only on a machine that has a project on it**, that is a `<project>.db` in its directory, before the
  project's own services, and waits for its answer. Anywhere else it installs nothing and says nothing. Until step 6 that is every machine.
  When it does not start, only a project that is on it is refused; for any other, `up` warns and goes on.
- **The person's commands:** `agentbus broker status`, `start`, `stop`, `restart`, `remove`. The last four are refused inside an agent. `remove`
  keeps the projects' files.
- **It says its build.** A `hello` that names no project is answered with the build, then closed: `status`, the wait after a start and the
  health check use it. The `native-broker` check fails when a project needs the broker and it does not answer twice in 3 s, and warns when the broker is of an
  older release than the agentbus that asks.
- **`agentbus update` restarts it** when its service runs, after the binaries and before the projects' services, and so does its
  rollback. Clients wait for the next broker, so a project at work is not held up.
- **Left to step 6**, with the first project that would need them: `After=` the broker in every other unit of ours (never `Requires=`: a
  restart of the broker must not stop the dispatcher), which would rewrite the units of projects that are on Redis; and the setting `broker.address` (§8).
- **At login:** always, as §11 question 2 proposes. The person has not answered it; nothing is installed before step 6.
- **One at a time.** It takes an exclusive `flock` on `broker.lock` beside the files before it opens any, and exits 1
  with the holder's pid when it is taken. The kernel frees the lock when the process dies, so nothing is
  ever stale. A socket file left by a killed broker is removed only under that lock.
- **Stopping** (SIGTERM): it accepts nothing more, commits and answers the batch at hand, closes the parked waits,
  checkpoints, exits 0. So an ordinary restart leaves no request without its answer.
- **A bug that panics ends the process.** It is not recovered: SQLite rolls back what was not committed, the manager
  starts it again, and a repeated failure spends the restart budget and shows as failed. A half-known state kept
  alive would be worse.

### 3.2 Where things are

`<data>` is `Paths.DataHome` (`$XDG_DATA_HOME`, else `~/.local/share`).

| Path | What | Mode |
|---|---|---|
| `<data>/agentbus/broker/` | the directory | 0700 |
| `.../broker.sock` | the socket | 0600 |
| `.../broker.lock` | the lock, holding the pid for messages | 0600 |
| `.../<project>.db`, `-wal`, `-shm` | a project | 0600 |

- `umask 077` is set first, and a test reads the modes: SQLite makes its files and its `VACUUM INTO` copies 0644
  otherwise [measured]. A directory of another owner or a wider mode is refused, with the command that fixes it.
- **Never in Git.** The directory is outside every repository, and the broker writes a `.gitignore` holding `*` in it when
  it makes it, for a home that is itself under Git. Installing or updating the binaries never touches it.
- A socket's path has at most 107 bytes on Linux and 103 on macOS. A longer one is refused with those words and the
  setting to use, `broker.address` (step 6).
- **A local disk only.** WAL needs shared memory between the connections, and a flush must be one. Network mounts
  are refused, and so are WSL's Windows drives (`/mnt/c`).

### 3.3 Who can connect

The mode of the directory keeps other accounts out. The broker also reads the peer's uid at accept (`SO_PEERCRED`,
`LOCAL_PEERCRED`) and refuses any other than its own, so a wrong mode is not enough to get in.

`Hello.Caller` is `pid:<pid>:<start>`, from the peer's pid and that process's start time, read at accept.

**The person's own records** (r11). A record that `broker.acl` keeps for the person on Redis (`aclPersonOnly`: the proof of a yes to a merge, a
promotion, a drain, an install, a retro…, the person's stream) is written here by the person's own process alone. The broker looks at the process
that the kernel names, never at what it says, before any request whose writes name such a record (`wire.Request.Writes`: an `apply`, an `ack`'s change,
a `create`), and before any restore, which may hold one.
`broker.acl` has no part in it, and `Hello` says `person_only`, so that a yes is given and believed only where this is checked. Refused
(`internal/agentcaller/peer.go`):

- a process under a holder, or under a process registered as an agent of any native project;
- one under an agent's client (`claude`, `codex`, `kimi`, `grok`, `agy`), whoever started that: an agent that agentbus did not launch is one too;
- one with `AGENT_BUS_AGENT`, `AGENTBUS_TERM_ID` or `CLAUDECODE` set, or under one that has it: clearing it for one command changes nothing;
- one that a project's service runs, such as a mission's tests. The updater passes: it keeps the person's yes from expiring;
- one in the cgroup of an agent or of a service, which is where a process that its agent left behind (`setsid`, `nohup`) still is under systemd;
- a program other than `busmon`, `agentbus` and the script that moves a project: an `sshd` or a `socat` speaks for somebody the broker cannot see. So no yes comes through a
  tunnel (§8);
- one that hides its environment or its executable, whatever the reason: its variables are what tells that an agent started it and let go of it (`tmux new -d busmon`).
  Linux hides them for a process that has a capability the broker has not, and a desktop session gives one (`CAP_WAKE_ALARM`, pam_systemd) to all that it
  starts. So busmon, agentbus and the script give that one up at their start (`internal/openproc`), and can be read;
- one whose ancestors cannot all be told, or looked at. What is not known is never the person. Three things are known:
  - an ancestor of another account, by the uid in its status, such as init, is no agent;
  - one that hides because the person's desktop session started it is judged on its command line, and refused without one. The kernel vouches for the session: the process has
    that one capability more than the broker and no other, which no account gives to itself, and it is in the account's own slice;
  - `sshd`'s and `screen`'s own always hide, and are judged by their name.

  What such an ancestor hides, its variables, the process that asks has inherited and shows.

A restore is how a damaged project is repaired, so that project alone does not stand in its own restore's way: when its file is damaged, which agents it had is not known, and who asks
is judged on all the rest and on the agents of every other project. A file that another build wrote, or that could not be read this time, is not damaged: it refuses every restore, its own too, until it opens or the person moves it away. With two damaged projects each
refuses the other's restore: the person stops the broker and moves the files of all but one away.

**What this does not protect.** An agent runs under the person's account. One that sets out to deceive can write the project's file itself, ask
`systemd-run` for a process that nothing ties to it, clear its variables in a process that it let go of, or wait without a systemd for its parents to end. With `broker.acl` it can read the
passwords' files, so this is no less than Redis gave. Only an account per agent would stop it, and the person found that too heavy.

**The person's own tmux is not covered, and takes no deceit.** An agent that opens busmon in a tmux server that the person started (`tmux new-window busmon`) gets a process whose parent is that
server and whose variables are the server's: no client above it, no `CLAUDECODE`, no agent's cgroup. Nothing tells it from a busmon that the person opened there, so its yes passes.
The same holds for any server of the person's that starts programs when asked, such as `screen`.

The other rules of `broker.acl`, such as a reviewer's own rights, have no equivalent here (§11, question 3).

## 4. The wire

One JSON object a line, both ways, over the socket. One request at a time on a connection; the client keeps a small
pool, and a wait has its connection to itself.

```
> {"op":"hello","hello":{"protocol":1,"project":"demo","build":"v0.98.0"}}
< {"hello":{"protocol":1,"project":"demo","time":"2026-12-24T09:00:00Z","caller":"pid:4242:81234"},"build":"v0.98.0"}
> {"op":"apply","apply":{"guards":[{"kind":"value","key":"dispatch","value":"tok"}],"writes":[{"kind":"append","key":"cmd","append":{"keep":"activity"},"entry":[{"name":"to","value":[{"text":"coder"}]}]}]}}
< {"applied":{"results":["1798066800004-0"]}}
< {"error":{"kind":"conflict"}}
```

- **The operations are step 1's eight**, their Go types written as JSON, zero members left out (the refused guard's number
  above is 0). `hello` comes first and binds the
  connection to one project. There is no operation for a rule: rules stay in the client.
- **A project's file travels in parts**, 1 MiB at most each: `save` is answered with several lines, each a `part`, then one with `saved`
  and the count of bytes. `part` requests, then one `restore`, send a file the other way.
- **A `hello` that names no project** binds the connection to none, for `projects`, `create`, `delete`, `restore`, `inspect` and `watch` (§8).
- **Errors** are the package's own, by name: `conflict` (with its guard), `wrongtype`, `denied`, `invalid`, `notnumber`,
  `notpending`, `noproject`, `unknown` (the disk failed during the commit, §5.4), `failed`. `ErrContended` is the client's.
- **A project that does not exist is `noproject`**: a mistyped name never makes a file. Making one is step 5's.
- **Text is UTF-8.** JSON would silently replace any other byte, so the client refuses such a text as `ErrInvalid`
  before sending it. Redis takes any byte: the copy script (§9) names any record that has one instead of changing it.
- **Limits:** 16 MiB a request, 256 connections, 256 requests in a batch. Past the first two, the answer is an error that names the
  limit. An answer has no limit: a whole journal may be asked for. A client that says no `hello`, or does not read its answer,
  within 10 s is disconnected; it never holds the writer, which only hands answers over.
- **A line without its end is no request**, even if it reads as one: it was cut short. One with anything after its request is
  refused whole.

**Versions.** `protocol` changes only when an old client could misread an answer. A new kind of guard, read or write, or a new
member, is additive: a broker that does not know it refuses the request as `invalid`, whole, and never skips it: a guard ignored
would be a write unguarded. `hello` gives the broker's build, so that `status` and health (step 4) can say that it is older than
this agentbus and is to be restarted. It lists no kinds: the refusal says as much, with nothing to keep up to date.

**A connection lost.** The client connects again for up to 5 s, enough for a restart. A request that stops the broker each time is
given up after its fourth loss, however long each took. The time spent connecting is taken from a wait. A caller whose time is over is let go even while
its request is being sent, and a request not sent whole was not done. Then:

| Lost during | The client |
|---|---|
| `Get`, `List`, `Read`, `Export` | sends it again |
| `Take` | sends it again: an entry handed out and not received is still pending, and comes back with `Attempt` 2 |
| `Apply`, `Ack`, once the line was sent | **does not send it again**, and returns a new error, `ErrUnknown`: it may have been done |

go-redis resends in that last case today, so an unguarded message can go twice. A graceful stop answers first (§3.1), so
`ErrUnknown` is left to a kill, a crash, or a disk that fails. A broker that stops answers each request it has read, then sends
`{"closing":true}` and closes: no request after those answers was read, so none was done, and the client asks the next broker, a change
included. Closing the reading side of the socket would do without that line on Linux, but macOS throws away what was sent and
not read. `broker.Retry` does not retry it: the caller's command says
what is not known, and to look before trying again.

## 5. The engine

### 5.1 One writer for each project

Each open project has one goroutine that owns the only writing connection, and two connections that read. A
project is opened at its first `hello` and closed after ten minutes with no connection.
A file is open once in the process, whatever name leads to it, and `broker.lock` (§3.1) keeps other processes out: a second
writer would give a `Rev` twice.

`Get`, `List`, `Export` and a `Read` that does not wait run on a reading connection, each in one read transaction. A
transaction is visible there only once it is committed, hence flushed: **nobody ever reads something a power cut
could take back.** The snapshot's time is read just after the transaction starts, so it is never before what it dates,
which is what step 1 already allows the observer.

### 5.2 The tables

```sql
PRAGMA application_id = 0x41425553;  -- "ABUS"
PRAGMA user_version = 3;

CREATE TABLE meta   (name TEXT PRIMARY KEY, value) WITHOUT ROWID;  -- project, the last rev
CREATE TABLE record (id INTEGER PRIMARY KEY, key TEXT UNIQUE NOT NULL, type TEXT NOT NULL,
                     rev INTEGER NOT NULL, expires INTEGER,         -- ms, NULL = never
                     value TEXT,                                    -- a value's
                     last_ms INTEGER, last_n INTEGER, length INTEGER, -- a journal's
                     added INTEGER,                                 -- and the entries it ever had
                     gone_ms INTEGER, gone_n INTEGER);              -- the highest id removed by name
CREATE TABLE field  (record INTEGER, name TEXT, value TEXT NOT NULL, PRIMARY KEY (record, name)) WITHOUT ROWID;
CREATE TABLE entry  (record INTEGER, ms INTEGER, n INTEGER, fields TEXT NOT NULL, -- a JSON object
                     UNIQUE (record, ms, n));
CREATE TABLE reader (record INTEGER, name TEXT, ms INTEGER, n INTEGER, PRIMARY KEY (record, name)) WITHOUT ROWID;
CREATE TABLE pending(record INTEGER, reader TEXT, ms INTEGER, n INTEGER, consumer TEXT, attempt INTEGER,
                     since INTEGER, PRIMARY KEY (record, reader, ms, n)) WITHOUT ROWID;
CREATE INDEX record_expires ON record(expires) WHERE expires IS NOT NULL;
```

- A set's members are rows of `field` with an empty value, or with the time they were put there in a dated set
  (step 1, family 6); a list's items are rows of `entry`, `ms` their place and `fields` their text as it is (family 5).
- An entry's addressee gets its own column and index with `TakeRequest.Target` (§6), not before.
- **`Rev` is a number that only grows**, one counter for the project, given to a record at each change, after the name of the file's life: one drawn at the
  creation and at each restore, so that a number the counter gives again is not taken for the one of before. `Unchanged`
  compares one integer, where Redis hashes the whole map. It is stricter: a value changed and put back is a change, and a record
  dropped and made again never has its old `Rev`. The caller retries once more than on Redis; it never
  passes wrongly.
- **Expiry.** A record past its time is absent for every read and guard, by comparison with the broker's time. Its
  row is deleted by the next write that comes a minute or more after the last sweep. An idle broker has no timer.
- **Time** is the machine's clock, as in Redis. An entry's id is `<ms>-<n>` with `ms` never below the journal's last
  one, so ids grow even when the clock steps back.
- **The audit chain** (`Chain`, step 1 §7.2) is computed by the engine at the write. A link that cannot be written is
  left out and the rest stands: it is under a savepoint of its own.
- **Connection settings:** WAL, `synchronous=FULL`, `secure_delete=ON`, `foreign_keys=OFF`, `trusted_schema=OFF`. **On macOS also
  `fullfsync` and `checkpoint_fullfsync`**: an ordinary `fsync` there does not empty the drive's cache, and `FULL`
  would promise what it does not do. Its cost on a Mac is not measured.
- **SQLite 3.54.0 or later**, checked by a test on `sqlite_version()`: earlier ones have fixes of 2026 missing.

### 5.3 A batch, and one flush for a message

The writer takes the request that comes first, then whatever else is already waiting, 256 at most, and never waits
for more. All of it is one transaction:

1. each request, under its own savepoint: its guards, then its writes. A conflict or an error undoes that request
   alone;
2. the waits parked on a journal that this batch added to, each with its lease checked **again now**: the entry
   is handed out and marked pending in the same transaction;
3. commit, which is the one flush;
4. only then, the answers: to the sender, and to the agent that was waiting.

So a send and its hand-out cost one flush, and eight agents writing together share theirs. The ack is a second flush, which nobody
waits for on the way of the message. A savepoint costs about 6 to 21 µs a request [measured].

A wait whose client has left is dropped before step 2. If it leaves after the commit, the entry is pending and
comes back at its next `Take`. Delivery is **at least once**, as today.

**Nothing polls.** A parked wait costs a map entry and one timer for the nearest deadline. go-redis's reads are
issued again every second today; here a wait lasts as long as the caller asks.

### 5.4 When the disk fails

- **Full:** the batch is undone, each request is answered `failed` with "no space left", reads still work, and the health
  check says so. The writer alone is opened again: a reading connection may find no room to come back.
- **A failed commit or flush:** what reached the disk is not known. The batch is answered `ErrUnknown`, the project
  is closed and opened again, **its reading connections too**, which makes SQLite recover from its log; the callers are answered only
  then, so that their next read tells the truth. Never a second try of the same flush: the
  kernel may already have dropped the pages.
- **A file that does not open:** that project answers `failed` with the file's path and
  `agentbus restore`; the other projects are served. `quick_check` reads the whole file, so it runs in the hourly health
  check and at a restore, not at each opening. The broker never deletes, repairs or recreates a file.

### 5.5 A project must exist

A `hello` for a project with no file is refused as absent. Only `create`, `up` and `start` make one, with its id, which is
the claim of [project administration](2026-12-22-project-admin-design.md). A late client can then never bring a deleted project back, which
Redis allows and several scripts guard against one by one.

### 5.6 Size on the disk

A project's file, filled through step 2's engine with text from this repository's documents. The number and the length
of the messages are **assumed**, not read on a real project; the sizes are [measured].

| Project | Holds | File | Its backup, compressed |
|---|---|---|---|
| small | 300 messages, 500 audit lines, 50 tasks | 2 to 7 MB | 2 MB |
| busy | every activity journal full (2 kB a message), 10,000 events, 2,000 verdicts, 18,000 audit lines, 2,000 tasks | 45 MB | 9 MB |
| heavy | the same with 16 kB a message, 10,000 verdicts, 90,000 audit lines, 5,000 tasks | 170 MB | 34 MB |

With `broker.acl` on, today's inboxes would add up to 1,000 entries for each reviewer; it has no equivalent here (§3.3).

**What bounds it:**

- **The journals**: about 1,000 entries for activity, 10,000 for events and for verdicts (`bus.verdict_max`), 90 days for
  the audit (`audit.retention`). Turned over ten times, the busy file does not grow past the table's size: SQLite uses freed pages again.
- **The tasks** stay until `agentbus board drop`, as today. They are what grows slowly without a bound.
- **The log** (`-wal`) is about 4 MB while a project is open and gone once it is closed. SQLite never shortens it by
  itself: after one change of 40 MB it stayed at 41 MB [measured]. `journal_size_limit` cuts it to 8 MiB.
- **Space given back**: a file does not shrink when records go. At opening, before it is served, a project with more than
  half its pages free, and more than 16 MiB of them, is compacted by `VACUUM INTO` a file that then takes its name. With less room on the disk than twice what it holds, or when the copy fails, it is skipped.
- **Copies**: `backup.keep` archives, 7 by default, in `backup.dir`. At most one `<project>.db.replaced` and one copy from a change
  of format, each replaced by the next one and removed at the first opening more than 14 days later.

**The person sees it.** `agentbus broker status` gives the size of each project, the replaced file included. Once an hour the health check `native-files` reads each file
whole: it fails for a damaged one, and past 256 MiB for one it warns and names its largest records. Nothing is refused or dropped for size: a limit that stops a team would be worse
than a large file.

## 6. Messages that are never lost, nor read by everyone

Two changes of behaviour. Both come after a project works on the native broker with today's behaviour, each in its own
pull request.

- **An entry still to be read is not trimmed.** `KeepActivity` keeps its window of about 1,000 entries, and also every
  entry that is pending with a reader, or addressed to one that has not reached it. This closes "body lost" at its source; the
  history archive goes on answering for older ones. `DropReader`, sent when an agent is forgotten, releases what it held. Past
  5,000 entries kept that way, or 64 MiB, the health check names the reader. Nothing is dropped to make room.
- **`TakeRequest.Target`.** Every agent reads the whole `cmd` journal today and acks what is not its own. With a target,
  the engine gives the entries addressed to it, and only those become pending. A message then wakes one agent
  instead of eight, and writes one pending row. It needs the addressing rule of `bus/delivery.go` as data in the
  request, and an adapter for Redis that filters as today.

## 7. Backup, restore, history

- **The history files stay exactly as they are**: JSONL, written by the archiver from `Read`.
- **`save`** (`SaveTo` in the client) is `VACUUM INTO` a private file, on a reading connection: one instant, no pause for the writer. A copy
  of 117 MiB took 0.33 s, with writes beside it at 0.1 ms p50 and 33 ms at worst [measured, cloud machine]. The broker streams it to
  the client and deletes it. `Export` stays the list of the records, with no bytes: Redis's own copy has them record by record.
- **`agentbus backup`** puts the copy in the archive as `native/<project>.db`, in place of the `DUMP` lines, with its SHA-256 as for any
  member. One archive holds projects of both brokers, and `coverage.json` names the native ones. Its format is then 2, so an older agentbus
  refuses it rather than restore those as empty; without a native project it stays 1. **One nobody can copy** (damaged, or no broker answers) is
  left out of the coverage and named in it as `unread`: the others have their archive, and the run fails. The schedule tries it again a day later,
  so it first gives a broker that restarts two minutes to answer. Both commands still connect to Redis first, until step 8.
- **`agentbus restore`** first removes from the archive's copy, in a private file, what a restore never brings
  back: the records with an expiry and the runtime kinds of `bus/keykinds.go`, unless `--with-runtime`. Which these are is a rule, so the client's. Then
  it hands the file to the broker, the only one to touch a project's own. The broker checks the
  `application_id`, the schema version, the project's name and `quick_check`, and opens it once where it was received, so that nothing is left to
  find out later (each opening refuses a file whose counter is missing or behind its records' `rev`); closes the project; keeps the present file as `<project>.db.replaced`, its log with it; renames. A broker killed in between gives the former file
  back at its next start.
- **Those who use the project meanwhile** go on: a request that found the file closed was not done, and is run on the new one. After a deletion it is `noproject`.
- **A lost answer** to the restore is told by the project itself: each restore writes its own name in the record `restored`, beside where the
  journals ended.
- **A damaged file** is what a restore is for: with `--force`, one the broker calls damaged is read as an empty project. Its services and its
  terminals must still be stopped, and this machine's mark must be of the life the backup holds.
- **A project changes broker by the script alone (§9)**: an archive made on Redis is refused for a project that is native here, and a native
  one for a project with keys on this host's Redis.

**The schema's own changes** go through `user_version`, forward only, in one transaction at the opening. The file is copied
beside itself first. A broker that meets a newer version than its own refuses the project and says which
build it needs, so a rollback of agentbus restores that copy. This is not the migration option the person refused: that one is Redis to SQLite.

## 8. What leaves with Redis

It leaves only when no supported project needs it (§10, step 8).

- **Docker's callers:** `setup/redis.go`, `setup/preflight.go`, `setup/status.go`, `setup/uninstall.go`, `setup/rotate.go`,
  `internal/dispatchsvc/healthchecks.go` and `diskcheck.go`, `cmd/busmon/redis_page.go` and `services_cards.go`, `scripts/bootstrap`,
  `scripts/busmon-demo.sh`, `internal/brokerrt`, `docker-compose.yml`.
- **Settings:** `broker.runtime`, `broker.image`, `broker.acl`, `broker.reviewers`, and `REDIS_URL`, `REDIS_HOST`, `REDIS_PORT`,
  `REDIS_PASSWORD`. One replaces them all: `broker.address`, empty by default, for a socket that is elsewhere.
- **Administration:** the password and its rotation, the ACL files and their sync, and the rest of what step 1 §8 sets apart.
- **Across projects:** `Projects`, `ProjectNames` and `DeleteProject` cannot be methods of an interface bound to one project. A
  small `Admin` client on the same socket does them, `hello` naming no project: `projects` (with their sizes), `create` (with the first records,
  the project's id among them, in the file from its first instant), `delete`, `restore`, `inspect` (damage, size, largest records), `watch` (§8.1). No `stop`: the service manager does it.
  Deletion closes the project and removes its files, the replaced one too; on demand, only if it has no record left. The other questions before it stay in the client.
- **busmon's Redis page** becomes the broker's: its uptime, build, projects, file sizes, batches, slowest flush, oldest unread
  message, connections.

**Another machine, until TLS:** OpenSSH forwards a socket. `remote-bus.sh` becomes

```
ssh -NL <local>/remote.sock:<data>/agentbus/broker/broker.sock user@host
AGENT_BUS_BROKER=unix:<local>/remote.sock busmon
```

The broker then sees `sshd` as the caller, under the person's uid: it can do everything but give the person's yes (§3.3). No port is opened on either side.

**Each client's sandbox** [tried on Linux in step 3, with a listening unix socket and a TCP port side by side]:

| Client | Setting | Unix socket | TCP on 127.0.0.1, as Redis today |
|---|---|---|---|
| Codex 0.180 | `read-only` (the reviewer's in `roles.toml`), or `workspace-write` alone | refused (`EPERM`) | refused |
| | `workspace-write` with `network_access` | opens | opens |
| Claude Code, its sandbox runtime 0.0.84 | on, as `sandbox = true` writes it | refused (`EPERM`) | refused |
| | on, with `allowAllUnixSockets` | opens | refused |
| Claude Code | off, the default in `roles.toml` | not limited | not limited |

- **Nobody loses the broker by the change of transport**: what refuses the socket refuses the port already, and asks for the same
  approval ([codex-sandbox-network](2026-11-30-codex-sandbox-network-design.md)). The client says `denied`, with the socket's path and the
  word sandbox, for `bus-refused` to read.
- A sandboxed Claude Code gains a way in it does not have today. `allowAllUnixSockets` opens every socket on Linux, Docker's
  included, and that is for the person to accept: not proposed here.
- In both sandboxes the process has a pid namespace of its own. The broker still sees its real pid; the client sees the broker's as 0,
  and its uid as it is, which is all it checks.
- **On the person's laptop** (2026-12-25, Linux, the clients as they are set there): Codex refuses both; Claude Code, agy and Grok open both,
  and so does agy started by hand with its sandbox on (whether it asked for an approval was not noted). Everywhere, both or neither.
- **Not tried:** Kimi, and all of them on macOS. They are tried before step 6, which is the first that would silence an agent.

### 8.1 Every project at a glance

busmon's Projects page (`M`) is read once, on opening or on `R`; the header's `other:` count every two minutes, and only for projects whose
dispatcher runs. With the broker both are live:

- **`Admin` has `watch`**: it answers with the names of the projects that changed after the count that the caller gives, its last answer's, and waits when there
  are none. The broker knows it at each commit, at no cost to the disk. The first change is told at once, then at most one answer a second. A count from before the
  broker started is answered with every project.
- **busmon reads again only the project named**, and counts with the code it has (`workCountsOf`, `Projects()`). The broker holds no copy of those
  rules, so a project shows the same figures here and once opened. It leaves 3 seconds between two reads, as a busy project changes all the
  time, and reads every project again after 90 seconds: time alone makes an agent quiet.
- **The page shows for each project**: what waits for the person, agents at work and blocked, merges waiting, the services. The keys stay:
  Enter opens, `O` goes to the one with the most waiting, `B` goes back.
- **Changing project** is a `hello` for another name on the same socket. busmon opens no file. A native project is opened, suspended
  and deleted from the page as any other (step 6).
- **A project that has a file is native**, whatever Redis still holds of it. A broker that does not answer is said on the page, and its
  projects leave it and the counter rather than show old figures.
- **During the trial**, projects still on Redis are read as today, on the same page.

**No index file.** A second copy of each project's state could be behind or wrong, would cost a flush for each change, and would need a
way to be rebuilt. A search across every project's history may want one later (§12).

## 9. Moving a project

**No migration code in agentbus**, as decided. A one-shot script, in a directory of its own with its own Go module, published with the
release for everyone who runs agentbus on Redis. It is the only thing that knows both.

- It reads a live Redis, or an old backup archive that `agentbus restore` put on a disposable one.
- It takes every record, the runtime ones and `project-copy` too: it is the same project on the same machine, with the same mark there. Entry ids,
  journals' last ids, expiries and dates are kept, so it writes the rows itself: the broker's operations would give new ones.
- **Without `--move` it rehearses**, [`scripts/redis-to-sqlite`](../../../scripts/redis-to-sqlite/README.md): the copy and the comparison, on a temporary
  file it deletes. It can run on a project at work.
- **With `--move`** the project must be stopped: no lease, service, terminal or agent alive, the same check as a restore's
  (`internal/projectlive`), under the lock of `agentbus up`. It is the person's act. It refuses while `broker.acl` is on, unless that loss is
  accepted, and when the `agentbus` of `PATH` does not look at the file: an older one would go on with Redis's copy.
- The order: copy and compare in a private folder; look again that nothing runs and that Redis did not change; give the file to the native broker,
  which takes it as a restore of a project that is not there, never over one (the running broker, else one that lives as long as the script); then
  read both sides again. If Redis changed meanwhile, the file is read once more, then the project is deleted there and stays on Redis. If the file changed, or
  cannot be read, someone may use it: nothing is deleted, and both are named.
- It leaves Redis untouched. There is no reverse copy: going back means moving the file away, and losing what was done since.
- A busmon left open on the project goes on reading Redis: nothing can tell it, so the script and its page ask to close it first.

**During the trial, the file decides.** A project that has a `<project>.db` is native; any other is on Redis. No setting, so nothing
to forget, and the rule leaves with Redis. `bus.Open` looks at each opening:

- A file that cannot be looked at, or that is no regular file, is an error, never "on Redis": Redis still has the project as it was
  when it moved, and nobody must read or write there.
- A native project needs no Redis, and waits for none: on a machine that has one, Redis is first asked when a project of Redis is
  opened, and that fails with Redis's error. On any other machine connecting fails, as before.
- `--host` and `--url` name a Redis. A native project is refused with them, as the person asks for a broker it is not on.
- Without a usable `HOME` the folder is looked for in the home of the user's account, or where `XDG_DATA_HOME` says. With none of
  these no project opens, as nobody can tell where it is.
- The services get `XDG_DATA_HOME` from their environment file, as every other folder, so they find the same file as the shell does.

**A new project is made on the native broker** (step 7), by the acts of the person that create one: `agentbus up`, `start` and `create`.

- New is a name that no broker has: no file, and on Redis no id, no copy and no key but what a dispatcher leaves of a project that was deleted.
  Redis is asked, so it must answer, and `up` starts it as today: a name that nobody could look for there might be a project of its own.
- `up` and `start` start the native broker's service first, after every refusal. `create` starts nothing, as before: it says to run `agentbus broker start`.
- The file is made with the project's id in it. Two creations at once give one project, and one that stopped half way is finished by the next.
- **It is made on Redis** when `broker.new_projects` is `redis` (`native` by default); when `broker.acl` is on, as the native broker does not have its rules; and when
  the Redis in use is not on a unix socket or a loopback address, since other machines share its projects. A tunnel looks like a loopback address: the
  setting is for it. It says only where a project is made, never where one is, and it leaves with Redis.
- A first write under a name that nobody created (`agentbus -p x status …`) still goes to Redis, and the project is then there. `agentbus init` no longer
  gives an id to a name that it goes on to refuse, which would have kept it on Redis.

Until Redis goes, its copy of a moved project stays there. Lists show a project once, as the native one, and deleting it deletes both:
the old copy would otherwise come back as the project. What Redis has goes first, once the project is seen to be quiet, so without
Redis nothing is deleted, nor while something still runs on that old copy; then the records, in the change that a lease or a running service refuses; the file last, by a `delete` that the
broker refuses for a project with a record: a late write is never lost. A deletion that stops before the file is done again.

What is of the host needs both brokers while there are two. Without a Redis that answers, there is no list of projects, no deletion, and nobody can
tell an agent from the person, so what is the person's alone is refused. A backup or a restore of native projects alone needs no Redis.
The native broker has no ACL: a typed yes that needs `broker.acl` on Redis needs there a broker that checks the process (§3.3). One that an older build started
does not, and the refusal says to restart it.

**A machine without Redis** (step 8, first part) says so: `broker.redis = "off"` (`on` by default). Then Redis and Docker can be stopped for good,
by the person, in a release that still has both brokers.

- A name with no file on the native broker is no project. It reads as an empty one, a write to it is refused, and only `up`, `start` and `create` make it.
- Lists, deletions, backups and the check that a command is the person's ask the native broker alone. Redis is never dialed, its password is not
  read, and docker is not called by an install or an update, `up`, the health checks or busmon. `setup.sh uninstall` and `acl on` still call it.
- `broker.acl`, `broker.new_projects`, `REDIS_URL` and `REDIS_HOST` are about Redis, and say nothing there. `--host` and `--url` still name a Redis.
- Projects that are still on Redis are in no list. busmon refuses to turn Redis off while it has some, or when a Redis is there and does not say. When nothing listens
  it lets it, and says that nobody looked; the file, edited by hand, is not checked.
- A project made then under the name of one left on Redis hides that one once Redis is on again. A move keeps the project's id, so two ids that differ tell them apart:
  `busmon --list` warns, and no deletion takes what Redis has with the new one: it is refused.
- What Redis keeps of a project that moved stays in its data volume. Turned on again after that project was deleted, Redis would show it as it was before the
  move: remove the container with its volume once it is no longer needed.
- An archive made from Redis needs a Redis to be restored.

**A trial of 14 days** (the person chose on 2026-12-31 to move all their projects instead) on a project that does not matter, chosen by the person, with these stated before it starts:

| Kept if | Stopped if |
|---|---|
| no confirmed message lost, no project refused by `quick_check` | either happens once |
| send to hand-out at most 25 ms p50 on the laptop, in use | the person finds it slow |
| idle CPU under 0.1 %, memory under 30 MB | |
| a backup restored and compared, a kill, a restart under load and an update, each done once | one of them needs a repair by hand |

## 10. Order of work

Each is a pull request to `dev`. Up to step 5 nothing uses the native broker, and no installed behaviour changes.

| | What | Needs |
|---|---|---|
| 1 | `broker/brokertest`: one conformance suite of the eight operations, run on `redisbroker` | nothing |
| 2 | `broker/sqlitebroker`: the engine, in process, through that suite; the driver enters `go.mod` | 1 |
| 3 | the socket, the client, `agentbus broker run`; kills, a full disk, slow clients; each client's sandbox | 2 |
| 4 | the host unit, `up`, `status`, health, `agentbus update` | 3 |
| 5 | in three: the whole copy, `Admin`, the space given back (§5.6); backup and restore (§7); the live view of every project (§8.1) | 3 |
| 6 | the switch of one project, then the trial | 4, 5, the script, and **every family of step 1 converted**, the callers outside `bus/` included |
| 7 | native for new projects (§9), then §6's two changes, each its own pull request | the person's yes |
| 8 | in two: a machine that has no Redis (`broker.redis`, §9); then Redis and Docker removed, §8 | the person's yes, and for the second a release that has both brokers and announced it |

Step 6 is in parts, each a pull request, and none moves a project: (a) a project is opened where its file says; (b) the lists of projects,
their deletion, and what is said of the broker (its health, its page, its proof for a typed yes) cover both brokers; (c) busmon opens,
suspends and deletes a native project; (d) the rules' tests run on both engines; (e) the script puts the file in place. Then the person
chooses the project, and the trial starts.

Step 6 is the real gate. A rule still in Lua cannot run without Redis, so no project can move while one is left: 137 scripts in `bus/`
and 103 files that import go-redis at this base; since 2026-12-29 one is left, the restore of a Redis archive. Steps 1 to 5 can go on beside that conversion, as they share no file with it
but `broker/`.

**Tests, beyond the suite:** `kill -9` under load with every confirmed write looked for; a power cut on a simulated disk, of the whole broker this
time; a hundred callers on one guard, one winner; a wait whose lease is lost while parked gets nothing; a request that fails in a batch leaves the
others; a restart under load with no `ErrUnknown`; file modes; a second broker refused; idle CPU; macOS on GitHub's runners. The rules' own tests
in `bus/` then run on both engines until Redis goes:

- **How.** With `AGENTBUS_TEST_MIRROR=1`, a broker under the rules does each operation on Redis, then on a native file made to hold
  what Redis held just before, and compares the answer, the error and every record left (`internal/bothbrokers`). No test is written twice, and
  the writer that moves a project is tried on each state the tests make. A rule is Go code over these operations: where none differs, it does the
  same on both. It is slow (from 15 minutes to most of an hour in all), so it runs for a change to an engine or to the interface, not each time.
- **Not covered:** operations that wait, and the tests where several write past the brokers at once. `broker/brokertest` has both.
- **Differences accepted:** Redis cuts a journal by blocks, the native broker once 100 are to go; Redis cannot always say how far a reader is
  behind, the native broker can; `-` and `+` given as an entry's id find nothing on Redis and are refused here; the lease of a take is checked
  for a new entry too, where Redis checks it only for one handed out again; an entry removed before it was confirmed comes with no text on both,
  and only the native broker counts that attempt.

## 11. For the person to decide

1. **Start steps 1 to 5?** Proposed: yes. They change nothing that is installed, and nothing is switched. They do add
   `modernc.org/sqlite` to the module, about 4 MB to the binary.
2. **The broker at login.** `services.start_at_login` is off by default, but the container comes back by itself after a
   reboot today. Proposed: the broker starts at login, always. Alone it does nothing and uses no CPU; without it, `busmon` and every
   command fail after a reboot until `agentbus up`.
3. **`broker.acl` goes.** The person's own records keep their rule (§3.3); the rest has nothing in its place until it moves into the broker (§12). It is off by default, and the person found it
   too heavy. Someone who turned it on loses a reviewer's own rights: the release notes and the script must say so, and the script stops until
   they accept it.
4. **Redis is removed for everyone**, not kept as a second engine. Proposed: one release where both work, then none. Two engines for
   ever would mean every rule tested twice and Docker still in the documentation.

## 12. Later, and what this leaves room for

- **TLS and paired devices**, last, and only after the sensitive rules (approvals, verdicts, deliveries) are checked by the
  broker rather than by its clients. The wire is the same; a caller then has a device's name.
- **A sender the broker has checked** for every entry, as §3.3 does for the person's own.
- **Search in the history** (FTS5, which this driver has) and **delayed messages**: a due time on an entry.
- **Native Windows:** not planned. WSL is Linux here.
