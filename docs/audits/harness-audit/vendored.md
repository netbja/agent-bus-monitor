# Prompt audit: nine vendored mattpocock/skills engineering skills

**Scope.** I read nine `SKILL.md` files under `~/.local/share/agentbus/skills/mattpocock/skills/engineering/`: tdd, implement, code-review, diagnosing-bugs, codebase-design, domain-modeling, to-spec, wayfinder and to-tickets. None of the paths has a symbolic link in it. The project root is the clone `…/agentbus/skills/mattpocock`, which has its own `.git`. No other file in that clone was read. That includes the reference files the skills link to (`tests.md`, `DEEPENING.md` and others; I only checked that they exist) and the `agents/openai.yaml` beside each skill. Those yaml files mark the skills as also packaged for Codex, so I recorded them and did not read them. As you asked, I skipped `~/.claude`, `CLAUDE.md` and `AGENTS.md`. To check what the skills assume, I read `roles.toml`, `rolecfg/launch.go` and the role prompts in this worktree.

**Git history: none.** The git safety checks were declined, so I have no blame for any line. Where two lines conflict, I can't tell which is newer.

**Target model.** No skill pins a model, so they run on whatever model the role's profile uses (`roles.toml`). The main target is **Claude Opus 5.5**: coder, foureyes and architect run on the `opus` profile. Master (wayfinder, to-tickets) and deploy (diagnosing-bugs) run on **Claude Sonnet 5.5**. Architect can also run on Fable 5.2 (`alt_profiles`).

**No edits proposed.** You asked for none on vendored files, so every finding below is `flag`. Where a pattern row would have given another action, I name it. Most fixes belong on the agentbus side anyway: `roles.toml`, the role prompts, or a repo doc.

.env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

## Summary

The biggest problems come from how agentbus wires these skills in, not from dated wording:

1. **wayfinder calls skills that master can't load**, and four skills send the user to a doc this repo doesn't have.
2. **to-spec contradicts itself**, and the tdd seam gate stalls a coder that nobody is watching.
3. **tdd gives refactoring to a review step that never refactors.** The coder doesn't have that skill either; foureyes does.

Dated prompt text is a small share: one set of boosters, two numeric word caps, one all-caps "LONG / extremely extensive" demand, and one hard-coded 100K-token figure.

**Counts:**
- Group 1 (dated text): 5
- Group 2 (brittle config): 9
- Group 3 (tool descriptions): not applicable
- Group 4 (request code): not applicable

## Findings: high confidence

**1. to-spec contradicts itself**
- **Location:** `to-spec/SKILL.md:7` and `:17`
- **Evidence:** "Do NOT interview the user; just synthesize what you already know." and then "Check with the user that these seams match their expectations."
- **Pattern:** Group 2, two lines of one file ruling differently on the same point.
- **Why:** Read together, the model has to pick one. Current models tend to settle on the more cautious rule, so the architect stops to ask even though the skill says not to.
- **Action:** `flag`. It's a conflict involving an approval gate, and there is no history to say which line is newer. You decide: either seams count as part of the synthesis, or they need a person's check (in agentbus, a busmon ask).

**2. Four skills depend on a tracker doc this repo doesn't have**
- **Location:** `code-review/SKILL.md:13` and `:29`, `to-spec:9`, `to-tickets:11`, `wayfinder:25`
- **Evidence:** "If `docs/agents/issue-tracker.md` is missing, tell the user to run `/setup-matt-pocock-skills`."
- **Pattern:** Group 2, Volatile specifics.
- **Why:** `docs/agents/issue-tracker.md` doesn't exist here. `setup-matt-pocock-skills` isn't in any role's `skills` list (`roles.toml:215-482`). So foureyes, architect and master all reach a step that sends a person who isn't watching to run a command no role has installed. code-review's spec lookup (step 2.1) also goes through that doc.
- **Action:** `flag`. The fix is on agentbus's side: either add `docs/agents/issue-tracker.md` describing the bus board as the tracker, or say so in the role prompts.

**3. wayfinder calls skills that master can't load**
- **Location:** `wayfinder/SKILL.md:77-79`, `:111`, `:115`, `:124`
- **Evidence:** "Always call the Skill tool twice, for "grilling" and "domain-modeling"", plus calls to "research" and "prototype".
- **Pattern:** Group 2, Volatile specifics.
- **Why:** master's skills are `agent-bus-master`, `wayfinder` and `to-tickets` (`roles.toml:215`). `research`, `prototype` and `domain-modeling` exist in `engineering/` but aren't installed for master. `grilling` lives in `productivity/`, which `skillRoots` never searches (`rolecfg/launch.go:148-157`), so no role can install it. The `grill-with-docs` skill has the same problem.
- **Action:** `flag`. Fix in `roles.toml` (add the engineering skills to master) and in `skillRoots` if `grilling` is wanted.

**4. Refactoring has no owner**
- **Location:** `tdd/SKILL.md:38` against `code-review/SKILL.md:76` and `implement/SKILL.md:13`
- **Evidence:** "Refactoring is not part of the loop. It belongs to the review stage (see the `code-review` skill)". code-review only reports: "Present the two reports … verbatim or lightly cleaned."
- **Pattern:** Group 2, contradiction across files.
- **Why:** tdd hands refactoring to a step that doesn't refactor. In agentbus, `code-review` belongs to foureyes (`roles.toml:248`), not to the coder (`:232`). implement's "use /code-review" won't resolve for the coder. In practice refactoring gets dropped, or ends up in foureyes's verdicts.
- **Action:** `flag`. Say in `roles/coder.md` who refactors (for example, the coder, after foureyes's smell findings).

## Findings: medium confidence

**5. The seam approval gate has nobody to answer it**
- **Location:** `tdd/SKILL.md:22-24`, `implement:9`, `to-spec:17`
- **Evidence:** "Before writing any test, write down the seams under test and confirm them with the user. No test is written at an unconfirmed seam."
- **Pattern:** Group 2, approval gate; Blanket approval requirements.
- **Why:** The coder is woken by the dispatcher and no person is in its pane. The gate either stalls the coder or gets worked around. The author put it there on purpose, with a reason, so it stays a `flag`.
- **Suggested narrower form:** "seams agreed in the spec's Testing Decisions, or in master's hand-off, count as confirmed".

**6. Boosters in diagnosing-bugs**
- **Location:** `diagnosing-bugs/SKILL.md:22`
- **Evidence:** "Be aggressive. Be creative. Refuse to give up."
- **Pattern:** 1a, Boosters.
- **Why:** On Opus 5.5 and Sonnet 5.5, generic boosters are deleted; the lines that name concrete actions are what to keep. The list of ways to build a loop (`:24-35`) and the "stop and say so, list what you tried" rule (`:53-55`) do that, and both stay under keep-list item 11.
- **Action:** would be `remove` of that sentence only. "Spend disproportionate effort here" can stay, because it says where to spend effort. If diagnosis looks shallow afterwards, raise the role's effort setting rather than prompting harder.

**7. Word caps on the review sub-agents**
- **Location:** `code-review/SKILL.md:64` and `:70`
- **Evidence:** "Under 400 words."
- **Pattern:** 1b/1f, numeric output caps.
- **Why:** A cap can starve the report on a large diff, and a stated reason doesn't make a number the right tool.
- **Action:** would be `rewrite` to "Findings only, each with its citation or quoted hunk; no preamble."

**8. All-caps demand for an extensive story list**
- **Location:** `to-spec/SKILL.md:33` and `:41`
- **Evidence:** "A LONG, numbered list…" and "extremely extensive and cover all aspects of the feature."
- **Pattern:** 1a, pressure language.
- **Why:** Current models follow this literally and pad the list with near-duplicate stories.
- **Action:** would be `rewrite` to "A numbered list of user stories, one per distinct actor and goal the feature serves."

**9. A ticket size tied to a 100K-token session**
- **Location:** `wayfinder/SKILL.md:57`
- **Evidence:** "sized to one 100K token agent session"
- **Pattern:** 1d, Limits that may not be real.
- **Why:** The roles run on models with 1M-token context windows. A 100K figure makes the model plan tickets that are too small.
- **Action:** `flag` (this row always flags). Keep the line only if 100K is deliberately your ticket size; otherwise say "one agent session".

**10. Generic testability advice with TypeScript examples**
- **Location:** `codebase-design/SKILL.md:67-95`
- **Evidence:** the "Designing for testability" section: accept dependencies, return results, keep the surface small.
- **Pattern:** Group 2, a verbose `SKILL.md` that explains what the model already knows. 1c, examples it may copy too closely.
- **Why:** This is general programming knowledge, illustrated only in TypeScript, in a Go project. The glossary and the principles (`:10-65`, `:97-110`) are project vocabulary and context, so they stay.
- **Action:** would be `remove` of that section.

**11. A second decision store**
- **Location:** `domain-modeling/SKILL.md:40` and `:66-74`
- **Evidence:** "If no `docs/adr/` exists, create it when the first ADR is needed."
- **Pattern:** Group 2, conflict with the project.
- **Why:** This project records decisions as `docs/memory/decisions/` notes, under `docs/memory/PROTOCOL.md`. Following the skill as written, the architect would start a parallel `docs/adr/`.
- **Action:** `flag`. Map "ADR" to a memory decision note in `roles/architect.md`.

## Findings: low confidence

**12.** `implement/SKILL.md:15`, "Commit your work to the current branch." In agentbus a task gets its own worktree branched from `origin/dev`, so "current branch" is ambiguous rather than wrong. `flag`.

**13.** `diagnosing-bugs/SKILL.md:8` and `:86`, "Skip phases only when explicitly justified" and "Do not proceed until…". These match the fixed-steps pattern (1c), but in diagnosis the order matters and each phase gives its reason. Likely keep. `flag`.

**14.** `to-tickets/SKILL.md:31`, the capitals in "COMPLETE" and "NOT a horizontal slice". The emphasis is mild and marks a contrast. `flag`.

**What was clean:** the approval gates on named actions in to-tickets (`:56`, `:67`), the instrumentation-permission ask in diagnosing-bugs (`:55`), and wayfinder's one-ticket-per-session rule. These are deliberate controls with reasons, and they stay.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

## Proposed diff

None, as you asked for the vendored files. Findings 2, 3, 4, 5 and 11 are best fixed on agentbus's side: in `roles.toml`, `rolecfg/launch.go`, a new `docs/agents/issue-tracker.md`, or the coder, architect and master role prompts.