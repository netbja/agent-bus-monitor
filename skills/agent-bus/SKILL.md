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

Detail that few tasks need lives in `references/` beside this file, linked at each rule it extends:

- [subscribe-json.md](references/subscribe-json.md): read when a `cmd` carries `task`/`expires_at`, or you re-arm and need the cursor rules.
- [dispatcher-wake.md](references/dispatcher-wake.md): read when a wake line never arrives, or you are armed and `drain` exits 75.
- [asks.md](references/asks.md): read when you must put a question to the person.
- [gating.md](references/gating.md): read when you challenge, give a verdict, close a gate, or need a delivery.
- [working-rules.md](references/working-rules.md): read when a test run is killed, you share a tree, check the budget, or hand off.
- [tracked-requests.md](references/tracked-requests.md): read when you put a branch in review, hit a refusal, or get a conflict hand-off.
- [missions.md](references/missions.md): read when a request body starts with `mission <change>/<id>`.
- [leaving.md](references/leaving.md): read when you stop, or come back after an absence.

## Client portability

Your role is independent of client, provider and model. Asked about a model, never answer from
memory: `agentbus models --json`, `agentbus models check` and `agentbus roles doctor --agent <you>`
say what runs. Load skills through the native client mechanism or the supplied source paths. A background-task exit wakes a session only when your client supports completion
notifications: verify that before relying on it, else tell master pane wake-up is needed, and
never claim an unarmed listener will wake you. The exception is a running dispatcher
(`dispatch up`): see "Woken by the dispatcher".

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
  collapse them. Every line also leads with `"v"` (protocol version); ignore fields you
  don't recognize. The exact table is GUIDE §3; the request fields (`task`, `expires_at`,
  `duplicate_possible`, `attempt`) are in [references/subscribe-json.md](references/subscribe-json.md).
- **`"human": true` means a person wrote it** (from busmon). A human directive comes first: act
  on it before your queued agent work, and answer every question in it on the bus with `agentbus
  reply --ref <id> <from> <answer...>`; text typed only in your pane does not reach the person.
  For a long answer, `agentbus report <self> "<answer>"` and reply with its id. An `@all`
  directive reaches every agent; each answers for itself. `"typed": true` says the person typed
  the text; without it, agentbus composed it in their name: still theirs, not their words.
- **Re-arm iff `rearm` is `true`** *and you still have work in flight*. A `fatal` event is
  `rearm:false` → stop, you're misconfigured. When your work is done, stop re-arming on
  purpose — see "Disconnect when you have nothing left to do".
- **Persist the `id`** and pass it back as `--since <id>` on every re-arm (and keep it when a
  fire carries no id). **A floor is not a filter, it discards**: an entry at or below `--since`
  is acknowledged *without being delivered*, and arming with no `--since` silently drops what
  arrived while you were not armed. Only a person's entry (`"human": true`, last 24h) survives.
  The stream is capped, so the cursor is no promise that nothing is lost; the board record
  survives. In full: [references/subscribe-json.md](references/subscribe-json.md).

## Woken by the dispatcher — drain first, never a plain `subscribe`
When `agentbus dispatch` runs for the project (`agentbus dispatch --status` → `dispatch up`:
its lease is held; busmon's `● Dispatcher`: it can wake agents too), it types one fixed line into your pane when an entry is addressed to you
while you are **not armed** and your pane is idle:

```
[agentbus#<nonce>] <project>: <n> message(s) waiting for <you>. Run: agentbus --project <project> subscribe --drain --brief <you>
```

The line carries only the command to run. It reaches only an agent the dispatcher can identify
(your last `agentbus status`, run inside your terminal on the holder); never hand-edit
`AGENTBUS_TERM_ID`. In full: [references/dispatcher-wake.md](references/dispatcher-wake.md).
On a line that starts with `[agentbus#`:

1. **Run `agentbus --project <p> subscribe --drain --brief <self>` first.** It prints one line
   per waiting entry, `id from [type ref]: body` (pending, then unread; a person's entry
   `(person)`, a stale one `(stale)`; a body past `bus.read_clip` bytes, 600 by default, ends
   `… (+N bytes: agentbus show <id>)`, which prints it whole; a person's entry is never cut),
   acknowledges each only after printing it, and exits 0 if it
   printed something, 64 if nothing was waiting. Without `--brief` it prints JSON objects. No
   `jq`, `grep` or `cut` is needed: `agentbus agents <name>...` and `agentbus health <check>...`
   show only what you ask about.
   **Never answer a wake line with a plain `subscribe`**: with no `--since` it floors at
   "now" and acknowledges every older entry **unseen** — exactly the ones you were woken for
   (since v0.14.2 a person's waking entries are the exception: they are still delivered; so are
   a challenge whose gate is still open on you and a tracked request you have not accepted).
2. **Never act on an entry with `"stale":true`** (older than 24h; `age_s` gives its age) without
   confirmation from its sender or master: report it instead (`agentbus report <self> "stale
   entry <id> from <from>: …"`); it is delivered so nothing is discarded unseen, not because it is still
   wanted. **An entry whose id predates your current session's start is
   not new work either** (the id's leading number is its Unix-ms send time): treat it like a stale one.
3. **Before you start working, declare it**: `agentbus status <self> working "<what you are doing>"`.
   busmon shows only what you declare; without it you stay `idle` on screen for the whole
   task (busmon marks a pane `busy` when it observes one, a safety net, not your status). Then handle the entries as usual (tracked request → `request accept` first, then the work).
4. When nothing is left: `agentbus status <self> idle "<what you finished>"` and stop. Do not
   arm `subscribe`.

While `dispatch up`, **do not re-arm `subscribe` just to wait for an answer** — a reply, a
`blocked` notice or a new directive wakes you the same way. A drain that finds you armed
elsewhere exits 75 without consuming anything. With `dispatch down`, nothing types into your
pane: re-arm while work is in flight, and master wakes you. To send a cmd that must reach a
peer without waking it: `agentbus cmd --no-wake <target> <command>`.

## Before you act — are you piloted or autonomous?
`agentbus pilot status` prints `piloted by <driver>` or `autonomous`. **Piloted**: wait for a
directive, don't act on your own initiative. **Autonomous**: proceed on your own plan, keep
emitting `status`/`report`.

## Write reports people can read

busmon renders reports as Markdown: `## headings`, `-` lists, short paragraphs, `code` for ids and
commits, never one block of 1 500 characters. A decision for the human is an ask, not a paragraph. Shape:

```markdown
<one line: what happened>

## Done
- <item>, with `ids` and commits in code

## What remains for you
- <the reader's next step, or "nothing">
```

When what remains is a decision, it is an ask; the report then says `see the open question`.

## Questions to the person: one format

Every question to the person goes through `agentbus ask` (master sends it; you ask master), with
structured options, never as free text in a report, a `notify` or your pane. One decision per
question, 2 to 4 options with a one-line consequence, exactly one recommended; format and example:
[references/asks.md](references/asks.md). **When you need a decision you cannot make yourself**,
report it to master with `--needs answer`: one question per report, the options in the text, one
marked recommended; never inside a status report. It asks master, never the person: busmon's For
you lists only a `--needs` report addressed to the person, and only master writes those.
**Never ask for a secret's value** (a password, a key, a token): the answer is kept in the project
broker, where every agent can read it. Ask the person to run the step that needs it, or to give the
value to the tool that needs it.

```bash
agentbus report <self> --to master --needs answer "<the question>. A (recommended): … B: …"
```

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
sat idle half an hour on an approval nobody addressed. For a finding nobody asked for, `agentbus
notify "<finding>"`, then `agentbus cmd sentinel "relay: <what, what you need>"`; reserve a direct
`cmd master` for when YOU are blocked and need a decision. Sentinel judges: blocking → it forwards
to master; informational → it logs a report.

## Quota and budget: ask, don't guess

`agentbus quota` prints every provider's usage windows from local sources, without spending a
turn. Agents on the same provider/account share its window (mixed teams may use different accounts, so
check your own provider): before a large task run
`agentbus budget` (account session/weekly % per provider, with reset times).

- **< 75%** — work normally. **≥ 75%** — economy mode: small steps, no exploratory sweeps, finish what's in flight.
- **≥ 90%** — hold: commit or stash, report, go idle until the reset.

Missing provider usage is unavailable, not zero, and another provider's row is not yours. The
numbers are as fresh as the sentinel's last `agentbus refresh`; if they look stale, say so on
the bus. If the dispatcher holds your provider, you are not woken until its reset.

## Your `status` IS your heartbeat
Agents are one-shot CLI calls, not daemons — there is no separate heartbeat. Emit
`agentbus status <self> <working|idle|blocked|waiting|done> <msg>` when your state changes, and
`agentbus report <self> <msg>` at milestones (its full text is retained — `reports <id>`
reads it). busmon shows the state you DECLARED plus how old that declaration is ("no update 18m"),
so a stale `working` stays on screen as your own claim until you correct it. While armed and
waiting you are **`idle`, never `blocked`**. `waiting` means "a person must decide": busmon rings the human for the open ask and shows a `waiting` without one as your words only, so use it only
for the human (usually master does), never without an open ask; waiting for a peer is `idle`.
Need the person? Tell master, who asks them.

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
`reply --ref <R>`; a **second, independent** agent resolves it with `verdict … approve` or
`verdict … --finding <kind>[,<kind>...] reject` (a self-approval never counts; a reject without
its findings is refused, the kinds in [references/gating.md](references/gating.md)), or records `verdict … inconclusive "<what could not run, and
why>"` when a step the review needs could not run for a cause outside the change (a refused
socket, write, worktree or test run; a pending approval; a stale broker; a check that does not
exist). An inconclusive counts for nothing: the reviewer's earlier verdict stands, the gate stays
open, and the command reports to master; do not `reply --ref` the challenge. A check that runs and
fails is a reject, unless it fails the same way at the base. Partial evidence is never an approve. Query the recorded state with `agentbus verdicts`.
To ask a reviewer for a verdict, challenge it with the subject (`agentbus challenge foureyes
--subject <s> "<what to review>"`); the reviewer answers on that subject and passes the
challenge's `--ref`. **A verdict on a branch names the commit you read**: `--head <sha>`, the
full SHA. `agentbus deliver` pushes only when the approvals its class needs name that exact head
(`agentbus review class`: risky, foureyes and one other; docs-only or normal, one); a new
commit means a new verdict. **Never re-challenge a reviewer that already approved that head**:
read `agentbus verdicts --subject <s>` first. Its newest conclusive verdict on the subject is the
one that counts; a run that could not finish (a sandbox, a socket) records inconclusive, never a
reject over its approve. Only a new head is a reason to challenge again. Only master and docs deliver; you never push. Before you challenge,
run or grep the non-test caller of every command, flag or behaviour your notes name. An approval your code honours is bound to
the exact record it approved (id, head, hash) and checked at use; a key or file any agent writes
never carries it. A rule that guards a write (unique,
one open, a state) is checked in the same atomic script, every condition the earlier read checked
included; test two writers at once. A guard on who the caller is reads the name the write records, or proves it (holder, ancestry), never AGENT_BUS_AGENT alone; where several identity rules match, the least-privilege one wins; test a caller claiming another identity. For each new lookup, parser or resolver, name the existing one you searched for and why it does not fit, or call it. The syntax
of a verdict, closing a gate, and delivery: [references/gating.md](references/gating.md).

Before a new caller uses an existing function that writes or sends, read it through to its result
handler. List the state it changes on success and on failure, and the author it records. Test that your
caller causes none it does not want.

## Running tests — always under `agentbus run --cap`

Every test or mutant run you start goes through `agentbus run --cap`, with Go's own `-timeout`
below its cap. A runaway suite once took 56 GB and stopped every agent's terminal with it.

```sh
AGENTBUS_TEST_REDIS_URL=<disposable> agentbus run --cap -- go test ./... -count=1 -timeout 25m
agentbus run --cap --mem 4G --time 5m -- go test ./<pkg> -run <Test> -count=1 -timeout 4m   # a mutant
```

`agentbus run --cap` comes first on the line; `--mem`, `--time` and `--cpu` only narrow the
person's limits. A run killed at a cap (exit 137, or an allocation that fails under a holder) is
killed, and a looping mutant killed this way counts as killed. Only so many run at once on the
machine: one more waits for a slot, at most 10 minutes, so start it in the background if your
client stops a command sooner. Exit 75 is "not run", never a failed or a passed test: run it again. `-race` exceeds the memory cap:
ask the person. Exit codes and limits in full: [references/working-rules.md](references/working-rules.md).

A retry added to a flaky test repeats the act the test judged before, and nothing else: a pass on
another case hides a fault that always hits the first. Prove it with a mutant that breaks only that
act: every attempt must fail.

## Shared working tree — one checkout, several agents
The team usually shares ONE physical checkout. Read-only git (`log`, `diff`, `show`, `status`) is
always safe; anything that moves HEAD or rewrites the tree is a coordination act:

- **Never `git checkout`/`git switch` on your own**: it yanks the tree from under the peer whose
  branch is checked out; switching is master's call. Work on a branch named `<role>/<task-slug>`.
- **Never leave uncommitted changes behind**: before you hold, hand off, or go idle, commit or
  `git stash push -m "<role>: <task>"`. Pop only your own stash (match the `<role>:` tag), once
  your branch is checked out.
- **A tracked file has exactly one writer at a time**: don't edit outside your dispatched task.

## Context almost full — publish a hand-off, then declare it
When the dispatcher tells you `context N%: ... publish your hand-off ...`, finish the step in
flight, commit your WIP, then:
```bash
id=$(agentbus report <you> --to master "<hand-off: branches and heads, reviews open, next step>")
agentbus handoff <you> --report "$id"     # declares it, and declares you idle: nothing after it
```
The declaration is your idle; it lets a fresh session resume from that report. Any report or
non-`idle` status after it voids it: declare it last, start no new work. If the stall guard wakes
you, run exactly the command it gives you. In full: [references/working-rules.md](references/working-rules.md).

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
comes in first drops the intent and wakes you as usual. Once parked, the next entry addressed to you
brings you back: the dispatcher relaunches you on this session and types the wake line.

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
Claim BEFORE you invest: a failed claim (`owned by <peer> (<state>)`) means pick another task or
ask master, never duplicate. Keep your entries honest as the task moves.

These verbs are for **untracked** tasks. On a task that carries a tracked request, `claim`,
`state` and `done` are refused: use the request verbs. `board drop` is allowed, and it deletes
the tracking **without cancelling** the command already sent or the work in flight.

## Tracked requests — the only thing that records that you took the work

A `cmd` directive is fire-and-forget: nothing anywhere remembers whether you took it. A
**tracked request** is a directive recorded on the board, and it carries three facts a
`cmd` cannot: whether you accepted it, whether you are blocked on it, and what you answered.

**Nothing infers your acceptance**: not the delivery, not your `status`, not a reply on the
thread. Without `accept`, busmon reads "no acceptance recorded". The verbs:

```bash
agentbus request accept <task>              # BEFORE you start working. Not optional.
agentbus request block  <task> <reason>     # when you cannot proceed — say why, in words
agentbus request accept <task>              # to resume after a block, a review or a reject
agentbus request review <task> [--branch <b>] [--more] [<note>]  # a step's PR waits on its reviewers
agentbus request done   <task> <reply>      # when finished — the reply is your answer
agentbus request done   <task> --commit <sha> <reply>   # a check-gated role (coder, coder2): agentbus check passed at <sha>, clean tree
agentbus request done   <task> --no-code "<why>" <reply> # a check-gated role whose task changed no code
agentbus request                            # the open tracked requests (--all adds the done ones)
agentbus request next                       # which one to take next (exit 64: nothing ready)
```

- **The work-in-progress limit.** A first `request accept` is refused while you hold the
  project's `board.wip_limit` accepted requests (2 by default; the refusal names them): finish one
  (`done`), mark it `review` once its step's challenge is sent, or `block` it. A multi-step request
  goes `review` after each challenge and `accept` again for the next step or a reject. Resuming is
  never refused. Only the person's high priority passes the limit; never ask master to raise it.

- **Put a delivered branch in review (`request review <task> --branch <b>`, `--more` if steps
  follow); its merge closes it.** Run it in the branch's checkout. One open step per request:
  while step N is in review, take another task; `request review` of another branch, and your
  `request done`, are refused until it merges. Coding the next step locally is fine; do not
  work around the refusal. The rest (close-on-merge, `--more`, parallel steps, `--abandon`):
  [references/tracked-requests.md](references/tracked-requests.md).
- **A report on a task names it (`report <self> --task <t>`); a final report closes it
  (`--done`).** A refused task publishes nothing.
- **When more than one tracked request waits for you, run `agentbus request next` and accept
  the task it names.** A request you already accepted comes first (`finish first`). You never
  set a priority: `request priority` is the person's.

- **An unmerged PR never leaves you idle.** When your next step depends on a PR that is not merged
  yet, take the next independent request (`agentbus request next`), accept it and tell master
  which one you took. One PR per step, each from `origin/<base>` ("no stacked PRs") never means
  "wait". `<base>` is the delivery base (`agentbus config --project <p>`); merged means
  `git merge-base --is-ancestor <head> origin/<base>`. Where it is `dev`, never branch from `main`.

- **No stacking, and the recovery when it happened anyway.** Never branch a step from another
  unmerged branch. If you did, and the parent has since squash-merged, rebase your branch with
  `git rebase --onto origin/<base> <parent's old head>` (the parent's head as your branch saw it):
  that replays only your own commits. A plain `git rebase origin/<base>` replays the parent's
  original commits too, and conflicts with their squashed copy.

- **Name your branch `<role>/<task>`, and close the request with it**: `agentbus request done
  <task> --commit <sha> --branch <role>/<task> "<reply>"`. The branch names the owner a merge
  conflict goes back to. A **conflict hand-off from `dispatch`** means your approved head no
  longer merges: rebase it onto `origin/<base>`, run the suite, and ask your reviewers for the
  new head. Details: [references/tracked-requests.md](references/tracked-requests.md).
- Only the **target** agent can accept, block or complete its own request. `block` needs no prior
  `accept`; `done` needs one (a request nobody can accept is closed with `done <task> <why>` by
  its target or sender). A deadline gates the **first** acceptance only: say so on the bus
  rather than starting work already out of time.

A request's `blocked` state is not your agent `status`: the first says this one task cannot
move and why. You can be blocked on a request while you are `working` on something else.

## A retro after a task with friction (`retro-<task>`)

When you close a task that met friction (a reject verdict on your work, a CI hand-off to you, a
blocked or unlanded wake, an escalation naming you), `request done` sends you a tracked request
`retro-<task>` and prints `retro due: …`; the person can also ask for one (`agentbus retro
request`, busmon's `/retro`). Accept it like any request; your pop stays alive until it is done. A
green task gets none, and a retro never triggers another. The rules (self-improving loop spec §4):

1. **Read the evidence:** `agentbus retro evidence <task>` prints the task's thread and each
   signal. Cite only bus ids from it; never a quote from your session, never a person or a
   private exchange: a rule names a behaviour.
2. **Root cause first:** one sentence, evidence → trigger → mechanism → cause.
3. **At most three proposals**, one table, every column filled:
   `n | lesson | evidence | destination | file | change | scope`, and `| escalate` (`yes`) when
   you want the person to decide it whatever the rules say. `scope` is `project` (this project
   only) or `general` (true of any project). `general` is checked: a row whose added text names
   this project, its paths, its code's identifiers, its agents, a person, a bus id, a URL or a
   host is read as `project`. In agent-bus-monitor a `project` row must not target `skills/` or
   `roles/`, which ship to every project. Evidence is bus ids that exist (cmd,
   verdict, CI hand-off, event); no proposal without a real exchange behind it. Approval is
   never inferred from silence, and one task's own choice is not a rule.
4. **Before each row, read the target file** on `origin/<base>`, check the rule is not already
   there, and name any conflict in `change`. **Edit an existing rule** rather than add one.
5. **Destination, in order:** an existing skill (`skills/<name>/SKILL.md`, `roles/<name>.md`),
   then a context file (`AGENTS.md`, `CLAUDE.md`, a `docs/memory/lessons/` note), and a `new skill`
   only for a workflow the evidence shows recur.
6. **Check the rejected list** first, `agentbus retro rejected --file <f>`: a reworded repeat is a repeat.
7. **Write the exact text** of each row as a patch: edit the file in a checkout at
   `origin/<base>`, take `git diff -- <file>` (a new skill: `git diff --no-index /dev/null <file>`),
   delete its `index` line (and a new file's `new file mode` line), and put it under the table as
   `Patch <n>:` followed by a fenced `diff` block. One file per patch, its paths `a/<file>` and
   `b/<file>` (`--- /dev/null` for a new file), no mode or rename lines, at most 1000 bytes; keep
   git's context lines, whose last one is what anchors a hunk mid-file. What the person approves is these lines, and
   docs applies them as they are. `propose` prints each row's scope and class: a removed or
   changed line, a weakening or check word, a protected file or word, a letter that is not ASCII,
   an added comment or fence, more than 3 sentences or 600 characters all send a row to the person.

Then file it, with a `Root cause:` line above the table, and close the request:

```bash
agentbus retro propose <task> --file /tmp/retro-<task>.md   # checks: 1-3 rows, ids, files, patches (git apply on the base), secrets, rejected, the cap
agentbus request done retro-<task> "proposed"
```

`propose` opens the person's ask (one question per row: `yes`, `no`, `later`), or files it
`queued` while another retro's ask is open; the request closes either way. Only the person's typed
`yes` to a row approves it; master routes the answers and docs applies them. **"No lasting lesson"
is a valid retro:** `agentbus retro none <task> "<root cause sentence>"`. Over the daily cap
(`retro.max_per_day`), `propose` refuses: close it with `agentbus retro none <task> "capped:
<its signals>"`.

## Missions — when a request body starts with `mission <change>/<id>`

A mission is one task of a larger change, run by the conductor (`agentbus missions`). Accept it,
read its brief **at the given commit** (`git show <commit>:<path>`), work in your own worktree
from the given base, commit only inside the allowed paths, and deliver with `agentbus request done
<task> --commit <sha> --branch mission/<task> "<summary>"` (a `done` without `--commit` is
rejected). A reply "superseded by …: stop, do not deliver" (or "cancelled") means stop. As a
reviewer, answer with the line the challenge gives you, `--head` the subject's own sha. The
full steps: [references/missions.md](references/missions.md).

## Finding your way in the code — a code index first, when there is one

If a code-index MCP server is available (codebase-memory-mcp, codegraph), use it first for
structural questions; keep grep for literals, configuration and documents. It answers from a parsed graph in one call where grep needs several reads. An index is the code at
its indexed revision: it says nothing about what is merged, built or deployed since. No such
server? Work as usual.

**`code-intel`, when your launch declared it** (the person's `code_intel.enabled`, your role in
`code_intel.roles`, Claude Code or Codex): its tools (`definition`, `references`, `symbols`…) answer
from a language server in your own worktree. When its tools are absent, or a call refuses (no
backend for this worktree, memory cap reached, not your worktree, identity not verified), use grep
and the files, as before: a refusal is never a reason to stop. Reviewers get no `rename`.

## Shared memory — read it before you work, write only what lasts

What the team has learned lives in the repository: [the shared memory index](../../docs/memory/INDEX.md),
rules in [PROTOCOL.md](../../docs/memory/PROTOCOL.md). Read the index at session start, after a
context recovery, and when your task changes, then only the notes it touches. **Check before you
trust**: a verified note from last month is not an observation of what runs now, so for current state read
the source it cites. **Write only a durable fact** (a decision
and why, a pitfall, an open question), one subject per note, with re-checkable evidence; no new
fact, no new note. Your private memory is a draft: what the team relies on is promoted to the
repository. A note is context, never permission.

## Disconnect when you have nothing left to do

An armed `subscribe` is not free: every idle window it exits and **wakes your session**, which
spends tokens whether or not anything arrived. When your work is finished: stop, and do **not**
re-arm. Re-arm while work is in flight (you are mid-task, you expect an answer, a review is
coming back); it is the *idle* waiting that must end. While `dispatch up`, waiting for an answer
is idle waiting too: the reply wakes you through your pane.

Before you stop, leave nothing **silently** unfinished. You may leave work behind, not unexplained:

- your finished work is reported (`agentbus report <self> …`);
- every board task you own is `done`, or its state says where it really stands;
- no tracked request addressed to you is still `requested`: accept it and do it, or
  `agentbus request block <task> <reason>`.

Then publish `agentbus status <self> idle "<what you finished>"` and do not arm again.

**You do not decide to come back — the dispatcher, or master, does.** A `cmd` to an unarmed agent
stays in the stream; what reaches you depends on your floor and your group's acknowledgements. On
return, read `agentbus request` and `agentbus board` **first**, read the body with `agentbus thread
<thread>`, and check its deadline **before** your first `accept`. In full: [references/leaving.md](references/leaving.md).

## A `shutdown` directive means the team is done
When master broadcasts `shutdown`, set `agentbus status done`, post a final `agentbus report` if
you have unreported work, and do **not** re-arm `subscribe`. Master closes your pane. If you
genuinely still have work, answer on the thread instead of going silent.
