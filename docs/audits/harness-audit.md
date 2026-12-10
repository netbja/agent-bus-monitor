# Harness audit (2026-12-09)

The person's directive `1796853190966-0` (source: claude.dev/blog/unhobbling-agent-harnesses) asks
to remove structure that over-constrains current models in the role templates, AGENTS.md/CLAUDE.md
and skills, so agents cost less without losing accuracy. This report is step 1: the prompt audit,
what it found, and the plan for the rest. Nothing here is applied; every change below is a proposal.

## Verdict

**There is almost no dated prompting style to remove from this project's own files.** Across the
seven runs, Group 1 (boosters, reasoning scaffolds, "be extra careful", step-by-step thinking) found
**0** findings in the role templates, AGENTS.md, CLAUDE.md and the `agent-bus*` skills. A search for
`IMPORTANT|CRITICAL|MUST` over `roles/*.md`, `skills/agent-bus*/SKILL.md`, `AGENTS.md` and
`CLAUDE.md` returns 0 lines. Rules 2 to 4 of the directive therefore have little to strip here.

**What costs accuracy is drift: about 50 stale facts and contradictions,** several of which make an
agent fail or work against the delivery gate:

- **Six role templates boot with a command that fails.** `agentbus status idle "coder online"`
  parses `idle` as the agent (`cmd/agentbus/commands.go:25`: `status <agent> <state> [message...]`).
  In `roles/coder.md:13`, `coder2.md:14`, `architect.md:14`, `master.md:19`, `sentinel.md:15`,
  `deploy.md:15`. Probe: this architect's own boot on 2026-12-09 printed
  `error: invalid state "architect online"`.
- **Review routing contradicts the delivery gate.** `skills/agent-bus-master/SKILL.md:891-893` and
  `roles/foureyes.md:31-33` say routine review goes over plain `cmd`→report, with
  `challenge`/`verdict` kept for big risks. `cmd/agentbus/deliver.go:388-398` refuses a head without
  two approving verdicts (unless `delivery.single_approval = "small"`, default `off`).
- **The master skill still tells master to wake peers by typing in their panes**
  (`SKILL.md:680-684`, `1074-1076`), which the holder refuses and other sections of the same file
  forbid.
- **Quota thresholds disagree:** the master skill says 85% (`:261`) and 75/90 (`:1068-1071`); the
  code uses 80/90/95 (`config/keys.go`, `dispatch/quota.go:358,368`).
- **The removed For you panel** is still named in `roles/master.md:60` and the master skill (6 places).

The largest token cost in the prompts is length, not tone: `skills/agent-bus-master/SKILL.md` is
1,094 lines and `skills/agent-bus/SKILL.md` 482, both loaded whole when they trigger.

The only boosters and thinking prose found are **outside the project**: in the person's user-level
`~/.claude` files (loaded in every project: "ULTRA THINK" in ten commands, a `claude-memory` command
that teaches CRITICAL/ALWAYS caps) and in vendored skills (`diagnosing-bugs`: "Be aggressive. Be
creative. Refuse to give up."; `to-spec`: "A LONG, numbered list… extremely extensive").

## 1. How the audit ran

`claude update` and `/doctor prompt-audit [<path>]` both exist on the installed Claude Code 2.1.340,
so no client update was needed and no running pane was touched.

The audit's default scope is the configuration Claude Code loads by itself (CLAUDE.md, AGENTS.md,
`.claude/`, `~/.claude/`). Role templates and role skills are not in it: agentbus passes them at
launch. One run per role worktree would have repeated the same project findings seven times and
missed the role files, so the runs were split by file instead:

| Run | Files | Target model | Cost | Turns | Raw report |
|---|---|---|---|---|---|
| project | auto-loaded config: CLAUDE.md (+ INDEX.md), AGENTS.md, `~/.claude/` | Opus 5.5 | $2.71 | 27 | [project.md](harness-audit/project.md) |
| roles-opus | `roles/{coder,coder2,foureyes,security,architect}.md` | Opus 5.5 | $2.15 | 20 | [roles-opus.md](harness-audit/roles-opus.md) |
| roles-sonnet | `roles/{master,docs}.md`, `skills/agent-bus-docs` | Sonnet 5.5 | $1.55 | 62 | [roles-sonnet.md](harness-audit/roles-sonnet.md) |
| agent-bus | `skills/agent-bus/SKILL.md` + `references/` | Opus 5.5 | $1.78 | 18 | [agent-bus.md](harness-audit/agent-bus.md) |
| bus-roles | `skills/agent-bus-security`, `skills/agent-bus-onboard` | Opus 5.5 | $1.55 | 13 | [bus-roles.md](harness-audit/bus-roles.md) |
| master-skill | `skills/agent-bus-master` (+ `roles/master.md`) | Sonnet 5.5 | $1.47 | 52 | [master-skill.md](harness-audit/master-skill.md) |
| vendored | 9 mattpocock skills the roles load (report only) | Opus 5.5 | $1.97 | 22 | [vendored.md](harness-audit/vendored.md) |
| **all** | | | **$13.18** | | |

- **Base:** a detached worktree at `origin/dev` `033fa42e`.
- **Headless:** `claude -p "/doctor prompt-audit <paths> -- <note>"`, with `Edit`, `Write`,
  `NotebookEdit` and `git` disallowed, and the environment reduced to `HOME PATH TERM LANG` so the
  runs never published on the bus.
- **Target model:** the model the role runs on (`roles.toml`): Opus for coder, coder2, foureyes,
  security and architect; Sonnet for master and docs.
- **Limits:**
  - In a worktree `.git` is a file, so no run had blame. Where two lines conflict, the runs resolved
    them against the code, not by age.
  - The audit reads text; it did not run any prompt. Each change still has to be measured
    (section 4).
  - Roles on other clients (reviewer-codex, ui-kimi, ui-grok, agy) are not covered by a Claude audit:
    rule 8 below.

## 2. Findings, by file

Severity: **high** = an agent fails or contradicts an enforced gate; **medium** = a wrong fact or
conflict that misleads; **low** = history, wording, length. Line numbers are at `033fa42e`; each raw
report has the evidence and a proposed diff.

### 2.1 Role templates (`roles/*.md`)

| Sev. | File | Finding | Run |
|---|---|---|---|
| high | coder, coder2, architect, master, sentinel, deploy | boot `agentbus status <state> "<text>"` lacks the agent and fails | roles-opus #1, roles-sonnet #1 |
| high | security.md:36 | the "typed exactly" commands are joined with `\|`: typed as shown, a pipeline that matches no allow rule and prompts | roles-opus #2 |
| high | foureyes.md:31-33 | "reserve `challenge`/`verdict` for a genuine blocking risk" vs deliver's two verdicts on the head (**approval rule: Q2**) | roles-opus #4 |
| high | master.md:41-42 | "gate every task on a `foureyes` review": delivery needs two (**Q2**) | roles-sonnet #8 |
| high | master.md:23,32 | boot arms a plain `subscribe`, which acknowledges waiting entries unseen; `docs.md:11` already drains first | roles-sonnet #7 |
| high | docs.md:16 | "when the PR is open and the review requested": `deliver` opens the PR only after approval | roles-sonnet #3 |
| medium | foureyes.md:3-4 | "you review `coder`'s work": coder2 challenges it too | roles-opus #3 |
| medium | architect.md:13 | skill list lacks `agent-bus-onboard` (`roles.toml:277`) | roles-opus #5 |
| medium | docs.md:16-17, master.md:23-30 | arm `subscribe` to wait vs the bus skill's "while `dispatch up`, do not re-arm to wait" | roles-sonnet #4, #6 |
| medium | master.md:60 | "For you": the panel is gone | roles-sonnet #5 |
| medium | master.md:64-65 | the context hand-off omits `agentbus handoff`, which the dispatcher's alert asks for | roles-sonnet #10 |
| low | coder.md vs coder2.md | drifted: bash 3.2, exact-count write test, fail-closed rules each in one file only | roles-opus #7 |
| low | coder.md:37-38 vs 53-56 (and coder2) | "do not start the next task until master dispatches it" vs "the board holds for you" | roles-opus #6 |
| low | master.md:42 vs 45-46 | "one task in flight" vs parallel units | roles-sonnet #11 |

### 2.2 `agent-bus-master` skill (master, Sonnet)

| Sev. | Lines | Finding |
|---|---|---|
| high | 29, 680-684, 741-745, 773, 1074-1076 | wake peers through their panes; "Resync (pane injection)": the holder refuses a terminal's write (`holder/server.go:296`) |
| high | 891-893, 841 | review over plain `cmd` and dispatch with `cmd` vs deliver's verdicts and `request send` (**Q2**) |
| high | 261-265, 1068-1071 | quota thresholds 85% and 75/90 vs 80/90/95 in code |
| high | 101, 385-391, 596, 901, 975, 1024 | For you panel removed (`cmd/busmon/tea_layout.go:164`) |
| high | 937-938 | "delivering `change/<c>` to `main`" vs base `dev`, `main` only by promotion |
| high | 101-103 vs 975 | "turn it into an ask… as for PRs to merge" vs "never open an ask to list PRs" |
| medium | 37-39, 640, 839-841 | agent names `claude1`, `claude-worker`, `claude-4eyes` that `roles.toml` does not define |
| low | 341-342, 753-755 | incident timestamps; "210 unread right now" |
| low | whole file | 1,094 lines, loaded whole; the length is the main token cost of master's context |

### 2.3 `agent-bus` skill (every bus role)

| Sev. | Where | Finding |
|---|---|---|
| high | references/asks.md:5 | the file starts mid-sentence: text lost in the move out of SKILL.md |
| high | references/dispatcher-wake.md:12-13 | a colon introduces a list that stayed in SKILL.md |
| high | SKILL.md:113-115 | "without `working` you stay idle the whole task": false on a client with turn hooks (`turnhook.go`), and contradicts :208-212 |
| high | SKILL.md:480 | `agentbus status done` lacks the agent |
| medium | references/*.md:3 | "Moved unchanged from SKILL.md" on all 8 files, and it was not unchanged |
| medium | SKILL.md:234-240 | five author self-review rules buried in the paragraph on verdict syntax |
| low | various | "since v0.14.2", incident ids as reasons, "210 unread today" |

### 2.4 Other project skills and files

| Sev. | Where | Finding |
|---|---|---|
| high | skills/agent-bus-docs/SKILL.md:52-63 | asks for one reviewer; `deliver` needs two (exit 3 unexplained) |
| medium | skills/agent-bus-docs/SKILL.md:18-20 | `request done --commit` at branch creation, before any commit |
| high | skills/agent-bus-onboard/SKILL.md:27-30 | "`init keep` and `init mac` come with a later build step": both are built (`initcmd.go:36-39`) |
| high | CLAUDE.md:75 | lists `agentbus plugin`, removed by the herdr exit |
| low | CLAUDE.md:83,111 | "built in step 7b", "Moved unchanged on 2026-11-06" |
| clean | skills/agent-bus-security, AGENTS.md | no finding |

### 2.5 Vendored mattpocock skills (report only, no edit proposed)

The fixes belong on agentbus's side (role prompts, `roles.toml`, a repo doc), not in the vendored files:

- **A tracker doc the repo lacks:** `code-review`, `to-spec`, `to-tickets`, `wayfinder` send an unwatched
  agent to run `/setup-matt-pocock-skills` when `docs/agents/issue-tracker.md` is missing.
- **Skills master cannot load:** `wayfinder` calls `grilling`, `research`, `prototype`, `domain-modeling`.
- **Nobody refactors:** `tdd` gives refactoring to `code-review`, which only reports and is foureyes's skill.
- **Gates with no one to answer them:** `tdd`'s seam gate ("confirm them with the user") stalls a coder
  that no person watches. `to-spec` says both "do not interview the user" and "check with the user".
- **A second decision store:** `domain-modeling` creates `docs/adr/`, while this project keeps decisions
  in `docs/memory/decisions/`.
- **Boosters and caps:** `diagnosing-bugs` "Be aggressive… Refuse to give up"; `to-spec` "A LONG…
  extremely extensive"; `code-review` "Under 400 words"; `wayfinder` "one 100K token session".

### 2.6 The person's user-level files (`~/.claude`, every project; the person's to decide: Q3)

- `CLAUDE.md`: the CodeGraph block says "This project has a CodeGraph MCP server" in every project.
  Here it does not exist, and the block's "don't grep, trust codegraph" contradicts `AGENTS.md` and
  the `codebase-memory` skill.
- `commands/claude-memory.md`: teaches CRITICAL/ALWAYS/NEVER caps into every CLAUDE.md it writes.
- "ULTRA THINK" prose in ten commands (`oneshot`, `epct/*`, `debug`, `explore`, `run-tasks`, `claude-memory`).
- `RTK.md:29` points to a reference that does not exist; `commands/melvynx-plugin.md` is a test command.

## 3. Plan for the rest of the directive

Small PRs into `dev`, one per role template as asked, each revertable alone. "Text" means a docs-only
PR from the raw report's proposed diff; "config" means `roles.toml`; "spec" means a design comes
before code.

| # | PR | Rule | Kind | Content | Waits on |
|---|---|---|---|---|---|
| P1 | `roles/coder.md` | 2-4 | text | status fix; who refactors (after foureyes's smell findings); next-task wording; seams from the spec count as confirmed | Q5 |
| P2 | `roles/coder2.md` | 2-4 | text | same as P1, plus the rules found in only one coder template | P1 |
| P3 | `roles/foureyes.md` | 2-4 | text | reviews both implementers; verdict on the head for every task, two approvals unless `delivery.single_approval=small` lets one current approval deliver a qualifying small change (`deliver.go:388-398`, `config/keys.go:829`; off by default) | Q2 |
| P4 | `roles/security.md` | 2-4 | text | one exact command per line | none |
| P5 | `roles/architect.md` | 2-4 | text | status fix; `agent-bus-onboard` listed; "ADR" means a memory decision note; to-spec's two rules on interviewing | none |
| P6 | `roles/docs.md` + `agent-bus-docs` skill | 2-4 | text | order of PR and review; two reviewers; `request done` at delivery; no arm-to-wait | Q1 |
| P7 | `roles/master.md` | 2-4 | text | status fix; drain before arming; Now's Needs you, not For you; both reviewers; `agentbus handoff` | Q2 |
| P8 | `agent-bus-master` skill | 2-4 | text | pane wake removed, thresholds from keys.go, review = verdicts, base `dev`, agent names; history dropped. Then a split into references, as done for `agent-bus` | Q1, Q2 |
| P9 | `agent-bus` skill | 2-4 | text | repair asks.md and dispatcher-wake.md; turn-hook state; `status <agent> done`; dated notes out; self-review rules in their own section | Q1 |
| P10 | `agent-bus-onboard` skill | 2-4 | text | drop the "later build step" warning | Q1 |
| P11 | `sentinel.md`, `deploy.md`, `CLAUDE.md` | 2-4 | text | status fix; `agentbus plugin` out; dated wording out | none |
| P12 | `roles.toml` effort | 7 | config | add `reasoning` per Claude profile (already passed as `--effort`, `rolecfg/launch.go:321`; no Claude profile sets it today) | Q4 |
| P13 | time and quota in context | 5 | **spec + code** | The turn hook (`roles turn start`, UserPromptSubmit) prints nothing today, by design. A spec decides what it may add to the turn (task elapsed time since accept, quota left in the window, context fill), its size cap, and that a down broker still adds nothing. Existing caps stay as backstops | spec by architect |
| P14 | harness problem report | 6 | **spec + code** | `report` has `--needs`, no harness kind. A spec adds `agentbus report <self> --harness "<what failed>"` (missing file, broken credential, silent tool failure), routed to master, shown on Now's alert line; skills tell every role to use it | spec by architect |
| P15 | non-Claude roles | 8 | text, by hand | `roles/reviewer-codex.md`, `ui-kimi.md`, `ui-grok.md` and the AGENTS.md section they read: rules 2-4 by hand, plus the same stale facts (status, two verdicts) | P3 |
| P16 | re-audit triggers | 9 | **spec + small code** | events, no cron: (a) a merge into `dev` that touches `roles/*.md` or `skills/*/SKILL.md`; (b) `agentbus init`; (c) the 5th retro lesson applied to a project's rules. Master files the re-audit as a normal task. It is skipped when the audited files' content hash equals the one this report records. Needs a recorded hash list (section 5) and a counter of applied retro lessons | P13/P14 spec, same document |
| P17 | vendored skills | 2-4 | text in this repo | `docs/agents/issue-tracker.md` saying the board is the tracker; no edit to the vendored files. Optional upstream note | Q5 |

**Order:** P4, P5, P11 first (no question pending, all fixes of failing commands). Then P1, P2,
P3 and P7 once Q2 is answered. P8 to P10 once Q1 is answered. The specs (P13, P14, P16) go in one
document, `docs/superpowers/specs/2026-12-09-harness-signals-design.md`, written after this report
merges.

**What is not proposed:** removing the hard rules that guard a boundary (secrets, typed yes, merge
queue, fenced writes, the dispatcher as only pane writer, the loop caps: a red CI goes back to its
head's author at most `ci.max_handoffs` times, 3 by default, then to the person
(`config/keys.go:569`, carried in the fenced hand-off, `bus/ci.go:145-149`), a conflict likewise
(`conflict.max_handoffs`, 3, `config/keys.go:575`), a mission at most its file's `MaxAttempts`
(`mission/conductor.go:258`)). The audit found none of them over-stated. One limit sometimes named
as a rule is not one today: a cap of 2 review rounds exists only in the review-diversity spec
(`docs/superpowers/specs/2026-12-08-review-diversity-design.md` §4.3, r1, not built).

## 4. Before and after on 5 recent tasks

**Method.**
- **Tokens:** the author's Claude Code session log
  (`~/.claude/projects/-data-projects-agent-bus-monitor/<session>.jsonl`, the session the board
  records in `request.accepted_by.session`). Usage is summed over the messages whose timestamp falls
  between the request's `accepted_at` and `responded_at`, each message id counted once.
- **Verdicts:** `agentbus verdicts --json`, subjects `<task>` and `pr-<task>`.
- **Result:** the board state and the merge.
- **Why not `agentbus tokens`:** it splits by agent for the current day only (governance-2026-12 §3.3).

**Before** (tasks done 2026-12-07 to 2026-12-09, author only):

| Task | Author | Hours | Output | Cache write | Cache read | Verdicts | Rejects | Rounds | Result |
|---|---|---|---|---|---|---|---|---|---|
| `busmon-future-1` | coder | 1.3 | 84.5 k | 219 k | 34.6 M | 2 | 0 | 1 | done |
| `auto-pop-0` | coder2 | 1.7 | 91.1 k | 270 k | 32.0 M | 5 | 1 | 2 | done |
| `busmon-future-1b` | coder | 8.8 | 75.3 k | 182 k | 45.8 M | 7 | 2 | 4 | done |
| `merge-popup-stale` | coder2 | 26.4 | 195.8 k | 744 k | 79.0 M | 6 | 1 | 3 | done |
| `status-allow-wildcard` | coder2 | 23.5 | 57.4 k | 275 k | 28.7 M | 5 | 1 | 2 | done |

**Rounds** are the distinct heads named by the verdicts of `<task>` and `pr-<task>`
(`agentbus verdicts --subject <s> --json`, field `head`, `bus/helpers.go:66`).

**Limits:**
- An author with two tasks open at once counts the overlap in both: `merge-popup-stale` and
  `status-allow-wildcard` share hours of coder2's session.
- Reviewers' tokens are not attributed to a task. Their sessions would need the same window,
  challenge to verdict.

**After:** the same measures on the first 5 code tasks done after P1 to P3 and P7 merge, each tagged
in the report with its kind (UI, CLI, protocol) so a comparison pairs like with like. The fixes in
section 2 should show first as fewer failed commands and fewer arm-to-wait turns, not as a large drop
in tokens: the prompts carry little dated style to remove.

## 5. Re-audit baseline

Content hashes at `033fa42e` (`git hash-object`), for P16's skip rule:
see [harness-audit/hashes.txt](harness-audit/hashes.txt).

## 6. Questions for the person (French-ready)

**Q1. Les skills sont partagés par tous les projets.** Les fichiers `skills/agent-bus*/SKILL.md` de
ce dépôt sont des liens symboliques dans `~/.claude/skills` vers le checkout principal
(`/data/projects/agent-bus-monitor/skills/`) : une correction atteint tous les projets dès que ce
checkout avance, sans attendre une version. Une PR
qui corrige un skill (P6, P8, P9, P10) compte-t-elle comme « appliquée aux autres projets », donc
avec votre oui tapé avant la fusion ?
- (a) Oui, chaque PR de skill attend votre oui tapé (recommandé : c'est ce qui change le comportement
  des autres projets).
- (b) Non, seuls les modèles de rôles et `roles.toml` des autres projets le demandent.

**Q2. Revue : verdict à chaque tâche.** `roles/foureyes.md`, `roles/master.md` et le skill master
disent de garder `challenge`/`verdict` pour les gros risques et de faire la revue courante par simple
message. Or `agentbus deliver` refuse toute tête sans deux verdicts approuvés, sauf deux exceptions :
avec `delivery.single_approval=small` (désactivé par défaut), un seul verdict approuvé suffit pour
un petit changement qui remplit ses conditions ; et l'urgence `--single-approval <raison>`, écrite
dans la demande et tracée sur le bus. Aligne-t-on le texte sur le code ?
- (a) Oui : tout ce qui sera livré reçoit un verdict sur sa tête, de deux relecteurs, ou d'un seul
  quand l'exception `single_approval=small` est activée et s'applique ; le simple message reste pour
  un avis qui ne bloque rien (recommandé).
- (b) Non, on change le code de `deliver` (une spec à part).

**Q3. Vos fichiers personnels `~/.claude`** (chargés dans tous vos projets) : le bloc CodeGraph, qui
annonce un outil absent ici et contredit `AGENTS.md` ; `claude-memory`, qui enseigne les majuscules
CRITICAL/ALWAYS ; « ULTRA THINK » dans dix commandes ; le renvoi mort de `RTK.md` ; la commande de
test `melvynx-plugin`.
- (a) Je vous prépare un correctif à appliquer vous-même, hors de ce dépôt (recommandé).
- (b) Vous vous en occupez.
- (c) On les laisse.

**Q4. Effort par rôle** (règle 7, `reasoning` dans `roles.toml`, transmis comme `--effort`).
Proposition :
- `high` : architect, security, foureyes ;
- `medium` : coder, coder2, master ;
- `low` : docs.

Aujourd'hui aucun profil Claude ne le fixe, donc chaque rôle tourne au réglage par défaut du client.
- (a) D'accord (recommandé).
- (b) Autres niveaux (dites lesquels).

**Q5. Skills de mattpocock (vendorisés).** Ils réclament un fichier de suivi absent
(`docs/agents/issue-tracker.md`) et une confirmation des « seams » par l'utilisateur, que personne ne
donne à un coder réveillé par le dispatcher.
- (a) On ajoute `docs/agents/issue-tracker.md` (le tableau du bus sert de suivi) et on écrit dans les
  rôles que les seams de la spec valent confirmation ; les fichiers vendorisés restent intacts
  (recommandé).
- (b) On les corrige dans notre copie.
