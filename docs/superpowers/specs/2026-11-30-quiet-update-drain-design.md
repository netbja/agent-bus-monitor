# Quiet update, step 3: the old holder drained after an update, on the person's typed yes

- Status: r1, spec only, for review (subject `quiet-update-drain-spec`). Not built.
- Date: 2026-11-30. Author: architect. Base: origin/dev `2a522c5a`.
- Source: master's directive for plan v0.36 task `quiet-update-drain-spec` (cmd
  1796024836579-0), from the person's words of 2026-11-30: "auto-update after agentbus update,
  holder drain included, still gated by typed=yes".
- It builds on quiet-update-auto ([2026-11-21](2026-11-21-quiet-update-auto-design.md), built:
  the updater service and `update --auto`) and on `agentbus holder drain` (herdr exit §4.4,
  package `holderdrain`, built). It changes neither one's rules. It adds one ask, one flag and
  one step to the updater's tick.

## 1. What exists, what is missing

| Fact | Today (dev `2a522c5a`) |
|---|---|
| An update restarts `dispatch` and `missions`, never a holder | `update.InstallPass` (`update/auto.go:284`); quiet-update-auto §3. The restarted dispatcher starts its own build's holder (`ensureOwnHolder`, `cmd/agentbus/up.go:1345`), and new terminals open there. |
| The old holder keeps its agents | An agent's `/clear` ends no terminal, so an old build's holder never ends by itself while its agents live (`holderdrain/drain.go:18`). |
| The drain | `agentbus holder drain <p> [--ignore-background]` (`cmd/agentbus/holderdrain.go:18`) moves each terminal on an old build to the current one (`holder.BuildID()`, `holder/reply.go:128`), one agent at a time, by the reload protocol, then runs `service gc`. Exit 0 drained, 1 failed, 3 some agents skipped (`holderdrain.Skipped`). |
| Who skips | `skipWhy` (`holderdrain/drain.go:143`): an agent declaring `working`; a terminal showing working or blocked; a person active in it; a typed line not sent; background work running, **or unknown** (unless `--ignore-background`). |
| Who may run it | The person only. A shell with `AGENT_BUS_AGENT` or `AGENTBUS_TERM_ID` is refused (`holderdrain.go:23`); the relayed form from a terminal is refused the same way (`getenvAs`, `cmd/agentbus/hostrun.go:110`). |
| The typed-yes check | `bus.TypedApproval(ctx, askID, qid, choice)` (`bus/typedapproval.go:22`): the answer exists, is that choice, is not the asker's, and a `typed=yes` reply entry says it. |
| A system sender for asks | `bus.SystemSender` and `bus.RetroSender` (`bus/asks.go:46`, `bus/retros.go:29`): reserved names no role takes (`rolecfg/config.go:153`), refused by `agentbus ask` (`cmd/agentbus/askcmd.go:41`). |
| **Missing** | After an update, nothing moves the agents. The old holder lives until the person types `holder drain`, which most nights nobody does. |

## 2. From the person's side

1. An update installs (automatic in the window, or `agentbus update` by hand) and restarts
   `agent-bus-monitor`'s dispatcher on v0.36.0.
2. busmon's For you shows one ask from `updater`:

   ```
   ! updater · Move agent-bus-monitor's agents to v0.36.0
     5 agents run on v0.35.2's holder: master, coder, foureyes, reviewer-codex, architect.
     Each is moved only when idle; its session resumes. Agents at work are retried later.
     [Yes]  [Yes, also agents with background work]  [No]
   ```

3. The person types `Yes`. Within 5 minutes the updater runs the drain. Idle agents move;
   busy ones are retried every 5 minutes until moved.
4. Master gets one report: "holder drain: 5 agents moved to v0.36.0, old holder v0.35.2
   removed". Or, if some never went idle, the report after the retry period names them with the
   command to finish by hand.

Nothing is drained before that `Yes`. `No` closes the ask and drains nothing; the old holder
stays, as today.

## 3. What the typed yes covers

**Exactly one drain: one project, to one build.** The approval names:
- the project;
- the **target build**, `holder.BuildID()` of the binary installed by that update;
- the release tag.

The question's id binds them: `drain-<first 16 hex of SHA-256(project, NUL, target build, NUL,
tag)>`. `holder drain --approved` recomputes it from the binary that runs it, so:
- a later update (a new target build) makes the old yes void: its qid no longer matches;
- a yes for one project never drains another.

It covers **repeated tries** of that drain until one of these ends it:
- the drain exits 0 (every old terminal moved and the old holder gone);
- `updates.drain_retry_for` (default 72 h) has passed since the yes;
- a newer install for the project.

It covers **`--ignore-background` only when the choice typed is the second option**. The first
option never passes it.

It does **not** cover:
- a project whose dispatcher was not restarted on the target build (left on the old build
  because it was in work at its restart, quiet-update-auto §4.3 step 5): no ask is opened for it.
  Its drain would move terminals to a holder its own dispatcher does not run;
- any other host command (an `up`, a restart, a relaunch).

## 4. How it is asked in busmon

- **Sender: `updater`**, a reserved ask sender beside `SystemSender` and `RetroSender`:
  `bus.UpdaterSender = "updater"`, the identity the updater's reports already use
  (`updaterAgent`, `cmd/agentbus/updatecmd.go:325`). It is added to `rolecfg`'s reserved names
  (`config.go:153`, `observer.go:40`) and to `askcmd.go:41`'s refusal, so no agent can open or
  close an ask as `updater`. A reply to it is sent to `people` with `wake=no`, as
  `SystemSender`'s (`bus/asks.go:509`): nobody is woken by the answer; the updater reads it on its
  tick.
- **When:** at the end of a pass that installed, for each project whose dispatcher was restarted
  on the target build and that has at least one terminal on another build (the holder sockets
  read as the drain reads them, `Deps.Sockets`, `Describe`). A project with none gets no ask.
- **One open ask per project:** the sender's one slot (`bus.Ask`). An ask still open from an
  earlier install is replaced (`replaces`); its question id differs, so the old answer cannot
  carry over.
- **The ask:** one question, in English (busmon's text), header "Drain", the title above, and a
  context of at most 2000 characters: the agents on old builds, each with its build, and the skip
  rules in one sentence. Three options:
  1. `Yes` (recommended): idle agents move; agents with background work running or unknown are
     retried, never forced;
  2. `Yes, also agents with background work`: the same with `--ignore-background`. Its
     description says what it costs: "a background shell of a moved agent is ended";
  3. `No`.
- busmon needs no new key: the ask is answered like any ask (For you, `!`), with the typed
  answer it already records.

## 5. Who runs it, and when

The updater's loop (quiet-update-auto §4.1) gains one step, **before** its window test, at every
tick, whatever `updates.auto` says (a manual update's ask is followed too):

1. For each pending drain in `auto.json` (§5.1): read the ask's answer with `TypedApproval` for
   each of the two yes choices.
   - No typed yes yet: nothing. After `updates.max_wait` (7 days) unanswered, the updater closes
     the ask and tells master once: "<p>: old holder <build> still has N agents; agentbus holder
     drain <p>".
   - `No`: drop the record. Nothing more is said.
   - A yes: run the child `<bindir>/agentbus holder drain <p> --approved <ask id>`, bounded by
     `updates.drain_timeout` (10 min), with the updater's environment (no agent identity).
2. The child's exit:
   - `0`: drop the record; tell master once (§6);
   - `3` (agents skipped): keep it, try again next tick;
   - `1`: keep it; after 3 failures in a row, drop it and tell master once, waking, with the
     drain's last error line.
3. `updates.drain_retry_for` past since the yes: drop it, tell master once with the agents still
   on the old build and the manual command.

A drain is **not** bound to the update window. It moves only idle agents (`skipWhy`), and a moved
agent resumes its session, so it is safe in the day; and the person's yes may come at 09:00.

### 5.1 The record

`auto.json` gains `drains`, keyed by project: `{ask, qid, tag, build, asked_at, yes_at, choice,
fails}`. It is a convenience, never the gate: a forged or stale record only makes the updater run
a drain that `--approved` then refuses (§5.2).

### 5.2 The gate: `holder drain --approved <ask id>`

A new flag on the existing command. With it, before anything is moved:
- the agent-identity refusal stands, unchanged (the updater has none);
- the ask must be the project's, from `updater`, and its qid must equal the one recomputed from
  the project, `holder.BuildID()` and the tag the ask records;
- `TypedApproval(ask, qid, "Yes")` or `TypedApproval(ask, qid, "Yes, also agents with background
  work")` must return an entry. The second sets `IgnoreBackground`; the first never does;
- any failed read refuses: "holder drain: no typed yes for this drain (<why>)". Exit 2.

Without `--approved`, the command is the person's, as today. `--ignore-background` given beside
`--approved` is refused: the choice comes only from the typed answer.

## 6. Agents with background work

- **`Yes`:** an agent whose background work is running is skipped and retried each tick; it moves
  once that work ends. An agent whose background work is **unknown** is skipped every time.
  Today that is every Codex, Grok, Kimi and agy agent (`holder drain`'s help,
  `cmd/agentbus/commands.go:666`). So with `Yes`, those agents stay on the old holder, the old
  holder stays, and the report at the end of the retry period names them: "reviewer-codex: its
  background work is unknown; agentbus holder drain <p> --ignore-background, or answer the next
  drain with the second option".
- **`Yes, also agents with background work`:** they are moved when otherwise idle. The reload
  closes the old terminal and its program, so a background shell the agent started there ends.
  The agent's session resumes; the work that shell was doing is not resumed.
- No other rule changes: working, blocked, a person active, a typed line not sent, still skip
  under both choices.

## 7. What it never does

- Drain without a typed yes for this project, this build and this tag.
- Force a working, blocked or person-active agent, under any choice.
- Drain a project whose dispatcher runs the old build.
- Restart a holder, start one, or touch a project's services (the drain's own `service gc` after
  a complete drain is the only removal, as today).
- Wake anyone for a success.

## 8. What master hears

One `report` from `updater`, to the project's escalation target, as quiet-update-auto §4.6:

| Event | Wake |
|---|---|
| Drained: N agents moved to <build>, the old holder removed | no |
| Retry period over: the agents left, each with why, and the manual command | no |
| Three failures in a row: the last error line | yes |
| Ask unanswered for `updates.max_wait`: closed, with the manual command | no |

Each once per ask (`told`, as §4.5 of quiet-update-auto).

## 9. Settings (`config/keys.go`)

| Key | Default | Who |
|---|---|---|
| `updates.drain` | `ask` | the person (`PersonOnly`): `ask` opens the ask after an install; `off` never does |
| `updates.drain_retry_for` | `72h` | the person |
| `updates.drain_timeout` | `10m` | the person |

## 10. Build steps, tests, the check

One PR.

- **The work:**
  - `bus.UpdaterSender`, reserved (`rolecfg`, `askcmd.go`, the reply target in `bus/asks.go`);
  - `update`: the ask at the end of an installing pass (automatic and manual), the `drains`
    record, the tick step of §5, the reports of §8;
  - `holder drain --approved`, with the qid recomputation and the two choices;
  - the three settings.
- **Tests:**
  - `TestDrainAskOpened`: an install that restarted p's dispatcher, with old terminals, opens one
    ask from `updater` with the qid of §3; none for a project left on the old build, none for a
    project with no old terminal; `updates.drain = off` opens none;
  - `TestDrainApproved`: `--approved` with no answer, `No`, an answer by `updater` itself, an
    untyped answer, or a qid from another build is refused, exit 2, nothing moved; a typed `Yes`
    drains without `IgnoreBackground`; the second option drains with it; `--approved` with
    `--ignore-background` is refused; an agent shell is refused with `--approved` too;
  - `TestUpdaterDrainTick`: exit 3 keeps the record and retries next tick; exit 0 reports once;
    three exit 1 report once, waking; the retry period ends with the leftover report; an ask
    unanswered past `max_wait` is closed and reported once; the step runs outside the window and
    with `updates.auto = notify`;
  - `TestUpdaterSenderReserved`: a role named `updater` is refused; `agentbus ask` as `updater`
    is refused;
  - a newer install replaces the open ask, and a yes to the old one drains nothing.
- **The check** (the plan task's acceptance line): `agentbus run --cap -- go test ./update/
  ./holderdrain/ ./cmd/agentbus/ ./bus/ ./rolecfg/ -run
  'TestDrainAskOpened|TestDrainApproved|TestUpdaterDrainTick|TestUpdaterSenderReserved' -count=1
  -timeout 10m`.

## 11. Out of scope

- Draining for a project left on the old build (it is drained after its own next update).
- Learning a Codex, Grok, Kimi or agy agent's background work (it stays unknown).
- A drain across hosts.

## 12. Questions for the person (one ask, in French)

1. **Agents whose background work is unknown** (today every Codex, Grok, Kimi, agy): the ask
   offers `Yes` (they stay, named in the report) as recommended, and the second option to move
   them anyway; or `Yes` moves them too, with no second option.
2. **How long a yes keeps retrying:** 72 h (recommended); or until the next update.
