# Holder drain, automatic: what the bus resolves itself, and the person's one setting

Status: draft for review (architect, 2026-12-11), r13: rewritten around one rule, §7. Task `holder-drain-auto` (master's directive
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

### 3.1 Hook records the drain can read (causes A and B)

These are the facts the idle proof of §7 reads. A fact they cannot establish is not a proof: the
agent reads unknown and is skipped (§7). r13 (master's directive 1797025402971-0) replaced
r3-r12's case-by-case guards (a turn-start open mark, a local pending mark, a blocked prompt,
SessionStart by source) with that one rule; none of them is built.

- **A.** Move `bgHooks` from `internal/dispatchsvc/bghooks.go` to the dispatch package as
  `dispatch.HooksFrom(b *bus.Bus)`, beside `dispatch.DeclaredFrom` (already used by the drain,
  `holderdrain/real.go:25`). `wireRuntime` and `holderdrain.NewDeps` both set `Hooks:
  dispatch.HooksFrom(b)`. One reader, two runtimes, with today's meaning: tasks and sub-agents
  count, a cron does not (`bghooks.go:22-23`). The drain's stricter proof is its own (§7), so the
  dispatcher's auto `/clear`, pop close and holder health are unchanged.
- **B. One record per process, for its life.**
  - **Key.** `{p}:bgtasks:<agent>:<pid>-<pidstart>`, replacing `{p}:bgtasks:<agent>`. The hook
    already proves its client's pid and start (`termHoldsSelf` with `dispatch.ProcStart`,
    `cmd/agentbus/main.go:1131`); the report carries both. A duplicate role process writes its own
    key. A reader reads only the key of the (pid, start) it judges.
  - **No TTL for a local agent.** The dispatcher deletes the key of an ended process in its pass,
    fenced like its other writes. Ended: the pid is gone, or now has another start.
    - It enumerates with `SCAN MATCH {p}:bgtasks:*`, the project validated first (`ValidName`), and
      parses `<agent>:<pid>-<start>` strictly: a `ValidName` agent, digits only, start kept as a
      string end to end (compared as a string or passed as an argument, never through
      `cjson.decode`, which turned a macOS start into a float).
    - A key that does not parse, today's per-agent key included, is deleted and logged.
    - A relayed agent's key (`relayRecord`, `bus/relayown.go:176-227`) is never judged by local
      pids: it keeps a 7-day TTL.
  - A record listing running work and written more than an hour ago is not read (today's TTL
    effect, moved into the reader), so a lost Stop never holds an agent forever.
  - **Two new fields**, written by the hook:
    - `mono`: the hook's `CLOCK_MONOTONIC` reading in ms (`unix.ClockGettime`, `golang.org/x/sys`,
      already in `go.mod`). The hook runs inside the terminal the holder hosts, so the two share
      a host (a relayed agent's hook and holder both sit on its own host), and the monotonic
      clock never steps. `At` stays Redis TIME (`bgtasks.go:38`), for the hour rule and the display.
    - `event` already exists (`Stop` or `SubagentStop`, `bgtasks.go:36`); the proof reads it.
  - SessionStart deletes this process's own key, as today for the per-agent key
    (`turnhook.go:64-65`). That is fail-closed: no record, no proof.
  - **The code to change**, from the search `grep -rn "\.BgTasks(\|BgTasksTTL\|BgTasksKey(\|BgTasksOf("
    --include=*.go . | grep -v _test.go` at 578d6d7e. Every hit is placed:
    - the key, `bgtasks.go:29`;
    - the write, `:178` (and its script, `:180-199`), which gains `mono` and `session`;
    - the drop, `:213`;
    - the read, `:219`;
    - `BgTasksOf`, `:240`: busmon's read, which now takes each agent's (pid, start), as
      `cmd/busmon/background.go:30` already has its pid;
    - the relay's writer, `relayown.go:176` and `:227`;
    - `bgHooks`, `bghooks.go:30`, which becomes `dispatch.HooksFrom(agent, pid, start)`.
- **C. The holder's `InputAt`.** The last time the holder wrote input to the program, as a
  monotonic reading (ms), with a wall time for display, in `termhost.Activity` beside `OutputAt`.
  The holder is the only writer of a terminal's input. Every `t.pty.Write` in `holder/` (search
  `grep -n "pty.Write" holder/*.go | grep -v _test` at 42d8d333, 6 hits) is placed:
  - a viewer's bytes, delivered at once or held (`hold.go:37`, released at `:73`): set at
    arrival, except a viewer's focus reports (`ESC [ I`, `ESC [ O`);
  - the dispatcher's closed-set line through `submit` (`submit.go:136`, the CR at `:141`): set
    at both writes;
  - the emulator's answers to the program's own queries (`term.go:147`, `emu.go:452`): not input
    from anyone, not set.
  - `InputAt` lives only in the holder's memory: never persisted, never restored. No program
    outlives its holder, and a reboot ends every process (a new pid-start, a new key).
- **D. Turn sources other than the terminal: closed at launch, as defence in depth only.** Claude
  Code can start a turn with no terminal input: Remote Control, cross-session messages (on by
  default from v2.1.224), channels (`--channels`), programmatic input (`--input-format
  stream-json`, `--sdk-url`), and session crons (code.claude.com/docs/en) [doc]. The launch's
  `--settings` (`settingsJSON`, `rolecfg/launch.go:740`, passed at `:315-319`) gains
  `"disableRemoteControl": true` and `"crossSessionInbound": "refuse"`, and the launch never
  passes the three flags. **No proof rests on this list** (r17, master's directive
  1797026050194-0): managed settings outrank `--settings`, and a later client may add a source.
  The proof uses one observable that every turn changes, whatever started it (E).
- **E. The session's transcript, quiet across two loops.** Every turn Claude Code runs is written
  to its session transcript, and a sub-agent writes its own beside it. Probe, 2026-12-11
  [probe]: `~/.claude/projects/<cwd-encoded>/<session>.jsonl`, and the session's sub-agents in
  `<session>/subagents/agent-*.jsonl`. So the drain reads that set of files:
  - **Which session: the one the closing Stop names** (foureyes r17). Not the snapshot's
    `Session`: every `agentbus status` overwrites it with its shell's `CLAUDE_CODE_SESSION_ID`
    (`cmd/agentbus/main.go:1106`, `bus/ident.go:86-88`), so after a `/clear` it can still name the
    older session, quiet by construction (the reason `IdentSession` exists, `bus/ident.go:53-63`).
    The Stop hook's input carries its own `session_id` (decoded at `turnhook.go:46`) [code]: the
    record gains a field `session`, written by the Stop that closed the last turn of this
    pid-start. That is exactly the session of the turn fact 2 relies on. After a `/clear`,
    SessionStart deletes the key (B), so there is no record and no proof until the next Stop,
    which names the new session. No clock comparison is needed.
    - The drain checks `session` with `bus.ValidSessionID` (`bus/ident.go:177`) before building
      any path: the record is agent-writable (§6.1). Invalid or empty: no proof.
  - **Where.** The config folder is the proved process's own `CLAUDE_CONFIG_DIR`, read from
    `/proc/<pid>/environ` (macOS `KERN_PROCARGS2`) for that one variable only: the environment
    holds the agent's secrets, so nothing else is read, and nothing of it is logged or published.
    It must be absolute and equal to its `filepath.Clean` form, else `<home>/.claude`.
    - No glob: the drain lists `<config>/projects` with `ReadDir` and looks in each entry for
      `<session>.jsonl` by exact name, so a `*`, `?` or `[` in a real folder name is never a
      pattern. Exactly one match, else no proof. The same for `<session>/subagents`.
    - `Lstat` only, never a content read, for the transcripts; a symlink where a transcript or
      sub-agent file should be is no proof (security r17).
  - **Every sub-agent finished: an active-sub-agent signal** (reviewer-codex r17, r18; master 1797026525618-0: fail closed on any live sub-agent signal, the residual dropped). Quiet files
    alone cannot tell a finished sub-agent from one waiting minutes on a model call. Claude Code
    keeps, beside each sub-agent's transcript, `agent-<id>.meta.json`, and adds `"finished": true`
    to it only when that sub-agent ends. Probe, 2026-12-11 [probe], on this host's client: a
    background sub-agent's meta held no `finished` key while it ran, and `"finished": true` once it
    had ended; two older sub-agents' metas held `"finished": true`.
    - So the reading requires, for every `subagents/agent-<id>.jsonl` of the session, a sibling
      `agent-<id>.meta.json`, **and** for every `agent-*.meta.json` in `subagents/` even with no
      transcript beside it yet (a sub-agent may write its meta first; security r19), that the meta
      holds `"finished": true`. A meta missing, unreadable, unparsable, or without that value: a
      sub-agent may be running, so no proof. Only that one field is kept from the file.
    - **Read with no check-then-use gap** (security r19): open with
      `O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC` (Linux and macOS), `fstat` the open descriptor and
      require a regular file, then read through `io.LimitReader(f, 64 KiB + 1)`; more than 64 KiB
      is no proof. No size from an earlier `Lstat` is trusted. `O_NONBLOCK` is what keeps a FIFO
      swapped in from hanging the drain: without it `open(2)` of a FIFO blocks until a writer
      appears, before `fstat` runs (security and foureyes r21); on a regular file it is harmless.
    - **A hard hold under every value** (reviewer-codex r19, r20; master 1797026525618-0: fail
      closed when the signal cannot be read). The agent moves only if every meta is read and says
      `"finished": true`. Otherwise it is skipped, under `auto` **and** `auto-all`, never waived:
      - a meta read without `"finished": true`: "a sub-agent not marked finished: <agentType>",
        one text whether it still runs or ended without the mark (the drain cannot tell them
        apart; foureyes r21). `<agentType>` comes from the same agent-writable meta: it is kept
        only if it matches the record's rule `[A-Za-z0-9_-]{1,32}` (`bus/bgtasks.go`,
        `BgTask.AgentType`), else the word "sub-agent"; never echoed raw into the skip, master's
        daily line or the ask (security r21);
      - a meta that cannot be read or parsed, or a transcript with no meta: "a sub-agent's state
        cannot be read".
      `auto-all` waives only the background sources that are unknown for the client as a whole
      (no hooks, no transcript: codex, agy…), never a sub-agent signal that exists and does not
      say finished.
    - A sub-agent that never ends cleanly (stopped, its session interrupted, the client killed) may
      never get `finished`; the skip names it ("a sub-agent not marked finished: <agentType>")
      so the person can `/clear` or relaunch (foureyes r19); it is the same text as above. Step 1 probes a stopped sub-agent's
      meta.
    - The format is the client's, not documented. Step 1 pins it on the minimum client version
      the drain accepts, and a client whose meta lacks the field fails closed (no proof), never
      open. A sub-agent ended by a crash without its `finished` keeps its session unproved until a
      `/clear` starts a new one; that is the fail-closed cost.
    - The other signals master named:
      - a child process is fact 6 (the process source, any non-helper descendant);
      - **no established network connection: a hard hold** (master's directive
        1797027149080-0, reviewer-codex r21-r26, foureyes and security r25-r26). At both reads and
        at the final re-check, the drain lists the established TCP connections owned by the
        proved process and **every** descendant, helpers included (an MCP server or any helper
        may carry work; master's directive names the whole pid tree), and holds the agent if
        **any** exists, loopback included: a model gateway or proxy may listen on 127.0.0.1 (a
        local LiteLLM, a `localhost` base URL). The only exception is a connection whose peer is
        the bus broker's own TCP address, from this host's broker setting (`REDIS_URL`'s host
        and port as the drain itself resolves it; a unix socket is not TCP and is not listed).
        No name resolution of any model endpoint, and no environment variable of the agent is
        read for this fact: an endpoint match fails open behind a proxy, with another provider,
        and after DNS rotation.
        - Linux: the socket inodes of each pid's own `/proc/<pid>/fd`, matched in that pid's own
          `/proc/<pid>/net/tcp` and `tcp6` (its network namespace's tables), state 01
          (established). An IPv4-mapped IPv6 peer (`::ffff:a.b.c.d`) is compared as its IPv4
          address. macOS: `proc_pidfdinfo` with `PROC_PIDFDSOCKETINFO`, the same rule.
        - A list it cannot read (a pid in a namespace whose table it cannot open, a permission
          error, a tree it cannot walk): hold.
        - A hard hold under `auto` and `auto-all` alike.
      - **Its measured cost, for the person** [probe, 2026-12-11]: `ss -tnpi state established`
        per `claude` process showed coder, idle 26 minutes, with 2 connections to
        `160.79.104.10:443`, which is `api.anthropic.com`, data received 99 s and 126 s before;
        sentinel, idle 34 minutes, 1 connection to the same address. Idle clients keep pooled
        connections to the endpoint and refresh them every one to three minutes. So under this
        rule most idle Claude agents are held, and `auto` moves an agent only when its client has
        closed its connections. That is the fail-closed choice master made; `auto` stays opt-in
        and Q1 tells the person.
      - **The screen, as well** (fact 6). While Claude Code
        runs a turn, a model call included, it draws its working line and redraws it as its timer
        counts, so the terminal is never settled: `Ready = settled && ready`, settled meaning
        nothing written for 800 ms (`DefaultSettle`, `dispatch/hostruntime.go:71`, `:171-187`)
        [code]. Fact 5 therefore requires `Ready` (the prompt matched on a settled screen) at the
        check and at the re-check, not only "not working". A parent turn whose start hook was
        missed still draws, so it is not ready [inferred; step 1 probes a parent turn held in a
        long model wait and pins that the screen never settles].
  - **The reading:** for the transcript and every `subagents/*.jsonl`, name, size and mtime;
    plus the snapshot's `State`, `TS`, `DeclTS` and the record's `At` and `session`. Taken at each
    drain loop and kept per (agent, pid, start) in `<home>/.local/state/agentbus/drain-quiet.json`
    (mode 0600, written atomically), with the time taken (monotonic, the same clock as C).
  - **Quiet** means: a reading from an earlier loop at least 4 minutes old (the loop is 5,
    `update/loop.go:18`) equal to the current one in every field, and equal again at the re-check
    before the close. A first sighting writes the reading and is not yet a proof: the agent waits
    one loop ("quiet window started"), and is not put in the ask for that.
  - Any turn, from the terminal or any source of D or one no list names, appends at least its
    prompt, and any running sub-agent appends its steps [inferred; step 1 probes a typed prompt,
    a cross-session message with `accept`, a cron, and a background sub-agent].
  - Not the context fill: it is published from the status line, which moves only when the client
    redraws (decision 2026-10-27) [inferred], so it is not a turn observable.
  - Busmon on another host reads none of this and never shows the proof.

Effect: an idle Claude agent whose last turn ended with nothing running, and that nobody has typed
to since, is proved idle and moves.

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
3. its own client process passes facts 2, 3, 5 and 6 of §7's proof (its own record, nothing
   typed since, no network connection, no descendant); it has no proved snapshot, so no transcript to read, and item 4's 30
   minutes of silence stand in for fact 4. A terminal whose client cannot have that proof (codex,
   grok, kimi, agy: `authoritative = []`) is never closed by the drain; it is named for the
   person;
4. its program has written nothing for 30 minutes (`Activity.OutputAt`, `termhost/host.go:61`).

Otherwise it stays, named in the report as today. Such a terminal may hold a live client that
was never proved: a duplicate role instance at its prompt. Closing it is intended. It has no
person, no descendant and no output for 30 minutes, and the role runs proved elsewhere, so its
idle conversation is what ends. The event names the terminal's profile. A closed one is a ledger event (`TermEvent`, by
`holder-drain`, detail "stale terminal closed"). A stale terminal whose agent is proved nowhere is
never closed: `agentbus up` is the remedy, as today (`drain.go:230`).

## 6. Answer (4): the person's one decision

`updates.drain` (`config/keys.go:352`, today `ask` | `off`, `PersonOnly`) gains two values:

| Value | What the updater does when terminals run an old build |
|---|---|
| `ask` (default, today, and it stays the default: `auto` is opt-in, master 1797026525618-0) | the drain ask; the drain runs on its typed yes (quiet-update-drain) |
| `auto` | at every loop, moves each agent with the idle proof of §7, closes the stale terminals of §5, and opens the ask only for the agents left unknown |
| `auto-all` | as `auto`; an agent left unknown also moves if it declared idle and runs no known work (the ask's second yes, given once in config) |
| `off` | nothing |

- The updater's child is `holder drain <p> --auto`. It reads `updates.drain` itself from
  config.toml, as `--approved` recomputes its gate (`cmd/agentbus/holderdrain.go:151-160`), and
  refuses unless the value is `auto` or `auto-all`, or with `--ignore-background` beside it.
- `auto-all` sets only `Deps.IgnoreUnknownBackground` (`holderdrain/drain.go:75-79`), never
  `Deps.IgnoreBackground`, which would pass known running work too (`drain.go:199-209`).
- Under `auto`, any terminal on a build other than the current holder build (`Deps.Old`) is
  drained at each loop, so old holders from earlier releases are covered.

### 6.1 Authority table: `holder drain --auto`

| Who matches | Input that names or proves the caller | Who can write that input | Holds under ACL users / sandbox? |
|---|---|---|---|
| the updater service (`agentbus service run updater`) | no `AGENT_BUS_AGENT`, no `AGENTBUS_TERM_ID` in its env (`holderdrain.go:131`; child env cleaned by `drainChildEnv`, `cmd/agentbus/updatedrain.go:28-31`) | any process of the user (`env -u … agentbus holder drain …`) | no: env proves nothing |
| the person's own shell | the same env | the same | no |
| (the value) `updates.drain = auto / auto-all` | `~/.config/agentbus/config.toml` | the person; agents are denied `Edit` of it (`roles.toml:173`), defence in depth only: a shell can write it (`roles.toml:168-172`) | no, against a shell |

The proof's inputs, and who can write them:

| Input | Who can write it | Holds? |
|---|---|---|
| the record `{p}:bgtasks:<agent>:<pid>-<start>` | any agent ACL user: `bgtasks:*` is `KeyRuntime` (`bus/keykinds.go:98`), outside `ACLAgent`'s exclusions (`bus/acl.go:95-96`) | no: a forged record moves a peer that `--ignore-background` already moves |
| the snapshot `{p}:agents` `State`, `Auto`, `DeclState` | the agent (`agentbus status`); any agent ACL user (`agents` is `KeyRuntime`, `keykinds.go:87`, in no exclusion set, `acl.go:38-76`) | no, for the same reason |
| the holder's `InputAt` | the holder alone; a process can only move it later (by typing), which fails closed | yes: holder-local |
| the proved process's environ (`CLAUDE_CONFIG_DIR`, E) | the launcher; a same-user process can start a client with any env | no, against a shell |
| the transcript files and `drain-quiet.json` (E) | the user's own files: any same-user process can write them | no, against a shell |

**What it grants beyond today:** `auto` moves a subset of what plain `agentbus holder drain <p>`
already moves for any env-stripped caller (`holderdrain.go:131`). `auto-all` grants the ask's
second yes, a subset of the ungated `--ignore-background` (`holderdrain.go:93-94`), which also
moves known running work. The stale close (§5) is new, under the same proof. So the setting adds
no power an env-stripped shell lacks; it is the person's standing yes, like
`backup.after_command` (`roles.toml:168-172`).

## 7. The one rule: move only on a positive proof of idleness

Under `auto`, an agent moves only when **every** fact below is read and holds. A fact absent,
unreadable or failed is not a proof: the agent is **unknown**, skipped, and offered in the ask.
Nothing is inferred from the absence of evidence.

1. **Declared idle, before the record.** The snapshot's state was declared `idle` or `done`
   (`Auto = ""`), or a turn's end flipped it (`Auto = "turn"`) while the state declared under the
   flips, a new field `DeclState` beside `DeclTS` (`bus/turnstate.go:57-58`), is `idle`; or it
   declared a hand-off. `working`, `waiting` and `blocked` stay (today only `working` does,
   `drain.go:188`).
   - **The declaration's time is at or before the record's `At`** (security r13). Both are Redis
     time: the snapshot's `TS` comes from the status entry's stream id (`bus/stream.go:68`), its
     declaration time is `DeclaredTS` (`DeclTS` under a flip, `:72-74`), and `At` is Redis TIME
     (`bgtasks.go:38`). A declaration made after the record belongs to a turn the record does not
     close (a queued prompt run after the Stop, a turn from any source of D), so no proof.
2. **A closed turn record for this process.** Its key (B) exists, its `event` is `Stop`, it has
   `mono`, it lists no task and no cron. (A cron fires a turn with no input; a `SubagentStop`
   is mid-turn.)
3. **Nothing typed since.** The holder's `InputAt` (C) is zero or before the record's `mono`.
   An interrupted turn, a StopFailure, a hook that never ran or could not write, a `/compact` or
   `/resume` typed: each leaves input after the last Stop record, so no proof until the next Stop.
4. **Quiet across two loops, every sub-agent finished** (E). The session's transcript and its
   sub-agents' files, the snapshot's state and times, and the record are unchanged since a reading
   at least 4 minutes old, and again at the re-check; and every sub-agent's meta says
   `"finished": true`, read at both times. This one observable covers every source of a turn, the
   terminal or not, listed or not. Claude Code is the only client with hooks and a transcript the
   drain trusts; every other client (`authoritative = []`) has no proof and stays the person's
   (§4).
5. **No network connection** (E): no established TCP connection from the process or any
   descendant, helpers and loopback included, except to the bus broker, at both reads and the
   re-check; unreadable is a hold, under `auto-all` too.
6. **Today's checks, and a ready screen** (`skipWhy`, `drain.go:186-219`): the terminal not
   working or blocked, **and `Ready`** (its prompt matched on a screen settled for 800 ms,
   `dispatch/hostruntime.go:171-187`; a turn in flight keeps drawing), no person active, no
   draft, and the process source sees no non-helper descendant.

Every fact is read twice: at the check, and again in the reload protocol's re-check right before
the close (`drain.go:274-283`), after the reload intent has stopped the dispatcher's wakes
(`BeginSwap`, `:245`) and any wake being typed has landed (`:259-272`). **Residual:** a prompt
arriving between that re-check and the close, a few milliseconds, by the person's own keys (the
person-active check of the re-check covers any key before it). A sub-agent waiting on a long
model call is no longer a residual: its meta has no `finished` until it ends.

Under `auto-all`, facts 2-4 are waived (fact 5, the network connection, never is) for an agent whose background is unknown (the person's
standing yes); facts 1, 5 and 6 and known running work still hold. The sub-agent signal of E is
never waived: a session with any sub-agent file whose meta is not read as `"finished": true`
(unfinished, unreadable or missing) holds the agent under `auto-all` too (reviewer-codex r19,
r20).

Never, under any value: move an agent whose background is known to run; type into a terminal;
restart or start a holder; touch services, except the existing `service gc` after a complete
drain (`drain.go:448`); drain a project whose dispatcher runs the old build (quiet-update-drain §7).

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

1. **The proof's facts (§3.1 A-E).**
   - `dispatch.HooksFrom`; `holderdrain.NewDeps` sets it.
   - The per-process key, no TTL for a local agent, the dispatcher's fenced deletion pass, the
     hour rule for a running record, `mono` in every hook write, busmon's read by (pid, start).
   - The holder's `InputAt`; D's two settings in `settingsJSON`; the quiet reading (E).
   - Tests:
     - an empty `Stop` record with `mono`, no input since: the facts read proved (2, 3);
     - the same with input after it (a viewer byte, a held release, either submit write): not
       proved; with only focus reports or emulator answers after it: proved;
     - a `SubagentStop` record, a record without `mono`, a record listing a cron or a task, no
       record: not proved;
     - the record of another (pid, start) is not read;
     - a wall clock stepped back 1 h between the input and the Stop changes nothing (`mono`);
     - `CLOCK_MONOTONIC` read by two processes agrees (Linux and macOS CI), the hook's side run
       inside an agent terminal as launched, so a client in another time namespace fails it;
     - `InputAt` is zero after a holder restart (never persisted);
     - SessionStart deletes this process's key, not a duplicate's;
     - the deletion pass: an ended process's key deleted, fenced; a live one's kept; an unparsable
       key (the old per-agent key included) deleted; a relayed agent's key kept;
     - `settingsJSON` holds `"disableRemoteControl": true` and `"crossSessionInbound": "refuse"`,
       and the launch passes none of `--channels`, `--input-format`, `--sdk-url`;
     - the quiet fact (E): a first sighting is not proved and writes the reading; an equal reading
       4 minutes later is proved; a transcript grown, a sub-agent file added or grown, a changed
       `State`/`TS`/`DeclTS` or record `At`, or an earlier reading under 4 minutes: not proved; a
       change between the check and the re-check: nothing is closed; no transcript match, or two:
       not proved; the config folder taken from the process's `CLAUDE_CONFIG_DIR`;
     - the session comes from the record: a snapshot `Session` naming an older session while the
       record names the live one reads the live one; a `/clear` (key deleted) => not proved until
       the next Stop; a record `session` of `../x` or `*` => not proved, and no file outside
       `<config>/projects` is touched; a config folder with `[` in its name is listed, not globbed;
       a relative or unclean `CLAUDE_CONFIG_DIR` falls back to `<home>/.claude`; a symlinked
       transcript => not proved; no file content is read;
     - under `auto-all`, a readable meta without `finished` holds the agent (its agentType named),
       and so do an unreadable meta and a transcript with no meta; a Codex agent with no
       transcript at all is still waived (unknown for the client);
     - a lone `agent-*.meta.json` without `finished` and no transcript => not proved;
     - the meta swapped for a symlink or a FIFO between listing and read => not proved, and the
       drain does not block (the test runs under a timeout, so a hang fails it);
     - a meta whose `agentType` holds an ESC or a newline => the skip says "sub-agent"; a meta over 64 KiB read through the limit => not proved;
     - sub-agents: a meta without `finished` (running), a meta missing, a symlinked or oversized
       meta, or unparsable JSON => not proved; all metas `"finished": true` and quiet => proved;
       a sub-agent finishing between the check and the re-check changes its files, so nothing is
       closed that loop;
     - the network connection: an established connection from the process, from a non-helper
       descendant, or from a helper (an MCP server), to any peer, loopback included (a local
       proxy on 127.0.0.1:4000, `::ffff:127.0.0.1`), => held, under `auto` and `auto-all`; a
       connection only to the bus broker's own TCP address => not held by this fact;
       `/proc/<pid>/net/tcp` or the fd list unreadable => held; the inodes matched are each pid's
       own;
     - fact 6: a terminal not `Ready` (screen not settled, or no prompt matched) => not proved,
       at the check or the re-check; step 1 probes a parent turn in a long model wait (the screen
       keeps redrawing) and pins it;
     - step 1 probes, with a disposable session on this host: a typed prompt, a cross-session
       message under `accept`, a session cron and a running background sub-agent each grow the
       session's files within the window (pinned in the test notes);
     - the dispatcher's auto `/clear` with a cron-only record behaves as today;
     - `TestNoHostRuntimeWithoutHooks`: every non-test `HostRuntime{` sets `Hooks`.
2. **`updates.drain = auto | auto-all` and the rule of §7.**
   - The child `--auto`, its config read and refusals, the proof (§7), `DeclState`.
   - The updater's loop runs it on any old terminal; the ask only for the unknown ones.
   - Tests:
     - each of facts 1-6 false, one at a time, under `auto`: the agent stays, listed unknown;
     - all true: it moves;
     - a fact turning false between the check and the re-check (input typed, a new record with a
       task): nothing is closed;
     - `waiting` stays; a declared `working` whose turn ended (`DeclState` working) stays;
     - an empty `Stop` record, then a declared idle with a later declaration time and no input:
       not proved;
     - `--auto` with `ask` in config, and `--auto --ignore-background`, are refused;
     - under `auto-all`, an unknown agent declared idle moves, and one with known running work
       stays (`IgnoreUnknownBackground` true, `IgnoreBackground` false).
3. **The owner asked once (§3.3).**
   - Check the updater's ACL user may send to the agent.
   - Tests: one message per (agent, record); none before an hour; none for `unknown`.
4. **Stale terminals (§5).** Tests:
   - each of the four conditions false, one at a time, leaves the terminal;
   - the terminal's own proof failing (no record, input since, a sub-agent listed) leaves it;
   - all true closes it and writes the event;
   - the agent proved nowhere leaves it;
   - the manual command never closes it.

Steps 1 and 2 are independent; 3 and 4 after 2.

## 11. Out of scope

- Terminals on the current build (only old builds are drained).
- A dispatcher-run drain (§3.4).
- Codex, Grok, Kimi and agy background sources (their profiles' own steps).

## 12. Question for the person (through master, in French)

**Q1.** `ask` reste la valeur par défaut ; `auto` est un choix que vous activez. Voulez-vous
l'activer sur cet hôte une fois construit ?
1. **Oui, `auto` (recommandé)** : les agents au repos, avec une preuve positive (déclarés au
   repos, tour terminé sans rien en cours, rien tapé depuis, transcription et sous-agents
   inchangés depuis au moins 4 minutes (la passe précédente), tous les sous-agents terminés), partent seuls ; les autres restent
   et une question ne porte que sur eux.
2. `auto-all` : en plus, les agents dont le fond est inconnu (Codex, agy…) partent s'ils sont
   déclarés au repos ; un shell de fond qu'ils auraient lancé est alors arrêté.
3. Non, garder `ask` : la question à chaque mise à jour, comme aujourd'hui.

Coût mesuré : un agent Claude au repos garde des connexions ouvertes vers l'API et les rafraîchit
toutes les une à trois minutes ; `auto` ne déplace un agent que lorsque son client les a fermées,
donc la plupart des agents Claude au repos resteront et figureront dans la question.

Risque résiduel de `auto` : quelques millisecondes entre la dernière vérification et la fermeture
du terminal. Un agent n'est déplacé qu'avec une preuve positive qu'il est au repos ; sinon il reste
et figure dans la question.
