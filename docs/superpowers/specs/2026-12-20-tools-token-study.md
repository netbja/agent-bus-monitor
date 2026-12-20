# Token-saving tools: rtk, CodeGraph, codebase-memory — study and build plan

- **Request:** `tools-token-study`, master's directive `1797752743271-0` (the person's four-point brief:
  setup recommends the tools, agents use them correctly, the usage view shows tokens saved, the tools
  are up to date; is CodeGraph's code inside agent-bus-monitor?).
- **Base:** every `file:line` is read at `origin/dev` **`0507e5a14`** (2026-12-20). Every figure under
  "measured" comes from a command run on the person's machine on 2026-12-20; the command is named.
- **Status:** study, no production code. Section 8 holds the questions for the person; section 9 the steps.
- **Neighbours:** context economy (`2026-12-14-context-economy-design.md`, its `economy` package is the
  measuring tool used here), code-intel (`2026-11-26-code-intel-design.md`), guardrails
  (`2026-12-18-claude-bp-guardrails-plan.md` §2.4), kernel fence (`2026-12-05-kernel-fence-design.md`, not built).

## 1. Answers in short

| The person's point | Answer |
|---|---|
| 4. Is CodeGraph's code in agent-bus-monitor? | **No.** The repository holds no CodeGraph code. It names CodeGraph in three places: an opt-in bootstrap preflight nobody passes, the dispatcher's rule that tells its MCP server from background work, and one skill line (§2.2). This repository has no CodeGraph index, so its tools answer nothing here (§3.2). |
| 4. Are the tools up to date? | rtk **yes** (1.4.0 = latest). CodeGraph **no** (1.2.0, latest 1.6.7). codebase-memory **no** (0.11.0, latest 0.13.0) (§3.1). |
| 2. Are they used correctly? | **Partly.** reviewer-codex uses codebase-memory heavily; the Claude agents almost never use a code index (6 calls against 46,092 shell calls in 7 days). rtk's hook works but its counters only cover today. Three instruction sources contradict each other. The codebase-memory store has grown to 34 GB. rtk's rewrite makes the launch's text denies (`git push`, `commit`, `reset`) stop matching (§4, §4.1). |
| 1. Setup and onboarding | One table of tools in Go, read by setup, `setup update`, `agentbus doctor tools`, a daily health check and onboarding. Setup prints, never installs (§5, §6). |
| 3. Tokens saved in the usage view | A three-line "Savings" block in the Insights panel: rtk's figure is **measured** by rtk; a code index has **no counter**, so the block shows its calls, never an invented saving (§7). |

## 2. What exists (survey)

### 2.1 How the tools reach an agent today

- agentbus writes no hook and no MCP server for these tools. A launched Claude Code agent gets its
  settings inline (`--settings`, `rolecfg/launch.go:316-320`, built by `settingsJSON` `:797-838`) and at
  most one MCP server, the code-intel relay, "additive to the person's own (never --strict-mcp-config)"
  (`rolecfg/codeintel.go:76-77`). No launch sets `CLAUDE_CONFIG_DIR` or `CODEX_HOME`
  (`rolecfg/launch.go:721-746` sets `AGENT_BUS_*`, `ROLES_TOML`, `CLAUDE_CODE_DISABLE_CRON`; removes two).
- So an agent inherits the person's own client configuration. Measured on this machine
  (`jq .hooks ~/.claude/settings.json`, `jq '.mcpServers|keys' ~/.claude.json`, `grep '^\[mcp_servers' ~/.codex/config.toml`):
  - Claude Code: `PreToolUse Bash → rtk hook claude`, `SessionStart → rtk hook claude`,
    `PreToolUse Grep|Glob → cbm-code-discovery-gate` (adds graph context, never blocks),
    `SessionStart → cbm-session-reminder`; MCP servers `codebase-memory-mcp`, `codegraph`, `context7`, `memorygraph`.
  - Codex: MCP servers `codegraph` and `codebase-memory-mcp`; no rtk hook.
- The kernel-fence spec, when built, gives a fenced agent its own `CLAUDE_CONFIG_DIR` and
  `CODEX_HOME`: the person's hooks and MCP servers then no longer reach it
  (`2026-12-05-kernel-fence-design.md:386-405`, `:419`). What this spec decides must survive that (§5.4).

### 2.2 Where the repository names the tools

Search: `git grep -il '<name>' 0507e5a14` for `rtk`, `codegraph`, `codebase-memory|codebase_memory`,
uncut. Hits in code, scripts, roles and skills (release notes, audits and older specs excluded as history):

| Place | What it does |
|---|---|
| `scripts/bootstrap:91-107` (`index_preflight`) | warns when `rtk` is absent, runs `codegraph init` when it is present and `.codegraph/` is not, writes `.agent-bus/index-requested`. Runs only with `--index` (`:34`, `:137`); `agentbus start` never passes it (`cmd/agentbus/start.go:313-320`); its one automated caller is `tests/bootstrap_index_test.sh:19,28`. **Dead in practice.** |
| `agentstate/clients/codex.toml:34,41` | `helper_branches` (`^codebase-memory$`) and `helper_branch_args` (CodeGraph's `serve --mcp` argv): the dispatcher does not count these MCP servers as an agent's background work. |
| `agentstate/clients/claude.toml:30-33` | every direct non-shell child of Claude Code is a helper (covers both MCP servers). |
| `config/keys.go:386` | `dispatch.background_ignore` defaults to `codebase-memory,codex-code-mode`. |
| `skills/agent-bus/SKILL.md:442-453` | "If a code-index MCP server is available (codebase-memory-mcp, codegraph), use it first". |
| every `roles/*.md` but `local.md` | "a symbol through the code index when there is one" (one generic line). |
| `AGENTS.md:100-104` | "Prefer codebase-memory-mcp over grep/glob for code discovery." |
| `skills/agent-bus-sentinel/SKILL.md:207-215` | optional codebase-memory index warm-up. |

rtk is named nowhere in `roles/`, `skills/` or `roles.toml`. No Go code calls any of the three tools.

### 2.3 Mechanisms to reuse

| Need | Existing mechanism |
|---|---|
| a table of optional external programs, listed by the installer | `rolecfg.Clients` (`rolecfg/clients.go:22-33`), printed by `Installer.Clients` (`setup/finish.go:18-36`): `OK` when found, `Info` "not installed (optional)" when not. `Info` does not count as a warning (`setup/output.go:38`). |
| a yes/no question at a terminal | `setup.Ask` (`setup/ask.go:31`); `--yes` takes the default. |
| a line after an update | `codeIntelPinsNotice` (`update/run.go:229-250`). `./setup.sh update` re-runs the pulled installer (`setup/update.go:87-104`), so an install-time section shows on update too. |
| "optional tool: present, missing, off, remedy" | the code-intel section of `roles doctor` (`cmd/agentbus/codeintelinstall.go:192-282`). |
| "a newer version exists", fetched daily and cached | busmon's own release check (`cmd/busmon/update.go:27-52`, cache `~/.cache/agentbus/latest.json`, off with `updates.check`, `config/keys.go:309`); the `redis-version` health check (`redislatest.go`). |
| a daily check with a remedy | `health.Catalogue` (`health/health.go:89-157`), registered with `healthTask` (`internal/dispatchsvc/healthchecks.go:57`). |
| a number read from local files, published for busmon | context fill: `quota.RecordContext` → the dispatcher's `contextPass` (`dispatch/context.go:43`) → `bus.FencedPutContext` (`bus/context.go:86`, fenced, with an expiry) → busmon's poll (`cmd/busmon/poll.go:200`). |
| an external binary run with a bound | `versionLine` (`cmd/busmon/about.go:300`): 2 s timeout, absent binary gives "unknown". |
| which tool classes carry context | `economy.Class` (`economy/class.go:44`) and `agentbus economy`. |
| onboarding questions | the skill text alone defines topics (`skills/agent-bus-onboard/SKILL.md:80-103`); Go enforces only 3 rounds (`onboard/state.go:61`). |

## 3. The tools on this machine (measured 2026-12-20)

### 3.1 Versions

| Tool | Installed (`<tool> --version`) | Latest (`GET api.github.com/repos/<repo>/releases/latest`) | Its own updater |
|---|---|---|---|
| rtk | 1.4.0 | v1.4.0 (`rtk-ai/rtk`, 2026-12-16) | — ; its hook reports itself outdated: `rtk init -g` (the person runs it) |
| CodeGraph | 1.2.0 (installed 2026-07-04) | v1.6.7 (`colbymchenry/codegraph`, 2026-11-30) | its installer |
| codebase-memory-mcp | 0.11.0 (installed 2026-10-13) | v0.13.0 (`DeusData/codebase-memory-mcp`, 2026-12-09) | `codebase-memory-mcp update` |

An upgrade of either index does not break the dispatcher's helper rules: the CodeGraph rule matches any
version directory (`versions/[^/ ]+`, `codex.toml:41`), the codebase-memory rule matches the process name.

### 3.2 State

- **CodeGraph:** `codegraph status` in the repository: "Not initialized". No `.codegraph/` directory.
  Its MCP server is configured for both clients, and the person's global `~/.claude/CLAUDE.md` tells
  every Claude session to prefer `codegraph_*` tools; in this repository those tools have no index to answer from.
- **codebase-memory:** `codebase-memory-mcp cli list_projects`: **326** indexed projects;
  `du -sh ~/.cache/codebase-memory-mcp`: **34 GB**. Most are review copies (`abm-review-*`,
  `/tmp/review-*`) whose directory is gone. Cause: each review indexes its own copy (344
  `index_repository` calls by reviewer-codex in 7 days, §3.3) and nothing ever removes an index.
- **rtk:** the hook rewrites plain, compound and piped commands (probe: `git status`,
  `cd <dir> && git status`, `git log … | cat` raised `rtk gain`'s command count by 3). `rtk gain -d`
  shows 11 days of sparse history and `rtk discover` says "measured data covers 2026-12-20 onward":
  the figure master quoted (15.2K tokens, 14.3%) is rtk's all-time total, machine-wide, over those 11
  days, and almost all of it is today's (`rtk gain -d -f json`: 2026-12-20 alone is 14,930 tokens saved
  on 160 commands). It is not a weekly figure and not a trend. An `rtk-proxy` process
  listens on `127.0.0.1:8080`; no agent's environment points an API base URL at it (`/proc/<pid>/environ`
  of the 8 running agents, names only), so the "LLM proxy" block of `rtk gain` is not our agents' traffic.

### 3.3 Use by the agents, 7 days (2026-12-13 to 2026-12-20)

Claude agents (91 transcripts under `~/.claude/projects/*agent-bus-monitor*`, tool calls counted by name):

| Tool | Calls |
|---|---|
| Bash | 46,092 |
| Read | 339 |
| Grep | 6 |
| codebase-memory (all tools) | 6 |
| CodeGraph | 0 |

reviewer-codex (58 Codex sessions): codebase-memory **3,886** calls (`get_code_snippet` 1,363,
`search_graph` 1,307, `search_code` 372, `index_repository` 344, `trace_path` 202, others 298); CodeGraph 0.

What carries context (`agentbus economy --since 7d --top 30`, share of cache read): boot floor 28.8%,
then `Bash:sed` 4.4%, `Bash:cat` 2.0%, `Bash:git diff` 1.8%, `Bash:grep` 1.6%, `Bash:other` 1.6%, `mcp` 1.2%.
Source reads through the shell (`sed`, `cat`, `grep`, `rg`) total 8.7%: that is the share a code index
and rtk compete for. rtk condenses `grep` and `git`; it does not touch `sed -n` or `cat`
(`rtk discover` lists neither as handled), and it does not handle `agentbus` (26,430 commands in 30 days,
context economy's subject, not this spec's).

## 4. Findings

**F1. Three instruction sources name three different defaults.** The person's global CLAUDE.md says
CodeGraph, `AGENTS.md:100` says codebase-memory, the SessionStart hook says codebase-memory, and the
agent-bus skill says "either". An agent reads all of them at boot (they are part of the 28.8% boot floor)
and one of the tools named has no index. Fix: one project setting names the index (§5.1), the skill and
`AGENTS.md` name that one, and the person decides what his global file says (Q2).

**F2. The Claude agents do not use a code index.** 6 calls in 7 days against 46,092 shell calls. What is
shown: the tools are configured and the instruction exists. What is not shown is the cause; two candidates,
neither proven: the index tools are deferred in Claude Code (their schema loads only after a tool search,
seen in this session's tool list), and the role text gives no concrete replacement for `sed -n`. Fix: a
concrete role line (§5.3) and a measure that tells whether it worked (§5.2), re-read after two weeks.

**F3. A shared index is the wrong tree for a coder.** A coder works in a worktree on its own branch; an
index built from another checkout answers for other code (the code-intel spec's own reason,
`2026-11-26-code-intel-design.md:65-66`). reviewer-codex gets correct answers only because it re-indexes
every review copy, which is what filled the store (F4). code-intel is branch-exact, built, and off
(`code_intel.enabled`, `config/keys.go:1025`). This spec does not turn it on; Q3 asks.

**F4. The codebase-memory store grows without bound.** 326 projects, 34 GB. Fix: `agentbus doctor tools`
reports the store's size and the count of indexes whose directory is gone, and prints the removal
command; nothing deletes on its own (§5.2). Q4 asks who runs it.

**F5. rtk rewrites `git push`, and the launch denies match text.** Probe (the hook fed JSON on stdin,
nothing executed): `git push origin dev` comes back as `updatedInput.command = "rtk git push origin dev"`,
and `cd /x && git push --force origin main` as `cd /x && rtk git push --force origin main`, with no
permission decision. The push denies are text rules of the form `Bash(git push *<base>)`
(`rolecfg/pushdeny.go:42-70`), and `roles.toml:367,397` deny `Bash(git push*)`, `Bash(git commit*)`,
`Bash(git reset*)` for read-only roles. `pushdeny.go:15-20` already says these rules "spare a wasted
round; they are not the barrier" and lists inputs they miss (a path to git, `sh -c`, an alias). The rtk
rewrite differs from those in one way: it is automatic, on every agent, with no intent to evade.
Whether the client matches its rules against the original or the rewritten command is settled in §4.1.

**F6. rtk shortens lines.** `git log --oneline` subjects are cut at rtk's `display.max_width = 120`
(`rtk config`), and a long listing is replaced by a count and a recall id. For a coder this is the
saving. A reviewer quoting a line as evidence must know it: `~/.claude/RTK.md` gives the escape
(`rtk bypass <cmd>`), but that file is the person's, not a role's. Fix: one sentence in the reviewer
roles (§5.3).

**F7. `scripts/bootstrap --index` is dead** (§2.2) and is the only place that would create a CodeGraph
index. It is removed or replaced by `doctor tools` according to Q2.

### 4.1 Rule matching against a rewritten command

The client's documentation (read 2026-12-20, `code.claude.com/docs/en/hooks` and `/permissions`) says:

- "Claude Code evaluates permission rules and a Bash command's auto-background eligibility against the
  input your hook returns, not the input Claude sent."
- Wrappers stripped before matching: "timeout, time, nice, nohup, and stdbuf, plus the shell builtins
  command and builtin, and zsh's noglob." `rtk` is not among them.
- "Deny and ask rules apply when any subcommand matches them", so the `cd … &&` form changes nothing.
- "a deny or ask rule covers the invocation Claude usually produces and isn't a security boundary around the program."

So, by the documented rules, on a machine with rtk's hook a Claude agent's `git push origin dev` is
evaluated as `rtk git push origin dev`, and `Bash(git push *dev)` does not match it. This is read from
the documentation and from the hook's output; it was **not** probed live (a live probe is a push past a
deny, which this study does not run). The forge's branch protection remains the barrier, as
`pushdeny.go` says. The same rewrite makes the read-only roles' exact allows (`Bash(git status)`,
`roles.toml:311-312`) stop matching: those agents are asked where they were allowed, a cost, not a risk.

Fix (step T0, §9): at launch, every `Bash(<cmd>…)` **deny** whose first word rtk rewrites is emitted a
second time with the `rtk ` prefix (`Bash(rtk git push *dev)`), for Claude Code only. It narrows; it
grants nothing. Its limits, stated like `pushdeny.go`'s: it covers the rewrite rtk's hook produces
today (prefix `rtk `, probed on four commands) and nothing else; a test feeds the rule set a rewritten
push, commit and reset per denying role. **No allow rule is ever doubled or added for `rtk`**: `rtk err`,
`rtk test`, `rtk summary` and `rtk npx` run an arbitrary command, so an allow of `rtk …` would allow anything.

## 5. Design

### 5.1 One table, one probe (the module)

A new package `ecotools` owns everything agent-bus-monitor knows about these tools. Its interface is two
things:

- `Tools`: a table, one row per tool: name, executable, what it saves (one sentence), where to get it
  (URL), how to read its version, the public repository its latest release is read from, and whether it
  has a savings counter. Three rows today. A fourth tool is one row.
- `Probe(ctx, env) []Status`: for each row, read-only: present or not, installed version, latest version
  from the daily cache (never the network itself), how it reaches each client (hook present in the
  person's client settings, MCP server configured), index state for the project (codebase-memory:
  indexed or not, store size, orphan count; CodeGraph: `.codegraph/` present), and for rtk the counter.
  Every external command runs with a 2 s bound; an absent or failing binary yields "unknown", never an error.

Callers: setup (§6.1), `agentbus doctor tools` (§5.2), the health check (§5.2), the savings pass (§7).
None of them knows a tool's name. `Probe` reads the person's `~/.claude/settings.json` and
`~/.codex/config.toml` for hook and server names only; it never reads a credential file and never writes.

Searched for an existing table to extend: `rolecfg.Clients` lists clients that agentbus launches, with
resume fields a tool has no use for; `codeintel` pins binaries by SHA-256 in its own directory, the
opposite of "whatever the person installed". Neither fits; `ecotools` copies the shape of the first.

Settings (both in `config/keys.go`, one step):

| Name | Scope | Kind, default | Read by |
|---|---|---|---|
| `tools.code_index` | project | one of `codebase-memory`, `codegraph`, `none`, empty; default empty (unset: the skill's generic line applies) | `ecotools` (which index to check), the skill line through `agentbus config get` |
| `tools.recommend` | machine | Bool, default true | setup and `doctor tools`: false silences the "not installed" lines |

The latest-version fetch reuses `updates.check` (`config/keys.go:309`): one switch for every outbound
version check. No setting turns a tool on or off for an agent: today the person's client configuration
does that (§2.1), and agentbus does not edit it.

### 5.2 `agentbus doctor tools`, the health check, the measure

- **`agentbus doctor tools`** prints one block per tool: `ok`, `missing` or `outdated`, then how it
  reaches each client, then the project's index state, each with its remedy as a command the person can
  run. It lives in a new file `cmd/agentbus/doctortools.go`; `doctorcmd.go` gains only the dispatch line.
  It sits with `doctor` above the project-required exit only if run without a project (then it skips
  the index state).
- **Health check `tool-versions`** (daily): `warn` when an installed tool is behind its latest release
  or when the store holds indexes whose directory is gone above a floor (20); `ok` otherwise; `unknown`
  with no network or `updates.check` off. Remediation text: `agentbus doctor tools`. `Person: true`: an
  agent never upgrades a tool. The fetch is the health check's (as `redis-version` does), cached in
  `~/.cache/agentbus/tools-latest.json`; setup and doctor only read the cache.
- **`economy.Class`** gains two distinctions (`economy/class.go:44`): an MCP tool is classed
  `mcp:<server>` (server = the name between `mcp__` and the next `__`), and a command whose first word is
  `rtk` is classed by its inner command with the suffix `(rtk)`. Then `agentbus economy` answers
  "does anyone use the index" and "how much shell reading is left" without transcript greps. This is the
  re-measure for F2. Note: the client records the command as the agent typed it, so `(rtk)` appears only
  when an agent types `rtk`; rtk's own counter stays the measure of what the hook rewrote.

### 5.3 Instructions (roles, skills, AGENTS.md)

One wording, in the places §2.2 lists, replacing the lines there:

- `skills/agent-bus/SKILL.md` "Finding your way in the code": name the project's index
  (`agentbus config get tools.code_index`) and give the replacement explicitly: a symbol's source through
  the index's snippet tool, a call chain through its trace tool, `sed -n` only for a file already located;
  in a worktree whose branch differs from the indexed tree, code-intel when the launch declared it, else files.
- `roles/foureyes.md`, `roles/reviewer-codex.md`, `roles/security.md`: one sentence: command output may be
  condensed (shortened lines, counts for long lists); quote evidence from an uncondensed read
  (`rtk bypass <cmd>` or the file).
- `AGENTS.md:100-104` "Code discovery": the same index-neutral wording, no tool named.
- `skills/agent-bus-sentinel/SKILL.md:207-215`: the warm-up reads `tools.code_index`; it does nothing when `none`.

These files ship to every project: the wording names no tool that a project might not have.
None of them is a guardrail path (`guardrail.Floor`, `guardrail/guardrail.go:25`: `.agentbus/**`,
`.claude/**`, `scripts/check.sh`, `REVIEW.md`).

### 5.4 Launch: nothing injected now, a rule for the fence later

- **Now:** agentbus adds no hook, no MCP server and no allow rule for these tools. They reach agents
  through the person's own client configuration, which `doctor tools` reads and reports. No authority is
  granted by this spec, so it carries no grant table.
- **With the kernel fence** (not in this plan): a fenced agent loses the person's configuration. The
  tools table then gains, per tool and client, the hook or server to declare at launch, built the way the
  code-intel relay is (`mcpConfigJSON`, `codexMCPArgs`, `rolecfg/codeintel.go:78-100`): per launch, never
  committed, never a `.claude/` file (guardrails plan §2.4). That step belongs to the fence's plan and
  takes its own review; it is listed in §9 as deferred so it is not forgotten.

## 6. Setup and onboarding

### 6.1 Setup, `setup update`, `agentbus update`

After the client scan (`Installer.Clients`, `cmd/agentbus/setupcmd.go:152`), a section
"Token-saving tools (optional)":

```
  ✓ rtk 1.4.0: condenses command output before it reaches the agent
  • codegraph 1.2.0 (1.6.7 available): code graph index, per repository
  • codebase-memory-mcp: not installed (optional): shared code index
      https://github.com/DeusData/codebase-memory-mcp
  Details and remedies: agentbus doctor tools
```

- Every line is `OK` or `Info`: a missing optional tool never makes the install "complete with warnings".
- Setup prints, and stops there. It runs no installer and asks nothing (Q1). The "available" figure comes
  from the cache; a first install with no cache prints the installed version alone.
- `./setup.sh update` shows the same section because it re-runs the installer (§2.3).
  `agentbus update` prints one line after a successful update, beside `codeIntelPinsNotice`, only when
  the cache shows a tool behind: `tools: codegraph 1.2.0 → 1.6.7 available: agentbus doctor tools`.
- With `tools.recommend = false`, "not installed" lines are omitted; installed tools are still listed.

### 6.2 Onboarding: a `tooling` topic, at most three questions

Added to the topic list of `skills/agent-bus-onboard/SKILL.md:84-94`, asked in round 1 with `stack`,
only for tools `agentbus doctor tools` reports installed (a missing tool yields no question; the
wrap-up report lists it with its URL instead):

1. **Code index for this project.** Options: codebase-memory, shared with the reviewer (recommended when
   installed) / CodeGraph, an index kept in the repository / none, agents read files. Sets `tools.code_index`.
2. **Branch-exact navigation for coders and reviewers (code-intel).** Options: off for now (recommended:
   it costs memory per worktree) / on for the default roles. Sets `code_intel.enabled`; asked only when
   the project's language has a code-intel backend.
3. **Who keeps the index fresh.** Options: the sentinel's daily review (recommended) / on demand by
   whoever needs it. Recorded in the answers; the sentinel skill reads it.

rtk gets no onboarding question: it is machine-wide and belongs to the person's client configuration,
not to a project. Onboarding reports its state in the wrap-up.

The answers are the person's (`{p}:onboarding:answers`); the architect applies the two settings with
`agentbus config set` only for options the person chose, as onboarding does for every other answer.

## 7. The usage view: a "Savings" block

Where: inside the Insights panel (`insightsPanel`, `cmd/busmon/usage_overview.go:563`), three lines at
its end; no new panel, no new key binding, no new page.

```
Savings · 7 days
  rtk            18.4K tok saved (25.1%) · 214 commands · 4 of 7 days   measured by rtk · this machine
  code index     3,886 calls · no saving counter                        codebase-memory
```

The rtk figures in this example are the sum of rtk's own daily rows for 2026-12-14 to 2026-12-20
(`rtk gain -d -f json`, rows 12-14, 12-15, 12-16 and 12-20: 1.3K + 1.1K + 1,082 + 14,930 tokens saved,
24 + 9 + 21 + 160 commands, 73.2K tokens in), machine-wide.

Rules:

- **Measured means the tool counted it.** rtk's line is rtk's own counter. A code index has no counter
  (`codebase-memory-mcp --help` and `codegraph --help` list none; master found none either): the line
  shows calls, from the token pass's transcripts, and the words "no saving counter". The block never
  prints an estimate; "saved" appears only on a measured line.
- **A line's window is the window of its source.** The block's title names the page's window (7 days).
  The rtk line is the sum of rtk's daily rows (`daily[].date`, `saved_tokens`, `commands`,
  `input_tokens`) whose date falls in that window, never rtk's all-time `summary`; the percentage is
  recomputed from the summed rows. It states how many of the window's days have a row (`4 of 7 days`),
  so a counter that started this morning reads as such. With no daily row in the window the line reads
  `rtk  no data in the last 7 days`; when rtk gives no daily rows at all, there is no rtk line: the
  all-time total is never shown under a 7-day title. The index line counts calls in the same 7 days.
- **Scope is printed.** rtk counts per directory: `rtk gain -p` in a worktree returned that worktree's
  1 command while the repository root returned 269. The pass sums the project root and the project's
  worktrees the dispatcher already knows (its agents' directories), and labels the line `this project`;
  when that reading fails, or when rtk gives daily rows only machine-wide (`-d` with `-p` was not
  probed: T5 probes it with a fake and the real binary), it shows the machine-wide rows labelled
  `this machine`. It is never per agent.
- **Absent tool, absent line.** No rtk: no rtk line. No tool at all: no block.

Chain (the context-fill pattern, §2.3):

1. The dispatcher's health chores run a `savingsPass` every 15 minutes with a 10 s budget (beside
   `usageRefresh`, `internal/dispatchsvc/healthchores.go:14`): `ecotools.Probe`'s counters, plus the
   index-call count from the transcripts the tokens pass already reads.
2. It writes `{p}:savings` whole, fenced on the dispatcher's lease, with an expiry of two periods
   (a new fenced writer in `bus/`, the ACL entry and `bus/testdata/acl-inventory.json` with it).
3. busmon reads it on the poll that already reads tokens for this page (`cmd/busmon/tokens_view.go:51`)
   and draws the block. busmon runs no command and reads no local file for it.

The dispatcher runs `rtk gain`, an installed binary named by the table, not repository code; it is
bounded like the quota readers. The figure is display only: rtk's counter file is writable by any process
of the person's user, so nothing may ever decide on it (no hold, no alert, no gate).

Guarantee and its limits: the block never shows a saving nobody measured. It depends on rtk's JSON
(`rtk gain -d -f json`, the `daily` rows); a changed or missing field yields no rtk line, tested
with a fake `rtk` on `PATH` that prints the old shape, a new shape, garbage, nothing, and hangs, and with
daily rows inside the window, all outside it, on its first and last day, and absent (a `summary` alone).

## 8. Questions for the person

Each is one decision; the first option is the recommendation.

**Q1. What does setup do about a missing tool?**
- **A (recommended): print the tool, its purpose and its URL; you install it.** Nothing runs on your behalf; no remote installer inside our installer.
- B: setup asks y/N per tool and runs the tool's own installer on yes. Faster, but our installer then executes three third-party install scripts.

**Q2. Which code index do the agents use here?**
- **A (recommended): codebase-memory only.** It is the one in use (3,886 calls by the reviewer). CodeGraph stays installed for your own sessions but is no longer named to agents; the dead `bootstrap --index` path is removed; you remove or scope the CodeGraph block in your global CLAUDE.md.
- B: CodeGraph only. Needs `codegraph init` here, an upgrade from 1.2.0, and the reviewer moved off codebase-memory.
- C: both, as today. Keeps the contradiction of F1.

**Q3. code-intel for coders and reviewers in agent-bus-monitor?**
- **A (recommended): try it on coder and coder2 for two weeks, then compare `agentbus economy`.** It is built and branch-exact; the shared index is not (F3).
- B: leave it off; coders keep reading files.

**Q4. The 34 GB of old indexes?**
- **A (recommended): `doctor tools` prints the removal command and you run it once; the daily check warns when orphans pass 20.**
- B: the sentinel removes orphan indexes itself in its daily review (a deletion by an agent, of derived data only).

**Q5. rtk and the deny rules (F5, §4.1).** rtk's hook turns `git push …` into `rtk git push …`, and the client matches our deny rules against the rewritten text: on your machine the push, commit and reset denies no longer match (branch protection still stops a push to the base).
- **A (recommended): the launch doubles each such deny with its `rtk` form (step T0, first, reviewed by security).**
- B: you exclude `git push`, `git commit` and `git reset` from rtk's rewriting in rtk's own configuration; nothing changes in agentbus, and the next machine has the same gap.
- C: accept it: the denies were never the barrier.

**Q6. Upgrades.** CodeGraph (if kept by Q2) and codebase-memory are behind; rtk's hook asks for `rtk init -g`.
- **A (recommended): you run the three commands `doctor tools` prints, once the first step is merged.**
- B: now, by hand, before any step.

## 9. Steps

Sized for one coder session each. `K` = `config/keys.go`, `D` = `cmd/agentbus/doctorcmd.go`,
`U` = `cmd/busmon/usage_overview.go` (the hot files master named).

| Step | Content | Spec section | Depends on |
|---|---|---|---|
| T0 | launch: each deny that rtk rewrites is also emitted with the `rtk ` prefix (Claude Code) | §4.1 | Q5 |
| T1 | `ecotools` package (table, `Probe`, fakes), the two settings, `agentbus doctor tools` | §5.1, §5.2 | Q2 |
| T2 | `economy.Class`: `mcp:<server>`, `(rtk)` | §5.2 | — |
| T3 | setup section, `agentbus update` line | §6.1 | T1, Q1 |
| T4 | health check `tool-versions`, the latest-release cache | §5.2 | T1 |
| T5 | `{p}:savings`: fenced writer, ACL, `savingsPass` | §7 | T1 |
| T6 | busmon "Savings" block | §7 | T5 |
| T7 | instructions: skill, roles, `AGENTS.md`, sentinel skill, onboarding topic; remove `bootstrap --index` and its test | §5.3, §6.2, F7 | T1, Q2 |
| T8 | (deferred, with the kernel fence) tools declared at launch | §5.4 | the fence |

File overlap (● writes):

| File | T0 | T1 | T2 | T3 | T4 | T5 | T6 | T7 |
|---|---|---|---|---|---|---|---|---|
| `config/keys.go` (K) | | ● | | | | | | |
| `cmd/agentbus/doctorcmd.go` (D) | | ● (one line) | | | | | | |
| `cmd/agentbus/doctortools.go` (new) | | ● | | | | | | |
| `ecotools/*` (new) | | ● | | | ● (`latest.go`, new file) | ● (`counters.go`, new file) | | |
| `economy/class.go`, `economy/codex.go` | | | ● | | | | | |
| `setup/finish.go`, `cmd/agentbus/setupcmd.go`, `update/run.go` | | | | ● | | | | |
| `health/health.go`, `internal/dispatchsvc/healthchecks.go` | | | | | ● | | | |
| `bus/savings.go` (new), `bus/acl.go`, `bus/testdata/acl-inventory.json` | | | | | | ● | | |
| `internal/dispatchsvc/healthchores.go` | | | | | | ● | | |
| `cmd/busmon/usage_overview.go` (U), `tokens_view.go`, `poll.go` | | | | | | | ● | |
| `skills/**`, `roles/*.md`, `AGENTS.md`, `scripts/bootstrap`, `tests/bootstrap_index_test.sh` | | | | | | | | ● |
| settings golden count (the test that counts registry entries) | | ● | | | | | | |
| `rolecfg/rtkdeny.go` (new), `rolecfg/launch.go` (one call where the denies are assembled, `:604-624`) | ● | | | | | | | |

Order and parallelism: **T0** first and alone in review (security reads it); **T1 ∥ T2** beside it (disjoint). Then **T3 ∥ T4 ∥ T5** (disjoint files; each adds
its own new file in `ecotools/`, none edits T1's). Then **T6** after T5, **T7** any time after T1.
`K` is written by T1 alone and `U` by T6 alone, so neither queues behind another step of this plan; both
still queue behind other plans' open PRs on those files (Chat v3 C3 holds the `keys.go` queue today):
T1 takes its turn there, T2 does not wait for it. `D` gets one line, in T1.

Tests each step owes (one per path into the rule):

- T0: per denying role, a rewritten push, commit and reset is denied; an allow list is unchanged byte for
  byte; Codex and kimi launches are unchanged; a deny whose command rtk does not rewrite is not doubled.
- T1: `Probe` with a fake `PATH` for each tool present, absent, hanging past 2 s, printing garbage; a
  settings file with and without each hook; `doctor tools` with and without a project.
- T2: each class through both readers (Claude, Codex); `rtk` after `cd … &&` and after an env prefix.
- T3: no `Warn` for a missing tool (the closing title stays "complete"); `tools.recommend=false`; no cache.
- T4: behind, current, no network, `updates.check` off, orphans at 20 and 21.
- T5: two writers (the fence), expiry, the fake-`rtk` shapes of §7, rtk absent.
- T6: block absent, rtk only, index only, both; rows on 1 of 7 days and none in the window; widths 99, 100, 150 (the page's breakpoints,
  `usage_overview.go:37-41`); the word "saved" never on the index line.
- T7: `agentbus mem check`; `git grep -i 'bootstrap --index\|index_preflight\|index-requested'` uncut,
  each remaining hit named as kept on purpose.

## 10. Out of scope

- Routing agents' API traffic through `rtk llm-proxy`: it would put a third-party process between every
  agent and its provider. Not proposed.
- Teaching rtk about `agentbus` output: context economy already shortens it at the source (`--brief`, caps).
- An rtk hook for Codex: rtk's own `init --agent` list was not checked for Codex; `doctor tools` reports
  "no hook" for it and the person decides upstream.
- Estimating what a code index saves. No tool measures it; this spec shows calls and stops there.
