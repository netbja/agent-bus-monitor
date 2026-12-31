# A request to a role that is not running is never forgotten (undelivered-role)

- **Request:** `undelivered-role-spec`, master's directive `1798665981309-0` (the person's question
  `1798665928476-0`): start the role, or tell master, then the person, and show it in health.
- **Base:** `origin/dev` `f2dc5d5ff` (2026-12-30); every `file:line` is read there unless it says otherwise.
  R3 is read at `c8d6dba79` (2026-12-31).
- **The person's answers** (ask `1798702574373-0`, 2026-12-31): Q1, master at 10 minutes and the person at 30.
  Q2, a service left on an old build after an install is restarted automatically, within the limits of
  `1798702771773-0` (R3).
- **Amends** [auto-pop](2026-12-08-auto-pop-design.md) §6 (C) and its build step 3, plan item
  `auto-pop-3-busmon`. Nothing else of that spec changes.

## 1. What happened

`retro-apply-redesign-tests-a2` was sent to docs on 2026-12-30 at 17:55:55. docs was not running. It was
started by hand at 22:22, 4 h 26 min later.

1. **The dispatcher tried to start docs from the first second, and the broker refused every try.** Its log
   has `start` for docs at 17:55:55, then `NOPERM No permissions to access a key` 522 times until 22:22:08.
2. **Why it was refused.** The start is one fenced script. In the running build (`315363188`) that script
   names the person's hold, `{p}:pophold`, among its `KEYS`. Redis asks for the right to read and write each
   key of a script; the dispatcher's user may only read that one, which the person alone writes
   (`bus/acl.go:59`).
3. **The fix was merged but not running.** #1389 (`227255051`, 2026-12-27) checks the hold with a read-only
   guard (`bus/autopop.go:210`). The installed binary (2026-12-30 08:07, `1a9b037eb`) has it. The dispatcher
   process started on 2026-12-26 at 19:40 and still ran the build of that day.
4. **Nobody was told.** An error from the start ends the agent's turn (`dispatch/loop.go:643`) before any
   record or escalation is written. The alert meant for this, `pop-waiting`, is step 3 of the auto-pop spec
   and is not built (`git grep -n "pop-waiting"` at the base: the spec, its decision note and the plan only).
   No health check says that a service runs an older build than the one installed.

**Proof**, on a throwaway broker with the real rules of the dispatcher's user:

| Build | `BeginAutoPop` as dispatcher |
|---|---|
| running, `315363188` | NOPERM (the same call as the test broker's default user passes) |
| installed, `1a9b037eb` | starts |
| `origin/dev`, `f2dc5d5ff` | starts |
| `origin/dev` with the read-only guard removed | NOPERM; `TestACLAgentsRulesAsTheirRoles` fails |

So this refusal already has a regression test, since #1389.

**Not only docs.** In the kept log (from 2026-12-25) no automatic start ever succeeded: each was refused, or
fell at the same moment as a start by hand. architect, coder2 and security were refused too, security twice
on 2026-12-30 evening. A failed pass also waits up to 30 s and is not cut short by a new entry
(`dispatch/loop.go:200`, `:392-402`), so every other agent's wake could be late while this lasted.

**Since then** both services were restarted: `agentbus service stale` prints nothing on 2026-12-31.

## 2. The rules

### R1. A refused start is recorded, like a declined one

When `BeginAutoPop` returns an error that is neither a decline nor the loss of the lease, the dispatcher:

- writes the role's `declined` record with the reason `the start was refused: <error>`, through
  `AutoPopDecline` (it cuts the reason to `SwapReasonMax`, and the dispatcher's user may write it: checked
  by the same probe on the running build);
- waits the usual minute before the next try (`apLater`);
- lets the pass go on, so one role's refusal no longer slows the wakes of the others.

If that write fails too, the pass returns an error, which the dispatcher logs, that names the refused record and
says both errors: `the start of <role> was refused: <error>; its record was refused too: <the record's error>`.
R2 still speaks, with an unknown reason.

### R2. `pop-waiting`: the wait is judged by its result, not by its cause

A health check, every minute, in the health loop, which runs apart from the failing pass
(`dispatch/health.go:74`). It does not ask why nothing happened, so it also covers a cause nobody has seen yet.

**It warns** when an entry has waited 10 minutes for a role with no live terminal. An entry is:

- a tracked request in state `requested` on the board, at any age, whoever its target is; or
- an owed directive, reply or verdict that auto-pop would start the role for (`autoPopTrigger`), when the
  target is one of the team's pop roles. An open challenge stays with `gate-owed`.

A tracked request is judged by the board alone: once accepted, answered or dropped it no longer counts, even
when its entry is still unread.

"No live terminal" is read from the holder's list. A list that cannot be read makes the check `unknown`: no
one is told on a partial read, and the `holder` check reports the holder.

**The detail** names the role, how many entries wait, the oldest age, and why: the auto-pop record's reason
when it is not older than the entry, else `auto_pop is off`, else `not a role of this team`, else
`no reason recorded: see the dispatcher log`. It never quotes the entry's text.

**Who is told**, once each per episode (a role and its oldest waiting entry):

| Waiting since | Told | Text |
|---|---|---|
| 10 min | master, woken | `docs is not running, 1 request waits since 17:55 (<task or id>): <why>. Run: agentbus pop docs` |
| 30 min | the person, one notice that rings | the same fact, and that master was told at `<time>` |

- Nobody is told about a role that is being started: its auto-pop record is `started` and less than 2 minutes
  old, or the dispatcher has not ended the first pass since it took the lease. A dispatcher that starts and
  finds an old request starts the role first.
- Master itself not running: the person is told at 10 minutes.
- The person's own hold on the role: master only, since the person set it. A quota hold follows the table,
  with its reason: today only a long one is told, and mostly to master (`longHold`, `dispatch/resume.go:215`).
- The episode ends when the role has a live terminal or nothing waits. The check never starts a role:
  auto-pop stays the only automatic start.
- Existing means only: `FencedCmdOnce` and `FencedNotifyOnceForPerson`, with their marks in `{p}:quota`, as
  `gate-owed` does. The notice has its own mark, so it rings (`coveredNotice` drops two other marks only,
  `internal/dispatchsvc/notifyfacts.go:37`).

**In busmon:** the Needs you row `pop:<role>` of the auto-pop spec §6, unchanged. The `h` key and the list
of pops not running stay in that step's busmon part, and may come later.

### R3. A service left on an old build is restarted when its project is quiet

After an install, by whatever path, each project's dispatch and missions service moves to the new build with
nobody asked. The person's limits (`1798702771773-0`): only dispatch and missions, never a holder; the restart
and health wait that `agentbus update` has, no second mechanism; a project in work is postponed until it is
quiet; health warns while the builds differ and wakes master after an hour; every install path is covered.

**Who does it: the updater's loop.** The host already has one, `agentbus service run updater`
(`cmd/agentbus/updaterrun.go`), which runs the installed agentbus as a child every 5 minutes (`LoopEvery`,
`update/loop.go`). It gets one more step, beside `update --drains` and run the same way: at every tick,
whatever `updates.auto` and `updates.window` say, the child **`agentbus update --services`**. It looks at what is
installed and what runs, not at who installed it, and no installer has to call it. Every install path replaces
one file, `<bindir>/agentbus`, which is the one the units run (`unitExe`, `cmd/agentbus/up.go`):

| Path | Where it writes that file |
|---|---|
| `setup.sh`, install and update | `BuildAndInstall`, `setup/build.go:122` |
| `agentbus update`, typed or automatic | `apply`, `update/run.go:618` |
| `agentbus update --rollback` | `Rollback`, `update/run.go:773` |
| `go build -o` or `go install` into that directory, a copy | the command itself |

The first three are every caller of `InstallFile` (`git grep 'InstallFile('` at `83e27d491`, tests left out). A
build written anywhere else is not installed: no service runs it. The acceptance tests replace that file and do
nothing more, which is the least that any of these paths does.

On a developer build the loop ends today (`runUpdater`); it stays instead, for this step only, and runs no update pass.

**What `update --services` does:**

1. It takes the update lock (`update.Lock`). Held: it exits 0 and the next tick tries again. An interrupted
   update that waits for its rollback (`Interrupted`) also stops it.
2. It lists this host's active dispatch and missions services with their builds (`Deps.Running`: a holder is
   never in that list) and keeps those whose build is not its own. Its own build is the installed one.
3. For each project it asks, right before the first restart, `InWork(Judge(project))`, as the automatic update
   does: an agent `working`, an agent's status changed less than 10 minutes ago, or a mission `checking` or
   `integrating`. A project that cannot be read is in work. **Postponed**: nothing is touched, the reason is
   kept, and the next tick asks again. One project in work does not hold another.
4. It restarts each one with `restartGreen`, unchanged: `service restart`, then up to 60 s for the unit to be
   active and to record the installed build from its own process.
5. **Failed** (not green in time): the reason is kept, and this service is not tried again for this build. No
   rollback: an install by another path has no snapshot to go back to.

**`InWork` learns one thing**, for the automatic update too: a role whose auto-pop record is `started` and less
than 2 minutes old is in work, `the dispatcher is starting <role>`. Until its proof (60 reads, 1 s apart) no
agent shows it, and a dispatcher stopped then would count a good start as a failed one.

**The broker's rules come first.** With `broker.acl` on, a new build on old rules is the refusal of §1 again. So
a project is also postponed (`the broker's rules are not this build's: agentbus acl check`) unless the SHA-256
of this build's `acl want --json` is the one in `<state>/agentbus/acl-synced`. That file is written by whoever saw
that the broker has those rules, with the admin's right: `acl sync`, `acl check` when it finds no difference,
`agentbus update` and `setup.sh`'s broker step. On the native broker the condition is that the broker answers
with the installed build; this step never restarts it.

**What is kept**, in `<updates>/auto.json` (`AutoState`, a new field `services`): per project and kind, the
installed build, `postponed` or `failed`, the reason, and since when. A service that runs the installed build
has no entry.

**A new health check, `service-build`,** every minute, in each project's dispatcher. It asks the installed
agentbus (`service stale`, the list `RestartStale` uses) and reads `auto.json`:

- it **warns** while one of the project's two services runs another build than the installed one, or while its
  restart for that build is `failed`: the two builds, the reason (`postponed: agent coder is working`), and
  `agentbus --project <p> service restart <kind>`. With no entry in `auto.json` the reason is `the updater has not
  tried yet`;
- once that has lasted one hour since the install (the file's modification time) it wakes master, once per
  service and installed build, with the same text;
- it never notifies the person, and is not part of `services`, whose warning may make sentinel restart a service.

**Who can cause a restart.** No message and no broker key is read as an order:

| Input | Who can write it | What it gives them |
|---|---|---|
| `agentbus update --services` | refused to an agent, as every form of `update` that acts (`updateRefusal`) | nothing |
| The installed file | the machine's user: the person, and any agent of theirs not in a sandbox | one restart per build; the same user can run `service restart` already |
| Agents' states, missions, the auto-pop record | the project's agents and services | a restart postponed, or not postponed: at worst what `service restart` by hand does |
| `acl-synced`, `auto.json` | the machine's user | a restart held back, or one before the rules are ready: health says so |

**This changes two rules that stand today:**

- "An install never restarts a service unattended" (`setup/services.go`, `RestartStale`). Its question stays, for
  a restart now; its text adds that the others restart by themselves when their project is quiet.
- `agentbus update` typed by the person leaves the other projects' services on the old build (the person's rule
  of 2026-11-20, "never touch another project's units"). The command still leaves them, and says that they
  restart by themselves.

## 3. What this does not cover

- **The dispatcher itself is down or stuck:** it sends these notices. The service manager restarts it, and
  busmon shows it down.
- **A role that is running and does not accept:** the wake's own escalation, and `idle-implementer`.
- **An untracked entry older than 24 h** (`bus.DefaultHorizon`): only a tracked request is followed for ever.
- **The updater that runs when R3 is installed** has the old loop: one last restart of `agentbus-updater` by hand,
  once per host.
- **A host with no service manager** (`services.manager = none`) has no updater: `service-build` still warns and
  wakes master after an hour, and the restart is by hand.
- **A project that is never quiet:** master is told after an hour, and chooses the moment.
- **Work of the dispatcher that `InWork` does not see** (a backup, a merge-queue pass, an operation of the person's
  on this host): a restart cuts it as `agentbus update`'s does today.
- **A new build that starts and then fails:** the service manager's own tries, as after a restart by hand.

## 4. Build

Two small PRs into `dev`, on separate files, in any order:

1. **R1 and R2.** Take R2 out of `auto-pop-3-busmon`, which waits on `ux-r7`; that item keeps the busmon part.
2. **R3.** It also changes the texts of `RestartStale` and of `agentbus update` on the services left, and the
   operator note `update-other-projects`. Its unit tests cover the loop's tick (`update/loop.go`, as for the
   drains) and the native broker's condition, which the acceptance tests do not reach.

## Acceptance tests

In `tests/acceptance/undelivered/`, steps `urR1`, `urR2` and `urR3`: the built `agentbus`, from two builds, on
a machine of its own (its HOME, its holder, agentbus's own supervisors, a fake client). The broker is a
`redis-server` of the test's own **with the real ACL users**: with one all-powerful user the fault of §1 cannot
be seen. Time is not simulated: a request is written with an older date, an install with an older file time.

**R1** (`r1_start_test.go`)

- `TestR1ARefusedStart`: the dispatcher's right on the swaps ledger is taken, as on 2026-12-30. The record says
  `declined` and why, one try a minute, another agent's directive wakes it within 8 s, and docs starts once the
  right is back.

**R2** (`r2_waiting_test.go`)

- `TestR2MasterAtTenMinutes`: master once, with the count, the task, the time, the reason and the command, never
  the entry's text; the check warns; another dispatcher does not tell it again.
- `TestR2NobodyTooEarly`: nobody before 10 minutes, not the person before 30.
- `TestR2ARoleBeingStarted`: not told until 2 minutes after the start began.
- `TestR2ThePersonAtThirty`: master and the person, once each, for five causes. One is recorded nowhere:
  the broker refuses the start and its record, and the dispatcher logs that error (R1).
- `TestR2Holds`: the person's hold tells master only; a quota's follows the table.
- `TestR2MasterNotRunning`: the person at 10 minutes.
- `TestR2AnUntrackedEntry`: a directive, a reply and a reject count for a pop role.
- `TestR2ABootRole`: for another role, only a tracked request counts.
- `TestR2TheNextEpisode`: new work after the first was taken is told again, to both.
- `TestR2AnOldReason`: a reason older than the entry is not given.
- `TestR2TellsNobody`: a start in progress, a role that runs, an accepted and a dropped request, a challenge.
- `TestR2TheHolderDoesNotAnswer`: `unknown`, and nobody is told.

**R3** (`r3_restart_test.go`)

- `TestR3TheServicesOfAQuietProjectMove`: both services, once, to a newer build and back; the holder and the
  agents' clients keep their processes.
- `TestR3TheUpdaterRunsTheStep`: at its first tick, on a developer build, and it stays.
- `TestR3AProjectInWorkIsPostponed`: an agent working, a status 9 minutes old, a role being started, an update
  that holds the lock, an agent that runs the step; then it moves.
- `TestR3AnotherProjectIsNotHeld`: two projects, one in work.
- `TestR3AChangeIsIntegrating`: the change's suite runs once and to its end; a mission that waits for its agent
  does not hold the restart.
- `TestR3TheBrokersRulesComeFirst`: other rules, or none recorded, hold it.
- `TestR3AFailedRestart`: a service that ends at once, or never says its build: the other one moves, health says
  it and wakes master after an hour, and the step restarts it once.
- `TestR3HealthSaysWhy`: `ok`, a warning before and after the updater tried, master once after an hour, never the person.

A step's tests are skipped until its PR adds its name to `dispatch/testdata/acceptance-landed`, which that PR
creates if it is the first; `AGENTBUS_ACCEPTANCE=urR1` runs them before. Not covered here, and left to the PR's
unit tests: R2's wait for the end of the dispatcher's first pass, the loop's tick after the first, the native broker, launchd and systemd, and who writes `acl-synced`.
