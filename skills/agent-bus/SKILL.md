---
name: agent-bus
description: Use when you are a peer agent coordinating with other agents over the Agent Bus (Redis Streams via the `agentbus` CLI) — to publish your state/heartbeat, receive directives by arming `subscribe`, accept/block/complete a tracked request addressed to you, report progress, check whether you're piloted or autonomous, or gate a risky action with the 4-eyes challenge/verdict flow. For the master/pilot role (driving other agents' panes), use agent-bus-master instead.
---

# Agent Bus — Peer Agent

You are one agent among several coordinating over a shared **Redis Streams** bus, one CLI:
**`agentbus`**. You publish your `status`, receive directives by arming `subscribe`, gate
risky actions with `challenge`/`verdict`, and a human watches in busmon.

**Exact per-command syntax and the exact JSON field names live in `docs/AGENT-BUS-GUIDE.md`.
This skill is the mental model + the parts agents get wrong. Read the GUIDE before guessing
any flag or JSON field — don't invent them.**

If `betterleaks` or `gitleaks` is installed, run it on your changes before opening a PR; this is
useful but never a blocker.

## Client portability

Your role is independent of client, provider and model; the launch profile selects
those. Asked about a model, never answer from memory: `agentbus models --json` is this
machine's table, `agentbus models check` judges the profiles, and `agentbus roles doctor --agent
<you>` shows the model you run on.
Load skills through the native client mechanism or the supplied source paths.
Background-task exit wakes a session only when that client supports completion
notifications. Verify that mechanism before relying on it; otherwise tell master
that pane wake-up and board recovery are needed. Do not claim an unarmed or
unsupported listener will wake you automatically. The one exception is a running
dispatcher (`agentbus dispatch --status` prints `dispatch up`): it types a wake line into
your pane when work lands for you, without relying on background-task support — see
"Woken by the dispatcher".

## Setup
```bash
export AGENT_BUS_PROJECT=<project>   # REQUIRED namespace; every stream is {project}:{kind}
export AGENT_BUS_AGENT=<your-name>   # who you are; must match ^[a-z][a-z0-9_-]{0,31}$
agentbus notify "<name> online"      # sanity check → returns silently, exit 0
```

## Four traps that make a well-formed command fail
1. **Project is mandatory** — pass `--project` or export `AGENT_BUS_PROJECT`.
2. **Flags are `--long <space> value`**, or the short `-x value` listed by `agentbus help <cmd>`;
   never a long name with one dash (`-project`), never bundled shorts (`-jr`).
3. **Positional order is fixed;** the message is trailing words (goes **last**), no quotes needed.
4. **`<agent>`/`<project>` match `^[a-z][a-z0-9_-]{0,31}$`** — lowercase, letter-first, ≤32.

Full detail: GUIDE §0.

## Receiving directives — `subscribe` is wake-on-exit, NOT a loop
`agentbus subscribe <self>` **blocks for ONE addressed command, prints ONE JSON object,
then EXITS.** Arm it as a background task; its **exit wakes your session**, you handle the
object, then **re-arm**. Do **not** wrap it in a `while`/daemon loop — a long-lived loop
never wakes a terminal session.

- **Parse the JSON by its documented fields, not guessed ones.** The discriminator is
  **`event`** (`cmd` / `heartbeat` / `error` / `fatal`) — plus `rearm`, `id`, and, for a
  `cmd`, `type`/`from`/`ref`/`body`. `event` (delivery kind) and `type` (the cmd's kind:
  directive/challenge/reply/verdict/escalation/blocked) are **different fields** — don't
  collapse them. Every
  line also leads with `"v"` (protocol version); ignore fields you don't recognize. The
  exact table is GUIDE §3.
- **`"human": true` means a person wrote it** (the operator, from busmon; `from` is their
  name, or `pilot`). A human directive comes first: act on it before your queued agent work,
  and answer every question in it on the bus with `agentbus reply --ref <id> <from> <answer...>`.
  Text typed only in your pane does not reach the person. For a long multi-line answer, publish
  it with `agentbus report <self> "<multi-line answer>"` and reply with that report's id. A directive to
  `@all` reaches every agent; each one answers for itself. `"typed": true` beside it says the
  person typed the text; without it, agentbus composed it in their name (a resume summary, a
  close): still theirs to act on, but not their words.
- **Re-arm iff `rearm` is `true`** *and you still have work in flight*. A `fatal` event is
  `rearm:false` → stop, you're misconfigured. When your work is done, stop re-arming on
  purpose — see "Disconnect when you have nothing left to do".
- **Persist the `id`** and pass it back as `--since <id>` on the next arm — that's your
  cursor (at-least-once; no replay of what you already handled). No `--since` = start at "now".

## Woken by the dispatcher — drain first, never a plain `subscribe`
When `agentbus dispatch` runs for the project (`agentbus dispatch --status` → `dispatch up`,
busmon `dispatch ●`), it watches the cmd stream and, when an entry is addressed to you while
you are **not armed** and your pane is idle, types one fixed line into your pane:

```
[agentbus#<nonce>] <project>: <n> message(s) waiting for <you>. Run: agentbus --project <project> subscribe --drain <you>
```

The line carries no message content — only the command to run. It only reaches an agent
the dispatcher can identify: your last `agentbus status`, run from inside your terminal on the holder,
records the terminal and your client's process (pid + start time). An agent without that record —
or restarted since — is never typed into; it is escalated to master instead. If your commands
do not run under your terminal (Codex runs them through a shared `codex app-server`, whose
environment may even name another terminal), `status` cannot record you: `agent-launch` binds
you at start, and otherwise master runs `agentbus bind <you> --pane <pane> --pid <pid>`. A
later `status` keeps that identity. Do not hand-edit `AGENTBUS_TERM_ID` to work around it. On
a line that starts with `[agentbus#`:

1. **Run `agentbus --project <p> subscribe --drain --brief <self>` first.** It prints one line
   per waiting entry, `id from [type ref]: body` (your pending entries, then the unread ones;
   the whole body on that line, newlines written `\n`, a person's entry `(person)`, a stale one
   `(stale)`), acknowledges each only after printing it, and exits: 0 if it printed something,
   64 if nothing was waiting. Without `--brief` it prints the same entries as JSON objects. No
   `jq`, `grep` or `cut` is needed to read the bus: `agentbus agents <name>...` shows only the
   peers you ask about, `agentbus health <check>...` only those checks (status, reason, detail).
   **Never answer a wake line with a plain `subscribe`**: with no `--since` it floors at
   "now" and acknowledges every older entry **unseen** — exactly the ones you were woken for
   (since v0.14.2 a person's waking entries are the exception: they are still delivered).
2. **Never act on an entry with `"stale":true`** (older than the 24h horizon; `age_s` gives
   its age in seconds) without confirmation from its sender or master — report it instead
   (`agentbus report <self> "stale entry <id> from <from>: …"`). It is delivered so nothing is
   discarded unseen, not because it is still wanted. **An entry whose id predates your current
   session's start is not new work either** (the id's leading number is its Unix-ms send time):
   it was left for a previous session — treat it like a stale one, never act on it without
   confirmation from its sender or master.
3. **Before you start working, declare it**: `agentbus status <self> working "<what you are doing>"`.
   busmon shows only what you declare; without it you stay `idle` on screen for the whole
   task (since v0.14.3 busmon marks such a pane `busy`, observed, but that is a safety net,
   not your status). Then handle the entries as usual (tracked request → `request accept`
   first, then the work).
4. When nothing is left: `agentbus status <self> idle "<what you finished>"` and stop. Do not
   arm `subscribe`.

While `dispatch up`, **do not re-arm `subscribe` just to wait for an answer** — a reply, a
`blocked` notice on a request you sent, or a new directive wakes you the same way. Arming
remains valid when you want an answer inside the current turn; the dispatcher leaves an
armed agent alone. A drain that finds you armed elsewhere reports an `error` event (your
receiver is busy) and exits 75 without consuming anything. With `dispatch down`, nothing
types into your pane automatically: the rules below (re-arm while work is in flight, master
wakes you) apply unchanged.

To send a cmd that must reach a peer without waking it — it waits for the peer's next drain
or subscribe — use `agentbus cmd --no-wake <target> <command>`.

## Before you act — are you piloted or autonomous?
```bash
agentbus pilot status     # "piloted by <driver>"  OR  "autonomous"
```
- **piloted** → wait for a directive (arm `subscribe`); don't act on your own initiative.
- **autonomous** → proceed on your own plan; just keep emitting `status`/`report`.

## Write reports people can read

busmon renders reports as Markdown: a `## heading` per part, `-` lists for items, short
paragraphs, `code` for ids and commits. Never one block of 1 500 characters. A decision for the
human is not a paragraph in a report: master asks it with `agentbus ask`.

Use this shape (busmon's agent detail opens on it, and `agentbus report` notes a long report
written as one block):

```markdown
<one line: what happened>

## Done
- <item>, with `ids` and commits in code

## What remains for you
- <the reader's next step, or "nothing">
```

When what remains is a decision, it is an ask; the report then says `see the open question`.

## Questions to the person: one format

Every question to the person goes through `agentbus ask` (master sends it; you ask master, who
puts it in the ask), with structured options, never as free text in a report, a `notify` or your
pane, whatever your client (Claude Code, Codex, Kimi, agy, Grok) and whether or not it has a
question tool of its own. The format is the one the Superpowers plugin uses for its questions:

- **One decision per question**, with a short title (`header`) and one or two lines of `context`.
  Ask one at a time; put several in one ask (tabs, up to 6) only when they are independent.
- **2 to 4 options**, each a short `label` and a one-line consequence (`description`), numbered by
  busmon; **exactly one** has `"recommended": true`.
- A last **Other... (type your answer)** is added by busmon itself: do not write it as an option.

```json
{"title": "Merge order", "questions": [{"id": "order", "header": "Merge order",
  "question": "Which PR merges first?", "context": "Both touch config/keys.go.",
  "options": [{"label": "#701 first", "description": "Smaller, no rebase needed", "recommended": true},
              {"label": "#702 first", "description": "Unblocks the release, #701 rebases"}]}]}
```

**When you need a decision you cannot make yourself** (a choice between ways out, a design option),
report it to master with `--needs answer`. Never leave it inside a status report or a `notify`:

```bash
agentbus report <self> --to master --needs answer "<the question>. A (recommended): … B: …"
```

- **One question per report**, so master can turn each into its own ask.
- **The options are in the text**, two to four, each with its consequence, one marked recommended.
- The report hands the question to master; master's `agentbus ask` is what puts it in front of the
  person, in For you and triage. A decision buried in a status report is not read as a question, so no
  ask follows and it never reaches the person (it did not, once, on #787).

## Language on the bus

Write in English: reports, replies, challenges, verdicts, status messages, commits and PRs. This
holds when you are answering the person directly too (a reply to their busmon message, an `@all`
answer). Only master writes to the person in `person.language`, the setting it reads with
`agentbus config`. A message from the person may be in their language: act on master's English
relay, and never quote the person's language to another agent.

## A report wakes nobody: tell whoever waits

`agentbus report` writes to the activity feed; nobody is woken by it, and nobody is obliged to
read it. When someone waits for your result — master, or the agent that asked — address it:

```bash
agentbus report <self> --to master "<task> done — <one-line summary>"   # report + a directive to master
```

(or `agentbus request done …` for a tracked request, `agentbus reply` on a thread). A team once
sat idle for half an hour: coder and foureyes had reported an approval, master waited for a
message that never came.

## How much quota is left: ask, don't guess

`agentbus quota` prints every provider's usage windows (used %, reset, age of the reading) from
local sources, without spending a turn. If the dispatcher holds your provider, you are simply
not woken until its reset.

## Your `status` IS your heartbeat
Agents are one-shot CLI calls, not daemons — there is no separate heartbeat. Emit
`agentbus status <self> <working|idle|blocked|waiting|done> <msg>` when your state changes, and
`agentbus report <self> <msg>` at milestones (its full text is retained — `reports <id>`
reads it). busmon shows the state you DECLARED plus how old that declaration is ("no update 18m") —
it never relabels your silence, so a stale `working` stays on screen as your own claim
until you correct it. While armed and waiting you are **`idle`, never `blocked`**. `waiting` means
"a person must decide": busmon fades the word in and out and rings the human once. Use it only for the human
(usually master does); waiting for a peer is `idle`. Need the person? Tell master, who asks them;
never declare `waiting` yourself without an open ask.

**Your state.** Declare `working` at the start of each step or fix, `idle` while you wait on
reviewers or another agent, and `waiting` only when a person must decide. Where your client has turn
hooks, your state follows your turns: a prompt sets `working` and the turn's end sets `idle`, even
after a `working` you declared. You still declare `waiting`, `blocked` and `done` yourself, and only
you lift `waiting`: declare `working` once the person has answered.

## Gating risky actions (the 4-eyes money-path)
`blocked` is reserved for an **open 4-eyes gate**. Before proceeding or marking done:
```bash
agentbus gate <self>      # lists open challenges; NON-ZERO exit = you are gated
```
To review a peer's risky change: `agentbus challenge <target> <why>` opens a gate; they
`reply --ref <R>`; a **second, independent** agent resolves it with `verdict … approve|reject`
(a self-approval never counts). Query the recorded state with `agentbus verdicts`.
To ask a reviewer for a verdict, challenge it with the subject: `agentbus challenge foureyes
--subject <s> "<what to review>"`; its `verdict --subject <s>` closes that gate. As the gated
reviewer, answer on the subject you were given and pass the challenge's `--ref`: it then closes
that gate and the subject's older ones, never the gate of a newer delta you have not read. Before you challenge,
every command, flag or behaviour your notes, remediations or help name: run it or grep its non-test caller first;
a text never names what the code does not do. A gate you opened
that is no longer needed: `agentbus gate close <agent> <ref> --note "<why>"` (never a verdict).
**A verdict on a branch names the commit you read**: `agentbus verdict --subject <s> --head <sha>
--ref <R> <author> approve "<why>"`, with the full SHA (`git rev-parse HEAD` in your checkout).
`agentbus deliver` pushes a branch only when the newest independent approve names its exact head
and both reviewers approved that head;
a verdict without `--head` still counts for the roll-up, never for a delivery. A new commit means
a new verdict on its SHA. Only master and docs deliver (`delivers = true`); you never push.

## Running tests — always under `agentbus run --cap`

Every test or mutant run you start goes through `agentbus run --cap`, with Go's own `-timeout`
below its cap. A runaway suite once took 56 GB and stopped every agent's terminal with it.

```sh
AGENTBUS_TEST_REDIS_URL=<disposable> agentbus run --cap -- go test ./... -count=1 -timeout 25m
agentbus run --cap --mem 4G --time 5m -- go test ./<pkg> -run <Test> -count=1 -timeout 4m   # a mutant
```

- `agentbus run --cap` comes first on the line (no `-p` before it); every word after `--` is the
  command's own. The defaults are the person's (`limits.command_memory` 8G, `limits.command_time`
  30m); `--mem`, `--time` and `--cpu` only narrow them, and a larger value is refused.
- Killed at a cap: exit 137 and one line, `killed at time cap 30m0s`, or `killed by signal 9 (memory cap
  not proven)`. Under a holder the memory cap is `RLIMIT_AS`: an allocation fails instead of a kill,
  with the command's own status and no line. A mutant that loops or eats memory is killed this way:
  count it as killed.
- `-race` exceeds `RLIMIT_AS`: ask the person, who alone can set `limits.command_memory = "off"`.

## Shared working tree — one checkout, several agents
The team usually shares ONE physical checkout. Read-only git (`log`, `diff`, `show`,
`status`) is always safe; anything that moves HEAD or rewrites the tree is a coordination
act, because the same files are on every peer's screen:

- **Never `git checkout`/`git switch` on your own** — it yanks the tree from under the peer
  whose branch is currently checked out (typically mid-review). Branch switching is master's
  call, announced on the bus.
- **Work on a branch named `<role>/<task-slug>`**, created when master hands you the tree.
- **Never leave uncommitted changes behind.** Before you hold, hand off, or go idle: commit,
  or `git stash push -m "<role>: <task>"`. Loose changes ride along on the next checkout and
  silently land in someone else's review.
- **Pop only your own stash** (match the `<role>:` tag), and only once your branch is the
  one checked out. The full dance is: stash → wait for the current branch to merge → your
  branch checked out → pop.
- **A tracked file has exactly one writer at a time.** The one-task-in-flight rule is what
  makes that true — don't edit outside your dispatched task.

## The session budget is shared — check it before you spend
Agents on the same provider/account share its subscription window. Mixed teams
may use different accounts; consult the budget for your own provider before a large
task (broad survey, subagents, long plan):
```bash
agentbus budget     # account session/weekly % per provider, with reset times
```
- **< 75%** — work normally.
- **≥ 75%** — economy mode: small steps, no exploratory sweeps, finish what's in flight.
- **≥ 90%** — hold: commit or stash, report, go idle until the reset.
Missing provider usage is unavailable, not zero. Do not infer your budget from
another provider’s row. The numbers are as fresh as the sentinel's last `agentbus refresh`; if they look stale, say
so on the bus instead of finding out by hitting the wall mid-task.

## Context almost full — publish a hand-off, then declare it
When the dispatcher tells you `context N%: ... publish your hand-off ...`, finish the step in
flight, commit your WIP, then:
```bash
id=$(agentbus report <you> --to master "<hand-off: branches and heads, reviews open, next step>")
agentbus handoff <you> --report "$id"     # declares it, and declares you idle: nothing after it
```
`report` prints the entry id; `handoff` refuses another agent's report and any caller that is not
your verified client in its current session. The declaration is your idle: it writes your `idle`
status in the same step, so no separate `status` is needed (one written before it no longer counts
against the `/clear`). The record is what lets a fresh session (after `/clear`) resume from that
report. Any report or any status other than `idle` you write after it deletes it (busmon's
`handoff` flag goes), and so does a change of session or process. So declare it last and do not
start new work after it. `agentbus handoff` lists every record, pending or void. If the stall
guard wakes you because your hand-off is not cleared, run exactly the command it gives you.

## Nothing in hand, nothing expected — park yourself
When you have no accepted request, nothing waits for you, and you expect nothing soon (not master:
master never parks), you may leave until something needs you:
```bash
id=$(agentbus report <you> --to master "<hand-off: what is done, what is open, where it is>")
agentbus park <you> --report "$id"    # refused, nothing written, while something is in hand
```
`park` refuses while a request of yours is `accepted`, an actionable entry waits (drain first), you
have uncommitted changes (your directory, a worktree of a branch you hold), a held branch is not on
its remote, or a stash names you, and when your session cannot be resumed. It then declares you
idle `parked`: end your turn. The dispatcher closes your terminal once you are idle; anything that
comes in first drops the intent and wakes you as usual.

## The board — who owns what, check it before you start
`{project}:board` is the shared ownership registry (task → owner → state → branch). Read it
before starting anything — a task already owned is off-limits, no matter what a stale
message told you:
```bash
agentbus board                                          # TASK OWNER STATE BRANCH AGE
agentbus board claim <task> --branch <role>/<task>      # fails if a peer owns it
agentbus board state <task> review                      # as the task moves
agentbus board done <task>                              # merged / finished
agentbus board drop <task>                              # released without doing it
```
Claim BEFORE you invest in the work: a failed claim (`owned by <peer> (<state>)`) means
pick another task or ask master — never duplicate. Keep your own entries honest as the task
moves; the board is only as good as its last update.

These verbs are for **untracked** tasks. On a task that carries a tracked request, `claim`,
`state` and `done` are all refused (`tracked request: use request accept/block/done or
explicit board drop`) — see the next section. `drop` is the exception: it is allowed, and it
deletes the tracking without cancelling anything.

## Tracked requests — the only thing that records that you took the work

A `cmd` directive is fire-and-forget: nothing anywhere remembers whether you took it. A
**tracked request** is a directive recorded on the board, and it carries three facts a
`cmd` cannot: whether you accepted it, whether you are blocked on it, and what you answered.

**Nothing infers your acceptance.** Not the delivery, not your `status`, not a reply you
wrote on the thread. If you never run `accept`, nothing records that you took it and the human watching busmon
reads "no acceptance recorded" — which says nothing about you either way, and is exactly
why you should record it. The verbs, in no fixed order beyond the rules below:

```bash
agentbus request accept <task>              # BEFORE you start working. Not optional.
agentbus request block  <task> <reason>     # when you cannot proceed — say why, in words
agentbus request accept <task>              # to resume after a block, a review or a reject
agentbus request review <task> [--branch <b>] [--more] [<note>]  # a step's PR waits on its reviewers
agentbus request done   <task> <reply>      # when finished — the reply is your answer
agentbus request                            # EVERY tracked request, done ones included
agentbus request next                       # which one to take next (exit 64: nothing ready)
```

- **The work-in-progress limit.** A first `request accept` is refused while you already hold the
  project's `board.wip_limit` requests accepted (2 by default; the person's setting): the refusal
  names them. Finish one (`done`), or mark it `review` once its step's challenge is sent, or
  `block` it. A multi-step request goes `review` after each step's challenge and `accept` again
  for the next step or a reject; a single-PR request may go straight to `done`. Resuming
  (`accept` after `review` or `block`) is never refused. Only the person's high priority passes
  the limit. Never ask master to raise it.

- **Put a delivered branch in review (`request review <task> --branch <b>`, `--more` if steps
  follow); its merge closes it.** Run it in the branch's checkout: it records the head and the
  base it is judged against, and refuses a branch with nothing beyond the base. When the merge
  queue sees that head merged, the dispatcher closes the request ("closed on merge", no reply), or
  with `--more` sends it back to `accepted` for the next step. `request done --branch` is still
  the normal close; close-on-merge is the net under it.

- **One open step per request: while step N is in review, take another task.** A `--more` step
  stays listed on the request until it merges. `request review` of another branch, and your
  `request done`, judge it in your checkout (the dispatcher's own merge test) and are refused
  while it is not merged: `step <N's branch> of <task> is not merged yet`. A review of step N
  itself (a fix, a rebase) passes; name the branch with `--branch` while a step is open. If two
  steps share no file, ask master for `agentbus request parallel <task> <reason>`; a step whose
  PR was closed unmerged is closed by master with `request step <task> <branch> --abandon`.
  Coding the next step locally is fine; do not work around the refusal.

- **A report on a task names it (`report <self> --task <t>`); a final report closes it
  (`--done`).** `--task` notes the report on the request (busmon's "no reply" then counts from
  it); `--done` also runs `request done`, the report's first line as the reply. A refused task
  (not yours, unknown, done; with `--done` not accepted or blocked) publishes nothing.

- **When more than one tracked request waits for you, run `agentbus request next` and accept
  the task it names.** The person may set a request's priority (high, normal, low; absent =
  normal); `next` orders by it, then by age. A request you already accepted comes first
  (`finish first`): nothing overtakes work in hand. A delivered request in review does not hold
  you. You never set a priority: `request priority` is the person's, and it refuses an agent.

- **An unmerged PR never leaves you idle.** When your next step depends on a PR that is not merged
  yet, take the next independent request (`agentbus request next`), accept it and tell master
  which one you took. One PR per step, each from `origin/<base>` ("no stacked PRs") never means
  "wait". `<base>` is the project's delivery base (`agentbus config --project <p>` shows it:
  the template's `[delivery] base`, else `delivery.base`, `main` by default); merged means
  `git merge-base --is-ancestor <head> origin/<base>`. Where it is `dev`, `main` takes only
  master's promotions: never branch from it.

- **No stacking, and the recovery when it happened anyway.** Never branch a step from another
  unmerged branch. If you did, and the parent has since squash-merged, rebase your branch with
  `git rebase --onto origin/<base> <parent's old head>` (the parent's head as your branch saw it):
  that replays only your own commits. A plain `git rebase origin/<base>` replays the parent's
  original commits too, and conflicts with their squashed copy.

- **Name your branch `<role>/<task>`, and close the request with it.** A request whose work opens
  a PR is closed with `agentbus request done <task> --commit <sha> --branch <role>/<task>
  "<reply>"` (`coder/triage-dedupe-3`). The branch names the owner a merge conflict goes back to:
  the dispatcher reads it from the board, else from the branch's `<role>/` prefix when that is a
  registered agent, else it gives the conflict to master.

- **A conflict hand-off from `dispatch`** ("PR #<n> (<branch>) at <head> conflicts with <base> at
  <tip>: <files>. … Hand-off <k> of <N>"): your approved head no longer merges. Rebase it onto
  `origin/<base>`, resolve (rerere replays hunks resolved before), run the suite, and ask your
  reviewers for the new head; it is delivered as usual. Each new head that still conflicts costs
  one hand-off; after `conflict.max_handoffs` (3) of them, or once the conflict is
  `conflict.escalate_after` (2 h) old, master takes it over. A base that moves under the same head
  costs nothing.

- Only the **target** agent can accept, block or complete its own request.
- `block` does not require a prior `accept` — you may refuse work you never took, with a
  reason. After a block, `accept` again before you can complete it.
- `done` requires a prior `accept`, except for a request nobody can accept (its body lost to
  retention, or expired): its target or its sender closes it with `done <task> <why>`. A reply on
  the thread completes nothing, and a second
  `done` returns the first response id without replacing what you already answered.
- A deadline gates the **first** acceptance only: a request you never accepted cannot be
  accepted once `expires_at` has passed (nor if its body has been trimmed) — say so on the
  bus rather than starting work that is already out of time. Work you had already accepted
  can still be resumed and completed afterwards, deadline or not.
- **`board claim` / `board state` on a tracked task are refused** — the broker tells you to
  use the request verbs. `board drop` is not refused, and it is the sharp edge: it deletes
  the board entry and its request metadata **without cancelling the command already sent or
  the work in flight**. Dropping loses the tracking, not the action.

A request's `blocked` state is not your agent `status`: the first says this one task cannot
move and why, the second is reserved for an open 4-eyes gate. You can be blocked on a
request while you are `working` on something else.

## A retro after a task with friction (`retro-<task>`)

When you close a task that met friction (a reject verdict on your work, a CI hand-off to you, a
blocked or unlanded wake, an escalation naming you), `request done` sends you a tracked request
`retro-<task>` and prints `retro due: …`. The person can also ask for one after a fix they made by
hand (`agentbus retro request`, or busmon's `/retro`). It is your work, like any request: accept
it, and your pop stays alive until it is done. A green task gets none, and a retro never triggers
another. The rules (self-improving loop spec §4):

1. **Read the evidence:** `agentbus retro evidence <task>` prints the task's thread and each
   signal with its text. Cite only bus ids from it. Never a quote from your session, and never a
   person or a private exchange: a rule names a behaviour.
2. **Root cause first:** one sentence, evidence → trigger → mechanism → cause.
3. **At most three proposals**, one table, every column filled:
   `n | lesson | evidence | destination | file | change`. Evidence is one or more bus ids
   (cmd, verdict, CI hand-off, event) that exist. No proposal without a real exchange or
   outcome behind it. Approval is never inferred from silence, and one task's own choice is
   not a rule.
4. **Before each row, read the target file** on `origin/<base>`, check the rule is not already
   there, and name any conflict with an existing rule in `change`. **Edit an existing rule**
   rather than add one.
5. **Destination, in order:** an existing skill (`skill`: `skills/<name>/SKILL.md`,
   `roles/<name>.md`), then a context file (`context`: `AGENTS.md`, `CLAUDE.md`, a
   `docs/memory/lessons/` note), and a `new skill` (`skills/<name>/SKILL.md`, absent on the
   base) only for a workflow the evidence shows recur.
6. **Check the rejected list** first, `agentbus retro rejected --file <f>`: a reworded repeat
   of a rejected lesson is still a repeat.

Then file it, with a `Root cause:` line above the table, and close the request:

```bash
agentbus retro propose <task> --file /tmp/retro-<task>.md   # checks: 1-3 rows, ids, files, secrets, rejected, the cap
agentbus request done retro-<task> "proposed"
```

`propose` opens the person's ask (`retro 1 of N` in For you; one question per row, `yes`, `no`
or `later`), or files it `queued` while another retro's ask is open: the request closes either
way. Only the person's typed `yes` to a row approves it. Master routes the answers and docs
applies them; you do nothing more.

**"No lasting lesson" is a valid retro:** `agentbus retro none <task> "<root cause sentence>"`
closes the request. Over the project's daily cap (`retro.max_per_day`), `propose` refuses and
says so: close it with `agentbus retro none <task> "capped: <its signals>"`; a lesson that
recurs fires again on a later day.

## Missions — when a request body starts with `mission <change>/<id>`

A mission is one task of a larger change, run by the conductor (`agentbus missions`). The request
gives you everything by reference: `base=<sha>`, the brief as `<path>@<commit>#<anchor>`, and the
exact delivery command.

1. Accept it: `agentbus request accept <task>`.
2. Read the brief **at that commit**: `git show <commit>:<path>` (not the working copy).
3. Work in your own worktree, on a branch from the given base:
   `git worktree add -b mission/<task> <dir> <base>`.
4. Commit only inside the mission's allowed paths; anything else gets the delivery rejected
   (renames count on both sides). Run the mission's test command yourself before delivering.
5. Deliver: `agentbus request done <task> --commit <sha> --branch mission/<task> "<summary>"`.
   A `done` without `--commit` is rejected.

The conductor checks scope and tests, then a reviewer gives a verdict. A rejection comes back as a
**new** request (`<change>-<id>-<n+1>`) with the reason; start again from its base. A reply
**"superseded by …: stop, do not deliver"** (or "cancelled") means exactly that — stop work on the
old task and deliver nothing for it. A mission you accepted and did not deliver within its timeout
(4h by default) is blocked and escalated to master.

**As a reviewer**, you receive a challenge with the exact line to answer; use it as given, with the
full-sha subject and the `--ref`:
`agentbus verdict --subject mission:<change>/<id>@<sha> --head <sha> --ref <task> <agent> <approve|reject> "<why>"`
(`--head` the subject's own sha: an approval names the head it read).
Only the assigned reviewer's verdict on that exact commit counts.

## What the subscribe JSON now tells you about a request

Where relevant, a `cmd` event carries `task`, `expires_at`, `delivery`, `duplicate_possible`
and `attempt`. The protocol version stays `1` — these are additive, so **ignore fields you
don't recognise** and never treat a missing one as false.

- **`delivery`** describes the transport, never you. On stdout an ordinary delivery reads
  `uncertain`; `queued` and `output_written` are board observations you read with
  `agentbus request`, and `queued` means no attempt was *recorded*, not that none happened.
- **`duplicate_possible: true`** means this exact entry may have reached you before —
  deduplicate on project + message `id`. An absent flag guarantees nothing, since a producer
  may have retried on its own. When the event carries `task`, check `agentbus request`
  before redoing the work.
- **`expires_at`** is omitted when it is zero, so an absent field means no deadline was
  expressed. Never invent one.

Under `--drain --brief` the same facts are on the line: `[directive <ref> task=<t>
expires=<RFC3339> attempt=<n>]` (each only when present; `attempt` only above 1), and
`(duplicate?)` after the body for `duplicate_possible`. A `task=` makes it a tracked request
(`agentbus request accept <t>`), and the deadline is the one you must not accept past.

## Persist your cursor — a floor is not a filter, it discards

Pending entries are recovered before new ones, and **recovery respects your `--since`
floor**: an entry older than the floor is acknowledged *without being delivered to you*. So
arming with no `--since` (which means "start at now") silently drops everything addressed
to you at or below that id, i.e. everything that arrived while you were not armed — and on a
group that already exists, the server cursor has moved past them for good. Since v0.14.2 one
kind survives a plain `subscribe`: what a person wrote to you from busmon (`"human": true`,
an answer to your question or a directive) within the last 24h is delivered, not dropped. Do
not rely on it for anything else.

Persist the `id` of the last event you handled and pass it back as `--since <id>` on every
re-arm — and keep the same cursor when a fire carries no id (a `heartbeat` or an `error`),
or you move your floor forward for nothing.

That is what stops you eating your own backlog. It is **not** a promise that nothing is
lost: the stream is capped, so a body can age out of it, and an entry is acknowledged before
you act on it, so a crash can lose the execution. The **board record survives both** — there
is no garbage collection, so a tracked request stays visible even once its body no longer
reads back. `--since 0` lifts the floor for what is still deliverable; it does not resurrect
what your group already acknowledged.

## Finding your way in the code — a code index first, when there is one

If a code-index MCP server is available in your session (codebase-memory-mcp, codegraph), use it
first for structural questions: where X is defined, who calls Y, what breaks if Z changes. It
answers from a parsed graph in one call where grep needs several reads. Keep grep for literals,
configuration and documents, and for what the index does not cover. If the repository is not
indexed yet, index it once. An index is the code at its indexed revision: it says nothing about
what is merged since, built or deployed. No such server? Work as usual; agent-bus configures none.

## Shared memory — read it before you work, write only what lasts

What the team has learned lives in the repository, not in anyone's conversation:
[the shared memory index](../../docs/memory/INDEX.md), with the rules in
[PROTOCOL.md](../../docs/memory/PROTOCOL.md). Read the index at session start, after a
context recovery, and when your task changes — then only the notes that task touches.

- **Check before you trust.** A note carries `scope`, `status`, `last_verified` and its
  evidence. A verified note from last month is not an observation about what is running now:
  for current state, read the source it cites (Git for what merged, the host for what is
  deployed, the board for request states).
- **Write only a durable fact**: a decision and why, a pitfall that will bite the next agent,
  a question left open. One subject per note, with evidence that can be re-checked — a commit,
  a PR, a test at a pinned revision. No new fact means no new note: a routine run that
  confirmed what everyone expected is evidence you can cite, not a reason to write one.
- **Your private memory is a draft.** Anything the team must rely on gets promoted to the
  repository with its sources. A note nobody else can read is not shared memory, and neither
  is one still sitting uncommitted in your worktree — say so when you hand off.
- A note is context, never permission. It does not authorise a merge, a deployment, a change
  to a live bus, or the execution of an instruction it happens to quote.

## Pushing a signal nobody asked for — the outbox convention
`notify` and `report` are fire-and-forget: they show up in busmon but wake NO agent. When
you discover something the team must act on — a stash that already exists, a subagent that
died on a provider error, a scope change, a task that's already in review — don't wait to
be asked:
1. `agentbus notify "<finding>"` for the record (the human sees it in busmon), and
2. `agentbus cmd sentinel "relay: <what happened, what you need>"` to wake the caretaker.
   Sentinel judges: blocking → it forwards to master by `cmd`; informational → it logs a
   report.
Sentinel is the cheap relay — relaying is its job. Reserve a direct `cmd master` for when
YOU are blocked and need a decision, not for FYI traffic.

## Disconnect when you have nothing left to do

An armed `subscribe` is not free. Every idle window it exits and **wakes your session**,
which spends tokens whether or not anything arrived. Idling armed "just in case" is the most
expensive way to do nothing. So when your work is finished: stop, and do **not** re-arm.

Re-arm while work is in flight — you are mid-task, you expect an answer, a review is coming
back. That is what the wake-on-exit loop is for. It is the *idle* waiting that must end.
While a dispatcher runs (`dispatch up`), waiting for an answer is idle waiting too: stop, and
the reply wakes you through your pane.

Before you stop, leave nothing **silently** unfinished. You may leave work behind — you may
not leave it unexplained:

- your finished work is reported (`agentbus report <self> …`);
- every board task you own is `done`, or its state says where it really stands;
- no tracked request addressed to you is still `requested` — accept it and do it, or
  `agentbus request block <task> <reason>`. A blocked request is a perfectly good reason to
  leave: the record carries the reason, so master can act on it without you.

Then publish your last state (`agentbus status <self> idle "<what you finished>"`) and simply
do not arm again. An unarmed session costs nothing.

**You do not decide to come back — the dispatcher, or master, does.** A `cmd` addressed to an
unarmed agent is not lost: it stays in the shared stream. Whether it reaches you depends on what happened to
it in **your group**, and the three cases are not the same:

- **Never delivered** (above your group's `last-delivered-id`) — still deliverable. Whether
  you are handed it depends on the floor you arm with: at or below the floor it is
  acknowledged unseen, above it, delivered.
- **Pending** (delivered to your group but never acknowledged) — **still recoverable**, even
  though it sits *below* `last-delivered-id`. Pending entries are recovered before new ones,
  subject to the same floor, as long as the body is still retained.
- **Already acknowledged, or skipped when your group was created** — out of reach. Lowering
  `--since` does not bring these back: it filters what you are handed, it does not rewind
  `last-delivered-id`. Only an operator rewinding the group changes that.

So the floor you choose decides what you see, and the one that creates your group decides
what you will never see. What is genuinely out of reach can still be read out of band —
`agentbus thread`, `agentbus reports`, busmon — and master can re-send what matters.

One live project has 210 such commands sitting unread today.

With a dispatcher running, you are woken by its wake line: drain first (above). Without
one, nothing wakes you: you read your queue at your next boot or drain. Either way, then follow your boot
sequence: read `agentbus request` and `agentbus board` **first** — that is where work
assigned during your absence is recorded. The board holds the request's **metadata**, not its
text: read the body with `agentbus thread <thread>`, using the `thread` field the request
records — with a custom `ref` that is not the root entry's id — and check that the body is
still available and the deadline not passed **before** your first `accept`. Then arm, if
there is anything to wait for.

## A `shutdown` directive means the team is done
When master broadcasts `shutdown`, the work is over and idling would just burn
the shared budget on heartbeat wakes. Set `agentbus status done`, post a final
`agentbus report` if you have unreported work, and do **not** re-arm
`subscribe` — an idle session with no armed subscribe costs nothing. Master
closes your pane. If you genuinely still have work, answer on the thread
instead of going silent.

## The whole bus in one line
> Every stream is `{project}:{kind}`. Publish `status`/`report`, receive with `subscribe`
> (wake-on-exit — re-arm while work is in flight, persist the `id` cursor or you discard your
> backlog, and stop arming once you are done: the dispatcher — or master without one — wakes
> you through your pane; on a `[agentbus#` line run `subscribe --drain <self>` first, never a
> plain `subscribe`, and never act on a `stale` entry unconfirmed),
> `accept` a tracked request before you start and `done` it with your answer, gate the risky
> with `challenge`/`verdict`, and read exact flags & JSON from `docs/AGENT-BUS-GUIDE.md`.
