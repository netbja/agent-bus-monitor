# Token-saving tools: which to keep (CodeGraph, codebase-memory-mcp, memory-graph), rtk — study and build plan

- **Request:** `tools-token-study`, master's directive `1797752743271-0` (the person's four-point brief)
  and its widening `1797755564054-0` (the person's reply `1797755487941-0`: which of CodeGraph,
  codebase-memory-mcp and memory-graph to keep, the simpler and lighter; token consumption; updates;
  real use per agent; how to exploit them better).
- **Revision 3.** It replaces r2 (`31f513b2f`). What changed: the comparison of the three tools and one
  recommendation (§1, §3.4, §3.5); use re-counted per agent with the method stated (§3.3); the set of
  commands rtk rewrites, re-probed, after foureyes' reject `dnpesvppbjcp` (F5, §4.1, T0); the questions
  cut from six to four (§8); the steps kept only for what the recommendation keeps (§9).
- **Revision 4.** It replaces r3 (`d1a8d08d9`). What changed: the person's decisions on r3's four
  questions and his scope changes (reply `1797769235060-0`, §8); the forge does not stop a push to the
  base, so the launch denies are the barrier (F5, §4.1); T0 doubles **ask** rules as well as denies
  (foureyes' reject `dnpjhheph3k8`: infra's `ansible-playbook` rule is an ask); the CodeGraph block of
  the global `CLAUDE.md` is the person's decision for his whole machine, not a consequence of this
  project's state (reviewer-codex's reject `dnpjhhf7vss1`); T5 and T6 deferred (§7, §9).
- **Base:** every `file:line` is read at `origin/dev` **`0507e5a14`** (2026-12-20). Every figure under
  "measured" comes from a command run on the person's machine on 2026-12-20; the command is named. A
  figure in tokens that no tool counted is marked **estimate** (bytes ÷ 4).
- **Status:** study, no production code. Section 8 holds the person's decisions; section 9 the steps.
- **Neighbours:** context economy (`2026-12-14-context-economy-design.md`, its `economy` package is the
  measuring tool used here), code-intel (`2026-11-26-code-intel-design.md`), guardrails
  (`2026-12-18-claude-bp-guardrails-plan.md` §2.4), kernel fence (`2026-12-05-kernel-fence-design.md`, not
  built), person memory (`2026-11-21-person-memory-design.md`).

## 1. Answers in short

**Decided by the person (§8): keep codebase-memory-mcp as the one code index of this project, keep rtk,
stop naming CodeGraph to this team's agents, and drop memory-graph.** The three tools the person names are not three candidates for one job:
CodeGraph and codebase-memory-mcp are code indexes (one is enough); memory-graph is a notebook for an
agent's own memories, a job agent-bus-monitor already does with its own code (§3.5).

| The person's point | Answer |
|---|---|
| Which to keep | **codebase-memory-mcp.** It is the only one of the three that works in this project today: one binary, no runtime, both clients reach it, this repository is indexed (§3.4). CodeGraph has no index here, is switched off for this project in Claude Code, and its Codex server points at another project. memory-graph cannot start (§3.2). |
| The simpler and lighter | To install: codebase-memory-mcp (one file) is simpler than CodeGraph (a bundled Node runtime plus an index to create in each repository). To run: both are light (about 11 MB and 30 MB a process). On disk codebase-memory-mcp is the heavy one, **34 GB**, almost all of it indexes of review copies that no longer exist; that is a cleaning to do, not a reason to change tool (F4). |
| Is memory-graph integrated in our code? | **No.** No line of it is in the repository and nothing depends on it. `personmem/` is our own Go code, written from ideas read in MemoryGraph (`personmem/topic.go:7-8`: "Ideas from MemoryGraph … no code from either"; the person-memory spec `:11`: "read for ideas"). So there is nothing of memory-graph to update inside agent-bus-monitor: `personmem` is kept current as the rest of the code is, by our PRs (§3.5). |
| Token consumption | Measured where a tool counts: rtk saved **18.4K tokens in 7 days** (its own counter, 214 commands, machine-wide). No code index counts a saving. What is measured for them is cost and use: the boot text each adds, and the bytes their answers put in context (§3.6). The CodeGraph block of the person's global `CLAUDE.md` (2,598 bytes) was read at every Claude boot of this team for a tool that is off in this project; whether it earns its place in his other projects is his call, not this study's (§8). |
| Are they really used, per agent | **By two agents.** reviewer-codex: 1,559 index calls in 7 days, all but 3 to codebase-memory-mcp. security: 6. Every other agent (coder, coder2, master, foureyes, architect, sentinel, docs): **0**, against 34,909 shell calls. memory-graph: 0 by anyone (§3.3). |
| Updates | rtk is current (1.4.0). codebase-memory-mcp is two versions behind (0.11.0, latest 0.13.0): `codebase-memory-mcp update`, run by the person. CodeGraph (1.2.0, latest 1.6.7) and memory-graph (0.12.4, latest 0.14.0) are not upgraded: the recommendation stops using them. From then on a daily check warns when a kept tool is behind (§5.2). |
| How to exploit them better | Four things, in order of effect: make the launch's deny and ask rules survive rtk's rewriting (T0, a security fix, shipped first and alone); one instruction instead of three that contradict each other, with a concrete replacement for `sed -n` (F1, F2, §5.3); clean the 34 GB (F4); measure index use per role so the next review of this question reads a table instead of transcripts (§5.2). |
| Setup and onboarding (first brief) | One table of the kept tools in Go, read by setup, `setup update`, `agentbus doctor tools`, a daily health check and onboarding. Setup prints, never installs (§5, §6). |
| Tokens saved in the usage view (first brief) | **Deferred by the person**: too much surface for the 18K tokens a week measured today. The design stays in §7 for the day it is wanted; `agentbus economy` per role (T2) is the measure built now. |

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
    **For this project two of them are switched off**: `jq '.projects["/data/projects/agent-bus-monitor"].disabledMcpServers' ~/.claude.json`
    gives `memorygraph`, `codegraph`. Every agent is launched from that directory, so a Claude agent
    of this team reaches one index, codebase-memory-mcp (r2 missed this).
  - Codex: MCP servers `codegraph` (started with `--path` of another project of the person's, so it
    answers for that code, not this repository) and `codebase-memory-mcp`; no rtk hook, no memorygraph.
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
| codebase-memory-mcp | 0.11.0 (installed 2026-10-13) | v0.13.0 (`DeusData/codebase-memory-mcp`, 2026-12-09) | `codebase-memory-mcp update` |
| CodeGraph | 1.2.0 (installed 2026-07-04) | v1.6.7 (`colbymchenry/codegraph`, 2026-11-30) | its installer |
| memory-graph | 0.12.4 (`memorygraphmcp-0.12.4.dist-info`; the command itself fails, §3.2) | v0.14.0 (`memory-graph/memory-graph`, 2026-08-27) | none: a Python package |

An upgrade of codebase-memory-mcp does not break the dispatcher's helper rule: it matches the process
name (`agentstate/clients/codex.toml:34`).

### 3.2 State

- **codebase-memory-mcp:** this repository is indexed (`codebase-memory-mcp cli index_status`: project
  `data-projects-agent-bus-monitor`, 35,935 nodes, 271,747 edges, `status: ready`, root
  `/data/projects/agent-bus-monitor`, indexed 2026-12-19 21:00 UTC). The root is the main checkout, on
  `dev`: it is not the tree of a coder's branch (F3). `du -sh ~/.cache/codebase-memory-mcp`: **34 GB**;
  r2 counted 326 indexed projects, most of them review copies (`abm-review-*`, `/tmp/review-*`) whose
  directory is gone. Cause: each review indexes its own copy (108 `index_repository` calls by
  reviewer-codex in 7 days, §3.3) and nothing ever removes an index.
- **CodeGraph:** `codegraph status` in the repository: "Not initialized". No `.codegraph/` directory.
  Switched off for this project in Claude Code (§2.1); in Codex its one server answers for another
  project. On the morning of 2026-12-20 the person's global `~/.claude/CLAUDE.md` told every Claude
  session, in a block of 2,598 bytes, to prefer `codegraph_*` tools; a Claude agent of this team has no
  such tool. The person has since removed the block (`wc -c ~/.claude/CLAUDE.md`: 9 bytes, the same day).
- **memory-graph:** `memorygraph --version` ends in `ModuleNotFoundError: No module named 'memorygraph'`.
  The package was installed in editable mode (`_memorygraphmcp.pth`) from
  `~/Tools/memory-graph/src`, a directory that no longer exists. So the MCP server named
  `memorygraph` in the person's Claude configuration cannot start, in any project. Its store
  (`~/.memorygraph/memory.db`, 4.8 MB) was last written on 2026-05-02. The clone in
  `/data/AI-Docs/memory-graph` is the upstream at `v0.14.0-4`, which has since become a TypeScript
  program on Bun (its README): a different program from the Python one once installed here.
- **rtk:** the hook rewrites plain, compound and piped commands (probe: `git status`,
  `cd <dir> && git status`, `git log … | cat` raised `rtk gain`'s command count by 3). `rtk gain -d`
  shows 11 days of sparse history and `rtk discover` says "measured data covers 2026-12-20 onward":
  the figure master quoted (15.2K tokens, 14.3%) is rtk's all-time total, machine-wide, over those 11
  days, and almost all of it is today's (`rtk gain -d -f json`: 2026-12-20 alone is 14,930 tokens saved
  on 160 commands). It is not a weekly figure and not a trend. An `rtk-proxy` process
  listens on `127.0.0.1:8080`; no agent's environment points an API base URL at it (`/proc/<pid>/environ`
  of the 8 running agents, names only), so the "LLM proxy" block of `rtk gain` is not our agents' traffic.

### 3.3 Use by the agents, 7 days (2026-12-13 12:45 to 2026-12-20 12:45)

**Claude agents.** 88 transcripts under `~/.claude/projects/-data-projects-agent-bus-monitor/` touched
in the window; each `tool_use` entry dated in the window is counted by tool name; a transcript's role
is the name its own `agentbus status <role> …` commands use most.

| Role | Bash | Read | Grep | codebase-memory-mcp | CodeGraph | memory-graph |
|---|---|---|---|---|---|---|
| coder | 12,594 | 26 | 0 | 0 | 0 | 0 |
| coder2 | 8,686 | 24 | 0 | 0 | 0 | 0 |
| master | 6,768 | 38 | 0 | 0 | 0 | 0 |
| foureyes | 4,221 | 28 | 0 | 0 | 0 | 0 |
| architect | 1,411 | 88 | 0 | 0 | 0 | 0 |
| security | 1,091 | 70 | 6 | 6 | 0 | 0 |
| sentinel | 89 | 3 | 0 | 0 | 0 | 0 |
| docs | 49 | 8 | 0 | 0 | 0 | 0 |
| **Total** | **34,909** | **285** | **6** | **6** | **0** | **0** |

r2 gave 46,092 Bash and 339 Read: it counted every entry of a transcript touched in the window,
older entries included. The index figure is the same in both counts: 6.

**reviewer-codex** (57 Codex sessions of this project). Codex runs tools from scripts (`exec`): 9,755
scripts, of which **1,329 (13.6%)** call an index. Call sites written in those scripts, by tool name:
codebase-memory-mcp **1,556** (`search_graph` 595, `get_code_snippet` 591, `search_code` 118,
`index_repository` 108, `index_status` 56, `trace_path` 45, others 43); CodeGraph **3**
(`codegraph_explore`, against the other project's index); memory-graph 0. A call site inside a loop
runs more than once, so these are lower bounds. r2's 3,886 could not be reproduced and is withdrawn.

**What carries context** (`agentbus economy --since 7d --top 30`, share of cache read): boot floor 28.8%,
then `Bash:sed` 4.4%, `Bash:cat` 2.0%, `Bash:git diff` 1.8%, `Bash:grep` 1.6%, `Bash:other` 1.6%, `mcp` 1.2%.
Source reads through the shell (`sed`, `cat`, `grep`, `rg`) total 8.7%: that is the share a code index
and rtk compete for. rtk's hook rewrites `cat <file>` (to `rtk read <file>`), `grep`, `rg`, `ls` and
`git`; it leaves `sed -n` alone (probe, §4.1), the largest of the four, and it does not handle
`agentbus` (26,430 commands in 30 days, context economy's subject, not this spec's).

### 3.4 The three tools compared

| | codebase-memory-mcp | CodeGraph | memory-graph |
|---|---|---|---|
| What it does | Code index: symbols, callers, call chains, source snippets, from a parsed graph. One store on the machine for every repository. | Code index, same job. One index inside each repository (`.codegraph/`), created by `codegraph init`. | Not a code index. A notebook: an agent stores notes (solution, error, pattern), links them, recalls them in a later session. |
| Program on disk | one binary, 286 MB, no runtime | 192 MB (`~/.codegraph/versions/v1.2.0`: a bundled Node runtime and the program) | a Python package; here its source directory is gone |
| Data on disk | **34 GB** (`~/.cache/codebase-memory-mcp`), mostly dead review copies | nothing here (no index) | 4.8 MB, last written 2026-05-02 |
| At run time (`ps`, resident memory) | 9 processes, one per agent session, 99 MB in all (largest 25 MB) | 2 processes for one Codex session, 54 MB | none: it cannot start |
| Language and install burden | one file to download, `install.sh`; updates itself (`codebase-memory-mcp update`) | TypeScript on Node, `install.sh`, then `codegraph init` in every repository and worktree to index | upstream is now TypeScript on Bun (`bun install && bun link`); the installed copy is the older Python one |
| How our agents reach it | MCP server, Claude Code and Codex, plus two Claude hooks (a boot reminder, context added to Grep/Glob) | Claude Code: off for this project. Codex: a server bound to another project. | Claude Code: off for this project, and broken. Codex: not configured. |
| Tools it declares (MCP `tools/list`) | 17 tools, 18,622 bytes of schema | 1 tool, 1,762 bytes (v1.2.0, in a directory with no index) | not measurable (cannot start) |
| Measured use, 7 days | 1,556 call sites (reviewer-codex), 6 calls (security) | 3 call sites, on another project's index | 0 |
| Update path | `codebase-memory-mcp update`; 2 versions behind | its installer; 4 minor versions behind | reinstall from upstream; a different program now |
| In agent-bus-monitor's code | named in the dispatcher's helper rule, a setting default, two skills, `AGENTS.md` (§2.2); no code of it | named in one helper rule and a dead bootstrap path (§2.2); no code of it | no code of it; ideas only (§3.5) |

Reading the table for "simpler and lighter": the two code indexes weigh about the same to run.
codebase-memory-mcp is simpler to install and to keep (one file, no per-repository step) and is the one
already in use. Its one real weight is the store, which is waste to clean (F4), not what the tool needs:
this repository's own index is one of 326.

### 3.5 Is memory-graph integrated in agent-bus-monitor?

No. What was checked, at `0507e5a14`:

- `git grep -il -E 'memory-graph|memorygraph|memory_graph' 0507e5a14`, uncut: two files, the
  person-memory spec and `personmem/topic.go`. No Go file imports it; `go.mod` requires no such module;
  no script, role or skill runs `memorygraph`.
- `personmem/topic.go:7-8`: "Ideas from MemoryGraph and memory-mcp-server-go (spec §3); no code from
  either." The spec says the
  same: `/data/AI-Docs/memory-graph` was "read for ideas" (`2026-11-21-person-memory-design.md:11`), and
  it lists what was left out (`:319`, MemoryGraph's `memory-save` prompt).
- `personmem/` is nine Go files of our own (store, topics, recall, sources, checks, and their tests),
  called by `agentbus mem person` (`cmd/agentbus/memperson.go:22`) and busmon's memory page
  (`cmd/busmon/memory_page.go`, `memory_actions.go`). It stores "one Markdown file per topic in a
  host-level git repository" (`personmem/topic.go:3-4`); it has no graph database and no MCP server.

So: the ideas are integrated, the tool is not. Nothing of memory-graph needs an update here.
`personmem` is kept current the way all our code is. What an agent would ask memory-graph for, this
project already answers with two things of its own: `docs/memory/` (the team's decisions and lessons,
reviewed and in Git) and `personmem` (the person's memory). A third, private, per-machine store of
agent notes would be a second reference that nobody reviews; the shared-memory decision keeps the
reference in reviewed Markdown and calls an agent's private memory a draft
(`docs/memory/decisions/2026-09-19-shared-memory.md:16-22`).

One debt found on the way: the person-memory spec promised a "short 'Ideas from' section crediting
MemoryGraph (MIT) and memory-mcp-server-go" in `README.md` (`:33`, `:287`).
`git grep -n -i -E 'memorygraph|memory-mcp-server-go|Ideas from' 0507e5a14 -- README.md` finds nothing.
T7 adds it.

### 3.6 Token consumption

Counted by a tool:

- **rtk, saved:** 18,412 tokens in the 7 days to 2026-12-20, 25.1% of the 73.2K tokens of the 214
  commands it handled (`rtk gain -d -f json`, the four daily rows in the window, machine-wide, §7).
  It handled 214 commands while the Claude agents ran 34,909: its counters only cover 4 of the 7 days,
  and most of them one day. The figure is real and small; a full week has not been measured yet.
- **Context per role:** `agentbus economy` (§3.3). A boot costs 62k to 68k tokens for a Claude role,
  16k for reviewer-codex.

Measured in bytes, tokens an **estimate** (bytes ÷ 4):

| What | Bytes | Estimate | When it is paid |
|---|---|---|---|
| CodeGraph block of the person's global `CLAUDE.md` (removed by the person on 2026-12-20) | 2,598 | ~650 tokens | every Claude boot on the machine; in this project, for a tool that is off |
| codebase-memory-mcp boot reminder (`cbm-session-reminder`) | 695 | ~175 tokens | every Claude boot, clear and compaction |
| codebase-memory-mcp tool names (Claude Code defers the schemas) | 234 | ~60 tokens | every Claude boot |
| codebase-memory-mcp schemas | 18,622 | ~4,650 tokens | only when an agent loads them (Claude Code); not measured for Codex |
| `RTK.md` | 453 | ~115 tokens | every Claude boot |
| reviewer-codex: output of its scripts that call the index | 3.99 MB of 32.64 MB (12.2%) | ~1.0M tokens | 7 days, 57 sessions |

Against a boot of 65k tokens, every boot line above is under 1.1%. The tools cost little to carry.

**Not measured, by anyone:** what a code index saves. Neither index has a counter (`--help` of both
lists none). The one comparison the data allows is weak: the index is in 13.6% of reviewer-codex's
scripts and 12.2% of their output, so an index call returns about as much text as a shell read; whether
it replaced several reads each time is not in the data. This spec claims no saving for a code index, and
§5.2 adds the measure that would let the question be answered later.

## 4. Findings

**F1. Three instruction sources name three different defaults.** The person's global CLAUDE.md says
CodeGraph, `AGENTS.md:100` says codebase-memory, the SessionStart hook says codebase-memory, and the
agent-bus skill says "either". An agent reads all of them at boot (they are part of the 28.8% boot floor)
and one of the tools named is switched off for this project (§2.1). Fix: the skill and `AGENTS.md` name
one index, the project's (§5.1). The global file is the person's and applies to all his projects: this
study measured one project and says nothing of the others (§8).

**F2. The Claude agents do not use a code index.** 6 calls in 7 days, all by security, against 34,909 shell calls (§3.3). What is
shown: the tools are configured and the instruction exists. What is not shown is the cause; two candidates,
neither proven: the index tools are deferred in Claude Code (their schema loads only after a tool search,
seen in this session's tool list), and the role text gives no concrete replacement for `sed -n`. Fix: a
concrete role line (§5.3) and a measure that tells whether it worked (§5.2), re-read after two weeks.

**F3. A shared index is the wrong tree for a coder.** A coder works in a worktree on its own branch; an
index built from another checkout answers for other code (the code-intel spec's own reason,
`2026-11-26-code-intel-design.md:65-66`). reviewer-codex gets correct answers only because it re-indexes
every review copy, which is what filled the store (F4). code-intel is branch-exact, built, and off
(`code_intel.enabled`, `config/keys.go:1025`). This spec does not turn it on and no longer asks: it is a
separate decision with its own spec, better taken once §5.2's measure exists (§10).

**F4. The codebase-memory store grows without bound.** 326 projects, 34 GB. Fix: `agentbus doctor tools`
reports the store's size and the count of indexes whose directory is gone, and prints the removal
command; nothing deletes on its own (§5.2). The person runs it once (§8).

**F5. rtk rewrites some denied and asked commands, and the launch rules match text.** Probe (the hook fed JSON
on stdin, nothing executed; mine and foureyes' agree, `dnpesvppbjcp`): `git push origin dev` comes back
as `updatedInput.command = "rtk git push origin dev"`, and `cd /x && git push --force origin main` as
`cd /x && rtk git push --force origin main`, with no permission decision. The set, probed on rtk 1.4.0:

| Rewritten (prefix `rtk `) | Not rewritten |
|---|---|
| `git push`, `git commit` (also `--amend`), `git -C x push`, `git status`, `git diff`, `curl`, `wget`, `go test`, `ansible-playbook a.yml`, `grep`, `rg`, `ls` | `git reset` (`--hard`, `HEAD~1`), `agentbus`, `busmon`, `env`, `printenv`, `terraform`, `tofu`, `redis-cli`, `ansible-galaxy`, `ansible-vault`, `sed -n` |

One rewrite changes the word instead of prefixing it: `cat f` becomes `rtk read f`.

The rules this reaches, at the base. Each rule's list (`deny`, `ask`, `allow`) is read by parsing
`roles.toml` (`tomllib`, every `tool_rules` table), not from its line number:

- **deny:** the push denies of every role that does not deliver, text rules of the form
  `Bash(git push *<base>)` (`rolecfg/pushdeny.go:42-70`); security's `Bash(git push*)`,
  `Bash(git commit*)`, `Bash(curl*)`, `Bash(wget*)` (`roles.toml:367-368`: with the last two, its
  network denies); concierge's `Bash(git push *)`, `Bash(git commit *)` (`roles.toml:397`). `git reset`
  is denied too (`roles.toml:367`) and is **not** rewritten. Of the 59 distinct `Bash(…)` deny patterns
  (each `*` replaced by a word): 6 come back prefixed (these six), 53 unchanged, none renamed.
- **ask:** infra's `Bash(ansible-playbook*)` (`roles.toml:485`, in the `ask` list opened at `:477`;
  r3 called it a deny, wrongly). Of the 31 distinct `Bash(…)` ask patterns, all infra's: this one comes
  back prefixed, 30 unchanged. Its comment says what is lost: "every ansible-playbook run (--check and
  --syntax-check included)" asks, and "An ask rule also refuses a bypassPermissions profile"
  (`roles.toml:474-476`). Rewritten, the run matches no ask and goes ahead unasked.
- **allow:** 12 of the 41 distinct `Bash(…)` allow patterns are rewritten (`git status`, `git diff`,
  `git log --oneline -20`…): those agents are asked where they were allowed, a cost, not a risk.

`pushdeny.go:15-20` says these rules "spare a wasted round; they are not the barrier", and that "the
forge's branch protection on the base (PRs required) is what stops a push". **That is not true of this
project today.** The person (reply `1797769235060-0`): on GitHub only force-push and branch deletion are
blocked on the base (his decision of 2026-12-19, the light version); a direct push to `dev` or `main` is
refused by the launch denies and by nothing else. So here the denies are the barrier, and a rewrite
that slips past them is a hole, not a wasted round. (No note of that decision is in `docs/memory/` at
`origin/dev` `74c9359cc`: `git grep -n -i -E 'force-push|branch protection' origin/dev -- docs/memory`
finds one unrelated line. T0 corrects the comment of `pushdeny.go`; master files the note.) The comment
also lists inputs the rules miss (a path to git, `sh -c`, an alias). The rtk rewrite differs from those
in one way: it is automatic, on every agent, with no intent to evade. Whether the client matches its rules against the
original or the rewritten command is settled in §4.1.

**F6. rtk shortens lines.** `git log --oneline` subjects are cut at rtk's `display.max_width = 120`
(`rtk config`), and a long listing is replaced by a count and a recall id. For a coder this is the
saving. A reviewer quoting a line as evidence must know it: `~/.claude/RTK.md` gives the escape
(`rtk bypass <cmd>`), but that file is the person's, not a role's. Fix: one sentence in the reviewer
roles (§5.3).

**F7. `scripts/bootstrap --index` is dead** (§2.2) and is the only place that would create a CodeGraph
index. It is removed (T7); `doctor tools` reports the index state in its place.

### 4.1 Rule matching against a rewritten command

The client's documentation (read 2026-12-20, `code.claude.com/docs/en/hooks` and `/permissions`) says:

- "Claude Code evaluates permission rules and a Bash command's auto-background eligibility against the
  input your hook returns, not the input Claude sent."
- Wrappers stripped before matching: "timeout, time, nice, nohup, and stdbuf, plus the shell builtins
  command and builtin, and zsh's noglob." `rtk` is not among them.
- "Deny and ask rules apply when any subcommand matches them", so the `cd … &&` form changes nothing.
- "a deny or ask rule covers the invocation Claude usually produces and isn't a security boundary around the program."

So, by the documented rules, on a machine with rtk's hook a Claude agent's `git push origin dev` is
evaluated as `rtk git push origin dev`, and `Bash(git push *dev)` does not match it; the same holds for
security's `curl` and `wget` denies and infra's `ansible-playbook` ask. This is read from
the documentation and from the hook's output; it was **not** probed live (a live probe is a push past a
deny, which this study does not run). Nothing behind the deny stops that push (F5). The same rewrite makes the read-only roles' exact allows (`Bash(git status)`,
`roles.toml:311-312`) stop matching: those agents are asked where they were allowed, a cost, not a risk.

Fix (step T0, §9): at launch, **every** `Bash(<pattern>)` **deny and ask** rule is emitted a second
time with the `rtk ` prefix, in its own list (`Bash(rtk git push *dev)` and `Bash(rtk curl*)` in deny,
`Bash(rtk ansible-playbook*)` in ask), for Claude Code only. No list of words is written into agentbus:
rtk's set changes with its version and with the arguments (F5), and a doubled rule for a command rtk
leaves alone matches nothing and costs one line. The doubling runs last, on the role's final rule set: after the launch has appended its own denies
(the configuration and cross-session denies and the guardrail denies, `rolecfg/launch.go:604-623`, then
the push denies), and before `settingsJSON` writes the three lists (`:804`), so a deny built at launch
is doubled like one read from `roles.toml`. A deny and an ask both narrow; neither grants, so the
step carries no grant table. **No allow rule is ever doubled or added for `rtk`**: `rtk err`,
`rtk test`, `rtk summary` and `rtk npx` run an arbitrary command, so an allow of `rtk …` would allow anything.

The guarantee and its limits. On a machine with rtk's hook, a command a role's deny or ask rule matched
before the rewrite is still denied or asked after it. It holds on one condition: the hook rewrites
such a command by prefixing `rtk ` and nothing else (probed on rtk 1.4.0 for the 59 deny and 31 ask
patterns, F5). It does not cover:

- a rewrite that renames the command, as `cat` → `rtk read` does. No deny or ask at the base starts
  with a word rtk renames. `agentbus doctor tools` (T1) feeds every `Bash` deny and ask of the
  project's roles through the installed hook and warns when one comes back in any other form than the
  prefix, so a new rtk or a new rule that breaks the condition is seen (test: a fake hook that renames,
  one that prefixes, one that prints nothing);
- a wrapper the agent types itself: `rtk err git push origin dev` is left alone by the hook (probe)
  and matches neither `Bash(git push*)` nor `Bash(rtk git push*)`. It is the same class as `sh -c`:
  a deliberate evasion, which a text rule does not stop;
- another rewriting hook than rtk's, and every input `pushdeny.go:15-20` already lists (a path to the
  program, `sh -c`, an alias): unchanged by this step, tested there;
- Codex and kimi: they have no rtk hook (§2.1), and their launches are unchanged (test).

Because nothing behind the denies stops a push here (F5), those limits are real exposure, not wasted
rounds. Closing them is not this step's job: it needs a barrier that does not match text (the forge's
"PRs required", or the kernel fence), and §8 records that the person chose the light protection.

Tests, one per path into the rule: for each role, the launch's rule set **denies** the rewritten form
of each command it denies in plain form (security: push, commit, curl, wget; concierge: push, commit;
every role that does not deliver: the push to its base) and **asks** on the rewritten form of each
command it asks on (infra: `ansible-playbook`, with and without `--check`). A deny the launch builds
(the push deny to the base, a `Bash` guardrail deny when the role is check-gated) has its twin: one test
per source of denies.

## 5. Design

### 5.1 One table, one probe (the module)

A new package `ecotools` owns everything agent-bus-monitor knows about these tools. Its interface is two
things:

- `Tools`: a table, one row per tool: name, executable, what it saves (one sentence), where to get it
  (URL), how to read its version, the public repository its latest release is read from, and whether it
  has a savings counter. Two rows today, rtk and codebase-memory-mcp (the decision of §8; CodeGraph is
  not a row). Another tool is one row.
- `Probe(ctx, env) []Status`: for each row, read-only: present or not, installed version, latest version
  from the daily cache (never the network itself), how it reaches each client (hook present in the
  person's client settings, MCP server configured), index state for the project (codebase-memory:
  indexed or not, store size, orphan count), and for rtk the counter.
  Every external command runs with a 2 s bound; an absent or failing binary yields "unknown", never an error.

Callers: setup (§6.1), `agentbus doctor tools` (§5.2), the health check (§5.2); later, if it is built,
the savings pass (§7).
None of them knows a tool's name. `Probe` reads the person's `~/.claude/settings.json` and
`~/.codex/config.toml` for hook and server names only; it never reads a credential file and never writes.

Searched for an existing table to extend: `rolecfg.Clients` lists clients that agentbus launches, with
resume fields a tool has no use for; `codeintel` pins binaries by SHA-256 in its own directory, the
opposite of "whatever the person installed". Neither fits; `ecotools` copies the shape of the first.

Settings (both in `config/keys.go`, one step):

| Name | Scope | Kind, default | Read by |
|---|---|---|---|
| `tools.code_index` | project | one of `codebase-memory`, `none`, empty; default empty (unset: the skill's generic line applies) | `ecotools` (which index to check), the skill line through `agentbus config get`, the sentinel's warm-up |
| `tools.recommend` | machine | Bool, default true | setup and `doctor tools`: false silences the "not installed" lines |

The latest-version fetch reuses `updates.check` (`config/keys.go:309`): one switch for every outbound
version check. No setting turns a tool on or off for an agent: today the person's client configuration
does that (§2.1), and agentbus does not edit it.

### 5.2 `agentbus doctor tools`, the health check, the measure

- **`agentbus doctor tools`** prints one block per tool: `ok`, `missing` or `outdated`, then how it
  reaches each client, then the project's index state, each with its remedy as a command the person can
  run. Two more lines come from this study: a server the person's client configuration names but that
  cannot start or is off for the project (today: `memorygraph`, `codegraph`), reported as "configured,
  not usable here", and the rule check of §4.1 (each `Bash` deny and ask through the installed rtk hook). It lives in a new file `cmd/agentbus/doctortools.go`; `doctorcmd.go` gains only the dispatch line.
  It is a sub-verb of `doctor`, which takes a project (`cmd/agentbus/main.go:738`): it always has one.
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
  • codebase-memory-mcp 0.11.0 (0.13.0 available): code index, shared by the agents
  Details and remedies: agentbus doctor tools
```

and, on a machine without it:

```
  • codebase-memory-mcp: not installed (optional): code index, shared by the agents
      https://github.com/DeusData/codebase-memory-mcp
  Details and remedies: agentbus doctor tools
```

- Every line is `OK` or `Info`: a missing optional tool never makes the install "complete with warnings".
- Setup prints, and stops there. It runs no installer and asks nothing: our installer does not execute a
  third party's install script. The "available" figure comes
  from the cache; a first install with no cache prints the installed version alone.
- `./setup.sh update` shows the same section because it re-runs the installer (§2.3).
  `agentbus update` prints one line after a successful update, beside `codeIntelPinsNotice`, only when
  the cache shows a tool behind: `tools: codebase-memory-mcp 0.11.0 → 0.13.0 available: agentbus doctor tools`.
- With `tools.recommend = false`, "not installed" lines are omitted; installed tools are still listed.

### 6.2 Onboarding: a `tooling` topic, two questions

Added to the topic list of `skills/agent-bus-onboard/SKILL.md:84-94`, asked in round 1 with `stack`,
only when `agentbus doctor tools` reports codebase-memory-mcp installed (when it is missing there is no
question; the wrap-up report lists it with its URL instead):

1. **A code index for this project?** Options: yes, codebase-memory-mcp, shared by the agents
   (recommended) / no, agents read files. Sets `tools.code_index`.
2. **Who keeps the index fresh.** Options: the sentinel's daily review (recommended) / on demand by
   whoever needs it. Recorded in the answers; the sentinel skill reads it. Asked only after a yes to 1.

rtk gets no onboarding question: it is machine-wide and belongs to the person's client configuration,
not to a project. Onboarding reports its state in the wrap-up. code-intel gets none either (§10).

The answers are the person's (`{p}:onboarding:answers`); the architect applies the setting with
`agentbus config set` only for the option the person chose, as onboarding does for every other answer.

## 7. The usage view: a "Savings" block (deferred)

**Deferred by the person** (reply `1797769235060-0`, point 3): "too much surface for the gain measured
today (18K tokens/week)". Steps T5 and T6 are not in this plan. The design below is kept as written,
for the day the measure of T2 shows it is worth building; it is not reviewed as a commitment.

Where: inside the Insights panel (`insightsPanel`, `cmd/busmon/usage_overview.go:563`), three lines at
its end; no new panel, no new key binding, no new page.

```
Savings · 7 days
  rtk            18.4K tok saved (25.1%) · 214 commands · 4 of 7 days   measured by rtk · this machine
  code index     1,562 calls · no saving counter                        codebase-memory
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

## 8. The person's decisions

r3 asked four questions. The person answered them and changed the scope (reply `1797769235060-0`,
2026-12-20; master's relay `1797769276621-0`). Nothing is left open.

| r3's question | Decided |
|---|---|
| Which code index do the agents use? | **codebase-memory-mcp only**, for this project. The skills name one index; the dead `bootstrap --index` path goes (T7). |
| memory-graph? | **Dropped.** The person runs `claude mcp remove memorygraph`. Nothing changes in agent-bus-monitor. |
| The 34 GB of old indexes? | **The person runs the removal command once**; the daily check warns when dead indexes pass 20 (T4). Until T1 prints the command, master gives it to him. |
| rtk and the launch rules? | **The launch doubles the rules (T0), first and alone**, as an independent security PR reviewed by security. |

His scope changes, and where the spec carries them:

1. **The forge does not stop a push to the base.** On GitHub only force-push and branch deletion are
   blocked (his decision of 2026-12-19, the light version). The launch denies are the barrier, so T0
   covers `rtk git push` and every rewritten denied or asked form (F5, §4.1).
2. **The person's own configuration is the person's.** He removes the CodeGraph block of his global
   `CLAUDE.md` and the `memorygraph` server himself, in parallel, waiting on no step. This study
   measured one project: that CodeGraph is off here is no finding about his other projects, and the
   spec recommends nothing for them. CodeGraph may stay installed; this team stops naming it.
3. **T1, T2, T3, T4, T7 are kept; T5 and T6 are deferred** (§7). T2 is the measure wanted.
4. **No native code graph and no native output compression in agent-bus-monitor.** Neither
   codebase-memory-mcp nor rtk is reimplemented. Code intelligence that follows a branch stays the job
   of code-intel (a language server per worktree).
5. **Two follow-ups, outside this spec** (§10): a short status report on code-intel, and the next
   study, boot context per role (request `boot-context-study`).

## 9. Steps

Sized for one coder session each. `K` = `config/keys.go`, `D` = `cmd/agentbus/doctorcmd.go`,
`U` = `cmd/busmon/usage_overview.go` (the hot files master named).

| Step | Content | Spec section | Depends on |
|---|---|---|---|
| T0 | launch: every `Bash` deny and ask rule is also emitted with the `rtk ` prefix, in its own list (Claude Code); the comment of `pushdeny.go` corrected (F5). **Its own PR, first, reviewed by security.** | §4.1 | — |
| T1 | `ecotools` package (table, `Probe`, fakes), the two settings, `agentbus doctor tools` with its two checks (unusable server, denies and asks through the hook) | §5.1, §5.2, §4.1 | — |
| T2 | `economy.Class`: `mcp:<server>`, `(rtk)` | §5.2 | — |
| T3 | setup section, `agentbus update` line | §6.1 | T1 |
| T4 | health check `tool-versions`, the latest-release cache | §5.2 | T1 |
| T5, T6 | (deferred by the person, §7) `{p}:savings` and busmon's "Savings" block | §7 | — |
| T7 | instructions: skill, roles, `AGENTS.md`, sentinel skill, onboarding topic; remove `bootstrap --index` and its test; the README's "Ideas from" credit (§3.5) | §5.3, §6.2, F7 | T1 |
| T8 | (deferred, with the kernel fence) tools declared at launch | §5.4 | the fence |

File overlap (● writes):

| File | T0 | T1 | T2 | T3 | T4 | T7 |
|---|---|---|---|---|---|---|
| `config/keys.go` (K) | | ● | | | | |
| `cmd/agentbus/doctorcmd.go` (D) | | ● (one line) | | | | |
| `cmd/agentbus/doctortools.go` (new) | | ● | | | | |
| `ecotools/*` (new) | | ● | | | ● (`latest.go`, new file) | |
| `economy/class.go`, `economy/codex.go` | | | ● | | | |
| `setup/finish.go`, `cmd/agentbus/setupcmd.go`, `update/run.go` | | | | ● | | |
| `health/health.go`, `internal/dispatchsvc/healthchecks.go` | | | | | ● | |
| `skills/**`, `roles/*.md`, `AGENTS.md`, `README.md`, `scripts/bootstrap`, `tests/bootstrap_index_test.sh` | | | | | | ● |
| settings golden count (the test that counts registry entries) | | ● | | | | |
| `rolecfg/rtkrules.go` (new), `rolecfg/launch.go` (one call where the rules are assembled, `:604-624`), `rolecfg/pushdeny.go` (its comment) | ● | | | | | |

Order and parallelism: **T0** first, alone, in its own PR, reviewed by security; nothing of this plan
waits for it and it waits for nothing. **T1 ∥ T2** (disjoint). Then **T3 ∥ T4** (disjoint files; T4
adds its own new file in `ecotools/` and does not edit T1's), and **T7** any time after T1.
`K` is written by T1 alone, so it does not queue behind another step of this plan; it still queues
behind other plans' open PRs on that file (Chat v3 C3 holds the `keys.go` queue today): T1 takes its
turn there, T2 does not wait for it. `D` gets one line, in T1. `U` is not written by this plan.

Tests each step owes (one per path into the rule):

- T0: the tests of §4.1 (deny: push, commit, `curl`, `wget` per denying role; ask: infra's
  `ansible-playbook`); every `Bash` deny and every `Bash` ask of the launch has its `rtk ` twin in the
  same list, and a rule that is not a `Bash` rule has none; every allow list is unchanged byte for
  byte, and no rule beginning `Bash(rtk ` appears in one; a role with no ask list gains none; Codex and
  kimi launches are unchanged.
- T1: `Probe` with a fake `PATH` for each tool present, absent, hanging past 2 s, printing garbage; a
  settings file with and without each hook; a server named
  but off for the project, and one whose command fails; the three fake hooks of §4.1, on a deny and on an ask.
- T2: each class through both readers (Claude, Codex); `rtk` after `cd … &&` and after an env prefix.
- T3: no `Warn` for a missing tool (the closing title stays "complete"); `tools.recommend=false`; no cache.
- T4: behind, current, no network, `updates.check` off, orphans at 20 and 21.
- T7: `agentbus mem check`; `git grep -i 'bootstrap --index\|index_preflight\|index-requested\|codegraph'`
  uncut, each remaining hit named as kept on purpose. One is kept by design: CodeGraph's helper rule
  (`agentstate/clients/codex.toml:41`). Codex's configuration is the person's and machine-wide, so a
  Codex agent here still starts that server (one runs under reviewer-codex today, §3.4), and without
  the rule the dispatcher would count it as the agent's background work.

## 10. Out of scope

- Turning code-intel on for coders (r2's Q3). It is the branch-exact answer to F3, with its own spec.
  The person asked for a short status report on it first (is a backend wired; what is left of the flow
  decided on 2026-12-13): a follow-up report to master, not part of this spec.
- Boot context per role (62k to 68k tokens for a Claude role, 16k for reviewer-codex): the next study,
  request `boot-context-study`.
- A code graph or an output condenser built into agent-bus-monitor (the person's point 4).
- A barrier against a direct push that does not match text (the forge's "PRs required", the kernel
  fence): the person chose the light branch protection; §4.1 states what that leaves open.
- Upgrading or repairing CodeGraph and memory-graph: the recommendation stops using both.
- Replacing `personmem` or `docs/memory/` with a graph store.

- Routing agents' API traffic through `rtk llm-proxy`: it would put a third-party process between every
  agent and its provider. Not proposed.
- Teaching rtk about `agentbus` output: context economy already shortens it at the source (`--brief`, caps).
- An rtk hook for Codex: rtk's own `init --agent` list was not checked for Codex; `doctor tools` reports
  "no hook" for it and the person decides upstream.
- Estimating what a code index saves. No tool measures it; this spec shows calls and stops there.
