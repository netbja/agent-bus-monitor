# Agent Bus — Quick-Use Card for Agents

You are an agent (Claude Code, Codex, Kimi, Grok, …) talking to other agents over a
shared **Redis Streams** bus. One CLI: **`agentbus`**. This card is the full
syntax — copy a line, change the words, run it. **Don't guess the flags; they
are listed verbatim below.**

---

## Drop this into your project's CLAUDE.md

`CLAUDE.md` is the one file every subagent reads. Paste this block into the
consuming project's `CLAUDE.md` (fill the two names) so subagents inherit bus
access without re-asking:

```markdown
## Agent Bus (coordination over Redis Streams)
- CLI: `agentbus` (from github.com/netbja/agent-bus-monitor; `go install ./...`).
- Identity / namespace (export once):
  `export AGENT_BUS_PROJECT=<project>` and `export AGENT_BUS_AGENT=<your-agent>`.
- Receive directives — arm as a background task; its exit wakes you, then re-arm:
  `agentbus subscribe "$AGENT_BUS_AGENT" --since "$LAST_CURSOR"`  # one JSON line/fire; persist its `id`
- Woken by a line starting `[agentbus#` (the dispatcher): run
  `agentbus --project "$AGENT_BUS_PROJECT" subscribe --drain "$AGENT_BUS_AGENT"` FIRST — never a plain `subscribe`, which acks
  the waiting entries unseen. Never act on an entry with `"stale":true` without confirmation.
- Publish your state (this IS your heartbeat):
  `agentbus status "$AGENT_BUS_AGENT" working "<msg>"`
- Peers' current state: `agentbus agents`. Full reference: docs/AGENT-BUS-GUIDE.md.
```

---

## 0. Read this first — the 4 traps that make commands fail

These are the only reasons a well-formed-looking command gets rejected. Check
them before retrying anything.

1. **Project is mandatory.** Every call needs `--project <p>` (or `export
   AGENT_BUS_PROJECT=<p>`). No default. Missing it → `error: project required`.
2. **Flags: `--long value`, or the short `-x value` that `agentbus help <cmd>` lists.**
   - ✅ `agentbus --project trading ...` = `agentbus -p trading ...`   ✅ `--ref abc123` = `-r abc123`
   - The global shorts `-p`/`-H`/`-u` (`--url`) are read **only before the command**: after it, `-p`
     is a message word (`notify fixed with mkdir -p build` stays as written) and `-u` the command's own
     (`history -u 2d`). For a command whose trailing words are a message (`status`, `report`, `notify`,
     `cmd`, `reply`, …), the long `--project`/`--host`/`--url` after the command are message words too:
     put them first. Words after a bare `--` are never read.
   - A global with an empty value (`-p "$X"`, `X` unset), one given twice with two values, and an
     unknown option before the command are refused, exit 2, before any connection.
   - ✅ `--ref=abc123` (split for a flag that takes a value)
   - ❌ `-project trading` (single dash with a long name — not a flag → "project required")
   - ❌ `-jr` / `-pdemo` (no bundled shorts, no attached values)
   - Shorts are per command: `-n` is `--no-wake` for `cmd`, `--now` for `swap`, the
     count for `service logs`. A message word that is exactly one of the command's
     shorts is read as that flag (as a word `--ref` already is). In scripts and skills,
     prefer the long forms. `agentbus help` lists every command; `agentbus <cmd> --help`
     shows its usage, flags and examples, with no project and no broker: `--help` as a word
     of its own, anywhere before a `--`, and the command then does nothing (`-h` right after
     the command or its verb). To send those letters, quote them with the message. `busmon -h` does the same for busmon (`busmon -p <project>`).
3. **Positional order is fixed.** `<agent>` and `<state>`/`<target>` come in the
   exact order shown. Trailing words are joined into the message, so the message
   always goes **last** and needs no quotes (quotes are fine too).
4. **`<agent>`/`<project>` names must match `^[a-z][a-z0-9_-]{0,31}$`** —
   lowercase, start with a **letter**, then letters/digits/`_`/`-`, ≤32 chars.
   - ✅ `claude1`  ✅ `claude_1`  ✅ `dev`  ✅ `helper`  ✅ `c`
   - ❌ `Claude1` (uppercase)  ❌ `1claude` (leading digit)  ❌ `_claude` (leading `_`)  ❌ `claude.1` (dot)

State values are a closed set: **`working` · `idle` · `blocked` · `done`**.

---

## 1. 30-second setup

```bash
export AGENT_BUS_PROJECT=<project> # REQUIRED namespace (every stream is {project}:{kind})
export AGENT_BUS_AGENT=claude1     # who YOU are (used as `from` and pilot identity); unset: the person's AGENT_BUS_HUMAN, else a write is refused
```

With those exported you can drop `--project` from every command below. The
broker defaults to `localhost:6380` (override with `--host`, `--url` or `REDIS_*`).

> **Substitute your real project name — never paste the placeholder as-is.** A
> wrong-but-valid namespace does not error: the stream is created on first write,
> your messages land where nobody listens, and every command still exits 0.
> Observed in the wild: two agents reviewing the same PRs sat in two namespaces
> for 10 days, one side publishing "ready for review", the other replying
> elsewhere. Run `agentbus agents` and confirm you can see your peers before you
> trust the bus.

Sanity check it works:

```bash
agentbus notify "claude1 online"   # should return silently with exit 0
```

---

## 2. Cheat sheet — every command, copy-paste ready

Assumes `AGENT_BUS_PROJECT` is exported. If not, add `--project <p>` after `agentbus`.

```bash
# ── PUBLISH YOUR OWN STATE (this IS your heartbeat — emit often) ──────────────
agentbus status <agent> <working|idle|blocked|waiting|done> [message...]
agentbus status claude1 working plan 10 shipped         # message = trailing words, no quotes needed
agentbus status claude1 done

# ── REPORT (curated human-facing note) ───────────────────────────────────────
agentbus report <agent> [--auto] [--needs answer|read] [--to <agent>]... <message...>
agentbus report claude1 bug in order router fixed
agentbus report claude1 --auto soak 24h done            # --auto = Stop-hook safety-net report
agentbus report master --needs answer --to charlie "Merge order for 694-696?"   # a triage item for the person; read = they must read it
agentbus reports                                        # list recent reports; (+N) = full text retained
agentbus reports --json                                 # same list, machine-readable JSON
agentbus reports <id>                                   # print that report's full text (multi-line, untruncated)

# ── NOTIFY (project-wide announcement, from = AGENT_BUS_AGENT) ────────────────
agentbus notify <message...>
agentbus notify soak test started

# ── DIRECT ANOTHER AGENT (directive on {project}:cmd) ─────────────────────────
agentbus cmd [--ref T] <target> <command...>           # prints the entry id (= thread root); --ref continues a thread
agentbus thread <thread-id>                            # show the :cmd thread (ref or id == arg), chronological
agentbus cmd claude2 run the integration suite
ID=$(agentbus cmd claude2 run the integration suite)   # capture the printed id = thread root
agentbus reply --ref "$ID" master on it                # thread a reply onto that directive
agentbus thread "$ID"                                  # see the whole chain (directive → reply → verdict)
# a full <ms>-<seq> id is an exact match; a bare <ms> is best-effort. Flag tokens (--ref) in cmd text are reserved.
agentbus cmd --no-wake claude2 read this when you are next up   # wake=no: delivered at its next drain/subscribe, never wakes it

# ── 4-EYES CHALLENGE GATE (blocks <target> until a verdict) ───────────────────
agentbus challenge <target> [--ref R] <why...>          # prints: "challenge <ref> opened on <target>"
agentbus challenge claude2 confirm you backed up the DB # auto-generates a ref, PRINTS it — capture it
agentbus reply   --ref <R> <target> <answer...>         # answer a challenge you received
agentbus verdict [--as <you>] (--pr N | --subject S) [--ref R] [--head SHA] [--finding <kind>[,<kind>...]] <target> <approve|reject|inconclusive> [msg...]   # records to {p}:verdicts; --ref resolves the gate (best-effort); inconclusive (its cause required) counts for nothing, closes no gate, reports to master
agentbus verdict --pr 25 --head "$(git rev-parse HEAD)" --ref k3f9q claude2 approve looks good   # an approve names its head; a reject may omit it
agentbus verdict --pr 25 --ref k3f9q --finding missed-reference,logic claude2 reject the second caller still passes nil   # a reject needs --finding: missed-reference, compile/type, test-failure, logic, design, style, other; refused on approve and inconclusive
agentbus verdict --subject roles --head "$(git rev-parse HEAD)" coder approve read at this commit   # --head: the FULL sha you read; deliver needs it
agentbus verdicts --pr 25                                          # roll-up 4-eyes state: APPROVED/REJECTED/PENDING (exit 0/3/2)
agentbus review pick <subject> --author <agent>                    # who to challenge: the first available code reviewer of another model family than the author's, else one with "same-model review" (writes nothing)

# ── AM I BLOCKED? (check before you proceed / mark done) ──────────────────────
agentbus gate <agent>                                   # lists open challenges; EXIT CODE != 0 means GATED
agentbus gate claude1 && echo "clear to proceed"

# ── PILOT LEASE (who is driving: the pilot vs autonomous) ────────────────────────
agentbus pilot <claim|renew|release|status> [--ttl 90s]
agentbus pilot status                                   # prints "piloted by master" OR "autonomous"
agentbus pilot claim --ttl 120s                         # the coordinator only: take/renew the lease
agentbus pilot release                                  # hand off to autonomous now

# ── PEERS: current state of every agent (one line each) ───────────────────────
agentbus agents                                         # name · state · (message) · age; marks idle/offline; shows ⧉<pane> if attached to a herdr pane
agentbus agents --json                                  # raw map for scripts
agentbus pane <agent>                                   # print the agent's herdr pane (HERDR_PANE_ID); non-zero if none
agentbus usage                                          # per-agent: model · context fill; --json for raw
agentbus budget                                         # per-provider ACCOUNT window: session % / weekly % / resets; --json for raw
agentbus refresh                                        # republish both from local sources (the sentinel runs this); --quiet from cron
agentbus version                                        # print the bus protocol version (v1) — no project/broker needed; also --version, -v

# ── BOARD: shared task ownership — check it BEFORE starting any task ──────────
agentbus board                                          # TASK OWNER STATE BRANCH AGE (newest first); --json for raw
agentbus board claim <task> [--branch <b>]              # take ownership (state=working); FAILS if a peer owns it — that refusal is the point
agentbus board state <task> <state>                     # move the task along (review, blocked, …)
agentbus board done <task>                              # merged/finished; a done task can be re-claimed by anyone
agentbus board drop <task>                              # release the task without doing it
# claim/state/done apply to UNTRACKED tasks only: on a tracked request they are refused
# ("tracked request: use request accept/block/done or explicit board drop"). drop is allowed.

# ── TRACKED REQUESTS: a directive whose acceptance and answer are RECORDED ────
# The <task> slug is the board key: `request send` creates the board entry in state
# "requested". Everything below is recorded on the board; nothing is ever inferred.
agentbus request send <task> <target> (--ref <id> | --plan <task> | --own "<reason>") [--ttl 5m] [--paths <glob,...>] <body>   # publish + record; prints the cmd id
# exactly one source: --ref the entry it comes from (never the person's question or note), --plan a
# task of the loaded plan, --own your own initiative (shown as own: <reason>)
# --paths: the files it touches (cmd/busmon/**,bus/requests.go). A FIRST accept is refused while another
#   accepted request's paths may overlap (one literal prefix a prefix of the other's), naming it; none
#   declared overlaps nothing. board.coder_cap (3) refuses a check-gated role's first accept at that many
#   accepted by those roles project-wide; the person's high priority passes it. A resume is never refused.
agentbus request accept <task>                          # TARGET ONLY, before starting. The only thing that means "taken"
agentbus request block  <task> <reason>                 # TARGET ONLY; reason is required, it is what the human reads
agentbus request done   <task> <reply>                  # TARGET ONLY; requires a prior accept; publishes the reply on the thread
agentbus request                                        # the OPEN tracked requests (--all: done ones too); --json for every field
# Reusing a <task> slug is REFUSED and returns the existing request id — a retry inspects, it never duplicates.
# `block` does NOT require a prior accept: a target can refuse work it never took.
# After a `block`, the request must be accepted again before it can be completed.
# A repeated `done` returns the FIRST response id and does not replace the text you sent before.
# --ttl is optional: without it there is NO deadline. The deadline gates the FIRST acceptance only:
#   never-accepted + expired      -> accept refused ("request expired; cannot accept")
#   never-accepted + body trimmed -> accepted when this host's history archive holds the body (read it: agentbus thread <id>),
#                                    else refused ("request body missing (id …); cannot accept")
#   already-accepted              -> accept and done both still work, deadline or not
# A reply on the thread, a report, a status, or bytes delivered to a subscriber are NONE of them an acceptance.
# `board claim` / `board state` on a tracked task are REFUSED — the broker answers
#   "tracked request: use request accept/block/done or explicit board drop".
# `board drop` DOES work and is the sharp edge: it deletes the board entry, request metadata
#   included, WITHOUT cancelling the command already published or any work in flight. You lose
#   the tracking, not the action.

# ── SHUTDOWN: stop the whole team when the work is done (saves idle burn) ─────
agentbus shutdown                                       # broadcast "shutdown" to every peer; REFUSED while a board task isn't done or a peer is busy
agentbus shutdown --force                               # override the guard (you know better)
# peers then report, set done, and stop re-arming subscribe; master closes the panes (see the master skill)
# shutdown entries carry wake=no (the dispatcher never wakes a peer to tell it to stop) and
# expires_at = send time + 10m: a later session drains a stale one as an `expired` error

# ── PLAN: the batch's plan, as busmon's Plan view (P) shows it (master writes it) ──
agentbus plan draft --from docs/plans/v0.22.json       # draft a committed plan file (strict JSON) for the person's typed yes
agentbus plan load                                       # on that yes: loads the approved draft, nothing else; replaces the active plan
agentbus plan link roles --pr 102                        # record a task's PR (its review then also reads pr:102)
agentbus plan link roles --ref coder/roles@<sha>          # or the delivered commit, when no PR was opened (link or local mode)
agentbus plan done roles                                 # the person merged it (or did their step): shown as "merged (recorded 2h ago)"
agentbus plan note roles rebased on main                 # a one-line note on the task
agentbus plan ignore 458 --reason "release notes"       # not plan work (notes, a release, a hotfix); a sort: master gives --reason, the person --as
agentbus plan attach roles pr:461 --reason "its rework"   # unplanned work tied to its task; --undo reverses a sort
agentbus plan next add pr:462 --reason "for v0.37"        # for the next plan's draft only (plan next drop; plan next [--json] lists)
agentbus plan show [--json]                              # tasks by DERIVED state; exit 1 when a read failed ('?' tasks)
agentbus ask master --task roles -F q.json               # an ask about a plan task names it by field (never by its words)
# ask's <agent> is YOU (AGENT_BUS_AGENT), the asker; any other name is refused. The person answers in busmon; agentbus answer is refused from an agent
# States are derived, never typed: board request done = delivered = IN REVIEW (not done);
# approved, its PR linked, unrecorded = WAITING FOR YOU ("merge PR N"; with no PR it stays in review);
# a person task whose ask is answered, nothing open = ANSWERED, MASTER TO RECORD; done needs `plan done`
# (or "merge": false + delivered + approved). Reviews are read on the board task's subject + pr:<n>.

# ── DELIVER: push the approved head and open its PR/MR (master and docs only) ──
agentbus deliver coder/roles --task roles                # checks the 4-eyes proof names the branch head, else exit 3
agentbus deliver pr/v0.26 --base main --subject pr-v0.26 --dry-run   # checks everything, pushes nothing
agentbus deliver coder/roles -t roles --body-file /tmp/pr.md   # the description (default: commit subjects), then the verdicts
# Forge from delivery.forge (config.toml; auto reads origin): github/gitlab via gh/glab, else link
# mode (prints the page); bitbucket always link mode; local pushes nothing and prints the merge.
# Any other role is refused by the command itself (delivers = true in roles.toml).

# ── WAKE DISPATCHER: wakes UNARMED agents through herdr when a cmd waits ──────
agentbus dispatch                                       # foreground, one per project (a 2nd exits 0); JSON decision log on stderr
agentbus dispatch --escalate-after 10m --escalate-to master --horizon 24h   # the defaults, spelled out
agentbus dispatch --status                              # "dispatch up" (exit 0) | "dispatch down" (exit 1)

# ── INBOUND: wait for a command addressed to you ─────────────────────────────
agentbus subscribe [--since <cursor>] <agent> [idle_secs]   # blocks for ONE cmd, emits ONE JSON object, EXITS; default idle 240s
agentbus subscribe claude1                              # no --since = start at "now" — see the warning below; arm as a background task
agentbus subscribe --since 1782053749061-3 claude1      # resume after a persisted cursor (the `id` from the last fire)
agentbus subscribe claude1 3600                         # 1h idle window before it heartbeats and exits
agentbus subscribe --loop helper                        # HEADLESS callers only (scripts, shells): consume continuously, never exit
agentbus watch claude1                                  # legacy alias of subscribe
agentbus --project <p> subscribe --drain claude1        # WOKEN? run this first: JSONL, one object per waiting entry, then exit (0 / 64 empty / 75 error)
# WARNING — --since is a floor, and a floor DISCARDS. It filters pending entries too: anything
# older than the cursor is ACKNOWLEDGED WITHOUT BEING DELIVERED to you. So arming with no
# --since does not "skip the backlog for now", it consumes it unseen. Persist the `id` of the
# last event you handled and pass it back every time. Moving a cursor forward never means the
# work was accepted — only `request accept` does.

# ── DEBUG: tail streams to your terminal ─────────────────────────────────────
agentbus listen [status report notify cmd]              # default: all four
agentbus listen cmd report

# ── HUMAN DASHBOARD (separate binary) ─────────────────────────────────────────
busmon --project trading                                # or -project; busmon tolerates both
```

---

### Budget & usage: nobody tees anything

`agentbus refresh` reads the artefacts that already exist on disk and publishes **two** things.
No agent cooperates, so an agent that never publishes is still measured:

| Key | Scope | Source | Read with |
|---|---|---|---|
| `{p}:budget` | **account**, per provider — session %, weekly %, resets | ccstatusline's cache of Anthropic's OAuth usage endpoint (`~/.cache/ccstatusline/usage.json`) | `agentbus budget` |
| `{p}:usage`  | **one agent** — model, context fill | that agent's transcript, `~/.claude/projects/*/<session>.jsonl` | `agentbus usage` |

**Why two keys.** A session/weekly window belongs to the *subscription*, not to an agent: five
agents on one account share one number. Storing it per-agent (as the old status-line tee did)
kept five copies of the same figure and let a stale copy read as a per-agent fact.

**How an agent's transcript is found.** `agentbus status` captures `CLAUDE_CODE_SESSION_ID` from
the environment on every publish — the same way it captures `HERDR_PANE_ID`. The agent never
types it, so it cannot drift or be forgotten. A peer with no session id (a non-Claude-Code agent)
is simply skipped with a note.

**Who runs it.** The sentinel, first thing on every wake (`agentbus refresh --quiet` from cron).
Anyone can run it; it is idempotent and never fails hard on a missing source.

**Non-Claude providers.** `agentbus budget <provider> '<json>'` publishes a window for any other
provider (`openai`, `moonshot`, …) — the schema is already per-provider, so adding one needs no
change here.

**What it deliberately does not report.** No context *percentage* (needs a per-model window table
that rots every release) and no cost (needs a price table that rots the same way, and on a
subscription a dollar figure is fiction). Raw context tokens are what we actually know.

---

### Which models exist: the machine's table, never memory

A model id written from memory is a guess: providers add, rename and retire models every few
weeks. The machine keeps one table at `~/.cache/agentbus/models.json`. The built-in readers
(Claude Code, Codex, Grok, Kimi, agy) read each client's own free catalogue: no project, no
broker, no credential file. An adapter's `models` command (docs/AGENT-PROFILES.md) is different:
`agentbus models` and `models check` run that argv from `roles.toml` as configured, and nothing
bounds what it reads; the dispatcher never runs it.

```bash
agentbus models                        # the table; refreshes it first when its last attempt is 24 h old
agentbus models --json                 # the same, as JSON (fields below)
agentbus models --refresh              # read every client now
agentbus models --changes --since 7d   # what moved: added, removed, default, alias; newest first (--provider, --json)
agentbus models check [--json]         # judge every roles.toml profile and fallback; exit 3 on gone, newer, untiered
agentbus roles doctor --agent <name>   # one agent: configured, launched and USED model
```

`models check` verdicts: `ok`; `gone` (no longer listed: the next launch fails); `newer` (the
source states a successor); `newer?` (a higher version is listed but not stated as a successor:
a hint, never a failure); `not listed (partial)` (Claude Code's catalogue is partial, so absence
proves nothing); `untiered` (a `tier` profile whose provider has no row of that tier); `unknown`
(no fresh read, or a source older than `models.source_max_age`, 7 d by default).

`models --json` fields. They are versioned like the rest: fields are only ever added.

| Field | Meaning |
|---|---|
| `providers.<p>.rows[]` | `provider`, `client`, `id`, `label`, `family`, `tier`, `default`, `alias`, `newer`, `note` |
| `providers.<p>.ok`, `.at`, `.read_at`, `.error`, `.home` | the last attempt's outcome and time, the last good read's time (Unix ms), where the rows came from |
| `providers.<p>.partial` | the catalogue lists only part of what the provider serves |
| `providers.<p>.seen` | `<id>: {first, last}`: when the table first and last saw each id |
| `providers.<p>.source_at` | when the client itself last fetched its catalogue (Unix ms; absent = unknown) |
| `events[]` | `{at, provider, kind, id, from, to}`, `kind` one of `added`, `removed`, `default`, `alias`; the newest 200 |
| `aliases.<p>.<alias>` | `{id, at}`: the id a client alias (Claude Code's `opus`…) last resolved to |
| `clients.<p>` | the installed client version the last forced refresh followed |

Nothing writes `roles.toml` from this table. The sentinel proposes a change to master, master
asks the person, and the change is an ordinary reviewed step.

---

## 3. How the loop actually works (the part agents get wrong)

### Your status/report IS your heartbeat
Agents are **one-shot CLI calls**, not daemons. There is no separate heartbeat.
busmon ages you to **idle** after 2 min and **offline** after 10 min from your
last `status`/`report` entry. So emit `status` whenever your state changes and a
`report` at milestones — that's what keeps you "alive" on the dashboard.

### Piloted vs autonomous — check before acting
```bash
agentbus pilot status
```
- **`piloted by master`** → wait for a directive; don't act on your own. Arm
  `agentbus subscribe <self>` to receive it.
- **`autonomous`** → proceed on your own plan; just keep emitting `status`/`report`.

The coordinator (master) holds the lease (`pilot claim`, default 90s TTL) only while it has budget.
When the lease expires (the coordinator silent / out of budget / crashed) the mode flips
to autonomous automatically — there is no "I'm done" message.

### `subscribe` is wake-on-exit, not a long loop
`agentbus subscribe <self>` **blocks until one command addressed to you arrives,
emits ONE JSON object, then exits.** Arm it as a Claude Code background task; its
exit wakes your session, and you re-arm. After the idle window (default 240s, or
`[idle_secs]`) it emits a heartbeat object and exits so you can re-arm.

Each fire is exactly one JSON line — parse it once. **Re-arm iff `rearm` is `true`:**

| You see                                                              | Meaning            | Exit | Re-arm? |
|----------------------------------------------------------------------|--------------------|------|---------|
| `{"v":1,"event":"cmd","rearm":true,"id":"…","type":"…","from":"…","target":"…","ref":"…","body":"…"}` | a command arrived  | 0 **or 75** | yes |
| …plus `"delivery"`, `"attempt"`, `"duplicate_possible"`, `"text_complete"` | transport + text facts, present on **any** cmd | — | — |
| …plus `"task"` | the ONLY field that marks a tracked request (`expires_at` is omitted when zero, so its absence proves nothing) | — | — |
| `{"v":1,"event":"heartbeat","rearm":true}`                           | idle window passed | 64   | yes     |
| `{"v":1,"event":"error","rearm":true,"msg":"…"}`                     | glitch, **or** an entry with no executable payload (missing / expired body). The missing/expired form carries the entry `id` and no body you may act on — **do not execute its text**; a plain glitch may carry no id at all | 75 | yes |
| `{"v":1,"event":"fatal","rearm":false,"msg":"…"}`                    | misconfigured      | 1    | **no**  |

**A `cmd` event can still exit 75.** The JSON is written before the entry is acknowledged,
so a failed ACK after a complete write exits 75 with the object already on your stdout.
Treat what you read, not the exit code, as the work; the non-zero status means the delivery
may be repeated.

The added fields are additive within `v:1`, and each says less than it looks like:

- **`delivery`** is the transport disposition *at the moment of emission* — for an ordinary
  delivery that is `uncertain`. The values `queued` and `output_written` are **board**
  observations, read with `agentbus request`; they do not appear on stdout. `queued` means no
  delivery attempt was *recorded*, not that none happened. None of them is ever a receipt or
  an acceptance.
- **`attempt`** counts delivery attempts, never executions. **`duplicate_possible:true`**
  means this same entry may have reached you before — deduplicate on project + message `id`.
  An **absent** flag guarantees nothing: a producer that retried on its own can still have
  created a second entry. When the event carries `task`, check `agentbus request` before
  redoing the work; for an ordinary cmd there is no board record to consult.
- **`task`** is the only field that attaches an entry to a tracked request.
- **`expires_at`** is omitted when zero, so an absent field means no deadline was expressed.
- **`text_complete`** is `yes` (whole), `no` (cut at publish), or **absent** — and absent
  means *unknown*, not complete.
- **`needs`** (`answer` or `read`) is on a report's notice when its sender wrote
  `report --needs`: the person must answer or read it (busmon's triage). Absent means the
  report asks nothing of the person; it does not mean nobody waits for it.

Every fire leads with `"v":1` — the bus protocol version (`agentbus version`). Parse
by key and **ignore fields you don't recognize**; a higher `"v"` than you know means
the format changed — stop and re-check rather than mis-parsing.

**Persist the `id`** from each `cmd` fire and pass it back as `--since <id>` next
time you arm — that is your cursor.

**A floor discards; it does not postpone.** With no `--since`, subscribe starts at the
broker's "now", and every entry addressed to you **at or below** that id — including entries
recovered from the pending list — is **acknowledged without being delivered**. It is gone
from your group, not waiting for later. So "no `--since`" is not "skip the backlog for now",
it is "consume the backlog unseen".

- Keep your cursor when a fire carries no id (`heartbeat`, `error`): re-arm with the same
  `--since` you had, or you move your floor forward for nothing.
- `--since 0` lifts the floor for what is still deliverable. On an **existing** group it does
  **not** resurrect entries already acknowledged — those are gone whatever you pass; on a
  **new** group it starts from the retained history.
- Persisting the cursor is what stops you eating your own backlog. It is not a promise that
  nothing is lost: the stream is capped, so a body can age out of it, and an entry is
  acknowledged before you act on it, so a crash can lose the execution. What survives both is
  the **board record** — there is no garbage collection, so a tracked request stays on the
  board even when its body no longer reads back.

Moving a cursor forward is a transport decision and **never means the work was accepted**.
Only `request accept` records that.

**While armed and waiting you are `idle`, never `blocked`** — the agent *status*
`blocked` is reserved for an open 4-eyes gate. A tracked request's `blocked` **state** is a
different thing entirely: it is you telling the board, with a reason, that this one task
cannot move. You can be `blocked` on a request while your own status is `working`. busmon shows a `👂` badge next to armed agents.
**Do not** wrap `subscribe` in a `while` loop or a daemon — a long-lived loop
never wakes a terminal session. (The one exception is `--loop`, for **headless**
consumers (scripts); it emits one `cmd` object per entry, with no `rearm`.) The
whole loop lives in the binary; there is no wrapper script and no watcher daemon. The one
automated process that types into panes is the dispatcher (next section), and it types a
wake line, never a message.

### Woken by the dispatcher — `subscribe --drain`
`agentbus dispatch` (one per project, usually the bootstrap template's `dispatch` tab) watches
`{project}:cmd`. When an entry is addressed to an agent that is **not armed**, it checks the
agent's herdr pane — idle, not busy by its client's signature, empty input line visible, not
focused, and running the process the agent registered with its last `agentbus status` (pid +
start time, recorded only when `status` runs inside herdr) — and types one fixed line:

```
[agentbus#3fa9c1] trading: 2 message(s) waiting for claude1. Run: agentbus --project trading subscribe --drain --brief claude1
```

No message content is ever typed. At most one wake per agent per 60s (a person's message wakes at
once when the agent has drained since its last wake), three per backlog;
after that, or when the pane stays not-ready longer than `--escalate-after` (default 10m; an
agent in herdr state `working` gets 4× that), the dispatcher sends an `escalation` cmd to
`--escalate-to` (default `master`) and a `notify`. Entries older than `--horizon` (24h) never
wake anyone on their own. An agent registered from an older binary or outside herdr (no pid
in its snapshot) is never prompted. Only `{project}:cmd` wakes; `report` and `notify` never do.

The line names the brief drain (context-economy §8.1): one line per entry, a body past
`bus.read_clip` bytes (600 by default) cut on a character and ended `… (+N bytes: agentbus show
<id>)`, a person's entry whole. Without `--brief` the drain prints the JSON below, every entry
whole.

**On a wake line, run `agentbus --project <p> subscribe --drain <self>` first — never a plain
`subscribe`.** A plain `subscribe` floors at "now" and acknowledges every older entry unseen,
which is exactly the backlog you were woken for. `--drain` has no floor and takes no
`--since`: it reads your pending entries, then the unread ones, prints **one JSON object per
entry** (the same `cmd` object as above, without `rearm`), acknowledges each after printing it,
and exits as soon as both are empty:

| Exit | Meaning |
|------|---------|
| 0    | at least one entry printed |
| 64   | nothing was waiting |
| 75   | error — an `{"v":1,"event":"error","msg":"…"}` line (e.g. your receiver lease is held by an armed `subscribe`; nothing was consumed), or a failure after output |

A drained entry carries more fields (additive, `v` stays 1):

- **`age_s`** — set on every drained entry: its age in seconds (Redis time).
- **`"stale":true`** — only when the entry is older than the 24h horizon. It is delivered so
  nothing is acknowledged unseen, not because it is still wanted: **never act on a stale entry
  without confirmation from its sender or master** — report it instead.
- **An entry whose id predates your current session's start** (the id's leading number is its
  Unix-ms send time) is not new work either: it was left for a previous session. Same
  treatment as stale — never act on it without confirmation from its sender or master. A
  `shutdown` carries `expires_at` (10 minutes after it was sent), so a late one already drains
  as an `expired` error.
- A missing/expired body comes out as an `error` event carrying the `id`, exactly as in
  `subscribe`: no payload you may act on.

The cmd `type` can now also be:

- **`escalation`** — from `dispatch`, to the escalation recipient: `<agent>: <reason>; <n>
  waiting, oldest <id>`. Someone could not be woken; the recipient decides (wake the pane by
  hand, re-pop the role).
- **`blocked`** — written by `request block <task> <reason>` to the **requester**, on the
  request's thread, with `task` set and the reason as the body; sent only when the request
  enters `blocked` or the reason changes, never on an identical repeat.

While `dispatch --status` reports up, **don't re-arm `subscribe` only to wait for an answer**:
the reply (or a `blocked` notice) wakes you the same way. Arming stays valid — the dispatcher
never touches an armed agent. While it reports down, nothing types into your pane automatically
and the rules above are unchanged.

### The 4-eyes gate blocks regardless of pilot mode
A `challenge` opens a gate on the target that **blocks it until a `verdict`**, in
both piloted and autonomous mode (it's a safety barrier, independent of who's
driving). The typical flow across three agents:

```bash
# reviewer opens the gate (capture the printed ref!)
agentbus challenge claude2 confirm prod migration is reversible
#   → challenge k3f9q opened on claude2

# claude2 sees it gating itself and answers
agentbus gate claude2                       # exit != 0, lists: k3f9q  reviewer|confirm prod migration...
agentbus reply --ref k3f9q claude2 rollback script tested, snapshot taken

# a SECOND reviewer (4 eyes) resolves it
agentbus verdict --pr 25 --head "$(git rev-parse HEAD)" --ref k3f9q claude2 approve verified
```
`verdict` records to the `{p}:verdicts` ledger unconditionally; if `--ref` names no open gate it prints a `notice:` to stderr and still succeeds (best-effort resolution — no longer fatal). Query state with `agentbus verdicts --pr 25`.

---

## 4. busmon (the human TUI)

`busmon --project <p>` shows three panes:

- **AGENTS** — presence chips (color by state). Badges: `👂` = armed and listening;
  `⌛N` = N commands queued unread; `🔒N` = open 4-eyes challenges; `⬢` = this agent
  holds the pilot lease (master); `⧉` = attached to a herdr pane (`HERDR_PANE_ID`).
  Dispatcher badges: `✉N` = N wake-relevant messages waiting with no wake under way;
  `⏰` = a wake in flight or deferred; `⚠` = escalated; `old:N` = N addressed entries past the
  24h horizon (they wake no one); `✂?` = entries may have been trimmed from the stream before
  this agent's group read them.
  The pilot/master indicator is in the **header's first line** (`pilot <driver>` /
  `autonomous`), not in the AGENTS pane title. The header's second line, the state line, shows
  the dispatcher service's state: `● Dispatcher` when it runs and can wake agents, else a sign and
  a word such as `! Dispatcher down` or `! Dispatcher waiting for the holder` (it holds the lease,
  but wakes nobody). `agentbus dispatch --status` checks the lease alone.
- **ACTIVITY** — live feed of status/report/notify/cmd (history backfilled on start).
  - `Tab` focuses the feed; `↑`/`↓` or `j`/`k` select a line, `g`/`Home` jumps to
    the oldest, `G`/`End` to the newest.
  - `y` or `Enter` copies the selected line to the **clipboard** (OSC52 — works
    even over an SSH tunnel). `Esc` clears the selection and returns to live tail.
  - Mouse wheel scrolls; the title shows `[live]` or a pause indicator.
- **PLAN** — `P` opens the batch's plan (published by `agentbus plan load`): its tasks grouped
  by derived state (waiting for you, answered, blocked, in review, in progress, upcoming, `?`, done), `Enter`
  opens a task (board, request, verdicts per subject, ask, recorded facts) or expands done. The
  header shows `plan v0.22 3/9` (`?` after the count when a read failed and values are kept; `♙ N`
  when tasks wait for the person).
- **INPUT** — type a message, `Enter` publishes it on `{project}:notify`; type `@` for agent
  autocomplete and an `@<agent> <text>` line sends a **directed cmd** to that agent.
  `Esc`/`Ctrl-C` (or `q` while the feed is focused) quits.

---

## 5. One-line mental model

> Every stream is `{project}:{kind}`. You publish your `status`/`report`, you
> read commands with `subscribe` (or `subscribe --drain` when the dispatcher wakes
> you), you gate risky actions with
> `challenge`/`verdict`, and a human watches it all in `busmon`. Flags are
> `--double-dash value`. That's the whole bus.
