# Prompt audit: `skills/agent-bus/SKILL.md` and `skills/agent-bus/references/`

The skill holds up well against the current model. I found no dated scaffolds: no step-by-step thinking instructions, no generic "be thorough" lines, and no tool lists that shadow real tools. Every command, flag and default I checked against the code still exists and matches. The real problems are text that was damaged or left behind when content moved from `SKILL.md` into the reference files, plus one line in `SKILL.md` that the code now contradicts. I edited nothing; the findings and proposed diffs are below.

**Assumptions**
- **Project root:** `/data/projects/agent-bus-monitor-wt/harness-audit`.
- **Scope:** `skills/agent-bus/SKILL.md` and the 8 files in `skills/agent-bus/references/`. As you asked, I skipped `~/.claude`, `CLAUDE.md` and `AGENTS.md`. Files outside this scope were not audited; I only read `config/keys.go` and `cmd/agentbus/turnhook.go`, and searched `cmd/` and `bus/`, to check facts the skill states.
- **Target model:** Claude Opus 5.5, the model running this audit, because the skill names no model. The skill is meant to work with any client (it mentions Codex and other providers), so other models also read it. None of the findings depend on which model reads it.
- **No git history.** The permission system refused my first Bash command, which included `git log`, so I ran no git commands. I couldn't tell which of two conflicting lines is older; I resolved the one conflict against the code instead.
- **Searches were narrow:** a few `grep` runs over the `.go` files in `cmd/` and `bus/`, and an existence check on `docs/AGENT-BUS-GUIDE.md` and `docs/memory/{INDEX,PROTOCOL}.md`, which all exist.
- .env files, credential files, private keys, and a coding agent's settings and MCP files are outside this audit, so a prompt or model ID kept in one may not have been checked.

**Biggest findings**
1. **Two reference files contain broken sentences**, probably left over from the move out of `SKILL.md`:
   - `asks.md` starts mid-sentence.
   - `dispatcher-wake.md` ends a paragraph with a lead-in to a list that isn't there.
2. **One line in `SKILL.md` contradicts the code and another part of the same file.** It says an agent stays `idle` on screen for the whole task unless it declares `working`. On a client with turn hooks, the hook already sets `working`.
3. **Dated and historical text:**
   - "since v0.14.2" in two places.
   - A count of unread commands as of "today", with no date.
   - Incident IDs used as reasons.
   - The header "Moved unchanged from SKILL.md" on all 8 reference files.

**Count by group**
- Group 1 (dated prompt text): 3, of which 1 is flag-only.
- Group 2 (brittle skill files): 6.
- Group 3 (tool descriptions): not applicable.
- Group 4 (request settings): not applicable, since there's no code that builds requests.

This audit did not run your code or prompts, so it has not measured what any change does on your project. Test each change before you rely on it.

## Findings

| # | Location | Evidence | Pattern | Why it's a problem | Confidence | Action |
|---|---|---|---|---|---|---|
| 1 | `references/asks.md:5` | "question tool of its own. The format is the one the Superpowers plugin uses for its questions:" | Group 2, information that no longer resolves | The sentence starts mid-clause, so its subject was lost. An agent reads a statement that has no subject. | High | rewrite |
| 2 | `references/dispatcher-wake.md:12-13` | "…Do not hand-edit `AGENTBUS_TERM_ID` to work around it. On a line that starts with `[agentbus#`:" | Group 2, information that no longer resolves | The colon introduces a list that isn't in this file. It is the numbered list in `SKILL.md:96-117`. The next paragraph is about something else. | High | remove |
| 3 | `SKILL.md:113-115` vs `SKILL.md:208-212` | "without it you stay `idle` on screen for the whole task" vs "Where your client has turn hooks… a prompt sets `working`" | Group 2, contradictions | `cmd/agentbus/turnhook.go:13-16` flips the state on each prompt, so line 114 is false on a client with hooks. What only the agent supplies is the description of what it's doing. | High | rewrite |
| 4 | `references/leaving.md:23` | "One live project has 210 such commands sitting unread today." | Group 2, time-sensitive content | "Today" has no date and the count goes stale; it tells the reader nothing to do. | High | remove |
| 5 | `references/*.md:3` (all 8 files) | "Moved unchanged from [SKILL.md](../SKILL.md)…" | Group 1d, wording that refers to an earlier version | It describes the old layout to a reader who never saw it. Findings 1 and 2 show the text did not move cleanly, so "unchanged" can't be relied on. | Medium | remove |
| 6 | `SKILL.md:106-107`, `references/subscribe-json.md:28-29` | "(since v0.14.2 a person's waking entries are the exception…)" / "Since v0.14.2 one kind survives…" | Group 1d, wording that refers to an earlier version; Group 2, pinned versions | The release number implies older behaviour that no current agent runs. The current rule is what matters. | Medium | rewrite |
| 7 | `references/asks.md:31`, `references/gating.md:22-23` | "(it did not, once, on #787)"; "(it once recorded a reject over its approve… fix-whereami-keys and work-view-polish-2, 2026-12-01, verdict-inconclusive)" | Group 2, history narratives | The rule next to each one already says why. The incident IDs only cost tokens. | Medium | remove |
| 8 | `SKILL.md:234-240` | "Before you challenge, run or grep the non-test caller… A rule that guards a write… A guard on who the caller is… For each new lookup, parser or resolver…" | Group 1d, rules added one incident at a time | Five separate self-review rules for authors are packed into the middle of the paragraph on verdict and delivery syntax. That makes them easy to miss. Each one names a specific check, so the content stays; only its place changes. | Medium | move |
| 9 | `references/leaving.md:25` | "drain first (above)" | Group 2, information that no longer resolves | Nothing above this in `leaving.md` describes draining; the rule is in `SKILL.md`. | Medium | rewrite |
| 10 | `SKILL.md:55-59`, `SKILL.md:320` | "**blocks for ONE addressed command, prints ONE JSON object, then EXITS.**"; "BEFORE you start working. Not optional." | Group 1a, pressure language | It's emphatic, but a reason sits next to it, and the failure it guards against (losing entries) is real. | Low | flag |
| 11 | `SKILL.md:179`, `SKILL.md:245` | "A team once sat idle half an hour…"; "A runaway suite once took 56 GB…" | Group 2, history narratives | Kept: both work as the reason for their rule, and reasons are context. Rewording them in the present tense is optional. | Low | flag |

The duplicated sections (budget thresholds, shared tree, asks, tracked requests) say the same thing in `SKILL.md` and their reference files, so I left them alone. All of these check out against the code:
- `board.wip_limit` 2, `conflict.max_handoffs` 3, `conflict.escalate_after` 2h, `limits.command_memory` 8G and `limits.command_time` 30m in `config/keys.go`.
- The commands `park`, `bind`, `retro evidence` and `retro rejected`, `request parallel`, `--abandon`, `--brief`, `roles doctor` and `inconclusive`.
- busmon's wording "no acceptance recorded".

## Proposed diff (one hunk per finding)

```diff
--- a/skills/agent-bus/references/asks.md
+++ b/skills/agent-bus/references/asks.md
@@ -3,6 +3,6 @@
-Moved unchanged from [SKILL.md](../SKILL.md), which keeps the rule that every question goes through an ask.
-
-question tool of its own. The format is the one the Superpowers plugin uses for its questions:
+[SKILL.md](../SKILL.md) keeps the rule that every question goes through an ask. The ask's format:
```

```diff
--- a/skills/agent-bus/references/dispatcher-wake.md
+++ b/skills/agent-bus/references/dispatcher-wake.md
@@ -1,13 +1,11 @@
 # The dispatcher wake line: who it reaches, and what to do when it does not
 
-Moved unchanged from [SKILL.md](../SKILL.md), which keeps the drain-first rule.
+[SKILL.md](../SKILL.md) keeps the drain-first rule.
 
@@
 later `status` keeps that identity. Do not hand-edit `AGENTBUS_TERM_ID` to work around it. On
-a line that starts with `[agentbus#`:
+later `status` keeps that identity. Do not hand-edit `AGENTBUS_TERM_ID` to work around it.
```
(Net effect: the trailing "On a line that starts with `[agentbus#`:" is removed. The second line of the header hunk belongs to finding 5.)

```diff
--- a/skills/agent-bus/SKILL.md
+++ b/skills/agent-bus/SKILL.md
@@ -113,3 +113,4 @@
 3. **Before you start working, declare it**: `agentbus status <self> working "<what you are doing>"`.
-   busmon shows only what you declare; without it you stay `idle` on screen for the whole
-   task (busmon marks a pane `busy` when it observes one, a safety net, not your status). Then handle the entries as usual (tracked request → `request accept` first, then the work).
+   busmon shows only the description you declare: a turn hook, where your client has one, sets
+   the state alone, and without either you stay `idle` on screen (busmon marks a pane `busy` when
+   it observes one, a safety net, not your status). Then handle the entries as usual (tracked request → `request accept` first, then the work).
```

```diff
--- a/skills/agent-bus/references/leaving.md
+++ b/skills/agent-bus/references/leaving.md
@@ -21,5 +21,3 @@
 `agentbus thread`, `agentbus reports`, busmon — and master can re-send what matters.
 
-One live project has 210 such commands sitting unread today.
-
```

```diff
# Finding 5, the same one-line removal at line 3 of the other six files
# (asks.md and dispatcher-wake.md are covered above):
--- a/skills/agent-bus/references/subscribe-json.md
+++ b/skills/agent-bus/references/subscribe-json.md
@@ -1,4 +1,2 @@
 # The subscribe JSON for a request, and the cursor in full
 
-Moved unchanged from [SKILL.md](../SKILL.md), which keeps the cursor rule itself.
-
# likewise: gating.md, working-rules.md, tracked-requests.md, missions.md, leaving.md
# (where the header names what SKILL.md keeps, reword it as "[SKILL.md](../SKILL.md) keeps …")
```

```diff
--- a/skills/agent-bus/SKILL.md
+++ b/skills/agent-bus/SKILL.md
@@ -105,3 +105,3 @@
    "now" and acknowledges every older entry **unseen** — exactly the ones you were woken for
-   (since v0.14.2 a person's waking entries are the exception: they are still delivered; so are
+   (a person's waking entries are the exception: they are still delivered; so are
    a challenge whose gate is still open on you and a tracked request you have not accepted).
--- a/skills/agent-bus/references/subscribe-json.md
+++ b/skills/agent-bus/references/subscribe-json.md
@@ -28,1 +28,1 @@
-group that already exists, the server cursor has moved past them for good. Since v0.14.2 one
+group that already exists, the server cursor has moved past them for good. One
```

```diff
--- a/skills/agent-bus/references/asks.md
+++ b/skills/agent-bus/references/asks.md
@@ -30,2 +30,2 @@
   person, in For you and triage. A decision buried in a status report is not read as a question, so no
-  ask follows and it never reaches the person (it did not, once, on #787).
+  ask follows and it never reaches the person.
--- a/skills/agent-bus/references/gating.md
+++ b/skills/agent-bus/references/gating.md
@@ -21,4 +21,3 @@
 test broker's socket, bus-refused) records `inconclusive`: it counts for nothing, its approve
-stands, and the gate stays open until master asks it to finish on the same thread (it once
-recorded a reject over its approve, and delivery stopped: fix-whereami-keys and work-view-polish-2,
-2026-12-01, verdict-inconclusive). Only a new head is a reason to challenge again.
+stands, and the gate stays open until master asks it to finish on the same thread; a reject in
+its place would stop delivery. Only a new head is a reason to challenge again.
```

```diff
--- a/skills/agent-bus/SKILL.md
+++ b/skills/agent-bus/SKILL.md
@@ -234,9 +234,15 @@
-the one that counts; a run that could not finish (a sandbox, a socket) records inconclusive, never a
-reject over its approve. Only a new head is a reason to challenge again. Only master and docs deliver; you never push. Before you challenge,
-run or grep the non-test caller of every command, flag or behaviour your notes name. An approval your code honours is bound to
-the exact record it approved (id, head, hash) and checked at use; a key or file any agent writes
-never carries it. A rule that guards a write (unique,
-one open, a state) is checked in the same atomic script, every condition the earlier read checked
-included; test two writers at once. A guard on who the caller is reads the name the write records, or proves it (holder, ancestry), never AGENT_BUS_AGENT alone; where several identity rules match, the least-privilege one wins; test a caller claiming another identity. For each new lookup, parser or resolver, name the existing one you searched for and why it does not fit, or call it. The syntax
-of a verdict, closing a gate, and delivery: [references/gating.md](references/gating.md).
+the one that counts; a run that could not finish (a sandbox, a socket) records inconclusive, never a
+reject over its approve. Only a new head is a reason to challenge again. Only master and docs deliver; you never push.
+The syntax of a verdict, closing a gate, and delivery: [references/gating.md](references/gating.md).
+
+### Before you challenge: what reviewers reject most
+
+Run or grep the non-test caller of every command, flag or behaviour your notes name. An approval
+your code honours is bound to the exact record it approved (id, head, hash) and checked at use; a
+key or file any agent writes never carries it. A rule that guards a write (unique, one open, a
+state) is checked in the same atomic script, every condition the earlier read checked included;
+test two writers at once. A guard on who the caller is reads the name the write records, or proves
+it (holder, ancestry), never AGENT_BUS_AGENT alone; where several identity rules match, the
+least-privilege one wins; test a caller claiming another identity. For each new lookup, parser or
+resolver, name the existing one you searched for and why it does not fit, or call it.
```

```diff
--- a/skills/agent-bus/references/leaving.md
+++ b/skills/agent-bus/references/leaving.md
@@ -25,1 +25,1 @@
-With a dispatcher running, you are woken by its wake line: drain first (above). Without
+With a dispatcher running, you are woken by its wake line: drain first (SKILL.md, "Woken by the dispatcher"). Without
```

Findings 10 and 11 are not in the diff.

**Before you apply anything:**
- **Probably copy-paste damage:** findings 1 and 2. Before rewriting `asks.md:5`, check the pre-move `SKILL.md` in git for the missing start of the sentence. My rewrite drops the reference to the Superpowers plugin; if the lost clause mattered, restore that instead.
- **Test that may break:** the hunk for finding 8 adds a heading to `SKILL.md`. Check whether `TestSkillGoTestLinesAreCapped`, or any other test that reads the skills, depends on the section layout.
- **Retro rule:** the retro rule in `SKILL.md` says a `project` row in agent-bus-monitor must not target `skills/`. That binds retro proposals, not a direct edit like this one, but whoever applies these hunks may want to route them through the normal review.