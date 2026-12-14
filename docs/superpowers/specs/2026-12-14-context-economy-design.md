# Context economy: fewer tokens read per task, nothing lost (context-economy)

Status: spec r8, for review. Base: origin/dev `453f653f`.
r2, reviewer-codex's reject of r1 (verdict on `dnked37wx2bo`): §8.2's cap per read and "the person's
words are whole" could not both hold for one large `human` entry. The cap now bounds the entries
that are not the person's, and the exception is stated with its own bound and test.
r3, foureyes' reject of r1 (verdict on `dnked371tqy9`): the probe scripts broke §2's own rule.
`bus-caps.py` no longer prints a sample body, and `transcript-tools.py` classes a call by closed
tables. Re-run with them an hour later, on logs that had grown, no share of §2.3 moves by more
than 0.3 point (`sed` 18.5%, `agentbus subscribe` 15.1%, `grep` 9.2%), and 5.1% of the bytes fall
under `Bash:other`; §2's tables keep the first run's figures. §7.1 says what sets `person` and counts 44 hits; §8.2 cites the
drain's one-entry delivery.
r4, reviewer-codex's reject of r3 (verdict on `dnkehovcasta`): the "first entry always prints"
rule was a second exception to the bound. §8.2 now says the clip, the collapse and the cap are the
brief output's only, the JSON drain carries no bound, and a floor on `bus.read_max` makes a
clipped line always fit, so no first-entry exception is needed.
r5, reviewer-codex's reject of r4 (verdict on `dnkek50lbjcw`): the trailer had no limit of its
own. §11.1 makes it one line of at most 512 bytes: exact counts, ids while they fit, the rest by
the existing commands.
r6, security's reject of r5 (verdict on `dnkela7nnk5c`, report `1797246192441-0`): S2, a task's
session id is an agent's claim, validated and cross-checked with `{p}:sessions` (§5.2); S3, an
entry is superseded on a proved owner only (§8.2); S5, the wake line's `--brief` moves every
role's allow rule in the same PR (§8.1). Its three notes are taken in §5.4, §8.1 and §12.
r7, reviewer-codex's reject of r6 (verdict on `dnkemi88jq4y`): no proof of a challenge's sender
exists (`challenge` is not relayed), so r6's rule for challenges could never apply. Only a verdict
is superseded, on the ledger's proof; a challenge never is.
r8, reviewer-codex's reject of r7 (verdict on `dnkep2yx2qhl`): a forged cmd that copies the `ref`
of a reviewer's older, real ledger entry would still collapse that reviewer's genuine newer
verdict. No unforgeable binding exists between a cmd and its sender, so §8.2 collapses nothing.
This leaves one part of the directive's item 3 unbuilt, said in §8.2 and asked in §15.

Source: the person's typed directive, bus entry `1797244827064-0`, full text in
`/data/projects/agent-bus-monitor-doc/directive-context-economy.md` (seven items; "measure first,
then rules"; "checkpoint with me before enforcing caps"). Relayed by master, cmd
`1797244852881-0`, tracked request `context-economy-spec`.

This spec does three things:

1. It gives a first set of numbers, taken on 2026-12-14 from data the host already holds (§2).
   They change the order of the work: §3 says how.
2. It specifies step 1, the measure (§5), and the checkpoint with the person (§6).
3. It specifies the rules of items 2 to 7 (§7 to §12) as far as they can be without the measure.
   Every number in them is a proposal for the checkpoint. No cap is enforced before it.

## 1. Terms

| Term | Meaning |
|---|---|
| request | one call from an agent's client to its model. A turn is several requests, one per tool call. |
| context tokens | what one request reads: input + cache write + cache read (`tokens.Usage`, `tokens/tokens.go:21-25`: In, Write, Read). |
| standing context | the context tokens of a request, as a size: what the session carries at that moment. |
| fresh bytes | bytes that enter a context for the first time: a message body, a tool result, a file read. |
| carry | a fresh byte is read again by every later request of the session, until a clear or a compaction. |
| wake | one wake line typed by the dispatcher (`termhost/line.go:37`). |
| task window | for an author, from `accepted_at` to `responded_at` of the tracked request (`bus/requests.go:29-31`); for a reviewer, from a challenge's id to that reviewer's verdict on it. |
| context per task | the sum of context tokens over the requests of a task window. This is "tokens read per task". |

## 2. The numbers today (2026-12-14, the last 7 days)

Four scripts in `docs/audits/context-economy/` produced every number below. They print counts and
sizes only, never a body, a tool result or a word of a command line: a tool result's class comes
from closed tables in `transcript-tools.py`, and anything else is `other`.

| Script | Input | Command |
|---|---|---|
| `bus-bytes.py`, `bus-caps.py` | the bus history, archive then live streams | `agentbus -p agent-bus-monitor history --since 7d --limit 0 --json > h.jsonl; python3 bus-bytes.py h.jsonl` |
| `transcript-tools.py`, `transcript-context.py` | the 66 Claude Code session logs of this project touched in 7 days (598 MB), main thread only | `python3 transcript-tools.py` |

Limits of this probe, which step 1 removes: Claude Code sessions only (no Codex, so
`reviewer-codex` is absent from every transcript table); a session's role is the name it passes
most often to `agentbus status`; a Bash call that chains commands is counted under its first
command; nothing is attributed to a task yet.

### 2.1 Where the tokens go: carry, not fresh bytes

| What | 7 days |
|---|---|
| Bus entries, every stream | 9,326 entries, 5.3 MB |
| Tool results in the agents' sessions | 37.4 MB |
| Cache read, all roles | 8.80 billion tokens |
| Cache write | 81.9 million tokens |
| Output | 14.1 million tokens |
| Requests | 35,066 |

At 4 bytes a token, the whole bus is about 1.3 million fresh tokens and every tool result about
9.3 million. The agents read 8.8 billion. The difference is carry: the average request reads
251,000 tokens of standing context, and there are 35,066 requests.

So one byte removed from a message saves little once, and a lot through carry, and the two levers
that matter most are not in the directive's list as such:

- **the standing context** of each request (how much a session carries, and for how long);
- **the number of requests** (how many wakes, and how many requests each wake costs).

### 2.2 Per role

Sessions, requests, and the standing context of a request (tokens). "Boot" is the first request
of a session: what the session reads before any work.

| Role | Sessions | Requests | Boot (median) | Context p50 | Context p90 | Context max | Cache read | Wakes | Compactions |
|---|---|---|---|---|---|---|---|---|---|
| master | 1 | 15,267 | 63,583 | 218,455 | 589,905 | 896,776 | 4.36 G | 5,500 | 22 |
| coder2 | 9 | 7,360 | 66,591 | 215,460 | 322,257 | 389,949 | 1.58 G | 461 | 32 |
| foureyes | 5 | 4,905 | 65,857 | 213,290 | 408,956 | 576,952 | 1.14 G | 480 | 21 |
| coder | 2 | 3,641 | 65,718 | 239,860 | 423,617 | 607,382 | 0.93 G | 247 | 16 |
| architect | 9 | 1,618 | 65,222 | 196,705 | 284,358 | 339,440 | 0.31 G | 169 | 6 |
| sentinel | 1 | 692 | 64,298 | 401,621 | 498,165 | 562,224 | 0.23 G | 193 | 0 |
| security | 15 | 1,033 | 62,572 | 147,684 | 235,759 | 297,123 | 0.16 G | 91 | 1 |
| docs | 5 | 414 | 63,938 | 142,262 | 222,678 | 248,341 | 0.06 G | 66 | 1 |

### 2.3 Tool results, by command (37.4 MB)

| Command | Calls | Bytes | Share | Average |
|---|---|---|---|---|
| `sed` | 2,225 | 6.84 MB | 18.3% | 3,073 |
| `agentbus subscribe` | 7,119 | 5.67 MB | 15.2% | 796 |
| `grep` | 2,510 | 3.35 MB | 9.0% | 1,334 |
| Read (the client's file tool) | 291 | 3.19 MB | 8.5% | 10,955 |
| `agentbus status` (and what is chained after it) | 1,079 | 2.47 MB | 6.6% | 2,287 |
| `git show` | 585 | 1.97 MB | 5.3% | 3,359 |
| `git diff` | 299 | 1.76 MB | 4.7% | 5,886 |
| `cat` | 1,624 | 1.67 MB | 4.5% | 1,028 |
| `agentbus verdicts` | 294 | 0.48 MB | 1.3% | 1,627 |
| `agentbus reports` | 231 | 0.42 MB | 1.1% | 1,814 |
| `agentbus run` (go test) | 338 | 0.33 MB | 0.9% | 963 |
| `agentbus request` | 365 | 0.32 MB | 0.9% | 888 |

Per role: the two coders spend 57% of their tool-result bytes on `sed`, `grep` and `cat` (reading
source in slices); master spends 48% on `agentbus subscribe`; foureyes 27% on `git diff` and
`git show`.

### 2.4 Bus messages, by type (5.3 MB)

| Stream, type | Entries | Bytes | Share | p50 | p95 | Max |
|---|---|---|---|---|---|---|
| verdicts (the ledger) | 677 | 1.16 MB | 21.9% | 1,490 | 3,548 | 6,384 |
| report | 899 | 1.15 MB | 21.7% | 1,183 | 3,012 | 7,165 |
| cmd, challenge | 667 | 1.10 MB | 20.7% | 1,189 | 3,935 | 10,770 |
| cmd, verdict | 646 | 0.77 MB | 14.6% | 942 | 3,024 | 5,815 |
| cmd, directive | 2,339 | 0.73 MB | 13.8% | 293 | 476 | 6,292 |
| cmd, reply | 500 | 0.13 MB | 2.5% | 220 | 554 | 4,357 |
| status | 1,914 | 0.12 MB | 2.3% | 56 | 109 | 181 |

Against the directive's example caps:

| Type | Cap | Entries over it | Bytes above it |
|---|---|---|---|
| challenge | 4 KB | 21 of 667 (3%) | 75 KB of 1.07 MB (7%) |
| verdict | 2 KB | 76 of 646 (12%) | 69 KB of 0.75 MB (9%) |
| report (full text) | 1 KB | 268 of 899 (30%) | 206 KB of 0.74 MB (28%) |
| directive | 1 KB | 19 of 2,339 (1%) | 16 KB of 0.63 MB (3%) |

Review rounds, from the ledger: 111 subjects, 77 of them reviewed on more than one head, a median
of 2 heads and a maximum of 28; 443 approvals, 203 rejects, 31 inconclusive.

### 2.5 The ten largest sources of waste, ranked

Ranked by the cache read they explain. Ranks 1 to 4 are computed; 5 to 10 are fresh bytes, whose
carry step 1 measures.

| # | Source | Number | Where it comes from |
|---|---|---|---|
| 1 | The boot floor: what every session reads before any work, then carries in every request | 62,572 to 66,591 tokens per role; × 35,066 requests = 2.24 G tokens, 25% of all cache read | the client's own prompt and tools, the person's user-level files, `CLAUDE.md`, the role template |
| 2 | Master's standing context | one session for 7 days, p50 218 k, p90 590 k, 22 compactions; 4.36 G, 49% of all cache read | nothing ends master's session at a boundary |
| 3 | Master's wakes | 5,500 wakes, 2.8 requests each; one wake reads about 0.8 M tokens. 877 of the entries that woke it are dispatcher notices, 256 come from foureyes, 284 are reviewer-codex replies | every notice to master is a wake |
| 4 | Sentinel's session | one session, p50 402 k, and 23.1 M tokens of cache write, the highest of any role, for 692 requests | a role its skill calls one-shot keeps one session; each wake after a pause rewrites the cache |
| 5 | The boot reads the role templates prescribe | `agentbus board` prints 63,611 bytes today, 735 rows of which 724 are done; `agentbus request` 6,525 bytes; the `agent-bus` skill is 33,769 bytes, `agent-bus-master` 78,350 | boot step 3 of every role template; the skills are read whole |
| 6 | Reading source in slices by shell | `sed` + `grep` + `cat` + Read + `git show` + `git diff`: 18.8 MB, 50% of all tool results | no index used; diffs read whole |
| 7 | Drain output | 7,119 calls, 5.67 MB; 6,185 drains printed JSON, 1,518 used `--brief` | the wake line names `subscribe --drain` without `--brief` (`termhost/line.go:37`); a brief line still prints the whole body (`cmd/agentbus/subscribe.go:109`) |
| 8 | Review rounds | 77 of 111 subjects on more than one head; 203 rejects; each round is a challenge, a full re-read and a verdict per reviewer | review quality, measured here, decided elsewhere (§13) |
| 9 | Compactions | 98 in 7 days; each reads a whole context once more and the session rebuilds what it lost | sessions run until the alert (`dispatch.context_alert`, 80%, `config/keys.go:328`) |
| 10 | Long message bodies | 350 KB above the example caps in 7 days (§2.4), about 88,000 tokens before carry | test lists and logs pasted in bodies |

One number is not waste: 370 of the 667 challenges are an exact copy of another (599 KB). Each
copy went to a different reviewer, who read it once. A rule that counted them as duplicates would
be wrong.

## 3. What the numbers change

The directive's seven items stand. Their order changes, and two items widen:

- **Item 6 (context per wake) comes first after the measure**, and widens to "what a session
  carries": the boot floor (rank 1, 5), master's and sentinel's session length (2, 4), the number
  of wakes (3).
- **Item 2 (message caps) is the smallest saving** of the list (rank 10). It stays, as a rule of
  hygiene, enforced last.
- **Item 4 (tool output) is mostly not agentbus output.** Half of all tool results are source
  reads by shell (rank 6). Agentbus can cap its own commands (§9); the rest is a role rule (§10)
  and the code index (code-intel, already specified).

## 4. Modules

Three modules, each with one interface. Nothing else is new.

| Module | Interface | Hides |
|---|---|---|
| `economy` (a new package) | `Measure(sources, window) Report`, pure over what it is given | task windows, attribution of a request to a task, the command classes, the ranking |
| the message contract (in `bus/`) | `CheckBody(kind, body, person) error`, called by every sender | the caps, their stage (off, warn, enforce), the refusal text |
| the read side (`subscribe --drain`, `show`) | the drain's lines; `agentbus show <id>` | clipping, the per-read cap, what is acknowledged |

`economy` takes its sources as arguments (session logs as readers, the bus history as entries, the
board's requests, the verdict ledger), so its tests run on fixtures with no broker and no home
directory. It is the one place that knows how a request maps to a task.

## 5. Step 1: the measure (`agentbus economy`)

A read-only command, run on the project's host by the person or by master. It writes nothing to
the broker and nothing to the repository.

```
agentbus --project <p> economy [--since 7d] [--by role|task|type] [--top 10] [--json]
```

### 5.1 Sources

| Fact | Source | Writer or reader |
|---|---|---|
| a request's tokens, its time | the session's log; Claude Code transcripts as `tokens.ClaudeScan` reads them, one request counted once by (message id, request id) (`tokens/claude.go`, its head comment) | the client |
| Codex tokens | Codex rollouts, per session, as `tokens.CodexScan` reads them (`tokens/codex.go`) | the client |
| which session is an agent's | the session recorded with the agent's identity proof, kept 8 days (`bus.SessionsKeep`, `bus/tokens.go:36`); for a task, `request.accepted_by.session` | `agentbus status`, `request accept` |
| a task's window, author | `accepted_at`, `responded_at` (`bus/requests.go:29-31`) | `request accept`, `request done` |
| a task's window, reviewer | the challenge's stream id (its time) to the ledger entry of that reviewer, subject and head | `challenge`, `verdict` |
| bytes written and addressed, per type | the history: the archive on the host, then the live streams (`agentbus history`) | every sender |
| bytes read from the bus | the tool results of `agentbus subscribe`, `thread`, `reports`, `verdicts`, `show` in the session's log | the client |
| tool results by command | the session's log: each tool result's size, under the class of its call | the client |

`{p}:tokens` and `{p}:tokens:q15` are not used: the first is per day and agent, the second keeps
24 hours in 15-minute buckets (`bus/tokens.go:20-30`), and neither names a task or a request.
No record of tokens per task exists: `grep -rn -i -E 'tokens:task|TaskTokens|per.task' bus tokens
dispatch usage --include=*.go` at `453f653f`, tests excluded, returns one line, a comment about
the plan (`bus/plan.go:18`).

Not verified here: that a Codex rollout gives each tool output's size as a Claude transcript does.
Step 1b records a rollout fixture and settles it; until then Codex roles get tokens per task and
no tool table, and the output says so.

### 5.2 Attribution

- A request belongs to the task whose window holds its time, in that agent's session.
- When two windows of one session overlap, the request is split equally between them and the
  task's row is marked `~` (the harness audit's first limit, `docs/audits/harness-audit.md` §4).
- A request in no window goes to `between tasks`, per role. For master and sentinel, which hold no
  task, the unit is the wake: requests and context tokens per wake, and the types of the entries
  addressed to the role in that wake's span.
- A session's role is the board's and the session record's, never a guess from its commands.
- `request.accepted_by.session` is written by the accepting agent, so it is a claim. It is used
  only when (a) `tokens.ValidSessionID` accepts it, before any path is built from it, the files
  then found by `tokens.SessionFiles` (`tokens/tokens.go:51-55`; prior art `dispatch/tokens.go:118`),
  and (b) `{p}:sessions`, which only the dispatcher writes, fenced, from verified snapshots
  (`bus/tokens.go:91`), records the same id for the same agent. A task whose session fails either
  check is reported as `session not proved`, with no tokens. §12's pass applies the same two
  checks.

### 5.3 Output

Three tables and a ranking:

1. per role: sessions, requests, boot, context p50/p90/max, cache read, wakes, requests per wake,
   compactions (§2.2's columns);
2. per task and role: hours, requests, context per task, output, bytes read from the bus, rounds;
3. per message type and role: entries and bytes written, entries and bytes addressed, bytes read;
4. the top N sources, each with its number and its share of the cache read, computed with carry:
   a fresh byte counts once for each later request of its session before the next clear or
   compaction.

Tool results are classed by a closed table of commands (`agentbus <verb>`, `git <verb>`, `go
test`, `sed`, `grep`, `cat`, the client's own tools); anything else is `other`. The command line
itself is never printed.

### 5.4 What it must never do

A session log holds everything an agent read, secrets included. The measure therefore:

- prints only counts, sizes, role names, task ids, entry types and the classes of §5.3;
- never prints, stores or sends a tool result, a prompt, a body or a command line;
- reads only sessions the broker records for this project, under the client's own directories;
- is meant for the person or master on the host, and no agent is asked to run it on another
  agent's log. This is a rule of use, not a boundary: every role runs as the same Unix user and
  can already read those logs.

| Input it does not cover | Test |
|---|---|
| a task id or role name that carries text chosen by an agent | names are `ValidName`; a task id is printed through the same escaper as the brief drain (`briefEscaper`, `cmd/agentbus/subscribe.go:119`) |
| a command class built from an unknown first word | a fixture with `sk-…` as a command's first word prints `other` |
| a log that is being written | a truncated last line is skipped, as `usage/transcript.go:108` does |

### 5.5 Tests

At the package's interface, on fixtures: one request counted once; a window's edges; two
overlapping windows (the split and the `~`); a session with a compaction (carry stops there); a
reviewer's window; a role with no task (per wake); a task whose session id is `../x` (skipped, no
path built); a task that names a session recorded for another agent (not attributed); an unknown command (`other`); a Codex session
(tokens, no tool table). Prior art: `tokens/tokens_test.go`, `tokens/quarters_test.go`.

## 6. The checkpoint

Step 1 ends with one report to the person, from master: the four tables of §5.3 on 7 days, and
one ask. Nothing in §7 to §12 that refuses or clips is switched on before the answers:

1. the caps of §7, per type (the recommended values are §7's);
2. which of §8's read rules go on;
3. master's and sentinel's session rule (§11.2, §11.3);
4. the budget per role (§12), from the measured median.
5. whether to specify the collapsing of superseded revisions once a cmd is bound to its sender
   (§8.2).

What may merge before the checkpoint: the measure, `agentbus show`, the caps in `warn` stage, the
default listings of §9.1, the wake line's `--brief`, and the role text. None of them refuses or
hides anything.

## 7. Item 2: the message contract

### 7.1 Caps

One setting per type, in the registry (`config/keys.go`), in bytes of UTF-8, and one stage:

| Setting | Proposed | Applies to |
|---|---|---|
| `bus.cap_challenge` | 4096 | `challenge` |
| `bus.cap_verdict` | 2048 | `verdict` (the cmd and the ledger's text) |
| `bus.cap_report` | 2048 | `report`'s full text |
| `bus.cap_directive` | 2048 | `cmd`, `request send`, `reply` |
| `bus.caps` | `warn` | `off`, `warn`, `enforce` |

The directive's example for a report is 1 KB; 30% of reports are over it today (§2.4), against 3%
to 12% for the other types. 2 KB is proposed, and the checkpoint decides.

Today the only bounds are `CmdMaxRunes`, 65,536 runes, on a cmd (`bus/bus.go:232`, checked for
example at `bus/stream.go:630`, `bus/gates.go:216`, `bus/requests.go:165`) and `bus.report_full_max`,
8,000 runes, on a report (`bus/stream.go:507`, `config/keys.go:916`). They stay as the hard limits;
a cap is below them.

- `warn`: the message is sent. The command prints one line on stderr: `challenge: 5,120 bytes,
  over the 4,096 cap (bus.cap_challenge). Put lists and logs in a report or a file and name it.`
  The measure counts the entries over a cap.
- `enforce`: the message is refused, nothing is written, exit 1, with the same line and `nothing
  was sent`.

`CheckBody` is called where `ValidateText` is called today for these types, so no sender skips it.
The list of those call sites is built by `grep -rn 'ValidateText(' --include=*.go .` at the step's
base, tests excluded (44 hits at `453f653f`, the definition included); the step's PR places each hit under a cap or
excludes it with its reason (a dispatcher or conductor notice, an ask, a pause reason).

Never capped: an entry the person wrote, an ask's definition (it has its own limits), and what
agentbus composes itself (a dispatcher notice, a conflict hand-off, a retro request).

`CheckBody`'s `person` is decided by the code path that sends, never by a field or a name the
caller passes: it is true only at the call sites that write `human=yes` today (busmon's sends, and
the commands that record the person's act, for example `bus/intent.go:80`, `bus/reportactions.go:143`).
The step's PR lists them by `grep -rn '"human"' bus cmd --include=*.go`, tests excluded, and every
other site passes false. An agent's `from` set to the person's name is capped like any agent's.
An agent that can already write `human=yes` on the broker gains nothing here: the exemption lifts
a size limit below `CmdMaxRunes`, and grants no right.

A cap is a refusal, not a grant: it gives no caller a right it lacked, so it needs no authority
table. It can be walked around by splitting one body into several messages; the measure shows
bytes per task and type, where a split is as visible as a long body.

### 7.2 Long material goes by reference

A body names what it does not carry:

| Material | Reference |
|---|---|
| a spec section | the file's path and the section's heading |
| code under review | the branch and the full head sha |
| a test list, a mutant log, a command's output | a report: `agentbus report <self> --task <t> "<text>"` prints an id; the body says `report <id>` and the reader runs `agentbus reports <id>` (`cmd/agentbus/commands.go:55`) |
| an earlier message | its id; the reader runs `agentbus show <id>` (§8.3) |

A report is the existing place for a body on demand: its full text is kept (`full`, 8,000 runes)
and nobody is woken by it.

### 7.3 A revision is a delta

`challenge` on a subject that the same reviewer already has a verdict on:

- agentbus composes the first line itself, from the ledger: the subject, the new head, the head
  that reviewer last judged and its verdict's id;
- the author's text says only what changed since that head, and is capped at half of
  `bus.cap_challenge`;
- the reviewer reads the earlier challenge with `agentbus show <id>` when it needs it.

The header is read from the ledger (`agentbus verdicts --subject <s>`), not typed, so it cannot
name a head the reviewer never saw.

## 8. Item 3: the read side

### 8.1 The drain is compact by default

- The wake line names `subscribe --drain --brief <agent>` (`termhost/line.go:37`). The line stays
  fixed text with the same marker; its readers are `termhost.WakeLine`'s three callers
  (`dispatch/loop.go:901`, `holder/host.go:308`, `holder/submit.go:172`) and the signature check
  (`agentstate/signature.go:136`), which reads the `agentbus#<nonce>` token only.
- The roles' exact allow rules name the drain as the wake line gives it (for example
  `roles.toml:338`, `Bash(agentbus subscribe --drain security)`; `grep -n 'subscribe --drain'
  roles.toml` at `453f653f` gives two lines, that one and concierge's `--brief` form at `:398`;
  the launch adds the `--project <p>` spelling of security's). The step that changes the line
  changes, in the same PR, every role's `tool_rules`, its template and its boot text, and keeps the
  old form allowed for one release. A test holds it: for each role that has a drain rule, the
  command the wake line names is allowed.
- `subscribe --drain` without `--brief` keeps printing JSON. The JSON contract is untouched
  (`"v"`, additive only).
- The clip cuts the raw body on a rune boundary, then `briefEscaper` is applied, so it never
  splits an escape or a UTF-8 sequence.
- A brief line clips its body at `bus.read_clip` bytes (proposed 600) and ends with
  `… (+1,480 bytes: agentbus show <id>)`. Today it prints the whole body
  (`cmd/agentbus/subscribe.go:109`).

### 8.2 The cap per read; no entry is superseded yet

The directive's item 3 asks that superseded revisions be collapsed and acknowledged. This spec
does not build it, and says why. To collapse an older entry under a newer one, the drain must
know that both come from the same sender. Nothing proves that today:

- a cmd's `from` is whatever its caller passes on the shared agent user;
- `challenge` is not a relayed verb, so no owner is recorded for it;
- a verdict cmd can be matched to a ledger entry by its `ref`, but any agent can write a cmd that
  copies the `ref` and decision of a reviewer's older, real ledger entry, and so pass for that
  reviewer's newer verdict.

A collapse on any of these would let one agent hide another's unread entry behind a forged one.
So every entry prints, and none is acknowledged as superseded. Collapsing waits for a cmd that is
bound to its sender (a per-role broker user for every role, the kernel-fence and reviewer-acl-user
work) and is a question for the checkpoint (§15, question 5), not a step here. The saving it
defers is small: a verdict cmd is 942 bytes at the median (§2.4), and §8.1's clip already bounds
each line.

One brief drain prints at most `bus.read_max` bytes (proposed 8,192) of entries that are not the
person's. Entries past it are neither printed nor acknowledged; the last line says `<n> more
waiting: run the drain again`. The bound has one exception, stated here once: a `human` entry is
always printed whole, in its place in the order, and its bytes are outside the count. So a brief
drain's output is at most `bus.read_max`, plus the person's entries of that drain, each bounded by
`CmdMaxRunes` (`bus/bus.go:232`), plus the two lines agentbus adds, named below.

Everything in §8.1's clip and in this section applies to the brief output only. `subscribe
--drain` without `--brief` prints JSON as today: every entry whole, no cap per
read. Its contract is untouched, and it carries no bound.

In brief output the human entry is the bound's only exception. A line that is not the person's is
at most `bus.read_clip` bytes of body plus its fixed parts (the id, the sender and target names of
at most 32 bytes each, the type, the ref, clipped at 64 bytes, and the `show` pointer: under 256 bytes), and the
registry refuses a `bus.read_max` below four times `bus.read_clip` plus 1,024. So the first line
of a drain always fits under the cap, and a drain that has something to deliver never prints
nothing. Two lines agentbus adds are outside the count, each under 512 bytes: the `<n> more
waiting` line, and the trailer of §11.1, which that section bounds at 512 bytes whatever the
number of obligations (test: 200 accepted requests, 200 gates and 200 asks give a line of at most
512 bytes with three exact counts).

Leaving the entries past the cap unacknowledged follows the drain's rule that an entry is
acknowledged only after it is printed: `runDrain` writes each
event inside `DrainCmd`'s callback (`cmd/agentbus/subscribe.go:228-231`), and `DrainCmd` delivers
one entry at a time, pending first, acknowledging after the callback (`bus/delivery.go:296-377`).
The cap is checked before an entry is printed; the entry that would pass it is returned
unacknowledged, stays pending, and comes first in the next drain.

| Guarantee | Depends on | Not covered, with its test |
|---|---|---|
| nothing is acknowledged unseen | each entry printing at least its id, sender, type and the `show` command | a clipped line whose write fails: the entry stays pending (test: a writer that fails after n bytes) |
| no entry hides another | nothing is collapsed: every entry of a drain prints its own line | two challenges on one subject across two heads, and two verdicts of one reviewer on one subject, all print (test) |
| the person's words are whole | a `human` entry is never clipped or counted in the cap | an entry "from the person" without the proof of typing is treated the same (test); one `human` entry larger than `bus.read_max` prints whole, and the agent entries after it still get the full `bus.read_max` (test) |
| a brief drain's output is bounded | `--brief`; `bus.read_max`, for the entries that are not the person's; the registry's floor on `bus.read_max` (test: a setting below the floor is refused, and one clipped line of the largest fixed parts fits) | the person's entries: bounded by `CmdMaxRunes` each, not by `bus.read_max` (test: the case above). The read side takes `human` as the drain reads it today (`bus/stream.go:349`); an entry that carries it unproven is printed whole too, within the same bound. The JSON drain: not bounded, by design (test: a body over `bus.read_max` prints whole in JSON, and clipped in brief) |

### 8.3 `agentbus show <id>`

Prints one entry, whole: its stream, sender, target, type, ref, and its full text (a report's
`full`, a cmd's `command`, a ledger entry's `full`). It reads the archive on the host, then the
live streams, as `history --thread` does.

No such command exists: `grep -n -E 'Name: +"(show|economy)"' cmd/agentbus/commands.go` at
`453f653f` returns nothing. The existing readers do not fit: `thread <id>` prints every entry of
a thread, `reports <id>` reads reports only, `history --thread <id>` also returns every entry whose
ref is the id. `show` is the lookup those share, for one id; the step's PR names the function it
calls, and adds no second lookup.

## 9. Item 4: tool output

### 9.1 Agentbus prints what the caller owes first

| Command | Today | Default after | The rest |
|---|---|---|---|
| `agentbus board` | every row: 735 today, 724 done, 63,611 bytes | the rows not done, and the caller's own done rows of the last 24 hours | `--all` |
| `agentbus request` | every open request as JSON, 6,525 bytes | one line per open request: task, owner, state, age; the caller's first | `--json`, `--all` |
| `agentbus verdicts --subject <s>` | every verdict's text | one line per verdict: reviewer, head, verdict, findings; the newest per reviewer in full | `--full` |
| `agentbus reports`, `thread`, `history` | whole | a body over `bus.read_clip` is clipped as in §8.1 | `--full`, or `show <id>` |

busmon and master's `--json` readers are not changed. Each row's step lists the readers of the
command's text output (a search for the command in `skills/`, `roles/`, `tests/`, and `cmd/`) and
keeps or updates each.

### 9.2 Long output goes to a file

`agentbus run --cap -- <command>` prints, for an output over 200 lines: the first 20 lines, every
line that matches `^(FAIL|--- FAIL|panic:|ok )`, the last 20 lines, the exit status, and the path
of the whole output, a file under the caller's run directory. The exit status is the command's,
unchanged. A run that is killed at a cap prints the same and says so.

The failing lines are kept because the tail alone hides a failure (a lesson of this team: read
every `FAIL` of a suite, not its tail).

## 10. Item 5: role prompts

This item merges into the harness audit (`docs/audits/harness-audit.md` §3, P1 to P17; plan tasks
`harness-1-boot-status`, `harness-2-master-facts`, `harness-4-security`, `harness-signals-spec`,
`harness-after`). That work already removes the dated style and restates each role by goal and
criteria. This spec adds two things to it, and no second pass over the same files:

1. **One "Budget rules" block, the same text in every role template**, held by a test as
   `TestSkillGoTestLinesAreCapped` holds the capped test lines:

   > **Budget.** What you read stays in your context and is read again at every step.
   > Read a file by the lines you need, a symbol through the code index when there is one.
   > Never paste a list, a log or a diff into a message: put it in a report or a file and name it.
   > A revision says what changed, and names the earlier message by its id.
   > Read a long body with `agentbus show <id>` only when your task needs it.

2. **The boot reads** (§11.1), which change step 3 of every template.

The audit's before and after (§4 of the audit, task `harness-after`) uses `agentbus economy` once
it exists, so both pieces of work report in the same unit.

## 11. Item 6: what a session carries

### 11.1 The boot

Every role template's boot step 3 says to run `agentbus request` and `agentbus board`
(`roles/architect.md`, "On boot, once", step 3; 19 of the 22 templates name `agentbus board`: `grep -c "agentbus board" roles/*.md` at `453f653f`). Today that
is 70,136 bytes, about 17,500 tokens, to learn of one waiting request.

- With §9.1 the two commands print what is open. The templates keep the step.
- A brief drain ends with one trailer line, built by agentbus, of at most 512 bytes:
  `owed: <a> accepted (<ids>), <g> gates open (<ids>), <k> asks open (<ids>)`. The three counts
  are always whole. The ids are added while the line stays within 512 bytes, the accepted
  requests first; when some do not fit, the group ends with `+<n>` and the line with `: agentbus
  request, gate <self>, asks`, the three existing commands that list them. It gives ids, never
  bodies, states or history. With nothing owed there is no trailer.
- The skills are read by section. `agent-bus` is already split into `references/`; the audit's P8
  splits `agent-bus-master` (78,350 bytes) the same way.

The boot floor itself (62,572 to 66,591 tokens before any read, rank 1) is measured by step 1 and
is mostly outside this repository: the client's prompt and tools, and the person's user-level
files (the audit's §2.6 and its Q3). Step 1 reports its parts by size; the person decides on their
own files.

### 11.2 Master's session (for the checkpoint)

Master has no task boundary, so nothing clears it: one session, 22 compactions, 4.36 G tokens of
cache read in 7 days. Two rules are proposed, the person chooses at the checkpoint:

- A (recommended): master declares a hand-off at each release and at
  `dispatch.context_alert` minus 30 points (50% today), and the dispatcher clears it as it does
  any declared hand-off (decision 2026-10-28, agent lifecycle). Its state is on the board, the
  plan and the ledger, so a fresh master reads what is open, not what happened.
- B: notices that need no decision stop waking master: the dispatcher's own notices (877 of its
  wakes in 7 days) are delivered at its next wake. Fewer wakes, the same session.

A and B are independent; A is the larger saving by §2.2.

### 11.3 Sentinel's session (for the checkpoint)

Sentinel's skill says it is woken, acts once and never stays armed
(`skills/agent-bus-sentinel/SKILL.md`, its description). Its one session carries 402 k tokens at
the median and rewrote 23.1 M tokens of cache in 7 days. Proposed: each sentinel wake starts in a
cleared session; the dispatcher clears it after its report, the same act as after a hand-off.

Neither §11.2 nor §11.3 adds a pane writer or a typed text: `/clear` after a declared hand-off is
the dispatcher's existing act.

## 12. Item 7: busmon

- The dispatcher's tokens pass, which already writes `{p}:tokens` and `{p}:tokens:q15` under its
  lease (`bus.FencedPutTokenQuarters`, `bus/tokens.go:256`; no agent may write them,
  `bus/acl.go:67`), also writes `{p}:tokens:task`: `<task>|<agent>` to requests, context tokens
  and output, computed by `economy` over the open and the last 7 days' tasks. Fenced, replaced
  whole, runtime kind, the same ACL rule. It stays inside that pass's scan budget
  (`tokens.Budget`), and a slow or failing computation never delays a wake: the pass gives up and
  keeps the previous record.
- busmon's Plan header and Activity header show, for the task under the cursor, each role's
  context per task; the Plan header shows the plan's median per role against the baseline (the
  step-1 report's figure, kept in the setting `economy.baseline`).
- A role over its budget (`economy.budget.<role>`, tokens per task, set at the checkpoint) is
  marked. The mark is advice: it gates nothing, and no agent's action depends on it.

| Record | Who writes it | Who reads it back | Trusted as |
|---|---|---|---|
| `{p}:tokens:task` | the dispatcher, fenced | busmon, `agentbus economy --json` | a display |
| `economy.baseline`, `economy.budget.<role>` | the person (busmon's settings) | busmon | a display |

## 13. Out of scope

- The number of review rounds (rank 8): the measure reports it per task; reducing it belongs to
  review-diversity and the retros.
- The person's user-level files and the client's own prompt: reported, never edited.
- Any cost in money: `tokens` computes none, by rule (`tokens/tokens.go`, its head comment).
- Non-Claude, non-Codex clients: tokens unknown, reported as unknown.

## 14. Steps

One PR per step, each from `origin/dev`, each small. Steps 1 and 1b come first; the checkpoint
(§6) follows; nothing marked "after" merges before the person's answers.

| Step | Content | Section | When |
|---|---|---|---|
| 1 | `economy` package and `agentbus economy`, Claude sessions | §5 | first |
| 1b | Codex sessions: a recorded rollout fixture, tokens per task, the tool table if the rollout gives sizes | §5.1 | with 1 |
| 2 | the checkpoint: master's report and ask, from step 1 on 7 days | §6 | after 1 |
| 3 | `agentbus show <id>` | §8.3 | before the checkpoint |
| 4 | `CheckBody`, the four caps and `bus.caps = warn` | §7.1 | before |
| 5 | `board`, `request`, `verdicts` default listings | §9.1 | before |
| 6 | the wake line's `--brief`; the brief clip | §8.1 | before (the clip: after) |
| 7 | the Budget block and the boot step, with the harness tasks | §10, §11.1 | before |
| 8 | `bus.caps = enforce`; the revision header | §7.1, §7.3 | after |
| 9 | the cap per read, the drain's trailer | §8.2, §11.1 | after |
| 10 | `agentbus run --cap` long output | §9.2 | after |
| 11 | master's and sentinel's session rule | §11.2, §11.3 | after |
| 12 | `{p}:tokens:task` and busmon's headers | §12 | after |
| 13 | the same measure on 7 days after step 11, reported beside step 2's | §6 | last |

Steps 3 to 7 touch disjoint files and can run in parallel across the two coders.

## 15. Questions for the person

Asked at the checkpoint, with step 1's numbers, not before:

1. The caps per type (§7.1). Recommended: 4 KB, 2 KB, 2 KB, 2 KB.
2. Master's session (§11.2). Recommended: A, with B.
3. Sentinel cleared after each wake (§11.3). Recommended: yes.
4. The budget per role (§12). Recommended: the measured median per task, plus half.
5. Collapsing superseded revisions (§8.2), which this spec leaves out because no entry is bound
   to its sender. Recommended: wait for a broker user per role, then specify it; the clip already
   bounds each line.
