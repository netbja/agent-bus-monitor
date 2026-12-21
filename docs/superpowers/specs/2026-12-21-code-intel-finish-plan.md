# Code-intel: finish Go with measurement, then plan Python, TypeScript and Rust (code-intel-finish)

- Status: **r2, study for master**. It proposes steps and asks the person three questions. It contains
  no code. r2 answers reviewer-codex's reject `1797818253117-0` of r1 (`85a60de4a`). G3 counts in its
  own key, `{p}:ciuse`, with a retention rule, not in `{p}:helpers`, whose writer (`helperOf`)
  would drop the counts and whose exit record replaces them. G3 is not SG D6 and supplies no trial
  numbers (§1). foureyes's nits on its r1 approval: the prune beside `helperBeat`'s write (r3 replaces it with the
  day keys' expiry); subfolder names dropped from P1-P3; L2 names busmon's
  `{p}:helpers` reader. r3 answers reviewer-codex's reject `1797819834726-0` of r2 (`44f967115`): the
  daemon's placement, read in gopls v0.24.0's source (the first forwarder's cgroup), and why that
  rules it out by default; M7 confirms it on this host (G5, M7). After foureyes's reject of r3
  (`5bbb73069`): M7's forwarders use `-remote=auto;<id>`, since `unix;<path>` never starts a daemon;
  the 2 000-field cap and the increment are one Lua `EVAL`. Master's ask: M7 measures the auto-start mode only; the manual
  `-listen` daemon is named as G6, later. After reviewer-codex's reject of r3b (`86455181b`): G3
  runs after G2, and L2 after L1, since each pair edits `cmd/agentbus/codeintelcmd.go`; the order
  claims no parallel step. The counts
  live in one day key each, `{p}:ciuse:<day>`, which expires at 45 days by Redis, with no relay
  needed (G3). foureyes's r2 nit, registering the key in `bus/keykinds.go`, is in G3's files.
- Date: 2026-12-21. Author: architect. Base: origin/dev **`0ca22c300`**. Every file:line below was read
  at that sha. Host facts were read on this host on the same day.
- Source: master's directive `1797808677599-0`, carrying Bernard's note: "finish code-intel for gopls
  with measurement, and wire (planned) the other projects/languages (pyright,
  typescript-language-server, rust-analyzer per code-intel-design 2026-11-26 section on backends);
  propose steps, no code."
- References:
  - `2026-11-26-code-intel-design.md` ("CI§n"): §3 backends, §3.1 the LSP client, §11 steps.
  - `2026-12-13-code-intel-suggest-design.md` ("SG§n").
- **Paths:** a bare file name is under `codeintel/`. A file in another package carries its path.

## 0. Where it stands

| CI§11 step | State at `0ca22c300` | Evidence |
|---|---|---|
| 0 facts check | tool names done (r11); **the gopls daemon (`-remote=auto`) RSS measurement was never made** | CI§11 lists it. `git grep -n 'remote=auto' 0ca22c300 -- '*.md'` finds only the spec line. PRs #833, #987, #989, #993 and #1001 do not mention it |
| 1a-1i the relay, LSP client, rename | built. The gopls entry is `Protocol: lsp`, argv `gopls`; `rename` is listed for coders | `tools.go:34`, `backend.go:63`, `relay.go:119`, `:127-139`. Tests: `TestLSP*` in `lsp_test.go:128-588`, `TestRenameEdit*` in `rename_test.go:113-284` |
| the real-gopls test | **skips on this host**. It looks up `gopls` on `PATH`, but the pinned copy is not on `PATH` | `lsp_test.go:623-626`. The pinned copy is `~/.local/share/agentbus/code-intel/1/bin/gopls`, v0.24.0. `command -v gopls` finds nothing |
| 2 launcher and settings | the launcher is built (Claude `--mcp-config`, Codex `-c mcp_servers…`, preflight). **The live check per client is owed** | `rolecfg/codeintel.go:21-99`, `rolecfg/launch.go:325-361`, `:431`. #989's approval says the live check is owed, and SG§2 repeats it |
| 3, 3b install, the agent's ask | built, **Go only** (`method "go"`; any other method is refused) | `pins.go:115-116`, `pins.toml` (version "1", gopls v0.24.0, four checksums) |
| 4 busmon | built | #1018, #1027, #1261 |
| 5 non-Go servers | **not started**: no entry, no pin | `git grep -n -E 'pyright\|typescript-language\|rust-analyzer' 0ca22c300 -- codeintel rolecfg cmd/agentbus config` finds nothing |
| live state | **off**: `code_intel.enabled` is false by default and was never set; no relay is running | `agentbus config --project agent-bus-monitor`, `pgrep -af 'code-intel'` |

Stale text left by 1i:
- the `gopls mcp` help example, `cmd/agentbus/commands.go:1095`;
- "code_intel.servers waits for step 1i", `config/keys.go:1038`, and the test that asserts the key
  is absent, `config/codeintel_test.go:67-68`;
- `docs/operator-notes.d/code-intel-2.md:14`.

**What is measured today.**
- `{p}:helpers` records each backend (worktree, server, pid, started), the memory mode and why a
  start was refused (`bus/helpers.go:17-70`, written by `poolstate.go`).
- A backend's RSS is read by the memory guard and then dropped (`memory.go:91-187`).
- Nothing counts calls, latency, answers or refusals per tool (`git grep -n -i -E
  'latency|counter|calls' 0ca22c300 -- codeintel cmd/agentbus/codeintelcmd.go`: no such field).
- Of SG§7's items, only `code-intel-help-text`, `reject-finding` and part of `suggest-settings`
  are built. `suggest-score`, `suggest-signals`, `suggest-card` and `suggest-trial` are absent.

So "finish Go" means three things. Run it once for real here (the owed live check). Measure what it
costs and what it answers (nothing records that). Make the decision CI§11 step 0 left to the numbers
(the daemon).

## 1. Finish Go: steps G1-G5

| Step | What | Files | Size | Risky | Who |
|---|---|---|---|---|---|
| **G1** cleanup | The real-gopls test finds the pinned binary (`ServersAt`'s directory, `cmd/agentbus/codeintelcmd.go:357-362`) before `PATH`, so it runs wherever `code-intel install` ran. Remove the stale texts above. `code_intel.servers` is dropped from the comment, not built: the server table is code, so a version bump is a reviewed PR (§2 L1) | `lsp_test.go`, `cmd/agentbus/commands.go`, `config/keys.go` (comment), `config/codeintel_test.go`, the fragment | S | **yes** (`config/**`) | coder; no spec |
| **G2** measurement harness | `agentbus code-intel bench --project <p> <worktree>...`, run by a person or master, never by the dispatcher. It drives the relay over its own MCP stdio, as an agent would, and prints one JSON report (M1-M6 below). Nothing is stored. A test fakes the relay's backend and checks the report's fields | `cmd/agentbus/codeintelcmd.go` (subcommand), new `bench.go`, tests | M | no | coder, on G1 |
| **G3** call counters | The relay counts each call, at its end, by `HINCRBY` into **new day keys**, `{p}:ciuse:<day>` (retention below): one field per `<agent>\|<tool>\|<outcome>`, where the outcome is `answered`, `no-symbol` or `refused:<reason>`. Two more fields per agent and tool hold the latency: `ms` (the sum) and `lat:<bucket>` counts (< 100 ms, < 500 ms, < 2 s, ≥ 2 s). p50 and p95 are read from the buckets. The fields follow `{p}:tokens`' pattern (`<day>\|<agent>\|<provider>`, `bus/tokens.go:22`), with the day moved into the key name, and they are counters, not a record replaced whole. **Retention, enforced by Redis, not by a live relay:** the counters are kept in **one hash per day**, `{p}:ciuse:<day>`, with fields `<agent>\|<tool>\|<outcome>`. The first increment of a day sets `EXPIRE` 45 days (the 14-day trial, then 30 to look, SG D10), with the increment, in one atomic step (`EXPIRE … NX`, inside the Lua script below). Probed on a throwaway Redis 7.2.4 (the broker is `redis:8`; `NX` exists since 7.0): in two `MULTI` blocks of `HINCRBY` + `EXPIRE k 3888000 NX`, the first `EXPIRE` returns 1 and the second 0, and the TTL stays 3 888 000. A day's counts disappear at 45 days whether or not any relay is still running, and nothing needs to prune. A day key is capped at 2 000 fields: past it, the call is counted under `other`. The cap is checked in the same atomic step as the increment, so the whole increment is one Lua `EVAL`: `HLEN`, then `HINCRBY` of the field or of `other`, then `EXPIRE … NX`. A plain `MULTI` cannot branch on `HLEN`. Agents' ACL allows `EVAL`, `HINCRBY` and `EXPIRE` (foureyes, on r3). The reader computes the day keys it wants from the date, so it needs no `SCAN`. It does **not** go through `{p}:helpers`. That record is one JSON per agent, replaced at each write and rewritten `off` when the relay exits (`WriteHelper`, `bus/helpers.go:133`). The live relay also builds it through `helperOf` (`cmd/agentbus/codeintelcmd.go:236-248`), which copies only state, memory, reason, error and backends. Counts kept there would be dropped, or lost at each exit. Readers: `agentbus code-intel usage [--json] [--days n]`, and later busmon's code-intel page. The relay runs as the agent's ACL user, so the key is written by agents: G3 names the ACL rule that grants it, with a test. The counts are evidence, not proof (any agent could inflate them), and no decision or button depends on them | `relay.go` (count at each call's end), `bus/` (new `ciuse.go`: the day key, the increment with its expiry, the read; the ACL line; the day keys registered in `bus/keykinds.go` as `ciuse:*`, `KeyRuntime`, beside `tokens`, `:102`), `cmd/agentbus/codeintelcmd.go` (`usage`) | M | **yes** (`bus/**`) | coder, after G2 (both register a subcommand in `cmd/agentbus/codeintelcmd.go`) |
| **G4** the live check (owed, CI§11 step 2) | (1) The person sets `code_intel.enabled = true` for agent-bus-monitor (§3 Q3). (2) Master relaunches a coder and a reviewer on each client. (3) Each lists its tools: `rename` for the coder, none for the reviewer. (4) The coder runs `definition`, `references`, `callers` and `implementations`, then a `rename` whose `git diff` it shows. Recorded in a PR comment or the plan item | none | — | — | master + the person |
| **G5** measure, then decide | Master runs G2 on this repository: M1-M6, then the daemon comparison (M7). The numbers go in a memory note, `docs/memory/journal/…-code-intel-gopls-numbers.md`, and decide two things: the `backend_memory` default (2G today, `config/keys.go:1050`), and whether the daemon is used (CI§11 step 0: "Decide from the numbers"). Default to no daemon. In gopls v0.24.0 (read in the module cache, `golang.org/x/tools/gopls@v0.24.0/internal/lsprpc/`), a `-remote=auto` forwarder that finds no daemon starts one itself: `dialer.go:92` → `runRemote` (`autostart_default.go:18-24`, plain `cmd.Start()`, never waited), with only `Setsid` set (`daemonizePosix`, `autostart_posix.go:28-32`). A forked child stays in its parent's cgroup, and `setsid` changes the session, not the cgroup (cgroups(7)). So the daemon lands in **the first forwarder's cgroup**, the one agent's backend sub-cgroup that started it. Its socket is one per user and gopls build: `$XDG_RUNTIME_DIR/gopls-<buildid hash>-daemon.<USER>` (`autoNetworkAddressPosix`, `autostart_posix.go:36-61`). Every agent's forwarder therefore joins it, since all agents run as the person's uid. Consequences: (a) all agents' gopls memory is charged to the first agent's budget (CI§6); (b) CI§5's whole-cgroup kill of that backend, at its idle stop, LRU or the relay's exit, ends the daemon under every other agent. On macOS (soft mode, no cgroup) it is simply unaccounted. M7 confirms the placement on this host. Only a measured saving above half the per-backend RSS reopens it, as a spec change that gives the daemon its own cgroup, a starter and an owner | `docs/memory/journal/` (G5's note); `config/keys.go` only if the default changes | S | `config/**` if changed | master, after G2 and G4 |

**The measurements (G2's report), per worktree:**

| # | Measure | How |
|---|---|---|
| M1 | cold start: time from the first call to its answer | first `symbols` call on a fresh relay |
| M2 | RSS after the initial load, and its peak | the backend's cgroup `memory.current` / `memory.peak` in a hard mode; `/proc/<pid>/status` VmRSS/VmHWM in soft mode |
| M3 | latency p50/p95 per tool, warm | 20 calls each of `definition`, `references`, `callers`, `implementations` and `symbols`, on a fixed list of symbols, chosen from the repository's exported names by a seeded draw |
| M4 | answer counts | locations per `references` call, and the share of calls with `more` (the 200 cap, CI§3.1) |
| M5 | rename | a dry rename on a scratch copy of the worktree: files touched and time, then the copy is deleted |
| M6 | cost after a HEAD change | the latency of the first call after `git checkout` of another commit (`didChangeWatchedFiles`, CI§3.1) |
| M7 | the daemon | two worktrees, each with its own gopls, against two forwarders through `gopls -remote=auto`, each forwarder started as a relay backend would be (its own sub-cgroup in a hard mode). It records the total RSS (the daemon's included), M3, **and the daemon's placement**: its parent, `/proc/<pid>/cgroup`, and whether it survives the first forwarder's cgroup kill. The forwarders take `-remote=auto;<id>`, with `<id>` unique to the run and `XDG_RUNTIME_DIR` set to a scratch directory. Only the `auto` network starts a daemon: `ParseAddr` (`lsprpc.go:589-598`) makes `unix;<path>` a plain `unix` address, so `isAuto` stays false (`dialer.go:37`) and the start branch (`dialer.go:76`) never runs. The daemon's socket is then `$XDG_RUNTIME_DIR/gopls-<hash>-daemon.<USER>-<id>` (`autostart_posix.go:36-61`). The bench refuses to start if that path exists, because the dialer removes an existing socket at that path before it starts a daemon (`dialer.go:77-88`). It kills the daemon after the run. **M7 answers one question:** where an auto-started daemon lives, and what it costs. The only mode it runs is `-remote=auto;<id>`. A daemon managed by hand (`gopls -listen=unix;<path>` started separately, with forwarders on `-remote=unix;<path>`) is a different design: its own cgroup, starter and owner. It is not measured here. It is named as **G6, later and only if G5 reopens the daemon**: the spec change that gives the daemon an owner first measures that mode the same way |

G2 and G3 measure two things: G2 what code-intel costs (once, on demand), G3 how agents use it (all
the time). Neither changes behaviour. **G3 is not SG's D6.** D6 counts the agents' own `grep` and
`read` tool calls in the token pass (`TokenRow`), which is the trial's "grep and read per task"
(SG D10). G3 counts calls to the relay's tools. The two answer different questions: is code-intel
used (G3), and does the agent then grep and read less (D6). G3 supplies none of SG D10's `before`
or `after` numbers. The trial card may show G3's count beside them, as a separate line.

## 2. The other languages (CI§11 step 5): steps L0-L5

**Which projects need which server.** Files tracked per language in the three other projects on this host (named P1-P3 here; master knows which is which), from `git ls-files`
in each checkout, read-only:

| Project | Marker files (depth ≤ 3) | Tracked files |
|---|---|---|
| P1 | `package.json` at the root and in subfolders; a `pyproject.toml` and a `Cargo.toml` in subfolders | 175 `.ts` |
| P2 | `pyproject.toml` at the root; a `package.json` in a subfolder | 313 `.py`, 87 `.ts` |
| P3 | `Cargo.toml` and `package.json` at the root and in subfolders | 451 `.rs`, 307 `.py`, 240 `.tsx`, 71 `.ts`, 39 `.js` |

These counts justify an order. They are not a reason to switch code-intel on in another project:
that is each project's own decision (`code_intel.enabled` is per project, `config/keys.go:1040`).

**The design gap these projects expose.** A worktree gets one backend: `serverFor`
(`backend.go:156-165`) takes the first server whose marker file is **at the worktree's root**.
- In project P2, every `.ts` file goes to pyright, which does not read TypeScript.
- In project P1, the Rust and Python subfolders are never served.
- In project P3, whichever of `Cargo.toml` and `package.json` comes first in the table wins for the
  whole tree.

The three non-Go servers make sense in these projects only if this rule changes. That is L2, and
§3 Q1 asks the person.

| Step | What | Size | Risky | Depends on |
|---|---|---|---|---|
| **L0** facts check, no code | One line each, probed on a scratch install:<br>- the argv (`pyright-langserver --stdio`, `typescript-language-server --stdio`, `rust-analyzer`);<br>- which of CI§3.1's methods each answers (`textDocument/definition`, `references`, `prepareCallHierarchy` and `incomingCalls`, `implementation`, `rename`, `workspace/symbol`);<br>- whether each runs project code (below);<br>- what each needs at runtime;<br>- M1/M2 on the largest tree of its language here. A fact that does not hold comes back to the architect | S | no | none |
| **L1** install methods | `pins.toml` gains two methods beside `go`:<br>- `npm`: `package@version`, the registry's `integrity` (sha512) checked, installed into the versioned directory with `npm ci --ignore-scripts` from a lockfile committed beside `pins.toml`;<br>- `asset`: a URL and one SHA-256 per platform, gunzipped (rust-analyzer's release assets are `.gz` per target: `rust-analyzer-x86_64-unknown-linux-gnu.gz` and the darwin/aarch64 ones, release `2026-12-14`).<br>The node runtime is §3 Q2. Tests stub `npm` and the network, as step 3 did: nothing without yes, a mismatch installs nothing, a same-named binary on `PATH` is ignored | M | no (`codeintel/**`, `cmd/agentbus/codeintelcmd.go`) | L0 |
| **L2** routing by language | A path's server is chosen by its **extension**. Its root is the nearest directory between the file and its worktree that holds that server's marker. The backend key becomes (worktree, server, root), and CI§4's worktree resolution is unchanged. `max_backends` (2) and `backend_memory` still bound an agent: a third backend stops the least-recently-used one, as today (CI§5). A path with no server answers as today ("no backend for this file: use grep"). Tests: a polyglot fake tree (root `pyproject.toml`, `web/package.json`, `engine/Cargo.toml`); each file reaches its own fake server; the LRU limit across languages. Files: `backend.go` (`serverFor`, the key), `bus/helpers.go` (each `HelperBackend` gains its `root`, additive), `cmd/agentbus/codeintelcmd.go` (`helperOf` copies it), and busmon's reader of `{p}:helpers` (`cmd/busmon/codeintel_cell.go:72`, `:111`), which then shows two backends of one worktree as two rows. `bus/**` makes it risky | M | **yes** (`bus/**`) | L0, L1 (same file); §3 Q1 |
| **L3** pyright | Entry `pyright-langserver --stdio`, markers `pyproject.toml`, `setup.py`, `setup.cfg`, `requirements.txt`, `pyrightconfig.json`; extensions `.py`, `.pyi`. Pin and checksum. One integration test that skips when it is not installed (pinned directory first, G1's rule) | S-M | no | L1, L2 |
| **L4** typescript-language-server | Entry `typescript-language-server --stdio`, markers `tsconfig.json`, `jsconfig.json`, `package.json`; extensions `.ts`, `.tsx`, `.js`, `.jsx`, `.mts`, `.cts`. It needs a TypeScript (`tsserver`): the pinned one, passed as `tsserver.path` in `initializationOptions`, never the project's `node_modules` (which would run project code). Version 6.1.0 needs node ≥ 22.22.2 (`npm view typescript-language-server engines`); TypeScript is 7.1.2 today | M | no | L1, L2 |
| **L5** rust-analyzer | Entry `rust-analyzer`, marker `Cargo.toml`, extension `.rs`, from the `asset` method. **It runs project code by default:** build scripts (`build.rs`) and proc macros, through `cargo check` and `cargo metadata`. The relay starts it with `cargo.buildScripts.enable: false`, `procMacro.enable: false` and `checkOnSave: false` in `initializationOptions`; L0 checks those names at the pinned version. Answers on macro-heavy code are then partial, and the answer says so. It needs `cargo` and a toolchain on the host (present here: `/usr/bin/cargo`), which the relay does not install | M | no | L1, L2 |

**What each server may run, beside the relay's allowlist (CI§3, §7).** The relay sends only the LSP
methods it lists, and answers `workspace/applyEdit` with `applied: false`. But a server runs code at
start-up, before any method:
- pyright analyses statically and runs nothing from the project [inferred; L0 checks];
- tsserver can load plugins named in `tsconfig.json` from `node_modules` [inferred; L0 checks, and
  L4 turns plugins off];
- rust-analyzer runs `build.rs` and proc macros unless they are turned off (L5).

Each server entry states what it disables, and its integration test checks that a `build.rs` (or a
tsconfig plugin) that writes a file has not written it.

**Order, in series: G1, G2, G3, then G4 and G5. L0 can start at any time. Then L1, L2, and L3, L4,
L5 one at a time.** G2 and G3 both edit `cmd/agentbus/codeintelcmd.go` (a subcommand each). L1
(install) and L2 (`helperOf`) also both edit it. L3-L5 each edit `tools.go`'s table. G4 (the live
check) needs no code and can run as soon as the person has turned code-intel on (§3 Q3), alongside
any step.
The order of L3-L5 is the person's (§3 Q1's answer and the projects they plan to work on). By file
count the order is Python, TypeScript, then Rust. Rust is also the one that needs the most
guarding.

## 3. Questions for the person (through master, in French)

1. **Several languages in one project.** Today one language server serves a whole worktree, chosen
   by a file at its root. project P2 (Python, with TypeScript in a subfolder), project P1
   (TypeScript, Rust and Python in subfolders) and project P3 (Rust, Python and TypeScript) would
   each get one language only.
   - **A (recommended):** one server per language, chosen by each file's extension, still capped at
     2 per agent. The least recently used one stops when a third language is needed.
   - **B:** keep one server per worktree (the root's language). Simpler, but most of these projects'
     files get no help.
2. **Node for pyright and typescript-language-server.** Both run on node. This host has node 24
   through nvm, in the person's home directory.
   - **A (recommended):** pin node like the servers: an official tarball with its SHA-256, in
     code-intel's versioned directory. The relay never uses a node from `PATH`.
   - **B:** use the host's node and check its version at start-up. Nothing more to download, but it
     changes when nvm changes.
3. **Turn code-intel on here, for the live check and a 14-day trial.** It is built but has never run
   on this project (`code_intel.enabled` is off). The live check owed since 2026-12-12 needs it on.
   - **A (recommended):** turn it on for agent-bus-monitor now, yourself, in busmon's settings
     (Shift+C). `agentbus config set` refuses this setting, since it is yours alone
     (`config/write.go:108-110`). Master runs the live check and the measurement. The call counters (G3), once merged, show whether agents use it.
   - **B:** wait until G2 and G3 are merged, then turn it on.

## 4. Not in this plan

- `code_intel.servers` (a person's override of the table). The table stays code, reviewed per
  version (G1).
- Suggesting code-intel to other projects (SG's card). It waits for SG§7 and for at least one
  non-Go server, and SG§8 already says so.
- A host-wide language server daemon, unless G5's numbers reopen it (G5).
