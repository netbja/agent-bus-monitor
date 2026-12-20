I found no wording in the five role files that the current model handles badly. What I did find is three commands or facts the code contradicts, and one rule that conflicts with how delivery works. I edited nothing; proposed diffs are at the end.

**Assumptions**
- **Scope:** `roles/coder.md`, `roles/coder2.md`, `roles/foureyes.md`, `roles/security.md`, `roles/architect.md`, in the project at `/data/projects/agent-bus-monitor-wt/harness-audit`. To check facts I also read the role and profile sections of `roles.toml`, `cmd/agentbus`, `bus/stream.go`, `skills/agent-bus/SKILL.md` and the forge-delivery decision note. I skipped `~/.claude`, `CLAUDE.md` and `AGENTS.md` as you asked, apart from citing one `CLAUDE.md` rule as evidence in finding 4.
- **Target model: Claude Opus 5.5.** All five roles launch with Claude Code's `opus` alias (`roles.toml:28-61, 228-290, 479-480`). The architect can also be launched on Fable (`alt_profiles = ["claude-fable"]`). The one Fable-only check, about who owns the code, doesn't apply because the architect writes no code.
- **No git history.** This worktree's `.git` is a file, not a directory, so I couldn't date any line or say which of two conflicting lines came first. An audit from the main checkout would have history.
- .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

**Summary**
1. **Wrong boot command in three files (high).** Usage is `status <agent> <state>`, but `coder.md`, `coder2.md` and `architect.md` boot with `agentbus status idle "coder online"`. That parses as agent `idle` with state `coder online`, so the command fails and presence is never published.
2. **Approval-rule conflict in foureyes (high, flag only).** `foureyes.md` says to keep challenge/verdict for big risks and approve routine tasks with a `report`. Delivery requires a 4-eyes proof tied to the exact commit, and the same file later tells foureyes to record verdicts against that commit.
3. **Command list in `security.md` that would prompt (high).** The "typed exactly" commands are listed as one `|`-joined line. Typed as shown, that pipeline matches no allow rule and prompts.

Counts: Group 1 (dated wording for the model): **0**. It has little emphasis and no reasoning scaffolds, boosters or generic "double-check" lines; `security.md`'s exact scripts are fragile commands and stay. Group 2 (stale facts and conflicts): **8** (4 with diffs, 4 flag-only). Group 3 (tool descriptions): not applicable. Group 4 (request code): not applicable.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

---

### Findings

**1. Wrong argument order in the presence command.** High confidence, rewrite (proposed only).
- **Where:** `roles/coder.md:13`, `roles/coder2.md:14`, `roles/architect.md:14`
- **Text:** `agentbus status idle "coder online"` / `agentbus status idle "coder2 online"` / `agentbus status working "architect online"`
- **Pattern:** Group 2, volatile specifics contradicted by the repository.
- **Why:** The usage is `status <agent> <working|idle|…> [message...]` (`cmd/agentbus/commands.go:25`). `main.go:448` passes `rest[0]` as the agent and `rest[1]` as the state. `bus/stream.go:430` then rejects `"coder online"` with `invalid state`. Nothing in `cmd/` adds the agent name automatically. `foureyes.md:14`, `security.md:14` and `skills/agent-bus/SKILL.md:113` all use the correct form.
- **Fix:** `agentbus status coder idle "coder online"`, and the same shape for the other two.
- **Outside scope, same bug:** `roles/sentinel.md:15`, `roles/deploy.md:15`, `roles/master.md:19`, and `skills/agent-bus/SKILL.md:480` (`agentbus status done`).

**2. `security.md` joins its exact commands with pipes.** High confidence, rewrite (proposed only).
- **Where:** `roles/security.md:36`
- **Text:** `git status | git status --porcelain | git diff | git diff --stat | git log --oneline -20 | git rev-parse HEAD | git worktree list`
- **Pattern:** Group 2, wrong level of freedom: an exact command list written so it can't be typed exactly.
- **Why:** Line 29 says "typed exactly". `roles.toml:304-309` allows each command separately, and the toml notes that the client refuses chains under an allow. Typed as written, the line is a pipeline that prompts every time.
- **Fix:** one command per line.

**3. foureyes is told it reviews only coder.** High confidence, rewrite (proposed only).
- **Where:** `roles/foureyes.md:3-4`
- **Text:** "You review `coder`'s work; you do not implement."
- **Pattern:** Group 2, volatile specifics.
- **Why:** `roles.toml:479` defines `coder2`, and `coder2.md:52` tells it to "challenge both reviewers". A reviewer that takes this line literally could treat a coder2 challenge as outside its job.

**4. Conflicting rules on when foureyes records a verdict.** High confidence, flag (no diff).
- **Where:** `roles/foureyes.md:31-33`, against `foureyes.md:45-61`, `coder2.md:52`, `docs/memory/decisions/2026-11-02-forge-delivery.md:14-15` and the project `CLAUDE.md` rule "The verdict ledger is the audit".
- **Text:** "Reserve the formal `challenge`/`verdict` gate for a genuine blocking risk (money-path, prod migration), not routine per-task review."
- **Pattern:** Group 2, instructions that contradict each other.
- **Why:** Delivery needs a 4-eyes proof that names the exact commit. Coders challenge both reviewers on every task. Foureyes's own later sections say to record the verdict with `--head`. A reviewer reading line 31 might answer with a `report` only, so no proof is recorded and master can't deliver.
- **Why flag only:** the passage is an approval rule, and without git history I can't tell which side is newer.
- **For you to decide:** if every task now goes through challenge/verdict, replace lines 31-33 with "Answer the coder's challenge with `agentbus verdict …` on the head you reviewed, and report the outcome to master."

**5. architect's skill list is missing a skill `roles.toml` gives it.** High confidence, rewrite (proposed only).
- **Where:** `roles/architect.md:13`
- **Text:** "`agent-bus`, `codebase-design`, `domain-modeling`, `to-spec`"
- **Pattern:** Group 2, volatile specifics.
- **Why:** `roles.toml:277` configures `agent-bus-onboard` as well. The line calls these "your configured skills", so the list is wrong.

**6. Next-task rule vs "an unmerged PR never leaves you idle".** Low confidence, flag.
- **Where:** `roles/coder.md:37-38` vs `53-56`; `roles/coder2.md:60-61` vs `76-79`
- **Text:** "Do not start the next task until master dispatches it" vs "take the next independent item master dispatched or the board holds for you (`agentbus request next`)".
- **Why:** If "the board holds for you" always means requests master addressed to the coder, the two agree. If not, they conflict. It's a restriction, so it's flagged rather than rewritten. Writing "…or the board holds for you (master's requests to you)" would settle it.

**7. The two coder templates have drifted apart.** Low confidence, flag.
- **Where:** `coder.md` vs `coder2.md`
- **What differs:**
  - The bash 3.2 empty-array rule is only in `coder.md:29-31`.
  - The exact-count write test (`coder2.md:53-55`) and the fail-closed rules (`coder2.md:45-49`) are only in coder2.
  - The paragraph on what can be recovered from the stream (`coder.md:17-23`) is missing from coder2.
- **Why flag only:** nothing contradicts anything, so this isn't a defect yet. But both coders edit the same code, and a rule that lives in only one file binds only one of them.

**8. Incident note inside a rule.** Low confidence, flag.
- **Where:** `roles/foureyes.md:38`
- **Text:** "(`config.SelfRepairMode` had none while busmon's help said the dispatcher read it)"
- **Why:** This is a history narrative. The symbol still exists, and the note works as a concrete example of the failure, so keeping it is reasonable.

**Not checked:** I couldn't find the skills `implement` (coder, coder2) or `to-spec` (architect) in `skills/` or in this session's skill list. They may be installed elsewhere and passed in by path at launch.

---

### Proposed diff

Finding 1, `roles/coder.md`:
```diff
-2. Publish presence: `agentbus status idle "coder online"`.
+2. Publish presence: `agentbus status coder idle "coder online"`.
```

Finding 1, `roles/coder2.md`:
```diff
-2. Publish presence: `agentbus status idle "coder2 online"`.
+2. Publish presence: `agentbus status coder2 idle "coder2 online"`.
```

Finding 1, `roles/architect.md`:
```diff
-2. Publish presence: `agentbus status working "architect online"`.
+2. Publish presence: `agentbus status architect working "architect online"`.
```

Finding 2, `roles/security.md`:
```diff
 git worktree remove --force .worktrees/security-review
-git status | git status --porcelain | git diff | git diff --stat | git log --oneline -20 | git rev-parse HEAD | git worktree list
+git status
+git status --porcelain
+git diff
+git diff --stat
+git log --oneline -20
+git rev-parse HEAD
+git worktree list
 ```
```

Finding 3, `roles/foureyes.md`:
```diff
-You are **foureyes**, the independent reviewer on the Agent Bus. You
-review `coder`'s work; you do not implement.
+You are **foureyes**, the independent reviewer on the Agent Bus. You
+review the implementers' work (`coder`, and `coder2` when popped); you do not implement.
```

Finding 5, `roles/architect.md`:
```diff
-1. Load your configured skills using native invocation or their supplied SKILL.md paths: `agent-bus`, `codebase-design`, `domain-modeling`, `to-spec`.
+1. Load your configured skills using native invocation or their supplied SKILL.md paths: `agent-bus`, `agent-bus-onboard`, `codebase-design`, `domain-modeling`, `to-spec`.
```

If you take hunk 1, the same fix is also needed in the out-of-scope `sentinel.md`, `deploy.md` and `master.md`. No test in the repository checks these lines, so nothing else has to change with them.