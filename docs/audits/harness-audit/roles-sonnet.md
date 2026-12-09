# Prompt audit: `roles/master.md`, `roles/docs.md`, `skills/agent-bus-docs/SKILL.md`

## Assumptions

- **Scope:** the three named files. I read other project files only to check their claims. I edited nothing.
- **Excluded, as you asked:** user-level `~/.claude` files, and the project's `CLAUDE.md` and `AGENTS.md`.
- **Target model:** Claude Sonnet 5.5. Both roles use the `claude-sonnet-auto` profile in `roles.toml`.
- **Project root:** `/data/projects/agent-bus-monitor-wt/harness-audit`.
- **No git history:** `.git` is a file here (a worktree), so I couldn't tell which side of a conflict is newer. Auditing the main checkout would give history.
- **Not checked:** the `wayfinder` and `to-tickets` skills, which I didn't find among the project's skills. A few of my searches named files that don't exist and returned errors; I made no finding from those.
- .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

## Summary

The problems are stale facts and conflicting instructions, not dated prompting style:

1. **master's boot status command fails.** It leaves out the agent name, so the CLI rejects it.
2. **The docs skill asks for one reviewer**, but by default `agentbus deliver` refuses a head without two.
3. **Both roles have `subscribe` or wake instructions that conflict** with how the bus works, and master's boot step can silently acknowledge waiting messages.

| Group | Findings |
|---|---|
| 1. Dated prompt text | 0 |
| 2. Brittle config and skills | 13 |
| 3. Tool descriptions | not applicable |
| 4. Request config | not applicable |

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

## Findings: high confidence

**1. `roles/master.md:19`: broken command** (volatile specifics) → **rewrite**
> `agentbus status working "master online"`

The usage is `status <agent> <state> [message...]` (`cmd/agentbus/commands.go:25`). Here `working` is read as the agent and `master online` as the state, which `bus/stream.go:430` rejects.

**2. `skills/agent-bus-docs/SKILL.md:52-63`: one reviewer is not enough** (volatile specifics) → **rewrite**
> "**Ask for the 4-eyes review** … `agentbus challenge <reviewer>` … Exit 3 means no current APPROVED verdict names your head"

`cmd/agentbus/deliver.go:388-398` requires two current approvers. `delivery.single_approval` defaults to `off`. A docs agent following the skill gets one approval, hits exit 3, and finds no matching cause in the text.

**3. `roles/docs.md:16`: wrong order** (volatile specifics) → **rewrite**
> "When the PR is open and the review requested, report it and stop."

The PR can't be open before the review: `deliver` opens it only after approval (skill steps 6 and 7).

**4. `roles/docs.md:16-17`: arming conflicts with the bus skill** (conflicting instructions) → **rewrite**
> "Arm `agentbus subscribe docs` only if an answer is on its way"

`skills/agent-bus/SKILL.md:119` says: "While `dispatch up`, **do not re-arm `subscribe` just to wait for an answer**". A bare `subscribe` also acknowledges older entries unseen (`:79-80`).

**5. `roles/master.md:60`: removed UI panel** (volatile specifics) → **rewrite**
> "propose it to the person in For you"

`docs/operator-notes.d/busmon-future-2.md:1` says "busmon has no For you panel any more".

**6. `roles/master.md:23-25` against `:27-30`: arm always, or only sometimes** (conflicting instructions) → **rewrite**
> "5. Arm for directives: run `agentbus subscribe master`" / "With `dispatch up` … when nothing is in flight, do not re-arm"

Boot step 5 arms unconditionally. I made step 5 defer to the more specific paragraph.

**7. `roles/master.md:23,32`: boot can discard waiting messages** (conflicting instructions) → **flag**
> `agentbus subscribe master`, `agentbus subscribe master 3600`

With no `--since`, `subscribe` starts at "now". `skills/agent-bus-master/SKILL.md:749-752` says older entries are acknowledged unseen. A person's messages and some others survive, but a peer's report may not. `roles/docs.md:11` already drains first.
**For you to decide:** I suggest adding a boot step before step 5: ``Take what is already waiting: `agentbus subscribe --drain --brief master`.`` It's not in the diff because it adds a command.

**8. `roles/master.md:41-42`: names only one reviewer** (conflicting instructions) → **flag**
> "gate every task on a `foureyes` review"

Delivery needs two (`deliver.go:397`, `skills/agent-bus-master/SKILL.md:959`). This is an approval gate, so the wording is your call. Suggested: "gate every task on both reviewers' approval of its head".

## Findings: medium confidence

**9. `skills/agent-bus-docs/SKILL.md:18-20` against `:99-105`: when to close the request** (conflicting instructions) → **move**
> Step 2, at branch creation: "Close a tracked request for it with `agentbus request done <task> --commit <sha>`"
> Later: "`request done` when it is delivered"

At step 2 there is no commit yet, and following it closes the request before any work. I moved the command to "Your tracked request". This also drops the internal task tags `conflict-owner` and `board-drift`.

**10. `roles/master.md:64-65`: incomplete context hand-off** (volatile specifics) → **flag**
> "write a hand-off … and use your client's verified session reset procedure"

The dispatcher's alert asks for `agentbus handoff` (`dispatch/contextalert.go:125`), and the dispatcher then types `/clear` (master skill `:1079-1081`). The role never mentions declaring the hand-off, and master doesn't load the `agent-bus` skill that explains it.
**Suggested:** "If you are told your context is high, report your hand-off, then declare it with `agentbus handoff master --report <id>`; the dispatcher clears your session. On a client it can't clear, use that client's reset procedure. Never ignore the notice."

**11. `roles/master.md:42` against `:45-46`: one task, or parallel tasks** (conflicting instructions) → **flag**
> "keep **one task in flight at a time**" / "independent units run in parallel on disjoint files"

The skill also allows a second implementer (`:114`). If you mean one per implementer, say "one task in flight per implementer". It's a limit, so I left it.

## Findings: low confidence

**12. `skills/agent-bus-docs/SKILL.md:122-123` against `:36`** → **flag**
"A plan you write: …" sits beside "You never edit the plan." If docs never writes plans, delete the bullet. If it writes some other kind, say which.

**13. `skills/agent-bus-docs/SKILL.md:37-39`** → **flag**
`go run ./cmd/agentbus mem notes` works only in this repository. Line 44 marks its equivalent with "here:", but this one doesn't, although the skill reads as shared across projects.

## Seen outside the scope (not in the diff)

These are in files master or docs load, so they are worth a follow-up run:

- `skills/agent-bus-master/SKILL.md:680-684` and `:1074-1075` tell master to wake peers through their panes. `:9-11` and `:766-767` say it never types into a peer's terminal. **This looks like the most important one.**
- Same file, `:891-893`: "Route review over `cmd`, not the formal `challenge`/`verdict` gate". But `deliver` requires verdicts (`:957-961`).
- "For you" also appears at `:901`, `:975` and `:1024` of that file, and at `skills/agent-bus/SKILL.md:154`.

## Proposed diff

Covers findings 1–6 and 9. Findings 3 and 4 share a hunk because they are on the same two lines.

```diff
--- a/roles/master.md
+++ b/roles/master.md
@@ -19 +19 @@
 # finding 1
-3. Publish presence: `agentbus status working "master online"`.
+3. Publish presence: `agentbus status master working "master online"`.
@@ -23,3 +23,3 @@
 # finding 6
-5. Arm for directives: run `agentbus subscribe master` as a background task. This is the
-   wake-on-exit model — it prints ONE directive then exits and re-invokes you; do **not**
-   wrap it in a `while` loop.
+5. Arm for directives only when "Armed or asleep" below says to: run `agentbus subscribe master`
+   as a background task. This is the wake-on-exit model — it prints ONE directive then exits and
+   re-invokes you; do **not** wrap it in a `while` loop.
@@ -60 +60 @@
 # finding 5
-`dev` head, propose it to the person in For you, push it fast-forward on their yes, and keep a
+`dev` head, propose it to the person with `agentbus ask`, push it fast-forward on their yes, and keep a

--- a/roles/docs.md
+++ b/roles/docs.md
@@ -16,2 +16,3 @@
 # findings 3 and 4
-When the PR is open and the review requested, report it and stop. Arm `agentbus subscribe docs`
-only if an answer is on its way; the dispatcher wakes you when work lands.
+Ask for the review, then stop. Once it is approved, deliver, report the PR and stop. While
+`dispatch up`, do not arm `subscribe` to wait: the dispatcher wakes you when a verdict or new work
+lands.

--- a/skills/agent-bus-docs/SKILL.md
+++ b/skills/agent-bus-docs/SKILL.md
@@ -17,4 +17,1 @@
 # finding 9 (removal)
 2. **Branch** `pr/<c>` from `<head>`: `git worktree add ../<repo>-pr-<c> -b pr/<c> <head>`.
-   Close a tracked request for it with `agentbus request done <task> --commit <sha> --branch
-   pr/<c> "<reply>"`: the board's branch names you as the owner a merge conflict goes back to
-   (conflict-owner); without it, `pr/` names no agent and the conflict goes to master.
@@ -52,4 +49,4 @@
 # finding 2
-6. **Ask for the 4-eyes review** on the bus, naming the commit:
+6. **Ask both reviewers for the 4-eyes review** on the bus, one challenge each, naming the commit:
    `agentbus challenge <reviewer> --subject pr-<c> "review the docs of <c> at <full sha>"`.
-   The reviewer's verdict must name that SHA (`--head`); a new commit needs a new verdict.
-7. **Deliver** once approved: `agentbus deliver pr/<c> --base <base> --subject pr-<c> --title "<c>: <what it delivers>" --body-file /tmp/pr-<c>.md`.
+   Each verdict must name that SHA (`--head`); a new commit needs new verdicts.
+7. **Deliver** once both approve: `agentbus deliver pr/<c> --base <base> --subject pr-<c> --title "<c>: <what it delivers>" --body-file /tmp/pr-<c>.md`.
@@ -60,4 +57,6 @@
 # finding 2
-   the URL or the ref to master itself. Exit 3 means no current APPROVED verdict names your head:
-   the review is pending or rejected, or the approval names another commit or none. Read its
-   message; answer a rejection first (fix, commit, ask again), then get an approval with `--head`
-   on the final SHA. Never work around it by `git push`, by merging, or by pushing to `<base>`.
+   the URL or the ref to master itself. Exit 3 means the approvals on your head are not enough:
+   a review is pending or rejected, an approval names another commit or none, or only one reviewer
+   has approved (the person's `delivery.single_approval` setting can let one do for a small
+   change). Read its message; answer a rejection first (fix, commit, ask again), then get the
+   approvals with `--head` on the final SHA. Never work around it by `git push`, by merging, or by
+   pushing to `<base>`.
@@ -101,5 +100,8 @@
 # finding 9 (new location)
-Accept it when you start (`agentbus request accept <task>`). Once the PR is challenged, mark it
-`agentbus request review <task> --branch <b>`: it then does not count against the project's
-work-in-progress limit (`board.wip_limit`). Accept it again for a reject, and `request done` when
-it is delivered. Put a delivered branch in review from its checkout; its merge closes it
-("closed on merge", board-drift), or with `--more` sends it back for the next step.
+Accept it when you start (`agentbus request accept <task>`). Once you have asked for the review,
+run `agentbus request review <task> --branch pr/<c>` from that branch's checkout: it then does not
+count against the project's work-in-progress limit (`board.wip_limit`). Accept it again for a
+reject. Once the PR is delivered, close the request with `agentbus request done <task> --commit
+<sha> --branch pr/<c> "<reply>"`: the board's branch names you as the owner a merge conflict goes
+back to; without it, `pr/` names no agent and the conflict goes to master. If the merge lands
+first, it closes the request ("closed on merge"). A step reviewed with `--more` goes back to
+`accepted` when it merges, and `request done` is refused until then.
```

## Before you apply

Some tests match text in these files: `TestNeverIdleOnAnUnmergedPR`, `TestMasterAnswersPeopleOnTheBus`, the `person.language` check in `rolecfg/personlanguage_test.go`, and the checks in `releaserecap_test.go` and `retroskills_test.go`. The diff appears to keep every string I saw them require, but I didn't run them.