# Prompt audit: Claude Code configuration loaded in `agent-bus-monitor-wt/harness-audit`

## Assumptions and coverage

- **Project root:** `/data/projects/agent-bus-monitor-wt/harness-audit`, a git worktree of `/data/projects/agent-bus-monitor`.
- **Target model:** Claude Opus 5.5 (`claude-opus-5-5`), the model running this session. `~/.claude/agents/action.md` pins `model: haiku`, so it was audited against Claude Haiku 5.5. It has no findings.
- **Scope:**
  - Project files: `CLAUDE.md`, its import `docs/memory/INDEX.md`, and `AGENTS.md`.
  - Absent, so nothing to audit: `CLAUDE.local.md`, a project `.claude/` directory, nested instruction files, instruction files in any ancestor directory, and a managed-policy `CLAUDE.md` (`/etc/claude-code/` does not exist).
  - User-level files (any edit to these affects **all projects**): `~/.claude/CLAUDE.md` and its import `RTK.md`, `rules/context7.md`, 22 commands, 43 subagents and about 75 skills. There is no `output-styles/` folder.
  - Seven skills in `~/.claude/skills/` (`agent-bus*` and `concierge`) are links into `/data/projects/agent-bus-monitor/skills/`. They are byte-identical to this worktree's `skills/`, so edits are proposed against `skills/…` here.
  - The other linked skills (mattpocock's, `herdr`, `find-skills`) were only scanned for signals.
- **Partly audited:**
  - The GSD agents and skills (`gsd-*`, installed by get-shit-done, which keeps pristine copies and a manifest) were scanned for signals only. Edits there would be overwritten on `gsd-update`, so they are flagged, not edited.
  - Installed plugins are report-only. I could not tell which are enabled without reading settings. This session lists claude-md-management, andrej-karpathy-skills and frontend-design. A signal scan of the plugin cache found nothing that needs an edit.
- **No git history:** this checkout's `.git` is a file (a worktree), so provenance was not run. Auditing the main checkout gets history. Without it, conflicts below are flagged rather than ordered by age.
- **Not read:** .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.
- **Searches:** I used `grep` (ugrep on this host). Some builds of the shell's `grep` skip files listed in `.gitignore`.

## Summary

The three most important findings:
1. **The global `~/.claude/CLAUDE.md` says "This project has a CodeGraph MCP server"** in every project. This project has no `.codegraph/`, and no `codegraph_*` tools exist in this session. The same block tells the model to look up code with codegraph first and not to check with grep. That contradicts the project's `AGENTS.md` and your own `codebase-memory` skill and subagents, which say to use codebase-memory-mcp first.
2. **The project `CLAUDE.md` still lists `agentbus plugin`.** That command was deleted in the herdr exit.
3. **`~/.claude/commands/claude-memory.md` teaches writing every CLAUDE.md rule in CRITICAL/ALWAYS/NEVER caps.** That spreads the over-emphasis pattern into every file it generates. Separately, ten commands repeat "ULTRA THINK" as prose. On Opus 5.5 thinking is always on, and how deep it goes is set by `effort`, not by prose.

Otherwise the project's own files (`CLAUDE.md`, `AGENTS.md`, the `agent-bus*` skills) are in good shape: no shouting, rules come with their reasons, and every path and test name I checked exists.

**Counts:** Group 1: 4 findings (1a ×1, 1b ×1, 1d ×2). Group 2: 7 (3 stale facts, 1 conflict, 2 history narratives, 1 size). Group 3: not applicable (no tool definitions). Group 4: not applicable (no request code), plus one low roster flag.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

## Findings

| # | Location | Evidence | Pattern | Why it's a problem | Conf. | Action |
|---|---|---|---|---|---|---|
| 1 | `~/.claude/CLAUDE.md:6` (all projects) | "This project has a CodeGraph MCP server (`codegraph_*` tools) configured." | G2 Volatile specifics | This file loads in every project. Here there is no `.codegraph/` and no `codegraph_*` tool, so the model is told to prefer tools that don't exist. The block sits between `CODEGRAPH_START/END` markers, so a codegraph reinstall may overwrite the edit. | High | rewrite |
| 2 | `CLAUDE.md:75` | "`busmon --list`, `--new`, `agentbus plugin`, `mem`, …" | G2 Volatile specifics | `docs/memory/decisions/2026-11-15-herdr-exit.md:16` deletes `agentbus plugin`, and `cmd/agentbus/main.go` no longer dispatches it. The other names check out (`mem` :121, `backup` :171, `suspend` :198, `start` :210; the busmon flags are in `cmd/busmon/flags.go`). | High | rewrite (proposed only) |
| 3 | `~/.claude/RTK.md:29` (all projects) | "Refer to CLAUDE.md for full command reference." | G2 Volatile specifics | The only `CLAUDE.md` that imports this file, `~/.claude/CLAUDE.md`, contains no RTK command reference, so the pointer leads nowhere. | High | remove |
| 4 | `~/.claude/CLAUDE.md:8-31` vs `AGENTS.md:97-103` and `~/.claude/skills/codebase-memory/SKILL.md` | "Don't grep first… Do NOT re-verify them with grep" vs "Prefer codebase-memory-mcp over grep/glob… Fall back to rg" | G2 Contradicting instructions | Two code-graph tools each claim to be the first choice. Fixing it would mean editing a user-level file because of a project file, and you need to decide which server is current. | High | **flag** |
| 5 | `~/.claude/commands/claude-memory.md:117-144, 173, 182` (all projects) | "**ALL CAPS keywords**: CRITICAL, ALWAYS, NEVER, MUST, REQUIRED"; "Critical items use proper emphasis" | 1a Boosters | Current models over-apply caps emphasis. This command writes that register into every CLAUDE.md it produces, so the over-triggering repeats in every generated file. | Medium | rewrite |
| 6 | `~/.claude/commands/{oneshot:8, epct:7, debug:9,24,82, explore:8, run-tasks:9, claude-memory:9,24,38,176}`, `commands/epct/{code:2,8,33,157, explore:8,19,86, plan:8,23, tasks:8,22}` (all projects) | "**You need to always ULTRA THINK.**", "ULTRA THINK BEFORE EACH CHANGE" | 1b Reasoning scaffolds (prose steering thinking depth) | On Opus 5.5 thinking is always on and `effort` sets its depth. "ULTRA THINK" as two words is prose, not the one-word `ultrathink` keyword, and "at every step" pushes toward over-thinking. Effort is set in Claude Code's own settings, not in these files. | Medium | remove |
| 7 | `skills/agent-bus-master/SKILL.md:341-342` | "on 2026-11-14 the checks ended at 00:33 and the project stood still until 09:09." | G2 History narratives | The rule is that a `.done` file wakes nobody. The incident timestamps are history; the consequence they show is the reason worth keeping. | Medium | rewrite |
| 8 | `CLAUDE.md:111` | "Moved unchanged from this file on 2026-11-06:" | 1d Migration-relative phrasing | Describes a diff against an earlier version of the file that the model never saw. | Medium | rewrite |
| 9 | `CLAUDE.md:83` | "its self-repair (built in step 7b)" | G2 History narratives | Build history inside a rule. It is minor and harmless. | Low | flag |
| 10 | `~/.claude/rules/context7.md:2` | `alwaysApply: true` | G2 Volatile specifics | This looks like a Cursor field. I believe Claude Code loads a rule with no `paths:` field unconditionally, so the key probably does nothing. Not checked against Claude Code's docs. | Low | flag |
| 11 | `~/.claude/rules/context7.md:5,12` | "anything involving specific packages… include code examples and cite the version" | 1c Over-specification | Requiring code examples in every library answer is broader than the Context7 server's own instructions, which skip edits that use only APIs already in the code. | Low | flag |
| 12 | `~/.claude/commands/oneshot.md:12, 32-39` | "(5-10 minutes max)"; "Validate with ESLint and TypeScript… npm run lint" | 1d Limits that may not be real; G2 Volatile specifics | No harness enforces the time limit, so the model may cut exploration short. The npm and ESLint steps don't fit Go projects like this one. Keep the limit if you meant it as a pace. | Low | flag |
| 13 | `~/.claude/agents/gsd-*.md` (for example `gsd-planner.md:52,76,235,398`: 20 caps markers) | "## CRITICAL: User Decision Fidelity", "ALWAYS split if:" | 1a Boosters | Heavy emphasis throughout. These files are vendor-managed (`gsd-pristine/`, manifest), so a local edit would be lost on update. Raise it upstream or in `gsd-local-patches`. | Low | flag |
| 14 | `skills/agent-bus-master/SKILL.md` (1094 lines) | — | G2 Verbose SKILL.md | Too long to read in one sitting, and it loads whole whenever it triggers. I found no dated cruft beyond #7. Splitting it into reference files is your call. | Low | flag |
| 15 | Subagent roster: `codebase-memory`, `-auditor`, `-scout`, `explore-codebase`, `gsd-codebase-mapper` | — | G4 Redundant specialist sub-agents | Five code-exploration agents overlap. The three codebase-memory agents differ in depth and toolset, which can be a legitimate split. | Low | flag |
| 16 | `~/.claude/commands/melvynx-plugin.md:1` | `Dit "Bonjour youtube"` | none (housekeeping) | A test command that shows up in every session's command list. | Low | flag |

On #5 and #6: if reasoning looks shallow after removing these, raise `effort` in Claude Code's settings rather than adding prose back.

## Proposed diff

Hunks for #2 and #7 change files in this repository. Per the delivery rules they go through a PR to `dev`. All hunks are proposed; nothing has been applied.

**#1: `~/.claude/CLAUDE.md` (affects all projects)**
```diff
@@ -6 +6 @@
-This project has a CodeGraph MCP server (`codegraph_*` tools) configured. CodeGraph is a tree-sitter-parsed knowledge graph of every symbol, edge, and file. Reads are sub-millisecond and return structural information grep cannot.
+This section applies only in sessions where the CodeGraph MCP server's `codegraph_*` tools are available; without them, ignore it. CodeGraph is a tree-sitter-parsed knowledge graph of every symbol, edge, and file. Reads are sub-millisecond and return structural information grep cannot.
```

**#2: `CLAUDE.md`** (proposed only; confirm against the herdr-exit decision)
```diff
@@ -74,3 +74,3 @@
   `^[a-z][a-z0-9_-]{0,31}$` (`ValidName`). Commands that answer "which project?" (`busmon --list`,
-  `--new`, `agentbus plugin`, `mem`, `start`, `backup`, `suspend`…) sit above the project-required
+  `--new`, `agentbus mem`, `start`, `backup`, `suspend`…) sit above the project-required
   exit in `main()`: keep them there.
```

**#3: `~/.claude/RTK.md` (affects all projects)**
```diff
@@ -26,4 +26,2 @@
 All other commands are automatically rewritten by the Claude Code hook.
 Example: `git status` → `rtk git status` (transparent, 0 tokens overhead)
-
-Refer to CLAUDE.md for full command reference.
```

**#5: `~/.claude/commands/claude-memory.md` (affects all projects)**
```diff
@@ -117,28 +117,12 @@
-## Emphasis and Priority Patterns (Critical for CLAUDE.md Effectiveness)
-
-### High-Impact Emphasis Techniques
-- **CRITICAL**: Use for non-negotiable requirements that break functionality if ignored
-- **ALWAYS**: For mandatory actions that must happen every time
-- **NEVER**: For actions that will cause problems or break patterns
-- **BEFORE [action]**: For required prerequisites
-- **AFTER [action]**: For required follow-up steps
-
-### Formatting for Maximum Impact
-- **Bold text**: For commands, file paths, and key concepts
-- `Code blocks`: For exact commands and file paths
-- **ALL CAPS keywords**: CRITICAL, ALWAYS, NEVER, MUST, REQUIRED
-- Bullet points with emphasis: **ALWAYS run `pnpm ts` after TypeScript changes**
-
-### Priority Structure (Most to Least Important)
-1. **Commands that break builds/deployments** - Mark as CRITICAL
-2. **Required workflow steps** - Mark as ALWAYS/MUST
-3. **File patterns and conventions** - Use bold and examples
-4. **Helpful guidelines** - Standard bullet points
-
-### Examples of Effective Emphasis
-```markdown
-- **CRITICAL**: Always use @src/lib/safe-route.ts for API routes
-- **NEVER** import from internal package folders directly
-- **BEFORE committing**: Run `pnpm lint` and `pnpm ts` in apps/web
-- **REQUIRED**: Use shadcn/ui components only (no custom CSS frameworks)
-```
+## How to state rules
+
+Current Claude models follow CLAUDE.md closely, so state each rule plainly at normal volume and give the reason beside it; caps emphasis makes rules over-apply. Put the rules whose violation breaks builds or deployments first. Use code formatting for exact commands and paths. Reserve emphasis for a single rule that has been shown to be ignored.
+
+```markdown
+- API routes go through @src/lib/safe-route.ts, which applies auth and validation.
+- Import packages through their public entry points; internal folders change without notice.
+- Before committing, run `pnpm lint` and `pnpm ts` in apps/web; CI rejects either failure.
+```
@@ -173 +157 @@
-- **EMPHASIZE CRITICAL ITEMS**: Use CRITICAL, ALWAYS, NEVER for important rules
+- **STATE THE REASON**: Give each important rule its reason instead of caps emphasis
@@ -182 +166 @@
-- ☐ **Critical items use proper emphasis** (CRITICAL, ALWAYS, NEVER)
+- ☐ **Important rules carry their reason**
```

**#6: ULTRA THINK prose (affects all projects).** The same deletion applies in each file. Representative hunks:
```diff
--- ~/.claude/commands/oneshot.md        (same line in epct.md:7, debug.md:9, explore.md:8, run-tasks.md:9)
@@ -6,4 +6,2 @@
 You are a rapid implementation specialist. Implement features at maximum speed using the OneShot methodology.
-
-**You need to always ULTRA THINK.**
--- ~/.claude/commands/epct/code.md
@@ -2 +2 @@
-description: Execution phase - implement the plan step by step with ultra thinking
+description: Execution phase - implement the plan
@@ -8 +7,0 @@
-**You need to ULTRA THINK at every step.**
@@ -33 +32 @@
-4. **ULTRA THINK BEFORE EACH CHANGE**: Plan every modification
+4. **CHECK EACH CHANGE AGAINST THE PLAN**
@@ -157 +156,0 @@
-- **ULTRA THINK**: Before every file change
```
The remaining list items follow the same pattern: delete the "ULTRA THINK" label and keep any substantive task text.
- `debug.md:24` → "Connect error symptoms to potential root causes"
- `debug.md:82` → delete the line
- `epct/explore.md:8` → delete the line
- `epct/explore.md:19` → "Plan exploration strategy"
- `epct/explore.md:86` → "Never launch agents without clear search strategy"
- `epct/plan.md:8` → delete the line
- `epct/plan.md:23` → "Design comprehensive strategy"
- `epct/tasks.md:8` → delete the line
- `epct/tasks.md:22` → "Plan task division strategy"
- `claude-memory.md:9,24,38,176` → drop the "ULTRA THINK" prefix and keep each question

**#7: `skills/agent-bus-master/SKILL.md`**
```diff
@@ -341,3 +341,3 @@
-A shell job that only writes a `.done` file wakes nobody: on 2026-11-14 the checks ended at 00:33
-and the project stood still until 09:09. The check-back never expires by itself: clear it once you
+A shell job that only writes a `.done` file wakes nobody, and the project stands still until
+someone happens to look. The check-back never expires by itself: clear it once you
 have looked. Unlike `background`, it is not a display but a promise others can read
```

**#8: `CLAUDE.md`**
```diff
@@ -111 +111 @@
-Moved unchanged from this file on 2026-11-06:
+The detail behind these rules:
```

Before you merge #2, search for `agentbus plugin` in the tests. `TestSkillGoTestLinesAreCapped` doesn't cover this line, and I found no other test that matches the text of `CLAUDE.md`.