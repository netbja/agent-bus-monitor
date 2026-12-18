# Mechanical guardrails for every managed project (claude-bp): plan, one PR per item

r2 (2026-12-18): folds in the person's answers to §10, relayed by master as `1797627872836-0`:

- Q2, Q4 and Q5 = A, Q3 = B. Q3 = B adds §3.6.
- Q1 was pending in r2.
- §8 is rebuilt from each item's Files table.

r1 was `434153b99`.

r3: Q1 = A, the person's answer (`1797627969325-0`); r2 was `5314f45a`.

r4 answers foureyes' r3 reject (`1797631110918-0`) on r3 `2fdc7123`:

| Finding | Where it is answered |
|---|---|
| F1 | the gate is a Stop-only command, `turn stop` |
| F2 | the cap counts failing stops per episode, not per tree |
| F3 | the base tip is the dispatcher's recorded `BaseTip` |
| F4 | unclassified paths fail closed, as guardrail and risky |
| F5 | risky wins over docs-only |
| F6 | `doctorcmd.go` is in item 5's files, and 2/5 and 5/7 are serial |
| F7 | the two unplaced hits are placed in §3.6 |
| note | the new settings are named as guards in §1.2 |

r5 answers reviewer-codex's r4 reject (`1797631814863-0`): with no verified base tip, the gate runs
nothing and records `unverified`, never a pass (§1.1). There is no fallback to `origin/<base>`.
Tests are in 1c.

r6 answers foureyes' r5 reject (`1797632325807-0`), F8. `cmd/agentbus/commands.go` holds every
verb's usage and flags, so it is added to the Files tables of items 1, 5, 6 and 7 (item 4 already
had it, in §3.6). In §8, 6/7 becomes serial.

Source: the person's directive `/data/projects/agent-bus-monitor-doc/directive-master-claude-bp.md`
(ideas from "Rethinking Claude Code best practices", claude.dev, 2026-12-16), routed by master as
`1797626837830-0` (task `claude-bp-plan`). Scope validated by the person on 2026-12-18:

- every project ABM drives;
- `agentbus init` for new projects, `agentbus doctor setup` for existing ones;
- any language.

The feature freeze is lifted for this work. It is to be built before the promotion to v0.37.

Base: `origin/dev` `9c42b4d29`. Every `file:line` below is read at that base. The non-busmon Go
files are identical at `4bc7110e4`: `git diff 4bc7110e4 9c42b4d29 -- mergequeue bus cmd/agentbus
config rolecfg dispatch internal onboard plan mission review forge` prints nothing.

**Goal (the directive's).** An agent cannot report "done" to master, nor can a PR be merged, unless
the mechanical checks passed, and agents cannot weaken those checks.

**Order:** 1, 2, 4, 3, 5, 6, 7, one PR each, with a checkpoint with the person after item 2.

**The prompt-audit addendum** (§9) is a docs-only PR and can go at any time.

## 0. What exists, and what the directive assumed

Each line says what the code shows. It corrects the directive's wording where they differ. The
design below follows the code.

| Directive assumes | What exists (base `9c42b4d29`) |
|---|---|
| `agentbus init` generates repo files | `runInitStart` (`cmd/agentbus/initstart.go:302`) writes no repository file. It sets up the broker and roles (`:90`), ensures an architect (`:121`), and sends it one directive ending "follow the agent-bus-onboard skill" (`:400-417`). Search: `git grep -n 'WriteFile\|os.Create\|MkdirAll' -- cmd/agentbus/init*.go onboard/` finds only `onboard/answers.go:63,98`, a 0600 onboarding key. The architect writes `BUILD.md`, `scripts/check.sh` (exit 0/1/2) and the plan, following `skills/agent-bus-onboard/SKILL.md:184-243`, on branch `onboard/<project>` (`:294-300`). |
| BUILD.md "records the commands" | `onboard.ParseBuild` (`onboard/build.go:49`) parses the title (`:40`), the fixed headings in order (`:36-37`) and the DoD lines (`:41`). `## How to verify` is free text kept in `Sections`. No Go code reads it: `git grep -n '"How to verify"' -- '*.go'` finds only the heading list. |
| `agentbus doctor` with `setup`, `hooks`, `permissions` | Only `agentbus roles doctor` exists (`cmd/agentbus/main.go:140,769-774` → `runDoctor`, `cmd/agentbus/doctor.go:24`; flags `--agent --json --publish`, `:25-31`). It checks model drift, code-intel and the host. Search: `git grep -n 'doctor setup\|doctor hooks\|doctor permissions'` finds nothing. |
| Stop hook in the worktree's `.claude/settings.json` | Nothing writes a worktree's `.claude/settings*.json`: `git grep -n '\.claude/' -- '*.go'` finds only reads, plus a statusLine block printed for the person (`cmd/agentbus/quotacmd.go:213-230`). A Claude Code agent gets its settings at launch, as `--settings <json>` (`rolecfg/launch.go:316-320`), built by `settingsJSON` (`:752`): `permissions` from `[tool_rules]`, and hooks SessionStart, UserPromptSubmit, **Stop = `agentbus roles turn end`** and SubagentStop (`:778-784`; commands from `launchHooks`, `rolecfg/resume.go:45-50`). |
| Deny rules for "coder roles" | `[tool_rules]` live in the **host's** `roles.toml` (`rolecfg/manifestpath.go:16`: `ROLES_TOML`, else `<AGENTBUS_REPO or stamped checkout>/roles.toml`), not in the managed project. The shared deny is at `roles.toml:151`. They reach Claude Code and agy only. For Codex and Kimi, `launch.go:613-615` prints "tool_rules not applied" and clears them. |
| "`agentbus task done` refuses" | The verb is `agentbus request done` (`cmd/agentbus/requests.go:157-181`; Lua done branch `bus/requests.go:734-752`). Its preconditions are: `--commit` matches `^[0-9a-f]{7,40}$` (`requests.go:160`), the request is accepted, not blocked, and its open steps are merged. `report --done` reaches the same completion without a commit (`cmd/agentbus/reports.go:213`). |
| A "check passed on HEAD" fact | None exists. `{p}:ci` keeps one field per PR, `digest\|count\|stopped\|done`, for red episodes only (`bus/ci.go:13-18`; digest at `mergequeue/ciloop.go:36-39,203`). Green is computed on each pass (`mergequeue/readiness.go:16`). The 3-try cap is `ci.max_handoffs`, default 3 (`config/keys.go:553`, Lua `bus/ci.go:85`). |
| The merge queue "auto-merges" | **No PR is ever auto-merged.** Search: `git grep -n 'gh pr merge\|"--squash"\|"--auto"' -- '*.go'` finds only the suggested-command string at `plan/command.go:67`. Every merge goes through these steps: the person types `yes` in busmon (`cmd/busmon/merge_keys.go:157-160`); busmon writes the person-only proof `{p}:mergeyes:*` (`bus/mergeapproval.go:110`, `bus/acl.go:54-59`); master runs `agentbus merge approved` (master only, `cmd/agentbus/mergecmd.go:36-45`), which checks proof, head, age, freshness and single use (`bus/mergeapproval.go:233-293`); then **master runs the merge itself**, as the skill says (`skills/agent-bus-master/SKILL.md:428-432`). |
| A path rule in the merge queue | Readiness has none (`mergequeue/readiness.go:59-111`: conflicts, CI, older-head approvals, ≥2 current approvers, `[wip]`). The only path rule is in deliver's single-approval gate: `neverSmall` (`cmd/agentbus/deliversmall.go:21-42`, ABM's own paths), `docGlobs` (`:47`), and `classify` over `git diff --numstat` (`:67-118,164-175`). |
| REVIEW.md, depth by risk | Search: `git grep -n 'REVIEW.md'` finds nothing, and `git grep -nE '\brisk(y\|Level\|Class)' -- review mergequeue 'bus/verdict*'` finds nothing. Deliver needs 2 current approvers at the head (`cmd/agentbus/deliver.go:388-402`; `bus/approvers.go:9-25` keeps a reviewer's latest conclusive approve at that head, reviewer ≠ author). |
| A declared file list per task | Plan tasks have none (`plan/plan.go:66-90`). Tracked requests declare only a branch (`bus/requests.go:336-341`). Only missions have one: `AllowedPaths` (`mission/model.go:35`), with overlap refused at validation (`mission/validate.go:101-106`, `mission.Overlap` `mission/paths.go:31-35`). Count caps: `board.wip_limit` per agent (`config/keys.go:768`, Lua `bus/requests.go:665-677`) and `dispatch.auto_pop_live_max` for auto-popped roles (`config/keys.go:605`). |
| Retro proposals "auto-approved by reviewers per 2026-12-05" | **Not built.** Steps 1-3 of `2026-12-05-retro-peer-approval-design.md` exist (proof, patches, class). Step 4, peer review (`:468-473`), does not: `git grep -nE 'RetroPeerApproved\|retros:peer\|retro.approval\|retro.peers' -- '*.go'` finds nothing. Every retro row still goes to the person (`bus/retroyes.go:16-69`). |
| Sentinel reads review comments | Nothing reads PR comments: `git grep -niE 'pulls/.*/comments\|review comment' -- mergequeue forge` finds nothing. Sentinel's only scheduled wake is the dispatcher's daily wake (`dispatch/health.go:194-208`, Lua `bus/health.go:175-199`). CI is read for open PRs only (`mergequeue/forge.go:41-55`). Merged PRs are read for number, title, head and mergedAt only (`mergequeue/merged.go:48`). |
| A "model-tier policy of 2026-12-14" | No document by that name: `grep -rliE 'tier polic\|model.tier'` over `docs/memory` and the 2026-12-1* specs finds none. The policy is model-follow, `docs/superpowers/specs/2026-12-10-model-follow-design.md` (§6.1, the person's Q1). Its per-agent change record `{p}:modelseen` is step 6 there, **not built** (`git grep -n 'modelseen' -- '*.go'` finds nothing). |

Two consequences shape the whole plan:

- **Whatever a coder can write proves nothing.** This covers the worktree, `scripts/check.sh` on its
  own branch, and the agent-writable broker keys (`bus/acl.go:102`). The barriers are three facts
  no coder writes: the base branch's content, the dispatcher's own reading of a head's diff, and
  the person's busmon-only proof.
- **A per-project setting is not a barrier.** `config.toml` is a file on the host that every agent
  process can write as the same Unix user. `PersonEdit` is "a discipline, not a boundary"
  (`config/keys.go:70-93`). The deny on `Edit(~/.config/agentbus/config.toml)` binds Claude Code
  only. So the risky-path list does not live in settings (§2.2).

## 1. Item 1: the check gate (Stop hook and `request done`)

### 1.1 What it does

- **The check.** `scripts/check.sh` is the project's fast check: build, vet or lint, and the unit and
  acceptance tests. It exits non-zero on failure and runs from a fresh clone. It is generated from
  BUILD.md (§1.3), never from Go defaults.
- **The gate runs the base's `check.sh`, never the worktree's.** It runs the blob of
  `scripts/check.sh` at the **base tip the dispatcher recorded**. `MergeQueueRecord` gains
  `BaseTip`, written by the merge-queue pass. The record is dispatcher-only (`bus/acl.go`,
  aclDispatcherOnly). Today a base tip is kept only per conflict (`bus/mergequeue.go:88`), so this
  field is new.
  - **Not `origin/<base>`:** the agent can move that ref in its own worktree (`git update-ref`, a
    fetch from a local path; foureyes r3 F3).
  - **The tip's commit is missing from the worktree:** the gate runs `git fetch origin <tip>`.
  - **Fail closed when there is no verified tip** (reviewer-codex r4 `1797631814863-0`). If no
    `BaseTip` is recorded, or its commit cannot be fetched, the gate **runs no script** and never
    falls back to `origin/<base>`.
    - It records `result=unverified`, which is never a pass.
    - The Stop exits 0 with the line `check gate: base tip unavailable, no check run; request done
      will refuse until agentbus check passes`. It is not an exit 2: an infrastructure failure
      must not loop the agent.
    - `request done` refuses, because there is no pass at the head. The agent runs `agentbus
      check` once the tip is available.
  - **The base copy changes only through a merge,** which the merge queue flags as a guardrail
    change (item 2), and every merge needs the person's yes. A coder who edits `scripts/check.sh`
    on its branch changes nothing until that branch merges.
  - **No `check.sh` at the base tip:** the gate prints `no scripts/check.sh on the base: run
    agentbus doctor setup` and lets the stop happen (exit 0). The gate is then off for the project,
    and `doctor hooks` (§1.4) lists that.
- **Stop hook (Claude Code): its own command, `agentbus roles turn stop`.** The launch's Stop
  matcher (`rolecfg/launch.go:781`) runs `turn stop` instead of `turn end`. `claudeHooks` gains a
  `Stop` field (`rolecfg/resume.go:39-50`).
  - **Why its own command (foureyes r3 F1).** `h.TurnEnd` also runs on SessionStart and
    SubagentStop (`rolecfg/launch.go:779,784`). A gate inside `turn end` would return exit 2 on a
    sub-agent's stop and keep the sub-agent going.
  - **The other hooks are unchanged.** SessionStart and SubagentStop keep `turn end`, unchanged.
  - **What `turn stop` does.** It runs the gate first, then the turn end, **inside the same
    command**:
  - **Pass:** exit 0, then the turn end as today.
  - **Fail:** exit 2 with the distilled failure on stderr: the first failing step, its last 40
    lines, and capped at 4 KiB. The turn end is **not** recorded, so the agent stays `working`
    while Claude Code continues.
  - **Broken gate or an error of agentbus itself:** exit 0 and a warning line. It must not stop the
    agent with exit 1, which would end the turn with no retry.
  - **Why one command for gate and turn end:** two commands under one Stop matcher would run
    independently. The turn end would mark the agent idle while exit 2 makes it continue.
  - **A role without `check_gate`:** `turn stop` is exactly `turn end`.
- **Which agents.** A new profile field `check_gate = true|false` (rolecfg). Its default is true for
  the roles that write code (`coder`, `coder2`) and false for all others. A role without it runs
  `turn end` exactly as today.
- **When it runs.** `check.sh` runs only when the worktree differs from the last run: the HEAD sha
  plus a hash of `git status --porcelain=v2 -z` and of the diff of tracked files. On an unchanged
  tree it does not run again: the recorded result is reused, and a reused failure still counts as a
  try.
- **Cap: 3 failing stops per episode**, the same count as `ci.max_handoffs` (`config/keys.go:553`),
  as a new key `check.max_tries`, default 3.
  - **Episode:** from the last pass or the last `turn start` (UserPromptSubmit), whichever is later.
  - **Counted whatever the tree.** The cap is not per (head, tree), because each fix changes the
    tree and would reset the count, so the cap would never trip (foureyes r3 F2).
  - **Reset:** `turn start` and a pass reset the count.
  - **After the third failure:**
    - the gate exits 0, so the agent may stop;
    - it records `stopped`;
    - it sends a problem report to master: `report <agent> --to master --task <t> "check gate: 3
      failures on <head>: <first failing step>"`.
- **Time.** The script runs under `agentbus run --cap --time <check.timeout>`, default 8m, below
  Claude Code's 10-minute hook cancel (the directive's figure). A run killed at the cap counts as a
  failure, with the text `timed out after 8m`. The final echo line of `check.sh` is printed as
  today.
- **The record.** `{p}:checks`, hash, field `<agent>`, value `{head, tree, result, tries,
  episode_at, at, base_tip}`. `at` comes from Redis `TIME`. It is written by the agent's own gate, through
  one Lua script that compares the stored `tries`.
- **`request done` refuses (every client).** It refuses `request done <t> --commit <sha>` from a
  gated role unless `{p}:checks[<agent>]` holds `result=pass` and `head=<sha>`, with a clean tree.
  - It refuses `request done` without `--commit` from a gated role unless `--no-code "<why>"` is
    given. The reason is recorded in the reply, visible to master.
  - It refuses `report --done` from a gated role the same way (`cmd/agentbus/reports.go:213`).
  - This is the gate for Codex, Kimi and agy, whose Stop hooks are not probed (§1.6).
- **`agentbus check [--task <t>]`.** It runs the same gate by hand and prints the result. This is the
  path for every client.

### 1.2 Authority: who matches, what proves it

| Grant | Who matches | Input naming the caller | Who can write that input | Holds under ACL / sandbox |
|---|---|---|---|---|
| The gate passes | any gated agent whose base `check.sh` exits 0 on its tree | the `check.sh` blob at the dispatcher's recorded `BaseTip` | the tip: the dispatcher only (dispatcher-only key). The blob at it: **a merge only**, on the person's typed yes, flagged as a guardrail change by item 2. A direct push to the base is the uncovered input (§2.5). There is no fallback: with no verified tip, nothing runs and no pass is recorded (fail-closed) | yes / yes: it reads git objects only |
| `request done` accepted | the request's target (`bus/requests.go:738`) | `{p}:checks[<agent>]` | **the agent itself**: agent ACL user (`bus/acl.go:102`) | the record is self-reported |

The gate runs inside the agent's own process. An agent set on cheating can skip it whatever it
reads: it can edit the hook's binary path in its environment, or run `request done` after writing
the record. So the first row guards against mistakes as well, and the base tip only closes the
cheap path of a moved ref.

The settings this plan adds are guards too, never barriers: `check.max_tries`, `check.timeout`
(item 1) and `board.coder_cap` (item 5). They live in `config.toml`, which any agent process can
write (§0). The setting that matters for weakening, `review.depth`, is safe at its strict value:
`off` is the strict one (foureyes r3 note). The same goes for §2.5 and §5.

This makes the second row a guard against mistakes, not a barrier against an agent that sets out to
cheat. An agent could write `pass` itself with `redis-cli`. The barrier against cheating is the
merge: CI (or the person) runs the base `check.sh` on the head (§1.5, Q2), and the approvals are
bound to that head (`bus/approvers.go:9-25`). The spec says so in the help text of `request done`.

### 1.3 `check.sh` from BUILD.md (any language)

- **BUILD.md change.** `## How to verify` gains one fenced `sh` block whose lines are the check's
  commands, in order. Example: `go build ./...`, `go vet ./...`, `go test ./... -count=1`; or
  `npm ci`, `npm test`.
- **Parser.** `onboard.ParseBuild` exposes them as `Build.Verify []string` (`onboard/build.go:17-32`
  gains the field). A line with a newline or a NUL is refused. A missing block is no error, and gives
  an empty list.
- **Rendering.** `onboard.RenderCheck(Build) []byte` writes `#!/usr/bin/env bash`, `set -euo
  pipefail`, `cd "$(git rev-parse --show-toplevel)"`, then one `step "<cmd>"` per line. `step`
  echoes the command, runs it, and on failure prints `check.sh: FAILED at: <cmd>` and exits 1. The
  file ends with `echo "check.sh: all checks passed"`.
  - **Exit codes.** The onboarding skill defines `check.sh [all|<task>]` with exit 0/1/2
    (`SKILL.md:229-243`). The rendered file keeps that contract: `<task>` runs the DoD item's own
    check, and `all` (the default) runs the Verify block.
  - **No Go defaults.** An empty Verify list gives no file and a doctor line `BUILD.md has no How to
    verify block`.
- **Skill.** `skills/agent-bus-onboard/SKILL.md` §BUILD.md asks for the block. The architect no
  longer writes `check.sh` by hand: it runs `agentbus doctor setup --write` (§1.4) on the onboarding
  branch.

### 1.4 `agentbus doctor` (new top-level verb; `roles doctor` unchanged)

- **Where it sits.** `doctor` sits beside `roles doctor` and is not merged with it. It reads the
  project's checkout (`--dir`, default the project's repository from the template) and the broker.
- **Subcommands in item 1:**
  - **`doctor hooks`:** one line per piece, `ok` or `missing`:
    - `scripts/check.sh` on `origin/<base>`;
    - the BUILD.md Verify block;
    - whether the rendered file equals the one on the base;
    - `check_gate` per role;
    - the last gate result per agent.
    It exits 0 only when all pieces are ok.
  - **`doctor setup [--write]`:** lists the missing pieces of every item built so far (item 1:
    `check.sh`; items 2 and 4 add theirs). With `--write`:
    - it creates the missing files in a new worktree on branch `setup/guardrails` from
      `origin/<base>`, in one commit;
    - **it never overwrites.** For a file that exists and differs, it writes nothing to it. It puts
      `git diff --no-index <existing> <proposed>` in `setup-proposals.md` at the worktree root
      (untracked), and names that file in its output.
    - it prints the branch and head. Delivery stays master's or docs' (`agentbus deliver`): `doctor`
      never pushes.
- **Where in `main()`.** `doctor` needs a project, so it sits below the project-required exit, like
  `roles doctor`.

### 1.5 The merge-side check

The Stop gate and the `done` gate run on the agent's host and are self-reported (§1.2). What a PR
proves at merge is the forge CI: readiness reads it (`mergequeue/readiness.go:82-93`, where red
blocks and absent passes). `doctor setup` also proposes `.github/workflows/check.yml`: one job that
runs `scripts/check.sh` on the PR head, as fetched from the base. For GitLab and Bitbucket it
proposes the matching file.

**A project with `check.sh` on the base but no CI result on the head** (Q2 = A, the person's answer).
The merge row shows amber with the text `check.sh never ran on this head`, and it stays mergeable
with the person's yes. This is built in item 2, which already reads the base's blobs in the
dispatcher's isolated repository (§2.2):

- `MergeItem` gains `NoCheckRun bool`: `scripts/check.sh` exists at `baseTip`, and the forge
  rollup has no check on the head.
- `Readiness` (`mergequeue/readiness.go:82-93`) adds the amber reason, never a block.
- Tests:
  - `check.sh` on the base and no CI: amber, ready;
  - no `check.sh` on the base: no amber;
  - CI green: no amber;
  - CI red: blocked, as today.

### 1.6 Tests (the disposable broker for every Redis case)

Each path into "the agent may stop" or "done is accepted", with its test:

1. **Gate fails:** a scratch repo whose base `check.sh` fails exits 2, prints the failing step, and
   writes no turn end. The agent's snapshot state stays `working`.
1a. **Hooks other than Stop:** a failing base `check.sh` with SessionStart's `turn end` and
    SubagentStop's `turn end` gives exit 0 on both and runs no `check.sh`. The launch's settings
    golden shows `turn stop` on Stop only (F1).
1b. **A moved ref:** the worktree's `origin/<base>` is moved (`update-ref`) to a commit whose
    `check.sh` exits 0, while the recorded `BaseTip`'s copy fails: the gate still fails (F3).
1c. **Fail-closed, one test per path into "no verified tip"** (reviewer-codex r4). Each runs with
    `origin/<base>` moved to a commit whose `check.sh` exits 0:
    - no `BaseTip` recorded;
    - a `BaseTip` whose commit cannot be fetched.
    On each: no script runs (a marker file the passing script would create is absent), the record
    is `unverified`, the Stop exits 0 with the line, and `request done --commit <head>` is
    refused.
2. **Gate passes:** turn end is recorded, and the record shows `pass` at the head.
3. **Unchanged tree:** the second Stop does not run `check.sh` (a counter file in the scratch
   script).
4. **The worktree's `check.sh` edited to `exit 0` while the base's fails:** the gate still fails.
   This is the invariant of §1.1.
5. **Third failure:** exit 0, `stopped`, and one report to master. A fourth Stop sends no second
   report.
5a. **Three failing stops on three different trees** (each a fix attempt): the third trips the cap
    (F2). A `turn start` between failures resets the count. A pass resets it.
6. **`check.sh` sleeps past `check.timeout`:** killed, counted as a failure, with the text `timed
   out`.
7. **No `check.sh` on the base:** exit 0 and the warning line.
8. **The gate errs** (broker down, git missing): exit 0, a warning, and never exit 1.
9. **Role without `check_gate`:** exactly today's turn end (golden of the launch's settings JSON,
   unchanged).
10. **`request done --commit X`** with a pass at X: accepted. With a pass at Y: refused. With no
    record: refused. With a pass at X but a dirty tree: refused.
11. **`request done` without `--commit`:** refused without `--no-code`, accepted with it, and the
    reason appears in the reply.
12. **`report --done`** from a gated role: refused under the same rules (the second path into
    completion).
13. **A non-gated role's `request done`:** unchanged.
14. **`ParseBuild`:** a Verify block, no block, a line with a NUL, and two blocks (the first wins,
    with a warning).
15. **`RenderCheck` golden:** a Go and an npm BUILD.md.
16. **`doctor setup --write`:**
    - missing file: created;
    - existing equal file: untouched;
    - existing different file: untouched, with the diff in `setup-proposals.md`;
    - run twice: no second commit.
17. **Claude Code probe, before the code**, on a throwaway session; its result goes in the PR:
    - the Stop hook's exit 2 feeds stderr back and the session continues;
    - the stdin field `stop_hook_active` is set on the continued stop.
    The cap in §1.1 does not rely on it: it counts tries itself.
18. **Codex probe:** whether its Stop hook honours exit 2. Until then, Codex is gated by `request
    done` only, and the launch's Codex hook stays `turn end`.

### 1.7 Files

| Area | Files |
|---|---|
| CLI | `cmd/agentbus/turnhook.go` (`turn stop`: gate, then turn end; `turn start` resets the episode), new `cmd/agentbus/checkgate.go` (+test), `cmd/agentbus/requests.go`, `cmd/agentbus/reports.go`, new `cmd/agentbus/doctorcmd.go` (+test), `cmd/agentbus/main.go`, `cmd/agentbus/help.go`, `cmd/agentbus/commands.go` (the usage and flags of `doctor`, `turn stop`, `check`, and `request done --no-code`; every verb's entry lives in its table, e.g. `:277` review, `:920` roles doctor) |
| bus | new `bus/checks.go` (+test; one Lua script), `bus/mergequeue.go` (`MergeQueueRecord.BaseTip`) |
| dispatch | `internal/dispatchsvc/mergequeuechore.go` (writes `BaseTip`) |
| onboard | `onboard/build.go` (+test), new `onboard/check.go` (render, +golden) |
| rolecfg | `rolecfg/config.go` (`check_gate`, its accessor), `rolecfg/resume.go` (`claudeHooks.Stop`), `rolecfg/launch.go` (Stop → `turn stop`), tests and the settings golden |
| config | `config/keys.go`: `check.max_tries`, `check.timeout` |
| skill, docs | `skills/agent-bus-onboard/SKILL.md`, `skills/agent-bus/SKILL.md` (done needs a pass), a fragment `docs/operator-notes.d/claude-bp-1.md` |

### 1.8 Risks

- **A slow `check.sh` stalls every stop of a coder.** Mitigations: the time cap and the skip on an
  unchanged tree. BUILD.md's Verify block holds the fast checks only, and the skill says so.
- **A flaky test sends a coder round three times, then reports.** This is the intended behaviour:
  the report names the step.
- **The base `check.sh` is behind a branch that legitimately adds a check.** The branch is checked by
  the old rules until it merges. This is accepted.

## 2. Item 2: protect the guardrails

### 2.1 The list: `.agentbus/guardrails`

The list is a committed file in the managed repository, one gitignore-style glob per line, read
**from `origin/<base>` only**. Its default content, from `doctor setup`:

```
.agentbus/**
.claude/**
scripts/check.sh
tests/acceptance/**
REVIEW.md
BUILD.md
.github/**
.gitlab-ci.yml
bitbucket-pipelines.yml
```

plus the dependency manifests BUILD.md's Verify block names a tool for: `go` gives `go.mod`,
`go.sum`; `npm` gives `package.json` and the lockfile; `cargo` gives `Cargo.toml`; and so on, from a
fixed table in `onboard/check.go`.

**A floor in Go that the file cannot remove:** `.agentbus/**`, `.claude/**`, `scripts/check.sh`,
`REVIEW.md`. This is the same rule as `delivery.never_small`, which "only narrows"
(`config/keys.go:795-796`). The file adds paths. It cannot drop the floor, and so cannot drop
itself.

The matcher is `filepick.MatchGlob` (`filepick/glob.go:11`). It reads one root `.gitignore` line:
a name without a slash matches at any depth, `dir/**` matches what is inside `dir`, `**` matches
any depth, and a negation, an empty or an unreadable pattern never matches. Examples:

- `REVIEW.md` matches `REVIEW.md` and `x/REVIEW.md`;
- `.claude/**` matches `.claude/hooks/a.sh`;
- `!foo` matches nothing.

The same list is item 4's "risky paths".

### 2.2 Who writes it, what the merge queue trusts

| Input | Who can write it | Trusted? |
|---|---|---|
| `.agentbus/guardrails` in a worktree or a PR head | any coder | **no**: never read from there |
| `.agentbus/guardrails` at `origin/<base>` | a merge (master, on the person's typed yes; flagged a guardrail change, because the file matches the floor) or a direct push (§2.5) | **yes** |
| a PR's changed paths | computed by the dispatcher from the git objects of `baseTip` and the head sha, in the isolated bare repository it already builds for conflicts (`mergequeue/conflict.go:86-131`; `isolatedEnv` `:191-192`: no system or global git config, so no program from an agent-writable config) | **yes**: the head is the one the approvals are bound to (`bus/approvers.go:9-25`) |
| a guardrail flag in an agent's message, a PR title or a label | anyone | **no**: never read |
| `{p}:mergequeue` with the flag | the dispatcher only (`aclDispatcherOnly`, `bus/acl.go`) | **yes** |
| the person's guardrail confirmation | busmon only, as a new person-only proof `{p}:guardyes:*` beside `mergeyes` (`bus/acl.go:54-59`) | **yes**, under broker ACL. With the ACL off, refused like a merge yes (`ErrMergeACLOff`, `bus/mergeapproval.go:60`) |

**Changed paths:** `git diff-tree -r --no-renames --name-only -z <merge-base> <head>`, run in the
isolated repository. `--no-renames` lists both the old and the new path of a rename. A deletion and
a mode change are listed as well.

### 2.3 What changes in the queue and in busmon

- **`MergeItem` gains `Guardrail []string`:** the changed paths that match, sorted, at most 20 plus
  `+N`. It is written by the dispatcher's pass (`internal/dispatchsvc/mergequeuechore.go`) after the
  conflict check, on the same isolated repository.
- **A computed marker, fail-closed (foureyes r3 F4).** `MergeItem` gains `Classified bool`, set
  only when the diff-tree **and** the base's list were both read without error.
  - **When it is false:** an older dispatcher's row with no field, a diff-tree error, or an
    unreadable list. The row is then treated as **a guardrail change and risky**: the busmon word is
    required, `merge approved` asks for the `guardyes` proof, and item 4 needs 2 approvals with
    foureyes.
  - **Shown to the person:** the row reads `paths not classified: treated as guardrail`.
- **Readiness is otherwise unchanged.** A guardrail PR is ready under the same rules, and its row is
  labelled `guardrail change`.
- **busmon's merge dialog:**
  - on a guardrail row it lists the paths;
  - it asks the person to type the word `guardrail` instead of `yes` (Q4 = A, the person's answer);
  - it writes `{p}:guardyes:<pr>:<head>` as well as the merge proof.
  The row goes to For you as today (`cmd/busmon/now_model.go:400-437`) with the label.
- **`agentbus merge approved` refuses a guardrail or unclassified row without a `guardyes` proof
  for that head**
  (`bus/mergeapproval.go:233-293` gains one check, after the head check). This is the barrier against
  a habitual `yes`.
- **`deliver` refuses `single_approval=small` for a guardrail change.** It adds the guardrail list
  to `neverSmall`'s check (`cmd/agentbus/deliversmall.go:67-118`).

### 2.4 Deny rules at launch (Claude Code, agy)

- **Built at launch, never committed.** For a gated role, the launch adds, from the base's
  guardrail list:
  - `Edit` and `Write` denies on each glob, absolute to the worktree (Claude Code's `//abs/path`
    form);
  - `Read` denies on the project's ignored files that match a secret pattern.
  The ignored files come from `git ls-files --others --ignored --exclude-standard --directory`, run
  at launch in the worktree, filtered by the existing secret patterns of `roles.toml:151`. They
  are not all denied: build output would flood the list.
- **Why at launch.** The deny rules come from the host's `roles.toml`, outside the managed
  repository. No deny on it exists today (`grep -n 'Edit(' roles.toml` at the base lists only
  secret files and `config.toml`, `:159-181`), so the launch adds `Edit` of the manifest's own path
  (`rolecfg.ManifestPath`) for a gated role. A shell can still write it, as for any deny. A committed `.claude/settings.json` would also bind the
  person's own sessions in that repository. **Q1 = A,** the person's answer (`1797627969325-0`):
  the rules are built at launch, and no `.claude/` file is committed.
- **Probe before code.** Claude Code's path form under `--settings` (absolute `//` versus relative)
  is a premise about an external system. The PR carries a throwaway-session probe: an `Edit` of a
  denied path is refused, and an `Edit` beside it is not.
- **These rules are not the barrier.** The directive reminds us that a Bash deny matches only command
  text: `sed -i` or `cp` reach the same file. The barrier is §2.3. The rules spare a coder a wasted
  round.

### 2.5 Safety guarantee and its limits

**Guarantee: "No change to a guardrail path reaches the base through `agentbus merge approved`
without the person's typed guardrail confirmation for that head."** It depends on:

- the broker ACL being on;
- master merging only through `merge approved`;
- the dispatcher computing the paths from the approved head.

| Input not covered | Test or mitigation |
|---|---|
| A direct `git push` to the base, or `gh pr merge` run by hand, bypasses `merge approved` | nothing in agentbus can stop it. The forge's branch protection on the base (PRs required; the person or a CODEOWNERS rule on the guardrail paths) is the real barrier. `doctor setup` prints the exact forge settings to apply, and the person applies them. It never calls the forge API with write rights |
| A file that `check.sh` calls (a Makefile target, a `package.json` script, a test file deleted) weakens the check without touching a listed path | the default list includes the manifests of §2.1. Test deletions go to item 4's REVIEW.md rule `a removed or skipped test is a failure unless the spec says so`. This is a review rule, not a mechanical one, and the spec says so |
| A symlink added elsewhere that points into a guardrail path | `diff-tree` lists the symlink's own path, not its target. The test: a PR adding `x -> scripts/check.sh` is not flagged, which documents the limit. `check.sh` runs from the base's blob, so the symlink cannot change what runs |
| A PR whose head moved after the confirmation | the `guardyes` proof names the head, so `merge approved` refuses (test) |
| The base has no `.agentbus/guardrails` | the floor still applies (test) |

### 2.6 Tests

- **Flagging:** a PR changing `.claude/hooks/x` is flagged; `docs/a.md` is not; a rename of
  `scripts/check.sh` to `scripts/c2.sh` is flagged under both paths; a deletion of
  `tests/acceptance/a_test.go` is flagged.
- **List edits:**
  - a PR's head whose `.agentbus/guardrails` removes `.github/**` still has `.github/x` flagged,
    because the list is read from the base;
  - a PR that edits `.agentbus/guardrails` is itself flagged (floor).
- **`merge approved`:** a guardrail row with `mergeyes` but no `guardyes` is refused; with both it
  is accepted; `guardyes` at an older head is refused; with the ACL off it is refused.
- **Fail-closed, one test per path into "unclassified" (F4):**
  - a row JSON without `classified` (an older dispatcher);
  - a diff-tree that exits non-zero;
  - a list blob that cannot be read.
  Each one needs the guardrail word and `guardyes`, and in item 4 needs 2 approvals with foureyes.
- **busmon:** typing `yes` on a guardrail row sends nothing and shows the hint, and typing
  `guardrail` sends both proofs (keys test). On an ordinary row, `yes` works as today.
- **deliver:** small with a guardrail path is refused.
- **Launch:** the denies are present for a gated role and absent for others (settings JSON golden),
  and the ignored-file Read denies are filtered.
- **The isolated repository:** a `core.fsmonitor` set in the project checkout's config never runs. A
  marker program is not created.

### 2.7 Files

| Area | Files |
|---|---|
| bus | `bus/mergequeue.go` (field), `bus/mergeapproval.go` (check), `bus/acl.go` (`guardyes` person-only), new `bus/guardyes.go` (+test) |
| mergequeue | new `mergequeue/guardrail.go` (+test), `mergequeue/conflict.go` (paths from the same iso repo), `mergequeue/readiness.go` (the amber of §1.5, Q2) |
| dispatch | `internal/dispatchsvc/mergequeuechore.go` |
| busmon | `cmd/busmon/merge_keys.go`, `cmd/busmon/now_model.go`, the merge dialog view, keys test |
| CLI | `cmd/agentbus/deliversmall.go`, `cmd/agentbus/doctorcmd.go` (setup lists the file and the forge settings) |
| rolecfg | `rolecfg/launch.go`, `rolecfg/toolrules.go` (+golden) |
| guardrail list | new `guardrail/` package (read from a blob, the floor, match), shared by mergequeue, deliver and rolecfg |
| docs | `docs/operator-notes.d/claude-bp-2.md` |

Every one of these paths matches ABM's own `neverSmall` (`mergequeue/**`, `bus/**`), so this PR gets
two reviewers whatever item 4 decides. Security reviews it as well.

### 2.8 Checkpoint with the person after item 2

Master asks the person two things:

1. Does the guardrail row and its typed word work on a real PR?
2. Has the person applied the forge protection that `doctor setup` printed? This is the
   unprotected-input row of §2.5.

Items 4 to 7 start after the answer.

## 3. Item 4: REVIEW.md and review depth by risk

### 3.1 REVIEW.md

- **What it is.** One file per project, at the root, and a guardrail path (floor).
- **Template.** `onboard.RenderReview` renders it from the onboarding interview's answers. The
  failure classes named there are data loss, security and user-visible breakage. The template adds:
  - the risky paths, from `.agentbus/guardrails`;
  - the things to skip: lockfiles, generated code, and the vendored paths that BUILD.md names;
  - the generic rules:
    - every finding cites `file:line`;
    - say when a bug is a pattern, and name its other sites;
    - at most 5 nits;
    - a removed or skipped test is a failure unless the spec says so.
- **Nobody writes it by hand.** For a new project, the onboarding skill runs `doctor setup --write`
  after the interview. For an existing project, `doctor setup` drafts it from BUILD.md, the README
  headings and the titles of the last 20 merged PRs (`mergequeue/merged.go:48` already reads
  merged PRs), and prints which parts are drafts.
- **Retro rows** add one line per accepted lesson. They are guardrail changes and go through §2.3.
- **Readers.** The reviewer roles' templates (`roles/foureyes.md`, `roles/reviewer-codex.md`,
  `roles/security.md`) and `skills/agent-bus/references/gating.md` say: read `REVIEW.md` at the
  **base**, not the head under review; a PR that edits it is judged by the base's rules.
- **Fresh reviewer, author fixes.** This is already true: approvers exclude the author
  (`bus/approvers.go:9-25`), and reviewers are separate sessions. The new rule, in the master skill:
  **one fix round, then the merge rules decide.** Master does not re-challenge a third time without
  the person.

### 3.2 Depth decided by paths

`guardrail.Classify(paths)` gives one class, checked **in this order**:

1. **risky:** any path is on the guardrail list or on ABM's `neverSmall`, for ABM; or the paths
   were not classified (§2.3, fail-closed);
2. **docs-only:** every path matches the docs globs, `docs/**` and `*.md`
   (`cmd/agentbus/deliversmall.go:47`);
3. **normal:** everything else.

Risky wins over docs-only (foureyes r3 F5): a PR of only `REVIEW.md` or `BUILD.md` matches `*.md`
**and** the floor, and it is risky. In `deliver`, an error while reading the diff gives risky as
well, never "normal".

| Class | Reviewers needed (in `deliver` and in readiness) |
|---|---|
| docs-only | 1 approve, checks green |
| normal | 1 approve |
| risky | 2 approves, one of them `foureyes` |

- **Who decides the class.** The dispatcher computes it from the head's paths (§2.2), and `deliver`
  computes it from the same `merge-base..head` diff. The author never declares it.
- **Shared rule.** `deliver.go:388-402` and `readiness.go:96-97` both call one function,
  `review.Needed(class, approvers)`, so they cannot disagree. Test: a table run through both
  callers.
- **Setting.** `review.depth = paths|off`, `PersonOnly`, per project, default `paths` **for every
  project, agent-bus-monitor included** (Q3 = B, the person's answer: one reviewer for normal PRs
  here too, two for risky ones). `off` keeps today's rule, 2 approvals everywhere, for a person who
  wants it back.
- **ABM's risky set** is its `.agentbus/guardrails` (added by item 2's `doctor setup` run on this
  repository) plus `neverSmall` (`cmd/agentbus/deliversmall.go:21-42`), which stays in Go. Every
  file that decides the class is itself risky: `deliversmall.go`, `mergequeue/**`, `config/**` are
  in `neverSmall`. Item 4 adds `review/**`, `guardrail/**` and `cmd/agentbus/deliver*.go` to it.
- **Existing delivery settings.** `delivery.single_approval` stays as it is. With `review.depth =
  paths`, its `small` rule is ignored, and `doctor` says so.

### 3.3 Tests

- **Classify:** docs-only, normal, risky (guardrail path), risky (ABM `neverSmall`), and a mixed PR
  of docs and risky files, which is risky.
- **Precedence:** a PR of only `REVIEW.md` is risky, as is one of only `BUILD.md`; a PR of only
  `docs/a.md` is docs-only (F5).
- **Unclassified:** risky through both callers. In `deliver`, a diff read error gives risky (F4).
- **`review.Needed`:** each class times 0, 1 and 2 approvals, through `deliver` and through
  `Readiness`. These are two paths into one rule, so each gets its own test.
- **`review.depth=off`:** both callers need 2, as today (the existing tests stay green unchanged).
- **Risky with 2 approvals and no foureyes:** refused.
- **The author's verdict never counts:** the existing test stays.
- **ABM:** a PR touching only `cmd/busmon/x.go` needs 1; one touching `bus/x.go` needs 2 with
  foureyes; one touching `review/needed.go` needs 2 (the rule protects its own file).
- **`RenderReview` golden.**
- **`doctor setup`:** drafts REVIEW.md when missing, and proposes a diff when present.

### 3.4 Files

| Area | Files |
|---|---|
| Classification | `guardrail/` (Classify), new `review/needed.go` (+test) |
| Gates | `cmd/agentbus/deliver.go`, `cmd/agentbus/deliversingle.go`, `cmd/agentbus/deliversmall.go` (`neverSmall` gains `review/**`, `guardrail/**`, `cmd/agentbus/deliver*.go`), `mergequeue/readiness.go` |
| Template | `onboard/review.go` (render, +golden), `cmd/agentbus/doctorcmd.go` |
| Settings | `config/keys.go` (`review.depth`) |
| Roles, skills | `roles/foureyes.md`, `roles/reviewer-codex.md`, `roles/security.md`, `skills/agent-bus/references/gating.md`, `skills/agent-bus-master/SKILL.md`, `skills/agent-bus-onboard/SKILL.md` |

### 3.5 Risks

- **Fewer reviewers on normal PRs, ABM included.** This is the directive's intent and the person's
  answer to Q3. What bounds it: the risky set of §3.2, and the class computed from the head by
  the dispatcher, never by the author.
- **A mis-listed path makes a risky change "normal".** The floor and ABM's `neverSmall` bound this
  for ABM. For another project, the list is the person's at onboarding.

### 3.6 What Q3 = B changes in agent-bus-monitor: the gates and the rule files

Search for every statement of the two-reviewer rule. The command, at base `9c42b4d29`:

```
git grep -n -i -E "two approv|both approv|2 approv|both reviewers|two reviewers|two approving|second reviewer|two verdicts" origin/dev -- . ':!docs/superpowers' ':!docs/audits' ':!docs/memory/journal' ':!CHANGELOG.md' ':!docs/operator-notes.md'
```

It gives 83 hits. The count gates were found with `grep -rn -E "n < 2|n >= 2|< 2 \{|>= 2 \{"` over
`bus plan mergequeue internal/dispatchsvc cmd/agentbus cmd/busmon` (non-test). Every hit is placed
below or excluded with its reason.

**Reviewer-count gates (code; the only two):**

| Gate | Today | After item 4 |
|---|---|---|
| `cmd/agentbus/deliver.go:391`, `len(reviewers) < 2` (message `:400`, "both reviewers must approve the head") | 2, or single-approval small | `review.Needed(class, reviewers)`; the message names the class and the count |
| `mergequeue/readiness.go:96`, `n < 2` | 2 | the same `review.Needed`, with the class on the `MergeItem` |

Not gates, checked:

- `bus/verdicts.go:28` (`RollUp`) decides a state from the latest verdicts and counts no
  approvers.
- `bus/requests.go:539` counts request fields.
- The other `< 2` hits are argv counts.

**Code that only says "both" (text, changed to "the needed approvals"):**

- `cmd/agentbus/deliver.go:73,383,440,524`;
- `cmd/agentbus/deliversingle.go:54`;
- `cmd/agentbus/commands.go:641` (the `--single-approval` help);
- `cmd/busmon/planboard.go:29` and `cmd/busmon/work_model.go:24` (comments; APPROVED is derived
  from `RollUp`, so its behaviour is unchanged).

`cmd/agentbus/reviewers.go:18,24,60` and `skills/agent-bus-master/SKILL.md:223,227` ("second
reviewer" as a role tier) are kept: they name a model tier, not a count.

**Rule files (prose that tells agents how many reviewers to challenge):**

- `skills/agent-bus/SKILL.md:236`;
- `skills/agent-bus/references/gating.md:15`;
- `skills/agent-bus-master/SKILL.md:235,965`;
- `roles/coder2.md:41,58`. `roles/coder.md` states no count: `grep -n -i 'both\|two'
  roles/coder.md` finds nothing, and its review lines `:64,74` are kept;
- `README.md:39,185`;
- `CONTRIBUTING.md:107`;
- `docs/OPERATIONAL-GUIDE.md:126,129,255`.

Each says instead: challenge the reviewers that `agentbus review class` names. It is a new subcommand
beside the existing `review pick` (`cmd/agentbus/main.go:647-648` routes `review` to
`runReviewPick`, `cmd/agentbus/reviewpick.go:79-81`, which accepts only `pick`). It prints §3.2's
class and its count for the current branch against its base. For a risky change that is foureyes and one
other.

**Shared memory:** the decision note `docs/memory/decisions/2026-11-02-forge-delivery.md` (the
4-eyes proof) gets a new decision note, "review depth by paths (2026-12-18)", which it links to.
The index line changes through `agentbus mem sync`. CLAUDE.md's rule list names no count, so it is
unchanged.

**Operator notes:** a new fragment `docs/operator-notes.d/claude-bp-4.md`, and
`docs/operator-notes.d/views-redesign-4.md:5`. Its APPROVED section is described as "both reviewers
approved"; it becomes "the needed approvals". It is an unreleased fragment, so editing the bullet
it holds is allowed. The fragments
`merge-popup-setting.md:1-2` and `single-approval-2.md:18-19` record past releases and are kept, as
history.

**Kept on purpose, with the reason:**

- tests and goldens (`*_test.go`, `testdata/`, `tests/skills_test.sh`): they change with the code
  they test, in the same PR, where `review.depth=off` keeps them as they are;
- `docs/releases/*`, `docs/evaluations/*`, `docs/memory/retros/*`: dated records;
- `docs/AGENT-BUS-GUIDE.md:131,504-505`: examples of one verdict, still true;
- `cmd/agentbus/initcmd.go:123`: a comment crediting a past review;
- `skills/agent-bus-security/SKILL.md:24`: two reviewers finding one cause, still possible.

**Files added to §3.4 by this:** the rule files above, `cmd/agentbus/commands.go`, `cmd/busmon/planboard.go`,
`cmd/busmon/work_model.go`, `cmd/agentbus/reviewpick.go` (the `class` route), a new `cmd/agentbus/reviewclass.go` (+test),
and the decision note. `skills/agent-bus/SKILL.md` is also touched by item 1 (the `done` rule),
which is why 1/4 stays serial (§8).

## 4. Item 3: acceptance tests before code

- **The spec carries the acceptance tests.** The architect's spec adds a `## Acceptance tests`
  section:
  - the tests are outside-in, through the public entry point;
  - property-based where an invariant holds over inputs;
  - differential for a refactor or a migration: the old and new code on the same inputs.
- **The architect writes them first,** under `tests/acceptance/` (the language's own layout: for
  Go, a package under `tests/acceptance/`; for others, the runner BUILD.md names), on the spec's
  branch.
- **Review before code.** The tests are reviewed with the spec: one reviewer, short, on what they
  prove. They merge before any coder starts.
- **Coders may not change them.** A coder's PR touching `tests/acceptance/**` is a guardrail change
  (item 2): flagged, the person's typed word, and the launch deny spares the round. The architect
  skill says that changing an acceptance test goes back to the architect.
- **Mechanical part:** `check.sh` runs them (the Verify block includes the acceptance runner). The
  master skill says a coder's request is sent only once the spec's acceptance tests are on the base,
  and `plan` gains a check line naming them. The `check` field already exists in `plan.Task`
  (`plan/plan.go:66-90`).

### 4.1 Tests

- **The skills say so:** grep tests in the style of `TestSkillGoTestLinesAreCapped`.
  `roles/architect.md` and `skills/to-spec`-derived instructions name the section, and the master
  skill names the order.
- **A coder PR touching `tests/acceptance/x`** is flagged (item 2's test, extended).
- **`check.sh` rendered from a BUILD.md** whose Verify block names the acceptance runner runs it
  (golden).

### 4.2 Files

`roles/architect.md`, `skills/agent-bus-master/SKILL.md`, `skills/agent-bus-onboard/SKILL.md` (the
Verify block names the acceptance runner), `onboard/check.go` (only if the runner needs a row in the
tool table), and the skill grep test. No `bus/` change.

**Risk:** a small task, one with no new behaviour, does not need acceptance tests. The architect
role already sends small tasks straight to a coder, without a spec, and that rule stays.

## 5. Item 5: parallelism enforced at accept

The dispatcher starts no task. Master sends tracked requests, and an agent's `request accept`
starts the work. The enforcement point is therefore `request accept`: the same Lua script that
already enforces `board.wip_limit` and `branch_owner` (`bus/requests.go:655-677`). That makes it
atomic: two accepts at once cannot both pass (test).

- **Declared files.** `request send --paths <glob,...>` stores `r.paths`. The master skill takes them
  from the spec's step table, the "planned file-based task split". `plan.Task` gains `Paths
  []string`, and master passes it as `--paths` when it sends the request for that task (master skill).
  Nothing in `plan/` sends requests: `plan/command.go` builds suggested commands only (`:67`).
- **Overlap rule.** An accept is refused when another accepted request of the project has paths that
  may overlap. The refusal names that request.
  - The rule is the mission rule, `mission.Overlap` (`mission/paths.go:31-35`): a file of the tree
    matches both, or one pattern's literal prefix is a prefix of the other's. It is conservative on
    purpose ("a false positive costs parallelism").
  - For the Lua check, Go precomputes each request's literal prefixes at `send` time and stores them
    as `r.prefixes`. Lua compares prefixes only: segment-wise "one is a prefix of the other".
  - Examples: `cmd/busmon/**` gives prefix `cmd/busmon/`; `bus/requests.go` gives `bus/requests.go`;
    `**/*.md` gives the empty prefix, which overlaps everything.
  - The tree-file half of `Overlap` is not evaluated in Lua: the prefix half alone is conservative.
    Test: the pairs from `mission/paths_test.go`, judged by both, never disagree towards "no
    overlap".
- **No paths declared.** The request overlaps nothing; this is today's behaviour. The master skill
  requires paths for coder requests, and `doctor` lists accepted coder requests without them.
- **Concurrency cap.** `board.coder_cap`, `PersonOnly`, default 3, counts accepted requests held by
  roles whose profile has `check_gate = true` (item 1), project-wide. The person's high priority
  passes it, as it passes the WIP limit.
- **Resuming is never refused,** as today.

### 5.1 Tests

- **Accept:**
  - overlapping prefixes: refused, the other request named;
  - disjoint prefixes: accepted;
  - empty prefix: refused against any;
  - no paths: accepted.
- **Two accepts at once** on overlapping requests: exactly one passes (two goroutines on the
  disposable broker).
- **Cap:** the 4th gated accept is refused at 3; a non-gated role is not counted; high priority
  passes; resume is not refused.
- **The prefix derivation** against `mission.Overlap`'s cases.

### 5.2 Files

`bus/requests.go` (Lua and send), `bus/requests_test.go`, `cmd/agentbus/commands.go` (`request send
--paths`), `cmd/agentbus/requests.go` (`--paths`,
and the gated agents' names passed to the Lua cap, read through item 1's `check_gate` accessor in
`rolecfg`), `cmd/agentbus/doctorcmd.go` (the listing of accepted coder requests without paths),
`plan/plan.go` (`Paths`), `plan/read.go` (parse it), `config/keys.go` (`board.coder_cap`),
`skills/agent-bus-master/SKILL.md`, `cmd/busmon` request detail (show the paths; one view file).

### 5.3 Risks

- **A broad glob blocks everyone.** The refusal names the holder. Master narrows the paths or waits.
- **`bus/requests.go` is a hot file.** No other item touches it.

## 6. Item 6: periodic PR mining

- **Trigger.** Every 14 days or 50 merged PRs, whichever comes first, the dispatcher's health loop
  sends sentinel one directive: `mine the last 50 merged PRs`. It is fenced like `DailyWake`
  (`dispatch/health.go:194-208`, `bus/health.go:175-199`) and has a new key, `mining.every_days` /
  `mining.every_prs`.
- **Sources** (what exists, and what is added):
  - **reject verdicts** of the ledger with their finding kinds and bodies (`bus/stream.go:183-190`).
    These are this project's review comments: our reviewers do not comment on the forge;
  - **a CI history,** which does not exist (model-follow §6.1's table, "Missing: a CI history").
    Item 6 adds `{p}:cihist`: per head, `{pr, author, red|green, failing checks, at}`. The merge-queue
    pass writes it, under the dispatch lease, capped at 2000 entries. model-follow step 7 then reads
    the same record, and the two specs must not build two;
  - **merged PRs:** number, title, head (`mergequeue/merged.go:48`).
- **`agentbus mine [--since <n>]`** prints the grouped evidence:
  - repeated finding kinds per path glob;
  - repeated failing check names;
  - each with the verdict and PR ids.
  Sentinel reads it and files **at most 3 proposals** through the existing retro path (`agentbus
  retro propose`, `cmd/agentbus/retropropose.go:227`). Each proposal is a test, a lint rule or a
  REVIEW.md line.
- **Approval.** Peer auto-approval is not built (§0), so every row goes to the person until
  retro-peer step 4 is built (Q5 = A, the person's answer). REVIEW.md rows are guardrail changes (item 2) in any case.

### 6.1 Tests

- **Trigger:** fires at 50 merges, fires at 14 days, fires once per window (fenced; two dispatchers),
  and does not fire with no sentinel registered.
- **`{p}:cihist`:** written on red and on green; one entry per head (idempotent pass); capped.
- **`mine` grouping:** a fixture ledger with 3 rejects of one kind on one path gives one group with
  the 3 ids.
- **The directive text is fixed;** no ledger text goes into it.

### 6.2 Files

`cmd/agentbus/commands.go` (`mine`), `dispatch/health.go`, `bus/health.go`, new `bus/cihist.go` (+test), `mergequeue/ciloop.go` (write the
history), `internal/dispatchsvc/healthchecks.go`, new `cmd/agentbus/minecmd.go` (+test),
`cmd/agentbus/main.go`, `cmd/agentbus/help.go`, `config/keys.go`, `roles/sentinel.md`,
`skills/agent-bus-sentinel/SKILL.md`.

## 7. Item 7: permissions of Claude agents

- **`agentbus doctor permissions`** lists, for each worktree of the project, the `allow` rules of
  `.claude/settings.local.json` and of the launch's own `[tool_rules]`. It flags:
  - **specific dangerous rules**, which skip the auto-mode classifier: `Bash(git push *)`, `Bash(gh
    pr merge *)`, `Bash(agentbus deliver *)`, `Bash(rm -rf *)`, `Bash(curl * | sh)`, and any
    `Bash(*)` or `Bash(<interpreter> *)`. The table extends `codexDangerous`
    (`cmd/agentbus/codexallows.go:19-26`), which is moved to a shared `rolecfg` table and not copied;
  - **any allow that matches a guardrail path,** for example `Edit(.claude/**)`.
  It reads the files only, never `.env` or secret paths, and changes nothing. `--prune` prints the
  `jq` line to remove a flagged rule, for the person to run.
- **Auto mode.** Claude roles already launch with `permission = "auto"` (`roles.toml:17-20`,
  rendered as `--permission-mode`, `rolecfg/launch.go:314`). `doctor permissions` reports a gated role launched otherwise.
- **Sandbox (optional, off by default).** A profile option `sandbox = true` renders, in the launch's
  `--settings`:
  - `sandbox.enabled: true`;
  - `failIfUnavailable: true`;
  - `allowUnsandboxedCommands: false`;
  - the test runner **not** in `excludedCommands`.
  `doctor permissions` proposes it per project, and never sets it. The rendered keys are a premise
  about Claude Code's settings schema: the PR probes them on a throwaway session, and the probe goes
  in the PR.

### 7.1 Tests

- **Flagging:** fixture `settings.local.json` files with each dangerous form, a benign `Bash(go test
  *)`, and a guardrail-path allow.
- **Secrets:** a `.env` beside the file is never opened (an `open` trace or a path recorder in the
  test).
- **Shared table:** `codexDangerous` and the shared table give the same verdicts (the existing codex
  tests stay green).
- **Sandbox:** the golden of the settings JSON with and without the option.

### 7.2 Files

`cmd/agentbus/doctorcmd.go`, `cmd/agentbus/commands.go` (`doctor permissions`, `--prune`), `cmd/agentbus/codexallows.go`, new `rolecfg/dangerous.go`,
`rolecfg/launch.go`, `rolecfg/config.go`.

## 8. File conflicts between items

Every pair of items with at least one file in common. Items run in the order 1, 2, 4, 3, 5, 6, 7,
one PR each from `origin/dev` after the previous one merges. A pair marked **serial** must never run
as parallel PRs.

| Pair | Shared files (from each item's Files table) | Rule |
|---|---|---|
| 1 / 2 | `cmd/agentbus/doctorcmd.go`, `rolecfg/launch.go`, `bus/mergequeue.go`, `internal/dispatchsvc/mergequeuechore.go` | serial |
| 1 / 3 | `skills/agent-bus-onboard/SKILL.md`, `onboard/check.go` | serial |
| 1 / 4 | `doctorcmd.go`, `commands.go`, `config/keys.go`, `skills/agent-bus-onboard/SKILL.md`, `skills/agent-bus/SKILL.md` | serial |
| 1 / 5 | `config/keys.go`, `cmd/agentbus/requests.go`, `commands.go` | serial |
| 1 / 6 | `config/keys.go`, `cmd/agentbus/main.go`, `cmd/agentbus/help.go`, `commands.go` | serial |
| 1 / 7 | `doctorcmd.go`, `commands.go`, `rolecfg/config.go`, `rolecfg/launch.go` | serial |
| 2 / 4 | `guardrail/`, `doctorcmd.go`, `cmd/agentbus/deliversmall.go`, `mergequeue/readiness.go` | serial |
| 2 / 5 | `doctorcmd.go` | serial |
| 2 / 7 | `doctorcmd.go`, `rolecfg/launch.go` | serial |
| 3 / 4 | `skills/agent-bus-master/SKILL.md`, `skills/agent-bus-onboard/SKILL.md` | serial |
| 3 / 5 | `skills/agent-bus-master/SKILL.md` | serial |
| 4 / 5 | `config/keys.go`, `commands.go`, `skills/agent-bus-master/SKILL.md` | serial |
| 4 / 6 | `config/keys.go`, `commands.go` | serial (a one-line conflict on a hot file, and a golden count of settings bumped twice) |
| 4 / 7 | `doctorcmd.go`, `commands.go` | serial |
| 5 / 7 | `doctorcmd.go` (item 5's listing; foureyes r3 F6), `commands.go` | serial |
| 6 / 7 | `cmd/agentbus/commands.go` (`mine`, `doctor permissions`; foureyes r5 F8) | serial |
| 5 / 6 | `config/keys.go`, `commands.go` | serial (same reason) |
| 2 / 3, 2 / 6, 3 / 6, 3 / 7 | none | **may run in parallel** |
| §9 (audit addendum) / any | none | may run at any time |

The checkpoint after item 2 holds items 3 to 7 back, so the only parallel window this plan opens is
after it:

- item 3 beside item 6 or 7.

Each still starts from `origin/dev`.

**Collisions outside this plan:**

- **busmon.** Item 2 touches `cmd/busmon/merge_keys.go`, `now_model.go` and the merge dialog view,
  and item 5 one request-detail view. The board-v3 steps (spec PR #1227, `2026-12-17-board-v3-plan.md`
  §7) touch `board_*.go`, `plan_*.go`, `keys.go`, `palette.go`, `tour.go`, `theme.go`. Overlap:
  `keys.go`, only if item 2's key goes there. Item 2 keeps its typed word inside the merge dialog's
  own handler (`merge_keys.go`), so no `keys.go` change is needed. Master still checks the open
  board-v3 PRs before dispatching item 2.
- **model-follow.** Step 7 (CI history) and item 6 must share `{p}:cihist`. Whichever lands second
  reads the first's record.

## 9. Prompt-audit addendum: re-run after each model change

The harness audit's re-audit triggers are row P16 (`docs/audits/harness-audit.md:187`): a merge
into `dev` that touches `roles/*.md` or `skills/*/SKILL.md`, `agentbus init`, or the 5th applied
retro lesson. It is skipped when the content hashes equal those of §5.

The addendum adds:

- **trigger (d):** a role's model changes, by either of:
  - a merged change of a profile's `model` in `roles.toml`;
  - a recorded generation change in `{p}:modelseen` (model-follow §6.1, step 6, not built yet).
    Until step 6 exists, (d) is the `roles.toml` change only.
- **skip rule:** the skip by equal hashes does **not** apply when the audit's recorded target model
  (§1, "Target model") differs from the role's model now. §5 records the model per audited group
  beside the hashes.

**Files:** `docs/audits/harness-audit.md` (§3 row P16, §5) and `docs/audits/harness-audit/hashes.txt`
(a model column). This is docs only, with no other item's files.

## 10. The person's answers (relayed by master, `1797627872836-0`)

- **Q1 = A** (`1797627969325-0`). The deny rules are built at each launch (§2.4), and no
  `.claude/` file is committed in a managed repository.
- **Q2 = A.** A project whose `check.sh` exists but whose PR has no CI result: amber `check.sh never
  ran on this head`, mergeable with the person's yes (§1.5, built in item 2).
- **Q3 = B.** Review depth by paths in agent-bus-monitor too: 1 reviewer for normal PRs, 2 for
  risky paths (§3.2, and §3.6 for the gates and rule files that change).
- **Q4 = A.** The person types the word `guardrail` for a guardrail merge (§2.3).
- **Q5 = A.** PR-mining rows go to the person until retro-peer step 4 is built separately (§6).
