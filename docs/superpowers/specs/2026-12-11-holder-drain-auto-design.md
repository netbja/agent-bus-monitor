# Holder drain, automatic: what the bus resolves itself, and the person's one setting

Status: draft for review (architect, 2026-12-11). Task `holder-drain-auto` (master's directive
1797016341612-0, from the person's typed message). Base: `origin/dev` 578d6d7e. Builds on
quiet-update-drain (`2026-11-30-quiet-update-drain-design.md`) and holder-drain-ux.

Claims are marked: [code] read at the cited line, [probe] measured live, [doc] from a spec,
[inferred] reasoned and not shown.

## 1. The problem, by skip reason

The person reports a drain that skips almost everyone. These are the reasons, with what produces
each one today:

| Skip (report kind) | Who produces it | Agents in the person's report |
|---|---|---|
| `person` "a person is active in its terminal" | `skipWhy` on `in.Focused` (`holderdrain/drain.go:197`), i.e. `Activity.PersonActive`: a draft, a viewer's key within `dispatch.person_quiet`, or a non-observer viewer attached and not proven unfocused (`termhost/host.go:69-70`) | some |
| `background` (running) | the process source: a non-helper descendant (`agentstate/background.go:260-286`), e.g. a reviewer's test `redis-server`, a `sleep` | reviewers, others |
| `background-unknown` "its hooks could not be read" | see §2: the drain never reads hook records | master, coder, foureyes, architect, sentinel (all Claude Code) |
| stale terminals | `Result.Extra`: more old terminals under one agent's name, holding no agent; "close that terminal by hand: it is never moved" (`holderdrain/drain.go:422-426`, `:432-436`) | under architect, docs |

## 2. "Background unknown" for every Claude Code agent: two causes in our code

Claude's profile makes two sources authoritative: `authoritative = ['hooks', 'process']`
(`agentstate/clients/claude.toml:28`) [code]. `Judge` returns none only when every authoritative
source was read and says none; a source not read gives unknown (`agentstate/background.go:295-307`)
[code].

**Cause A: the drain never reads the hooks source.** The hook facts reach a `HostRuntime` only
through its `Hooks` field (`dispatch/hostruntime.go:296-300`) [code]. There are two
`HostRuntime`s in production, found with `grep -rn "HostRuntime{" --include=*.go . | grep -v
_test.go` at 578d6d7e:
- `internal/dispatchsvc/dispatchhost.go:25`: the dispatcher's. Its `Hooks` is set by `wireRuntime`
  (`internal/dispatchsvc/bghooks.go:15-16`, called at `dispatchconfig.go:70`).
- `holderdrain/real.go:24`: the drain's. It sets `Client` and `Declared`, never `Hooks`.

So in a drain, `f.Hooks` is always nil, and every Claude agent reads unknown, however idle it is.

**Cause B: an idle agent's hook record expires after an hour.** The record `{p}:bgtasks:<agent>` is
written by the agent's own Stop and SubagentStop hooks with `PX` = `BgTasksTTL` = 1 h
(`bus/bgtasks.go:31-32`, `:178`, `:198`) [code]. It is dropped at SessionStart (`:201-214`)
[code]. An agent that has not ended a turn for an hour therefore has no record. Live,
2026-12-11 (`agentbus agents`) [probe]: coder2 idle 19 h, foureyes 11 h, sentinel 12 h,
reviewer-codex 11 h. The last write follows their last turn [inferred], so none of the Claude ones
still has a record. Fixing A alone would still read them unknown.

The record is bound to a pid: a reader ignores a record whose pid is not the agent's proved
process (`bghooks.go:31`, `cmd/busmon/background.go:30`) [code]. An empty task list is written as
a reading, "none in flight" (`bus/bgtasks.go:153-154`) [code].

## 3. Answer (1): what the bus resolves itself

### 3.1 Hooks readable for Claude Code clients (causes A and B)

- **A.** Move `bgHooks` from `internal/dispatchsvc/bghooks.go` to the dispatch package as
  `dispatch.HooksFrom(b *bus.Bus)`, beside `dispatch.DeclaredFrom` (already used by the drain,
  `holderdrain/real.go:25`). `wireRuntime` and `holderdrain.NewDeps` both set `Hooks:
  dispatch.HooksFrom(b)`. One reader, two runtimes.
- **B.** The record becomes **one per process**, and lives as long as that process.
  - **Key.** `{p}:bgtasks:<agent>:<pid>-<pidstart>`, replacing `{p}:bgtasks:<agent>`. The hook
    already proves its client's pid and start (`termHoldsSelf` with `dispatch.ProcStart`,
    `cmd/agentbus/main.go:1131`); the report carries both. A duplicate role process writes its
    own key and never touches the proved process's. A reader reads only the key of the
    (pid, start) it judges.
  - **No TTL for a local agent.** The dispatcher deletes the key of a process that has ended, in
    its pass, fenced like its other writes. Ended means its pid is gone, or the pid now has
    another start (`dispatch.ProcStart`). So a missing key means **this process never wrote one**,
    never "expired".
    - A relayed agent (`relayRecord`, `bus/relayown.go:176-227`) runs on a host the dispatcher
      cannot inspect. Its keys keep a 7-day TTL, and its SessionStart never writes an empty record
      (see below).
  - Readers keep today's rule for a record that says **running**: one written more than an hour
    ago with a non-empty task list is "not read", so a lost stop never holds an agent forever.
    That is today's effect, moved from the TTL into the reader.
  - A record that says **none** (an empty list) is read at any age, **as long as no turn has
    started since it was written**. A Stop does not always follow a turn. Claude Code fires no
    Stop on a user interrupt, and fires StopFailure instead on an API error
    (code.claude.com/docs/en/hooks, Stop) [doc]. Our launch hooks neither
    (`rolecfg/launch.go:767-772`) [code], and the hook writes only when `background_tasks` is
    present (`cmd/agentbus/turnhook.go:62`) [code]. So an interrupted turn that started a sub-agent
    (in-process, no descendant) would leave the previous turn's empty record. Therefore:
    - **At turn start the record is marked open.** The UserPromptSubmit hook, already wired
      (`launch.go:768`, `turnhook.go` `start`), sets `open_at` (Redis TIME) on the process's
      record, **creating it (open, no tasks) when there is none**. It keeps the tasks and their
      `first_seen`. It runs for every prompt, a slash command included: the state flip skips
      those (`turnhook.go:73-75`), the open mark does not, since a custom command can start work.
    - A Stop with `background_tasks` rewrites the record and clears `open_at`. A SubagentStop
      fires mid-turn whenever a sub-agent ends while the main turn runs. It rewrites the tasks
      (`turnhook.go:62`, `bgReportOf`) and **keeps `open_at` as it is**: only the turn's own end
      closes the turn's mark.
    - **A reader takes an open record as "not read"** (unknown), at any age. This also covers
      StopFailure and a Stop without `background_tasks`.
    - **A local pending mark, so a failed open write fails closed** (security r7, S1). The open mark
      is a broker write whose error is ignored, within the hook's 2 s budget (`reportBg`,
      `turnhook.go:88-92`; `turnHookBudget`, `:20`) [code]. If it fails while the key holds an
      empty, not-open record (a Stop wrote it), and the turn starts an in-process sub-agent and
      ends on an interrupt or StopFailure, nothing rewrites that record: it reads none at any age.
      The turn flip went through the same broker and failed too, so the declared idle stands and
      §7 passes. Today the 1 h TTL bounds that window; the no-TTL key above removes the bound.
      So:
      - Before its broker write, the turn-start hook writes a **pending mark**: a file
        `<home>/.local/state/agentbus/bgmark/<project>.<agent>.<pid>-<pidstart>`, mode 0600, folder
        0700, holding the time. Only after the broker write of `open_at` succeeds does the hook
        delete it. A failed write, a dial slower than the budget, or a hook killed between the two
        all leave the mark.
      - A successful Stop write (with `background_tasks`) also deletes the mark: the turn's own end
        is authoritative. A SubagentStop never touches it, for the same reason it keeps `open_at`.
      - **A reader takes a pending mark for the (pid, start) it judges as open** (unknown), at any
        age. A mark it cannot read (no folder it can open, a permission error, a name it cannot
        parse for that terminal) is also unknown. Only "the folder is readable and holds no mark
        for this (pid, start)" lets an empty record read none.
      - `<home>` comes from the user's account database, never from `HOME` or `XDG_STATE_HOME`:
        the hook runs in the agent's env (the holder passes `XDG_STATE_HOME` through,
        `holder/supervised.go:424`) and the drain in the updater service's, and the two may
        differ [inferred]. One function computes the folder for both sides, with
        `user.LookupId(<uid>)`. Not `user.Current`: without cgo, when the passwd lookup fails it
        falls back to `os.UserHomeDir()`, that is `$HOME` (foureyes r8, Go's
        `os/user/lookup_stubs.go`, cited by foureyes r8; step 1 probes it). A lookup error is a failure on both sides: the hook
        counts the mark as not written, the reader reads unknown. Step 1 probes `LookupId` here
        and pins the two sides with differing `HOME` and `XDG_STATE_HOME`.
      - The mark lives on the host that runs the agent's terminal, which is the host whose holder
        drain judges it, a relayed agent's included.
      - Names are parsed strictly: `ValidName` project and agent, digits only for pid and start,
        start kept as a string. `holder drain` deletes a mark whose pid is gone or now has another
        start, and leaves any name it cannot parse (it then judges no terminal by it).
      - Not chosen: security's option (a), "an empty record counts only if the terminal printed
        nothing since it". It depends on what a client draws while idle (a status line, the
        wake line, a person's echo), which nothing here measured; a redraw would hold idle agents
        unknown, and a quiet one is the case it must catch. The mark depends on no such guess.
      - **The hook itself never blocks a prompt; the holder's input guard (below) covers a hook
        that wrote nothing.** r9 had the hook exit 2 when both the mark and the broker write
        failed. r10 drops that (reviewer-codex r9): a hook that does not start, or is killed by
        its timeout, writes neither and never reaches its exit code, so Claude Code lets the
        prompt through (a failed or timed-out `UserPromptSubmit` hook is non-blocking unless
        `onFailure: "block"`, code.claude.com/docs/en/hooks) [doc]. The guard below catches the
        double write failure and the hook that never ran alike, with no blocked prompt and nothing
        for the person to recover. The hook keeps "always exits 0" (`turnhook.go:22-24`).
        - Not `onFailure: "block"`: it would block every prompt, the person's and `/clear`
          included, whenever the hook cannot run (a binary mid-update), and the agent could not
          recover by itself.
    - **The holder's input guard: an empty record counts only if no input reached the program
      after it** (reviewer-codex r9). Every prompt a local Claude agent receives after its launch
      arrives through its terminal, and the holder is the only writer of that terminal's input
      [code, every `t.pty.Write` in `holder/`, search `grep -n "pty.Write" holder/*.go | grep -v
      _test` at 42d8d333]:
      - a viewer's bytes, delivered at once or held (`hold.go:37`, released at `:73`);
      - the dispatcher's closed-set line through `submit` (`submit.go:136`, the CR at `:141`);
      - the emulator's answers to the program's own queries (`term.go:147`, `emu.go:452`): not
        input from anyone, excluded.
      The launch's first turn is not typed: every Claude launch passes `BootLine` as an argument,
      fresh or resumed (`rolecfg/launch.go:334-338`) [code]. So no SessionStart writes an empty
      record any more (below): the first empty record of a process is its first Stop's, written
      after the boot turn.
      - **New holder fact `InputAt`** (`termhost.Activity`, `holder/reply.go` beside `OutputAt`):
        the last time the holder wrote input to the program, set at the viewer bytes' arrival
        (`attach.go:245`, held or not), at a held release, and at both writes of `submit`. A
        viewer's focus reports (`ESC [ I`, `ESC [ O`) start no prompt and do not count; any other
        byte, a mouse report included, counts.
      - **One clock, the host's monotonic one** (r12; security r10/r11 nit on clock steps). The
        hook runs inside the terminal the holder hosts, so the two always share a host, a relayed
        agent's included (its hook and its holder are both on its own host). So both sides read
        `CLOCK_MONOTONIC` (`unix.ClockGettime`, `golang.org/x/sys`, already in `go.mod`), which
        is system-wide and never steps, and no broker clock enters the comparison:
        - the holder keeps `InputAt` as a monotonic reading (ms), beside a wall time for display;
        - every record write by the hook carries a new field `mono`, the hook's monotonic reading
          (ms) when it writes. `At` stays Redis TIME, as today (`bgtasks.go:38`), for the 1 h rule
          and the display.
        - `InputAt` lives only in the holder's memory: never persisted, never restored. No program
          outlives its holder, so it cannot describe another program, and a reboot resets both
          clocks along with every process (a new pid-start, a new key).
        - Step 1 checks `CLOCK_MONOTONIC` is system-wide on Linux and macOS (one process's reading
          compared with another's) [inferred until then].
      - **The reader**: an empty, not-open record with no pending mark reads none only if the
        terminal's monotonic `InputAt` is before the record's `mono`. A record without `mono` (an
        older writer) reads unknown. A zero `InputAt` (nothing typed since the launch) passes.
      - It needs neither the hook nor the broker write of the turn start, so it holds when the
        hook never ran, timed out, or failed both writes, and when a Stop never came.
      - Cost: anything typed into an idle agent without a turn following (a draft deleted, a key
        pressed by a viewer) holds it unknown until its next turn end. Fail-closed.
      - A `/clear` after a hand-off: if the step-1 probe lets SessionStart `clear` write an empty
        record, it is written after the `/clear` input, so the guard passes. Otherwise `clear`
        marks open, as before.
      - A turn that starts with no input:
        - a background task's completion follows a record that lists the task (`r.Tasks`), which
          reads running [code: `bghooks.go`];
        - **a scheduled wakeup (a cron) makes the record read unknown for the drain** (foureyes
          r10, F1). The reader today ignores crons: "a scheduled wakeup is no running work"
          (`internal/dispatchsvc/bghooks.go:22-23`), and `BgCron` is "never counted as running
          work" (`bus/bgtasks.go:54`) [code]. A cron fires a turn with no terminal input, so
          `InputAt` does not move; with the turn-start writes failed, an empty task list beside a
          cron would read none during that turn. So `dispatch.HooksFrom` reports a record whose
          `Crons` is non-empty as unknown, never none, whatever its tasks. Busmon's display keeps
          showing a cron as a wakeup, not as running work.
        - **This holds in both runtimes, on purpose** (foureyes r11). `HooksFrom` is the one
          reader of the drain's and the dispatcher's (§3.1 A), and the dispatcher counts unknown as
          running (`Inspection.BackgroundSkip`, `dispatch/decide.go:62-76`) [code]. So an agent
          holding a scheduled wakeup is also not auto-cleared after a hand-off
          (`dispatch/clear.go:120`, `:291`), its done pop's terminal is not closed
          (`popdone.go:110`), nor retired (`popretire.go:167`), and holder health counts it as
          busy (`internal/dispatchsvc/holderhealth.go:420`). Intended: a closed pane ends the
          session and its wakeups, and a `/clear` starts a new session whose wakeups step 1's
          probe checks [inferred]. Either way a wakeup is work the agent scheduled, and the bus
          does not drop it. The skip names it ("background work: scheduled wakeup pending").
        - Cost: an agent with a pending scheduled wakeup or a recurring cron is never moved under
          `auto`, cleared or closed until a Stop records none left; it is listed with "scheduled
          wakeup pending" and stays the person's (`auto-all` moves it, as any unknown).
      - Residual: a prompt that reaches the client by another channel than its terminal (Claude
        Code's remote control from claude.ai) while the hook fails both writes. Roles are not
        driven that way here.
      - **The first auto drain after the install skips every Claude agent** (security r8 nit):
        until its first turn start writes into the new folder, a missing mark folder reads
        unknown. That is expected, and fail-closed; the report names the cause.
      - **A busmon on another host** (the laptop over the tunnel) cannot see the marks. It never
        shows "none" from the record alone: it shows the record with "mark not read here"
        (foureyes r8 nit).
  - **The code to change**, from the search `grep -rn "\.BgTasks(\|BgTasksTTL\|BgTasksKey(\|BgTasksOf("
    --include=*.go . | grep -v _test.go` at 578d6d7e. Every hit is placed:
    - the key, `bgtasks.go:29`;
    - the write, `:178` (and its script, `:180-199`);
    - the drop, `:213`;
    - the read, `:219`;
    - `BgTasksOf`, `:240`: busmon's pipeline read, which now takes each agent's (pid, start), as
      `cmd/busmon/background.go:30` already has its pid;
    - the relay's writer, `relayown.go:176` and `:227`;
    - `bgHooks`, `bghooks.go:30`, which becomes `dispatch.HooksFrom(agent, pid, start)`.
- **SessionStart, by its `source`.** Today SessionStart drops the record whatever its source
  (`turnhook.go:64-65`, no matcher at `launch.go:767`) [code]. SessionStart also fires on `resume`
  for an interactive `/resume` in the running process, and on `compact` and `fork` [doc, same
  page]. In all three the same process keeps its sub-agents and shells, and the dispatcher itself
  types `/compact` (`dispatch.auto_compact`). New:
  - **No SessionStart writes an empty record any more** (r10). r7 let `startup` write one when
    this process's key was absent. But every Claude launch passes `BootLine` as an argument
    (`rolecfg/launch.go:334-338`), so the boot turn starts with no terminal input, and the input
    guard could not see it. The empty record of a new process is now its first Stop's.
    - So `startup` with the key absent creates the record open, like `resume` (which never
      emptied: an absent key there does not prove "no turn", the turn-start write's error being
      ignored, `reportBg`, `turnhook.go:88-92`). A new process reads unknown until its boot turn's
      Stop, a few seconds to minutes; that is the price of failing closed. Any shell left by
      another process is read live by the process source [code: `background.go:260`].
  - **Every SessionStart marks the record open** (creating it if needed), and it reads unknown
    until the next Stop, `clear` excepted as below. That covers:
    - `startup` and `resume`, with or without a key; the key present on `clear`, `compact` or `fork`;
    - a relayed agent;
    - any other source.
  - `clear` gets an empty record only if step 1's probe shows that `/clear` ends the session's
    background sub-agents and tasks in Claude Code. Otherwise `clear` marks the record open.
  - The hook reads `source` from its input (a new field of the decoded struct, `turnhook.go:44-52`).

Effect: an idle Claude agent whose last Stop listed nothing, with no input since it, no sub-agent,
no task and no non-helper descendant reads **none**, and moves.

### 3.2 Wait, then try again: already there, kept

The updater tries the drain at every loop, `update.LoopEvery` = 5 min (`update/loop.go:18`), while
a drain record is pending. Exit 3 keeps the record and tries again; each agent is judged on its
own (quiet-update-drain §5, [doc]; `holderdrain.Drain` loops per agent, `drain.go:407-428`
[code]). An agent at a hand-off or idle is moved at the next try after it got there.

A separate per-agent trigger "on declared idle" would save at most 5 minutes. Not built.

### 3.3 Background work that really runs: ask its owner once

A reviewer's forgotten test broker or a `sleep` is real work as far as the bus can tell. The drain
never kills it (§7). Today it waits for it with no end. New:

- Once per (agent, drain record), when an agent has been skipped only for `background` (running)
  for longer than an hour, the updater sends that agent one message, waking it. It quotes the
  judgement (`Judgement.What()`, which already says "a test broker you can stop",
  `background.go:283-285`). It asks the agent to stop that work if it is finished, or else to
  declare it (`agentbus background`), and says the drain will try again.
- The agent stops its own work by its own choice. The bus never does.
- Sender: the updater's existing report path (quiet-update-auto §4.6), addressed to the agent
  [inferred: step 3 checks that the updater's ACL user may send to an agent, not only to master].
  If it may not, the message goes to master, who forwards it; the updater's ACL user is not
  widened (least rights).
- What it quotes carries process names and listen addresses only, no argv
  (`agentstate/background.go:265-285`) [code], so no secret reaches the bus that way.

### 3.4 A drain at a quiet moment, by the dispatcher: not proposed

The updater already runs the drain as the person's child, with no agent identity (quiet-update-drain
§5). A dispatcher-run drain would add a second owner of the holders' Close and Start, outside the
"one automated pane writer" rule (CLAUDE.md; decision 2026-11-09 allows only a new pane of its own).
Rejected.

## 4. Answer (2): what stays the person's

- **A person active.** A viewer attached and not proven unfocused, a draft, or a key within
  `dispatch.person_quiet` (`termhost/host.go:69-70`). The drain never moves a terminal someone is
  at. It tries again every 5 minutes, and the agent moves once the person leaves or detaches.
  `agentbus attach --observer` does not count as a person active (FocusedViewers counts
  non-observers only, `termhost/host.go:62-64`).
  - The report already names the terminal, with "leave its terminal, then run holder drain again"
    (`drain.go:198`). Under `auto` the last words become "it moves at the next try (5 min)".
- **A typed line not sent** (`KindDraft`): the person's text. Never cleared by the bus.
- **An agent whose client gives no authoritative source** (Codex, Grok, Kimi, agy:
  `authoritative = []` in their profiles, `agentstate/clients/*.toml`) [code]. Their background is
  always unknown. Moving them kills any shell they started, so this stays the person's choice (§6,
  `auto-all`), as decided on 2026-11-30 (quiet-update-drain §12.1, Q1).

## 5. Answer (3): stale terminals

A stale terminal is an alive terminal, on an old build, under an agent's name, that does not hold
that agent's proved process (`Result.Extra`, `drain.go:409`). Today it is named and left for the
person (`:422-436`).

New, in the drain, under `auto` and `auto-all` only (the manual command keeps today's report).
The drain closes a stale terminal when all of the following hold:
1. the agent of that name is proved in another terminal, on the current build (the agent itself
   was moved or never left);
2. no person is active in it and no line is typed (the same `Activity` reads as `skipWhy`);
3. its background is **proved empty** with that terminal's own process:
   - its profile's `authoritative` list includes `process` (Claude's does,
     `agentstate/clients/claude.toml:28`), and its own process tree has no non-helper descendant;
   - **and** its own hook record (the key of its client's pid and start, §3.1 B) exists, is not
     open, and lists no task. An in-process sub-agent has no descendant, so only this record can
     show it.
   - A terminal whose profile has no authoritative process source (codex, grok, kimi, agy:
     `authoritative = []`), or whose own record is missing or open, is never closed by the drain.
     It is named for the person;
4. its program has written nothing for 30 minutes (`Activity.OutputAt`, `termhost/host.go:61`).

Otherwise it stays, named in the report as today. Such a terminal may hold a live client that
was never proved: a duplicate role instance at its prompt. Closing it is intended. It has no
person, no descendant and no output for 30 minutes, and the role runs proved elsewhere, so its
idle conversation is what ends. The event names the terminal's profile. A closed one is a ledger event (`TermEvent`, by
`holder-drain`, detail "stale terminal closed"). A stale terminal whose agent is proved nowhere is
never closed: `agentbus up` is the remedy, as today (`drain.go:230`).

## 6. Answer (4): the person's one decision

`updates.drain` (`config/keys.go:352`, today `ask` | `off`, `PersonOnly`) gains two values:

| Value | After an install that leaves terminals on an old build |
|---|---|
| `ask` (default, today) | the drain ask; the drain runs on its typed yes (quiet-update-drain) |
| `auto` | **no ask**. The updater runs the drain at every loop, moving only agents that pass §7, plus the stale terminals of §5. If agents whose background is **unknown** remain, it opens the ask for those only: the person answers only for them. |
| `auto-all` | as `auto`, and agents whose background is unknown move too when otherwise idle (the ask's second yes, given once in config) |
| `off` | nothing |

The updater's child is `holder drain <p> --auto`. The child reads `updates.drain` itself from
config.toml, as `--approved` recomputes its gate (`cmd/agentbus/holderdrain.go:151-160`). It
refuses unless the value is `auto` or `auto-all`, and refuses `--ignore-background` next to it.
`auto-all` sets only `Deps.IgnoreUnknownBackground` (the drain ask's second yes,
`holderdrain/drain.go:75-79`), never `Deps.IgnoreBackground`. `IgnoreBackground` skips every
background check, known-running work included (the empty `case d.IgnoreBackground:` in `skipWhy`,
`drain.go:199`), whereas `IgnoreUnknownBackground` passes only an unknown judgement; a known
running one still skips (`drain.go:200-209`).

Under `auto`, the trigger is not only "after an install". At each loop, a project with any
terminal on a build other than the current holder build (`holderdrain.Deps.Old`) is drained. That
covers old holders left by earlier releases.

### 6.1 Authority table: `holder drain --auto`

| Who matches | Input that names or proves the caller | Who can write that input | Holds under ACL users / sandbox? |
|---|---|---|---|
| the updater service (`agentbus service run updater`) | no `AGENT_BUS_AGENT`, no `AGENTBUS_TERM_ID` in its env (`holderdrain.go:131`; the child's env is cleaned by `drainChildEnv`, `cmd/agentbus/updatedrain.go:28-31`) | any process of the user: an agent's shell can run `env -u AGENT_BUS_AGENT -u AGENTBUS_TERM_ID agentbus holder drain …` | no: env proves nothing |
| the person's own shell | the same env | the same | no |
| (the record) `{p}:bgtasks:<agent>:<pid>-<start>`, read as "none" | the key's name and its empty, not-open content | any agent ACL user writes any agent's key: `bgtasks:*` is `KeyRuntime` (`bus/keykinds.go:98`), not in `aclWrites`' exclusions for `ACLAgent` (`bus/acl.go:95-96`). A peer can forge an empty record for another agent's (pid, start), which `{p}:agents` shows | no: a forged record moves a peer that `--ignore-background` would already move |
| (the mark) `<home>/.local/state/agentbus/bgmark/…` | its presence | any process of the user can delete it | no, against a shell |
| (the snapshot) `{p}:agents` `State`, `Auto`, `DeclState` (§7) | the agent's declared state | the agent itself (`agentbus status`); `agents` is `KeyRuntime` (`bus/keykinds.go:87`) and in none of the exclusion sets (`bus/acl.go:38-76`), so any agent ACL user can write the hash directly | no: a forged idle moves a peer that `--ignore-background` would already move |
| (the holder fact) `InputAt` (§3.1) | the time of the last input the holder wrote to the program | the holder alone, from its own writes; a process can only move it later (by typing), which fails closed | yes: holder-local, no broker, no env |
| (the value) `updates.drain = auto / auto-all` | `~/.config/agentbus/config.toml` | the person; agents are denied `Edit(~/.config/agentbus/config.toml)` (`roles.toml:173`). Defence in depth only: a shell can write it (the comment at `roles.toml:168-172`) | no, against a shell |

**What it grants beyond today:**
- `auto`: nothing. Plain `agentbus holder drain <p>`, with no gate at all, already moves the same
  agents (known-idle) for any caller without the two env names (`holderdrain.go:131`). `auto`
  also requires the declared idle or hand-off of §7, so it moves a subset of those agents.
- `auto-all`: the drain ask's second yes (`IgnoreUnknownBackground`), which today only a typed
  yes gives (`--approved`, `holderdrain.go:151-160`). It is narrower than the manual
  `--ignore-background`: that flag moves agents whose background work is known to run, while
  `auto-all` still skips them. `--ignore-background` is already open, with no gate, to the same
  env-stripped callers (`parseHolderDrainArgs`, `holderdrain.go:93-94`). So `auto-all` gives a
  config.toml writer a subset of what such a caller already has.
- The stale-terminal close (§5) is new. It runs only when the terminal holds no proved agent, no
  person, no descendant and no output for 30 minutes.

So the setting adds no power an env-stripped shell lacks. It is the person's standing yes, at the
same trust level as `backup.after_command`, which already runs from config.toml with the person's
rights (`roles.toml:168-172`).

## 7. What auto never does (security)

Under `auto` and `auto-all`, an agent moves only when every rule below holds. The first rule is
new: the person's "drain only a role that has declared idle or handed off".
- its state was declared `idle` or `done`, or it has declared a hand-off (`agentbus handoff`). A
  declared `working`, `waiting` or `blocked` agent stays. Today only `working` stays
  (`drain.go:188`), so master's `waiting` would move.
  - The drain reads the snapshot's `State` and `Auto`. The turn hooks flip between idle and
    working with `Auto = "turn"`, and only from idle or working (`bus/turnstate.go:48-61`) [code].
  - So an `idle` with `Auto = ""` is declared, and it moves.
  - An `idle` with `Auto = "turn"` is a turn's end. It moves only if the state declared under the
    flips was `idle`.
  - `turnChange` keeps that declared state in a new snapshot field `DeclState`, beside `DeclTS`,
    which it already keeps (`turnstate.go:57-58`).
  - An agent that declared `working` and whose turn then ended stays. Its declaration says it is
    still on a task;
- everything `skipWhy` already checks (`drain.go:187-219`): terminal not working or blocked, no
  person active, background none (or unknown, under `auto-all` only), no draft;
- the reload protocol's re-check of the same idle process before the close (`drain.go:274-283`).

Never, under any value:
- move an agent whose background work is known to be running;
- type into a terminal;
- restart or start a holder;
- touch services, except the existing `service gc` after a complete drain (`drain.go:448`);
- drain a project whose dispatcher runs the old build (quiet-update-drain §7).

## 8. What master hears

As in quiet-update-drain §8, with no wake for a success, plus:
- the daily line names each agent left and why (person active, background running with
  `What()`, unknown);
- it names the stale terminals closed or left.

## 9. Settings

- `updates.drain` gains `auto` and `auto-all`: `fileOneOf("ask", "auto", "auto-all", "off")`,
  still `PersonOnly`.
  - Busmon's settings page label is "Move agents after an update" (`cmd/busmon/settings_page.go:72`).
  - Its help names the four values.
- No other new key. The constants (1 h before asking the owner, 30 min of silence for a stale
  terminal, 7 d TTL of a relayed agent's record) are code constants, each with a test.

## 10. Build steps (each one PR, `go test ./...` capped)

1. **Hooks in the drain (A, B, `/clear`).**
   - `dispatch.HooksFrom`; `holderdrain.NewDeps` sets it.
   - The per-process key (`{p}:bgtasks:<agent>:<pid>-<pidstart>`), no TTL for a local agent and
     the dispatcher's fenced deletion of ended processes' keys; the reader rule for a running record
     older than 1 h; busmon's read by (pid, start).
   - The turn-start open mark and its local pending mark, the holder's `InputAt` and the input
     guard (§3.1); SessionStart by source, after the probe of §3.1 (`/clear` and
     `/compact` with a background sub-agent and a background shell).
   - Tests:
     - a Claude-profile terminal in a drain with an empty record 5 h old moves;
     - with a 2 h old record listing a task, it reads unknown, not running;
     - the record of another (pid, start) is not read;
     - an empty record, then a turn start and no Stop, reads unknown;
     - a Stop without `background_tasks` after a turn start reads unknown;
     - a turn start, then a SubagentStop with an empty list, and no Stop, reads unknown;
     - SessionStart `startup` with this process's key absent: the record is created open and reads
       unknown; the boot turn's Stop with an empty list then reads none, and a live descendant
       reads running;
     - SessionStart `resume` with the key present (an interactive `/resume`): the record is kept
       and marked open (unknown), its tasks unchanged;
     - a turn start whose write fails (broker down), then SessionStart `resume` in the same
       process: the record is created open, reads unknown, and is never empty;
     - a duplicate process's SessionStart writes its own key, and the proved process's record is
       unchanged;
     - a relayed agent's SessionStart marks open and never empties;
     - the dispatcher deletes the key of an ended process (pid gone, or the pid with another
       start), fenced, and keeps a live one's;
       - it enumerates with `SCAN MATCH {p}:bgtasks:*`, the project validated first
         (`ValidName`), and parses `<agent>:<pid>-<start>` strictly: a `ValidName` agent, digits
         only, start kept as a string end to end (a macOS start through Lua cjson became a float;
         compare it as a string, or pass it as an argument, never through `cjson.decode`);
       - a key that does not parse, today's per-agent `{p}:bgtasks:<agent>` included, is deleted (no TTL would otherwise keep an agent-written odd
         name forever), and the event is logged; a key of a relayed agent is never judged by
         local pids, it keeps its 7 d TTL;
     - an empty, not-open record, then a turn start whose broker write fails, output after the
       record, and no Stop: reads unknown (the pending mark);
     - the same with the hook killed after the mark and before the broker write: unknown;
     - a turn start whose broker write succeeds deletes the mark; a later Stop with an empty list
       reads none;
     - a mark of another (pid, start) is ignored, and `holder drain` deletes it when that pid is
       gone;
     - the mark folder unreadable (mode 000): unknown;
     - hook and reader with differing `HOME` and `XDG_STATE_HOME` agree on the folder;
     - the input guard, with an empty, not-open record and no mark:
       - the hook binary missing (the hook never runs), a prompt typed after the record: unknown;
       - the hook timing out before its first write, a submit after the record: unknown;
       - the mark and the broker write both failing, input after the record: unknown, and the
         hook exits 0;
       - no input since the record, or only focus reports: none;
       - the comparison uses `mono`: a wall clock stepped back 1 h between the input and the Stop
         changes nothing; a record without `mono` reads unknown;
       - `InputAt` is not in any persisted holder state (a restart test: zero after restart);
       - SessionStart `clear` writing empty after the `/clear` submit (if the probe allows): none;
       - `InputAt` set by a viewer byte, a held release and both submit writes, and not by an
         emulator answer;
     - a record with no task and one cron, no input since it, reads unknown for the drain; after a
       Stop that lists no cron it reads none;
     - the same cron record in the dispatcher: a declared hand-off is not auto-cleared, and the skip
       reads "background work: scheduled wakeup pending"; without the cron it is cleared;
     - the account lookup fails: the hook counts the mark as not written, and the reader reads
       unknown;
     - busmon with no mark folder (another host) shows "mark not read here", never "none";
     - a turn start with no key creates it open;
     - SessionStart `compact`: the record is kept and marked open (unknown); `fork` the same;
     - `clear`: as the probe decides, the test pins that branch;
     - `TestNoHostRuntimeWithoutHooks`: every non-test `HostRuntime{` sets `Hooks`.
2. **`updates.drain = auto | auto-all`.**
   - The child `--auto`, its config read and refusals, and the §7 declared-state rule.
   - The updater's loop runs it on any old terminal; the ask only for the unknown ones under `auto`.
   - Tests:
     - `waiting` stays;
     - a declared `idle`, then a turn flip to working and back (`Auto = "turn"`, `DeclState` idle),
       moves;
     - a declared `working` whose turn ended (`Auto = "turn"`, `DeclState` working) stays;
     - `idle` moves;
     - `--auto` with `ask` in config is refused;
     - `--auto --ignore-background` is refused;
     - under `auto-all` an agent with known running background work stays, and one with unknown
       background moves (the Deps carry `IgnoreUnknownBackground` true, `IgnoreBackground` false);
     - under `auto` an unknown-background agent stays and is listed in an ask holding only it.
3. **The owner asked once (§3.3).**
   - Check the updater's ACL user may send to the agent.
   - Tests: one message per (agent, record); none before an hour; none for `unknown`.
4. **Stale terminals (§5).** Tests:
   - each of the four conditions false, one at a time, leaves the terminal;
   - the terminal's own hook record missing, or open, or listing a sub-agent, leaves it;
   - all true closes it and writes the event;
   - the agent proved nowhere leaves it;
   - the manual command never closes it.

Steps 1 and 2 are independent; 3 and 4 after 2.

## 11. Out of scope

- Terminals on the current build (only old builds are drained).
- A dispatcher-run drain (§3.4).
- Codex, Grok, Kimi and agy background sources (their profiles' own steps).

## 12. Question for the person (through master, in French)

**Q1.** Quelle valeur pour `updates.drain` voulez-vous proposer par défaut une fois construit ?
1. **`auto` (recommandé)** : les agents au repos dont le travail de fond est connu partent seuls ;
   pour Codex, agy et les autres dont le fond est inconnu, une question ne porte que sur eux.
2. `auto-all` : tous les agents au repos partent seuls, y compris ceux dont le fond est inconnu ;
   un shell de fond lancé par Codex ou agy est alors arrêté.
3. Garder `ask` par défaut ; vous mettez `auto` vous-même dans config.toml.
