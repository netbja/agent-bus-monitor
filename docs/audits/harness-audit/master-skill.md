# Prompt audit: `skills/agent-bus-master/SKILL.md`

Nothing was edited.

## Assumptions

- **Scope:** `skills/agent-bus-master/SKILL.md`, plus the master role prompt `roles/master.md`, which loads with it (I read your note about role templates as covering it).
- **Read only to check claims:** `skills/shared/dialogue-style.md`, parts of `skills/agent-bus/SKILL.md`, `roles.toml` and the Go source.
- **Skipped:** user-level `~/.claude` files and the project `CLAUDE.md`/`AGENTS.md`, as you asked. Other skills, role prompts and linked specs weren't audited.
- **Target model:** Claude Sonnet 5.5 (running this audit; master's profile is also `sonnet`).
- **Project root:** `/data/projects/agent-bus-monitor-wt/harness-audit`.
- **No git history:** `.git` is a file (worktree checkout), so which of two conflicting lines is newer comes from the code, not blame. Auditing the main checkout would give history.
- .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

## Summary

The skill has fallen behind the code. The tone and emphasis are fine; the problems are stale facts and sections that disagree.

The three that matter most:
1. It still tells master to **wake peers by typing into their panes**, which the holder refuses and other sections forbid.
2. Its **quota thresholds are wrong**: it says 85%, the code warns at 80% and drains at 90%, and a later section says 75/90.
3. Its pipeline section says plain `cmd`→report review is enough, but **`agentbus deliver` refuses without two approving verdicts** on the head.

Counts: Group 1 (dated prompt text): 0. Group 2 (stale or conflicting configuration): 13. Group 3 (tool descriptions): 0. Group 4 (request code): not applicable.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

## Findings

Line numbers are in `SKILL.md` unless another file is named.

### High confidence, in the diff

| # | Location | Evidence | Why it's wrong | Action |
|---|---|---|---|---|
| 1 | 29, 680-684, 741-745, 773, 1074-1076 | "you wake peers through their panes yourself"; "Manual pane wake is the sanctioned fallback"; "reach it via Resync (pane injection)" | `holder/server.go:296`: a process inside a terminal "may read but never start, close, submit or attach to type". Lines 41, 253 and 766 say the same. Resync no longer injects anything. | rewrite |
| 2 | 261-265 | "at **85%** of a window it sends you one directive" | `config/keys.go:479-481` defaults to 80/90/95. `dispatch/quota.go:368` sends that directive at the warning level; line 358 drains the run at the drain level. | rewrite |
| 3 | 101, 385-391, 596, 901, 975, 1024; `roles/master.md:60` | "busmon's For you lists…" | The panel was removed (`cmd/busmon/tea_layout.go:164`); its items are Now's "Needs you" rows (`now_model.go:48`). | rewrite |
| 4 | 937-938 | "Delivering `change/<c>` to `main` is yours" | Line 710 says "to the base", and line 1009 says `main` takes only promotions. | rewrite |
| 5 | 101-103 | "turn it into an ask… as you do for PRs to merge" | Line 975: "**never open an ask to list PRs** or to say 'please merge'". | rewrite |

### Medium confidence, in the diff

| # | Location | Evidence | Why | Action |
|---|---|---|---|---|
| 6 | 585 | "(a review, a go, a merge, a test)? That is a decision: open an ask" | A merge already in the queue must not get an ask (975-977). | rewrite |
| 7 | 80, 306 | "closes its tab", "closes the old tab" | `retire` closes a terminal (`cmd/agentbus/commands.go:542`). `--tabs` at 919 is a real flag and stays. | rewrite |
| 8 | 37-39, 640, 839-841 | `claude1`, `claude2`, `claude-worker`, `claude-4eyes` | `roles.toml` defines `coder` and `foureyes`. A copied command would address an agent it doesn't define. | rewrite |
| 9 | 341-342, 753-755 | "on 2026-11-14 the checks ended at 00:33…"; "has 210 such commands unread right now" | Incident history. "Right now" is a count nothing updates. | remove |

### Flagged for your decision (no diff)

These touch a gate or limit, or the fix adds a command.

**10. Review routing contradicts the delivery gate** (891-893 against 957-964; `roles/master.md:41`). High.
"Route review over `cmd`, not the formal `challenge`/`verdict` gate… plain cmd→report round-trips are cheaper and sufficient." But `cmd/agentbus/deliver.go:397` exits unless both reviewers approved the head. A master following line 891 gets work reviewed that it then can't deliver. Suggested:
> Anything you will deliver needs a recorded verdict naming its head from both reviewers (see "Delivering a branch"). Open it with `agentbus challenge <reviewer> --subject <s> "review <s> at <sha>"`. Plain cmd→report is enough only for advice that gates nothing.

Line 959 also omits that the person can allow one approval for small changes (`delivery.single_approval = "small"`, default `off`, `config/keys.go:829`). Add that if master should know it.

**11. The pipeline example dispatches with `cmd`** (841 against 756 and 794-808). High.
The skill says to assign work with `request send` because a `cmd` records no acceptance. Suggested:
> `agentbus request send <task> coder --plan <task> "Start Task N of <plan-file-path>. TDD, one task, report + hold when green."`

**12. Two sets of budget thresholds** (1068-1071 against 261-272). High.
Gotchas says wrap up at 75% and hold at 90%; the dispatcher uses 80/90/95, and lines 266-270 still allow delivery during a quota pause, which "full hold" doesn't. Either delete the percentages in Gotchas and point to "Quota running out", or say they are a deliberately stricter manual rule. Line 179 (no pops at 75%) reads as an intentional separate rule.

**13. Master's boot arms with a plain `subscribe`** (`roles/master.md:22-23, 32`). Medium.
`skills/agent-bus/SKILL.md:78-80` says arming with no `--since` silently drops what arrived while unarmed, and master's configured skills don't include `agent-bus`. Suggested step 5:
> Read what is waiting with `agentbus subscribe --drain --brief master`, then arm `agentbus subscribe master` as a background task.

**Minor, low confidence**
- Line 944, "Never `git push`… by hand", has an unstated exception at line 1027 (the promotion push). Adding "(except the promotion push below)" would settle it, but it loosens a prohibition, so it's your call.
- Lines 876-879 name this repository's own test files in a skill that other projects load.
- "Since v0.13", "Since v0.15", "Since the herdr exit" (9, 259, 287) and "it replaced `plan-drift`" (517) are history the reader doesn't need. Harmless.

**Outside the scope:** `cmd/busmon/keys.go:338, 437, 463` help strings still mention For you.

## Proposed diff

One hunk group per finding, so you can take them separately.

### 1. No pane writing by master
```diff
--- a/skills/agent-bus-master/SKILL.md
@@ 29
-  session-length TTL (`agentbus pilot claim --ttl 12h`) or stop — only the master drives panes.
+  session-length TTL (`agentbus pilot claim --ttl 12h`) or stop — only the master drives the team.
@@ 680-684
-- **While `dispatch down`:** the v0.7 rules below stand unchanged — you stay armed and you
-  wake peers through their panes yourself.
-- **Manual pane wake is the sanctioned fallback**, not a breach of the "only the dispatcher
-  types into panes" rule: use it while no dispatcher runs, or for a peer the dispatcher
-  escalated to you.
+- **While `dispatch down`:** you stay armed. You cannot wake a peer yourself (the holder refuses
+  it from your terminal); see "Peers disconnect when idle" below.
@@ 741
-## Peers disconnect when idle — bringing one back is YOUR job (when no dispatcher runs)
+## Peers disconnect when idle
@@ 745
-to do nothing. So assume peers are **not listening** unless you have just woken them.
+to do nothing. So assume peers are **not listening**.
@@ 773
-up`.** Without a dispatcher you are how peers come back, and where the human and the sentinel
+up`.** Without a dispatcher you are where the human and the sentinel
@@ 1074-1076
-  check `agentbus agents` staleness; if it's stale by design, reach it via Resync (pane injection)
-  instead — and keep the injection terse, unsubscribed doesn't exempt it from a shared session
-  budget either. With `dispatch up`, the cmd wakes it, unless escalated.
+  start the dispatcher or ask the person. With `dispatch up`, the cmd wakes it, unless escalated.
```

### 2. Quota thresholds
```diff
@@ 261-265
-- at **85%** of a window it sends you one directive, `Quota <provider> NN% (<window>, resets
-  HH:MM): finish what is in flight, start nothing new.` Do exactly that: land or park the task
-  in flight, dispatch nothing new to agents of that provider.
-- at **95%** it stops waking that provider's agents (busmon shows them `held`) until the reset;
-  their directives wait in their queues.
+- at the warning level (`dispatch.quota_warn`, **80%** by default) it sends you one directive,
+  `Quota <provider> NN% (<window>, resets <time>): finish what is in flight, start nothing new.`
+  Do exactly that: land or park the task in flight, dispatch nothing new to agents of that
+  provider.
+- at the drain level (`dispatch.quota_drain`, **90%**) on your own provider, it drains the run
+  and tells you: `Run draining for <provider>'s quota …: dispatch no new task; finish and deliver
+  what is in flight`.
+- at the hold level (`dispatch.quota_hold`, **95%**) it stops waking that provider's agents
+  (busmon shows them `held`) until the reset; their directives wait in their queues.
```

### 3. "For you" is now Now's "Needs you"
```diff
@@ 101-102
-merge`; see finding 5 for lines 101-103
@@ 385-389
-**`--needs` makes a report a triage item** (triage-dedupe §3.1). busmon's For you lists a report to
-the person only when it says it needs them; a `--needs` report to you or another agent never
-reaches For you (foryou-needs-master): an agent asks you, you ask the person:
+**`--needs` makes a report a triage item** (triage-dedupe §3.1). busmon's Needs you (on Now) lists
+a report to the person only when it says it needs them; a `--needs` report to you or another agent
+never reaches it (foryou-needs-master): an agent asks you, you ask the person:
 - `agentbus report master --to <person> --needs answer "<question>"` for a new question the person
-  must reply to; it stays in For you until the person writes to you;
+  must reply to; it stays in Needs you until the person writes to you;
@@ 596
-you (`retro 1 of N` in For you). Your own ask slot is never used, so a retro never blocks your
+you (`retro 1 of N` in Needs you). Your own ask slot is never used, so a retro never blocks your
@@ 901
-   For you lists only gates the person opened or that hold the person, never your reviews.
+   Needs you lists only gates the person opened or that hold the person, never your reviews.
@@ 975
-  branch at that head, or a local one in local mode). busmon shows each in For you, with a page of
+  branch at that head, or a local one in local mode). busmon shows each in Needs you, with a page of
@@ 1024
-3. **Passed: propose it in For you** with `agentbus ask`: the sha `S`, the PRs it carries
+3. **Passed: propose it to the person** with `agentbus ask`: the sha `S`, the PRs it carries
--- a/roles/master.md
@@ 60
-`dev` head, propose it to the person in For you, push it fast-forward on their yes, and keep a
+`dev` head, propose it to the person with an ask, push it fast-forward on their yes, and keep a
```

### 4. Missions deliver to the base
```diff
--- a/skills/agent-bus-master/SKILL.md
@@ 937-938
 The conductor merges only into `change/<c>`, never `main`, never pushes. Delivering `change/<c>` to
-`main` is yours: `agentbus deliver change/<c>` once it is reviewed (below).
+the delivery base is yours: `agentbus deliver change/<c>` once it is reviewed (below).
```

### 5. Model proposal ask (also covers line 101 of finding 3)
```diff
@@ 100-103
 **A sentinel model proposal** (`profile <p>: model <m> → <candidate>…`, from the
-`model-catalogue` check) is a decision for the person, never yours: turn it into an ask in For
-you, with the diff of the `roles.toml` line and the sentinel's evidence, as you do for PRs to
-merge. A `gone` model on a role in use is urgent (its next launch fails): the ask says so first.
+`model-catalogue` check) is a decision for the person, never yours: turn it into an ask,
+with the diff of the `roles.toml` line and the sentinel's evidence.
+A `gone` model on a role in use is urgent (its next launch fails): the ask says so first.
```

### 6. No ask for a queued merge
```diff
@@ 585-586
-- Delivered and the next step is the person's (a review, a go, a merge, a test)? That is a
-  decision: open an ask with the options (`go`, `changes`, `later`), which declares you `waiting`.
+- Delivered and the next step is the person's (a review, a go, a test)? That is a
+  decision: open an ask with the options (`go`, `changes`, `later`), which declares you `waiting`.
+  A merge the merge queue already lists needs no ask.
```

### 7. Terminal, not tab
```diff
@@ 80
-  a turn (`--now` takes the turn); it closes its tab and records it in `agentbus swaps`.
+  a turn (`--now` takes the turn); it closes its terminal and records it in `agentbus swaps`.
@@ 306
-   turn); then it closes the old tab, launches the role on the fallback, proves the new process and
+   turn); then it closes the old terminal, launches the role on the fallback, proves the new process and
```

### 8. Real role names
```diff
@@ 37-39
-agentbus agents --json          # {"claude1":{"state":...,"pane":"t3"},...}
+agentbus agents --json          # {"coder":{"state":...,"pane":"t3"},...}
 agentbus agents coder foureyes  # only those agents, same columns (--json too); unknown name: exit 1
-agentbus pane claude1           # just the terminal id; non-zero exit if none
+agentbus pane coder             # just the terminal id; non-zero exit if none
@@ 640
-agentbus notify "budget — session 25% (resets 25m) · claude1 141k ctx · claude2 88k ctx"
+agentbus notify "budget — session 25% (resets 25m) · coder 141k ctx · foureyes 88k ctx"
@@ 838-841
-Driving a multi-task plan through an implementer (e.g. `claude-worker`) + a reviewer (e.g.
-`claude-4eyes`):
+Driving a multi-task plan through an implementer (e.g. `coder`) + a reviewer (e.g.
+`foureyes`):

-1. **Point at the plan, don't paste it** — if peers share your repo/cwd, `agentbus cmd claude-worker
+1. **Point at the plan, don't paste it** — if peers share your repo/cwd, `agentbus cmd coder
```

### 9. Drop incident history
```diff
@@ 341-343
-A shell job that only writes a `.done` file wakes nobody: on 2026-11-14 the checks ended at 00:33
-and the project stood still until 09:09. The check-back never expires by itself: clear it once you
+A shell job that only writes a `.done` file wakes nobody, and the project can stand still for
+hours. The check-back never expires by itself: clear it once you
 have looked. Unlike `background`, it is not a display but a promise others can read
@@ 752-755
   entries are skipped instead. Either way the peer never sees it unless you or it choose a
-  floor on purpose. One live project has 210 such commands unread right now — among them two
-  merge authorisations whose branches are still unmerged. Unread is not proof they went
-  unexecuted; it does mean nobody can say they were seen.
+  floor on purpose.
```

## Before applying

- I found no copy of the main phrases being replaced in `.go` or `.sh` files, and the tests I spot-checked don't assert them. Still run `go test ./...` and `tests/run.sh`.
- I didn't verify every claim in the skill. In particular, line 271 (your own provider at 95% pauses the whole project) is left as written.