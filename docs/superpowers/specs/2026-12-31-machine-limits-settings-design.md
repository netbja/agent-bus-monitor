# Machine limits in busmon: see them, understand them, set them (design)

Status: for review. Built on PR #1464 (`remote-nodes S1`, merged at `edd8a7b9c`), called **S1** here: this design adds no key and no
calculation of a size. The person's text: `1798740914241-0`; its addition `1798740938209-0` replaces point 4; `1798748620115-0` says to build on S1.
Task `machine-limits-spec`.

## 1. The short version

`Shift+C` gets a group, **Machine limits**, with the five limits of `agentbus run --cap`. The person edits them there; no `agentbus`
command sets one of them, for an agent or anyone (§7 has who can write the file). Each row says what its value means on this machine. A CPU cap that cannot apply is said, on the
row and by the run itself. One PR, and a small second one the person may drop (§7).

## 2. What is true today

| The task says | Found, at `d4019c7a8`, and still so with S1 |
|---|---|
| The keys are shown in busmon, not editable | **Not shown at all.** The page shows only the Services keys of a fixed list (`servicesOnPage`, `settings_page.go:104`), and they are not in it. The five of S1 are `PersonOnly` (`config/keys.go`, `limits.command_*`), which `setLeaf` refuses even to the person (`config/write.go:163`) |
| No CPU cap without `systemd-run` | **True only outside an agent's cgroup.** In one, the run writes `cpu.max` itself (`caprun.go:112`). Probe in an agent's terminal, `--cpu 150`: `cpu.max` read `150000 100000`, and `nproc` in it said 2 |
| (not said) | **Some CPU caps that cannot apply are dropped in silence**: a nested run, a run outside the user's manager, `systemd-run` missing. A `cpu.max` that cannot be written is said already (`caprun.go:113`). Probe: a plain user scope, `PATH` without `systemd-run`, `--cap --cpu 100`: `cpu.max` read `max 100000`, exit 0, nothing on stderr |
| `agentbus config set` refuses agents | **There is no such command:** `agentbus config` only reads (`agentbus config --help`; its form `set <key> <value>` ends with the usage, exit 2). What refuses is the function behind it, `config.Set`. No caller of it in `cmd/agentbus` or `setup` takes a key from its arguments: each names its own (`notify.*`, `identity.as`, `start.team`, `broker.acl`), from `git grep -nE 'config\.(Set|Unset)' -- '*.go'` at `d4019c7a8`. Several comments and notes name the command as if it existed; `ml1` corrects the ones it touches |
| The value applies from the next command | True: `runcap.go` reads the file at each run |

`PersonEdit` keys (`config/keys.go:87`): `config.Set` and `Unset` refuse them; `SetAsPerson` writes them, which only `cmd/busmon` may call
(`TestOnlyBusmonWritesAsThePerson`). It is a discipline, not a boundary: a shell can write the file. `PersonOnly` has the same limit.

## 3. The group

A new `config.Group`, `Machine limits`, after Services. Every key of the group is on the page: no list to keep.

| Row | Key | Default |
|---|---|---|
| Commands at once | `limits.command_slots` | `auto` |
| Wait for a turn, at most | `limits.command_wait` | 10m |
| Memory for a command | `limits.command_memory` | `auto` |
| Time for a command | `limits.command_time` | 30m |
| CPU for a command | `limits.command_cpu` | 0, no limit |

- The five go from `PersonOnly` to `PersonEdit`, and from the group Services to this one. S1's own rules for their values are unchanged.
- Under the group's name, one muted line: `this machine: 12 cores, 62 GB`. The page writes this machine's `config.toml`. A
  busmon on a laptop that watches a server's broker sets the laptop's limits, not the server's; the line and F1 say so.
- `D` (reset the group) removes these lines after its `y`, as for any `PersonEdit` key (`settingsResettable`).
- The holder's and agents' caps (`limits.holder_*`, `limits.agent_*`) stay `PersonOnly` and off the page: lowering one may kill what runs.

## 4. What a row says

The help line of the selected row, and the same words beside the field while a value is typed. While one is typed both are computed from **what is typed**: never two
sentences about two values.

| Row | Example, on 12 cores and 62 GB |
|---|---|
| Commands at once, auto | `auto · 3 here: commands at once on this machine, all projects together` |
| Commands at once, 6, memory on `auto` | `6 at once on this machine, all projects together. auto gives 3. Memory on auto: 4.6 GB each` |
| Commands at once, 6, memory set | `6 at once on this machine, all projects together. auto gives 3` |
| Commands at once, off | `no limit: every command starts at once` |
| Wait, 10m | `10m: a command with no free turn waits that long, then is not run (exit 75)`; 0: `no wait: a command with no free turn is not run (exit 75)` |
| Memory, auto | `auto · 9.3 GB here, for each command: one that needs more fails. off: no limit` |
| CPU, 300 | `300 % = 3 of 12 cores, for each command. 0: no limit` |
| CPU, 0 | `no limit: a command may use all 12 cores` |
| CPU, 150 | `150 % = 1.5 of 12 cores, …` |
| CPU, 2000 | `2000 % is more than the 12 cores here: no effect` |
| Memory, 3G or 8G | `8 GB of 62 GB, for each command: one that needs more fails. off: no limit` |
| Memory, 8G, where an agent has less | `8 GB of 16 GB, but a command of an agent has 4.8 GB at most: limits.agent_memory_max` |
| Memory, 100G, both of those off | `100 GB, more than the 62 GB here, for each command: one that needs more fails. off: no limit` |
| Memory, off | `no limit of its own, but a command of an agent has 18.7 GB at most: limits.agent_memory_max` |
| Time, 30m | `30 minutes, for each command: over it, that command is stopped. 0: no limit` |

- **What decides for memory, for a set value and for `off`:** an agent's command runs inside that agent's cap, and all of them inside the
  slice's. The row compares its value with the smaller of `limits.agent_memory_max` (30 % by default) and `limits.holder_memory_max` (70 %), each
  through `config.LimitBytes` as the holder does (`holdercgroups.go:54`), `off` left out. The value above it, or `off`: the row gives that number
  and names that key. Equal or below: the plain sentence. An 8G someone set is held by the agent's cap on every machine under
  about 26.7 GB. `auto` never needs that line: S1 takes the agent's cap into it (`hostsize.Compute`).
  "Of an agent": in your own terminal those two caps do not hold. A terminal opened before a change keeps the cap it started with; F1 says so.
- **"Fails", not "is stopped":** with a cgroup the kernel kills the command. Without one (a nested run, macOS, a plain shell) the cap is `RLIMIT_AS`, which
  counts address space: an allocation is refused, and a program may handle that and go on. For the same reason a value above the RAM is not called "no
  effect": it still limits address space, and it is the most a `--mem` may ask. F1 has both sentences.
- Where agents have no cgroup, the two caps are not applied, and the row still names them: busmon cannot see how each terminal was started. F1 says so.
- A GB is 1024³ bytes, as `G` is in the file; one decimal, none when it is whole.
- Each ends with `from the next command, not those running`.
- The registry's rule alone judges a value. "No effect" is said, not refused: the same file may serve a bigger machine later.
- **Every number of this machine comes from S1's `internal/hostsize`**: `Read` for the cores (affinity and quotas) and the RAM, `Compute` with `LimitsOf` for
  `auto`. The one thing added here is the comparison above, of two of the person's own values. Under a quota, `all 12 cores` is then `all 8 cores`.
- A machine that does not tell its memory (`Size.RAM` is 0): the row leaves out `of 62 GB`, and names no cap that is a percentage. Never a guess.

### 4.1 `auto`

- The value is drawn with what it gives here. busmon calls S1's function: no formula in busmon, so the page and a run cannot disagree on the rule.
- busmon reads it from its own place. A run computes its own in its agent's cgroup, so a quota set on one alone gives another number.
  `here` is this caveat's word; F1 has the sentence.
- To set another: `Enter`, type it. To go back: type `auto`, or `d` (removes the line). Nothing writes a number by itself.
- `limits.command_cpu` stays 0 by default, with no `auto` and no suggested number: S1's design gives the reason (a fixed number of cores holds a big server back).
- Where `RLIMIT_AS` is the only cap, S1 gives it the larger of the `auto` value and 8 GiB, since it counts address space. F1 says it: `auto · 2.4 GB here` is
  what a cgroup holds, and such a run has 8 GB.
- **A number of commands at once changes what `auto` gives for the memory**: S1 shares the same memory by the person's number (`Limits.Slots`). On 12 cores and
  62 GB, 6 at once gives 4.6 GB each in place of 9.3. The row of the commands at once says it, for the number typed, while the memory is on `auto`; with a memory
  the person set, those words are left out. `off` leaves the machine's own number in that share, so it says nothing of memory.
- **"`auto` gives 3" is computed with `Limits.Slots` at 0.** `LimitsOf` reads the number in the file, and `Compute` then gives that number back: with 6 in the
  file, a page that calls it as it is says "auto gives 6", and says "auto · 6 here" once `auto` is typed.

## 5. A CPU cap that cannot apply

**The run says it.** In `caprun.Run`, a CPU cap asked for counts as applied in two cases only: its own cgroup's `cpu.max` was written without an
error, or `systemd-run` starts the command **and** the user's manager has the `cpu` controller. In any other it prints
`agentbus run: no CPU cap here: <why>` once, before the start, and goes on. A `cpu.max` it could not write keeps the line it has today, and
no second one. `systemd-run` alone proves nothing: without the controller it starts the scope, and
`CPUQuota` has nothing to write to (from the code and systemd's design; not run, this machine has the controller).

**Only a cap someone asked for is spoken of** (the key, or `--cpu`). S1 also puts a quota it finds above agentbus on the run, with no one asking: that quota
holds by itself, so a run that cannot repeat it says nothing.

**One function answers for the controller**, in `cgroot`, for the row and the run: `cpu` in `cgroup.controllers` of the user's manager
(`user@<uid>.service`, by uid: busmon's own cgroup may be elsewhere, over SSH), under a root its tests can replace. Yes, no, or cannot tell. On
"cannot tell" the run says `the CPU cap is not proved here: <why>`, and the row says nothing.

A run inside another capped run is one such case (`nested`): its own CPU cap is dropped
today, and only the outer one holds. It is the owner of the fact: it says it each time, wherever it is started.
The line is about the cap, never about the command. If `systemd-run` ends without starting it, its own error and status are passed on, as
today: from outside they cannot be told from the command's, so the run does not guess, and does not start it a second time.
It never refuses: a run must not fail on a machine for a limit that is a comfort.

**The row says it when busmon can prove it**, whatever the value, and beside the field while it is edited:

| Found, in this order | Words |
|---|---|
| not Linux | `no CPU cap on macOS: agentbus run says so and runs without one` |
| that function says no | `no CPU cap here: this machine does not give it to your account` |
| it says yes, or cannot tell | nothing |

- The row never says that the cap works. **What it cannot see** is where the next command will start: inside another capped run, in a session outside the user's
  manager (`systemd-run` installed or not), in a plain shell without `systemd-run`, under a holder without a cgroup, on another machine. For those the run's own line is the answer. A missing `systemd-run` alone is no proof: agents' terminals do not need it.
- The value is still written: the row has said what it does here.
- S1 has corrected the words of the key, of `--cpu` and of `Limits.CPU`; nothing is left to correct here.

## 6. A notice when the machine waits for CPU (point 6)

**I think it is too much, as a health notice.** Three reasons:

1. **It would ring in normal use.** On this 12-core laptop, 2026-12-31, `/proc/pressure/cpu` `some avg300` was 42 % while test suites ran, and 12 %
   minutes later with work still going. `some` means that at least one task waited, and a compile does that by design. One machine, two readings:
   no threshold can be drawn from them.
2. **It would often point at the wrong setting.** At that first reading the disk's own figure (`io`) was 20 %. And a CPU cap on each command does not hold
   many at once: slots do, and S1 brings them.
3. With the next steps of that design, runs have a lower priority than the person's programs, which is the real cure for a slow desktop.

**Instead:** the group's line shows the figure, muted, with no bell, no health status and no threshold:
`this machine: 12 cores, 62 GB · waited for CPU 12 % of the last 5 minutes`. Read when the page opens, on Linux with PSI; elsewhere it is left out.
If S1 has been in use for some weeks and desktops still stall, its figures give a threshold, and the notice is worth a new look.

## 7. The PRs

| PR | Content | Files | Needs |
|---|---|---|---|
| `ml1` | the group, `PersonEdit`, the words of §4, both parts of §5, F1, docs | `config/keys.go`, `config/group.go`, `settings_page.go`, `settings_ui.go`, `help.go`, `caprun.go`, `runcap.go` | nothing: S1 is merged |
| `ml3` | the CPU figure (§6) | `settings_ui.go`, a small reader | `ml1`; the person may drop it |

(`ml2` was `auto`: S1 brings it, so `ml1` has it.)

**`ml1` changes who may write a safety setting:** risky class, two reviewers. Docs: `docs/testing-redis.md`, `README.md`'s settings, one operator
note.

### Who can write these keys

| Who | Today | With `ml1` |
|---|---|---|
| `agentbus restore`, by whoever can run it | puts back a whole `config.toml` from a backup, these keys with the rest (`backup/gather.go:37`, `backup/restore.go`) | the same |
| any other `agentbus` command, by anyone | none sets them | the same; and a later one that calls `config.Set` is refused: `set it in busmon (Shift+C) or config.toml` |
| busmon's `Shift+C`, `/set` | not there | writes: the keys of whoever is at that terminal |
| an editor on `config.toml` | writes | writes |
| an agent that starts busmon in a terminal of its own and types | no | **possible**, as for every `PersonEdit` key today (`board.wip_limit`) |

The last row is what `PersonEdit` costs, and the person asked for that mechanism. What an agent gains by it is a longer or bigger command, not a
merge or a secret. An agent that can write files could already do it by the row above.

## Acceptance tests

`tests/acceptance/busmon`, step `ml1` in `knownPRs`, on the real busmon and the real `agentbus`:

1. **An agent is refused:** `agentbus config set` and `unset` of each of the five keys fail, and the file is as it was. It holds today, since the command only
   reads, and guards a later one.
2. **The person sets each one** in `Shift+C`: the file has the value, and the next `agentbus run --cap` obeys it (a flag above it is refused, naming it; with
   one turn and no wait, a second command is not run). `d` takes the line away, and the default is back.
3. **The CPU row** says the cores for 0, 100, 150, 300, all and more than the machine has, while typing and after.
4. A value the rule refuses is not written, and the reason is shown (not for the CPU: its field takes digits alone, so `-5` becomes 5).
5. **The memory row names the cap that decides**: the agent's, the slice's with the agent's off, neither when the value is under both; and for `off`.
6. **`auto` says what it gives here**, for the memory and the commands at once, by default and once typed, and it is what `hostsize.Compute` gives; **a number of commands
   at once, in the file or being typed, changes the memory's `auto` and not its own "auto gives"**.
7. **A run whose CPU cap cannot apply says so** and ends with its command's own status.

In-package, by the coder: `config.Set` and `Unset` refuse each of the five, and `SetAsPerson` writes it (as `TestCodeIntelKeysArePersonEdit`); §5's table with a fake cgroup tree (each row, and `systemd-run` missing alone, which says nothing); **the run with a fake tree: `systemd-run` there and no `cpu` controller, which says no CPU cap; the controller there, which says nothing; the tree unreadable, which says not proved**; a quota found by S1 and no cap asked, which says nothing; the percentages of the two memory caps on 16 GB (4.8 and 11.2 GB); a machine with no
memory figure. `ml3`'s tests are written if the person keeps it.

## 8. Not checked

macOS and a machine without cgroup v2 were not run. The settings page at 80 columns with the longest sentence of §4 is to be looked at in `ml1`: the
help line wraps today.
