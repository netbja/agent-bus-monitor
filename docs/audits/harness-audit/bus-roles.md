## Prompt audit: `agent-bus-security` and `agent-bus-onboard` skills

I found one problem worth editing: the onboard skill says `init keep` and `init mac` don't exist yet, but the CLI has had both for a while. The security skill is clean. I edited nothing.

**What I audited and against which model**
- **Project root:** `/data/projects/agent-bus-monitor-wt/harness-audit`.
- **Files:** `skills/agent-bus-security/SKILL.md` and `skills/agent-bus-onboard/SKILL.md`. I skipped the user-level `~/.claude` files, `CLAUDE.md` and `AGENTS.md`, as you asked. Neither path goes through a symbolic link. I read `cmd/`, `onboard/` and `config/` only to check facts the skills state.
- **Target model:** Claude Opus 5.5, the model running this audit. Neither skill pins a model. Both are written for any client ("independently of client, provider or model"), and roles such as `reviewer-codex` run on other providers, so a reader may not be Claude. The one finding below is a wrong fact, so it holds whatever the model.
- **No git history:** `.git` here is a file, because this is a `git worktree` checkout. Running the audit from the main checkout would give history. Without it I could not tell which lines are older.
- .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

**Counts:** dated prompt text, 1 (low, flag only). Skill and config files, 2 (one high, one low). Tool descriptions: none in scope. Request config: none in scope.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

### Findings

**1. The "later build step" warning in the onboard skill is out of date**
- **Location:** `skills/agent-bus-onboard/SKILL.md:27-30`
- **Text:** "Two commands this skill names come with a later build step: `agentbus init keep` and `agentbus init mac` (step d3). If your agentbus answers one of them with a usage error, stop at that step and tell master. Never write a topic, a MAC or a grade by hand instead."
- **Why it's wrong now:** both commands are built.
  - `cmd/agentbus/initcmd.go:36-39` handles `keep` and `mac`.
  - `initUsage` at line 24 lists both.
  - The design spec (lines 310 and 322) describes them as part of the flow.
  - The text describes an older state of the build, and "(step d3)" is build history. An architect reading it may expect a usage error, or treat a real error as this expected one.
- **Confidence:** high, because the code contradicts it.
- **Action:** rewrite. Keep the ban on writing a topic, a MAC or a grade by hand. Drop the "later build step" sentences. The "When a command refuses" section already covers any refusal.
- **One case where the old text still helps:** an architect whose installed `agentbus` predates d3. If skills and binary always ship from the same release, that can't happen.
- **Status:** proposed only. The new wording rests on the repository's current state, so you should confirm it.

**2. A forceful heading: "Rules that never bend"**
- **Location:** `skills/agent-bus-onboard/SKILL.md:39`
- **Why flag it:** current models over-apply strong emphasis. The bullets under the heading already give their reasons and point to spec sections.
- **Why I left it out of the diff:** those bullets are gates the person set (don't run project code before `run-test`, never push or merge, one open ask at a time), so they stay. Only the heading's tone is in question.
- **Confidence:** low. **Action:** flag only. If you change it, a plain `## Rules` is enough.

**3. A pointer to old history: "(the person's Q1)"**
- **Location:** `skills/agent-bus-onboard/SKILL.md:411`
- **Why flag it:** it points to the question that led to the decision. The rule ("you draft every next plan") stands without it.
- **Confidence:** low. **Action:** flag only.

**Checked and fine**
- **Security skill:** it is itself a security control and states what it guards (trust boundaries, secrets, the audited checkout), so the audit keeps it whole. Its prohibitions all give a reason or reflect the roles' division of work.
- **Onboard skill, kept on purpose:**
  - "Do not arm a loop": the dispatcher wakes the agent.
  - "Never use your client's own question tool": every client must be able to answer the ask, and the record must survive.
  - "A yes from master … is never an adoption."
  - The repeated "only typed answers decide" lines say the same thing, so the repetition causes no conflict.
- **Commands and paths:** every other one resolves.
  - Commands: `init status`, `init grade --at`, `plan draft --drop` / `--from`, `plan next draft`, `delivery-base`, `config get onboarding.scope_min_tasks`, `ask --task --file`, `thread`, `asks --json` and `idea add`.
  - Function: `onboard.GradeQID` (`onboard/grade.go:71`).
  - Paths: the spec at `docs/superpowers/specs/2026-11-27-project-onboarding-design.md` and `../../docs/memory/INDEX.md`.
- **"Any branch works" (`:429`):** it reads like it contradicts "on `plan/vX.Y+1`" at `:415`. It is an exception the code confirms (`cmd/agentbus/plandraft.go:67,102`), so it is not a conflict.

### Proposed diff (finding 1 only)

```diff
--- a/skills/agent-bus-onboard/SKILL.md
+++ b/skills/agent-bus-onboard/SKILL.md
@@ -24,10 +24,8 @@
 The spec is `docs/superpowers/specs/2026-11-27-project-onboarding-design.md` in agent-bus-monitor.
 This skill is its working form, and the spec wins where they differ.
 
-Two commands this skill names come with a later build step: `agentbus init keep` and
-`agentbus init mac` (step d3). If your agentbus answers one of them with a usage error, stop at
-that step and tell master. Never write a topic, a MAC or a grade
-by hand instead.
+Topics, MACs and grades come only from `agentbus init keep`, `init mac` and `init grade`; never
+write one by hand. If one of them refuses, see "When a command refuses" below.
 
 Read [the shared memory index](../../docs/memory/INDEX.md) first, and the notes the onboarding
 touches. In an onboarded project with its own memory index, read that too: it is the project's
```

To check this change, look at the repository rather than running anything:
- The installed `agentbus` should print both verbs in `init`'s usage.
- Grep `docs/` and the other skills for "step d3" or "later build step", in case another file repeats the old caveat.