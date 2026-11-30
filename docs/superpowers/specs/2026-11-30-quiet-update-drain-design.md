# Quiet update, step 3: the old holder drained after an update, on the person's typed yes

- Status: r3, spec only, for review (subject `quiet-update-drain-spec`). Not built. r1 merged as
  #918.
  - r3, foureyes and reviewer-codex r2: option 2 moves unknown-background agents only, by a new
    `IgnoreUnknownBackground`, never a running one (§3, §4, §5.2, §6); three failures report
    and keep retrying, the yes ending only at a newer install (§5); a citation (§4).
  - r2, the person's answers to ask 1796025142228-0 (§12): Q1 the two yes choices, with "background
    state unknown" named (§4, §6); Q2 **not the recommended option**: a yes holds until a newer
    install supersedes it, with a report after 24 h then daily, and `holder-draining` amber, not red,
    while it retries (§3, §5, §8). Also foureyes' r1 build nits: where "restarted on the target
    build" comes from (§4), the tag never read from text (§5.2), the check line (§10).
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
| Who may run it | The person only. A shell with `AGENT_BUS_AGENT` or `AGENTBUS_TERM_ID` is refused (`holderdrain.go:23`); the relayed form from a terminal is refused the same way (`getenvAs`, `cmd/agentbus/hostrun.go:111`). |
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
     [Yes]  [Yes, also move agents with unknown background work]  [No]
   ```

3. The person types `Yes`. Within 5 minutes the updater runs the drain. Idle agents move;
   busy ones are retried every 5 minutes until moved, for as long as v0.36.0 is the installed
   build.
4. Master gets one report: "holder drain: 5 agents moved to v0.36.0, old holder v0.35.2
   removed". Or, if some are still on the old holder 24 hours after the yes, a report naming
   them with the command to finish by hand, then one a day while any remain.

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

It covers **repeated tries** of that drain, every 5 minutes, idle agents only, until one of these
ends it (Q2, the person's choice):
- the drain exits 0 (every old terminal moved and the old holder gone);
- a newer install for the project supersedes the target build: the yes is void, and that
  install's own ask is the new prompt.

There is no time limit. Agents still on the old holder are reported after 24 hours, then daily
(§8), and keep `holder-draining` amber (§5.3).

It covers **moving agents whose background state is unknown only when the choice typed is the
second option** (`IgnoreUnknownBackground`, §5.2). No choice moves an agent whose background work
is known to be running: that one is retried until its work ends. `--ignore-background`, which
moves both, is never set by an approval: it stays the person's flag, typed by hand.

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
  - **"Restarted on the target build"** is the install's own per-project outcome: for
    `update --auto`, the pass's list of projects it restarted green (the `acted` outcomes of
    `InstallPass`, `update/auto.go:372`), not those it left in work (`ProjectWork` with its `Why`,
    `update/auto.go:71`); for a manual `agentbus update`, the projects `update.Run` restarted
    green (`restarted`, built in `update.Run` at `update/run.go:213` and returned at `:283`; the
    projects not restarted are its lines at `:285-291`). A project the pass could not judge, or whose restart it did not
    record as green, counts as **not** restarted: no ask (fail closed).
- **One open ask per project:** the sender's one slot (`bus.Ask`). An ask still open from an
  earlier install is replaced (`replaces`); its question id differs, so the old answer cannot
  carry over.
- **The ask:** one question, in English (busmon's text), header "Drain", the title above, and a
  context of at most 2000 characters: the agents on old builds, each with its build, and the skip
  rules in one sentence. Three options:
  1. `Yes` (recommended): idle agents move whose background state is known and idle; an agent
     with background work running is retried; one whose background state is unknown stays;
  2. `Yes, also move agents with unknown background work` (50 characters, under the label limit of 60,
     `bus/asks.go:137`): the same, and agents whose background state is unknown move too
     (`IgnoreUnknownBackground`, §5.2); an agent whose background work is running is still
     retried, never moved. Its description (at most 300
     characters, `askMaxDescription`) names the agents whose state is unknown, "and N more" past
     the limit, and warns: "their background shells are killed when they move";
  3. `No`.
  An agent left on the old holder by a plain `Yes` because its state is unknown is offered again
  by the next prompt: the next install's ask names it in option 2 (the person's "offer the move
  again on the next prompt").
- busmon needs no new key: the ask is answered like any ask (For you, `!`), with the typed
  answer it already records.

## 5. Who runs it, and when

The updater's loop (quiet-update-auto §4.1) gains one step, **before** its window test, at every
tick, whatever `updates.auto` says (a manual update's ask is followed too):

1. For each pending drain in `auto.json` (§5.1): read the ask's answer with `TypedApproval` for
   each of the two yes choices.
   - No typed yes yet: nothing; the ask stays open until a newer install replaces it. After
     `updates.max_wait` (7 days) unanswered, the updater tells master once: "<p>: old holder
     <build> still has N agents; drain ask <id> unanswered".
   - `No`: drop the record. Nothing more is said.
   - A yes: run the child `<bindir>/agentbus holder drain <p> --approved <ask id>`, bounded by
     `updates.drain_timeout` (10 min), with the updater's environment (no agent identity).
2. The child's exit:
   - `0`: drop the record; tell master once (§6);
   - `3` (agents skipped): keep it, try again next tick. The drain's own skip lines name each
     agent and why; the updater keeps the last ones in the record for the reports;
   - `1`: keep it and try again next tick. At the third failure in a row, tell master once,
     waking, with the drain's last error line; the tries go on, and while they keep failing the
     daily report (step 3) carries the last error. A success resets the count. Only a newer
     install ends the record (step 4): the person's yes holds until then (Q2).
3. **Agents left:** 24 hours after the yes with agents still on the old holder, tell master the
   agents and why, and the manual command; then once a day while any remain. The record is
   kept: the tries go on.
4. **A newer install** for the project drops the record before its own ask is opened.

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
  the project, `holder.BuildID()` and **the running binary's own release tag**
  (`buildinfo.Version`, `buildinfo/buildinfo.go:12`). The child is `<bindir>/agentbus`, the
  binary that install put there, so its version is the tag the ask was opened for. Nothing is
  parsed from the ask's title, context or wording (`AskDef` has no tag field,
  `bus/asks.go:71`), so an edit of the text cannot touch the gate. A developer build
  (`Version = "dev"`) is refused: "holder drain --approved: a release build only";
- `TypedApproval(ask, qid, "Yes")` or `TypedApproval(ask, qid, "Yes, also move agents with
  unknown background work")` must return an entry. The second sets the drain's new
  `Deps.IgnoreUnknownBackground`; the first sets nothing. Neither sets `IgnoreBackground`.
- **`IgnoreUnknownBackground`** is a new field of `holderdrain.Deps`, with no command-line flag:
  in `skipWhy` (`holderdrain/drain.go:155-160`) it skips only the `in.Background == nil`
  (unknown) case; `in.BackgroundSkip() != ""` (running) still returns its reason. Today's
  `case d.IgnoreBackground:`, which bypasses both, is unchanged and stays the person's
  `--ignore-background`;
- any failed read refuses: "holder drain: no typed yes for this drain (<why>)". Exit 2.

Without `--approved`, the command is the person's, as today. `--ignore-background` given beside
`--approved` is refused: the choice comes only from the typed answer.

### 5.3 The health check stays amber

`holder-draining` (`health.EvaluateHolderDraining`, `health/holder.go:246`, run by the
dispatcher, `internal/dispatchsvc/healthchecks.go:98`) warns today while an older build holds
terminals, and fails past `limits.holder_drain_stale_after` (6 h). With a drain approved and
retrying, it stays **warn** (amber) past that limit, until every agent has moved:
- the dispatcher reads, read-only, the newest ask from `updater` in `{p}:asks`, recomputes the
  qid from the project, its own `holder.BuildID()` and `buildinfo.Version` (the restarted
  dispatcher runs the target binary), and calls `TypedApproval` on it;
- a typed yes found: the outcome is warn, and the detail names the agents left (`held`, as
  today), each with its reason from the dispatcher's own look at the terminal
  (`HostRuntime.Inspect`, the one the drain uses): "working", "background running", or
  **"background state unknown"**, never "busy" for the last;
- no typed yes (no ask, `No`, unanswered, or any read failing): today's rule, fail past the
  limit. A failed read never turns red into amber.

## 6. Agents with background work

- **`Yes`:** an agent whose background work is running is skipped and retried each tick; it moves
  once that work ends. An agent whose background work is **unknown** is skipped every time.
  Today that is every Codex, Grok, Kimi and agy agent (`holder drain`'s help,
  `cmd/agentbus/commands.go:666`). So with `Yes`, those agents stay on the old holder, the old
  holder stays, and the 24-hour and daily reports name them, labelled "background state
  unknown" (not "busy"): "reviewer-codex: background state unknown; agentbus holder drain <p>
  --ignore-background, or the second option at the next prompt".
- **`Yes, also move agents with unknown background work`:** agents whose background state is
  unknown are moved when otherwise idle. The reload closes the old terminal and its program, so
  a background shell the agent started there ends. The agent's session resumes; the work that
  shell was doing is not resumed. **An agent whose background work is known to be running is
  not moved under this choice either**: it is retried until that work ends, as under `Yes`.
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
| Agents left 24 h after the yes, then daily while any remain: each with its reason ("background state unknown" for those), and the manual command | no |
| Three failures in a row: the last error line; the tries go on | yes |
| Ask unanswered for `updates.max_wait`: the ask id and the manual command (the ask stays open) | no |

Each once per ask (`told`, as §4.5 of quiet-update-auto), except the daily report, once per day.

## 9. Settings (`config/keys.go`)

| Key | Default | Who |
|---|---|---|
| `updates.drain` | `ask` | the person (`PersonOnly`): `ask` opens the ask after an install; `off` never does |
| `updates.drain_timeout` | `10m` | the person |

## 10. Build steps, tests, the check

One PR.

- **The work:**
  - `bus.UpdaterSender`, reserved (`rolecfg`, `askcmd.go`, the reply target in `bus/asks.go`);
  - `update`: the ask at the end of an installing pass (automatic and manual), the `drains`
    record, the tick step of §5, the reports of §8;
  - `holder drain --approved`, with the qid recomputation and the two choices;
  - the two settings;
  - `holder-draining`'s amber while an approved drain retries (§5.3).
- **Tests:**
  - `TestDrainAskOpened`: an install that restarted p's dispatcher, with old terminals, opens one
    ask from `updater` with the qid of §3; none for a project left on the old build, none for a
    project with no old terminal; `updates.drain = off` opens none;
  - `TestDrainApproved`: `--approved` with no answer, `No`, an answer by `updater` itself, an
    untyped answer, or a qid from another build is refused, exit 2, nothing moved; a typed `Yes`
    drains with neither switch; the second option drains with `IgnoreUnknownBackground` and
    never `IgnoreBackground`: an agent with unknown background moves, **an agent whose
    background work is running is skipped** under both choices; `--approved` with
    `--ignore-background` is refused; an agent shell is refused with `--approved` too;
  - `TestUpdaterDrainTick`: exit 3 keeps the record and retries next tick; exit 0 reports once;
    three exit 1 in a row report once, waking, and the record is kept and retried (a fourth
    tick runs the drain again; a success resets the count); agents left 24 h after the yes are reported, then once a
    day, and the tries go on; a newer install drops the record; an ask unanswered past
    `max_wait` is reported once and stays open; the step runs outside the window and with
    `updates.auto = notify`;
  - `TestHolderDrainingApproved`: past the stale limit, an approved drain keeps the outcome warn,
    naming "background state unknown"; with no yes, or a failed ask read, it fails as today;
  - `TestDrainRestartedOnly`: an install that left p in work, or did not judge it, opens no ask;
  - `TestDrainApprovedTag`: the qid uses `buildinfo.Version`; a `dev` build is refused; an ask
    whose title or context is edited still approves (nothing is parsed from text);
  - `TestUpdaterSenderReserved`: a role named `updater` is refused; `agentbus ask` as `updater`
    is refused;
  - a newer install replaces the open ask, and a yes to the old one drains nothing.
- **The check** (the plan task's acceptance line): `agentbus run --cap -- go test ./update/
  ./holderdrain/ ./cmd/agentbus/ ./bus/ ./rolecfg/ ./health/ -v -run
  'TestDrainAskOpened|TestDrainApproved|TestUpdaterDrainTick|TestUpdaterSenderReserved|TestHolderDrainingApproved|TestDrainRestartedOnly'
  -count=1 -timeout 10m`, and at least one `--- PASS` of each name in its output (a pattern that
  matches nothing passes silently). `TestDrainApprovedTag` is matched by `TestDrainApproved`.

## 11. Out of scope

- Draining for a project left on the old build (it is drained after its own next update).
- Learning a Codex, Grok, Kimi or agy agent's background work (it stays unknown).
- A drain across hosts.

## 12. Questions for the person (one ask, in French)

1. **Agents whose background work is unknown** (today every Codex, Grok, Kimi, agy): the ask
   offers `Yes` (they stay, named in the report) as recommended, and the second option to move
   them anyway; or `Yes` moves them too, with no second option.
2. **How long a yes keeps retrying:** 72 h (recommended); or until the next update.

### 12.1 The person's answers (ask 1796025142228-0, typed, 2026-11-30)

1. **Q1, option 1, two yes choices.** A plain `Yes` moves only agents whose background state is
   known and idle. Agents whose state is unknown stay on the old holder, named in the report,
   labelled "background state unknown" (not "busy"). The second choice, "Yes, also move agents
   with unknown background work", names them and warns that their background shells are killed.
   Agents left keep the health check amber until moved, and are offered again at the next
   prompt (§4, §5.3, §6).
2. **Q2, option 2, not the recommended one.** The yes is bound to the target version and holds
   until a newer install supersedes it (then void, and a new prompt). Tries every 5 minutes, idle
   agents only. Master gets the agents left and the manual command after 24 h, then daily; the
   health check stays amber until all moved (§3, §5, §8). `updates.drain_retry_for` is gone.
