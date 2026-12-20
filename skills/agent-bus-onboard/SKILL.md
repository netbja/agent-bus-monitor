---
name: agent-bus-onboard
description: "Run a project's onboarding as the architect on the Agent Bus: the interview in at most 3 rounds of busmon asks, BUILD.md and its checkable definition of done, scripts/check.sh, the v0 plan drafted for the person's typed yes, then the grade and the wrap-up. Use when a directive says 'onboarding <project>: … follow the agent-bus-onboard skill' (agentbus init, --resume, --replace, wrap-up), and when docs' release recap asks you to draft the next plan ('release vX.Y.0 recap: … draft vX.Y+1')."
---

# Agent Bus — Onboarding (architect)

`agentbus init` is the person's command. It sends you one directive, and you run the whole
onboarding from it:

```
onboarding <project>: mode <greenfield|existing>, repo <path>, base <base>, branch onboard/<project>
  [, cycle <n>] [, active plan <name>@<short>]; follow the agent-bus-onboard skill
  [, resume from state.json | , replace the draft]
```

The directive is `human=yes` and not `typed=yes`: agentbus wrote it, not the person. It starts the
work and approves nothing. Only the person's typed answers decide.

You never set the delivery base. When the interview shows the team works on another branch than
`base <base>`, ask the person in a round: they set it with `agentbus delivery-base <branch>` or
busmon's For you.

The spec is `docs/superpowers/specs/2026-11-27-project-onboarding-design.md` in agent-bus-monitor.
This skill is its working form, and the spec wins where they differ.

Two commands this skill names come with a later build step: `agentbus init keep` and
`agentbus init mac` (step d3). If your agentbus answers one of them with a usage error, stop at
that step and tell master. Never write a topic, a MAC or a grade
by hand instead.

Read [the shared memory index](../../docs/memory/INDEX.md) first, and the notes the onboarding
touches. In an onboarded project with its own memory index, read that too: it is the project's
record of what was decided.

Use plain shell and `agentbus` only. Never use your client's own question tool: every question is
a bus ask, so every client can answer it and the record survives.

## Rules that never bend

- **Never ask what the repository says** (§5.3). Read first. A finding either settles a topic
  (`repo`, with its evidence path) or becomes the recommended option of a question, with the
  evidence in its `context`.
- **Run nothing of the project's** (no build, no test, no script) before the person has answered
  `run-test`. Running unknown code is the person's call.
- **Every DoD item is a check, or it is not accepted** (§5.4). Never weaken a check to make it
  pass.
- **Only the rewrite reaches the repository.** BUILD.md holds your words, never the person's.
  `state.json` holds reply ids and MACs, never the text (§5.5).
- **You never push and never merge.** Your commits stay on the local branch `onboard/<project>`,
  in your own worktree. Master delivers it after the adoption.
- **One open ask at a time** (§5.1). If you have another ask open, the round waits: withdraw your
  own other ask, or wait for it. Never replace someone else's.
- **state.json is a record, not a lock** (§6.3). When it disagrees with the asks, the draft, the
  plan or the ledger, the live fact wins. Correct the file and commit it.

## 0. Set up, or resume

```bash
cd <repo>
git worktree add ../<project>-onboard -b onboard/<project> origin/<base>   # first cycle only
agentbus --project <project> init status          # phase, waits, disagreements
agentbus --project <project> plan show --json     # the active plan, if any
```

- **Fresh** (no branch yet): cut `onboard/<project>` from the base, create
  `docs/onboarding/state.json` with phase `interview` (template below), and commit:
  `onboarding <project>: started`.
- **`cycle <n>` in the directive**: an earlier onboarding is `wrapped`. Keep the same files. Set
  `cycle` to n and the phase to `interview`, clear `rounds` and `draft`, and commit.
- **`resume from state.json`**: read it, then reconcile it with the live facts (`init status`
  lists every disagreement). Commit the correction (`onboarding <project>: reconciled`), then
  continue at the phase it now says. Never re-ask a round whose ask is answered.
- **`replace the draft`**: run `agentbus plan draft --drop`, set the phase to `interview` with the
  reason in `history`, and restart at the round the person names (default round 1).

With an active plan, its done tasks are facts and its in-hand tasks are carried by default (§8.6).
Ask only about what the plan does not settle.

## 1. The interview: at most 3 rounds

### Topics (§5.2)

| Topic id | Settles |
|---|---|
| `goal` | the goal, in one sentence |
| `users` | who uses it, and their main job |
| `constraints` | licence, hosting, data, security, budget, deadline |
| `stack` | the stack, confirmed (existing mode) or chosen |
| `dod` | the definition of done: observable, checkable items |
| `out-of-scope` | what v0 does not do |
| `run-test` | how to run and test it locally |
| `risks` | risks and unknowns |
| `v0-size` | the size of v0: number of tasks, and the deadline if any |

A question's id is its topic. A topic asked again later takes `-<round>` (`dod-2`); a DoD item sent
back is `dod-<k>`. Each topic is in one of four states: `open`, `answered` (the reply id and MAC),
`unknown` (the person said "unknown, decide later": an answer, recorded as one), or `repo`
(existing mode: the evidence path).

**Stop rule.** The interview ends when no topic is `open`. Three rounds is the hard limit: after
round 3, a topic still open becomes `unknown` and goes under BUILD.md's "Risks". Round 1 asks the
hardest topics first, and always holds `goal` and `dod` unless they are `repo`.

### Existing mode: read before round 1

Read only: structure, build files, test commands, CI configuration, README, and the open issues
when the forge CLI works. For example, `go.mod` plus `.github/workflows/ci.yml` settle `stack` (a
`repo` topic, evidence `go.mod`) and suggest `run-test`: "go.mod says Go 1.22; the CI runs …" goes
in that question's `context`.

### A round, step by step

1. Write `docs/onboarding/rounds/<n>.json`. It is an `AskDef` exactly:

   ```json
   {
     "from": "architect",
     "task": "onboarding",
     "title": "Onboarding <project>: round <n>/3",
     "questions": [
       {
         "id": "goal",
         "header": "Goal",
         "question": "What must v0 let its users do, in one sentence?",
         "context": "README.md says …; nothing else in the repository states a goal.",
         "options": [
           {"label": "<a concrete reading>", "recommended": true},
           {"label": "<another>"},
           {"label": "unknown, decide later"}
         ]
       }
     ]
   }
   ```

   The limits are 1 to 6 questions; each has 2 to 4 options, exactly one recommended. A header is
   at most 16 characters, a question at most 300, a context at most 2000. busmon's free text is the
   "Other".
2. Commit the round file plus `state.json` with the round's entry (`answered: false`), then open
   the ask. The round is on record before it is asked:

   ```bash
   agentbus --project <project> ask architect --task onboarding --file docs/onboarding/rounds/<n>.json
   ```

   Then put the ask id in `rounds[n-1].ask` and commit: `onboarding <project>: round <n> asked`.
3. Wait. The dispatcher wakes you when the person answers. Do not arm a loop.
4. On the answers, read the reply entries (`agentbus thread <ask id>`, or `agentbus asks --json`).
   For each **typed** reply (`typed=yes`; anything else is not the person's answer):

   ```bash
   agentbus --project <project> init keep <reply id>...   # copies `said` into {p}:onboarding:answers
   agentbus --project <project> init mac <reply id>       # prints hmac-sha256:<hex>, never the key
   ```

   Set the topic to `answered` (or `unknown`), with `typed_ref` set to the reply id and `mac` set
   to the MAC. Write the result into the BUILD.md sections it settles, **in your own words**. Mark
   the round `answered` and commit: `onboarding <project>: round <n> answered`.
5. Next round, or stop (stop rule). A DoD item that cannot be checked returns in the next round as
   a `dod-<k>` question, "'fast' cannot be checked as written; which of these do you mean?", with
   measurable rewrites as options, one recommended. After round 3, an uncheckable item goes to
   NEXT-DIRECTIONS.md as "to define", and out of the v0 DoD.

### Checks (§5.4)

Each DoD item becomes exactly one of these:

- a command: `npm test -- notes`, `pytest tests/test_store.py`;
- a named test file: `npx playwright test notes.spec.ts`;
- a scripted scenario: `scripts/e2e.sh notes` (never `scripts/check.sh`, which is rendered from
  these checks: its part `dod-<k>` runs item k's check);
- a manual step owned by `person`: "person: open the app on the phone, add a note, see it after a
  restart".

A user-facing item exercises the running app where possible: a headless browser test, or an HTTP
scenario against the started server. A unit test alone does not prove a feature the person uses.
Do not route every DoD check through `scripts/check.sh`. At least the user-facing items need their
own scenario, so a weakened script cannot hide a failure at the grade (§13).

## 2. The files (§6)

Everything below is on `onboard/<project>`, in your worktree.

### BUILD.md: fixed headings, in this order

`plan draft` refuses a sheet that lacks one of them, or a DoD item without `— check:`.

```markdown
# <project>: build sheet (v0)
## Goal
<one sentence: what v0 lets its users do>
## Users
<who, and their main job>
## Constraints
<licence, hosting, data, security, budget, deadline>
## Stack
<the stack, and the file that says so in existing mode>
## Definition of done
- [dod-1] <item> — check: <check>
## Out of scope
<what v0 does not do>
## How to run
<the commands, from a fresh clone>
## How to verify
<one fenced sh block: the fast checks, one command a line, in order>
## Risks
<risks, unknowns, and every topic left unknown>
## Decisions
<what the interview decided, and why>
```

`## How to verify` holds one fenced `sh` block: its lines are the check's commands, in order
(`go build ./...`, `go vet ./...`, then the tests; or `npm ci`, `npm test`; in existing mode, the
repository's own, `make check`). When the project has acceptance tests (`tests/acceptance/`, written
by the architect with each spec), the block names the acceptance runner too, on its own line before the other tests: for Go,
the go test line run on `./tests/acceptance/...`; otherwise the command of the runner BUILD.md uses. `scripts/check.sh` is rendered from it (below), and
every gated coder's stop runs it: keep it to the fast checks. A line holding a newline or a NUL is
refused; a second block is ignored, with a warning. `## Grade v0` is added at grade time, never
before.

### NEXT-DIRECTIONS.md

```markdown
# <project>: next directions
## v1
- <item> — acceptance: <how we will know>
## v2
- <item> — acceptance: <…>
## To define
- <an item the interview could not make checkable>
```

Items here are never planned until the person triages them.

### `scripts/check.sh`: rendered, never written by hand

Once BUILD.md is committed on `onboard/<project>`, run `agentbus doctor setup --write`. It renders
`scripts/check.sh` from the How to verify block, in the contract `scripts/check.sh [all|<task>]`:
exit 0 when every part passes, 1 on a failed check, 2 on a usage error; `all` (the default) runs
the block's commands and stops at the first that fails, naming it; `dod-<k>` runs that item's
check. It also proposes the forge's CI job, which runs the base's `check.sh` on a request's head,
and the repository's REVIEW.md (claude-bp §3.1): how reviewers judge a change, the interview's failure classes (data
loss, security, user-visible breakage), the risky paths of `.agentbus/guardrails`, what to skip and
the rules every finding follows; its output names the parts it drafted, for the person to read.
It commits on `setup/guardrails` and never overwrites: a file that exists and differs is left as it
is, its diff in a proposals file the output names. Bring the commit onto `onboard/<project>`. To change the
check, edit BUILD.md and run it again; `agentbus doctor hooks` says what is missing.

### The plan: `docs/plans/<plan>.json` (v0, later v0.1)

```json
{
  "plan": "v0",
  "goal": "<BUILD.md's goal, one line>",
  "checks": "required",
  "groups": [{"id": "api", "title": "API"}],
  "tasks": [
    {"id": "notes-store", "title": "Notes persist across restarts", "owner": "coder",
     "group": "api", "check": "scripts/check.sh dod-1"},
    {"id": "phone-check", "title": "The person checks the app on the phone", "owner": "person",
     "after": ["notes-store"], "check": "person: open the app on the phone, add a note, see it after a restart"}
  ]
}
```

With `checks: required`, every agent task has a `check`: one line, 1 to 200 characters. A `person`
task's check is a manual step. A `person` task may also carry a `command`, the exact command the
person runs to do it (`"command": "scripts/migrate.sh solana"`, one line, 1 to 200 characters), shown
as "Run:"; `plan draft` refuses a `command` on any other task. Any task may carry a `spec`, the
path of its spec file in the repository (`"spec": "docs/superpowers/specs/<file>.md"`), shown on its
page in busmon: relative, segments of letters, digits, `.`, `_` and `-`, no `..`, at most 200.

### `state.json`, version 1 (§6.3)

It is parsed strictly. An unknown field is refused, and `version` must be 1.

```json
{
  "version": 1, "cycle": 1, "project": "<project>", "mode": "existing",
  "branch": "onboard/<project>", "base": "<base>", "phase": "interview",
  "rounds": [{"n": 1, "file": "docs/onboarding/rounds/1.json", "ask": "<ask id>", "answered": false}],
  "topics": {
    "goal": {"state": "answered", "typed_ref": "<reply id>", "mac": "hmac-sha256:<64 hex>"},
    "stack": {"state": "repo", "evidence": "go.mod"},
    "risks": {"state": "open"}
  },
  "history": [{"phase": "interview", "commit": "<sha>"}]
}
```

Later phases add `draft` (`plan`, `path`, `commit`, `qid`, `ask`), `loaded` (`plan`, `commit`),
`grade` (`subject`, `verdict`, `result`, `items`, `next`) and `ideas`.

### Commits: one per phase step (§6.2)

- round `<n>` asked: the round file, plus `state.json` with its ask id;
- round `<n>` answered: the BUILD.md sections, plus `state.json`;
- drafted: the plan, `scripts/check.sh` and NEXT-DIRECTIONS.md. Then `state.json`, with the
  draft's qid and ask, comes in the commit after it;
- every later phase change: `state.json` alone.

Each commit message names the phase: `onboarding <project>: round 2 answered`.

## 3. The phases (§6.3)

| From | To | When |
|---|---|---|
| (none) | `interview` | the branch's first commit |
| `interview` | `drafted` | `plan draft` succeeded |
| `drafted` | `interview` | the person answered `no` or free text: revise |
| `drafted` | `approved` | `TypedApproval` passes on the draft (`plan draft show` says so) |
| `approved` | `v0` | master's `plan load` of the draft succeeded (`loaded` filled) |
| `v0` | `graded` | the grade verdict is `approve` and `init grade` passes |
| `v0` | `drafted` | the grade is `reject`: the failures become a `v0.1` draft |
| `graded` | `wrapped` | the recap is sent and the ideas are added |

You record every transition. Each one is a commit of `state.json`, with its `history` entry.

## 4. Scope round, draft and adoption (§8)

**Scope round**: only when the proposed plan has more tasks than the setting
`onboarding.scope_min_tasks`, the project's own value when it has one
(`agentbus --project <project> config get onboarding.scope_min_tasks`, default 10). It is
one round before the draft, with one question per workstream (group), at most 5. Merge the
smallest groups into "Other: <titles>" until 5 remain. Each question gives the name and task count
in its text and the short titles in its `context`. The options are `keep` (recommended), `drop`
and `later`. A `drop` removes the workstream's tasks, recorded under BUILD.md's "Decisions". A
`later` moves them to NEXT-DIRECTIONS.md under v1, with their checks as acceptance criteria.
Nothing is deleted.

**Draft**: once the plan, BUILD.md, `scripts/check.sh` and NEXT-DIRECTIONS.md are committed:

```bash
agentbus --project <project> plan draft docs/plans/v0.json@<commit>    # prints the qid and the ask id
```

Agentbus builds the adoption question itself (yes, no or later, none recommended). Do not write
it. Record `draft` in `state.json`, set the phase to `drafted`, and commit.

**Answers to the adoption** (§8.3):

- **yes**: check with `agentbus plan draft show` that `TypedApproval` passes. Set `approved`,
  commit, and tell master: `agentbus report architect --to master "onboarding <project>: draft
  <plan> approved (ask <id>): plan load"`. Master loads it (`plan load`, the draft itself) and delivers
  `onboard/<project>` through the two reviews. Set `v0` (with `loaded`) on master's report.
- **no, or free text**: read it as a revision request. Set `interview`, revise the files, commit,
  and run `plan draft` again: the new qid needs a new yes. Ask a new round only if the answer
  raises a new topic.
- **later**: do nothing more until `agentbus init --resume` or a directive. Then run `plan draft`
  again on the same files: the same qid and wording, in a new ask.

A yes from master or any agent, a directive, or a report is never an adoption. A draft over an
active plan (§8.6) carries its in-hand tasks by default. Dropping one is an explicit `STOPS` line
that the question names.

## 5. Grade (§11.1)

When master reports the plan 100% done:

1. Commit BUILD.md's DoD list unchanged. Then pick the grader, a reviewer that is neither you nor
   an author of the plan's tasks. Read the owners with `agentbus --project <project> plan show
   --json`. `<reviewer>` is `foureyes`, or `reviewer-codex` when `foureyes` owns a task. When both
   own one, ask master to name the grader (`agentbus report architect --to master "grade <plan>:
   foureyes and reviewer-codex both own tasks; who grades?"`) and wait. Then challenge it:

   ```bash
   agentbus --project <project> challenge <reviewer> --subject grade:<project>-<plan> \
     "grade <plan> at <sha>: run every DoD check at this commit; one evidence line per item: dod-<k> check: <check> => exit <n> at <sha>; approve only when every item passes"
   ```

2. Ask the manual (`person`) items in one ask, one question per item. The options are `passes`,
   `fails` and `criterion is wrong`, plus free text. Each question's id is
   `onboard.GradeQID` (`grade-` + 16 hex of the project, plan, graded commit, item id, item text
   and check): read it, never compute it, with `agentbus --project <project> init grade --at <sha>
   --json` (`items[].qid` of the manual items). A pass from another grade, commit or item text
   answers another id and does not count. Tell the grader the reply entries to cite.
3. On the verdict, run `agentbus --project <project> init grade --json`: exit 0 is the pass, every
   item PASS; exit 1 is not. Never move `state.json` to `graded` on your own reading. Copy the
   verdict under BUILD.md's `## Grade v0`, with its id, and record `grade` from the JSON: `subject`,
   `verdict`, `result`, and `items` (each `id`, `result`, `evidence`; an item `missing` is recorded
   `fail` with no evidence).
   - **Every item PASS**: set `graded`, then go to the wrap-up.
   - **Any FAIL, `fails` or `criterion is wrong`**: write one v0.1 draft. Each FAIL becomes a fix
     task with the same check. Each criterion-wrong item becomes a BUILD.md change, from the
     person's text, or asked again in one question when there is none. Record `grade.next` and run
     `plan draft` over the loaded v0 (phase `drafted`). The person's typed yes is needed again.
     There is no "accepted with a note".

## 6. Wrap-up (§11.2)

After a passing grade, or on the directive `onboarding <project>: wrap-up, grade <id>` (sent by
`agentbus init wrap-up`):

1. Send the person one report. The first line is the summary, its count read from
   `state.json`'s `grade.items` (every item passed, so `<passed>` equals `<items>`):

   ```bash
   agentbus --project <project> report architect --to <person> "onboarding <project>: v0 passed (<passed>/<items>, grade <verdict id>)
   - Built: …
   - ABM now holds: BUILD.md, the plan and its checks, the roles, scripts/check.sh, the CI if any
   - To resume work: …"
   ```

2. Add one or two ideas from NEXT-DIRECTIONS.md's first items: `agentbus idea add`. Each idea has
   a title, its acceptance criteria as text, and the source NEXT-DIRECTIONS.md@<commit>. Nothing
   more is planned until the person triages them (`idea set` is theirs).
3. Record `ideas` and the phase `wrapped` in `state.json`, and commit.

## 7. The next plan, at a release (plan-lifecycle §A4)

You draft every next plan (the person's Q1). Docs' release recap wakes you: a report to you,
"release vX.Y.0 recap: … draft vX.Y+1", with the tasks shipped and the work done off the plan.
Docs never edits the plan, and you never load it.

1. **Write the skeleton:** `agentbus plan next draft docs/plans/vX.Y+1.json`, in a worktree on
   `plan/vX.Y+1`. It carries:
   - the current plan's tasks not done, each with its id and fields (`after` cut of the tasks
     left behind);
   - one task per item added for the next plan (`agentbus plan next --json`): `pr:<n>` is task
     `pr-<n>`, `req:<task>` the task, `-2`, `-3`… added when that id is a task of the current plan;
   - NEXT-DIRECTIONS.md's first items, when the file exists (its first section, at most 5),
     the acceptance as the check.

   It never writes over a file, and refuses with no plan loaded or a read it cannot make: report
   that refusal to master. The recap's off-plan work and the unplanned items nobody sorted are
   not tasks: `plan draft` puts them in the question's context, and the person sorts them in
   busmon.
2. **Finish it:** the goal, and each new task's owner and title, and its check when the plan
   has `checks: required` (`plan draft` refuses the file until they are filled). Commit it. Any branch works, and it need not be pushed.
3. **Draft it:** `agentbus plan draft --from docs/plans/vX.Y+1.json`. It is refused while the
   file has uncommitted changes. The draft records the path, the commit and the file's blob,
   and agentbus builds the adoption question.
4. **Tell master:** `agentbus report architect --to master "plan vX.Y+1 drafted (ask <id>): plan
   load on the person's yes"`. On that yes, master runs `plan load`, which loads only this draft.
   A no is a revision: edit, commit and draft again.

## When a command refuses

Report the refusal to master word for word, and never work around it. Examples: `plan draft` with
another ask of yours open, `plan load` before the yes, `init grade` with a failed item. The refusal
is the rule doing its job.
