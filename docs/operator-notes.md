# Operator notes

The "Things that bite" section of [CLAUDE.md](../CLAUDE.md), moved here unchanged on 2026-11-06
(claude-md-split). The architecture is in [architecture.md](architecture.md). This file is
assembled at each release from [operator-notes.d/](operator-notes.d/) (`agentbus mem notes`): a
change adds its own fragment there, never an edit here; the newest notes are in the fragments.

### Things that bite

- **The conductor is the only process that runs repository code, and the only writer of mission
  state.** `agentbus missions` runs the missions' test commands (arbitrary code from agents' commits,
  as any CI does) and every write to `{p}:change:*`/`{p}:missions:*` goes through a fenced rule in
  `bus/conductorkeys.go`; the CLI (`agentbus mission load|retry|reassign|skip|abort`) only queues operations on
  `{p}:missionops` and waits for the conductor's answer. Never add an unfenced mission write, and
  never let the dispatcher run code. The conductor writes only to `change/<change>` (validated at
  load) and never pushes or touches `main`.
- **The role scripts run `agentbus roles`, not Python.** `scripts/lib/roles.sh`, `agent-launch`,
  `link-role-skills.sh` and `bootstrap`'s template call `${AGENTBUS_BIN:-$REPO/agentbus} roles …`
  (package `rolecfg/`: manifest, launch, skills, template — the port of the removed
  `role_config.py`; its block in `main()` sits above the project-required exit, like `mem`). The
  repo binary must be built first (`./setup.sh install`); `tests/run.sh` and `tests/lib.sh` build one.
  `agent-launch` `exec`s `agentbus`, which binds and then `syscall.Exec`s the client: the pid
  never changes, which is what `bind` relies on. Outputs are kept byte-identical to the Python
  (dry runs, adapter spec JSON via `pyJSON`, template); `tests/roles_scripts_test.sh` covers the
  scripts end to end.
  `coder2` (role-coder2, the person 2026-11-08) is a pop role, `agent-spawn coder2 <p>`: coder's
  profile, skills and deny on `deliver`, held equal by `rolecfg/coder2_test.go`; `roles/coder2.md`
  adds the rules for two implementers (its own worktree per task from `origin/main`, never the
  shared tree, never a package another task has in flight: read the board, the requests and the
  worktrees first). Nothing new enforces the split: the board's claim refuses a task another owner
  holds and only a request's target accepts it (`bus/twocoders_test.go` names both coders,
  concurrent claims included). `roles reviewers` still reads coder's provider: coder2 shares it.
  Specialist roles (spec `docs/superpowers/specs/2026-10-21-specialist-roles-design.md`):
  `roles.toml` is schema 2 since then (profiles; `rolecfg/migration_test.go` keeps every launch
  equal to the last schema-1 manifest, `rolecfg/testdata/roles.v1.toml`);
  `examples/roles.specialists.toml` holds six pop roles with prompts in `roles/`. Verbs:
  `roles reviewers` (models of other providers than coder's that can review; never the author's
  own maker served elsewhere), `roles skill-users <skill>...` (whom to tell when skills change),
  `roles draft <role> --task …` (an inert draft in `.agent-bus/drafts`, skills from the launcher's
  roots, least privileged) and `roles adopt <role> --ask <id>` (needs the project's bus, like
  `doctor`: only after an `adopt` answer not given by the asker; appends to the manifest after
  checking it loads, never overwrites a prompt). `infra` is a pop role (Ansible, Terraform/OpenTofu,
  IT automation), adopted (#187) from the reviewed draft `examples/drafts/infra/` with `roles adopt infra
  --ask <id> --from examples/drafts`: manual profile, approval person; allowed only exact syntax/lint invocations, no wildcard
  (`terraform|tofu fmt -check [-recursive]`, `validate`, `tflint [--recursive]`, `ansible-lint
  --offline`, `yamllint .`); everything else prompts in the pane, and asked as well: what evaluates
  providers or data sources, touches a target or downloads (`plan`, `init`, `refresh`, `get`, `test`, `ansible-playbook --check`/`--diff`,
  ad-hoc `ansible`, `ansible-pull`, `ansible-galaxy`, `tflint --init`) and every change (apply,
  destroy, import, taint, state surgery, force-unlock, workspace) and every `ansible-playbook` run,
  one `terraform *<verb>*` pattern per tool
  so `-chdir=` forms match; denied: state, plan
  and tfvars files, vault passwords, cloud credentials, `output`/`show`/`console`/`state pull|show`,
  `env` (`rolecfg/infra_test.go`, a command table per class; it also holds the manifest to the
  draft's entry byte for byte and `roles/infra.md` to the draft's prompt). A role popped only through
  the person (deploy, infra) is an ask in master's rules; `TestShippedManifestRules` and the
  migration test derive that from `approval`.
- **`setup.sh` is the installer; tests of it must stub `docker` and `herdr`.** `install`,
  `update`, `uninstall`, `status`. Since installer-default it is a thin script that builds
  `agentbus` and runs `agentbus setup` (package `setup/`, every external command through
  `setup.Runner`); the bash installer stays one release as `scripts/setup-legacy.sh`, the fallback
  (`tests/installer_legacy_test.sh` runs the same suite on it), removed in the next, and run only
  when invoked by name (the thin `setup.sh` never execs it); `--force` only warns and is ignored, in
  both installers, and is dropped with the bash one. It stamps `buildinfo.Version` (from
  `git describe` when it is a `v*` tag, else `dev`) and `buildinfo.Repo` via ldflags; `agentbus up`
  finds `scripts/bootstrap` through `AGENTBUS_REPO`, then `buildinfo.Repo`, then the binary's
  directory. A copy of the repository uses the same compose project and container name as the live
  broker, so an unstubbed `uninstall --yes` in a test stops the production Redis.
  `tests/installer_test.sh` puts fakes first on `PATH`; keep it that way. Since v0.20 setup
  links *this checkout* as the herdr plugin `netbja.agentbus` (`herdr plugin link`, the plugin
  root is the checkout, no download; its one `[[build]]` exits 1 with how to install, so
  `herdr plugin install` from herdr's plugin list registers nothing, `TestPluginBuildRefusesInstall`,
  plugin-listing); herdr-plus is no longer installed, and a
  herdr-plus an older setup installed is reported by `status`, never removed. setup owns only
  what it wrote: it unlinks only the registration it recorded, and replaces only its own,
  unedited key-binding block.
- **Templates live in agent-bus's own directory (v0.20).** `rolecfg.ProjectsDir`:
  `AGENTBUS_PROJECTS_DIR`, else `$XDG_CONFIG_HOME/agentbus/projects`, else
  `~/.config/agentbus/projects`; bash reaches it through `agentbus roles projects-dir` (handled
  before the manifest is loaded, so it needs no `roles.toml`). There is deliberately **no migration
  code** and no fallback to herdr-plus's directory: old templates are moved by hand, once.
  `tests/lib.sh` points `AGENTBUS_PROJECTS_DIR` at a temp dir, so a suite that forgets it never
  writes the real `~/.config`. `up` takes the herdr session from `--session`, `HERDR_SESSION`, then
  `HERDR_SOCKET_PATH` (`…/sessions/<name>/herdr.sock`, or `…/herdr/herdr.sock` for `default`), and refuses services when a socket path
  names none.
- **The herdr plugin (v0.20): `plugin` and `--pick` sit above the project-required exit.**
  `agentbus plugin projects|busmon|busmon-pane` and `busmon --pick` need no project (they answer
  "which project?"), so their blocks in `main()` stay above that exit, and `--pick` above
  `--reset`/`--delete` too. The picker (`projlist/`: templates in the projects directory x the
  broker's `bus.Projects`, state present/absent/`?`) writes nothing to Redis and **never
  provisions**: it only runs `agentbus up <p>` for a project the broker confirms; an absent one is
  `agentbus up <p> <path>` by hand. Calls to herdr go through `herdrBin`; the plugin's panes get
  `HERDR_SESSION`/`HERDR_SOCKET_PATH`/`HERDR_BIN_PATH` from herdr and the cwd is the plugin root
  (`./agentbus`, `./busmon`). Decision:
  `docs/memory/decisions/2026-10-19-herdr-plugin.md`.
- **Relaunch (v0.21) never types into a pane that already exists.** Whether a shell waits at its
  prompt cannot be proven from outside: a builtin `read` keeps the shell's argv, and `read -e` or
  an earlier `stty -icanon` even leave the terminal non-canonical (Codex's reviews, real PTYs).
  So `agentbus up <p>` on an open workspace (`relaunch.go`: `decideRelaunch`, a pure table) runs a
  dead agent's template command in a **new pane split from its tab** (`splitPane`), or in a new tab
  when the tab is gone. Once the relaunched agent is proven (its verified identity a new live
  pid bound in the new pane, read for up to 60 s), it closes the exact old pane the dead agent's
  snapshot recorded, if a re-read right before shows it still a plain shell; anything else leaves it
  and says why (`closeOldPanes`, decision `docs/memory/decisions/2026-10-27-relaunch-close.md`;
  busmon's tab, when it held one plain-shell pane, has that pane closed with no proof once the new
  pane runs busmon, if it is re-read a plain shell: `isBusmonTab`, `closeIfShell`, `CloseBusmon`,
  start-busmon-pane;
  master may run `agentbus up agent-bus-monitor --resume --dry-run` without a prompt, `roles.toml`;
  since the herdr exit the relaunch itself is the person's: the relay refuses `up` inside an agent's
  terminal). A tab's command counts as gone only when
  no live snapshot says otherwise (`snapLife`: pid + `pid_start`, Linux only), herdr sees no agent in
  any of its panes, and **every** pane of the tab is a plain interactive shell (`idleShell`, argv
  only: a classification, never a licence to type); anything running in any pane (maybe the agent
  relaunched before, under a name herdr does not detect) makes it `skipped (busy)`. Duplicate tab labels are
  `unknown`. The invariant test is `typedIntoExisting`. `upLock` serialises ups per project and
  fails closed. The workspace hook (`agentbus plugin workspace-event`, herdr's
  `workspace.created`/`workspace.focused`, the only `[[events]]` the manifest test allows) touches
  no pane: it only starts stopped services with `Manager.Start`, never `startServices`/`Install`,
  and never provisions (template + broker `present`). After a reboot, agents are herdr's native
  session restore's job (`pane report-agent … -- <resume argv>`, which runs in a shell herdr has
  just spawned). Since v0.21.1 every Claude Code launch carries, in its `--settings`, a
  `SessionStart` hook (`agentbus roles report-resume <agent-launch>`, `cmd/agentbus/reportresume.go`)
  that reports `env ROLES_TOML=… agent-launch <role> <p> [--profile <p>] --resume <id>` with
  `herdr pane report-agent-session --source agentbus --agent claude` from a detached sender (retried
  15 s while herdr answers `resume_not_accepted`, logged to `<state>/resume.log`): no state report, no
  authority, so `herdr:claude`'s raw `claude --resume` stays the fallback when herdr refuses. It also
  hands the new session to a detached `roles prove-session` with its ancestor chain read before it
  detaches (`dispatch.Ancestors`; lifecycle spec part D): `Bus.ProveSession` moves `IdentSession`
  only when the stored verified pid and start are in that chain and the hook's foreground stamp is newer
  than the stored `ident_session_at` (a new process resets it), so the session follows `/clear`
  (Linux and macOS, like every verified identity: `/proc`, or `sysctl kern.proc.pid` since self-repair step 10).
  The sender re-reads the stored identity and that its pid is alive with that start, but trusts the chain:
  a documented residual, since the bus is no boundary against the local user (as with `status`).
  Since herdr exit step 8 the same hook, inside herdr or not, also hands the session, the profile
  (`-` the role's own) and its chain to a detached `roles record-resume`: `Bus.RecordResume` writes
  `{p}:resume` (agent → `{session, profile, at}`, `at` from Redis `TIME`; never a command, security
  finding S1: a consumer rebuilds the argv with `rolecfg.ResumeArgv`, and `parseResume` drops any
  other field, refuses a profile that is no name, and reads a record without its `profile` key as
  none: an old-schema `{argv, session, at}` record would otherwise resume a swapped session under the
  role's own profile, reviewer-codex) only when one ancestor (at most 32) is the stored
  verified process, pid and start alike, in a change guarded on its `{p}:agents` entry. The record outlives the
  process (a status, a hand-off, a relaunch leave it); only `forget` clears it, and the next proved
  session replaces it. No chain (a system with neither /proc nor sysctl's process table) records nothing. It is a backup record and a project kind. The hook
  never prints on stdout and always exits 0 (spec
  `docs/superpowers/specs/2026-10-21-launcher-resume-design.md`). Units always run `buildinfo.Bin` (setup's
  `$BIN_DIR/agentbus`) when it exists. `agentbus projects` and `agentbus identity` sit above the
  project-required exit. `missions` without a Git repository publishes `waiting-git` and waits.
  **Trust gate** (`trust.go`, specialist roles spec part B): when `up` opens a workspace whose
  folder a client (Claude Code, Codex) does not trust yet, it starts the first agent of that client
  alone, says to answer the client's own dialog in its terminal (or busmon's For you) and to run `agentbus up`
  again, and returns at once (P1-9, 2026-11-16: it used to poll for 10 min, holding the person's terminal); the
  next `up`, once the trust is recorded, starts that client's other agents and closes the busmon reminder. Its
  message names the terminal to answer in (A10). The readers (`claudeTrusted`, `codexTrusted`) read only the trust flag, keyed
  as Claude Code documents (`trustKey`: git root, a worktree's main checkout, else the folder) and
  return a bool, never file content (`~/.claude.json` can hold an API key). agentbus never writes
  those files. Nil `upDeps.Trusted` = no gate. **Agent CLIs** (installer-no-client): `rolecfg.Clients`
  is the launchable clients (manifest name, executable, name, official install page; in step with
  `builtinBinary`, `TestClientsMatchTheLauncher`); setup's step 5 scans them and, with none, warns
  with each install page (never a failure, nothing installed); `up`'s `checkClients`, right after the
  template is read and before any service or tab, warns about the agent tabs whose executable
  (`tabExecutable`, through the tab's manifest, split with `rolecfg.ShellSplit`) `lookAgentCLI` finds
  neither on PATH, nor in the usual per-user dirs, nor through the person's login shell
  (`shellProbe`: `$SHELL -lic 'command -v "$1"'`, fish's `$argv`, 3 s; only command -v's own non-zero status is
  `errCLIAbsent`, read from its own `AGENTBUS_PROBE_DONE <status>` marker so a shell failing at startup is not a miss; anything else `errCLIUnknown`, counted as found: fail open), and starts every tab
  anyway (master: a lookup alone never drops a tab; a CLI confirmed absent opens no trust gate); only with none of the team's found does it
  refuse (exit 1) with the pointers and `agentbus up <p>`. Nil `TabExe`/`LookPath` = no check.
- **`agentbus start` (spec `docs/superpowers/specs/2026-11-01-agentbus-start-design.md`) is a front door over
  `up`, not a second launcher** (`start.go`, `start_deduce.go`, `start_ask.go`; above the project-required exit, beside
  `up`). `deduceStart` reads the folder (resolved, its Git root, a linked worktree's main checkout: `canonDir`, used for
  templates' `working_dir` too, since bootstrap records the logical path), the project (a template on that folder, else
  `startProjectName` of its base name, `-2`… when another folder's template holds it), the name (`identity.as`, else
  `$USER`) and the team (the template's tabs, else `start.team`, else every boot role). The assistant is plain lines on
  `/dev/tty` (`setup.OpenTTY`); with no terminal and no `--yes` it prints and exits 2. An existing project with
  nothing to settle and no `--name`/`--as`/`--roles` gets a short screen (`shortScreen`, `openState`): one status
  line (agents by `d.Live`, busmon's tab by `busmonVerdict`, inside herdr only) naming what Enter does; `c` or a
  digit switches to the full screen. Its own writes are only
  `identity.as` when none is recorded and `start.team` when the person chose a team; everything else is `up`'s code path
  (`runUp`), with `--roles` for a reduced new team or `new --roles` for a team change, which is refused on a template
  edited by hand (rebuilt with `TemplateTeam` from its own tabs and compared byte for byte) or when it drops or moves an
  agent that is live or unprovable (`agentbus retire` first). Outside herdr with a terminal it runs `herdr --session
  <p>` on it, reads the socket from `herdr session list --json`, and runs `up` with `HERDR_ENV`/`HERDR_SESSION`/
  `HERDR_SOCKET_PATH` set, its output in `<state>/start.log`. herdr's first workspace of a session start created (labelled after the folder,
  one bare shell tab: `initialWorkspace`, read only when `herdr session list` showed the session not running before) is
  ignored by that `up` (`upDeps.IgnoreWorkspace`), so the project's own workspace opens busmon first; once `up` succeeds
  start closes it only if a re-read still shows one tab and one plain shell (`closeInitialWorkspace`, `paneShell`;
  never typed into), the note in `start.log` (start-tabs). A role's own profile in a project is its template tab's
  `--profile` (`ownprofile.go`: `tabLaunch`, `launchProfile` = own or a fallback, `ownProfile`); `tabProfile`, doctor,
  swap and reload read it there, and `up`'s `checkProfiles` stops before anything starts on a profile `roles.toml` no
  longer allows. Tests stub up, herdr and the bus (`startDeps`); none starts a real session.
- **The holder's services (herdr exit steps 6b and 6b2, `service/holder.go`, `cmd/agentbus/holdercmd.go`).** One unit per
  (project, build), never a template and never restarted to upgrade: `agentbus-holder.<p>.<key>.service`
  / launchd `com.agentbus.holder.<p>.<key>`, recording `X-Agentbus-Project`, `-Build` (the
  `BuildKey`) and `-Build-Raw` (plist: `XAgentbus*` keys), found by those values, never by a name
  prefix (`a` never matches `a-b`), and only when they are a `ValidBuildKey` and a valid project and
  the file's name is the one they give (a record of `..` is ignored: gc never removes outside
  `<datadir>/agentbus/holder/<key>`; each level is checked with `Lstat` before the copy is written and
  before it is removed: a symlink is never followed). Each runs its build's binary copy,
  `<datadir>/agentbus/holder/<key>/agentbus` (0700, raw id recorded in `build-raw`); a key recorded
  with another raw id is refused (S7). Restart on failure after 2 s, 5 starts in 300 s,
  `KillMode=control-group` (launchd: `KeepAlive` on failure, `ThrottleInterval` 10). `GCHolders`
  removes a non-current build's unit (systemd `disable`, file, `daemon-reload`; launchd only when
  not loaded, launchd's own "Could not find service"; any other print failure keeps it) and then its binary — only when the instance is inactive and no socket of that build
  answers, never a running or the current one, and never a binary another project's unit records;
  a manager that cannot say keeps the unit. `StartHolder` never restarts or kicks a running one.
  The unit runs `<copy> --project <p> holder --env <the project's env file>` in the project's
  `WorkingDirectory` (6b2): the holder starts every agent, and a service manager's PATH is minimal,
  so `agentbus holder` reads the env file, through an overlay and never into its own environment
  (a variable removed from the file, a secret, must not reach a later agent; reviewer-codex): each
  agent gets the holder's starting environment plus the file's current variables. Its launch context is in that file
  under names only the holder reads, written by `up`: `AGENTBUS_HOLDER_REPO` (the checkout whose
  `scripts/agent-launch` it runs), `AGENTBUS_HOLDER_MANIFEST` (the manifest up's template names) and
  `AGENTBUS_HOLDER_DIR` (the working directory, `~` expanded). Never `AGENTBUS_REPO` or
  `ROLES_TOML`: the env file is every service's, and those would pin the dispatcher too (foureyes).
  Like dispatch's, the file is the project's, not the build's: an old build's holder reads the
  current one. **Each Start reads that context afresh** and gives the new agent the file's
  variables: `up` never restarts a running holder (it would kill its agents), so a changed PATH,
  manifest or directory reaches the next agent while running ones keep theirs; a context that
  cannot be read refuses the Start (reviewer-codex). The settings (`holder.scrollback`,
  `dispatch.submit_wait`, `dispatch.person_quiet`) are read once, at start. An invalid
  configuration exits 0 (not restarted). `agentbus up` copies the running build, installs and
  starts its unit, then runs `GCHolders`; a `go run` build installs none, with a notice. No agent
  runs on the holder before the cutover. Holder units are on every service path (foureyes):
  `service list` shows them (`<p> holder active, build <raw>`); `down` stops every instance of the
  project (`StopHolder`: systemd `stop`, launchd `bootout`); `service remove` (whole project) and
  `remove --all`, hence `setup uninstall`, stop and remove them and the binary copies no other
  project's unit records. A password rotation and an upgrade's hint skip holder lines by kind;
  `service restart holder` is refused unless `--kill-agents` is given and says how many agents it
  would kill (`RestartHolder`: systemd `restart`, launchd `kickstart -k`).
- **The holder's health and its two commands (herdr exit step 6d1).** One evidence per project
  (`internal/dispatchsvc/holderhealth.go`, `holderEvidence`): per build key, its unit and whether the
  manager runs it, its socket in `<rundir>/agentbus/<p>/` (answering, terminals, age from the
  socket's mtime) and its binary copy; a copy that another project's unit records is that project's,
  never this one's leftover; a manager that cannot say makes it unknown. Three checks read it
  (`health/holder.go`): `holder` fails when the current build's unit is installed and no holder
  answers (the person's since holder hardening H3: `agentbus service start holder`, in For you); `holder-draining` warns while an older build still holds terminals (master's,
  never a fail); `holder-leftovers` warns when an older build that neither runs nor answers keeps
  its unit or copy (the person's: `agentbus --project <p> service gc`). `service start holder`
  starts the current build's installed unit only (`StartHolder` never restarts); `service gc` runs
  `GCHolders`, then `GCHolderBinaries` (copies no unit of any project records, kept when a holder
  of that build answers for any project, found through `holder.RunAgentbusDir`, which checks the
  run directory without creating a project's). Deferred to the cutover: `holder_restarted` (no
  agent is tied to a holder terminal before it) and `holder drain` (no agent to drain).
- **busmon's project switch (herdr exit step 7b1; spec `2026-11-14-busmon-project-switch-design.md`).**
  `o` on the Projects page (M) and `/project <name>` (completions: the broker's projects, read once
  at start) call `switchProject`: refused, flash only, for the current project, a project with no
  keys on this broker ("agentbus up <p> first"), and any draft (a typed line, the compose
  window's text or held drafts, an answer being typed). Otherwise the target's keys are read in a
  command and busmon ends (`switchTo`); `main` writes the old project's cache synchronously
  (`finishSwitch`; the model's `saveCache` is a command `tea.Quit` may outrun), then `execFn`
  re-executes busmon with `switchArgv`: rebuilt from the parsed flags (`optPtrs`), never edited as
  text, one-shot flags (`reset delete yes list pick version`) never carried, `--project=<target>`
  last. A failed cache write means no exec; both failures print the command to type and exit 1.
  A switch is also an upgrade (the installed binary is re-executed). **Start order**:
  `--project`, `AGENT_BUS_PROJECT`, then the project last used against this broker
  (`last-project` beside the per-project caches, one line per broker, written at start; the key is
  the connected client's network, address, db and tls, never `-H` text or credentials), skipped
  when it has no keys. Without any, busmon shows the picker's screen in open-here mode
  (`newOpenHerePick`, `pickToOpen`): the same list and the same check on the broker, but Enter
  records the project and busmon re-executes on it (`openPicked`), never `agentbus up` (that stays
  `--pick`'s, reviewer-codex); without a terminal it prints how to name one.
- **Project services (v0.12): the OS manager supervises, nothing of ours does.** `service/`
  writes systemd `--user` units / launchd plists (enabled at login only while `services.start_at_login` is on), the 0600 env file the
  services load, the rotating log and the restart budget. Every unit runs `agentbus --project P
  service run <kind>` (`cmd/agentbus/servicerun.go`), whose exit code *is* the restart rule: 0 is
  final (stopped, project gone, another instance, invalid config, budget spent), 1 restarts. Its
  state goes to `{p}:services` through an `EXISTS`-guarded script (`bus/services.go`); without the
  `installed` marker that `up` writes, a service exits and writes nothing, so a deleted project is
  never resurrected. `up` writes that marker only once the broker answers PING (`waitBroker`,
  up-broker-ready: a 10 s deadline on the clock that counts the pings' own time, each ping through
  `bus.ConnectContext` given at most 2 s and never more than is left, 250 ms between them;
  retrying only LOADING and a refused or reset connection (or EOF): a timeout or another dial
  error fails at once, since a starting local container refuses rather than black-holes; a give-up
  cut short by the budget names the broker's last answer, not the deadline). Don't add a supervisor loop, a `nohup` fallback, or a login autostart other than the
  systemd/launchd option decided on 2026-11-09 (off by default, no linger, not built yet:
  `decisions/2026-11-09-self-repair-pane-writer.md`); don't
  put a secret in a unit; tests use fake `systemctl`/`launchctl` (`tests/installer_test.sh`,
  `service/manager_test.go`) and never the user's manager. busmon only reads the state and the
  local log (`F3`), never starts or parents a service. F3 (busmon-f3, `services_cards.go`) is three cards,
  side by side at ≥110 cells: dispatch and missions (state, pid and since from `/proc`, summary, last
  error, log size of `service.LogMax`, `LogKeep` kept) and Redis (where it runs: `docker inspect
  agent-bus-redis` only when docker is on PATH, else the process from INFO; version, uptime, memory,
  `DBSIZE` keys via `Bus.RedisInfo`), all gathered in a command (`gatherServices`, the records read
  fresh through `ServiceStates`), unknown read `?`; while the Services or Redis page is the top page it
  is read again every `svcRefreshEvery` (5 s, busmon-f3-live: each result schedules the next read, so
  reads never overlap, a page under another keeps its chain without reading, a closed one ends it); ↑↓ choose a service card, Enter or `l` opens its log tail
  (`ovServiceLog`, `serviceLogBody`); the Redis card is selectable too, and Enter opens its read-only page
  (`redis_page.go`, `ovRedis`, busmon-redis-detail: `Bus.RedisDetail` = INFO memory/persistence/clients and
  per project its keys and stream lengths, `docker port` for the loopback bind, `bus.LegacyPasswordInUse`,
  a `docker logs --tail 20` bounded to 8 KiB; unknown read `?`); `busmon --delete` removes the local
  units before the keys.
- **Without a service manager (herdr exit steps 6c1, 6c2 and 6c3: detached supervisors).**
  `services.manager` (`auto`, `systemd`, `launchd`, `none`; `MachineOnly`) is the registry key of the
  old `AGENTBUS_SERVICE_MANAGER`: `service.ManagerChoice` reads the environment, then config.toml,
  and `Detect`, `Local`, `ManagerBin` and `restore` go through it (since 6c3 `none` means detached
  supervisors, below). `service.Supervisor` is the units' policy for a supervisor process: restart after 2 s on a
  non-zero exit, at most 5 starts in 300 s (judged when the next start really happens, after the
  wait: a wait that overran may have freed the window; reviewer-codex), an exit 0 is final, a stop sends the service SIGTERM; `AfterExit` runs after each exit.
  A holder with `Config.Pgids` set rewrites `<rundir>/agentbus/<p>/holder-<key>.pgids`
  (`PgidsPath`, 0600, atomic) with each live terminal's leader pid and start time at every start
  and end; `KillRecordedGroups` takes one cutoff (`NowTicks`, captured by the caller when the holder's exit
  is seen, the same for every group, and short of the tick being read, so nothing born after the
  capture is reached; a survivor started in the last 10-20 ms before the death is missed;
  reviewer-codex) and hands each line to `KillGroup`, which never signals the group number (after a group empties its number may be
  reused; reviewer-codex): it kills, each pinned by a pidfd and re-read through /proc after the
  pin, the processes of that group that started between the recorded leader and the cutoff, so the
  survivors of a gone leader die (foureyes) while a group made after a reuse is spared, and touches
  nothing when a live process holds the leader's pid with another start time. pidfd needs Linux
  5.3: ENOSYS ends the kill with an error; a member that refuses (EPERM, a root child of `sudo`)
  is recorded and skipped, the others still killed (foureyes), and the refusal returned; on any
  error `KillRecordedGroups` keeps the record, the only trace of what is left (reviewer-codex). Linux only
  (`groupkill_linux.go`): without /proc there is no start time, the holder records nothing and
  nothing is killed. It reads the record only from a checked run directory and never through a symlink
  (`O_NOFOLLOW`, regular, ours, private), and removes it.
  6c2: `holder.Supervised` is the holder's `service.HolderManager` without a manager. Its "unit" is a
  record, `<rundir>/agentbus/<p>/holder-<key>.pid` (0600, read like the group record): `InstallHolder`
  writes project, build key, raw id, env file, working directory and binary copy (another raw id for a
  key is refused, S7); `StartHolder`, under a `flock` on `holder-<key>.lock` (two `up` start one; the lock file is never
  removed, even by `RemoveHolder`, so every waiter shares one inode: reviewer-codex),
  spawns `<binary copy> --project <p> service supervise holder <p> <key>` in its own session (`setsid`),
  output appended to `<state>/agentbus/logs/<p>-holder.log`, and records its pid and start time. A
  supervisor is alive only while that pid holds that start time (a reused pid, a zombie: gone);
  `StopHolder` sends SIGTERM pinned by a pidfd and waits (15 s); `RemoveHolder` refuses a live one, so
  `service.GCHolders` works on it unchanged. Linux only for now: elsewhere `ProcStart` must be given
  (no start time, nothing judged). `agentbus service supervise` (`supervisecmd.go`) runs
  `service.Supervisor` on `holder --env <file> --record-groups` (the holder then sets `Config.Pgids`)
  and, after each exit, `KillRecordedGroups` with the cutoff taken first and the run directory the
  holder's env file gives it; it exits 1 when it gave up.
  6c3 wires it: `holder.Supervised` is also a whole `service.Manager` (`Name` `supervisor`), which
  package `holder` registers as `service.Unmanaged` at init, on Linux only (`service` cannot import
  `holder`; elsewhere there is no start-time reader yet, so a macOS `none` keeps the old answer, no
  manager and herdr tabs, as does a binary that does not link `holder`). `Detect` returns it for
  `services.manager = none`, and for `auto` on a system with neither: a Linux not booted with systemd
  (`/run/systemd/system` absent) or another system. A systemd that runs but whose user instance does not
  answer (an ssh session without its bus) stays an error: never a second dispatcher beside the units.
  `up` then installs dispatch and missions as records, one per project like their units
  (`<rundir>/agentbus/<p>/<kind>.pid`, same checks and lock, one `arg` line per argument), and `Start`
  spawns `<exe> --project <p> service supervise <kind> <p>`, which runs the unit's own command
  (`Spec.Argv`, never `--stderr`) under the same policy, killing no group. Every detached supervisor,
  the holder's too, starts with a unit's environment (`unitEnv`: PATH, HOME, user, locale, the XDG
  directories), never the agent or pane variables of the shell that ran `up`. `down`, `service`,
  `suspend`, `restore` and the health checks reach it through `Detect`; `--tabs` still forces herdr tabs.
  `service.Detached` (`Limits`) states what does not exist: `services.start_at_login` is refused with it
  (`LoginStartOf`), and `service status` prints it with each service's supervisor log, which `service
  logs` shows too. `service supervise` calls `holder.UnignoreTermSignals` first (spec revision 26): under
  `nohup`, nothing below inherits an ignored SIGHUP (`TestSuperviseUnderNohup`). busmon links `holder`
  by a blank import in `cmd/busmon/main.go` for this registration alone (its test names the manager
  without importing `holder`, which would link it into the test binary and prove nothing).
- **busmon's update check never runs on a `dev` build** (or with `AGENT_BUS_NO_UPDATE_CHECK=1`):
  `cmd/busmon/update.go` asks GitHub once a day, caches in `~/.cache/agentbus/latest.json`, fails
  silently and only adds a muted `↑ vX.Y.Z` to the header. Don't make it block startup or nag.
- **`"docs": "<agent>"` in missions.json** makes the conductor send that agent one directive when
  the change completes, written with the `complete` notice in one fenced script
  (`Store.PutChangeWithCmds` → `FencedCmdsWithChange`). The docs agent opens a PR from
  `pr/<change>` and never merges.
- **`required = true` on a role** (self-repair step 4, `Manifest.RoleRequired`): a boot role whose
  closed tab the self-repair watcher will recreate (step 7; an optional role's is only reported).
  `Load` refuses it on a pop and refuses any value but a boolean; `roles doctor` shows it (`REQ`).
  A new role key reaches the shipped `roles.toml` only after a release that parses it is
  installed: sessions read the main checkout's `roles.toml` with the installed `agentbus`, whose
  older parser refuses the key ("unknown fields in role …") and stops every launch, relaunch and
  swap. `required` itself waited for that release; since then `roles.toml` and
  `examples/roles.mixed.toml` mark every boot role, which `TestShippedManifestsMarkTheBootRolesRequired`
  checks.
- **The launcher's environment rules** (`rolecfg/config.go`, `launch.go`): `env_refs` may not
  target loader/hook variables (`LD_*`, `DYLD_*`, `HERDR_*`, `BASH_ENV`, `NODE_OPTIONS`, …);
  `ANTHROPIC_API_KEY` is dropped for every client unless `AGENT_LAUNCH_KEEP_API_KEY=1` or
  `env_refs` names it; elevated options are announced on stderr. v0.17 (`rolecfg/toolrules.go`):
  a role with `pops = true` gets `Bash(agent-spawn <role> *)` per other role (allow, or ask when
  that role has `approval = "person"`) plus its own `tool_rules`, in one `--settings` JSON for
  Claude Code only (other clients: a note); free-form rules naming `agent-spawn` or allowing all
  of Bash are refused. The ask matches command text only (a quoted role reaches the classifier):
  a convenience, not a lock. A missing skill warns and the
  agent still starts; `roles install-skills` stays strict. Top-level `[tool_rules]` rules are
  merged into every role before its own rules; the shipped Claude Code Read/Edit denies cover
  common secret-file names even with `bypassPermissions`. This is defense in depth, not a boundary:
  processes an agent starts (tests, dotenv, and similar tools) can still read environment files.
  A pop's client can stop on its own pre-session dialog (trust, hooks review) before it declares a
  status (A10): `agent-launch` binds the pane first, so the observe pass already inspects it, and a
  dialog herdr reports as `blocked` (Claude Code's trust check, `agentstate/testdata/screens/claude-trust.txt`)
  gets busmon's `prompt` flag and the prompt-notify ring; `agent-spawn` waits `AGENT_SPAWN_WAIT` s
  (default 30, `0` = no wait; `swap` passes 0, it proves the agent itself) for the first status
  (`agentbus agents wait <agent> --since <ms> --timeout <d>`, read-only) and otherwise names the
  pane. A dialog herdr does not report (Codex's hooks review) is read from the screen: a
  `Signature.Dialog` match, in the last 14 non-blank lines and only when the client is not ready,
  makes the inspection `blocked`, never ready (`screens/codex-hooks.txt`,
  `claude-trust.txt`); only patterns pinned by a real screen.
  `setup.sh install/update` also links `agent-launch` and `agent-spawn` into `BIN_DIR`; those links
  resolve back to this repository's scripts, and uninstall removes only links to these exact files.
  Resume Claude Code with `agent-launch <role> <project> [--profile <p>] --resume <session-id>` to
  retain role settings and identity; never use `claude --resume` by hand. Every Claude launch passes
  `--settings` (the resume hook, the turn hooks, plus tool rules when there are any). Codex, Kimi, Grok
  and agy refuse resume until their session id source is verified (`rolecfg.Clients`, `ResumeVerified`,
  self-repair step 5): Codex's hook proof needs a probe in a Codex pane (it re-trusts the launch hooks in
  `~/.codex/config.toml`), agy's needs `hooks.json` wired, Kimi has no source. Grok can take a session id
  the launcher chooses (`--session-id`, resume verified with grok 1.0.77), but `/new` and `/clear` start
  another session that only its `SessionStart` hook reports, and Grok runs a project hook only once the
  person trusts the file: until a run shows that hook proved, a resume could reopen a cleared conversation. A Codex pane restored by herdr itself runs a bare
  `codex resume <id>` with no hooks: it proves no session and reports no turns.
  **Automatic state** (spec `docs/superpowers/specs/2026-11-01-auto-state-design.md`): the launch's `--settings`
  (`launchHooks`) also runs `agentbus roles turn start` on `UserPromptSubmit` and `roles turn end` on `Stop` and on
  `SessionStart` (`cmd/agentbus/turnhook.go`: silent on stdout, always exit 0, 2 s with the dial, a prompt starting with
  `/` and a subagent's events ignored). A Codex launch carries the same two turn hooks as `-c` overrides for that
  launch only (`codexHookArgs`, route a: `features.hooks=true`, `hooks.UserPromptSubmit`, `hooks.Stop`, each command a
  TOML string through `tomlString`, since Codex keeps a `-c` value that does not parse as a raw string; never
  `~/.codex`; Codex lists them under its session flags and asks once to trust them, never bypassed). A Grok launch
  (route b, `rolecfg/grokhooks.go`) writes `<folder>/.grok/hooks/agentbus.json` where Grok starts (`UserPromptSubmit` turn
  start, `Stop` and `StopFailure` turn end, timeout 5; not `StopCancelled`, which can arrive after the next turn's start),
  only when absent or the file agentbus last wrote unedited (its hash in the launch cache; an identical file it did not write is used, never adopted), never the home folder, never
  through a link, a non-regular file never read; when it is agentbus's and in a Git checkout, its path is added once to
  the repository's local `info/exclude` (never a `.gitignore`; escaped as a gitignore literal, a line break refused,
  confirmed by `git check-ignore --no-index`); a failure only warns; Grok runs it once the person answers its own folder-trust
  dialog (never `--trust`); its hooks run as children of the `grok` process, so the bound pid is in their chain, and
  `subagentType` events are ignored. Kimi has no hooks, and neither has agy: its `--settings` refuses every hooks key
  (agy 1.5.3), and a `.agents/hooks.json` in the worktree would collide with the repository's own, so an agy role
  declares its state itself. An agy launch (`rolecfg/agy.go`) passes `--settings` with a session file in the launch cache:
  `toolPermission = request-review` always written (an omitted key inherits the person's own, which may be
  `always-proceed`), `allowNonWorkspaceAccess = false`, `permissions.allow = []` (a session list replaces the person's),
  and `permissions.deny` only when a deny translates (an empty one would drop the person's own denies). When one
  translates, and every shipped role's deliver deny does, the session's deny list **replaces** the person's own agy
  denies for that role (agy merges `permissions` field by field, a list whole): a deny the person keeps in their agy
  settings does not reach an agy role; put it in the manifest's `[tool_rules]` too (foureyes). Only `Bash`
  prefix denies have an agy form (`command(<prefix>)`); `Read`/`Edit` rules and a `*` inside a pattern (the project's
  `--host *` deliver spellings among them) are not enforced, and the launch names them on one line; `roles doctor` names
  them and the elevated options on a `risk:` line (`Manifest.LaunchRisk`, the launch's own logic, agy roles only; `not judged: <why>` when the rules do not
  resolve, never nothing). agy prints its
  `--help` on stderr, and preflight matches whole flags: `--mode` is inside `--model`. `Bus.TurnState` (`bus/turnstate.go`) flips idle/working in the `{p}:agents`
  snapshot only, never a status entry (`auto: "turn"`, the message kept, only from idle or working, only for the stored
  verified pid and start); a declaration clears `auto` and wins over a flip whatever their times (`mergeSnapshot`).
  `bus.EffectiveState` reads a flip's working as idle once a fresh observation has seen the pane ready for `staleAfter`,
  since `max(flip ts, the ready since)`, ready meaning herdr's `idle` or `done` with the pane not busy (`unknown` proves
  nothing); nothing is rewritten. A flip keeps the last declaration's time in `DeclTS` (`AgentSnapshot.DeclaredTS`):
  quiet-agent counts that as the agent's last write, never a flip, and `team-stall` reads each agent through
  `EffectiveState` with `dispatch.turn_stale_after` (2 min, `0` = off). busmon carries `auto` on each agent (`agentState.auto`, set by the poll, cleared by `declare`): the row's message reads muted with `(turn)`, the agent's page says so, and the flag `idle?` (`idleHint`) shows a working agent whose pane a fresh observation has seen ready (`idle`/`done`, not busy) for `display.idle_hint_after` (10 min, `0` = off, `shared.idleHint` copied to each agent by `takeSnapshot`).
- **Settings: one registry, `config/keys.go`** (config-file, spec
  `docs/superpowers/specs/2026-10-29-config-file-design.md`): every tunable's file key, env name,
  default, today's env rule (use, skip to the next source, or invalid) and typed file rule; per key, env
  over `config.toml` over the legacy `busmon.toml` (busmon's keys only) over the default; warnings name
  file, line and key and never echo a value; no secret and no connection in the file. Readers resolve
  through `config.Resolver`; `TestNoEnvLiteralOutsideTheRegistry` fails on a registry env name written
  as a literal elsewhere. busmon's settings are
  migrated (`loadBusmonSettings`), and so is the person's name (`personName` in `identity.go`: the files
  only, `config.toml` then `busmon.toml`; `identity set` writes `config.toml`; `ask` and the plugin keep
  their raw env rule through `config.EnvName`), and so are the services and writers (`config.Machine(getenv)`:
  env, that environment's `config.toml`, `busmon.toml`; `serviceQuota`/`Tokens`/`Clear`, `dispatch.PromptGrace`,
  `bus.ContextAlert`, `runawayThresholdsFromEnv`; the writers' caps per call through `bus.capFiles`, which
  reads no file in a test binary (`inTestBinary`, `testing.Testing`), so the person's own file never changes a test).
  `config.Path` reads `XDG_CONFIG_HOME`/`HOME` through
  the injected getenv only, absolute paths only, so a test's environment never reaches the real home;
  `config` does not import `bus` (bus will read its caps through it),
  so `ValidName` is repeated there, held equal by a test. busmon writes `config.toml` from its settings page
  (`C`, `ovSettings`, spec `docs/superpowers/specs/2026-11-01-busmon-config-page-mockups.md`, the person's answers:
  Display, Attention and Identity first, busmon's own display keys applied at once): `config.Set`/`Unset`
  (`config/write.go`: the key's own file rule, the smallest edit, its line replaced or added under its table or the
  table appended, the edited text read back as exactly that change, refused when the file does not parse, a temporary
  file renamed, 0600 in 0700), each key's `Group` (`config/group.go`, held by a test), the rows (`settingsGroups` in
  `settings_page.go`: `settingFrom` default, config.toml, elsewhere (a flag, the env or busmon.toml, read-only but
  busmon.toml's) or refused, `Set` when config.toml sets it to other than its default, the source in `agentbus config`'s
  words) and the interaction (`settings_ui.go`, settings-panels, its own key table `ModeSettings`/`settingsBindings`, reads
  and writes in commands): two panels below one row of top margin (about-trim) that carries the focus line (settings-focus-line, `settingsFocusLine`: `focus: groups`, `tabs` or `keys` and the key that moves it, muted with the focused word plain and bold, so it reads the same without colour; the hint, then `focus:`, give way on a narrow column; `keepSettingInView` scrolls to the top whenever the groups or tabs have the focus or the first key is selected, so the line is on screen then; a heavy accent bar `━` marks the focused panel's top edge: the sidebar's part of that row or the keys' column after the text on a wide page, behind the text above the tabs or the full-width row between the tabs and the keys on a narrow one, settings-focus-bar), the groups a sidebar (`settingsSideW`) beside the selected group's keys from a page
  of `settingsSideMin` (92) cells, a tab bar above them narrower (`settingsTabs`, tabBar's blocks, the far tabs giving way
  to an ellipsis); a value as a control (`settingControl`: `● on` ok / `○ off` muted, a choice `‹ v ›`, the rest plain, in one
  column after the group's longest label and a 3-cell gutter, settings-focus: `settingsLabelCol`, `settingsGutter`; elsewhere
  muted, refused the attention colour), `•` (`GlyphSet`) before a `Set` key; the selected key's detail
  zone (`settingsDetail`: label, file key, `from` source, default, read by, when a change applies; `settingHelp`). The focus (settings-focus,
  `settingsPage.keys`) is on the groups or the keys, the focused side lit (the group in the accent, the key's `▶` in the
  accent, the narrow tab a full pill) and the other muted (the tab dimmed by `frameFade`): wide, `↑↓` choose the group (its
  keys follow, the selection back to the first), `→` or Enter go to its keys, `←` back; narrow (the tab bar), `←→` step the
  tabs (wrapping), `↓` or Enter go to the keys, `↑` on the first key and `←` come back; Tab toggles; `↑↓` move among the keys
  (kept in view, `selLine`); the editor takes keys first, so on an open choice `←→` change its value, Enter writes, Esc
  closes it leaving the file as it is. Enter on a key flips an on/off at once, opens a choice or a line editor checked by the kind then the rule; `d` asks `y`, naming what
  applies next; `D` asks `y` naming the group's keys config.toml holds a line for (`settingsResettable` over `FileHeld`: a refused line
  and one a flag or the env shadows too, which the confirmation says still wins, never a `PersonOnly` key, said to stay), unset one by one then read back once; theme, fade, bell and the reminder
  timings apply at once through `applySettings` and `shellConfig.retheme`, the rest at busmon's next start). `agentbus config`
  (`configcmd.go`, above the project-required exit, no broker) prints each value and its source;
  `--project` reads that project's env file for what its services see (only registry keys and the two
  per-project facts, never another line). The local LLM peer's endpoints are not registry keys:
  `[llm.<name>]` tables of `config.toml` only (`config/llm.go`, `File.Endpoints`; `url`, `model`,
  `remote`), each taken whole or dropped with a warning (a secret, user info, a query, an unknown
  key; a host other than `127.0.0.1`, `::1` or `localhost` without `remote = true`); `agentbus
  config` lists them by host and port, never the URL. `agentbus peer` (local-llm-peer step 1, package
  `peer/`) is the local model as a read-only test peer: `examples/roles.local-llm.toml` launches it through
  the adapter `scripts/local-llm-peer --spec-file <launch.json>`; the profile's `model` must equal its
  endpoint's (`Resolve`); one receiver lease from before the drain to its exit (`Bus.TakeReceiver`, then
  `Receiver.Drain` and `Deliver` under it, so the dispatcher sees rule 2 throughout); per entry (directive,
  challenge, reply; never a `wake=no` notice nor a reply from another local-llm peer; a tracked request
  accepted, then completed with the answer) a fresh turn (`Turn.Run`: the role prompt `roles/local.md`, the entry and its thread, at most
  8 tool calls, `turn_timeout`), the reply on the entry's thread, a report, its own `working`/`blocked`/`idle`;
  once the reply is sent, a failed report or status is logged, never answered again.
  An answer is cut under `CmdMaxRunes` with a note, and a reply the bus refuses for good is said, reported and
  acked (never turned again); pane lines carry no control but newline and tab, and neither they nor the answer carry a
  rune that reorders or hides text (`stripFormat`/`hidesText`: the bidi controls, the zero-width space, word joiners, the
  soft hyphen, the BOM, the deprecated, annotation, shorthand and musical format controls; the joiners, tag characters and Arabic number signs, which carry meaning, stay); errors carry the status, never the
  endpoint's body; the start's `/models` check has 5 s.
  The client follows no redirect and uses no proxy; only transport errors, 5xx, 408, 429 and 404 are retried
  (`blocked`, the entry kept, every 30 s), any other refusal fails the turn with a reply. Tools: `read_file`,
  `list_dir`, `grep` under the project root (peer-security: the template's `working_dir`, else the launch
  folder's Git top-level, never the cwd itself, an absolute path; the home from `$HOME`, else the passwd entry, else no start; `/`,
  `$HOME` and its ancestors refused, and (peer-residuals) a root at or under `$XDG_CONFIG_HOME` (else `~/.config`) or holding
  agentbus's configuration directory (`configRefusal`); no `..`, no `.git` (any case, like the denies: on a case-insensitive
  volume `.GIT` and `.ENV` open the real files, so names compare case-insensitively everywhere, fail closed),
  symlinks re-checked, then opened component by component from the root with `O_NOFOLLOW` (`openBeneath`), so a
  link swapped in after the checks is refused; directories read 256 names at a time (grep's own walk, list_dir's 501);
  regular files only; grep bounded by the turn and 20000 entries; the role's
  effective `Read(…)` denies with Claude Code's glob meaning, `~/` matched against the resolved home too, a bare
  `Read` denying everything, fail closed),
  `bus_thread`, `bus_agents`; no shell, no write, no verdict. `--check <endpoint>` asks its `/models`. Provider
  `local` is a built-in unlimited quota reader (listed by `agentbus quota` only with an endpoint). Health
  `llm-endpoint` (step 2; `health/llmendpoint.go` pure, `internal/dispatchsvc/llmcheck.go` the reader, every minute) probes
  only the endpoints the registered `local-llm` agents use (the one each peer resolved, `AgentSnapshot.Endpoint`, set by
  its own status with `EndpointFP`, its URL's fingerprint (HMAC under the host key `endpoint-fp.key` beside config.toml,
  0600, made once and linked whole: a bus reader cannot test a guessed path; no key, no fingerprint; a recorded one
  with an unreadable key is said, never ok), probed for the model the peer runs, an endpoint whose
  config.toml model or URL changed since the launch said; a snapshot
  without it matches by model), `GET /models`
  through `peer.Client` (no redirect, no proxy) within 2 s each, side by side: fail on no answer or an error
  status, warn when one answers without its model or a peer has no endpoint, ok when all list theirs; unknown
  with no such agent, an unreadable config.toml or no endpoint at all; for you on warn and fail
  (`agentbus peer --check <endpoint>`); the detail names host and port, never the URL's path; sentinel
  restarts nothing.
- **busmon's idle view** (spec `docs/superpowers/specs/2026-11-08-busmon-idle-view-design.md`, layout A, the
  person's choice): `display.idle_view_after` (0 = off, the default; 0 or 1m..24h, `fileIdleView`/`envIdleView`:
  a file value outside is refused, an env value skipped). `Model.ui.lastInput` is the poll time of the last input
  (`isInput`: key, paste, click, wheel, motion, focus; never a tick, a tail batch, a resize, a fade frame or a blur),
  the first poll's until then; `enterIdle` runs on each poll and never over `busyForModal()`, which also holds while
  the view is shown, so a due reminder or tour opens once it is left; notices wait (`noticeHeld`) and no fade
  frame is scheduled. The waking input is dropped in `update` before any dispatch (`q` never quits).
  A terminal sends the current focus as soon as reports are on (Ghostty), so while shown a focus wakes
  only after a blur (`idleFocus`, `ui.idleBlurred`, reset on each entry). `View` asks
  `MouseModeAllMotion` and focus reports only while it is shown. `idleview_draw.go` draws you (the decide + merge
  count in 5-row digits), team (agents not idle, then the idle count) and next (the plan's task in hand, then the
  first upcoming) side by side, else stacked, else one line each; the block drifts one cell a minute
  (`idleDrift`, a diagonal bounce), the strip up to 4 cells.
- **master runs in Claude Code's auto mode** (`claude-sonnet-auto`, the person, 2026-11-08: they
  switched it by hand at every start); since roles-auto-mode (2026-11-24) every Claude Code role
  but security and infra starts in auto too. Checked against Claude Code's permission-modes page before the change: in auto mode
  an explicit ask rule still prompts (master's `agent-spawn deploy` and `infra`, the person's
  approval) and deny rules block in every mode; broad allow rules are dropped on entering it, and
  master's are narrow. rolecfg refuses ask rules only with `bypassPermissions`, where nothing prompts.
  `TestClaudeRolesStartInAutoMode` holds the list, master's ask rules kept.
- **A restored pane recovers by itself** (spec `docs/superpowers/specs/2026-11-08-codex-identity-recovery.md`).
  A new process fails `identityOK` until it proves its pid through the bus; Claude Code's
  `SessionStart` hook (`roles turn end`) does it at once, and Codex's launch now carries the same
  `SessionStart` hook. For any client that does not, the wake decision accepts a pane whose
  registered process is gone when one of its foreground processes carries this agent's own
  `AGENT_BUS_PROJECT`/`AGENT_BUS_AGENT` (`restartedInPlace`, `/proc/<pid>/environ`): the fixed wake line
  only, its turn proves the pid; `/clear`, the observation and pop-done stay strict; another agent,
  or no `/proc`, is still a mismatch.
- **busmon's Projects page (M) deletes only a quiet project** (spec
  `docs/superpowers/specs/2026-11-08-projects-admin-page-design.md` §5). Quiet means: no dispatch or
  conductor lease and no live service record younger than 30 s (`bus.ServiceFreshFor`, by Redis TIME,
  any host; `stopped`, `failed`, `gave-up` and the `installed` marker never count), no active service
  here, no verified agent process alive here, no herdr workspace open here; checked at `d` and again
  just before the delete, and the lease and record part again as the guards of the delete itself
  (`bus.DeleteProjectIfQuiet`, `deleteIfQuiet`). Agents on another host are seen only through their
  dispatcher, conductor or service records: the broker has no rule that tells a suspended agent from a
  remote live one (the rule `agentbus restore` uses). On a host without `/proc` (macOS) agents are not
  checked at all, and the panel says so (master's choice, never refused); an agent check that errs where
  `/proc` exists refuses. A writer that checks nothing cannot be fenced: the scan after the delete reports
  the keys that came back, and busmon --delete exits 1. The outcomes keep their words (`deleteErr`):
  refused and failed before the delete say "nothing deleted" (with the units removed here, if any);
  a lost connection during the delete says its outcome is unknown; a failed scan after it says how
  many keys it deleted, never "nothing deleted".
- **`agentbus mem` needs no project and no broker.** It works on files under the repository
  root (`memory/` package: `check`, `new`, `sync`), so its block in `main()` sits above the
  project-required exit, like `limits` and `version`. AGENTS.md carries a generated copy of
  `docs/memory/INDEX.md` between `<!-- memory-index:begin -->` and `<!-- memory-index:end -->`:
  edit the index, run `agentbus mem sync`; `TestRepositoryPasses` fails `go test ./...` on drift.
- **`agentbus term` needs no project and no broker** (`termrec` package, herdr exit step 3):
  `record` runs a client under a PTY (`github.com/creack/pty`) and writes
  `agentstate/testdata/raw/<client>/<fixture>.jsonl` (`--out` elsewhere; `--force` replaces).
  A quiet wait needs the client to have written something, then counts from the last output or
  input (a resize is no I/O), so it never ends before a slow prompt or between a key and its
  echo; a client that stays silent until `max` gets a `quiet-timeout` mark. The header names the
  binary, not its path. A client still running when the script ends gets SIGTERM, then SIGKILL 2 s later (an
  interactive shell ignores SIGTERM). Without an emulator (step 4) the only judgement is on bytes:
  `dump --between` says what the client wrote between two marks. Tests run a fake client (the
  test binary under `TERMREC_FAKE`), never a real one.
- **`EmptyInput` is `Ready` on the current input box** (herdr exit 5d, the architect's ruling of
  2026-11-13): no separate `empty_input` pattern. Each client's Ready is anchored to the box's end
  (claude: the empty `❯` line directly above the closing rule; kimi, grok: directly above the
  bottom border; agy already was), so a second input line or text the client returned reads not
  empty (`<client>-multiline-typed`, `<client>-returned`, DERIVED until a person records them).
  `Signature.EmptyInput` adds the Dialog veto to Match's Modal one; `InputHolds(screen, token)`
  reads a token (`agentbus#<nonce>`, `/clear`) in the current input box only, also with its
  blanks and box borders removed (a wrapped line): from the box's start to the line the client's
  `box_end` matches (claude, agy: the closing rule; kimi, grok: the bottom border; codex: the first
  line out of its shaded block, read raw: an ANSI client's `box_end` sees the escapes, since a blank
  line inside codex's input is shaded too: reviewer-codex), never what a client draws under it (claude's slash menu lists `/clear` while the
  input holds `/cl`: foureyes); a box with no end on screen holds nothing. Mode 2004 is the holder's to check beside it.
  The anchoring reaches today's herdr dispatcher too: it can only wake less, never type into text.
- **`screen` is the seam over the terminal emulator** (herdr exit step 4; `screen/BAKEOFF.md` has
  the bake-off and its numbers). Production is `charmbracelet/x/vt`; gostty (a native library) is
  only the test oracle, behind the `gostty` build tag (`go test ./screen -tags gostty -run
  TestWriteOracle -update-oracle` rewrites `screen/testdata/oracle`), and
  `TestProductionLinksNoOracle` fails if a binary links it. The bake-off itself runs with `-tags
  bakeoff`. Plain and ANSI are rendered by the seam, one SGR sequence per attribute and color, so
  agentstate's signatures read the same bytes whatever the emulator. x/vt's scrollback is not
  used (about 12 KiB a line, trimmed by copying): scrolled-off lines go to a ring of rendered
  strings, and writes reach x/vt in 4 KiB pieces. Its answers to queries are drained into
  `Replies()`, else a query would block the write.
- **The holder's foundations** (herdr exit step 5a, package `holder`; nothing uses it yet). One
  function, `holder.ProjectDir`, is the run directory for the holder, the supervisor and every
  client: `$XDG_RUNTIME_DIR`, else `$TMPDIR/agentbus-<uid>`, else `/tmp/agentbus-<uid>`; each level
  (the fallback root, `agentbus`, the project) is made 0700 by `Mkdir` (which never follows a
  symlink), then read once with `Lstat`: a symlink, another owner (`owned by uid N, not you: another
  user created it; remove it or set TMPDIR`) or a mode other than 0700 is refused. `SocketPath`
  adds `holder-<key>.sock` and refuses a path past 103 bytes (macOS's 104 with its NUL).
  `service.BuildKey` is the one build key (security S7): lowered, reduced to `[a-z0-9.]`, cut to
  40, `.` and 10 hex digits of the raw id's SHA-256. Frames are a 4-byte big-endian length
  counting a type byte (control JSON or raw data) and the payload, at most 1 MiB. Control frames are
  closed sets: `DecodeControl` reads one object, refuses a duplicate key, a case-folded key
  (`encoding/json` alone would take `Kind` for `kind`), any field beyond its op's, and checks every
  value (submit `{kind, term, nonce, count}` with no text or name, start `{role, profile?,
  resume_session?, cols?, rows?}` with no argv, env or cwd). `PeerOf` reads the peer's pid and uid
  from the kernel (`SO_PEERCRED`; macOS `LOCAL_PEERPID` and `LOCAL_PEERCRED`), `CheckSameUser`
  refuses another uid both ways, and `InTree` reads a peer as inside a terminal when an ancestor is
  the holder by pid and start time; a chain that does not reach pid 1 within 32 ancestors is
  in-tree too (an unknown is refused the holder's writes, never let through).
  Step 5b, the server (`holder.Server`; still nothing uses it): one per project, a subreaper
  (`PR_SET_CHILD_SUBREAPER`, Linux), its socket 0600, a socket that still answers refused as
  another holder of the build. A connection is the same uid (`CheckSameUser`), then `hello` in the
  holder's protocol (else a refusal and the close), then one `reply` per control frame. `Start`
  builds the command itself (`TemplateLaunch`: `env ROLES_TOML=<manifest> <agent-launch> <role>
  <project> [--profile p] [--resume id]`, the role in the manifest, the profile its own or a
  `fallback_profiles` one, a resume only for a client whose resume is verified), runs it on a new
  PTY (never reused) with `AGENTBUS_TERM_ID` and `AGENTBUS_HOST`, and reports its pid and start
  time. The holder always reads the output into the emulator (and a 1 MB raw tail) and writes the
  emulator's answers to queries (DSR, DA) back, viewer or not. A terminal ends with its process
  group: on Linux the wait loop learns the leader's exit with `waitid(WNOWAIT)`, leaving it unreaped
  (so its pid, and its group's number, cannot be reused), ends what is left of the group (SIGHUP,
  SIGKILL after the grace: a child that ignores SIGHUP never outlives its terminal, reviewer-codex),
  then reaps it. The group always gets that SIGKILL: the `/proc` scan only spares the grace (a group
  that looks empty is killed at once), it never decides that nothing is left, since one scan can miss
  a process forked while it reads (reviewer-codex). `Close` is SIGHUP to the group, SIGKILL after the grace, and only while the leader is
  unreaped: a terminal that ended is never signalled again, by one Close or many, since its group's
  number may be another terminal's now (reviewer-codex). A descendant that left the group (setsid)
  is not reached; off Linux (no `/proc`) the leftovers are not ended at the leader's exit. A terminal's own pid is reaped by its `Wait`, so its exit
  status is kept; the reaper (on SIGCHLD, and a 5 s sweep) reaps only exited children it did not
  start, never `wait(-1)`. An in-tree peer is refused `start`, `close`, `submit` and an attach
  that types (`in_tree`); `submit` answers `later` until step 5d. `holder.Client` checks the
  holder's uid before it says hello. x/vt answers a program's queries asynchronously, so the holder
  pumps `Replies()` every 10 ms (`replyLoop`), not only after an output: a program waiting on its
  DSR answer writes nothing more. The subreaper is the process's, so every server's terminal pids
  live in one registry (`track`), held from the fork until the pid is recorded, and one reaper reads
  it.
  Step 5c, attach (spec 4.5, 4.6): an `attach` frame turns its connection into the viewer's: the
  reply, a first paint (`screen.Render`), then the output as data frames through the viewer's own
  `outputFilter` (security S3: OSC 52 unless `Config.OSC52`, OSC 8 links with their text kept,
  window reports `CSI 11/13-16/18-21 t`, `DCS $ q` and `+ q`, OSC 4/10-19 `?` queries, DA, every DSR
  request `CSI … n`, DECRQM `CSI … $ p`, XTVERSION `CSI > q`, kitty graphics queries (APC `G … a=q`),
  `CSI ? u`; a sequence cut across reads is read as one, and one past 1 MiB is dropped
  whole). A viewer's queue holds 256 chunks; one that falls behind is repainted from the emulator,
  never blocking the program. From the viewer: data frames are its input (an observer's are
  dropped), written under the terminal's input lock; `focus`, `resize` and `detach` control
  frames. A viewer is focused from its attach until a focus-out; an observer never is. The viewer's
  input is read as a stream (a sequence cut across frames is one): any key starts a draft and an Enter
  (CR, kitty `CSI 13 u`) ends it; SGR and X10 mouse reports, focus reports and the viewer terminal's
  replies (a CSI ending in R, n, y, c or t; any DCS, OSC, APC string) are no typing. A lone ESC waits
  100 ms for the rest of a sequence; nothing follows, it was the Escape key, counted at its own time
  (resolved by the next frame, when Activity is read, or at once on a focus-out or a detach). The most recently active non-observer sets the size. `Activity` reports
  the viewers, the focused ones, the last typing and the draft.
  Step 5d, submit (spec 4.2): the frame is `{kind, term, nonce, count}`; the holder composes the
  line (`termhost.WakeLine` with its own project and the terminal's role, or `/clear`) and judges
  the screen with the terminal's client signature (`Command.Client`, mapped to its agentstate
  profile; none: `not_ready`, never prompted). Under the input lock, which every viewer byte also
  takes (so the lock is the hold during a submit and bytes follow the CR in order): no person
  (`person_active`: a draft however old, typing within `person_quiet`, a typing viewer not proven
  unfocused, a viewer's lone ESC still inside its 100 ms wait), not left behind (`left_behind`),
  `EmptyInput` with mode 2004 on a settled screen (no output for 80 ms, else unsettled: `not_ready`), the same again after the hold, the line as a
  bracketed paste only, then the line's own token (`agentbus#<nonce>`, `/clear`) in the input box
  within `submit_wait` (2 s, the settling included: never longer): CR. Not seen: no CR, the terminal left behind, and the viewers' bytes
  stay held after the lock (`not_landed`): a queue of at most 1 MiB (past it, every further byte is refused until the hold ends,
  counted in the notice's `refused` and never delivered; the holder never stops reading a viewer,
  so its `release`, `discard` and `detach` always get through, spec r25), a `hold` notice to each typing viewer (and one that attaches), `release` delivers them
  in order, `discard` drops them; a settled screen whose input reads empty lifts the mark and
  delivers them (`leftBehindLoop`, every 250 ms). Tests drive a fake client drawn as agy's box.
  Not wired yet: `submit_wait` and `person_quiet` are `holder.Config` fields only (no
  `config/keys.go` entry, no production caller); they are registered as `dispatch.submit_wait`
  and `dispatch.person_quiet` when the holder's main lands (step 6).
  Step 6a, the adapter (`holder.Host`, `holder/host.go`; nothing calls it yet): `termhost.Spec`
  is `{project, name (the role), profile, resume_session, size}` — no argv, env or cwd (S2a). A
  `TermID` is `<build key>/<terminal id>`: `Start` goes to the current build's socket, `List`
  and `Describe` read every holder socket of the project (an older build listed as draining),
  and the other calls reach the terminal's own holder. `Submit` sends the line's kind, nonce and
  count only, and refuses a wake line built for another project or agent than the terminal's
  (the holder would type its own). It passes the termhost contract on a real test holder
  (`TestHostContract`, a fake client driven by files).
- **`AGENT_BUS_PROJECT` is required.** Both binaries die with an error if the project is missing.
  Pass `--project <p>` or set the env var. There is no global default namespace — that was the old
  pub/sub collision bug. The **one** exception is `busmon --list`, which exists precisely to answer
  "what do I put in `--project`?" — so its block in `main()` must stay **above** the project-required
  exit, and above `--reset` (a read-only query never purges). Move it down and it dies on the error
  it was written to resolve; `TestProjectsFindsALiveProject` will not catch that, only the ordering
  in `main()` will.
- **`ValidName` replaced the `ValidAgents` allowlist.** Agent names must match
  `^[a-z][a-z0-9_-]{0,31}$`; `agentbus` rejects anything else. No code change needed to add agents.
- **`ValidStates`** (`working`, `idle`, `blocked`, `waiting`, `done`) is still a hardcoded map in
  `bus.go`. Adding a state means editing that map. `waiting` (v0.12.3) means a *person* must decide:
  busmon sorts it first with ♙, fades the word `waiting` in and out (3 s, `fadeLevel`, ~10 redraws a second only while one waits; true colour only), counts it in the header and rings the bell once per new
  declaration (`tea_signals.go`, after the poll, never in View).
- **Connection resolution order** (matches the legacy `agent_bus.py`): `REDIS_URL` wins if set;
  otherwise `REDIS_HOST`/`REDIS_PORT` (defaults `localhost`/`6380`) with the password from
  `REDIS_PASSWORD`, else the password file, else `AgentBus2025!` (redis-password, `bus/password.go`:
  `PasswordFile` = `$XDG_CONFIG_HOME/agentbus/redis.env`, else `~/.config/agentbus/redis.env`, one
  `REDIS_PASSWORD="…"` line, 0600 in 0700, written by a rename; a file that exists but cannot be read
  is an error, never the default, and no error quotes its content; `LegacyPasswordInUse` reads the
  same order). Compose reads the file through `env_file` (`required: false`) and gives redis-server
  its password as a config on stdin (a shell `REDIS_PASSWORD` at `compose up` wins, then the file,
  then the default; `"` and `\` escaped; the healthcheck uses `REDISCLI_AUTH`), never on an argv.
  `setup` writes it (`password` in `setup/redis.go`) only for a fresh broker: no file, none exported nor in the checkout's `.env` (compose would use it;
  status warns about it), no
  `agent-bus-redis` container and no `agent-bus_redis-data` volume, each read for sure. `./setup.sh
  rotate-redis-password` (`setup/rotate.go`, the person's act, never sentinel's) checks everything
  first (none exported, this checkout's broker running, no `REDIS_PASSWORD` in the checkout's `.env`
  nor in any project's services env file, the current one logs in), asks (or `--yes`;
  `--dry-run`), then `RotatePassword`: new file (old kept as `.prev`), `CONFIG SET requirepass`, a
  fresh login, else the broker set back and the file put back byte for byte (an error from CONFIG SET is checked against the broker first: a login with the new one means applied; if neither logs in, or the set-back fails, the
  new file stays, the old in `.prev`: the broker may hold either); then `docker compose up -d
  --force-recreate redis` from the checkout (foureyes: the container keeps the env_file it was created
  with, so a restart would come back on the old password), a fresh login waited for; then the running
  project services restart. Its rollback test starts private `redis-server` processes (CONFIG SET
  changes a whole server, never the shared test broker), opt-in through `AGENTBUS_TEST_REDIS_URL`.
  `scripts/setup-legacy.sh` neither writes nor rotates it; its help is compared to the Go one without
  `RotateHelp`.
  A `--host` overrides `REDIS_HOST` only, and is refused when `REDIS_URL` is set; `--url` wins over both (cli-c1). Note the **non-standard port 6380** (compose
  maps host `6380` → container `6379`). `agentbus` sender identity defaults to `anonymous`,
  overridable via `AGENT_BUS_AGENT`; inside a herdr pane (`HERDR_PANE_ID`) with `AGENT_BUS_AGENT`
  unset, a command that writes as the sender is refused with the fix (A8, `identityGuard`:
  relaunch through the launcher or export it; read-only commands still run, an unknown command
  counts as a write).
- **`docker-compose.yml` binds `6380` to loopback** (`127.0.0.1:6380:6379`) so the bus is not
  LAN-reachable (the password travels in plaintext); the SSH tunnel is the only remote path. Don't
  revert to a bare `6380:6379` (= `0.0.0.0`) without a reason.
- **Attention and recap (v0.18)** — busmon derives answered `waiting` declarations only from a
  later addressed `human=yes` command or a reply in the agent's thread; open asks remain separate
  attention items. Due reminders wait until drafts and other modals clear, then group oldest-first
  and snooze locally. The `R` recap is removed (board-colours-no-request-mode).
  Global settings are in `~/.config/agentbus/config.toml`, then the legacy `busmon.toml` (or
  `$XDG_CONFIG_HOME/agentbus/`), and
  local last-visit/snooze data is atomically cached under `~/.cache/agentbus/` with mode `0600`.
- **Project health (v0.19)** — the dispatcher's separate bounded health loop writes
  `{p}:health`, transition-only `{p}:health:log`, and `{p}:health:notes` through fenced changes;
  Redis `TIME` owns persisted timestamps. Health keys do not discover a project or make
  `HasKeysBesidesDispatch` true. Missing/stale evidence is `unknown`, never `ok`; remediation text
  is static guidance. A new `fail` episode wakes sentinel once, plus one separate daily directive.
  Sentinel may restart an identified failed project service once within its budget, or refresh the
  local model table; everything else is escalated. Usage refresh is at most every 15 minutes with
  a fenced writer; model refresh is daily under a host-local lock. `redis-version` (redis-watch,
  `internal/dispatchsvc/redislatest.go`) compares the broker's INFO version with the latest Redis release
  **of its own major** (the major it runs, read from INFO; no claim about the compose tag): the dispatch
  service's `RedisRefresh` chore reads GitHub's recent `redis/redis` releases (5 s, drafts and
  prereleases skipped) once a day under a host-local lock into `~/.cache/agentbus/redis-latest.json`
  (major -> newest release, 0600; a failed fetch moves only `checked_at`, silently); warn when behind
  in its major; a newer major is never a warning, only named in the detail (changing major is the
  person's decision); unknown when the broker is unread, no release of its major is found or no check
  succeeded within 48 h. The person updates the broker; sentinel never restarts or upgrades it. `disk` (disk-check,
  `health/disk.go` pure, `internal/dispatchsvc/diskcheck.go` the reader behind injected `diskDeps`, so no test touches a real disk;
  5 min): the filesystems agent-bus depends on (docker's root from `docker info` when docker is on PATH and the daemon runs
  on this host (`dockerNotLocal`: the endpoint Docker itself reports, `docker context inspect` with no name, which resolves
  `DOCKER_CONTEXT` and `DOCKER_HOST` in its own order (checked on Docker 29; never reimplemented), a local `unix://` socket): not
  measured when docker is absent, the daemon remote or its endpoint unreadable (the note names the scheme, never the host),
  or its root in a VM, on macOS or Docker Desktop, never a host path of that name; `HOME`; `go env GOCACHE` when go is on PATH, a failed or empty answer not measured, `off` no path; the
  services' working directory, the repository, and its
  `.worktrees`; `os.TempDir()`), each device once (`st_dev`), judged by statfs's free-to-unprivileged bytes and %: warn under
  `health.disk_warn_pct`/`_gib` (10 %, 5 GiB), fail under `health.disk_fail_pct`/`_gib` (2 %, 1 GiB); the detail names each
  path, its `major:minor` and free space, the worst first; a path not measured (or a filesystem reporting no size) is
  said, unknown only when nothing was. For you on warn and fail with a command that only looks (`du -sh
  ~/.cache/go-build ~/.npm ~/.cache/pip`); `go clean -cache` is named in the detail as the person's choice
  (`DiskCleanChoice`, kept whole: the paths are cut to leave it room within the 300-rune detail), never in the copyable line; a fail wakes sentinel, which never deletes anything. `github`
  (busmon-github-check, `health/github.go` pure, `internal/dispatchsvc/githubcheck.go` the runner; 15 min, 10 s) runs only
  when a remote is on github.com (origin first): `ssh -o BatchMode=yes -o ConnectTimeout=5 -T git@github.com` and
  `git -c credential.helper= -c core.askPass= ls-remote https://github.com/<o>/<r>` with `GIT_TERMINAL_PROMPT=0`, in parallel, every command
  under `LC_ALL=C` and without any askpass program (`probeEnviron`: `GIT_ASKPASS`/`SSH_ASKPASS` removed, `SSH_ASKPASS_REQUIRE=never`;
  github-askpass: the terminal switch alone left KDE's ksshaskpass asking for a username every 15 minutes) (the answers are read by git's English messages); any answer from GitHub is reached (auth unknown),
  matched before the network errors since it may quote a repository named like one (TLS by its own phrases), only a network error failed, an unrecognised answer or a missing binary not
  judged. Both reached ok, one warn (for you), neither unknown then warn after `GitHubNeitherWarnAfter` (1 h, tracked
  in the check's memory: a restart starts it over); never fail, so it never wakes sentinel. The stall guard (spec
  `docs/superpowers/specs/2026-11-01-stall-guard-design.md`; judgement pure in `health/stall.go`, readers in
  `internal/dispatchsvc/stallchecks.go`; `dispatch.stall_after`/`clear_stall_after`/`quiet_after`, 15 min, 0 = off):
  `team-stall` fails (waking sentinel, which sends master one waking directive with the next ready task) when every
  non-dormant agent (`bus.DormantAfter`) is idle that long, each pane seen not busy by a fresh observation (none =
  unknown), nothing is open (request, accepted task, ask, gate, pause, swap, obligation, valid hand-off, mission) and
  the plan has an agent task ready whose owner is not held; person tasks only = warn `waiting-person` (for you); it
  reads `quiet-agent`'s record (warn suppresses it, unknown is unknown, `QuietOff` when quiet_after = 0).
  A `waiting` the person answered (stale-waiting, spec `docs/superpowers/specs/2026-11-06-stale-waiting-design.md`:
  `bus.WaitAnswered`, no open question and, strictly after the declaration, a `human=yes` cmd to the agent or a
  reply on its thread, or one of its asks `answered`, at its latest answer not withdrawn) is read by team-stall and
  review-queue as idle since the answer (`answerWaits`, after `readTeam` and `readOpenWork`; it reads the asks and
  2000 cmd entries only while a non-dormant agent waits, a failed read then unknown), named in the detail
  (`master's wait answered 22:30`): the 2026-11-05 stall, master's declaration never lifted after the person
  answered, is `TestAnsweredWaitNeverBlocksTheGuards`. Nothing is written: only the agent lifts its `waiting`. The plan's
  verdicts are read forward (`plan.ReadWithVerdicts`). `quiet-agent` warns (master) on a waking directive or
  escalation from master, the dispatcher or a person, delivered with its payload (an expired request never counts),
  and nothing written since by the agent on status, report or cmd (same millisecond = written), not working, held or
  seen busy; silent since before the retained cmd history = not judged; collected per agent. `clear-stall` warns on
  a valid hand-off older than its threshold, naming the clear pass's last reason (`dispatch.ClearDecisions`; reason
  `pane-focused` is for you). A warning alone woke nobody (chain-reliability): after each stored `clear-stall` or
  `quiet-agent` record the health loop's `StallWake` hook (lease token) sends the wakes the judged input owes
  (`health.ClearStallWakes`/`QuietAgentWakes`), each one waking directive from `dispatch` under `FencedCmdOnce`:
  a stalled hand-off whose reason is `health.NotIdleReason` wakes the agent with the exact command to re-declare it,
  `agentbus handoff <a> --report <id>` (never `status idle`: the wake is a prompt, and auto-state's turn-start flip
  voids the record as working since, while a new declaration is newer than that flip; `ClearHandoff.Report`), with
  no report known, or any other reason (auto-clear off included), master, once per hand-off and target (mark `stall-clear:<a>`,
  episode `<at>|<target>`); a quiet agent wakes master once per directive it went quiet on (mark `stall-quiet:<a>`,
  episode the directive's id). The health loop's `StallNotify` hook (lease token, after each stored `team-stall`)
  tells the person once per fail episode (`FencedNotifyOnceForPerson`, mark `stall` = the record's since, kept across an
  unknown pass and deleted once the check reads ok or warn): at once when master cannot act (`dispatch.CannotAct`, the escalation rule), else at twice
  `stall_after` from the episode's first since (kept in the reader's memory across an unknown pass). `review-queue` (spec
  `docs/superpowers/specs/2026-11-04-review-queue-design.md`; `health/reviewqueue.go` pure, `internal/dispatchsvc/reviewqueue.go`
  the reader) warns (master) when the same idle team (`teamIdle`, shared with `team-stall`), nothing else open (gates
  aside), owes a review: a subject approved
  within 72 h (fixed) and not done in the plan, where a reviewer who engaged with it (a verdict on it, an open gate on
  it, or a challenge under a ref a verdict on it carries) has no approve of the deciding head; the `StallWake` hook
  wakes master once per owed set (mark `stall-review`, episode a hash of the owed keys); never fail. An open gate is
  `gate-owed`'s since no-silent-wait S2 (`docs/operator-notes.d/no-silent-wait-s2.md`). `idle-implementer`
  (spec `docs/superpowers/specs/2026-11-08-idle-implementer-design.md`; `health/idleimplementer.go` pure,
  `internal/dispatchsvc/idleimplementer.go` the reader; `dispatch.idle_after`, 15 min, 0 = off) warns (master) for each
  implementer (a manifest role with the `implement` skill, `rolesWithSkill`) idle past the threshold, its pane not busy,
  its provider not held, with a board request addressed to it in state `requested`; it needs no idle team. Its clock is
  the `{p}:agents` state time, which a turn end restarts where turn hooks run (a short turn answering a wake restarts
  it: intended). It wakes master once per implementer and requested set (mark `stall-implementer:<agent>`, one
  `{p}:quota` field each, so two implementers never alternate one field; episode a hash of the name and the sorted ids):
  idle, working, then idle again on the same set wakes nobody twice. Requests only, never ready plan tasks
  (`team-stall` names those). Long warns (sentinel-warn-digest): `agentbus health warns` is sentinel's daily digest,
  one message to master, of the checks whose effective status is warn (a stale record is unknown) since more than 24 h,
  each with its age and detail (`health.WarnDigest`). `agentbus health accept <check> --as <person> <reason>` is the
  person's accept, kept in the notes hash under `accept:<check>` (so a sentinel note never replaces it and
  `HealthNotes` never reads it), Redis `TIME`: it counts only for the current warn (written at or after its since),
  holds it out of the digest for a week (counted, not repeated), then the digest lists it again with the accept. It
  changes no measured status. An agent identity refuses the accept, `--as` is required (unproved, as reload's).
  `plan-drift` (the architect's design, reports 1794586011340-0 and 1794586021722-0;
  alert only, the person approved; `health/plandrift.go` pure, `internal/dispatchsvc/plandrift.go` the read) warns master,
  never fails, on a merge of origin/main since the plan's load that no task links and no `agentbus plan ignore <pr>`
  covers, a task whose merge came from another branch than its board entry records, and a task linked to a PR while a
  later PR of its branch stem (`feat/x-2` for `feat/x`) merged after it (its own merge in the list does not hide one). It reads local git only, in the dispatch service's
  working directory, through the bounded exec (own process group, killed on its deadline, output capped at 256 KiB
  while git writes, the group killed past it,
  `-c core.fsmonitor=false -c core.pager=cat`): `rev-list --first-parent --format=%s --max-count=500
  <plan commit>..origin/main`, the plan commit refused unless it is a commit id. Only GitHub's merge-commit subject
  (`Merge pull request #N from owner/branch`) is a signal. Nothing fetches: origin/main's freshness is the newest FETCH_HEAD
  of the repository (the common directory's and each linked worktree's: FETCH_HEAD is per worktree, and the
  agents fetch in theirs) that records `branch 'main' of <origin's URL>` at the very commit origin/main
  holds; a fetch of another branch or remote, or one that saw main elsewhere, is no evidence. None, or older
  than an hour, makes the check unknown, never ok. Load the plan from a commit on main: from a
  branch, the merges of main since its fork point would warn as not in the plan. It wakes master once per drift (mark `plan-drift`, episode a hash of the drift). It writes
  nothing to the plan; a derived Done is a later step. `{p}:plan:ignore` (a set, a record key) is dropped by a new
  `plan load` and by `plan clear`. busmon shows the health pill and F5
  details. Each check has a place per status (`Definition.Place`: `Person`
  statuses with their `Command` are for you, any other warn or fail is in hand by its `Handler`, ok is fine, unknown
  not measured; `PlaceOf` adds the evaluator's fixed `Outcome.Reason` code, stored as `Record.Reason` only when the check
  declares it in `Reasons` (code → the person's command, `CommandOf`): services' spent budget (per kind against
  `ServiceBudgetStarts`, read before inactive since a spent kind exits; its command restarts only that kind) and
  `waiting-git` are for you, an inactive service or a recent error in hand, reviewer-codex and foureyes); busmon pages spec `docs/superpowers/specs/2026-10-31-busmon-pages-mockups.md`): the state line counts only
  what is for you (`! Health 2 to do`), else `? Health`, else a muted `●` for in hand, else a green `●`; F5 is the one list pattern (`listrow.go`: one line per check by place, the fine ones folded, `a` lists them,
  Enter opens a row in place, `y` copies a For-you row's command; the selection follows its check across polls). Runaway is warning-only. `cmd-delivery` judges only the consumer groups of agents registered in
  `{p}:agents` (A9, `deliveryEvidence`: a dead group's lag tripped `fail` for nobody; `agents forget`
  destroys a forgotten agent's group). Scanner, canary, key
  inventory and project-defined checks belong to later releases (password rotation shipped as
  `./setup.sh rotate-redis-password`, the person's act); health is not a security boundary.
- **busmon's footer names Enter's outcome on the main screen** (busmon-row-actions, spec
  `docs/superpowers/specs/2026-11-06-busmon-queue-triage-design.md` §5): `rowHint` (`rowhint.go`) gives,
  from the selected row's key and its `Expanded` state, the page Enter opens (`answer`, `agent`,
  `thread`, `task`, `PR`, `health`, `request`, `notices`, `full text`), the change in place
  (`expand`, `fold`, `unfold`; a Requests fold reads `ListItem.Expanded`, since `reqOpen.folded`
  is inverted by name), or `rowNoPair` (`merge:unknown`, or no row selected: an empty key), which leaves the `enter` pair out.
  `pageHint` answers with it when no page is open, in `ModeShell` only (`shellHint`; the picker
  keeps `open`), and `footerHintsOn` puts the `enter` pair first in `ModeShell`. A key outside the
  table keeps `detail`. A new row-key prefix needs its line in `rowHint`:
  `TestRowHintEveryRowAndItsOutcome` presses Enter on every selectable row of five fixtures (the
  Requests ones from `reqShell`, all closed and all open), again on an in-place row after its
  change, and holds the word to what Enter did and to every row-key kind being met.
- **busmon's header strip is a partition of For you** (busmon-queue-strip, same spec §3): `stripOf`
  (`queue_strip.go`) counts `decide` (ranks `rankAsk`…`rankGate`), `merge` (`rankMerge` but never
  `merge:unknown`) and `unread` (`unreadItems`), so `decide + merge = decisions(forYou)` and the strip
  can never disagree with the panel. A new For you rank must be placed in one chip or none, there.
  The panel's frame label is the same words (`forYouLabel`: `2 decide · 1 merge`).
- **busmon's For you holds no plan task and draws no unread line** (home-inbox, spec
  `2026-11-07-home-inbox-drawer-design.md` §3): `rankPlan` and `planItems` are gone, so a plan task
  never counts in `decide`, the reminder or the walk; the plan's `♙ N` is the header's plan item.
  One muted pointer row, `plan-next:<task>` from `nextPlanTask` (the first person task Waiting,
  else Blocked, else Upcoming), ends the panel and the empty state alike; it is no `forYou` item.
  The panel draws `forYouPanelItems` (`forYou` minus `rankUnread`); the model keeps the unread lines
  for the strip, `u` and the walk, so For you expands nothing in place.
- **busmon's plan is one board for the tab and the drawer** (plan-board, same spec §4):
  `planBoard` (`planboard.go`) gives the lines, the task items and the side panel for both; it
  replaced `planOverlay` and `planTabItems`, and the done group's `toggle` row is gone (`d`,
  `ActShowDone`, on the tab and the page). The drawer is the `ovPlan` page with `drawer` set:
  `readerRect` reads the bottom page's flag, so a page opened from the drawer stays in its frame,
  and at the wide tier `grid` does not draw Agents under it. The side panel is a frame of its own
  (`drawPlanSide`) inside the tab's frame or the page's, drawn over the narrower rows.
  The header's clickable items carry a `headerHit`; `headerLayout` returns their spans, and `click`
  hit-tests the header after closing an open reader. `tourVersion` is 5 (3: the header page; 4: the welcome page's For you line, home-inbox; 5: Useful keys with `p`, plan-board).
- **busmon's triage walk is For you's live order minus `visited`** (busmon-triage, same spec §4,
  `triage.go`): `walkNext` opens the first `forYou` row not visited (never `merge:unknown`) through
  `openForYouItem`, the function Enter uses too (an unread line straight to its message page). The
  walk's page is the reader's bottom page (`walk.serial`); `walkCheck`, run by `pop` and
  `closeReader`, ends the walk once that page has left the stack, except while `walk.moving`
  replaces it. The terminal acts call `walkDone`: `gotAnswer` with no question left, and `gotSend`
  (now returning a command) for a send to the waiting agent (a plan task's act went with its row). `n`/`p`
  on the walk's page go to `walkStep`, never `readerStep`; on an ask page they are bound only for
  that (`shellAskTable`). `busyForModal` counts `m.ui.walk`, so the reminder waits.
  When `refresh` drops the walk's ask page (answered or closed elsewhere) it sets `walk.lost`, and
  `afterUpdate` (`walkLost`) moves the walk on, since `refresh` cannot return a command.
- **History archive** (spec `docs/superpowers/specs/2026-11-01-history-design.md`, package `history/`): the
  dispatch service's chore (`dispatch/history.go`, its own goroutine beside the reconciliation, 1 min, a 5 s
  pass, 2000 entries shared a page per stream in turn, the round starting one stream further each pass) appends `history.Streams` to `<state>/history/<project id>/YYYY-MM-DD.jsonl` (UTC day of the id;
  `{"stream","id","f"}`), each read fenced by the lease and the project's id (`Bus.HeldStreamAfter`) and under an flock on that
  directory's `.lock`; its one Redis write is the claim of `{p}:project-id` (`p0a-archive-identity.md`). On start (and after a failed write or a deleted cursor) a torn last
  line is truncated and each stream's position is max(`cursor.json`, the files' highest id); no cursor and no
  day file writes the `archive restarted` gap line (`of=*`), a stream trimmed past its position one `gap` line. Every gap line is kept again in `gaps.jsonl` (`ReadGaps`; pruned with the days), and a gap matches time bounds by the stretch it covers (`from`..`to`), not its id, so `--until` never hides a hole.
  Every field goes through `health.Redact` (whole field on any hit; `SafeText` shares `health.Sensitive`).
  `history.keep_days` (90, 0 = off) and `history.max_mb` (256), pruned daily, never today's file. Bus reads:
  `Bus.StreamAfter`. `agentbus history` (`historycmd.go`, after the identity guard and before the
  broker is dialled: it needs the project, not the broker) reads the day files (`history.Open`, then `ReadDays`), then the live
  streams, `history.Merge` by (stream, id), `history.Filter` (`--agent` matches from/target/agent and a verdict's
  author/reviewer; a gap line passes an agent or kind filter it may hide, never `--thread`/`--grep`), newest
  `--limit` (200); says `broker unreachable: nothing to read` or `no archive on this host: live streams only`.
  busmon's About page (`A`, about-page, `about.go`, `ovAbout`; about-design: centred, the two-row wordmark `aboutLogo` on top (the half blocks, `GlyphUpperHalf` joined the closed set; the name in words below `aboutLogoW` + 2 cells), the subtitle, then the versions as label/value rows in one column under THIS BUILD (busmon, agentbus marked `✓ same build` or `≠ busmon`, protocol, go, the update state marked) and THIS HOST (redis, herdr, plugin), `y` still copying the flat `Lines`; about-credits (about-trim: no author line and no project row under the subtitle; the project stays in what `y` copies): at the foot, `<License> License · Copyright (c) <Year> <Author>` and `buildinfo.Source`, copied by `y` too; the pseudonym and licence are `buildinfo` constants held to `LICENSE` by `TestLicenseMatches`, never read at run time, and nothing more identifying is shown): the versions read in a command (`aboutSources`: the project, busmon, `agentbus version` beside it, protocol, Redis INFO, `herdr --version` through `HERDR_BIN_PATH`, the plugin's `herdr-plugin.toml` version (`AGENTBUS_REPO`, `buildinfo.Repo`, the binary's folder), the update check's cached `latest.json` only, never a network call, Go; `y` copies them), master and coder on a bus line, a packet travelling there and back on the fade schedule only (`animated` reads `aboutPlaying`; the run starts at the first `fadeMsg` after the open, `aboutState.start`, one cell per `aboutCell` 60 ms of frame time), still with fade off, 16 colours or no colour (`aboutMotion`), where `r` (`ActReplay`, OnPage) says there is nothing to replay; else it replays.
  busmon's History page (`H`, `history_page.go`, `ovHistory`): loaded in a command (`historyLoadCmd`: the last 3 days
  under an 8 MiB cap through `Archive.ReadBack`, which pages **by position** with a `Cursor` (day file, byte offset)
  because a day file is not in id order; `ReadGaps`; the live streams through the writer's optional
  `liveStreamReader`; the three sources kept apart in `histView` and windowed together, `window`), newest first
  under day headings (`historyBody`, short kinds below 80 cells), Enter opens an entry in the message page (`n`/`p`
  there step the page's rows, `historyStep`), `o` (`ActOlder`, OnPage) widens the window by three days (the archive read on from its cursor, the gaps read again, the live entries windowed again), `/` filters it with
  Activity's syntax on its own line kind (`lineHistFilter`, `historyFiltered`), `t` narrows it to the selected
  entry's thread.
- **Backups** (spec `docs/superpowers/specs/2026-11-01-backup-design.md`, package `backup/`, being built step by
  step): `bus/keykinds.go` classes every `{p}:<kind>` record (restored) or runtime (archived, restored only with
  `--with-runtime`), a ":*" kind one `ValidName` tail only; `TestEveryWrittenKeyKindIsClassified` scans the module for
  kinds written (literals joined with `+`, and literal kinds given to any bus function that routes a parameter into
  `StreamKey`, found to a fixpoint), so a new key is classified when it is added. `bus.DumpProject`: one `MULTI` of
  `TYPE`/`PTTL`/`DUMP` per project (`ProjectKeys`' exact prefix), only `PTTL = -1` kept. `backup.Writer`: a `.tar.zst`
  (klauspost zstd, default level, one encoder goroutine, frame checksum), `coverage.json` first, every member hashed,
  `manifest.json` last; any failed `Add` abandons the archive; `Verify` checks every member before anything is
  restored; `Run` writes a temporary file in the folder and links it to its final name (never replacing one).
  `agentbus backup` (`backupcmd.go`, above the project-required exit; `--project` only from the command line, never
  `AGENT_BUS_PROJECT`): every project of the host (broker + templates), `backup.dir`/`backup.keep` (group Backup),
  `backup list`, `--dry-run`; secrets (`redis.env`, `services/<p>.env`) only stat'ed, left out and listed.
  Retention never removes the newest archive covering a project. `agentbus restore` (`restorecmd.go`,
  `backup.Restore`): `Verify` first (member names must be clean relative paths), the broker's version not older than
  the manifest's in any part, the project's `upLock`, then `projectlive.Checks` (dispatch/conductor lease, a service active,
  the herdr workspace open, a registered agent's verified pid alive; a read that fails refuses, and so does no service
  manager unless `AGENTBUS_SERVICE_MANAGER=none`) whatever `--force`; `bus.RestoreProject` is one Lua script (leases
  absent, no archive key present unless `--force` deletes it, checked before any delete; `--force`'s keys `DUMP`ed with
  their `PTTL` then deleted; `RESTORE` under `pcall`; on error every written key deleted and every forced key put back,
  `REPLACE` with its TTL, so the project is exactly as it was); records only unless `--with-runtime` (unknown keys too); files
  after a successful Redis part, each verified against the manifest before its rename (`Walk`, `Verified`), a
  symlink's target replaced, the roles destination only an absolute clean `.../roles.toml` from the archive's
  template; the host's settings only without `--project`. Secrets (`backup/secrets.go`): `--secrets` needs `age` on
  PATH and a recipient (`--recipient` or `backup.age_recipient`, `config.ValidAgeRecipient`: an `age1…` public key),
  else refused before anything is written; a tar of `redis.env` and `services/<p>.env` is streamed into `age -r` (no
  clear text on disk) and the ciphertext is the member `secrets.age`; `restore --identity <file>` pipes it into
  `age -d -i` (agentbus never reads the key), each secret restored 0600 by the file rules, the password file only
  without `--project`. `backup.after_command` (`backup/after.go`, `RunAfter`): config.toml alone (`Key.PersonOnly`: no env,
  `MachineOnly`, `config.Set`/`Unset` refuse it; `after_env` a TOML list kept as a comma-joined string), split by
  `rolecfg.ShellSplit` and run with no shell in `backup.dir`, its own process group (SIGTERM at `after_timeout`, SIGKILL
  10 s later), the `AGENTBUS_BACKUP_*` variables, an environment scrubbed of secret-named or `health.Sensitive`
  variables but those `after_env` names; output capped at 64 KiB, each line `health.Redact`ed; run after the rename and
  before the retention, never on a refused run, its outcome in `<state>/backup-last.json` `after` per project
  (`RecordAfter`, 0600); a failure only warns. Every role denies `Edit` of `~/.config/agentbus/config.toml` (an Edit rule covers the Write tool; Claude Code never matches a `Write(path)` rule and warns about one at each launch, `neverMatches` in `rolecfg/configdeny_test.go` keeps them out)
  (shipped `[tool_rules]`), and a Claude Code launch adds the path `XDG_CONFIG_HOME` gives it (`rolecfg.ConfigDenies`,
  `//` absolute form; a relative one adds nothing and says so). `backup.schedule = daily` (`backupschedule.go`, `scheduledBackupPass`;
  `dispatch.BackupConfig`, an hourly pass only while `HoldsDispatch`): due when a project of the host has no archive
  covering it under 24 h (`backupDue`, per project), a host try-lock `<state>/backup.lock` (`backupLock`, `LOCK_NB`),
  due judged again under it, then `makeArchive` (the same as by hand, `Scheduled`: `AGENTBUS_BACKUP_SCHEDULED=1`);
  secrets only with `backup.age_recipient`, without `age` the archive is made without them and `SecretsError`
  recorded; `backup-last.json`'s `scheduled` part (`RecordScheduled`) is written only by the chore. `agentbus backup`
  warns about a defaulted `backup.dir` while `daily` is on. busmon's C page shows the three `backup.after_*` keys (Backup group, `settingOnPage`: only its
  `PersonOnly` keys) read-only: Enter says "edit config.toml yourself", `d` offers nothing. Below them (backup-page,
  `settings_backup.go`, read with the rows in the page's command: `readBackupFacts`, nothing without a HOME or XDG folder):
  the folder, `Back up now` (Enter, then `y`: `agentbus backup`, `--secrets` when `backup.age_recipient` is set and `age` is on PATH (else left out and said, as the schedule does), run as Z
  runs suspend, `startRun` in `sleep.go`: one child at a time, its own session, output in `<state>/agentbus/backup.log`,
  its last line the notice, its end reading the page again), one row per archive of this host (`backup.List`: date, size,
  projects, secrets or not), and the last runs from `backup-last.json` (errors through `health.Redact`); Enter on an
  archive opens its coverage, the restore dry runs to copy (`y`, the path shell-quoted) and what takes each project offline first (`agentbus down <p>`, its herdr workspace closed: a suspend keeps the agents and the workspace, which restore refuses even with `--force`; `backupOfflineSteps`); busmon restores nothing. Health `backup` (`health/backup.go` pure, `EvaluateBackup`; `internal/dispatchsvc/backupcheck.go` the reader; 15 min,
  for you, `agentbus backup`): per project, warn on no covering archive younger than `backup.warn_after` (168h, `0` =
  this reminder off), on the latest scheduled attempt covering it failed while `daily` (cleared by a newer covering
  archive; the age case only by one with secrets, read from `coverage.json`'s `secrets`), on its latest
  `after_command` run failed while one is set; unknown when the folder or the record cannot be read; the detail names
  the folder.
- **Notifications** (spec `docs/superpowers/specs/2026-11-03-notifications-design.md`, package `notify/`): the
  dispatch service's chore (`internal/dispatchsvc/notifychore.go`, `dispatch.NotifyConfig`, 30 s, only while
  `HoldsDispatch`) tells the person what waits, through ntfy, Discord and the desktop. Targets and their secrets are
  in `notify.toml` beside config.toml (`notify.Load`: refused whole when open to others or not the person's, its folder
  writable by no one else, opened once `O_NOFOLLOW` and judged by fstat; per target https, http only `insecure` on a
  private host, ntfy.sh by default and never `self_hosted`, a topic of 12-64 safe characters, Discord's hosts only;
  warnings carry no value; a `Target` prints only kind and name). Its one writer is `notify.Edit` (notify-guided-setup
  §4, `notify/edit.go`): by table, every other byte kept (every `[..]` or `[[..]]` line is a boundary, only a
  `[kind.name]` part is editable, any other is kept verbatim; the comments right above a header are its table's);
  the targets after an edit must be those before it changed by the edit's own ops, every other target with the same
  values (a rename keeps its own), or nothing is written; values
  judged by `parse` (Load's rules) and TOML-encoded
  before any write; a refused, unparsable or swapped-folder file never touched; `flock` on `notify.toml.lock`, size
  and mtime compared at the rename (`ErrChanged`); a 0600 temp file renamed over it, the folder synced; loaded again,
  and the old bytes put back (or a new file removed) when an added or renamed target does not load. `notify.Explain`
  turns a send's `SendError` into the setup's plain sentence (a TLS failure is the reason `certificate`), and
  `internal/agentcaller` is the agent-caller rule both binaries share. Its CLI callers (step 2,
  `cmd/agentbus/notifysetup.go`): `notifications setup` (questions on `/dev/tty`, refused when stdin is no terminal),
  `add ntfy|discord|desktop` (a drawn topic, `notify.DrawTopic`; a token or webhook from a file, `-` or
  `--webhook-stdin`, never an argument, and an unknown flag is a usage error that echoes nothing; `http` only with
  `--insecure`), `remove` (asks on the terminal, or `--yes`; `notify.on` goes off only on the person's yes), `rename`
  (the header, `notify.targets` and the `notify-last.json` record, `Last.Rename`) and `show-topic`; `add` turns
  `notify.on` on and lists the target, then tests it (exit 0 delivered, 2 written but failed, 1 nothing written, a
  malformed command line included). A
  topic, its link and its QR (`notify.QR`, half blocks drawn black on white, rsc.io/qr, L, up to version 6) go only
  to `/dev/tty`: without one, stdout says to run `show-topic` on a terminal. All five refuse an agent first
  (`refuseAgent`: `AGENT_BUS_AGENT`, an agent ancestor, an unreadable broker) and every role denies them
  (`rolecfg.NotifyWriteDenies` in the shared rules and a drafted role's own; the launch adds the `--project`/`-p`
  spellings, `NotifyProjectDenies`). They also refuse any global `--project`, `--host` or `--url`, before or after `notifications` (`globals.given`; an
  empty value is refused before any command, exit 2)
  (reviewer-codex: `agentbus --host x notifications add …` would escape the plain deny), so the plain deny covers
  every spelling that runs; `status` and `test` keep accepting them, but `test` refuses `--url`. Every role also denies its
  Read/Edit and `Bash(agentbus notifications test*)` (no wildcard before the words: it would deny prose), and the
  command refuses `AGENT_BUS_AGENT` or a process under a registered agent's verified pid in any project (so on Linux
  it needs the broker); a backup secret. The settings are `notify.*` (group Notifications, config.toml only, list keys
  `Key.List`). Events (`notifyfacts.go`, never an agent's text in a summary line): open asks, `waiting`
  declarations not answered (`bus.WaitAnswered`, stale-waiting: an answered one is no event and no longer
  silences a prompt; the cmd stream is read only while an agent is declared waiting), plan tasks waiting for the person (episode `plan:<id>`, first seen in memory), team-stall at fail
  (a stall only; the stall guard's own notice is never an event), other fails, for-you warns, `for=person` notices,
  prompts by the desktop ring's rule. `notify.Decide` is pure: a target's first pass records everything standing as
  `baseline` and sends nothing; then the due events without a field (delay, kinds, pause = fail only, quiet hours =
  `quiet_exempt` only, past `max_per_hour` fail/stall only), one message per target, `full` detail (`notify.Scrub`) only
  to a private target (desktop or `self_hosted`); fields pruned when their fact or target is gone, never by age.
  `{p}:notified` (`bus/notified.go`, fenced; runtime, ignored by `HasKeysBesidesDispatch`) holds kind, episode, target
  and time only; a field is written after that target's success (at least once). A pass with any failed read sends
  nothing and records the source in `<state>/notify-last.json` (host-wide, under the flock `notify.lock`: latest 20
  outcomes per target apart from the counted hour; a send's hour reserved under the lock, given back if it fails).
  The dispatcher's own prompt ring is skipped (`PromptConfig.Skip`) only for an episode that began after a listed
  desktop target's baseline. Health `notifications` (5 min, for you, never fail); busmon's C page shows the group, then
  `Set up ntfy|Discord|the desktop`, then one selectable line per target (`notifyTargets`, never its URL). Enter on a
  set-up line opens the guided setup (notify-guided-setup step 3, `notify_setup.go`, `ovNotifySetup` in its own
  `ModeNotifySetup` table): four steps, nothing written before the last, which writes through `notify.Edit` (an edit
  after `e` removes the old table in the same edit), lists the target and turns `notify.on` on (`nsList`), then tests
  (`nsSend`) and says the outcome by `notify.Explain`. A field being edited takes every key but tab, enter and esc
  (esc puts its value back); a paste goes whole into it, a newline ends it; masked fields draw `••••` and a count. The
  code is `notify.QR` in cells drawn black on white (`Seg.QR`; reverse under NO_COLOR), beside the steps when the
  page has 26 rows and is not narrow, else on `c`. A target line opens its page: `t`, `n` (rename, the record moves),
  `x` (modal y/n; when that leaves no target listed, a second modal asks to turn `notify.on` off, which only y does),
  `s` (the topic and code until any key, that key consumed). A step with one field takes a paste without a tab first. `?` on step 1 opens the old read-only template page
  (`settings_notify_assist.go`). The page refuses an agent: `AGENT_BUS_AGENT`, an agent ancestor, or agents that
  cannot be read (`nsAgentCaller`, `internal/agentcaller`; busmon's tests stub it in `TestMain`, never the broker). One HTTP client: no redirect, no proxy, 10 s, a 429 waited once (seconds
  or a date, at most 60 s), a 5xx retried twice; errors name the target and status, never the URL or body.
- **Liveness is passive** — there is no heartbeat stream. busmon shows the age of each agent's
  last declared status as a freshness bar (empty after `staleAfter` 10m, atop
  `cmd/busmon/main.go`) and never infers `offline`. Agents are one-shot CLI calls, so each
  status/report publish *is* the heartbeat; don't add a heartbeat unless agents become long-running
  daemons.
- **`Bus.Tail` uses XREAD (no consumer group)** — it never touches group cursors, so busmon never
  competes with `agentbus watch` for cmd entries. `Bus.WatchCmd` uses XREADGROUP with the group
  name set to the agent name, giving at-least-once delivery across one-shot restarts.
- **Stream length is capped** at ~1000 entries per stream (XADD MAXLEN ~ in `stream.go`). Older
  entries are trimmed automatically; the busmon backfill on startup replays only the last `--limit`
  of whatever remains (default 25; `--limit 0` for all).
- **`busmon --reset` is `XTRIM`, not `DEL`.** `Bus.Purge` trims each stream to `MAXLEN 0`, so the
  visible history is wiped but consumer groups (cmd at-least-once cursors) and the
  `armed`/`pilot`/`gate` keys **survive** — don't switch it to `DEL`, which would reset cmd delivery
  state. The confirmation reads stdin **before** the TUI starts; a piped/non-TTY stdin counts as
  "no", so `--reset` never purges unattended without `--yes`. **`busmon --delete <p>` is the `DEL`**
  — the deliberate opposite: it retires the project, so consumer groups, leases and every hash go
  with it. `--reset` clears a project you are keeping; `--delete` removes one you are not.
- **`ValidName` in `bus.ProjectKeys` is what stands between `--delete '*'` and an erased broker.**
  The `SCAN MATCH` glob is built from the caller's string (`project+":*"`), so the name is validated
  **before** the client is touched — `TestProjectKeysRejectsGlobsBeforeDialing` passes a nil client
  on purpose, so a guard that ran too late would panic rather than pass. The trailing colon also
  makes the prefix exact: `demo:*` never reaches `demo-2574:status`, so a delete cannot take a
  same-prefixed sibling with it. Never build that glob from an unvalidated string.
- **The verdict ledger is the audit source of truth, the gate is just a lock.** `verdict` writes
  `{p}:verdicts` unconditionally (self-approvals included — the roll-up ignores them, but the record
  stays). The roll-up rule: APPROVED iff the latest independent approve (reviewer ≠ author) is newer
  than any reject. Don't gate "was this approved?" on the `{p}:gate:{agent}` hash — that only holds
  *open* challenges; query `agentbus verdicts` instead. And never close a stale gate with a verdict
  of your own (it counts as an approve): `agentbus gate close` leaves a trace that is not a verdict.
  busmon's For you lists a gate only when it concerns the person (`personGateItems`: the person
  opened it, or it holds the person, read as `personGates` when the person is no agent); a review
  between agents never counts in the strip's `decide` chip.
- **A plain `subscribe` acknowledges older entries unseen; `--drain` does not.** With no
  `--since`, `subscribe` floors at the server's "now", so everything that waited for an unarmed
  agent is ACKed without output. That is why a woken agent must run `subscribe --drain` — keep the
  wake text and the skills pointing there, never at a plain `subscribe`. One exception (v0.14.2,
  `Bus.WatchCmdDeliveryFromNow`, `keptForPerson`): a person's waking entry to that agent
  (`human=yes`, not `wake=no`, retained, within `DefaultHorizon`) is delivered, so an answer that
  arrives while the agent re-arms without its cursor is never lost. An explicit `--since` keeps
  the strict floor.
- **An unverified `status` never overwrites a verified identity.** Every `{p}:agents` write goes
  through `putSnapshot` (`bus/ident.go`, one change guarded on the entry as read, `mergeSnapshot`): a status
  with no pid keeps the stored pane/pid/pid_start/boot_id/terminal, a verified one replaces them, an
  older entry never regresses state, `bind` changes only the identity, and a verified status
  replaces the identity only if it is newer than `ident_ts` (the last proof). Don't write the
  snapshot with a bare HSET — Codex's app-server env carries another session's `HERDR_PANE_ID`,
  and a blind write would erase the bound pane. One runtime per agent name.
- **Quotas (v0.13): first-party readers behind one contract, policy in the dispatcher.**
  Package `quota/`: `Reading` (provider, windows: used %, reset, minutes; observed_at vs
  collected_at; unknown/unlimited) and readers — Claude first via the CLI's `get_usage` control
  request (claude-usage-probe, `quota/claudeprobe.go`, `quota.claude.probe`, on by default: `claude -p`
  in stream-json from an empty temp dir, `--setting-sources local --strict-mcp-config`, hooks off, no
  session kept, the account's `CLAUDE_CONFIG_DIR`, 20 s bound, process group killed after the answer;
  at most once per 5 min per account, a failure cached too, in `~/.cache/agentbus/quota-claude-usage-<hash>.json`;
  `five_hour`/`seven_day` → `5h`/`7d`, `weekly_scoped` → `7d-<model>`; Source `cli-usage`; the SDK
  calls the request experimental, so `rate_limits_available: false`, an unknown answer or a failure
  falls back, and per window the newer observation wins), then via `agentbus statusline` (Claude Code's
  `statusLine` stdin `rate_limits` merged into `~/.cache/agentbus/quota-claude.json`, plus a
  transcript backstop for a live rejection), Codex via `codex app-server` `account/rateLimits/read`
  (session logs as fallback), declarative file readers (Grok's billing log line is one, built in),
  an external command, unlimited; configured in `~/.config/agentbus/quota.toml`. No reader opens a
  credential. Log backstops (kimi-quota, `quota/kimi.go`, `quota/agy.go`): Kimi Code (`moonshot`)
  from `~/.kimi-code/sessions/*/*/logs/kimi-code.log` only (8 newest, 7 days, 256 KiB tail): a
  `5-hour`/`weekly` usage-limit hit is that window at 100 %, voided by any later `llm response`
  (`AvailableAt`); Kimi states no reset, so it is the honest upper bound newest hit (after the last answer)
  + the window's length, and a `billing cycle` hit (no length) stays unknown. agy (`google`) from
  `~/.gemini/antigravity-cli/log/cli-<date>_<time>.log` (glog, year from the name): `RESOURCE_EXHAUSTED
  (code 429) … Resets in <d>` holds until that stated reset; agy logs no proof of an answer, so
  nothing voids it earlier, and the quota may be per model: `kind = "off"` is the escape. The dispatch service (`serviceQuota` → `dispatch.QuotaConfig`) collects every minute,
  publishes `{p}:budget` (`windows` etc., additive) and acts in `dispatch/quota.go`: warn once per
  window and reset, hold a provider's agents (`{p}:quota` marks; no prompt, no escalation; quota-repeat: a reset read within
  60 s of a mark's is the same window, `quota.SameReset`, since OpenAI reports one window's reset a second apart from
  reading to reading, the stored value kept; the warn, hold, held-window and long-hold marks, the statusline merge and busmon's held-window mark and pace
  sample use it), pause
  for the coordinator's provider (`FencedQuotaPause`, never replacing another pause). Agents carry
  `client`/`provider` from the launcher's env. Unknown or aged (>30 min) readings never act; every
  write is fenced. A hold ends only when the window that set it is read under the threshold, renewed or past its reset (v0.15.3: an aged reading of it is not set aside for another, lower window). A limit hit read from a transcript is void once the API has answered since
  (v0.14.6: `servedAt`, `Reading.AvailableAt`): with no window to read, a recent answer ends the
  hold and the coordinator's quota pause at once (a reset granted early), and `FencedQuotaUnpause`
  sends master the resume directive like `FencedResume`. v0.15: when a hold ends (released,
  served again or reset passed), the provider's agents with an `accepted` board task or a declared
  `working` get a resume directive, and the escalation target one `wake=no` notice, each once per
  episode (`FencedCmdOnce`/`FencedNotifyOnce`, `bus/once.go`: entry and `resumed:<p>:<agent>` mark
  in one script; the episode is the hold's reset; written before the hold mark is deleted). The
  dispatcher's own quota pause is reconciled even when nobody uses its provider any more: if the
  coordinator now runs on a free provider it ends (`FencedQuotaUnpauseWhy`), on a held one it is
  replaced (`FencedQuotaRepause`, exact record, no resume). A hold whose reset is more than
  `LongHold` away (2 h, `AGENT_BUS_QUOTA_LONG_HOLD`, `0` = off) sends one message per episode
  (`longhold:<p>`): a directive to master naming the held agents with work in flight (master asks
  the person, then `agentbus swap`), or, for master's own provider, a `notify` for the person
  (busmon's pause segment adds "long pause, see Activity"). **`agentbus swap <role> --profile
  <p> [--now] [--force]`** (`cmd/agentbus/swap.go`) replaces an agent by its role on one of its
  `fallback_profiles` (`rolecfg`: schema 2, defined, not its own profile, another provider, at
  most 3; `agentbus roles fallbacks <role>`): everything is checked before anything is closed
  (profile, client on PATH, live verified identity, not its own pane, no open challenge on either
  side — `Bus.ReviewsOf` scans every gate — no mission attempt in progress, no running turn
  without `--now`), then the swap intent `{p}:swap:<role>` (`SET NX PX 180000`; the dispatcher
  neither prompts nor escalates nor resumes that agent), `herdr pane close`, the old pid gone,
  `agent-spawn <role> <p> --profile <p>` with `AGENT_LAUNCH_REQUIRE_BIND=1` (a failed bind is
  fatal), the proof (new pid alive, new pane, the profile's client and provider), and only then
  the resume of its work (`Bus.CmdOnce` on the episode's `resumed:` mark when its provider is
  held). A failure after the close prints the recovery (`agent-spawn <role> <project>`). busmon
  flags `swapping`. v0.15.1 (`bus/swaplog.go`): every swap is in the ledger `{p}:swaps` (`begin` in
  the same script as the intent, `done`/`back` with the fallback state `{p}:fallback` at the proof,
  `failed`/`warning` on every failure path, a `begin` without end and without intent read as
  interrupted and closed by the next swap); `swap --back` returns a role to its own profile and
  model (refused only when profile, client, provider and launched model all match); `agentbus
  retire <role>` closes one role's tab with the same checks (not `shutdown`, which is team-wide;
  pop-auto-retire, spec `docs/superpowers/specs/2026-11-03-pop-auto-retire-design.md`: the dispatch
  pass `popRetirePass` judges every pop (`AgentSnapshot.Tier` from the launcher's `AGENT_BUS_TIER`,
  set only with a proof) with the pure `dispatch.PopDone` over `ReadPopFacts`. Since pop-retire-auto
  (decision 2026-11-13-dispatcher-ends-done-pop) the dispatcher ends a done pop itself where the service
  reaches herdr (`withPopEnd`: a session named in the env, `relaunch.ServiceHerdr`): `popEnd`, the
  steps of `retire --forget` with every write fenced (`BeginAutoRetire`, `AutoRetireHeld`,
  `EndAutoRetire`, `FencedLogSwap`, `FencedRetireSwap`, `ForgetIfClearFenced`), by `dispatch`, never a
  boot role or a running turn; its herdr pane close is bounded (10 s, `serviceClosePane` over
  `relaunch.ServiceHerdrContext`, the herdr process group killed at the deadline), so a hung herdr
  never holds the pass; master gets one wake=no notice once ended (`PopEndedText`), the waking
  directive with the reason once it failed after the close (`PopEndFailedText`), nothing on a wait
  (a turn, a wake being typed, a re-judgement that no longer holds: the next pass judges again); one
  per episode (mark `popdone:<a>`). Without a herdr session it sends master one waking directive per
  idle episode (mark `popdone:<a>` = the declaration's `ts`); master runs
  `retire <role> --forget --episode <ms>`, which re-judges the whole predicate before its `begin`,
  after it and before the close, holds a `kind=retire` intent with a nonce (only that exact intent
  passes), then `Bus.ForgetIfClear`: one script that unregisters the pop only if the stored
  registration is still that pid, start and episode and nothing waits (pending, unread with no
  floor, open ask, owned board task not `done`, gate), and keeps its consumer group so a respawn
  reads on; busmon drops a row whose agent was registered and has left `{p}:agents` (unless an armed
  subscriber still listens), so a retired pop leaves the Agents panel at the next poll instead of
  showing its last state until it turns dormant, and the dispatcher's rule 6 stays quiet (no "no
  snapshot, escalating") for a role whose last ledger entry is a retire that forgot it
  (`Bus.RetiredForgotten`): its kept group waits for a respawn (retire-forget-roster); `dispatch.pop_retire`/`pop_retire_after` (on, 15 min), busmon `done Nm`/`retiring`,
  health `pop-done`; pop-closed-by-hand: a plain `retire` of a pop ends with the same `ForgetIfClear`
  under a retire intent (a boot role never), and a pop closed by hand, its verified process proved gone
  (`dispatch.ProcGone`: only `ErrNoProcess`, a pid readable `/proc` lists no more, or a recycled pid; any
  other read error proves nothing, so macOS never) and herdr knowing its pane no more (`PopFacts.Closed`), is
  judged by the rest of `PopDone` (not its state, hand-off or pane; its delay still) whatever it declared,
  master told with `PopClosedText`, which names a pending hand-off's report to read first, and `retire
  --forget` accepts it with nothing to close; an unreadable process refuses either retire);
  `agentbus swaps` lists the ledger (a reload's entries tagged `[reload]`). Lifecycle-3a: a reload
  (`agentbus reload`, part C) holds the same intent with `kind=reload` (`SwapIntent.Kind`,
  `SwapKindReload`), so every swap rule of the dispatcher applies unchanged; its `begin` carries the
  kind and is refused when the role has no `{p}:agents` snapshot (`ErrNoSnapshot`, in the intent's
  script: a deleted project is never revived, and tab mode, which has no services marker, still
  reloads), it ends with `reloaded` (`FinishReload`, never the fallback state), an interrupted one is
  closed as a failed reload (`closeInterrupted`), and busmon flags it `reloading` (`SwapIntents`).
  Self-repair step 2 (`bus/selfrepair.go`): the watcher's intent is the same key with
  `kind=self-repair` and a nonce, fenced by the dispatch lease token (`BeginSelfRepair`, refused
  `ErrNotHolder` without the lease, `ErrNoSnapshot` for a role with no snapshot, `ErrSwapInProgress`
  next to any intent); `SelfRepairHeld` re-checks nonce and lease before the split; `EndSelfRepair`
  deletes it only for the holder and its own nonce (`ErrNotOwnIntent`), and a lost runner's intent
  waits out `SwapTTL`. `up` (and `up --resume`) skips a role whose intent is held, of any kind:
  `coder: skipped (self-repair in progress)`; an unreadable intent is said and not checked, as an
  unreadable `{p}:agents` is.
  Self-repair step 3, the settings (`config/keys.go`, read by `agentbus config`, busmon's C page
  and, since step 6b, the dispatch service at its start): `dev` is development mode, a **top-level** key (`dev = true`, above every
  table; `config.Set` writes such a key after the last top-level one) or `AGENT_BUS_DEV` (1 on,
  0 off, anything else skipped); it only unlocks values, never weakens a check, and busmon's
  header says `dev` while it is on. `dispatch.self_repair` (`AGENT_BUS_SELF_REPAIR`, on | off |
  shadow, default on) has `Key.DevOnly = shadow`: outside dev, from any source, it resolves
  `Invalid` with `Resolved.Why` naming the key (`devChecked`); a file's refusal is also a
  warning of that file at its line (`Resolver.Warnings`). It is also `Key.FailClosed`: a file
  value its rule refuses (`self_repair = false`, a typo) resolves `Invalid` at its line instead
  of falling to the default `on` (foureyes). Read it only through
  `config.SelfRepairMode`, which reads a refused switch as `off`: `Get`'s value for an invalid
  key is the default, `on`. The budgets `dispatch.self_repair_every` (30m) and
  `dispatch.self_repair_per_day` (3) take only values above 0 (an env 0 is skipped).
  Self-repair step 6b, the shadow (`internal/dispatchsvc/selfrepairchore.go`, `dispatch/selfrepairchore.go`):
  the dispatch service reads the switch once at its start (`serviceSelfRepair`). Only `shadow`
  runs a pass, every 15 s while it holds the lease: the template's agent tabs, a death counted
  per episode (`pid:start`) from its first read (the grace is Redis `TIME`), herdr read only when
  one is dead (`relaunch.ServiceHerdr`, then `FindWorkspace`, `WorkspacePanes`, `JudgeTab`), then
  `selfrepair.Decide`, and one fenced `would-relaunch` per death (`LogWouldRelaunch`). Health
  `self-repair` is registered in every mode, the service's only (a foreground `agentbus dispatch`
  has no services env to reach herdr): `off` and `on` say so; shadow reports its last pass,
  unknown past 2 min without one. A would-relaunch is not an end: `Interrupted` looks past it.
  Self-repair step 7a, what acting needs: a self-repair ends with
  `FinishSelfRepair` (`relaunched`, the proof, or `failed`, kind `self-repair`), its entry and the
  end of its own intent in one script fenced on the lease and the nonce; an intent already expired
  still gets the entry. The budget is its own record, `{p}:selfrepair` (a record key: a crash loop
  must outlive a restore), never the ledger, whose reads see only its last 1000 entries
  (reviewer-codex): `attempts:<role>` (each begin's Redis `TIME`, appended by `BeginSelfRepair`'s
  script), `failed:<role>` (a failed finish's episode, appended by `FinishSelfRepair`'s: no retry
  for it, the newest 64 kept). Attempts are dropped by age, never by a count below a day's budget
  (`self_repair_per_day` takes any positive number, reviewer-codex): the begin's script keeps those
  of the last 24 h by Redis `TIME`, at most 4096 (a role can make 720 a day, one per 2-min project
  pause). And `crashloop:<role>` (`MarkCrashLoop`, fenced, set once
  so the escalation is sent once); `SelfRepairPast` reads them. `agentbus self-repair reset <agent>
  [--as <person>]` (`ResetSelfRepair`) deletes the three for a registered agent. Only master or a
  person runs it: the caller is the registered agent one of its ancestor processes is (verified pid
  and start), else the agent `AGENT_BUS_AGENT` names, and any other agent is refused, `--as` or not;
  with no agent, `--as` names the person (unproved, as reload's). `relaunch.Options.Fence`
  (`Deps.Fence` for `Role`) is read right before an agent's split or tab create, after its tab is
  judged: an error relaunches nothing for that role (`coder: not relaunched (…)`); the dry run
  never reads it, and `up` and `reload` set none.
  Self-repair step 7b, on mode acts (`internal/dispatchsvc/selfrepairact.go`): `on` (the default) runs the pass
  as shadow does, then applies the one decision it allows (master first, then the oldest death). A
  relaunch takes the role's intent (`BeginSelfRepair`, a fresh nonce; an intent already held skips it),
  runs the service entry (`relaunch.ServiceRole`: herdr on the services' env file's session, up's project
  lock, the template's tab) with the fence `SelfRepairHeld` read right before the split, then proves it
  for 60 s (a new pid alive by its start time, in a new pane, on the role's own profile's client and
  provider: reload's `replaced`), and ends it with `FinishSelfRepair`. Proved: `relaunched`, and one line
  to master (`self-repair: coder relaunched (pid A -> B, pane P -> Q, resumed <8 chars>), it was dead
  70s.`). The proof decides, the relaunch's error or not (`Role` can err after the new agent came up,
  its old pane not closed). Not proved (its tab never settled, herdr refused, the fence, no process): `failed`,
  one escalation to master with the recovery line (`agent-launch <role> <p> --resume <id>`), the desktop
  rung, and no retry for that death (`Decide` reads it `failed`). A spent day marks the crash loop
  (`MarkCrashLoop`): master told and the desktop rung once, nothing more until `agentbus self-repair
  reset`. A report (an optional role's missing tab, a client without a verified resume, no proved
  session) goes to master once per death, never acted on. Every message is `FencedCmdOnce` (mark
  `selfrepair-done|failed|budget|report:<role>`), and is sent until it is written (reviewer-codex): a
  relaunch's or a failure's message is recorded by its finish's own script (`FinishSelfRepairOwing`,
  `owed:<role>:<ledger id>` in `{p}:selfrepair`, one field per end, its own ledger entry's id, so a later
  end, of another death or of the same one after a reset, never replaces one still owed), delivered at each
  pass, oldest first, once per end (the ledger id is the send's episode), and acknowledged (`AckSelfRepairOwed`, fenced, only
  while unchanged) once written or found already written; of any age, a reset keeps it, and
  master being swapped holds it back without counting it written. A crash loop's is sent each pass while
  its mark stands (episode the mark's Redis `TIME`, `SelfRepairRecord.CrashLoopAt`). Only the send that
  writes rings the desktop. The pass runs the relaunch in its
  own goroutine (the dispatch chore), so a minute's proof never delays a wake. The death count stays in
  the service's memory: a dispatcher restart restarts a death's grace (conservative). busmon's row line
  (`relaunched by self-repair HH:MM`) is not built yet.
  `services.start_at_login` (off, the machine's file only; step 9, `service/login.go`): `agentbus up`
  writes its units for it and enables them after the install (`LoginStart.Enable`), or, off, disables
  an enabled project **before** the install (systemd disables by the `[Install]` section the new unit
  would lose), and one whose state `is-enabled` cannot say is disabled anyway; a disable that fails
  stops `up` before any unit is rewritten (`is-enabled` exits non-zero for `disabled`: its output is read); `agentbus service login` applies it to every installed project. systemd: the
  `[Install] WantedBy=default.target` suffix plus `systemctl --user enable` (never `--now`, never
  linger); `service remove` disables a unit `is-enabled` says starts at login, or cannot read. A project counts as
  enabled when ANY unit starts at login, so the option going off disables every unit (a half-failed enable, a unit
  disabled by hand). launchd: a copy of the job's plist in
  `~/Library/LaunchAgents`, kept in step by every install; a file there agentbus did not write
  (without the "Written by agentbus up" mark) is never changed or removed. No backend: `up` warns,
  `service login` exits 1 with "no service manager to start at login". The C page shows the five in Services (`servicesOnPage`), offers `shadow` only in dev
  (`settingRow.Choices`), and keeps a refused `shadow` line editable.
  Lifecycle-3b, `agentbus reload <role> [--fresh] [--dry-run] [--reason] [--as <person>]`
  (`cmd/agentbus/reload.go`): who may (sentinel any role but itself on an observed update, master
  last and only with no other pilot driver; master only sentinel; a person anyone by an explicit
  `--as`, which also passes the identity guard), `AGENT_BUS_RELOAD`, the registry's `sentinel.reload` (auto-reload, `service.ReloadPolicy`: caller's env, else the
  project's env file, per project so above the machine's file, else `config.toml`, else `on`; an unknown env value reads on, as always; `up --reload on|propose|off`; `propose` and `off` leave only a person's `--as`), a preflight that changes nothing (verified live
  identity, not its own pane, not on a fallback, `reloadOpenWork` = swap's `openWork` plus an
  `accepted` board task and, only with `--fresh`, its own open ask (a resume keeps the conversation and
  the ask is in Redis), declared idle, no wake typing, a proved Claude Code session unless `--fresh`,
  and `planRelaunch` before the kill: inside herdr, the workspace open, one template tab, or for a pop
  (`tier = "pop"`) agent-spawn and the caller in the project's workspace; a pop comes back through
  `agent-spawn <role> <p> [--resume <id>]` with the bind required (`spawnPop`), as swap does), the intent and a second readiness read, SIGTERM to the re-checked pid (never
  SIGKILL), `relaunchRole` (up's lock and relaunch, the role's tab only, resuming `IdentSession`; after the
  exit it re-reads the tab, bounded 20 s, until `judgeTab` — up's own rule — reads a relaunch, since herdr's
  view lags the exit, and a tab the relaunch skips is an error, not a minute of waiting for proof),
  the proof (`replaced`, plus after an update episode a `client_fp` hashing to the installed
  version), `reloaded`; every failure after the intent is a `failed` ledger entry with its
  recovery. Tool rules: sentinel `agentbus reload *`, master `agentbus reload sentinel`, and a shared
  deny on `agentbus reload *--as*` / `agentbus * reload *--as*` for every role (busmon-reload-deny),
  so an agent cannot skip the caller table or the `off`/`propose` opt-outs by naming a person.
  Defence in depth, not a boundary: the client matches command text (another spelling, a wrapper or
  a script runs it), and a person's own shell has no such rule.
  A fallback record keeps `held_episode`, and the release of that
  episode earns master one `back:<p>:<role>` notice; its own provider stays watched. The launched
  model (`AGENT_BUS_MODEL`) is part of the verified identity (`AgentSnapshot.Model`, set only with a
  proof). `agentbus roles doctor [--publish]` compares configured (roles.toml, the current profile),
  launched (bind, else the live process's `--model`) and used (Claude transcript, `usage.ReadUsedModel`)
  models; `--publish` leaves verdicts in `{p}:doctor` for busmon's `model≠` flag (only for the judged
  pid). Claude aliases (`opus`, `sonnet`, `haiku`) are the default in roles.toml; an alias launched as
  an id of its family is never drift. busmon flags `fallback <profile>`. v0.15.2, package `models/`:
  the machine's model table (`~/.cache/agentbus/models.json`, `agentbus models [--refresh]`, no project,
  no broker) read from each client's own free catalogue (Codex `$CODEX_HOME/models_cache.json` with
  its priority, visibility and `upgrade`; Claude Code's aliases plus the model keys of `.claude.json`,
  a *partial* catalogue, so an id missing from it is never `gone`; `grok models`; Kimi's
  `config.toml`; `agy models`, whose other-maker rows carry `family`). No reader opens a credential.
  Tiers (frontier, workhorse, fast, legacy) come from the sources' own words, else
  `~/.config/agentbus/models.toml` rules; a failed read keeps the last good rows, and only a
  successful read under 7 days judges. A schema-2 profile may set `tier` instead of `model`
  (never both): the launch resolves it (`rolecfg.ResolveTier`: the source's default row of that tier,
  else the first in source order) and exports `AGENT_BUS_MODEL_TIER`. The doctor adds `gone` and
  `newer` (only on stated evidence: `upgrade`, generation words, a models.toml family order).
  setup.sh refreshes the table at the end of an install (`AGENTBUS_SETUP_NO_MODELS=1` skips it; the
  installer tests set it); the sentinel refreshes it daily. busmon shows a gauge per provider and `held`. `refresh` no longer reads ccstatusline
  nor writes `{p}:budget` (the service replaces that hash as a whole).
  Model detection (spec 2026-11-08-model-detection-design.md): the table remembers (`seen`,
  `events` capped at 200, `aliases` per provider, `source_at`, `clients`); `agentbus models
  --changes [--since 7d]` lists the events newest first; `agentbus models check [--json]` judges
  every roles.toml profile and fallback, used or not (`ok`, `gone`, `newer`, `newer?` = a listed
  higher version not stated as a successor and never a failure, `not listed (partial)`,
  `untiered`, `unknown`; exit 3 on gone, newer, untiered); `roles doctor --agent <name>` shows one
  row. Under a role that pops (master), a `pops:` line lists the agent-spawn rules its session starts
  with (`rolecfg.SpawnRules`, from `LaunchRules`): `allow` roles pop without a prompt, `ask` roles with
  the person's yes (`approval = "person"`); a role in neither (not in roles.toml) is not covered, its
  spawn prompts. A role that pops with no other role to pop shows `pops: none`. `--json` has them as
  `pops.allow` / `pops.ask` (empty lists for `none`, no `pops` for a role that does not pop). Any `agentbus models` form refreshes a table whose last attempt is 24 h old first: under
  the table's lock (skipped when held), 10 s in all, a late reader keeping its rows and named in
  `refresh incomplete: <provider> <reason>`. The daily refresh no longer waits for services. A
  source older than `models.source_max_age` (7 d) withholds every verdict. The `model-catalogue`
  health check (hourly, handler sentinel) warns on a configured model gone, newer or newer?, an
  old source (with how to refresh it) or a read failing for more than 2 days, for the providers a
  profile uses; ok, its detail is the last 24 h's news (`new: xai grok-4.7 (2h) · anthropic opus
  now claude-opus-5-5`). The doctor task records Claude alias moves from fresh transcripts; a
  client update forces its provider's refresh once per installed version. An adapter may list its
  models (`models = [argv]` in `[adapters.<client>]`, `id<TAB>label` lines, docs/AGENT-PROFILES.md):
  only `agentbus models` (refresh, auto-refresh, check), run by a person or an agent, reads it.
  The dispatcher's model readers (the model-catalogue check, the daily refresh) are the built-in
  clients only (`dispatcherModelReaders`, `TestDispatcherReadsNoAdapter`): the argv is relative to
  roles.toml in the repository, and the dispatcher never runs repository code. An adapter's old
  source is named with `agentbus models --refresh` as its hint.
  Nothing writes roles.toml on its own (`TestNoProfileWriter`; `roles adopt` is the person's act). Kimi
  (the person, §6 Q3/Q5): every Kimi id is one tier (`frontier`, highspeed not told apart) and a tier
  profile on moonshot gets `kimi-code/kimi-for-coding` (`models.FamilyDefault`, before Kimi's own
  default); Kimi's `source_at` is the daily read's time, not `config.toml`'s mtime (`Env.Stat` is gone). The
  chain on a `model-catalogue` warn is in the skills: sentinel reports each finding once to master
  (its de-duplication key `profile|field|model|verdict|candidate` lives in its health note, rewritten
  each daily review with the keys still present, so a finding that returns is reported again),
  master turns it into an ask with the diff (`gone` on a role in use first, as urgent), and on a yes
  coder changes the line as a reviewed step. Agents read models from `agentbus models --json`, never
  from memory (AGENT-BUS-GUIDE, "Which models exist").
- **Ideas (ideas slice 1): the project's ideas live on the broker, not in notes.** `bus/ideas.go`:
  `{p}:ideas`, one flat hash (`seq`, `<id>` the definition {title, text, by, at, source}, `<id>|s` the
  state, `<id>|log` the capped audit {from, to, by, at}), every write one guarded
  `broker.Apply` at the broker's time.
  Four states, none final: `to discuss`, `decided`, `doing`, `dropped`. `agentbus idea add` is open to
  agents and always starts at `to discuss`; `idea set` is the person's: refused in an agent's
  environment (`AGENT_BUS_AGENT`) or a herdr pane (`HERDR_PANE_ID`), named by `--as` or `identity.as`
  (never `pilot`), and `SetIdeaState` refuses a name registered in `{p}:agents` or a reserved one. A set is
  a compare-and-set on the state the setter saw (`--from`, or the state read just before; busmon's
  picker passes the state shown), so two windows never overwrite each other. Each set writes a `reply`
  to `people` (`wake=no`, `human=yes`): Activity shows it, nobody is woken. busmon: Work's IDEAS lists
  the ideas still `to discuss` (a plan task naming an idea's id or title takes its place); F6 lists
  them all by state (tab: one state, enter: the idea, a: add one in the compose window, its first line
  the title and the rest its text, s: the state picker, ←→ choose, enter sets it) and flags a state set by someone
  other than the configured person. busmon refuses a set or an add when it runs in an agent's
  environment (`AGENT_BUS_AGENT`: it would inherit the person's name; an agent adds with `idea add`
  under its own); a failed add keeps the window's text for the next `a`. An add is idempotent by
  its request id (`IdeaDef.Request`, a `req|<id>` field holding the idea and its Redis time, dropped by the next add
  after a day: no field TTL, the broker floor is 7.2): busmon reuses the id while
  the text sent is unchanged, and `idea add` always sends one and prints it on a failure (`--request <id>`
  retries), so a reply lost after the add was done never yields a second idea; it does not refuse a herdr pane, since the
  person's own busmon runs in one (the plugin). **The limit, said plainly: this is an
  audit, not a proof.** Agents run under the person's uid with the same broker URL, so nothing stops a
  deliberate `idea set --as <person>` from a plain shell, or a raw `HSET`: the guards catch accidents
  and every set records who and when. Real prevention would need a separate uid for the agents (out of
  scope). The ideas once kept as open-question notes are moved by master with `idea add --source`
  (data, not code).
- **Asks (v0.14): a person's decisions are structured questions, not report text.** `bus/asks.go`:
  `{p}:asks`, one flat hash (`<id>` definition, `<id>|q|s|a|<qid>|r|c|e`, `open:<agent>`), every write
  decided on the whole hash and guarded on it as read (`changeAsks`), so two never interleave; the id is the stream id of the `ask` cmd
  (`target=people`, `wake=no`, no `ref`; `people` is never a cmd target or consumer group). First
  answer wins; an answer to a replaced ask follows `replaced_by` only for an unchanged question; one
  open ask per agent; each answer is a `reply` (ref = ask id, `human=yes`) that wakes the agent. Client
  JSON never carries answers. v0.15.1: `ask <agent> --withdraw <id> --question <qid> --note …` closes one
  question (`AskAnswer.Withdrawn`), the ask ends with the last one; a directive typed to an agent with an
  open ask is held once with a hint (Enter sends, Tab opens its panel prefilled). The answer window
  (ask-replaced-answer) follows `replaced_by` as the bus does, for a question carried unchanged (`followAsk`,
  `bus.SameQuestion`), its draft too (`answerDraft`); a question changed, dropped or closed keeps the text, says so,
  and a second send makes it a message to the asking agent (`answerToMessage`), as does closing it (Esc keeps it as a
  message draft to that agent); a message draft is never overwritten, a second one held after it (`heldDrafts`, each
  opening once the one before is sent or emptied); the master skill forbids replacing an
  ask the person may be answering. busmon: the reader's ask page (`tea_reader.go`, `ModeShellAsk`, `!`/`w`/F4; `w` with no ask open
  opens the compose window to master, `ActAskOrWrite`, busmon-keys; Enter on a For you ask or in the agent's page; `askpanel.go`'s bodies), counts and fade follow open
  questions (`waitingQuestions`), bell per ask id; `markdown.go` renders long texts (`renderMarkdown`,
  overlay bodies only; rows stay on `Preview`).
- **Observed is not declared (v0.14.3).** The services' dispatcher inspects every verified pane
  every `ObserveEvery` (15 s; `Config.Observe`, 0 = off, so the default config and its tests
  inspect nothing) and replaces `{p}:observed` (`bus/observed.go`, fenced, whole hash, `PEXPIRE`
  120 s), after the pause check (a paused project is not observed), within a 5 s budget per pass (inspections and time reads; the final write has its own 2 s bound),
  the interval counted from the pass's end. It only reads panes: no typing, no state change; a pane
  failing `identityOK` is not observed. `{p}:observed` is not in `projectKinds` and
  `HasKeysBesidesDispatch` ignores it, so a write racing `busmon --delete` never revives a project. busmon reads it with the dispatcher facts and adds the flag `busy` (and an `Observed`
  detail row) when the pane runs a turn but the agent does not declare `working`. Never let it
  rewrite or replace the declared state. Client updates (spec
  `docs/superpowers/specs/2026-10-21-client-reload-design.md`): the launcher fingerprints the client
  it resolved (`clientfp`, `AGENT_BUS_CLIENT_FP`, kept in the verified identity as `client_fp`); the
  observe pass re-checks it at most once a minute (or reads the Claude Code `versions/` layout for
  agents without one) and adds `update` and `client_judged` to `{p}:observed`; one directive per
  update episode goes to sentinel when it is registered (a snapshot), else to the escalation target
  (`FencedCmdOnceMarks`, mark `update:<client>:<episode>` = `sent`); health `client-updates` warns;
  busmon flags `update`. Metadata only: the dispatcher never runs a client; sentinel reloads the
  outdated agents with `agentbus reload` (lifecycle-3b, below). Auto-reload (spec
  `docs/superpowers/specs/2026-11-06-auto-reload-setting-design.md`): the directive's text follows
  the reload policy, read at each send (`Config.ReloadPolicy` = `serviceReloadPolicy`, i.e.
  `service.ReloadPolicy` over the env, the project's env file, then `config.toml`): `on` with
  sentinel registered says reload the ready ones now, master last; `on` without one asks the person
  through the escalation target (it may reload no one but sentinel); `propose` keeps the proposal;
  `off` reloads nothing. Never word it "propose only" under `on`: that text, left over from v0.22,
  is why `on` never reloaded until v0.29. Under `on` with sentinel, the episode's send also sets a
  per-agent mark `update:<client>:<episode>:<agent>` for each agent ready then (`reloadReady`:
  declared idle, not observed busy, no `accepted` board task, no gate on either side
  (`ReviewsOf`), no swap or reload intent, not on a fallback, every read succeeded), in the same
  script, with `update:<client>:<episode>:auto=on` saying the episode went out automatically;
  on later passes, only for such an episode and while the policy is still `on`, an agent of the
  episode now ready with no mark gets one hint
  (`client update: <agent> is ready now …`, `retryReloads`), never sentinel about itself. busmon's
  C page shows `sentinel.reload` as "Auto-restart on update" (on / propose / off) in the Services
  group, with self-repair's keys (`servicesOnPage`).
  v0.15: an observation carries `since` (first reading of
  that state by the same pid, carried forward) and a failed inspection keeps the previous reading
  (`Observation.Fresh`, 120 s); a pane seen `blocked` (its client's own menu or permission prompt)
  reads `waiting` with the flag `prompt` (`promptWaiting`), one bell per `since`, unless the agent
  declares blocked/waiting or has an open ask. The dispatcher also rings the desktop once per such episode
  (`dispatch/promptnotify.go`, decision `docs/memory/decisions/2026-10-27-prompt-notify.md`): after
  `AGENT_BUS_PROMPT_GRACE` s (default 30, `0` = off) of the same pid and `since`, with the same
  suppressions plus a pause or a swap, through the context alert's `notify-send` runner (missing =
  a logged note); its only write is the fenced mark `prompt:<agent>` (= `pid:since`) in `{p}:quota`,
  deleted when the pane is no longer blocked or the agent leaves the observation. No bus entry, nothing typed.
  The same runner rings once per episode for an agent deferred for `identity mismatch` while
  messages wait for it (A8, `dispatch/identnotify.go`: mark `ident:<agent>` = the registered
  `pid:pid_start`, deleted once its decision is no longer a mismatch), since that agent's escalation
  goes to master, which helps nobody when master is the one lost. An escalation caused by the pane's state (rules
  7-8, `Decision.Cause` → wake `esc_cause`, or read from the reason of an older record) is
  re-armed once the pane is ready: the loop inspects such a record before `Decide`, tries clear
  and `at` stays. An escalation records the obligation's high id it was for (`WakeRecord.HighID`, chain-reliability):
  a newer message for the agent re-opens the wake with fresh tries (`Decide`'s reset, "new message since the
  escalation") instead of "already escalated" until progress; still one escalation per high id. When the escalation target cannot act (it is the agent, its provider is held,
  its tab is blocked), the escalation is a `notify` for the person only (`recipientCannotAct`).
- **A project pause is a bus fact, not a sleep.** `agentbus pause --for|--until|--until-reset`
  writes `{p}:pause` (`bus/pause.go`); the dispatcher's `paused` check at the top of each pass
  wakes and escalates nobody while it runs, and once due ends it with `FencedResume` — one script
  that checks the lease, that the record is unchanged and that Redis `TIME` is past the deadline,
  then deletes it and XADDs the resume directive to `notify`. `agentbus resume` (`Bus.Resume`) ends
  it early. A **suspend** (spec `docs/superpowers/specs/2026-11-03-suspend-resume-design.md`, `bus/suspend.go`)
  is a pause of `kind = "suspend"` (additive fields `kind`, `services`, `prev`, `host`, `boot`; `Until` = `at` +
  365 days so an older dispatcher never ends it): `Bus.Suspend` writes it in one script (an existing suspend left
  and returned, a timed pause kept as `prev`, times from Redis `TIME`); `FencedResume` never ends it, `SetPause`
  and `Resume` refuse it (`ErrSuspended`), `FencedQuotaPause` never takes it whatever its reason; `Unsuspend` and
  `SuspendCancel` (compare-and-swap on the raw record) put a still-due `prev` back with no directive, else delete
  it and send the notify target a `human=yes` resume directive. `ReserveWake` refuses while any pause exists, in
  its own change, after the lease check (`ErrPaused`), so a pass that read the project before a pause reserves
  and types nothing after it; a reservation made before stays visible as `prompting`/`prompted`. `agentbus suspend`
  (`suspend.go`, above the project-required exit like `backup`; the host's projects = templates the broker has, or
  `--project`; the person's act: `AGENT_BUS_AGENT` or a process under a registered agent's verified pid is refused,
  `agentAncestor`, and the shared denies are only the plain `agentbus suspend*` / `agentbus resume --all*`, since
  a `agentbus * suspend*` form would deny every message mentioning a suspend): per project under `upLock`, refused
  while a swap/reload/retire intent is held, then `Services` read and `Bus.Suspend`, the dispatch service stopped at
  once, the quiet rule (`suspendquiet.go`, pure: dormant and proved-gone agents ignored; a wake record `prompting`
  busy at any age until it leaves that state or the dispatcher is proved gone, then busy until a non-working
  declaration later than that boundary or two ready own inspections at or after it plus 5 s; else `EffectiveState`
  on the suspend's own inspections, and a busy pane; quiet = two rounds in a row, 2 s apart) up to `--wait`
  (`suspend.wait`, Services, 10 min; `--no-wait` = 0 still runs the two rounds). Timeout without `--force`, a
  signal (SIGINT, SIGTERM, SIGHUP) or repeated read errors cancel: the services the record marks active start again
  first, then `SuspendCancel`; a failed start keeps the suspend and says `agentbus resume` (also as a `for=person`
  notice). Then the snapshot's facts, the other services stopped, `<state>/agentbus/<p>/suspend.json` (0600, ids,
  states and counts only, the reason through `health.Redact`; `suspendsnap.go`). A suspended project without a
  current snapshot is completed by a rerun, `Services` never rewritten; `suspend --status` lists them. `agentbus resume` on a
  suspended project (`resume.go`; `Bus.Resume` answers `ErrSuspended`, `pauseDeps.Full` runs it; from a herdr pane with no
  `AGENT_BUS_AGENT` it is routed ahead of the identity guard, `suspendedResumeFirst`, only when the pause reads as a
  suspend): refused to an agent caller like suspend; the project's `upLock` held without waiting from the first read to
  the last write (the nested up does not take it again); the template's agents read first, an unreadable template doing
  nothing; the services the record's `Services` marks active start (else the snapshot's copy, else every
  installed kind), one that cannot be read or started keeping the suspend, `--partial` or not; then `agentbus up <p> --resume --no-dispatch --no-missions` inside the herdr session recorded in the
  services env file (`HERDR_ENV`/`HERDR_SESSION`/`HERDR_SOCKET_PATH` set as `start` does; a session not running is said
  with `herdr --session <s>`, services only, no wait), with `upDeps.KeepEnv`: **a resume keeps the project's env file as
  it is** (escalation target, reload policy and every hand-set `AGENT_BUS_*` key; only the herdr session and socket
  are the caller's), names the keys the caller's environment would have changed, never a value, and installs nothing
  on a file it cannot read (`keptEnv`; a plain `up` still takes the caller's environment); then up to 90 s for every
  required agent (`requiredAgents`: the template's agent tabs plus each non-pop agent the snapshot knows alive at the
  suspend, or with no snapshot each verified non-pop agent of the bus; dormant ones skipped) to have a live verified
  process (`alive`: pid with its recorded start); a missing one keeps the suspend unless `--partial`; `--yes` is taken
  and ignored (busmon passes it); then `Unsuspend` with
  one summary (agents back, missing, pops named with `agent-spawn <role> <p> --resume <session>`, never spawned, what was
  open at the suspend, the person's words), a `for=person` notice when the directive's target is missing, and the
  snapshot set aside as `suspend.<taken_at>.json` (5 kept). `agentbus resume --all [--dry-run] [--partial] [--yes]`
  (`resumeall.go`, above the project-required exit like `suspend`; asks on a terminal, exit 2 without one and without
  `--yes`; an agent caller refused, `refuseAgentCaller`): every project of the host, `resumeOne` taking its `upLock`
  before it reads the pause and holding it through either path (a suspend landing in between never gets the crash path),
  a suspended one through the above, any other through the crash path (`runCrashResume`, §7): its installed stopped services started,
  its dead required agents relaunched by `up --resume` only when its workspace is open in its recorded herdr session (a
  crash never opens a closed workspace: `agentbus up <p> --resume` is named), no pause touched, a summary on stdout
  (what could not be known, the open work the bus holds now, read with `readSnapshotFacts`) and to the escalation
  target as the person only when something was relaunched; `nothing to resume` when all runs. The workspace hook
  (`upHook`, `hookSuspended`; real deps `withSuspendHook`) reads the pause (2 s) and on a suspended project starts no
  service: with `suspend.auto_resume` (Services, Bool, off, `AGENT_BUS_SUSPEND_AUTO_RESUME`) on, and only when the
  record's host is this host and its boot is known and differs from the current one, with a recorded `identity.as`
  and the lock free (else `resume already running`), once per boot and suspend (`auto-resume.json` in the project's
  state dir, boot and the suspend's `at`, read and written under the lock, which is released before the spawn so the detached resume takes it without waiting; a later focus on that boot
  says the auto-resume did not complete and starts nothing; a mark it cannot write starts nothing), it starts `agentbus --project <p> resume --yes` detached
  (`hookResumeArgv`, never `--partial`; `spawnDetachedLog`, output in the project's `suspend.log`) with
  `AGENTBUS_RESUME_HOOK=1`, so every way such a resume leaves the project suspended (template or agents unreadable, a
  service not started, an agent missing, the lift failing: `keep` in `runSuspendedResume`) also writes a `for=person`
  notice; a pause it
  cannot read starts the services as before. busmon (step 4, `sleep.go`): the header reads a suspend as `suspended since HH:MM · by <name> · <reason>`
  (`pauseSeg`); `Z` (`ActSleep`, shell table) asks by the pause's kind, `Suspend <p>? … (up to <suspend.wait>) … y / n`
  or `Resume <p>? … y / n` (`sleepAsk`, suspend.wait read in a command), and `y` runs `agentbus --project <p>
  suspend|resume --yes` as a child (`realSleepRunner`: `agentbusBeside()`, its own session, output appended to the
  project's `suspend.log`, never a service started by busmon), its log's last line read every second as the notice
  until it exits (`sleepNotice`), then the outcome pushed as a notice; a second `Z` while it runs says so; the pause
  popup on a suspend says `suspended since` and its first button `Resume (services, agents)` runs the same resume (the
  draft waits). suspend.wait and suspend.auto_resume are on the C page with the Services keys.
  busmon shows a timed pause in the header and in the state column (v0.14.4, `stateLook`: an agent
  that declared working or idle reads `paused`, or `quota` when its provider is held; blocked,
  waiting and done are never covered; the detail keeps the declared state, the panel counts what
  is shown); `@all` targets only agents in `{p}:agents`
  (`agentState.registered`) and a human fan-out within a second reads as one `@all (N)` line
  (`sameFanOut`, display only: one entry per agent stays on the bus).
- **Every dispatcher write is fenced.** Wake records, escalation/notify XADDs, deletes and group
  creation go through Lua that first checks `GET {p}:dispatch == token`, so a dispatcher that lost
  its lease — or whose project was deleted — writes nothing and recreates no key. Persisted times
  come from Redis (`TIME`, stream ids), never the dispatcher's clock. Don't add an unfenced
  dispatcher write. Accepted residual: `busmon --delete` (SCAN then DEL) can race one fenced write
  into an orphan key.
- **The `subscribe` JSON output is versioned; nothing else is.** Every `subscribe` event carries
  `"v"` (= `bus.ProtocolVersion`, currently 1). The rule: within a `v`, changes are **additive only**
  and consumers **must ignore unknown fields**; **bump `v` only on a breaking change** to the
  subscribe contract (a field removed/renamed/repurposed or a semantics change). A consumer that
  sees a higher `v` than it knows should **fail loud**, not best-effort — that is what turns a format
  cutover (the old sentinel→JSON break) into an explicit signal. `agentbus version` prints the
  constant. Stream entries and `agents`/`usage`/`verdicts` output are **not** versioned (they are
  additive-by-key via `ParseEntry`/`json.Unmarshal`).
- **Request priority is the person's, and lives in the board entry** (spec
  `docs/superpowers/specs/2026-11-04-request-priority-design.md`, phase 1, `bus/priority.go`): `RequestInfo.Priority`
  `high`/`low` (absent = normal, `normal` never stored) with `priority_by` and `priority_at` (Redis `TIME`), written only
  by `Bus.SetRequestPriority` (unknown, untracked and done refused with the other
  request commands' words; the same level writes nothing; `updated` untouched; no stream entry). Every other board
  writer keeps the members it does not know (a Lua cjson round trip, or `boardRecord` in Go), so the field survives accept, block, delivery, the conductor and done; **never write a
  board entry from a Go struct** (`json.Marshal` + `HSET` drops unknown fields): `TestNoStructWriterOfTheBoard`
  type-checks the module (`go list -export`) for a `json.Marshal` or `broker.ObjectOf` of `BoardEntry`/`RequestInfo`, a
  `broker.Put` on the board outside `boardRecord.put` and `publish`, or an `HSet`/`HSetNX`/
  `HMSet` whose key reaches `BoardKey` through assignments and production call sites, and the old `boardSet` is a test
  helper. `bus.RequestLess` (rank, created_at, id) and `bus.NextRequest` (an accepted request first, `finish first`; else
  the first requested with `Availability` retained; blocked does not hold; a done one in review neither holds nor is
  ready: no review barrier) are what `agentbus request next [<agent>] [--json]` prints (exit 64 when nothing is ready)
  and the skills tell agents to follow. `agentbus request priority <task> high|normal|low --as <person>` refuses an
  agent caller (`refuseAgentForPriority`: `AGENT_BUS_AGENT`, or a registered agent's verified pid among the ancestors, or
  a check that cannot be made), passes the identity guard only with `--as`, and every role denies the plain
  `Bash(agentbus request priority*)` (no `agentbus * …` form: it would deny messages). Plan-task priority is phase 2.
- **What waits for the person's merge is derived, never remembered** (merge queue, spec
  `docs/superpowers/specs/2026-11-05-merge-queue-design.md`, package `mergequeue/`). `mergequeue.Derive` (pure) joins
  the verdict ledger with the open PRs **by head commit**, never by `pr:<n>` subject: an item is an open, non-draft PR
  whose head is a subject's deciding approved head (`bus.RollUp` APPROVED, the decider's `Head`, `deliver`'s own rule);
  every other open PR is counted (`Unapproved`: a newer push, no review, an approve trimmed out, a late approve on an
  older head), never silent. An approved PR that GitHub reports `mergeable: CONFLICTING` is no item either: the
  person cannot merge it; it is listed in the record's `conflicting` (PR number and the PR's own base, which may differ
  from `delivery.base`; `agentbus merge-queue` prints "approved but conflicting with their base, to rebase:
  #500 onto main") for master to have it rebased. `UNKNOWN` (not computed yet)
  stays an item. A closed or merged PR is not in the open list, so never an item. Sources: `gh pr list --state open --json … --limit 1000` (`ReadGitHub`; a list of exactly
  the limit is `ErrIncomplete`, a pass read as unknown), else the git fallback (GitHub without `gh`, GitLab and
  Bitbucket for now, local): `RemoteTips` (`ls-remote --heads`), `FetchBase` (`--no-write-fetch-head --no-tags
  --refmap=`: the empty refmap stops git moving `refs/remotes/origin/<base>`; no ref written, tested byte for byte),
  `InBase` (an ancestor, or no diff: "contents in base", a squash or a revert); local mode reads `LocalTips` (a local
  branch whose tip is the head; no origin with `delivery.forge = auto` is local, as for `deliver`). Every command runs
  with `mergeQueueEnv` (the github check's `probeEnviron`: no askpass, `GH_PROMPT_DISABLED=1`, `GIT_TERMINAL_PROMPT=0`,
  `LC_ALL=C`), 10 s each; agentbus reads no token. The dispatch service's chore (`internal/dispatchsvc/mergequeuechore.go`,
  `dispatch.MergeQueueConfig`, 5 min, 20 s, only while `HoldsDispatch`) replaces the fenced cache `{p}:mergequeue`
  (`bus/mergequeue.go`, a hash, `PEXPIRE` 15 min, runtime, ignored by `HasKeysBesidesDispatch`): `attempted_at` every
  pass, `items_at` and the items only on a success, so a failed pass keeps the last items and never makes them look
  fresh; the reason is said. Readers: busmon (on `requestPoll`, optional `mergeQueueReader`; For you rows at
  `rankMerge`, a decision, `(as of HH:MM: reason)` while a pass fails, one `merge:unknown` row (never a decision) when
  nothing is known; Enter or the reminder open `ovMerge`, `y` the PR's link or in local mode `git switch <base> && git
  merge --no-ff <head>`, `Y` the reviewers' messages), `agentbus merge-queue [--json] [--live]` (read-only: `--live`
  derives in the caller's checkout and writes nothing; exit 0 items, 64 none, 2 unknown), health `merge-queue` (for
  you, never fail), a `decision` notification per item (episode `merge:<pr or branch>|<head>`; none for an item a
  waiting plan task announces, and the check's own warn is never an event), and `plan.Derive` (`Inputs.Merge`, read
  by `plan.ReadWithVerdicts` and busmon's poll): an approved merge task whose subject is queued waits for the person
  with no PR link; nothing makes it done.
- **A report's headline is `bus.ReportHeadline`** (report-one-row §4): the first line of substance of `full` (else `message`),
  blank lines, Markdown headings, code fences and table lines skipped, a list marker stripped, cut after its first sentence;
  the first heading's text when nothing else, else "". The notice `report --to` writes carries it (else the first line; still
  sanitised and cut at 300 runes, the envelope unchanged so `reportSubject` reads old and new), and busmon, `i`'s
  quote and the `reports` table show it.
- **`report` keeps a bounded preview AND the full text.** The write path stores `message` (the
  ≤500 one-line `SanitizeReportMessage` preview, for `listen`/busmon) and — only when it carries
  more — a `full` field (`SanitizeReportFull`: newlines/tabs kept, ≤8000). Don't raise the preview
  cap to "see more" — that floods the flat viewers; use `agentbus reports <id>` (or the busmon
  ` (+N)` marker) instead. The `full` field lives in the entry and is trimmed with the ~1000-cap
  report stream — `report` is an activity channel, not the durable audit (that's the verdict ledger).
- **With broker.acl on, master's `agentbus deliver` may mark the merge queue due** (`{p}:mergequeue:due`):
  master's broker user now writes that key, as the dispatcher's does; an agent's user still may not. Before,
  the delivery succeeded but printed "marking the merge queue due failed: NOPERM", and the PR reached For
  you only at the next 5-minute pass. docs delivers as the agent user, so its deliveries still print that
  line (harmless) until the docs user question (ACL question e) is decided.
- **The broker's ACL drift is shown, and reviewer users of a new project are added at `agentbus init`'s end** (acl-sync §11, PR 1): with `broker.acl` on, `./setup.sh status` and the end of `agentbus init` show `ACL in sync` or `ACL out of sync: +A to add, -R to remove, ~C rules to update` with the exact lines (`+ rev:demo:reviewer-codex`, `- rev:old:reviewer-codex`, `~ agent (+… -…)`, `? <unknown user>`) and a digest. The compare is the broker's own canonical form (each wanted rule set goes through a probe user created, read and deleted in one `MULTI`), never the rule strings. `agentbus acl check [--json]` is the same check (admin, the person's shell only, refused under an agent before any password file is read; the roles manifest is the broker owner checkout's, or `--repo`). `agentbus init` then adds only the missing `rev:` users (password file written if missing, an existing one kept, one `ACL SAVE`); a missing fixed role, a removal and a rule change wait for the person (`./setup.sh acl on` run again does the reviewer users' part, `acl off` then `acl on` the rest, until `acl sync` lands). `./setup.sh acl on` run again now changes only the reviewer users that drifted (a user in sync is left alone) and names a fixed user's drift. `acl on|off`, the rotation and the additions take one host lock (`<state>/agentbus/acl.lock`): a second one waits 10 s, then refuses.
- **`agentbus acl sync` applies the broker's ACL drift** (acl-sync PR 2a), as admin and from the person's shell only, like `acl check`.
  - `--adds` adds only the reviewer users that are missing.
  - `--all --expect <digest> [--by <person>]` applies the drift whose digest the person confirmed: reviewer users no longer wanted are deleted with their password files, rules are updated by `ACL SETUSER <u> reset on #<hash>` so each password and open connection is kept, and a fixed role is added only from its own password file.
  - A fresh digest that differs from `--expect` exits 3 and prints the new drift, with nothing applied. A global block, or any precondition that fails, refuses before the first write.
  - Each line applied, refused or failed is one `acl-sync` entry in `{p}:audit` (a reviewer user's in its project, a fixed role's in every project of the broker). busmon's confirm box (PR 2b) is the person's way to `--all`.
- **busmon shows and syncs the broker's ACL drift** (acl-sync PR 2b). busmon holds no admin password: it runs `agentbus acl check --json` and `acl sync` as its children, only the `agentbus` beside its own executable (symlinks resolved; no `PATH`), and never when an agent runs it.
  - The check runs at start, on F5, when the templates, `config.toml` or `ROLES_TOML` change, and every 10 minutes. F5's **Broker ACL** row says in sync, the drift, or why it is not known (refused, not checked yet, a failed check, `checked on the broker's host only` on a busmon whose host has no broker container, `managed from <dir>`). It never says in sync for a check that did not answer.
  - A missing reviewer user (`rev:<p>:<role>`) is added on its own (`acl sync --adds`, audited `auto`). A failed addition is a For-you row.
  - Removals, rule changes and a missing fixed role wait for the person: Now's **Needs you** row, `v` opens a box with the exact lines and their digest, and typing `yes` runs `acl sync --all --expect <digest> --by <you>`. A drift that changed meanwhile is shown again, to be confirmed anew. A block, a guarded removal or an unknown user is a Needs-attention row that takes no yes.
- **The unattended updater does not install a release that changes the broker ACL** (acl-sync PR 3a). With `broker.acl = "on"` and `updates.auto = "install"`, a pass builds the release, then asks both builds `agentbus acl want --json`: the users the broker should hold and their rules, raw, with no broker read and no admin password. Any difference, or a release carrying `docs/releases/<tag>.acl`, means the release is not installed: `last_pass` is `skipped`, and master is told once per tag, without a wake, `vX needs you (broker ACL rules change)`. `agentbus update` installs it by hand. A `.acl` release is refused before anything is built.
  - Either build's want that cannot be read defers the pass: an `acl want` that fails or prints no `users`, or an owner checkout that is unknown while `broker.reviewers` names reviewers.
  - `agentbus update --auto --check` builds nothing. With `broker.acl` on, it says the pass compares the rules before it installs.
  - `agentbus acl want [--json] [--repo <dir>]` is not refused under an agent: it reads no secret.
- **`agentbus update` syncs the broker ACL with the release it installs** (acl-sync §7), when `broker.acl` is on. It builds the release before its plan and shows that build's `acl check` against your live broker: `broker ACL   ACL out of sync: +A to add, -R to remove, ~N rules to update (digest D)`, then each line. Your one yes covers exactly those lines: after the binaries are swapped and before any service restarts, the new build runs `acl sync --all --expect D`.
  - The broker changed since the plan (another digest): nothing is synced and the update rolls back; run `agentbus update` again to see the new lines. Any other failure of the sync, or of a later step, rolls back and re-syncs the broker with the restored build's own rules; `agentbus update --rollback` of such an update does the same. If that re-sync fails, the rollback's commands end with `agentbus acl check`, then `agentbus acl sync --all --expect <its digest>`.
  - It refuses, with nothing installed, when the new build cannot check the ACL (no admin password, no JSON, a drift without its digest) or its sync is blocked (`agentbus acl check` says why). `agentbus update --check` builds nothing, so it only says that the lines come before the yes.
  - A release that carries `docs/releases/<tag>.acl` (a remake `ACL SETUSER` cannot make) is refused for now: `./setup.sh acl off`, `agentbus update`, then `./setup.sh acl on`.
- **busmon's agent page is two frames (agent-detail-frames step 1, the person's answers).** With a terminal on a holder,
  the top frame (about 60 %) is the agent's terminal, read-only and bottom-anchored, scrolling up through its last 200
  lines; Info below (at least 6 rows) holds the status message, the report and the facts. Each scrolls on its own; `f`
  moves the focus between them (`w` is the page's answer, Tab keeps choosing links, and a link it chooses focuses
  Info). busmon never resizes or writes to the terminal: a row wider than the frame ends in a dim `›`, the title says
  `read-only · <cols>x<rows>`, and `←`/`→` pan the focused terminal (new output resets it). The holder's screen reply
  carries the terminal's size (`cols`, `rows`, additive). A page too short for both frames is one body, as before.
- **Below 30 rows the agent page's Info folds to one line (agent-detail-frames step 2, the person's Q3).** In a terminal
  under 30 rows, an agent page with its terminal shows the screen frame over one line: the state, its background badge
  and the status message's first line; the screen takes the keys, and the footer says `z info`. `z` opens Info (two
  frames when they fit, else the one-body page), `z` folds it again; `i`, `r` and `I` keep the reply. From 30 rows
  nothing folds.
- **An agent whose terminal is gone shows its presence, never its last state (agent-no-terminal-state, 2026-11-16;
  cleaning-up-agents step 1a).** When a holder of the project answers on this host and holds no live terminal of an
  agent that ran in one (its snapshot names it), `agentbus agents` shows `stopped` (an optional role that owes
  nothing) or `lost` with its reason (`owns <task> (<state>)`, `required: …`, `<n> message(s) waiting`, `an open
  ask`, `a gate`, `a hand-off not taken`, `unknown: <item>`), and `--json` adds `presence` and `presence_reason`.
  Unpushed branches and stashes come from the merge-queue pass (step 2, `{p}:losable`); without a finding of
  that pass under 15 minutes old, that item is unknown, so a terminal-less agent is `lost`, "unknown: losable
  work", never `stopped`. busmon (step 1b) shows the same: `lost`
  red in the first group with its reason as the row's first flag, `stopped` grey in the no-state group, the Board's
  alert `owner lost` on a request whose owner is lost; what each agent owes is read every 15 s, and until then an
  agent without a terminal reads lost, "unknown: owes". A reader's projection (`bus.Presence`): the snapshot is never rewritten. With no holder
  answering (another host, the holder down) nothing is judged and the declared state shows.
- **`agentbus -p <p> screen <agent>` prints an agent's last screen text, read-only.** It reads
  through the project's holders (any build) and never types. Options: `--lines N` (default 40,
  at most 200) and `--json` (`agent, term, build, rows, lines, trusted, read_at`); the header
  names the terminal, its build and the read time. From inside an agent's terminal (`AGENTBUS_TERM_ID`), only master's
  and sentinel's terminals may run it. The person in a shell outside the terminals may too (the
  person's answer to Q2). Escape sequences and control characters are dropped, so nothing the
  program printed acts on the reader's terminal. An untrusted screen (the holder's emulator
  resynchronising) prints no lines. The caller is the terminal the holder named
  (`AGENTBUS_TERM_ID` on the socket `AGENTBUS_HOST`), or else `AGENT_BUS_AGENT`: it is a team
  rule, not a security boundary (agent-screen-blocked §2).
- **`agentbus --help` is gh's layout** (agentbus-help-gh step 1): USAGE, nine UPPERCASE groups
  (agent, message, review, work, terminal, project, usage, admin, internal last), one
  `name: brief` line per command, then FLAGS, EXAMPLES and LEARN MORE, no color, nothing over 80
  columns. A new command needs a `Brief` (2 to 6 words) in `cmd/agentbus/commands.go` and its
  name in exactly one of `helpSections` (`cmd/agentbus/help.go`), or the suite fails; its detail
  stays in `agentbus help <command>`.
- **`agentbus update` installs the latest release, with a snapshot to roll back to (update spec step 1, `update/`).**
  - **Where it comes from.** The newest `vX.Y.Z` tag on the clone's `origin/main`.
    - The tag is fetched (`git fetch --tags origin`; never a branch or a working tree).
    - It is checked out as its own worktree of the clone, `${XDG_DATA_HOME:-~/.local/share}/agentbus/src/<tag>`.
    - Both binaries are built there. From then on they read that tree, not the clone.
    - Because the tree is a worktree, later updates need the clone's `.git`. A moved or deleted clone is refused, with the path to put it back to.
  - **What it refuses.** A `dev`, `-dirty` or diverged build, and a binary not built by setup. Each refusal names `./setup.sh update`.
  - **Before any change.** A snapshot goes to `<state>/agentbus/updates/<id>/`: both binaries, then a manifest written last.
  - **Then, in order:**
    - `agentbus`, then `busmon`;
    - the `agent-launch` link;
    - the skills, strict and checked;
    - `--project <p>`'s `dispatch` and `missions`, which must record the new build within 60 s.
  - **On any failure** it rolls back by itself.
  - **What it never touches.** Holders, agents, the broker, `config.toml`, env files and other projects' services, which are listed with their commands.
  - **Running it.**
    - `--check` prints the plan only.
    - `--rollback [<id>]` runs the snapshot's own `bin/agentbus update --restore <id>`.
    - `--list` shows the snapshots; 3 are kept.
    - An update killed midway is refused until `--rollback`.
    - It is the person's command: an agent is refused for everything but `--check` and `--list`.
    - It writes nothing on the bus: the terminal and `<state>/agentbus/updates/history` hold its record.
- **busmon's Agents row: background work is a flag, the message stands alone (agents-bg-flags).** The work an agent
  runs in the background is the last flag, in a slot of its own that keeps its place whatever flags come before it:
  `bg3` when its Claude Code hooks counted three tasks, `bg?` when the count is unknown (work it declared with
  `agentbus background`, processes the dispatcher saw, or a failed read), `◷` after it or alone for a scheduled
  wakeup. It is dim, and amber once the oldest work is older than `display.bg_warn_after` (30m by default, 0 keeps it
  dim; read at busmon's start). The message column shows the agent's last message alone. Each task, its kind, program
  and age, stays on the agent's page (Background): the program is the basename of the command's first word
  (`make` for `/usr/bin/make test`, `?` when there is none), the only part of a command line ever stored. The flags are among
  the columns `X` adds; where the row is then too narrow, the context shows its percent without its bar.
- **The Agents panel's Services footer is a dot per service (agents-footer-dots).** No gear:
  "● dispatch ok" green, amber "● dispatch paused" (the project paused) or "● dispatch held
  (anthropic quota)" (the providers held now) or waiting, red "● dispatch down", failed or gave up;
  "● missions armed · N running" in the accent colour, N bold and amber above 0, or "○ missions
  disarmed" gray; the labels in the text colour. The palette's own roles only, and the words
  carry every state under NO_COLOR.
- **busmon's Agents panel shows the services in a footer, not as rows** (agents-services-footer): the
  missions conductor is no agent row and the panel's count leaves it out; one dim line under the table
  reads `⚙ dispatch ok · ⚙ missions armed (0 running)`, or `missions running · <change> · tests n/m`
  while a change's missions run (tests: its missions whose tests passed, of those not aborted); a
  service in trouble says its state in bold.
- **An ask comes from an agent, an answer from the person.** `agentbus ask <agent>` names the asking
  agent, which must be the caller itself (`AGENT_BUS_AGENT`): another agent's name, registered or
  not, is refused, and so is any name from the person's shell. Also refused: the person's recorded
  name (`identity.as`, unless the caller is an agent of that name) and a name that wrote from
  busmon as a person and holds no agent entry. Nothing is stored, and the refusal says
  `ask <your agent name>; the person is the one who answers`.
  `--withdraw` is not checked, so a stray ask can still be closed. `agentbus answer` is refused
  from an agent (`AGENT_BUS_AGENT`, or inside an agent's terminal), `--as` included: answers are
  typed in busmon or the person's own shell. The dispatcher also skips an entry under the person's
  recorded name that has no terminal (written from the person's own shell).
- **A refused attach names the command that works (attach-agy-prefix, 2026-12-10).** When the prefix is
  not verified for the agent's client (agy and Kimi record no key yet), or is bound by it, the refusal now
  ends on `e.g. agentbus --project <p> attach <agent> --prefix <key>`: the first key the client records
  free, else `ctrl+]`, quoted as a shell reads it (`'ctrl+]'`), so the line pastes as it is. An explicit
  prefix that is not verified still attaches, with its warning line (press it twice to send it to the
  program).
- **An attach names its way out on screen (attach-prefix, 2026-11-16).** `agentbus attach` (and busmon's `t`,
  which runs it) starts on a banner, `To leave: press F12 then d`, for 2 s or until a key. That key is not sent
  (the person has not seen the agent's screen: an Enter would answer a dialog unread), unless it is the prefix,
  so `F12 d` works during the banner. The outer terminal's title names the same way out for the whole attach. Ctrl-C goes to the
  agent; it never leaves. An agent page's Screen line reads `t attaches, then F12 d detaches` with the prefix in
  effect. F12 stays the default: on the person's machine it was the outer herdr, not the desktop, that took F12.
  `attach.prefix` is set in busmon's Settings (Display), with attach's own rule for a prefix from the setting:
  refused unless every client the project's roles run on (own and fallback profiles) records it `free`, naming
  each other client and its free keys. Today only F12 is recorded free, for Claude Code, Grok and Codex (codex-cli 0.169.0, its
  `f12-at-input` probe, 2026-11-16): with a Kimi or agy role, attach to it still needs `--prefix`.
- **The audit trail, step 3: busmon's Audit list (audit spec §4).** `a` on the History page (`H`)
  opens the Audit list (`audit_page.go`, `ovAudit`): the project's last 200 entries
  (`bus.AuditLast`, `XREVRANGE … COUNT 200`), newest first, read once in a command when it opens;
  time, action, actor (`(person)` when a person's entry caused the act), outcome (refused and failed
  in colour), target and, from 100 columns, the detail. `f` shows one action, then the next one
  present, then all; `enter` (or a second click) opens an entry in place, its `ref` first, then
  target, detail, who and id. Read-only: the page writes nothing. Older entries:
  `agentbus audit --since <d>`. A failed read, or no broker, is said on the page.
- **The audit trail, step 2: who writes it (audit spec §2; master's answers).** In the dispatcher's
  fenced scripts, in the same step as the act (no lease: neither the act nor the line): `ci-handoff` (the
  owner's hand-off, ok; the loop's stop, refused), `quota-pause` (a new pause or a repause, never the
  passes that refresh it), `merge` (recorded at the merge queue's close-on-merge: agentbus never merges,
  the forge does; the branch, head and base). At the bus, so the CLI and busmon both write them:
  `approve` and `reject` (a verdict; `reject` joined §2's list), `answer` (the person's, human and typed),
  `pause`, `resume` (a pause lifted, a suspend ended), `suspend`, each refused when the state refuses it.
  In the CLI: `push` and `deliver` (`agentbus deliver`; deliver refused when the approvals stop it),
  `retire`, and `force` for `agents forget`, `swap`, `mission load` and `shutdown` with `--force`. Each
  line is written after its act, best effort: one that cannot be written is said on stderr and never
  fails the act. Fixed parts only: a message, a reason or an answer's text never enters the trail.
  Host-level acts (step 2b), the person their actor (identity.as, else `person`): `update` (`agentbus
  update`: installed, rolled back, not confirmed; the target the new tag) and `reinstall` (setup's
  install over an existing install, not in a dry run), each on the bus of every project with a running
  service on this host (`update` also on `--project`'s); `force` for `restore --force` (each project whose
  keys it was asked to replace: replaced, not confirmed, or failed; written after the restore, so the
  restored trail keeps it) and `suspend --force` (each project, the busy agents counted). Not written:
  `agentbus update --rollback` and `--restore`. `retro-apply` comes with the retro build.
- **The audit trail, step 1: the stream and its reader (audit spec, the person's Q1 90 days, Q3 B hash
  chain).** `{p}:audit`, one writer `bus.Audit`: a closed action list (approve, answer, merge, push,
  deliver, force, ci-handoff, update, reinstall, quota-pause, pause, resume, suspend, retire,
  retro-apply), outcome ok, refused or failed, an actor that is a bus name, target, ref and a detail
  of at most 300 runes, no control character; anything else is refused and nothing written. Target,
  ref and detail are each replaced whole by `[redacted]` on a credential shape, the line still
  written. Each entry carries the previous entry's hash (SHA-1, computed in the append script, so
  concurrent writers chain in order); `agentbus audit verify` checks the chain (exit 3, naming the
  entry that no longer follows) and says what it cannot see: a cut of the tail, and the head the
  retention trims. The stream is live: an append's trim that passes the check's cursor starts it
  again from the new head, and a head that keeps moving makes it inconclusive (exit 1), never a break. Every append trims by age, `MINID` at Redis `TIME` minus `audit.retention`
  (90 days; the person's alone, config.toml: an agent must not shorten the trail). The stream
  survives `busmon --reset`, is a record kind (backups keep it), `--delete` removes it. A trail, not
  a proof: any user allowed to append may trim with `XADD … MAXLEN 0` (the ACL suite asserts it).
  `agentbus audit [--action] [--actor] [--since] [--json]`, `audit export --since <d>` (JSON Lines,
  oldest first). The writers are step 2 (fragment audit-call-sites), busmon's list step 3.
- **Auto-compact: `/compact` when no hand-off comes (the person's answer A).** An agent whose context
  fill stayed at `dispatch.context_urgent` (90 %) for 10 minutes with no hand-off declared gets the
  fixed line `/compact` typed into its pane by the dispatcher, once per context episode, Claude Code
  only. The pane guards are the auto-clear's: its verified process, ready and idle, not focused,
  not blocked, no wake being typed, no swap, its provider not held. The order is the clear's: the
  `compact:<agent>` mark is reserved first, the pane inspected again, then the line typed; master
  gets one wake=no notice: owed in `compact-typed:<agent>` once the line is typed, delivered
  (`compact-notice:<agent>`) on a later pass if master was being swapped, even after the fill fell; while it is owed, no
  other `/compact` is typed.
  The hold's start is `compact-since:<agent>` (`<session>|<Redis ms>`); a reading below urgent
  restarts it, and the episode's end (a reading below the alert) deletes it and `compact:<agent>`. A `/compact` left unsent in the input tells the person,
  and nothing is typed again in that episode. `dispatch.auto_compact` (on by default) is the
  person's: `config.toml` only (`agentbus config set` refuses it, busmon's settings page does not list it), no env variable, read again each minute. The holder's submit
  frame takes kind `compact`; an older holder refuses it (bad frame) and types nothing, so
  restart the holder with the dispatcher. A declared hand-off stays the auto-clear's.
- **The dispatcher starts a pop role that is not running when work waits for it (auto-pop step 2).**
  A pop role of the installed manifest's team, retired or with its pane gone, with a directive,
  challenge, reply or reject verdict addressed to it after its last end (an approve only for docs,
  `auto_pop_on_approve`), is started on the holder as `agentbus pop` does: its recorded profile or
  the manifest's, never one an entry names; a registered role is resumed on its verified session.
  Nothing starts during a pause, a quota hold of the profile's provider, past
  `dispatch.auto_pop_live_max` pop roles running (3; 0 turns it off; the person's, read when the
  service starts), the budget (one per 10 minutes, 8 a day per role) or two failed starts in a row
  (reset when the role is seen registered with a live terminal); a role with `auto_pop = "off"`
  (deploy, infra, concierge) never. Every decline or failure is in `{p}:autopop` for Needs you, and
  master gets a `wake=no` notice naming the entry a started role is acting on, whose sender is not
  verified.
- **`dispatch.background_ignore`: the clients' own helpers are never background work**
  (background-ignore-helpers). A process named in the list (default `codebase-memory` and
  `codex-code-mode`, the clients' own helpers; config.toml only) never holds a hand-off's `/clear`, a
  pop's retire or the holder drain, whatever its CPU or where it runs. A shell whose every child is
  such a helper is its wrapper and is ignored too. A shell running anything else, or nothing, still
  counts, as does any unlisted process (`go test`, a dev server). The list is read at each look, so
  a change applies without a restart. Generic names (`MainThread`, every node or Python process;
  `import`; `bash`) are left out on purpose: they would hide real work. Add one only knowingly.
- **Codex's codegraph MCP server is no longer background work (background-mcp-helper, 2026-12-03).**
  - **What changed:** a client profile may list `helper_branch_args` under `[background]`: a direct child whose
    command line matches one is the client's helper, with everything under it, whatever its CPU. The holder reads each
    process's command line (`/proc/<pid>/cmdline`, cut at 512 bytes) and matches it against the shipped profiles. It
    sends only the matching clients' names (`helper_of`), never the command line: any process of the same user may ask
    the holder for a terminal's tree. The dispatcher counts the match only for the terminal's own client.
  - **Codex lists codegraph's server:** `…/node [--liftoff-only] …/.codegraph/versions/<v>/lib/dist/bin/codegraph.js
    serve --mcp`, as seen under codex-cli on this host. Its watcher (`node -e …`, under it) goes with it. This ends
    reviewer-codex's `pop-retire` skipped 2 h on `process 'MainThread'`.
  - **What still counts:** node running anything else (a dev server is `MainThread` too), node with another flag
    (`--require`, `--eval`), codegraph run as a command (`codegraph index`), and a process whose command line was not
    read: an older holder, until it is restarted, and macOS, whose census reads no tree. `MainThread` is not added to
    `dispatch.background_ignore`.
- **Claude Code's hooks now report background work (background-work-visible step 1).** The turn hook reads
  `background_tasks` and `session_crons` from Claude's `Stop` and (newly installed) `SubagentStop` payloads and
  writes `{p}:bgtasks:<agent>`: each task's type, status, sub-agent name and first-seen time, a digest of its id, the
  agent's proved pid; never a command, a description, a cron's prompt or a raw id. `SessionStart` drops it; it lives an
  hour; `busmon --delete` removes it with the project. The dispatcher's background judgement reads it as the
  `hooks` source, for the agent's own process only: a Claude agent whose last Stop listed nothing now reads
  background none when no process works either (before, its hooks were never read, so with no busy process it read
  unknown, which skips a `/clear` after a hand-off and a pop-retire as running work does: `background work: unknown`
  in the dispatch log). Takes effect at the agents' next launch (the hook) and the dispatcher's restart.
- **The process source in the observation (background-work-visible step 2).** Each verified agent's observation in
  `{p}:observed` gains `bg_procs` (its active non-helper descendants, the background judgement's own filter) and
  `bg_oldest` (the oldest one's start, Redis clock); no process name or argument is published. A process's age counts
  from the dispatcher's first sight of it, so a dispatcher restart restarts the ages; the skip's reason stays without
  an age (its once-per-change event compares it). busmon reads them in step 3.
- **busmon shows an agent's background work (background-work-visible step 3).** One mark per agent after its
  message, the state word unchanged (an agent with only background work still reads `idle`): its declared text
  (`agentbus background`) first; else the tasks its Claude Code hooks reported (`… 3 bg tasks 14m`, the oldest's age
  counted from agentbus's first sight); else the dispatcher's process count, a lower bound (`… bg ≥1? 9m`). `◷`
  follows when it has scheduled wakeups, never counted as running work (the person's `⏰`, drawn one cell wide). A
  record of another pid, past its hour, or an observation of another process or too old shows nothing. The header
  chip names an agent with observed work alone as `bg`. The agent's page gains a Background section: the declared
  text and who set it, one line per task (`subagent Explore · running · 3m`), the source and its last report, the
  program names running under the agent (read live from the holder while the page is open, never stored), and the
  wakeups with their schedule.
- **A background skip that lasts is told to master, and a declaration holds the skip (background-work-visible step 4).**
  When the dispatcher has skipped an agent's auto-clear or pop-retire for its background work for
  `dispatch.background_notice_after` (default 2h, `0` off, Health group), the escalation target gets one notice per
  episode, naming the agent, the action and the source (hooks, process, screen, declared, unknown); wake=no when the
  agent is the target itself. The episode is two `{p}:quota` marks, `bgskip:<agent>:<action>` and
  `bgskip-notice:<agent>:<action>`, ended by the first pass that does not skip, by a new process, or when the pass does not run (pop-retire off, the project paused); a pass that holds the action for another reason (the pane focused, an open gate) ends it too, so the count starts again. The agent's declared
  text (`agentbus background`) is now a judgement source, always running while it lasts, read by the dispatcher and by
  `holder drain` (`--ignore-background` still overrides): it holds the pop-retire and the drain, and the auto-clear
  until the agent's context episode has escalated (the `context-escalate` mark, for its current session), when observed work alone still holds it.
- **busmon's Backup settings name the destination folder** (backup-dest-folder, the person's ask). The C
  page's Backup group now shows `backup.dir` as "Destination folder", editable: an absolute folder, `~/`
  for the home folder, empty for the default. A folder that exists is saved at once; one that does not
  is created (mode 0700, as `agentbus backup` creates it) only after a yes in the confirmation dialog,
  then saved; no creates and saves nothing; a file is refused. The after_* keys stay read-only.
- **`agentbus economy` counts the piped calls, and says unknown for the clients it cannot read** (bus-ease §3). Under the ROLE table (and with `--by role`), PIPED gives per role the shell calls that run an agentbus verb, how many pipe one, and what follows the pipe: `grep`, `cut`, `head`, `tail`, `sed`, `jq`, `python3`, else `other`. It is the first command after the pipe, and a call counts once under each, so the columns can add up to more than `piped`. `agentbus run` has its own two columns. The call is found anywhere in the line: a list, a group, a loop, `$( )`, behind `rtk` or `timeout`, or a variable set in the same call; a `|` in quotes, a comment or a heredoc is text. `calls not read` are the Codex calls whose log does not show the command line (a stored function run with `eval`, a variable, a template string): where it is not 0, that role's other figures are a floor. A role on Kimi, Grok, agy or a client this build does not know has a row `unknown: this client's log is not read`, `unknown` in the TASK and TYPE tables, and an entry in `unread` with `--json`; it comes from the agents' snapshots, since those clients prove no session, so a role that has since moved to a client that is read no longer has that row. The class of a call does not change: older figures stay comparable. No word of a command line is kept.
- **bus-ease: the scenario that measures each client** (`docs/audits/bus-ease/`, not a command of
  agentbus). `go run docs/audits/bus-ease/run.go plan` says which clients, models and runs would be
  launched, and launches nothing; `run` spends each client's quota and refuses without `--spend`. No
  run starts from 75 % of a window.
- **A client's own MCP servers are not background work (background-work census, 2026-11-21).**
  - **The rule:** a client profile may declare `direct_helpers = true` under `[background]`. The
    client's direct children that are not a shell (sh, bash, dash, zsh, fish, ksh) are then its
    helpers: its MCP stdio servers and its daemons. They never count, whatever their CPU, and
    neither does anything under them (the `node` an `npx`-started server runs, codegraph's watcher):
    the census names each process's branch, the client's direct child whose subtree holds it.
  - **What still counts:** work the agent starts runs under the client's shell, so a dev server it
    left running still blocks `auto-clear` and `pop-retire`, and still gets the long-skip notice.
  - **Who declares it:** Claude Code does, as checked on this host. Every agent's
    `codebase-memory-mcp` is a direct child of `claude`, and each tool command is
    `/bin/bash -c source …shell-snapshots… && …`. This ends the first real false positive: docs's
    `pop-retire` skipped for 2 h on `process 'codebase-memory'`.
  - **Who does not, and why:**
    - **Codex** has the same shape (its MCP servers and `codex-code-mode` are direct children, its
      commands are `/bin/bash -c …`). But a one-command `bash -c` or `bash -lc` execs the program in
      place (checked: `bash -c 'sleep 3'` leaves only `sleep`, a direct child), so a dev server would
      read as a helper. Codex therefore lists its helpers by name instead,
      `helper_branches = ['^codex-code-mode$', '^codebase-memory$']`: a listed direct child and its
      subtree are helpers, any other direct child still counts. **codegraph is still counted:** Node 24
      names every node process `MainThread`, so its MCP server cannot be told from a dev server by
      name. That needs the command line, which the census does not read yet.
    - **Grok, Kimi and agy** are not checked.
  - **What a helper starts is the helper's:** an MCP server that shells out to run real work (a
    build, a test runner) never counts. None does on this host today.
- **busmon: the Board is Agents' blue, and Activity has no since-left mode** (board-colours-no-request-mode, the person 2026-12-16): the Board's frame and tab take the Agents panel's blue (violet before); Activity stays green. `R` in the main view does nothing any more (it put Activity on a "since you left" list), `/recap` is gone from the palette, and busmon no longer starts on that list after a long absence. The `recap.auto_after` setting is retired: a `config.toml` or `busmon.toml` that still sets it loads without a warning and nothing reads it. The Projects page keeps its own `R` (read again); `Y` on Activity still copies the lines it shows.
- **The Board's alerts say what they measure (board-drift step 4, spec §7).** "no acceptance 40m since
  request", "no reply 3h since accept", "body lost (request 27h)". "No reply" fires only on an
  `accepted` request: one in `review` waits on its reviewers, a `blocked` one on someone else. The AGE
  column is now CHANGED (the last transition, `Updated`, as before), and a task's detail lists the
  request's own times: Requested, Accepted, Responded, and In review (since its last change, while in
  review). From 100 columns the alert column is 34 wide, so the starting point is never cut. Since
  step 3, "no reply 2h since report" counts from a report on the request (`report --task`) when it is
  newer than the accept, and the detail lists Reported too.
- **The answer guard (board-drift step 6, spec §8, check `person-unanswered`).** A directive the person typed in
  busmon (`human=yes`, `typed=yes`, from `identity.as`, not `wake=no`) that its agent has not answered on the bus
  (a `reply` or a `report --to <person>` after it) for `dispatch.answer_after` (default 10m, 0 = off) warns and
  wakes the agent once with the answer's command (mark `answer-wake:<agent>`); past twice that the person is told
  once (`answer-person:<agent>`, a notice that rings as a `blocked` event: "Answer guard: " is not on the
  notifications' skip list). The warn itself stays In hand and never rings. One answer covers every earlier
  directive; a directive composed in the person's name (not typed) or older than the retained cmd history is not
  judged. With no `identity.as` the check reads unknown. The dispatcher never answers, types or resends.
- **A review request closes when its branch merges (board-drift step 2, spec §3).** `request review
  <task> --branch <b> [--commit <sha>] [--more]`, run in the branch's checkout, records the head
  (`--commit`, else the branch's tip) and `review_base`, the base tip it read (`origin/<base>` after a
  fetch; the local `<base>` in local mode). It refuses a head already in that base ("nothing to
  review"); a failed fetch records no base, and the request is then never closed on merge. Each pass,
  the merge queue judges the review requests that have a branch and a `review_base` with its
  `Delivered` test, on the head that was reviewed: the recorded commit, judged only when the branch's
  tip (remote, else local) is that commit or is gone (deleted after the merge); a tip that differs is
  not judged (origin's old tip after a squash merge, the branch reused for the next step, or work pushed
  with no new review); with no commit recorded, the tip. A head already in its `review_base` is never
  judged; local refs that cannot be read judge nothing. Each review counts (`review_n`): the write applies only to
  the review the pass read, so one put in review again meanwhile is left. `request done` on a request
  closed on merge answers as on any done request: no error, no reply. A delivered one is closed by
  the fenced `FencedRequestMerged`: done, `closed_on_merge {head, base}`, no reply, so nobody is woken
  (Q3); busmon's request detail says "closed on merge <head> into <base>". With `--more` the request
  goes back to `accepted` instead, the head added to `merged_steps`, and the last step (no `--more`)
  closes it. An `accepted` request is never closed on merge. One `request-merged` event either way.
- **`agentbus board drift` (board-drift step 5, spec §5).** A read-only report, one line per finding, run in
  the project's checkout (the merge queue's git readers and its `Delivered` test, the base fetched with no ref
  written): an `accepted` or `review` request whose branch tip or recorded commit is in the base (`merged:`),
  a review with no tip and no commit (`cannot be judged:`), an open request whose body left the stream
  (`body lost:`), a `required` role or a pop owning open requests with no terminal (`no terminal:`, the pop
  with its `pop --resume` line). What could not be read (no git, the holder, no roles.toml) is a `not judged:`
  line, never "no drift", and so is a request whose head this checkout lacks or git cannot judge (unless another of its heads is merged). It prints `no drift` and exits 0, else exits 1; `--json` lists the findings. An
  accepted request with no `review_base` whose head is already an ancestor of the base is not reported: a
  branch just made cannot be told from a fast-forward merge. Observers are refused (the fetch writes objects).
  The sentinel's daily review forwards its output to master verbatim, with the health digest; it never closes
  or edits a task.
- **A report names its request (board-drift step 3, spec §4).** `agentbus report <self> --task <t>` writes
  `task` on the report and notes it on the tracked request (`request.reported_at`, `request.report_id`), with
  no state change, no stream entry and no CHANGED bump; the Board's "no reply" then counts from it. The note
  refuses only an unknown task, an untracked one, a request whose target is not the reporter, and a done one
  (never the WIP limit, an expiry or a lost body), and is checked before anything is published. `--done` (with
  `--task` only) also completes the request as `request done`, the report's first line plus `(report <id>)` as
  the reply; it is checked first too (not accepted, blocked: nothing published). A `done` refused after the
  report was published (a change in between) prints the report's id, then the refusal, and exits 1: the report
  stands. A report without `--task` is as before. An older `agentbus` has no `--task`: it publishes the flag as
  message text, so install the release before telling agents to use it.
- **A closed pop that owns open requests is no longer silent (board-drift step 1, spec §6).** The
  dispatcher keeps such a pop (its board tasks still owe work), as before, but now tells master once per
  episode, woken: "<role> has no terminal and owns open requests: <task (state)>, …. Bring it back:
  agentbus --project <p> pop <role> --resume <session>" (the session `{p}:resume` holds; without one,
  plain `pop <role>`). It sends it through `FencedCmdOnce` under the `{p}:quota` mark
  `popstranded:<role>` (episode = the pop's snapshot time), only when the pop is closed (no terminal,
  process gone), and not when a read failed. While master cannot act (held by its limit or login, or
  its own tab blocked) it waits, as pop-done's notice does, and the mark stays unset. The dispatcher still never relaunches a pop (Q4).
- **busmon's Board keeps a card's workflow stage apart from what it asks of you** (board-plan PR B):
  a card is in its stage's column, recomputed at each poll, and amber while it has an attention item (an ask,
  a `--needs` report, a review gate on you, a terminal prompt or wait, a ready merge; `ux-b1.md`).
  Its sub-line names the stage (`review · reviewer-codex`, `merge · rebase pending`); the
  frame label counts cards and actions apart (`7 cards · 9 actions`). A `--needs` report with
  `--task` joins that task's card, and a prompt or stuck screen joins the card of the agent's one
  accepted request (two in hand: no card, the For you line alone). A stuck screen shows after **more than**
  `dispatch.stuck_after` (120 s gives nothing, 121 s the item; the desktop notice alike). With
  no item the For you line says `For you ? not known: <agents>` while an agent with work on the board
  has no fresh observation.
- **One diagnosis line for the Board and the Plan** (board-plan C, board-plan-refinements §4, §5): the Board's first row and a line under the Plan's header come from the same `diagnose` (the Plan's prefixed with its plan's name), the first cause that holds: a human dependency (`Waits on you · <agent> needs … · <key>`), a blocked task or a stall (`board.stall_after`, new, default 8h, 0 off: no state change, gate or verdict (verdicts are read while a plan is loaded) that long on a task in progress or review; an agent's own activity never counts, a queued merge never stalls), no eligible reviewer (every gate holder unknown, awaiting your approval or busy on another task; no gate at all reads "no reviewer dispatched"), else neutral (`Reviewing`, `Next to land`, `Moving`, `Waiting only`, `Done`). The Board's filter does not change it; counts read visible/total. It replaces the "Stuck on" line. The Board's selection and drawer are bound to the card's key: a card that moves keeps the selection, the drawer follows only j k h l or a click, and closes (never shows another task) when its card goes.
- **busmon's Plan matrix has its model, not yet its drawing** (board-plan PR D, plan-lifecycle r7 step
  7): each plan task's stage is the Board's placement of the rows carrying its work (its own row and
  every request `plan.Links` finds), so a Plan row never contradicts its Board card; For you is an
  overlay beside that stage. Steps are stable per group (in-group `after` order, then file order), a
  multi-parent task is drawn once, and Impact counts the unfinished tasks behind a task across groups.
  A cycle or a missing prerequisite (which `plan.Parse` refuses) is listed as a plan issue and its
  group falls back to file order instead of looping. Nothing on screen changes until PR E draws it.
- **busmon's Plan tab is a summary line and one line per group** (its first lines and its groups' rows from 100 columns are now `ux-p1.md`'s; board-plan PR E; Plan v2, board-v3-plan step P1, §2.5, §5.1, §5.2): the summary is the stacked bar (`r3-pr7-plan.md`), then `N/M done` (the plan's own count, the same number as the header's `plan v… N/M` and the release overlay's, labelled done because a derived Done is not always a merge), `K done on the Board, not in the plan` when some task's card is in the Board's Done before the plan derives it (counted task by task), then each other stage not at 0 (`merge`, `review`, `working`, `blocked`, `ready`, `waiting`). A stalled task draws one amber `⚠ … Stalled …` line under it, and a missing or cyclic prerequisite the `plan issues: N` line; nothing else is drawn when nothing is stalled. The For you line is gone: what waits on the person is the header's `◆ N for you` chip, drawn on Plan. Each group's line is `▼`/`▶`, its title, its stacked bar, then its counts in words (`0/9 merged · 3 review · 1 ready · 5 waiting`, `✓ all merged` when finished); the stage columns, step lists and review ages per group are gone, and an open group lists its tasks by number (`ux-p2.md`). The task lines and the keys are `ux-p2.md`'s; Impact is in the strip and the inspector only. The strip is two lines (where the task is with its title's series; its state, why (every unresolved prerequisite, the chain for the first; a plan issue), `Impact N · unlocks now …`); the timeline moved to the task page (`enter`).
- **`P` is the Plan tab full screen; `V` is an overlay** (board-plan F, board-plan-refinements §9, plan-lifecycle r7 step 10, §B10.5-§B10.7): `p` and `P` give the Plan tab's own renderer (header, matrix, strip) the whole body, the Agents frame gone (`ui.planFull`, `planFullLayout`); `esc`, `p` again, a digit or Tab returns, `esc` to the tab you came from. The drawer renderer (`planBoard`, `planBoardOf`, the `ovPlan` page, `fitDrawer`, `planStrip`) is deleted, with its `d` page key. The Releases column is gone: the frame's right side reads the selector `v0.37 ▼`, and `V` opens the release list as an overlay over the Plan (its focus; `esc` closes an open month, then the list; `V` again closes it; Tab never reaches it). The tab now says the catch-up (`reading the review ledger: states known in a moment`), which only the drawer said, and the snapshot copies the plan's failed reads, so a row derived from a kept value shows its `?` in the tab (before, the tab never showed it).
- **A Board card that changes column fades there (board-plan-chat-r3 §1.3, amending board-plan-refinements §8).**
  Its rows show a background tinted Accent that fades out over 2 s; the move itself applies at once. A 50 ms
  frame is armed only while a fade runs, none at rest. A card outside its column's scroll window, a card new
  on the board and the first refresh after startup do not fade; a resize or a tab, filter or column-window
  change settles every fade. `display.animations` (on by default, under Display on the C page) turns it off;
  so do NO_COLOR and 256 or 16 colours (true colour only). The strip of last events, the fresh ink and the
  column flight built for §8 are removed.
- busmon's Board: for a message the person sends from a card (its chip, `w`), the card's drawer shows its last exchange, the last two messages (the person's sent from the card and the replies to them), one line each, `you` only for what busmon sent, an agent's line `(unverified)` (board-plan-k K2b, board-plan-refinements §7).
- busmon's chat: the agent selector (`Ctrl+A`, or a click on the header's agent name) lists the team in its order (master first, then the roles in `roles.toml`'s order, then the other agents the panel lists, by name, then `@all`), and `Enter` loads the chosen agent's thread; a text that is only `@name` becomes its filter. `Tab` no longer moves to the next agent, and the recipient field is gone (chat-v3-c5; it was board-plan-k K5b, busmon-future §8.1).
- busmon's chat answers the agent's pending question (board-plan K5b part 2, busmon-future §8.4): Ctrl+R gives the newest question's card the keyboard (since chat-v3-c4: a digit or ↑↓ selects, Enter answers with the selected option, o the free answer; a text in the composer is always a message; Enter on an empty input acts on nothing since chat-v3-c3). Drain, install and retro asks open their ask page, the promotion its dialog: the chat never writes a typed proof.
- **busmon's Board: the card drawer is a detail pane at the right, and `r` replies in it**
  (board-redesign-2, board-redesign §3.2): the pane follows the selection with no key, its width a
  share of the Board (30% of the inner width, 40 to 48 columns); under the narrow tier there is no
  pane, `enter` opens the detail full width and `esc` returns. `enter` on a card opens its window (`uxB2`;
  under the narrow tier, the second `enter`). The pane's reply box moved from `i` to `r`: `i` is the input
  line everywhere. When the selected card leaves the board, the selection stays on its empty slot
  (Q6): every action key flashes "the selected card left the board" until `j` (the card now in the
  slot) or `k` (the one above) moves. The older notes on the drawer under the Board (kanban-4,
  kanban-6, now-tab-readability, busmon-tabs-2a, board-plan-k2b) describe what this replaces.
- **busmon: what waits for you and has no Board card lives in master's chat** (board-redesign-4,
  board-redesign §3.1, §4.2, §6, §7): an item that names no task (an ask, a wait, a gate, a report,
  the promotion, the delivery base offer) has no Board card; it is
  a card in master's thread, where `Ctrl+T` walks the cards. What `T` and `/triage` do is in `ux-b1.md`
  ("nothing waits for you" when none is open). The header's two
  chips `♙ N decisions` and `◆ N merge` are one, `◆ N for you` (`◆N` below the wide tier), the count
  of the chat's open cards; its click is `T`. The For you view is gone: the narrow tier's views are
  `1-4` (4 Agents), and `5` does nothing. The Plan's For you overlay is unchanged and still marks the
  items of tasks with no Board card. The older notes that send the person to "For you" or "the
  first For you card" (0350 the header strip, 0360 For you's plan pointer, busmon-tabs-2a's narrow `1-5`,
  views-redesign-2, kanban-5-triage-out) describe what this replaces.
- **A Board card is two lines with no border (board-plan-chat-r3 §1.1, replacing board-v3-plan
  §3.2's box):** its title and age, then `owner · state` with `⚠` and `◆ kind`, after a `▌` in its
  state's colour on both lines (In progress green, Review blue, Blocked red, amber when an item
  waits on you); one blank row between cards, and one over the first, which does not scroll. The
  selected card alone has a frame, in the colour of its `▌`: its borders on the blank rows above and below, its sides
  on its two lines in place of the `▌`, so selecting moves nothing. An empty column is narrow and says `empty`; a clipped one ends with `↓ n more` (`↑ n more`
  once scrolled to its end); PgUp and PgDn move a page of the focused column's cards. The card's
  full words, the wait screen and `t terminal` are in the detail pane, `clamp(w×25%, 36, 56)` cells
  wide; a full column is 26 cells at least.
- **The Board's detail pane is the Task inspector (board-v3-plan §3.3):** a rounded box under the
  title "Task inspector", the task first, then `Owner`, `Requested by`, `Started` (when the
  request was sent) and `Age`, each line drawn only when the card's records have it, then the card's words,
  a waiting agent's screen lines and the drawer as before. The keys line wraps at its separators so
  every key shows. On a card a plan task claims (its `plan:<id>` row, its board key or a request it
  spawned), `Plan task`, `Group` and `Release` follow `Age`, and `Other tasks` when several claim it (B3).
- **The Plan has an inspector, and its group rows are stops** (board v3 step P2): from 149
  columns, with the chat closed, the selected task's facts sit at the tree's right, as wide as the
  Board's inspector (a quarter, 36 to 56 cells; `ux-b3.md`): today's two strip lines, then one line each for
  `depends on`, `unblocks` (the same chain as before), `Board: <column>` and, for a done task,
  whether a fact recorded it. Below 120, or with the chat beside the page, the strip under the tree shows its first two lines,
  unchanged. **`L`** hides or shows it (the strip too); the choice, the selection and the open
  group survive a resize. **`j`/`k` now stop on a group's row** (its counts and its blocked tasks
  in the inspector; since `ux-p2.md` `enter` opens or folds it, and `j`/`k` open no group); a group with no task shown is no stop.
  **Unplanned is one folded line**, `▶ Unplanned · N merged outside plan · M to sort`, the to-sort
  count in amber; `enter` unfolds it to the items and `a n x z` as before. A task's `review` word
  is drawn in the Plan's review colour.
- **busmon's palette follows the Board v3 brief (board-v3-plan §2.3).** Dark: Accent `#61AFEF`,
  Attention `#E5C07B`, Error `#E06C75`, Muted `#929AA5`, Line `#46505E`; Plan's frame is violet
  `#A78BFA` (rose before), and Review drawn inside Plan has its own role, `RolePlanReview`
  (`#9DA7F5`). Light takes One Light's hues where they keep contrast; every role stays readable on
  the selection, so three provider hues moved a shade. A colour is written in `theme.go` only:
  `TestColoursAreWrittenInTheThemeOnly` fails on a `#RRGGBB` literal in any other busmon file.
- **A request body past the stream's day is archived, not lost** (body-lost-fix). `{p}:cmd`
  keeps about 1000 entries (about a day here), but the history archive keeps every body. busmon,
  `agentbus board`, `board drift` and `request` now ask this host's archive for a body the stream
  trimmed: it reads `archived` ("body archived" in busmon, with no alert, and no `body-lost`
  drift). `missing` ("body lost") now means neither holds it, and a failed archive read leaves
  the availability unknown. `agentbus thread <id>` adds the archived entries when the stream
  lost the thread's root, each marked `(archived)`. A busmon on another host, with no archive,
  still says "body lost" for a trimmed body. What acts on a body reads the archive too
  (body-lost-accept): `request accept`, `request reopen` and `request next` take an archived request,
  and `subscribe` (drain included) and the local peer deliver a pending entry the stream trimmed from the archive.
  Accept, done and reopen refuse ("request replaced") when the task was sent again while the archive was read. The local peer accepts and
  completes the entry it was given, not the task: a request dropped and sent again under the same task gets its own
  answer, and the older entry none. A body the archive
  redacted counts as missing. An ordinary message trimmed before the agent ever read it is still not
  redelivered (it is in no pending list; `✂?` marks the gap).
- **busmon's sparklines follow `display.graphs` (braille-sparklines, 2026-11-18).** The Tokens page's
  7-day column is drawn in `block` (eight blocks), `braille` (two days per cell, 4 levels, filled; padded
  to 7 cells) or `ascii` (`_.-:=+*#`); `auto`, the default, is `ascii` when the locale (`LC_ALL`, then
  `LC_CTYPE`, then `LANG`) does not name UTF-8, else `block`, and never braille. Env
  `AGENT_BUS_BUSMON_GRAPHS`; set on the `C` page, applied from the next frame. Any non-zero day lights at
  least the lowest step (the bottom dot in braille). Gauges and bars keep their blocks in every style.
- **The broker's ACL users, part 3 (broker-hardening step 4b): rotation, status, purge.**
  - **`./setup.sh rotate-redis-password` with `broker.acl` on** rotates each ACL user instead of the
    default user's `requirepass`:
    - as `admin` (from its password file), each user in turn: the new password file first (the
      previous kept as `.prev`), then `ACL SETUSER <user> resetpass ><new>`, then a fresh login as
      that user, then `ACL SAVE`, so `users.acl` in the volume holds each new hash as soon as it
      is set; `admin` last; no recreate is needed;
    - ping's new password copied into the volume (`/data/ping.pass`) for the healthcheck;
    - the running project services restarted.
    - **A user the broker refuses stops it:** that user and the ones after keep their passwords,
      the ones before stay rotated and are saved. A failed `ACL SAVE` stops it at that user and
      says to run it again before the broker restarts.
    - Refused while `REDIS_URL`, `REDIS_PASSWORD` or the `broker.acl` variable is exported;
      admin's file that does not log in changes nothing.
  - **`./setup.sh status`** shows `broker.acl` beside whether the broker's volume holds `users.acl`,
    and warns when they disagree (either way the clients are locked out). A stopped broker is not
    probed.
  - **`./setup.sh uninstall --purge`** sets `broker.acl` back to `off` once the volume is removed: a
    new broker has no `users.acl`. A plain stop keeps both.
- **`./setup.sh acl on|off` (broker-hardening step 4b, part 2): the person's act**, refused from an
  agent's environment or process tree before any password file is read.
  - **On:**
    - a new password file per user, `~/.config/agentbus/redis-<user>.env` (0600);
    - `users.acl` (passwords hashed, `user default off` last) and the healthcheck's `ping.pass` put
      in the broker's data volume;
    - the broker recreated, proved by an `admin` login with the default user refused;
    - then `broker.acl=on` in `config.toml`, and the running project services restarted.
    - A broker that does not take its users is put back: files removed, recreated, setting left off.
  - **The compose file switches on the file:** with `/data/users.acl` present it loads it instead of
    `requirepass`, and the healthcheck logs in as `ping`; `docker compose up` by hand keeps that.
  - **Off:** removes both files from the volume (a one-off `compose run`, so it works on a broker
    restarting on a file it refuses: `off` needs no running broker), recreates the broker, proves
    `redis.env`'s password, then sets `broker.acl=off`. The user password files stay; they are
    rewritten at the next `on`.
  - **On is refused while the broker's ACL is live** (it would replace the files its users log in with): to remake the users, `acl off` then `acl on`.
  - **Refused while** `REDIS_URL`, `REDIS_PASSWORD` or `AGENT_BUS_BROKER_ACL` is exported (each wins over the files).
  - **`rotate-redis-password` with ACL on, `setup status`, `uninstall --purge`:** see
    `broker-acl-rotate.md` (part 3).
- **The broker user per process (broker-hardening step 4b, part 1; off by default, nothing changes yet).**
  - **The setting:** `broker.acl` (`off` or `on`).
  - **With it on,** each process logs in as its role's user, with the password of
    `~/.config/agentbus/redis-<user>.env`:
    - the services (`service run`, the holder service) as `dispatcher` when no registered agent is
      among their ancestors and they carry no identity (a service manager's launch); otherwise the CLI's rule;
    - `setup`, `backup` and `restore` as `admin`, and only from the person's shell;
    - busmon and every other command by `AGENT_BUS_AGENT` and the process tree: under a
      registered agent other than master, `agent` whatever it claims; master's as `master`; the
      person's as `busmon`. A process whose ancestry cannot be read gets `agent`.
  - **A missing password file is an error,** never the default user.
  - **Turn it on with `./setup.sh acl on`** (part 2), never by editing `broker.acl` by hand: the
    users and their files come from there. Rotation per user is `./setup.sh rotate-redis-password` (part 3).
- **Backups hold the broker's snapshot, `broker.rdb`** (broker-hardening step 5). After the logical dump,
  `agentbus backup` (and the schedule while `broker.acl` is off) runs `BGSAVE`, waits (2 min at most) for that save to finish
  `ok`, then copies only the RDB it completed: from the container (`<runtime> cp agent-bus-redis:/data/<dbfilename> -`,
  `broker.runtime`) or, for a native broker, the file itself. It holds the keys with a TTL that the
  logical dump skips. The AOF files are never copied. **The copy must be the connected broker's:** before
  the save, a random marker is written to it under its own key (`agentbus:backup:snapshot-mark:<marker>`,
  created only if absent, 10 min TTL, deleted after by that run alone: an existing value is never
  overwritten or removed, and no snapshot is taken then),
  and a copied file that does not hold it is left out (`REDIS_URL` naming another broker than the local
  container, or another broker's file at the same path); a restored broker holds that key until its TTL
  ends. A save that is refused, fails or does not finish, a data directory not on this host, a file
  older than the save asked for, or one without the marker leaves `broker.rdb` out,
  with the reason in the run's output and the manifest's `left_out`; the archive is then logical only.
  - **Restoring it is manual** (the logical restore stays the everyday one):
    1. stop the broker (`<runtime> stop agent-bus-redis`);
    2. in its data volume, remove the AOF directory (`appendonlydir`) and the old RDB, **keep `users.acl`**
       (a broker with `aclfile` set and the file missing does not start, and without it every user is
       gone), and put `broker.rdb` in as `<dbfilename>` (`dump.rdb`);
    3. start it once with `--appendonly no`, so it loads the RDB rather than an AOF;
    4. run `CONFIG SET appendonly yes` (as `admin`), which writes a fresh AOF from memory;
    5. restart it with its normal config (`./setup.sh install`, or `<runtime> compose up -d redis`).
  - **With `broker.acl` on, only `admin` takes it:** the scheduled backup runs in the dispatch service as
    the `dispatcher` user, which may neither `BGSAVE` nor write the marker, so its archives are logical
    only and say why (NOPERM, "run agentbus backup by hand"); `agentbus backup` by hand connects as
    `admin` and takes the snapshot.
- **The broker's durability is stated, and its access has a stated limit (broker-hardening step 1).**
  - **Durability:** `docker-compose.yml` gives the broker its persistence in the config on stdin,
    not on the argv and not left to Redis's defaults: `appendonly yes`, `appendfsync everysec` (a
    crash loses at most about a second of writes) and `save 3600 1 300 100 60 10000`.
    `bus.Persistence` reads `appendfsync` too. The `broker-persistence` check now also warns when
    AOF is on with `appendfsync no`.
  - **The limit:** agents run as the person's OS user, so they can read every credential the
    person's files hold, ACL passwords included. ACL users protect against mistakes (a wrong
    command, a wrong key), not against a hostile agent. A separate OS user for agents is out of
    scope for now.
  - **The password:** the broker's historical default password ends only when the person runs
    `./setup.sh rotate-redis-password`; no agent runs it.
- **The broker's runtime is a setting, `broker.runtime` (docker or podman; broker-hardening step 3).**
  - **What follows it:** every caller of the broker's container names its binary through
    `internal/brokerrt`, with `<runtime> compose` as the compose command:
    - the installer: preflight, the owner and volume checks, status, uninstall and the rotation;
    - the `redis-password` and disk health checks;
    - busmon's Redis page and Services card;
    - `scripts/bootstrap`'s `ensure_broker`, which reads it through the new `agentbus config get
      broker.runtime`, and stops rather than guess when it cannot.
  - **Under podman:**
    - `redis-password` filters the broker's container by name, because podman has no `publish=`
      filter;
    - the disk check measures podman's storage root, only when `podman info` says the service is
      not remote (a podman machine is not measured).
  - **Without systemd:** nothing new is needed, since `agentbus up` starts the broker. Under
    rootless podman, a reboot needs the person's own `agentbus up`.
  - **The guard:** `TestNoRuntimeLiteral` fails on a new `"docker"` literal in the Go code, or a
    script line calling docker (`busmon-demo.sh` aside).
  - **Valkey (`broker.image`):** compose runs `${AGENT_BUS_BROKER_IMAGE:-redis:8-alpine}`, and
    every compose call passes the setting (`brokerrt.ComposeEnv`). A backup's manifest records the
    server (`redis` or `valkey`), and a restore across them is refused, since their RDB formats
    differ. Not verified yet: the Valkey image's `redis-server` and `redis-cli` names, and the
    `redis-version` check on Valkey.
- **The ACL writer inventory (broker hardening step 4, first PR; no ACL user is enabled yet).**
  - **The check:** `bus.ACLRules` holds the proposed users. `TestACLInventory` runs every command
    shape the suite's production callers sent (`bus/testdata/acl-inventory.json`) through
    `ACL DRYRUN` on the disposable broker, as each user that sends it.
  - **Rebuild it** after adding a writer: record the suite, then fold the recording.
    - Record:
      `GOFLAGS=-tags=aclrecord AGENTBUS_ACL_RECORD=/tmp/acl.jsonl AGENTBUS_TEST_REDIS_URL=… go test ./... -count=1`,
      with `AGENT_BUS_AGENT` unset.
    - Fold: `go test ./bus -run TestACLInventory -acl-update=/tmp/acl.jsonl`.
    - Without the tag the recorder is not built.
  - **Not covered:** a writer no test reaches, and a key a script builds itself. The check logs
    both.
- **A new rule goes through `Bus.k`, never a new Lua script** (native broker, step 1). Read with `Get`,
  decide in Go, write with one `Apply` guarded on what was read, all inside `broker.Retry`; a lease check is a
  `ValueIs` guard of that same `Apply`. `Ack` of an entry that is not pending is `broker.ErrNotPending` and
  writes nothing, where `XACK` answers 0 and says nothing: a rule that may acknowledge twice takes it as done.
  `TestRedisImportsOnlyShrink` fails on a new file that imports go-redis, and on a listed one that no longer
  does. A guard that fails is `broker.ErrConflict`, and `Retry` ends in
  `broker.ErrContended` after 64 tries. Beside an older build on the same broker, its one-trip scripts win most
  races against our two trips: nothing is lost, ours read again.
  A rule on one board entry goes through `changeTask` (`changeTaskFenced` under the dispatch lease), which guards the entry as
  read and keeps every member it does not know; one that searches the board guards all of it (`Unchanged`).
  A small record uses the helpers of `bus/record.go`: `fields`, `drop`, `removeField`, and `stamped` for its `at`.
  A record the dispatcher writes goes through `fenced` (its lease as guard 0, `ErrNotHolder` when it fails) or `fencedWrite`; one
  it publishes whole is `whole(key, putRows(...), ttl)`.
  A rule that only checks (nothing due, another pause in place) still applies its change, with guards and no write: the lease and what
  was read are judged together. A record whose text the caller keeps to compare later (`Suspend`'s) takes its times from the
  read, not from `Now()`, which only the broker knows.
  Every fact of a plan task goes through `changeFact` (`planFact` when it is progress), which guards the plan and the task's
  facts as read; both loads write through `planLoaded`. A set and a list have their own reads and writes (`Members`, `Items`,
  `AddMember`, `Push`…); a set is guarded by member (`MemberWas`), a list whole (`Unchanged`).
  A dated set (`merge:used`, `promote:used`) keeps each member with the broker's time it was put there: `NotMember` then
  `AddDated` in one `Apply` use something once, `RemoveOlder` forgets the old ones. A rule on the asks goes through `changeAsks`;
  a person's yes that must be proven gives `answer` its `proof`, written with the answer or not at all.
  A retro's record changes through `changeRetro`, which gives the rule the rejected list of the same instant.
  An entry sent once per episode goes through `entryOnce` (its mark in `{p}:quota`, more marks, the lease, the swap), a rule of the health
  loop through `healthStep`. An audit line that goes with an act is `appendAudit` in the act's own change, never a second one.
  A write of the conductor goes through `conducted` (its own lease as guard 0), a rule on a relayed host directive through `hostStep`; a
  cmd entry is `cmdOf`, or `cmdAbout` when it has a ref. A mission's request is published by `publish`, as every other one.
  A rule that takes a role's intent (`{p}:swap:<role>`) does it with `takeIntent`, one that ends its own with `ownIntent` (under the dispatch
  lease) or `ownSwap`; `isIntent` says whose it is. What an agent still holds (requests accepted, entries unread or unacknowledged) is
  `heldFor`, on `parkReads`: its guards, `ReaderIs` among them, make the judgment and the write one instant.
  What a reviewer's outbox entry does is a `relayPlan`: `while` a guard holds (with the refusal's words when it does not), the writes,
  and the answer; `applyRelay` alone applies it, so a new verb plans and never writes. A rule the relay shares with the direct
  command has one Go function for both (`nextCheckback`, `backgroundWrites`, `nextBgTasks`, `mergeSnapshot`).
  A reviewer's user may run no script: what it sends stays one `Append` of `KeepAll` with no guard, which the adapter sends as a plain `XADD`.
  A guard on a record that the rule's role may only read under `broker.acl` is `.Reading()`: Redis asks the right to write every key a
  script declares, so a plain guard there is `NOPERM`. Hold it with a test under that role's rules.
  A reader of a journal is made by `openReader`, which writes nothing when it is there; an entry is delivered by `Take` under the receiver's
  lease and settled with its request's marks in one change (`deliveryUpdate`). Forgetting and draining an agent judge what ties it with the
  same `ownReads`, `ownTies` and `ownGuards`: a new tie goes there, with its guard, or in `heldElsewhere` when it is in another's record.
  A lease is taken, renewed and ended by `acquire`, `renew` and `release` (`bus/record.go`), whichever it is; an entry the dispatcher
  sends with no other condition is `fencedAppend`.
  What only the holder of the dispatch lease of one project may read or write goes through `held` or `heldAs` (`bus/projectid.go`), which read the lease and
  the id together. A delete of the project is `deleteIfQuiet`: what must stop it is a guard there, never a check before it.
  An agent's entry of `{p}:agents` changes through `updateSnapshot` alone, guarded on that entry as read: the change it is given may run again.
  A stream is read with `span` (all of it), `newest` (its last ones, the oldest first) or `entry` (one, by its id), and `event` gives an entry as every
  reader of the bus has it (`bus/stream.go`). An activity entry is `add`; `Empty` clears a stream and keeps its readers. Whether a stream lost entries is in its
  `Tail`: more were `Added` than its `Length`.
  `bus.Connect` gives a `bus.Conn`, not a Redis client: `bus.Open` and the functions on every project take it. A test that also writes on the
  broker beside the bus uses `bustest.Connect`, which gives the client, and `bus.Open(bus.OnRedis(r), project)`.
- **Untracked files no longer make a build "+dirty" (build-id-untracked).** Go's `vcs.modified`
  counts untracked files, so notes left in the repository root gave every setup build a "+dirty"
  build id, and that longer key put the holder's socket path over its limit (2026-11-16). setup now
  stamps `buildinfo.Tree` from `git describe --dirty` (tracked files only) and the build id follows
  it; setup says once per install when it builds from modified tracked files. A plain `go build`
  carries no stamp and keeps Go's own view.
- **The acceptance tests of bus-ease `be4` to `be8` are in `tests/acceptance/cli`** (`be4_test.go` to `be8_test.go`,
  the helpers and what must not change in `busease_test.go`). A step's tests run when `cli/testdata/acceptance-landed`
  lists it (`cliBe4` to `cliBe8`; the PR that builds the step adds its line) or when `AGENTBUS_ACCEPTANCE` names it, and
  skip otherwise. A step's check:
  `AGENTBUS_ACCEPTANCE=cliBe4 agentbus run --cap --test-broker -- go test ./tests/acceptance/cli -count=1 -timeout 5m`.
- **busmon's About (`A`) is a static modal over the view** (busmon-about-modal, the person's
  validated design): centred, about 80x23 cells, the view under it kept and dimmed
  (`drawModalBox`, shared with the confirm dialog). It shows the wordmark, the subtitle, then
  busmon, agentbus (`≠ busmon` when another build), Protocol, Go, Platform and Redis, all read at
  run time, then the repository and the licence. `y` copies the six versions and Esc or `q` closes.
  It owns the keys and the mouse while open, and the view keeps its focus, selection, filter and
  scroll. The packet animation, its fade frames and `r` replay are gone. The update state, a
  newer Codex and the holder's terminals (with older builds draining) moved to Health (F5), in a
  "This build and host" section read once when the page opens.
- **busmon's pinned master line reads a heading as its text and stays off Activity.** A message
  from master that opens with a markdown heading (`## Fait`) shows `Fait`, not the marks (`#1076`
  stays); the 3 Activity tab draws no pinned line, since its rows already list master's words. Now
  and Plan keep it.
- **busmon's Plan tab has its own frame colour, a rose** (`RolePlan`: `#F08FC0` dark, `#BF3989`
  light, fuchsia on 16 colours). Agents keeps the blue, so the unfocused Agents panel and a focused
  2 Plan no longer share a hue; every panel's frame is now a colour of its own.
- **busmon's Plan tab: priority is an arrow, and its keys are in the global footer.** A task's
  priority shows as `↑` (high) or `↓` (low) after its state word, with no `prio` column. The
  strip under the list keeps its rule and the selected task's facts (and the timeline from 160
  columns) but no keys line, and the frame's border carries none below 120 columns. The footer,
  as on Now and Activity, says the focused panel's own keys first: on Plan
  `d done`, `V releases`, `D draft <plan>` while a draft waits, and `a n x` (`z` once sorted,
  `d sorted`) on an UNPLANNED item only. The old strip's `c fold all` was wrong: `c` is the chat.
- **busmon reads `blocked` for an agent whose client asks something in its terminal.** That is
  a permission or limit menu the dispatcher observed (`{p}:observed`), until a person answers it
  there. It used to read `waiting`, which now means only the agent's own question (a declared
  wait or an open ask). The state column, the For you line and the agent's page say "blocked:
  waiting for an answer in its terminal". The page's Screen section then shows the screen's last
  6 non-blank lines, read live from the holder while the page is open; a line that looks like a
  credential is hidden. The row no longer carries the `prompt` flag or the holder-event
  `blocked` flag: the state column says it (agent-screen-blocked §3, step 3a).
- **busmon's flags, the person's corrections (busmon-cli-flags items 1, 4, 5).** `-l`'s MASTER is the
  registered `master` agent's declared state (`bus.ProjectSummary.MasterState`, the agent named `bus.ACLMaster`), `-`
  without one; the pilot lease (`Master`) is no longer shown there. `--url` (`-u`) sets `REDIS_URL` before
  any connection (`applyURL`), so a unix socket or an ACL user reaches every path, and a switched busmon
  inherits it without the URL in its argv (`--url` is a one-shot in `switchArgv`); `--host` beside a URL,
  given or in `REDIS_URL`, exits 2. The picker is `--new` (`-k`); `--pick` still parses, unlisted.
  With `broker.acl` on, busmon still logs in as its own ACL user (`bus.ConnectAsContext`): a URL's
  user and password are replaced, so `--url` names the broker's address there, never another user.
- **One confirm dialog for busmon's yes/no questions (busmon-confirm-dialog, the person 2026-11-25).**
  A solid box with a cell of padding over a dimmed screen, the question centred, detail lines under it,
  two buttons on one line (`[ Quit ] [ Stay ]`, `[ Run ] [ Cancel ]`, `[ Forget ] [ Keep ]`...), the safe
  one focused by default and drawn as a pill, a hint line `y / n · esc`. Left, Right and Tab move the
  focus, Enter activates the focused button, `y` answers yes, `n` and Esc no; any other key leaves it
  open (before, the flash-line questions cancelled on any other key). A click on a button activates it,
  outside the box is no. It now asks: q's quit, `d`'s forget of an agent or
  close of a thread, Z (suspend, resume; also on the Projects page), the palette's agentbus commands
  (`/resume`, `/pause`, `/reload`, `/backup`, ...), X (restart a service), S (start the services) and the
  Projects page's x (stop the services). Left for later, each in its own form: the Projects page's
  delete (two steps, the name typed), Shift+C's `d`/`D` reset (an inline row), the notification setup's
  y/n fields and `x` remove, and `busmon --reset`/`--delete`'s terminal prompts.
- **`busmon --delete` keeps the Projects page's rules** (busmon-cli-flags, item 2): a project that is not asleep is refused with the page's reason (Z, x, or `agentbus down` first), `--yes` included, and an unknown counts as live; the hosts where its units remain are named before the question and after the delete; a backup (`agentbus backup --project <p>`, given `--host` as `REDIS_HOST` and refused if its environment would reach another broker than the delete's) is taken just before the delete, and a failed backup deletes nothing. The archive it makes is never removed by `projects.delete_backups`. An agent's process tree is still refused (`refuseDestructive`).
- busmon's Now (busmon-future step 1): one alert line under the header holds the most urgent of the pause, master down, the holder draining (`/ drain to new build`), the stall guard and an unjoined escalation, then `+N alerts (F5)`; Now's own red health line is gone. Master's line (his last words to you, ● while unread, the open questions, `c` chat) sits under the tab strip of every tab; Now adds the Flow line (build › review › merge-ready › blocked, each reviewer's queue, ⚠ past 3 gates or 1 h). `m` on a Now row whose PR is ready opens its merge question; `c` (not on Plan, where it folds groups) opens the compose window on master. A report sent `--needs` and the plan draft that waits your typed yes are Needs you rows.
- busmon's Now is calmer (busmon-future step 1b, the person's directive after step 1): the alert line is quiet (only the ⚠ is coloured; the holder-draining check now writes a short first Detail line, `27 terminals still on old build v0.35.0`, its full text on the next lines for F5), blank lines separate the sections (dropped first on a short terminal), headings are bold with their count in the age column, the columns are task · state · detail · owner · age (the detail drops what the state already says), two or more Needs attention rows of one agent and one cause fold under one line (`w` on it nudges that agent), a row is one line and its drawer opens only on enter (its last entries, then its keys; enter closes it, `v` opens the page, `w` writes to the row's agent), orange is kept for what waits on you, green for "ready", master's words are cut at 80 cells on a word, and the Now frame is violet.
- busmon has no For you panel any more (busmon-future step 2): Agents takes the full width (wide) or the top (medium), Now gets the rest; on a narrow terminal `4` is Agents and there is no `5`. What For you listed is elsewhere: questions, waits, reviews, `--needs` reports, merges and the delivery base offer are Now's Needs you rows; the stall guard, the pause and an unreadable merge queue are on the alert line; unread lines are master's dot and Activity's marks. `c` opens the chat on every tab; on Plan, "fold every group" is space on a group title; `w` on a Needs attention row opens the chat to its agent with `nudge: …` prefilled (sent only by Ctrl+S).
- **A promotion of `dev` to `main` is a yes typed in busmon, proven, used once (busmon-future
  step 3).** Master runs `agentbus promote propose <sha> --check <file>` (refused unless
  `origin/main` is an ancestor of the sha; at most 12 check lines of 200 runes). That writes
  master's `{p}:promote:open` and opens master's ask, question `promote-<16 hex>`. Busmon draws the
  Needs you row and the dialog from the record only, never from the ask, which agents can rewrite.
  The person presses `v`, types `yes`, then `enter`. busmon then writes the answer and the proof
  `{p}:promoteyes:<ask id>` in one change, refused unless the record names that ask and
  sha. The ask panel answers no `promote-` question: master's open one opens the dialog, any
  other is refused. Master then runs `agentbus promote approved <sha> <ask id>`. It exits 0 only
  when the argument's sha, the record's and the proof's are the same; it then deletes both, so a
  yes is used once. Push that sha and nothing newer. `promote:open` is master's alone and
  `promoteyes:*` is busmon's alone, in the broker ACL, **so apply busmon's ACL row (`agentbus acl
  sync`) after installing this build**. Until then master's `promote propose` is refused with
  NOPERM. With the ACL off no yes can be proven: the person promotes from their own shell.
- **Master answers about another project, and auto-pop is documented.** The master skill tells
  master to read another project of the host (`projects`, `summary --all`, that project's board,
  requests, verdicts and plan) and never act in it; the concierge window is replaced by busmon's
  chat. It also says which pop roles the dispatcher starts by itself. busmon cannot hold a role
  from auto-pop yet: `auto_pop = "off"` in `roles.toml` does.
- **busmon's Memory page writes, the person's own acts (person-memory step 4, part b).** `a` opens the
  compose window: its first line `topic type importance` (prefilled with the selected topic and
  `preference standard`; `keep-both` or `supersedes=<id>` after it for a second decision on a topic),
  the rest the person's words, whitespace collapsed to one line; Ctrl+S remembers them with busmon as
  the source (`said: <date> by <you> from busmon`). A refusal (a topic that already holds a decision,
  a credential shape, a bad filing) opens the window again with the text kept. `x` on a topic's page
  forgets the selected observation after `y` (any other key keeps it; git history keeps the text
  until `agentbus mem person purge`). `e` hands the terminal to `$VISUAL`, else `$EDITOR`, else `vi`
  on the topic's file; on its return the whole memory is checked (`Store.CommitEdit`): clean, the file
  is committed as `edit <topic> (by hand, from busmon)`; not, nothing is committed, the file stays as
  saved and the bottom line names the first finding. All three are refused in an agent's environment
  (`AGENT_BUS_AGENT` or a registered agent among busmon's ancestors) and on a machine that is not the
  memory's host, and write nothing.
- **busmon's Memory page, F7 (person-memory step 4, part a: reading).** The person's facts kept on this
  host (`personmem`, `${XDG_DATA_HOME}/agentbus/memory/person`), a topic a row with its kind, its count
  and its newest quote; Enter opens a topic (each observation's type, importance, id, quote, the
  question it answers, what it supersedes, who said it). A file that does not parse is listed as such.
  The store is read when the page opens. On a machine that is not the host (`memoryHere`: the host the
  project's services report, else the one holding the project's checkout), the page says where the
  memory lives and reads nothing. Adding (`a`), forgetting (`x`) and editing (`e`) came with part b.
- **A `--needs answer` report is answered by the person's typed directive to its sender** (busmon-needs-answer-popup): a directive the person typed (`human=yes` and `typed=yes`, from the person) to the report's sender, after the report, closes its For you item and the decisions reminder never raises it again, whichever busmon, window or chat sent it. Before, only a send from the report's open page counted, and the reply key closes that page first, so the reminder came back after every snooze. A text agentbus composes in the person's name (`human=yes` alone) or one to another agent answers nothing. **An answer typed in the chat counts too** (chat-answer-closes): the chat sends a typed reply on the agent's newest message, which may be a later report than the question. A reply on a question closes that question; a reply on another message of the agent's closes its newest question the person had not replied past yet, and only that one, so an older question stays listed. An ask's answer closes no report. A report to read no longer takes an open question's place in For you: both are listed. Only a `--needs answer` report is a decision the reminder raises: master's plain report to the person, or a `--needs read` one, stays in For you marked read and never pops (before, it popped as "answer master").
- **busmon shows which project it opened (busmon-project-badge, part 1).** For its first 3 s
  (`projectBadgeFor`, from the first poll) the project's name in the header is a pill in the accent
  colour (reverse video under NO_COLOR, the pill's own fallback). When neither `-p` nor
  `AGENT_BUS_PROJECT` named the project (busmon took the last one opened on this broker), the bottom
  line says `last project opened: <p> (no -p) · M to switch` once. A switch from the Projects page
  re-executes busmon with `--project`, so it gets the badge and no notice. Only main sets
  `shellConfig.badge`: tests and goldens start without it. Part 2 (a per-project accent colour) follows.
- **`q` asks before busmon quits (busmon-quit-confirm).** The confirm dialog, "Quit busmon?" with
  `[ Quit ] [ Stay ]`, Stay focused: Enter stays, Tab then Enter quits, `y` quits; `n` or Esc stay; any
  other key leaves it open; a click on a button activates it, a click outside stays. Ctrl-C still quits
  at once, dialog or not, and so does a typed `/quit` in the palette. The setting `display.confirm_quit`
  (Display group, Shift+C "Ask before q quits", default on) turns it off: `q` then quits at once.
- **busmon's header says when a quota stops the team** (busmon-quota-hold-mark): on the provider's quota,
  `96% back HH:MM` while the dispatcher holds it (`hold:<provider>` in `{p}:quota`, the held window's use;
  ui-state-line), and on the first line `‖ drained by quota <provider> <pct>% · resets HH:MM (no new task)`
  while the run drains for a quota (`{p}:run`, state `draining`, why `quota:<provider>`). The mark is kept
  before the pilot; the held figure is red. A failed read of the run keeps the last known drain.
- **A report names its addressees, and a reply goes to its sender (busmon-reply-target).**
  `agentbus report --to <name>` now records the addressees on the report entry itself (field `to`,
  additive; older reports have none), so busmon's page shows the addressee (the person, or an agent), not "broadcast". In
  busmon, `i` or `r` on a message replies to its sender even when an unsent draft to another agent
  is saved: that draft stays in its own recipient's slot (chat-v3-c1: one draft per recipient)
  and is never in the reply's way (before, the draft opened in the reply's place, its recipient
  shown as if it were the reply's).
- **busmon plays a sound per event (busmon-sounds).** A new decision for you or a pane blocked on
  its client's prompt plays an embedded sound through this machine's player (paplay, pw-play,
  ffplay, mpg123 or mpv; afplay on macOS, PowerShell on Windows), at most one every 3 s. The
  terminal bell plays instead over SSH (`SSH_CONNECTION`), with no player, or with
  `sound.mode = "bell"`.
  - Settings (config.toml or Shift+C, Attention): `sound.mode` (player, bell, off),
    `sound.volume` (0-100, 70), `sound.events`, `sound.quiet` (empty: `notify.quiet`'s) and
    `sound.file.<event>`. Sound volume takes only a whole number from 0 to 100: a digit that would
    leave that range is not typed, and the line beside the field says why (sound-settings-fix).
    Enter on a sound row opens a list of the embedded sounds, none, and a file of your own; each
    sound plays as the cursor reaches it, enter sets it, `p` on the row plays the one set. A
    file of your own is an absolute path to a .wav, .ogg or .mp3 that a player found here reads:
    a regular file, at most 4 MiB, reached through no symbolic link. busmon checks it again
    before each play and plays the event's default when it fails. A relative path (accepted
    before sound-settings-fix, read from config.toml's folder) is now refused: write it whole.
    `AGENT_BUS_SOUND=off` mutes busmon whatever the file says. With `sound.mode` unset, the old
    `waiting.bell = false` still means silent.
  - Ten sounds are embedded, each with its author and licence in `internal/sound/sounds/CREDITS`:
    six from Kenney's Interface Sounds (CC0), and four from the freedesktop sound theme 0.8
    (alert: Damien Sandras, GPLv2+; done: Ivica Bukvic, CC-BY-SA; soft: Lucas McCallister,
    CC-BY-SA; done2: the Pidgin developers, GPLv2). The repository is MIT; those four keep their
    own licence, and their notice ships with them. The defaults are the unnumbered files
    (request, alert, soft, done).
  - Only decision and prompt sound for now, and only they have settings (`sound.events` takes
    those two, `sound.file.decision` and `sound.file.prompt`). blocked, stall, fail, for-you, done
    and merged get theirs when busmon raises them.
- **busmon opened on a project whose services are down offers `S` at once** (busmon-start-services):
  the row under the header says "services down · dispatch <state>", with `S` (start services) and `M`.
  `S` asks, then `y` runs `agentbus --project <p> service start` (dispatch, then missions; the agents
  stay down), one run at a time, refused in an agent's environment. Unlike a project reached by a
  switch, it is not read-only. A dispatch state not read yet offers nothing.
- **busmon's plan reads its review ledger on every tick until it has caught up**, not every fifth
  tick: a fresh busmon used to show every review as `?` under "a read failed: states unknown" for
  about 10 s with 4,553 verdicts (5 s more per 2,000), though no read had failed. While that
  first read is the only cause, the board now says "reading the review ledger: states known in a
  moment"; "a read failed" is kept for a read that did fail.
- **busmon reads `stuck` for an agent whose screen nobody recognises and that has not changed for
  `dispatch.stuck_after`** (2 minutes by default since board item 1, the desktop bell with it; busmon reads the same setting as the
  dispatcher). It is judged from the dispatcher's observation of the agent's current process:
  settled, its client's signature reads neither ready, nor busy, nor a prompt. The state column
  says `stuck`, For you lists it as "stuck: its screen is not recognised and has not changed for
  <d>", and the agent's page heads its live screen with those words, the last 6 lines below. A
  declared blocked or waiting, or an open ask, is not covered (agent-screen-blocked §3, 3b-2).
  busmon reads the setting on its own machine and the dispatcher on its own (its env file): with
  different values there, busmon says stuck at another time than the desktop ring. An agent being
  swapped still reads stuck in busmon, since its screen is what it is; only the ring waits.
- **busmon says a paused or suspended project on every page:** a full-width band under the header
  ("SUSPENDED · /resume brings it back · since …", "PAUSED · /resume ends it now · resumes in …")
  takes the stopped-project banner's row, the Projects page included, and For you's first line is
  "Project suspended · /resume" (paused: "Project paused · /resume"), never counted; Enter on it is
  `/resume`, which now asks as `Z` does ("Resume <project>?", what comes back, the argv). A suspended
  project reached by a switch is still read-only, but `resume` runs there, as `S` does; a merely
  paused one reached stopped names `S` in its band and in For you's line (Enter asks `S`'s question), and
  its resume stays refused.
- **busmon's lower panel is three tabs: 1 Now, 2 Plan, 3 Activity** (busmon-tabs-2a,
  busmon-three-tabs §3, §4). Now is the default: what is open, one row per task, in sections
  (Needs you, Needs attention, In progress, Waiting, Other open; `d` the Done ones), joined from
  the board, tracked requests, the plan, asks, merge items, gates, threads and escalations. `enter`
  opens a row's drawer (its records, its thread, its review count), `v` its full page, `i` the
  drawer's reply box (an ask's free answer, else a message to the row's owner), `!` the row's
  ask, `space` folds a section, `f` filters (`all`, `between`, `done`, `notices`, `@agent`,
  words), `x` closes an untracked thread, `+`/`-` set priority, `y` copies. Plan moved from `4`
  to `2`, Activity from `1` to `3`; the narrow tier's keys are `1-5` (Now, Plan, Activity, For you,
  Agents). `r` and `F2` open Now with the filter `all` instead of the Requests sub-view; the
  Board and Work tabs are gone from the tab bar (their code goes in busmon-tabs-2b).
- **`display.work_layout` is retired with the Work tab** (busmon-tabs-2b, busmon-three-tabs §9).
  The Board, Work and Requests views are gone, their keys and features moved to Now (the
  spec's migration table): the Board's alerts are Now's Needs attention rows and note column,
  `waits:` and `parallel:` its note, the Requests row's `own:` and progress line its drawer, `r`
  and `F2` Now with the filter `all`, `o` (show the folded threads) gone with the view. Nothing
  reads `display.work_layout` any more, and the registry no longer holds it: a `config.toml`
  that still sets it gets the loader's `unknown key` warning (`agentbus config`, busmon's
  settings page), with no other effect; delete the line. The Work tab's marquee (a cut row
  scrolling once) went with it. The tour's Welcome and Useful keys pages changed (tour version
  7): they show once more at the next start.
- **busmon, three fixes for the person** (busmon-three-fixes):
  - `/resume` on a project neither paused nor suspended asks nothing: it says there is nothing to
    resume (no red "Run agentbus … resume --yes? y / n"). An unreadable pause state still asks.
  - `G` (live) on Activity with auto-scroll off says so and names the setting (`display.follow`, `/follow`
    or Shift+C turn it on); it still jumps once to the newest lines.
  - The Requests view (`r`, `/requests`) is titled "Requests", with the tab it came from as the way back
    ("esc back to Work"), instead of the tab bar; in the narrow layout the tab row is not drawn under it,
    and a click where a tab used to be switches nothing.
- **busmon's worktree overlay (`F`) is read-only** (busmon-worktree-overlay, the person's directive
  1796543708190-0; `f` stays the filter): on a Board card, or on a task's, request's or plan task's
  page, it opens a modal like About with the task's worktree. The worktree is the one holding the
  branch the board records, else `.worktrees/<task>`. It shows the path, the branch, ahead and
  behind `origin/<delivery base>`, and the files changed since the fork point, committed or not,
  untracked ones too. Enter shows one file's diff (an untracked file shows none), Esc goes back,
  then closes. Health (F5) gains a `worktrees` line: how many linked worktrees, their disk use, and
  the orphans whose branch no open board entry holds (detached ones included; `.release` never).
  The git reads (`worktree_git.go`, the worktree list included) run with no `GIT_*` variable, no
  prompt, no optional lock and no lazy fetch (`GIT_NO_LAZY_FETCH=1`: a promisor remote would run the
  repository's `core.sshCommand`, security S1), with `core.fsmonitor` off, `core.hooksPath=/dev/null`,
  `protocol.allow=never`, `--no-ext-diff --no-textconv`, submodules ignored, and every filter
  driver the repository's config defines made inert through `GIT_CONFIG_COUNT`. No program the
  repository names ever runs. Paths and diff lines are drawn through `Preview`/`DetailText`. A read
  that fails says why, never "clean".
- **busmon's chat says which of its panes has the keyboard** (`chat-ease`, busmon-chat-ease §2): the messages and
  the input each have a title, on lines that were already drawn. The active one reads `▸ MESSAGES` or `▸ WRITE`, in
  capitals, with a heavy bar `┃` at its left, so it shows without colours too. An unfolded report reads `▸ REPORT`, a
  question `▸ QUESTION`, the agent selector `▸ AGENTS`. The cursor is drawn in the input only while keys go
  there; otherwise the draft is dim. Beside the page, no mark means that the page has the keyboard. No key and no
  click changed.
- **busmon's chat with master: what waits for you is one pending line** (chat-inbox-plain-report,
  chat v2.1 §3): above the question panel or the rule over the input, `◆ 1 pending report · master    Ctrl+R review`, or with several
  `◆ 3 pending · master · report (1/3)` and `Ctrl+T next`; the key named is Ctrl+R, whichever key sends
  (chat-v3-c3). No card in the thread and no "N waiting" band any more:
  a report's message is drawn once, and its cleared line no longer repeats its words. What stays
  pending, what clears it and the keys are unchanged: master's report to you is pending until read, a
  `--needs answer` one until answered; Ctrl+R unfolds a report in the chat, opens another item's page,
  or gives an ask's panel the keyboard (r3-pr8).
- **busmon's chat: three pulsing LEDs while an agent works** (chat-led-spinner-2, chat-pulse-leds): the
  status line under the chat's input marks a working agent with three mint `●` (`● ● ● master · working ·
  12s`), always 5 cells wide. While the agent is pulsing (declared working and its pane seen running a
  turn) a glow runs across them, eight frames of 160 ms; otherwise they stay still at full. The Agents
  page keeps its single LED. `waiting.fade` off keeps them still; 16 colours draw the levels in lime,
  green and gray, `NO_COLOR` as `●` and `◦`. While you type they step once a second, and run at full
  speed again a second after your last key.
- **busmon's chat: a thin accent on the composer** (chat-v21-visuals, chat v2.1 §1): its left accent is a
  thin `│` (U+2502), mint while the text has the focus. The messages' bars are gone (r3-pr8).
- **The chat outlives what it opens, and drafts are kept per recipient (chat-v3-c1).** A card's page,
  the promotion's dialog or the ask's page opened from the chat suspends it; once they are closed the
  same chat comes back (scroll, focused card, draft, cursor). Going elsewhere (a tab, a project switch,
  another window, quit) saves its draft. Each recipient has its own draft with its cursor: `T` opens
  master's thread with master's draft, never another agent's; `I` reopens the window closed last. A
  second draft to one recipient is held and opens once the first is sent. Each agent's thread is kept
  as left while busmon runs (`T` still focuses the oldest card). The wheel over the chat scrolls its
  thread 3 lines; a click on "↓ N new" goes to the newest message.
- **`chat.backgrounds` on: your messages in the chat are on a blue block** (chat v3 step C2; off by default
  since r3-pr8): `#23456B` on dark, where muted and dim text get lighter greys to stay readable, and a
  stronger blue tint on light; 16 colours and no colour draw no shade, the `› ` marks your lines. The time
  is at the right edge (every time in one column) and the `?` mark after it.
- **The chat has states, and a report is read inside it** (chat v3 step C3): a report is a folded
  line in the thread, `▸ REPORT · <headline>  09:26`; its cleared card is a grey word on that head (`resolved 09:27`), no line of its own. **Ctrl+R** reviews the focused pending
  item: a report unfolds in place (Review: its text, its actions, `▸ N sources` with `s`, `▸ Technical
  details` with `t`; `R` reply into an empty composer, `V` its full page, `m` mark read, `↑↓` and PgUp/PgDn
  scroll), a question's panel takes the keyboard (r3-pr8), any other card opens its page and the chat comes back after.
  **Enter (or Ctrl+S) on an empty input now does nothing** but say Ctrl+R; the pending line names
  Ctrl+R whichever key sends. A click on a message selects it (History: `↑↓` move, Enter unfolds a
  report or a long message); a click anywhere on a report reviews it or folds it back. Esc closes one
  level at a time: the details, the report, History, then the chat, the draft kept. A letter typed in
  History or Review goes back to the composer and is typed there. Unfolding a report marks it read
  (dev-review §C, the person's answer of 2026-12-22), as `V` and `m` do; folded on screen it stays unread.
- **A question is answered in its panel in the chat, never with the composer's text** (chat v3 step
  C4; the panel, r3-pr8): the focused question is in a panel above the input: `◆ DECISION · <agent>  k/n` in amber when it has options, `? QUESTION` in violet
  when it has none, one numbered row per option, `›` on the selected one, and `Recommended`. **Ctrl+R** on it, or Enter on it
  in History, gives it the keyboard (Decision): `↑↓` or a digit select (a digit never sends), **Enter
  answers with the selected option**, `o` opens the free answer window (its draft kept per question;
  the chat comes back after), Esc puts it off with nothing sent. The recommended option is selected
  first, never sent. A drain, install, retro or promotion question shows its panel with one action,
  Enter opens its ask page or the promotion's dialog. **A digit or a text typed in the composer is
  now always a message**, even with a question waiting: the old "options shown, then 2 and send"
  path is gone.
- **The chat picks its agent with Ctrl+A; Tab moves the focus (chat-v3-c5).** `Ctrl+A`, a click on
  the header's agent name (for a multiplexer that swallows `Ctrl+A`, GNU screen), or a window opened
  with no recipient opens the agent selector over the thread: the team in its order (master, then
  `roles.toml`'s roles, then the panel's other agents), each with its state and unread count, then
  `@all`. Typing filters (`@` optional), the arrows select, the wheel scrolls the list, `Enter`
  switches to that agent on its own draft (a name no row matches is taken as typed), and `Esc`
  keeps the conversation and its draft (a window opened with no agent stays open as a broadcast:
  a second `Esc` closes it). A text that is only `@prefix` becomes the filter. The `to:` field no
  longer takes the keyboard. `Tab` / `Shift+Tab` now cycle the chat's states, Compose → History
  (the newest message) → the focused pending card (a report unfolds, a question's panel takes the
  keyboard) → Compose, and never switch agent; a `Tab` inside a paste is still text, and `Tab`
  outside the chat is unchanged.
- **A failed CI check goes back to its author, at most `ci.max_handoffs` times, then to the person (ci-loop,
  spec `2026-11-19-ci-loop-design.md`).** GitHub with `gh` only: the merge-queue pass's one `gh pr list` also
  reads `statusCheckRollup`; GitLab, Bitbucket and the local forge get no loop until they have a PR reader.
  `ci.loop` (default on, `AGENT_BUS_CI_LOOP=off`) and `ci.max_handoffs` (default 3; 0 sends every red PR
  straight to the stop). A PR is red when an entry failed (`FAILURE`, `TIMED_OUT`, `STARTUP_FAILURE`; a status
  `FAILURE` or `ERROR`) and nothing still runs; `CANCELLED` and `ACTION_REQUIRED` are not failures, the
  latest of two same-named entries wins, a draft is skipped. The owner is the one distinct `author` of the
  verdict ledger's entries on the head (self-addressed verdicts ignored), else master; the owner's directive
  wakes it, master gets a copy with `wake=no`. One episode (PR, head, sorted failing names; its sha1 digest in
  `{p}:ci`, a runtime hash, `pr:<n>` = `digest|count|stopped|done`) is handed off once; a new head counts
  toward the same cap, green does not reset it. At the cap the loop stops: master's directive (`wake=no`) and
  the person's notice (For you) naming `agentbus ci reset <pr>` (the person's only, refused in an agent's
  environment; also busmon's `/ci reset <pr>`). An owner that declared `blocked` or `waiting` holds a
  hand-off, never the stop. Every write is `bus.FencedCIStep` (one fenced change: every part of the
  step and the count, or nothing; the parts an earlier release left missing are sent); a closed PR's field
  is deleted (`bus.FencedCIForget`). The loop's failures are the merge-queue record's `ci` field, named by
  its health check beside the queue's outcome.
  - **The base is checked before a hand-off.** For the bases of the red PRs that reach a new decision, one
    `gh api graphql` call per base reads its latest commit's rollup. A PR with a failing check that also
    fails on a red base is held (neither handed off nor stopped, nothing counted), and master is woken once
    per base episode (`FencedCmdOnce`, mark `ci:base:<branch>` in `{p}:quota`); a check that still runs on
    the base makes the PR wait; a base that cannot be read sends nothing for its PRs (named in `ci`). A base
    with no CI on push has an empty rollup: it is not red, and the loop runs as written. The base is matched
    **by check name**: a CI that posts a different context for a PR than for a push (Jenkins
    `…/pr-merge` against `…/branch`) never holds a PR, which then goes back to its author as before.
  - **Silence is never "all green".** A check that never finishes (`EXPECTED` or `PENDING` forever, a
    required check never posted because the CI server is down), a base that stays running, or a base read
    that keeps failing keeps the PR silent, its stop included.
  - **The hand-off gives a link, not the log.** It names `gh run view --log-failed` only for a GitHub
    Actions check run (a `CheckRun` with a workflow); a commit status or another app's check run gives its
    URL alone. The agent must be able to reach that URL (an internal Jenkins, for example).
- **`agentbus merge-queue` marks an approved PR whose head's checks are red (ci-red-mark, ci-loop spec §8 Q8).**
  - **The data.** It comes from the rollup the pass's `gh pr list` already reads, so there is no new `gh` call.
  - **The rule.** A failed entry, taking each name's latest, under the loop's §2 rule. A PR is marked even while another check still runs.
  - **The display.** The row gets `CI red: <checks>`, naming at most 10 then "and N more". With `--json`, the item gets `ci_red`, the sorted names.
  - **No mark is not "green".** There is no mark when `ci.loop` is off (the rollup is not read), when the rollup is cut (100 checks or more), or under the git fallback (GitLab, Bitbucket, local).
  - **The base is not consulted.** A red base shows as red on its PRs too.
  - **busmon** does not show the mark yet.
- **Claude Code draws its input box's rules with REP (`CSI n b`) since at least 2.1.352, when the
  terminal says it repeats characters.** `x/vt` repeated the wrong one for `─` (runs of `ggg` on the
  box), so an idle agent read `unknown`: busmon showed it stuck and the dispatcher did not see it
  ready. `screen/repfilter.go` expands REP before `x/vt`. The holder runs the emulator: a fix there
  reaches an agent only once its holder runs the new build. The folder trust dialog's words changed
  in 2.1.353 ("Trust this folder?"); `agentstate/clients/claude.toml` reads both.
- **`options.autocompact`: Claude Code's auto-compact window, per profile** (claude-autocompact). Claude
  Code v2.1.334 compacts a 1M model near 400K tokens by default. A `claude-code` profile's `autocompact`
  (`"auto"`, or 100000 tokens and more as digits, `k` or `m`) becomes `CLAUDE_CODE_AUTO_COMPACT_WINDOW`
  in tokens, set by the launcher after `env_refs` and the shell (`rolecfg/autocompact.go`), so the profile
  outranks the person's settings and a saved `/autocompact`; `"auto"` deletes an inherited one; absent,
  nothing is touched. Env, not `--autocompact`: no flag joins the launch's required `--help` flags, and
  an older claude ignores the variable. Refused with `env_refs` for the same variable, and by every other
  client's option check. **Don't put it in the repository's `roles.toml` in the release that adds it**:
  the previous release's update fails on an unknown Claude option. **Open:** whether the statusLine's
  `context_window.used_percentage` counts against the model's context or the window; against the
  context, a 400K window compacts near 37 % and `dispatch.context_alert`/`context_urgent`/`auto_compact`
  never fire.
- **The check gate (claude-bp item 1).** A role with `check_gate` (default: `coder`, `coder2`) runs
  `agentbus roles turn stop` as its Claude Code Stop hook: the base's `scripts/check.sh`, at the
  base tip the dispatcher recorded (never the worktree's `origin/<base>`), runs on the worktree
  under `check.timeout` (8m); a failure keeps the agent going (exit 2), at most `check.max_tries`
  (3) times an episode, then the stop goes through and master gets one report. With no recorded or
  fetchable tip nothing runs (`unverified`, never a pass). `request done` and `report --done` from a
  gated role need `--commit <sha>` where the last `agentbus check` passed on a clean tree, or
  `--no-code "<why>"`. Every record is the agent's own (`{p}:checks`): a guard against mistakes, not a
  barrier; the proof is the base's check.sh run again at the merge (CI). `agentbus doctor hooks`
  lists what is missing; `agentbus doctor setup --write` renders `scripts/check.sh` from BUILD.md's
  How to verify block and proposes the CI job, on `setup/guardrails`, never overwriting, never
  pushing.
- **Guardrail paths (claude-bp item 2).** `.agentbus/guardrails`, read from the base only, lists the
  paths whose change can weaken the project's own checks; `.agentbus/**`, `.claude/**`,
  `scripts/check.sh` and `REVIEW.md` are always on it (a floor the file cannot remove), and
  `agentbus doctor setup` proposes the file with the defaults and the Verify block's manifests. The
  dispatcher's merge-queue pass classifies each approved head's changed paths (`git diff-tree
  --no-renames`, in its isolated repository) against it: a row that changes one reads `guardrail
  change`, and a row it could not classify (a read failed, or a dispatcher older than this change:
  restart the services after the update) reads `paths not classified: treated as guardrail`. On such
  a row busmon's merge dialog lists the paths and takes the word `guardrail`, not `yes`, and writes
  the person's `{p}:guardyes:*` proof beside the merge yes; `agentbus merge approved` refuses the
  row without it, and `deliver` never calls a guardrail change small. The merge row also reads
  amber `check.sh never ran on this head` when `scripts/check.sh` is on the base and the forge lists
  no check (still mergeable). A gated Claude Code role (`check_gate`) launches with Edit denies on
  the guardrail paths (its folder and `.worktrees/*`), Read denies on ignored secret files and an
  Edit deny on the role manifest, built at launch and never committed; a shell still writes them:
  the barrier is the merge, and against a direct push the forge protection `doctor setup` prints.
- **Acceptance tests before code** (claude-bp item 3): a spec with new behaviour carries an `## Acceptance
  tests` section, and the architect writes them first under `tests/acceptance/` on the spec's branch,
  reviewed by one reviewer with the spec; master sends the coder's request only once they are on the base,
  the plan task's `check` naming them. A coder's PR touching `tests/acceptance/` is a guardrail change
  (the line is in doctor setup's `.agentbus/guardrails`, not in the floor). An onboarded project's "How to
  verify" block names the acceptance runner, so `scripts/check.sh` runs them. A small task needs none.
- **How many must approve depends on what a change touches** (claude-bp-4, `review.depth`, default
  `paths`): a risky change (a path on `.agentbus/guardrails`, a protocol, setup, settings, skills or
  delivery file, or one whose paths could not be read) needs two approvals, one of them foureyes; a
  docs-only or a normal change needs one, and is refused while another reviewer's latest verdict is a reject.
  `agentbus deliver` and the merge queue apply the same rule;
  `agentbus review class` prints a branch's class and whom to challenge. `review.depth = off` keeps two
  everywhere, and under `paths` `delivery.single_approval = small` is ignored (`agentbus doctor` says so).
  `agentbus doctor setup` now also proposes `REVIEW.md`, which reviewers read at the base.
- **Declared paths and the coder cap (claude-bp §5).** `request send --paths <glob,...>` records the
  files a request touches; a first `request accept` is refused while another accepted request's paths
  may overlap (literal prefixes, `**/*.md` overlaps all), naming it. `board.coder_cap` (the person's,
  3) refuses a check-gated role's first accept at that many accepted by those roles project-wide; the
  person's high priority passes the cap, never an overlap. A board entry either check cannot decode
  refuses, naming it. An unreadable roles.toml counts coder and coder2, said on stderr.
  `agentbus doctor hooks` lists accepted requests of gated roles with no paths.
- **Periodic PR mining (claude-bp §6): every `mining.every_days` (14) or `mining.every_prs` (50)
  merged PRs, whichever first, the dispatcher sends sentinel one fixed directive: `Mine the last <n>
  merged PRs: run agentbus --project <p> mine --since <n>`.** The health loop checks once an hour:
  `{p}:mining` (runtime) holds the window's start (Redis ms); the first check only starts it. The merge
  count is the forge's (`gh pr list --state merged` since the start, GitHub with `gh` only); any other
  forge, or a failed read, is an unknown count, which never fires on PRs (the days trigger still does). One
  fenced script compares the start it was given, so one window sends once; with no sentinel registered
  nothing is sent and the window is kept. 0 turns a trigger off, both 0 no mining; both apply live;
  `mining.every_prs` takes 0 to 500, `mine --since`'s bound.
  **`{p}:cihist`** (a record, dispatcher-only): the CI loop's pass writes one entry per head whose
  checks finished, `{pr, author, result red|green, failing, at, n}` (the author is `CIOwner`'s,
  master when unknown); a head keeps its first result, so a re-run that turns green keeps the red;
  capped at 2000, the oldest tenth swept past it. Drafts and cut rollups are not recorded, and nothing
  is recorded while `ci.loop` is off. A failed write is named in the merge-queue record's CI reason.
  **`agentbus mine [--since <n>]`** (1 to 500, default `mining.every_prs`) prints, over the n newest
  merged PRs (gh asked for 2n, kept by merge time; unreadable: the last `mining.every_days` days by
  time, said in its first line), the reject verdicts' finding kinds repeated per path glob (the
  directories of the files a reject's text names) and the failing checks repeated across PRs, each
  with its verdict and PR ids. It prints no verdict text; a check name (forge text) is quoted, a kind
  outside the ledger's fixed set is `(unknown kind)`. **After the upgrade the person runs
  `agentbus acl sync --all`:** until then the dispatcher's user may not write the two new keys
  (NOPERM, named in the merge-queue record and the dispatcher's log).
- **`agentbus doctor permissions` and Claude's `sandbox` option** (claude-bp-7). The verb lists each worktree's `.claude/settings.local.json` allows and each role's launch allows, and flags one that covers a dangerous command (`rolecfg.DangerousCommands`, the table `codex-allows` now judges by too, which adds `gh pr merge` and `rm -rf` to Codex's list), or is not provably narrow (fail closed: a wildcard in the program position, an interpreter with an option or a wildcard, a wrapper such as `env`, `sudo`, `xargs` or `find`, shell syntax it does not parse), or writes a path some guardrail glob also matches (an exact intersection: a path that may be a directory reaches a guarded name under it, so `Edit(src/**)` names `REVIEW.md`), plus a gated Claude role launched without auto mode. A role with `delivers = true` (master, docs: decision 2026-11-02) is not flagged for its own launch allow of `agentbus deliver`; the same rule in a `settings.local.json` is; it reads only those files, changes nothing, and `--prune` prints the `jq` line for the person. A `claude-code` profile's `options.sandbox = true` turns Claude Code's Bash sandbox on with no way out (`failIfUnavailable`, no unsandboxed commands); the verb proposes it, never sets it.
- **Health lists lost agents (cleaning-up-agents step 1c).** A new check, `agents-lost` (the dispatcher, every minute,
  a warn in hand), names every agent without a terminal that owes something or is required, with its reason:
  `2 lost: coder2 (required: self-repair relaunches it); docs (owns skill (accepted))`. It counts those lost
  without a holder event too (a client crash, a pane closed by hand). Stopped and parked agents are never listed;
  with no holder answering nothing is judged. Without a merge-queue finding under 15 minutes old (step 2,
  `{p}:losable`), an agent without a terminal that owes nothing else reads `unknown: losable work`, so it is listed.
- **Losable work is read by the merge-queue pass (cleaning-up-agents step 2, spec §3.1 item 5).** After the queue, each
  pass (every 5 minutes, the dispatcher) judges every agent of `{p}:agents` and every role holding a branch on the
  board: a branch it holds open (a claim's branch, a request's `request.branch`) whose local tip is neither origin's
  tip of that branch, nor in it, nor in the base, is `unpushed <branch>`; a stash whose message names the role as a
  token of its own (`On coder/x: wip` names coder; `coder2/x`, `coder.v2/x` and `feat/coder` do not) is `stash`. Both make an agent without a terminal `lost`.
  The finding is written fenced, replaced whole, to `{p}:losable` (role → branches, stashes, at in Redis TIME;
  runtime, expires 1 h after the last write); readers take an entry under 15 minutes old, else the item reads
  `unknown: losable work`. A failed git or broker read writes nothing, so the last finding ages out. In local mode
  (no origin, or a local-path origin) nothing is pushed, so no branch is unpushed; stashes still count. `git stash
  list` runs with the merge queue's environment and `log.showSignature` off. A stash made by hand in the services'
  repository on a role's branch counts for that role until it is dropped.
- **The dispatcher stops a parking agent** (cleaning-up-agents §4.3, step 5b): while an agent's park
  intent stands (`{p}:park`, written by `ParkIntent`), the dispatcher types no wake line to it and
  escalates nothing; once it is idle, with no turn running and no wake being typed, it re-checks
  (`FencedParkStop`: no request targeted at it accepted, nothing actionable waiting), closes its
  terminal, waits for the process and marks it `parked`; registration and consumer group are kept.
  Something that came in drops the intent and tells the agent once ("park dropped: …"); a failed
  close tells master once and is retried at the next pass. Readers show `parked` only for a stopping
  or parked record; an unreadable record makes that agent alone lost ("unknown: park record"). The
  command that writes the intent, `agentbus park`, follows in its own step.
- **An agent parks itself with `agentbus park <self> --report <id>` (cleaning-up-agents §4.2).**
  Refused, nothing written, while a request of its own is accepted, an actionable entry waits, it
  has uncommitted changes (its directory or a worktree of a branch it holds on the board), a held
  branch not on its remote or a stash naming it (read in its own directory with the merge queue's
  git; outside a repository (git's own answer; a check that fails refuses), the dispatcher's `{p}:losable` record when under 15 minutes old), the
  report is not its own or its session cannot be resumed; never master. It then declares
  `idle "parked"`, and the dispatcher's stop closes its terminal (cleaning-5b).
- **A parked agent comes back by itself when work waits for it (cleaning-up-agents step 6, §5).** The
  dispatcher relaunches it on its saved session, on the profile its resume record names and the
  manifest allows, in a new terminal, then types the wake line there. A parked pop too: auto-pop leaves
  it to this rule, so `dispatch.auto_pop_live_max` does not count it. Nothing starts while the project
  is paused or suspended, its provider or login is held, a terminal of the role runs or a holder gives
  no answer: the work waits, and the dispatcher's log says why (`park-wake-wait`). The proof is a new
  process on the parked session within 60 reads; the park record is then dropped (`park-woken`). With no
  proof the agent stays parked, master is told once per park (mark `park-wake:<role>`) with the `pop
  <role> --resume <session>` line (no session when the park and resume records disagree), and the failure counts in self-repair's budget
  (`dispatch.self_repair_every`, `self_repair_per_day`; `agentbus self-repair reset <role>` clears it); a
  wake that works counts nothing. Master is also told, once per park, when nothing can start for another
  reason than a hold: at once for a budget or a crash loop from before the park, at the second try (a
  minute) for a holder that gives no answer or a manifest that cannot be read. A process that registered without the proof is never typed to, and
  keeps the park: close it with `agentbus retire <role>`, then `pop --resume`; if it names the parked
  session later, the next try takes it as proved. It works with `dispatch.self_repair` off. A parked agent brought back
  by hand loses its record at the next pass (`park-ended`). Self-repair no longer relaunches a parked boot
  role (since step 5 it did, once the grace was over), and a parked required role no longer keeps a
  reboot's record.
- **A holder build that no longer answers (cleaning-up-agents step 3, spec §6.1).** `health holder` now names the
  agents of a build no holder answers whose process is gone and not done: `holder build <K> gone: 2 agent(s): docs
  lost, architect stopped`, each with the presence `agents-lost` judges. It warns when one is lost (or its presence
  could not be judged), and is ok with the line when all stopped; a parked or running agent is not counted. It is
  read only while a holder answers: with none, the fail says so. Who is told (§6.2) comes with step 4.
- **Requests remember who accepted them and what was delivered (cleaning-up-agents step 4a).** `request accept`
  records `accepted_by` (pid, pid start as a string of digits, proved session) from a verified snapshot,
  again on a resume; an unverified one records none, and clears the one a resume finds. `agentbus deliver` records `delivered` (PR, head, branch, base) on the board
  request whose task is exactly the subject (or `<task>` for `pr-<task>`), whose target authored the approve, in
  `accepted` or `review`; nothing else is touched or refused. Onto an `accepted` request it prints "recorded on
  request <task>: its merge closes it once its owner is gone; if more steps follow, run agentbus request review
  <task> --more". Nothing closes on these yet: the merge queue's pass is step 4b. A failed read of the holder's
  terminals now leaves a gone build's agents "presence unknown" (a warn), never running.
- **A gone owner's request is closed or blocked (cleaning-up-agents step 4b).** After close on merge, the merge
  queue's pass looks at each accepted or review request whose owner no longer holds it: lost, stopped, never
  registered, or another process on another session than the one that accepted it (a resume of that session
  is the same owner, and a parked owner never goes). Its request is closed when the link `agentbus deliver`
  recorded merged, judged by its pull request with `gh pr view` (a squash merge counts), or by its head in
  local mode: `closed_on_merge` then says `via: delivery`, its PR and `owner_gone` (a branch close says
  `via: branch`). A lost owner's request that no link closes is blocked, "owner lost: <reason>", with no cmd
  entry and one `request-orphaned` event; the owner's `request accept` resumes it. A required role
  self-repair is relaunching, an unread presence, a PR not read and a `review --more` step close nothing.
  Every write re-checks the state, the owner's registration and the link. The merged-open flag, `request
  reopen` and the notices come in step 4c.
- **Merged but open: master is told; a close on merge can be undone (cleaning-up-agents step 4c, §8.4,
  §8.5).** The merge queue's pass now flags to master, once per request and head (mark
  `merged-open:<task>` in `{p}:quota`, dropped once the request closes), an accepted or review request
  whose owner still holds it (parked, or on the accepting session) and whose delivery link merged, and
  one with only a name match: no link from `agentbus deliver`, an approve under the task's own subject
  (or `pr-<task>`) since the request was sent, its head in the base. It is never closed, and a lost
  owner's request is blocked instead. `agentbus request reopen <task> --reason <text>`, by master (proved
  by its own process: its verified pid, start and this host's boot id among the caller's ancestors, never
  by `AGENT_BUS_AGENT`) or the person with `--as <person>`, puts a request done with `closed_on_merge` back in
  the state it was closed from (`closed_on_merge.from`, new; an older branch close counts as review),
  moves the close into `request.reopened` and clears the link that closed it (`delivered`, and
  `review_base` for a review: its next review records a new one); any other done request is refused,
  and so is one whose body the cmd stream no longer holds; the WIP limit does not apply; an audit line
  `reopen` records it. The §6.2 notices come in step 4c-2.
- **A holder build lost tells master once, after the orphan pass (cleaning-up-agents step 4c-2, §6.2).**
  The merge queue's pass, after closing and blocking orphan requests, reads the holder's evidence: a build
  no holder answers (episode `<K>@gone:<its agents' newest proof>`, so a loss after the build came back
  is told again), or one whose holder restarted after an agent's last proof (`<K>@<socket start, Unix s>`). When it leaves an agent lost, or concerns a request (one still open, one
  §8 blocked, one §8 closed since the agent's last proof), master gets one waking directive per episode
  (mark `holderlost:<K>`, and per agent named `holderlost:<K>:<agent>:<ident_ts>`, set in the same script): each agent with its presence, its requests and what §8 did, and the line that
  brings it back (`pop <a> --resume <session>`, or the required role's own way back). A loss whose agents
  all stopped owing nothing tells nobody. With master lost too, the person is told once
  (`holderlost-person:<K>`). `popStranded` skips only an agent named, as it is now, in a told loss (its own mark); stale marks are
  dropped (an agent's once it is another incarnation or gone, a build's once nothing carries its key). It now
  judges any tier but a required one (the roles manifest read at each pass; unread, only pops), never
  master, never a snapshot without a tier; a boot role is never ended there. The holder evidence now
  carries each answering build's socket start (`HolderBuild.Started`). A planned switch's quiet notice
  comes with step 7.
- **`agentbus --url` (`-u`) names one call's broker** (project-admin design §7.1), over `REDIS_URL`. It is
  passed to `bus.Connect` as its host and never put in the environment, which `up`, `start` and `resume`
  copy into the services' files (`service.CollectEnv`); `up` and `start` refuse it, an `up` relayed to a dispatcher started with `--url` included. The check of who calls
  (`agentcaller.Ancestor`) keeps reading the environment's broker, where the caller is registered. The guards
  that hold for `--host` hold for it: the Codex rules audit, the deliver denies, the notifications commands.
  Refused before any connection, exit 2: `--host` with `--url` or with `REDIS_URL` set, an empty `--project`,
  `--host` or `--url`, two different ones, an unknown option before the command, an unknown command.
  So is `--url` for a command that reads the environment's broker or none: `acl`, `check holder-restart`,
  `roles` (`doctor` and `adopt` take it) and the internal commands. `resume` of a
  suspended project and `resume --all` refuse it too, exit 2, and change nothing: the services and agents they
  start use the environment's broker. A resume that lifts a plain pause takes it.
  **busmon follows the same rule** (`cli.SetGlobal`, `cli.CheckBroker`): no value, or two different ones, for
  `--project`, `--host` or `--url` is refused, exit 2, and no refusal prints a URL. It still sets `REDIS_URL`
  from `--url`, for the busmon that a project switch starts.
  A `--url` must hold `://`: `unix:/path`, which `REDIS_URL` takes, is refused, since it would be read as a host
  name. An unknown word is shown only up to its first `:`, `=` or `@`. With `broker.acl` on, the broker of
  `--url` is sent the ACL user's password, as any broker the command reaches is: name only one you trust.
- **The project commands name their project on the command line** (project-admin design §7.2, §7.3): `create`,
  `up`, `down`, `restart` and `suspend` never take `AGENT_BUS_PROJECT`; `info` does. `namedForUp` and
  `namedForDown` (`namedproject.go`) put `-p` where the command reads its word: after `-p x up` the next word is a
  folder, never another project; every word is checked, wherever the options stand (an option of `up` that takes a
  value is known by its `Arg` in the help table). `up` gives bootstrap the project under `--project`, and a folder as a path: `new`,
  `recall` and `broker` are bootstrap's verbs. `create` (`createcmd.go`) is `start --save` without the `[start]` answer, plus the
  claim of the id: it starts nothing, the broker included, and never writes over a template, one that cannot be read
  included: `rolecfg.CreateTemplate` publishes it by a hard link, so an editor's late save is kept. It refuses `--url` and `--host`: `up` uses the environment's broker. Its claim comes before its template, so a run that stops is finished by the next one. `--dry-run` asks
  `life.Seen.Would`, whose refusals must stay `Go`'s (`TestWouldIsGoThatWritesNothing`). A project made by an older
  build, keys and no id, gets its id from its dispatcher, as with `up`.
  **Its deny rule is added at launch** (`rolecfg.CreateDenies`), to each role that holds the deny of `past`, not
  written in `roles.toml`: the shared list there is at `maxRules` (64), and an older agentbus that reads the file
  refuses a longer one whole. Raise the limit one release before a rule needs it.
  **A bare `suspend` still means every project**, with one line on stderr (`suspendBare`); step C5 refuses it.
  In `projects --json` and `info --json`, `project_id` is `""` for a project with no id and `null` when it could not
  be read; `info` says the same of its hosts, keys and past lives with `hosts_known`, `broker_keys` and `past_known`.
- **No more writes from `anonymous` (cmd-identity-anonymous, 2026-11-16).** From a shell, `agentbus` writes as
  `AGENT_BUS_AGENT`, else as the person: `AGENT_BUS_HUMAN`, else the name `agentbus identity set` recorded in
  config.toml. With neither, a command that writes is refused with that fix; before, it was sent `from anonymous`,
  and master's answer went to nobody (an `anonymous: no snapshot` escalation followed). `report --to`, `reply` and
  `cmd` refuse `anonymous` as an addressee. Inside an agent's terminal with `AGENT_BUS_AGENT` unset, a write is still
  refused, an inherited `AGENT_BUS_HUMAN` included. A CLI entry sent as the person is not marked `human`: busmon alone
  writes those. `AGENT_BUS_AGENT=anonymous` is the same nobody as unset. The cron `daily-review-trigger.sh` no longer
  exports it: it sends as the recorded name, or is refused (cron mails the refusal) on a machine with none.
- **A request's work branch, one owner per branch (code-intel step 1b).** `agentbus request accept <task> --branch <b>`
  declares the branch you work on; `agentbus request branch <task> <b>` declares it later, by the target, while
  accepted. It lands in `request.work_branch`, apart from review's `branch`. A branch another agent's open request
  (accepted, review or blocked) declares, as its work branch or its review branch, refuses the accept or the
  declaration with `branch <b> belongs to <agent>'s request <task>`, and nothing is written; the board is read in the
  same script, so two agents never both own one branch. The code-intel relay's rename (a later step) reads it.
- **The code-intel relay, without backends yet (code-intel step 1d).** `agentbus code-intel mcp --project <p> --agent <a>
  --role <r>` is the MCP server (stdio, JSON-RPC 2.0, one message per line) the launcher will declare. Its role and agent
  come from that argv alone, never from `AGENT_BUS_AGENT`. At start it checks them: its parent process must be the
  agent's verified client (the same pid and start time as `{p}:agents` holds), and the role must be the agent's own name
  and a role of `roles.toml`. Otherwise it offers no tool, says `code-intel: launch identity not verified: <why>` on
  stderr, and refuses every call. It lists `symbols`, `definition`, `references`, `callers`, `implementations` and, for a
  role outside `foureyes,reviewer-codex`, `rename`. A call's `path` must be absolute and lie in one of the project's
  worktrees (the deepest, read from its template's `working_dir` by `git worktree list`), else `not a worktree of <p>`.
  Until the backend step, a call that passes answers `no code-intel backend for this worktree yet: use grep and the
  files` with the revision it read (`worktree`, `branch`, `head`, `dirty`).
- **The code-intel relay's rename rule and its record (code-intel step 1e).** `rename` applies only in the agent's own
  task worktree: the worktree's branch, read at the call, must be the work branch of a request the agent holds
  (accepted or in review: `agentbus request accept <task> --branch <b>` or `agentbus request branch <task> <b>`), and no
  other agent's open request may name it. Otherwise the call answers `rename refused: <worktree> is not one of your task
  worktrees`, and a board that cannot be read refuses too. The relay records its state in `{p}:helpers`, field
  `<agent>`: `on` at start, `refused` with the reason when the launch is not verified, `off` when its client ends, each
  with Redis's time. A failed write is said on its stderr and never stops the relay. Agent users may write the key.
- **The code-intel relay's backends (code-intel step 1f).** The relay can run one backend per worktree, each a child
  under `agentbus code-intel watch` with `GOTOOLCHAIN=local`, in the worktree, spoken to over MCP. It forwards a relay
  tool only to the backend tool its server entry maps; any other tool is refused and never sent, and only the answer's
  text is passed on, followed by the revision it read, as text too: the reply has no `structuredContent`, which Claude
  Code would show the agent in place of the answer. A backend stops when the client ends (stdin closed), when its worktree
  leaves `git worktree list` (checked at each call and every 30 s), after 15 minutes unused, and when a third would start
  (the least recently used first); one that ends, hangs past 2 minutes or fails its handshake in 30 s is stopped and
  started again at the next call. Since step 1h `agentbus code-intel mcp` starts them.
- **The code-intel relay's memory guard (code-intel step 1g, spec §6).** Each backend has a budget (2G by default),
  reserved before it starts: a backend starts only when the agent's use (its client's process tree), each running
  backend's unused budget and the new budget fit under the agent's cap (cap B, else 30 % of RAM). Otherwise the call
  answers `memory cap reached (<used> + <budget> > <cap>): code-intel unavailable, use grep` and nothing starts. With a
  delegated cgroup root that has `cgroup.kill` or `cgroup.freeze`, each backend runs in its own `ci-<n>` under it
  (`memory.max` = budget, `memory.high` = 90 %, no swap), removed when the backend ends. Anywhere else (macOS, no
  delegated memory, no whole-cgroup kill) the mode is soft: no backend starts unless `code_intel.soft_memory_ok` is
  set; then `GOMEMLIMIT` and `NODE_OPTIONS=--max-old-space-size` carry the budget and a backend above it is killed at
  the next 2 s watch, later calls to its worktree saying so. A backend that outgrows its budget within those 2 s, the
  agent near its cap, can still push the agent over. Since step 1h `agentbus code-intel mcp` starts them.
- **The code-intel relay starts gopls (code-intel step 1h, spec §3 r12).** `agentbus code-intel mcp` now runs a backend
  for a worktree with `go.mod` at its root: `gopls mcp`, found on the relay's `PATH`, under `agentbus code-intel watch`
  and §6's memory guard. In soft mode it still starts nothing, because `code_intel.soft_memory_ok` comes with the
  launcher step. Its tool mapping is compiled per backend kind, never read from a setting. On Go, `symbols` needs a
  `query` (gopls's `go_search`). `references` takes a `symbol` (`Foo`, `T.M`, `lib.Bar`; gopls's
  `go_symbol_references`), not a position. `definition` and `references` take a position or a symbol, one of the
  two. `definition`, `callers` and `implementations` answer that gopls has none, with a hint, and start nothing.
  `rename` is listed for no role until the relay applies a rename itself (spec Q8). A coder's `rename` call answers
  `the gopls backend has no rename: use your editor's tools and git diff`.
- **The code-intel relay speaks LSP itself (code-intel step 1i, spec §3.1, the person's Q8 A).** It replaces step 1h's
  `gopls mcp` mapping: a Go worktree's backend is plain `gopls` on its stdio (Content-Length JSON-RPC), and the relay
  sends only the LSP methods compiled into it. All six tools work by position (`line` and `column` from 1, the column
  in Unicode characters); `definition` and `references` also take a `symbol`, resolved through `workspace/symbol`, and
  several matches are refused with each listed. Each call first reports what git status says changed on disk since the
  last one; files git ignores are not reported, which the first answer says. `rename` is listed again for every role
  outside `code_intel.read_only_roles`: the relay applies the server's edit itself, only in the caller's own task
  worktree, and refuses the whole edit, writing nothing, for any file outside that worktree (symlinks resolved, a
  nested worktree counting as outside), a file of git's own (`.git`), a create, rename or delete, a non-`file://` URI, a version that does not fit,
  a file git ignores, overlapping edits or a range outside the file. A file changed during the write puts back the
  files already written. `git diff` is the preview. The server's own `workspace/applyEdit` is always answered
  `applied: false`.
- **Code intelligence in the launcher, and its settings (code-intel step 2, spec §8, §9).** With `code_intel.enabled`
  set (config.toml, `[code_intel]` or `[project.<p>.code_intel]`, off by default) and the role in `code_intel.roles`
  (coder, coder2, foureyes, reviewer-codex by default), a Claude Code launch adds `--mcp-config` declaring
  `code-intel` (`agentbus code-intel mcp --project <p> --agent <role> --role <role>`, agentbus by its full path, the
  person's own MCP servers kept) and allows `mcp__code-intel`; a Codex launch adds `-c mcp_servers.code-intel.command`
  and `.args`. Claude's preflight then needs `--mcp-config` in `claude --help`. With no absolute agentbus path the
  launch says `code-intel: not declared` and the agent starts with grep. Other clients are unchanged. The relay reads
  `code_intel.read_only_roles` (no rename; foureyes, reviewer-codex) at its start, and `idle_stop` (15m),
  `max_backends` (2), `backend_memory` (2G) and `soft_memory_ok` (off) at each backend start and sweep. All seven are
  the person's alone (no env variable, `agentbus config set` refuses them); a value its rule refuses is the default.
  Codex's profile counts the relay as a helper, not background work, only when the holder proves it: its whole argv is
  exactly the relay's and its executable (`/proc/<pid>/exe`) is an agentbus, by the main package Go built into it.
  Any copy will do, the installed one, a checkout's (AGENTBUS_BIN) or one replaced by an update since it started; any
  other `agentbus` command still counts as work. Until code-intel-bg-skip the path had to be the holder's own, which
  runs from its own versioned directory: no relay matched, and an idle Codex agent read `process 'agentbus'`. Now it
  reads `cannot inspect: its client reports none`, as any Codex agent with nothing running: Codex gives no source that
  can prove it idle, so it is still not cleared, relaunched, swapped, suspended or retired. What changes is the reason
  shown, and that the drain ask's second yes (agents whose background state is unknown move too) now moves it. The fix
  is the holder's: an agent has it once its terminal runs on a holder of this version.
  There is no `code_intel.servers`: the server table is code, so a server or a version changes by a reviewed PR.
- **code-intel's binaries are the person's install** (code-intel §10, step 3): `agentbus code-intel install`, in your own terminal, builds each binary of `codeintel/pins.toml` (today gopls v0.24.0, with the pinned Go toolchain, which `GOTOOLCHAIN` downloads once) into `~/.local/share/agentbus/code-intel/<pins version>/bin/` on a typed `yes`, and keeps a binary only if its SHA-256 is the pin: a mismatch, or a platform with no pin, installs nothing. The relay runs them from there by full path, never a `gopls` on `PATH`; until installed, a code-intel call answers "is not installed: the person runs agentbus code-intel install". `roles doctor` shows per role whether code-intel is active (or why not) and each pinned binary ok, missing or wrong; `agentbus update` only prints "code-intel pins changed: run agentbus code-intel install". An agent's run is an ask in busmon (step 3b, its own fragment).
- **An agent can ask for code-intel's install** (code-intel §10, step 3b). `agentbus code-intel
  install` run by an agent (its verified process ancestry, else `AGENT_BUS_AGENT` and
  `AGENT_BUS_PROJECT`) no longer stops at a refusal: it opens an ask in busmon, from that agent,
  "Install code-intel on <host>", naming each pinned binary (version, source, toolchain,
  SHA-256), the host and the directory, and exits 1 with nothing installed. Answer Install in
  busmon (For you) and the agent's next run installs exactly that: the question id binds the
  project, the host and a digest of the pins, platform and directory, so moved pins ask again.
  busmon checks the ask against its own release: it recomputes the question id from its embedded
  pins and the ask's target (host, platform, directory), draws the binaries from its own pins
  (never the agent's text), and refuses Install when they differ ("this install is not the one
  busmon's release pins"): answer No, and the person installs from their own shell.
  The yes counts only with busmon's proof (`{p}:installyes:<ask>`, the person's alone under the
  broker ACL, written with the answer): an agent answering its own ask installs nothing. With the
  broker ACL off no yes can be proven, so an agent is refused and the person runs the command in
  their own shell, as before. A No stands until the pins change. The person's own run at a
  terminal is unchanged.
- **busmon shows each agent's code-intel relay (code-intel step 4, §8).**
  - The Agents row carries a `code-intel ✓` or `code-intel ✗` flag when it fits beside the others, like every flag.
  - The agent's page always says why, on a Code-intel row: `✓ serving`, `✓ soft memory bound` (no cgroup holds the backends), or `✗` with the reason (no relay, cap reached, last start failed, identity not verified, soft bound not allowed, stale).
  - The page also lists each backend, with its worktree, branch, head, server and age.
  - The relay now records its backends, the reason for a refused start and its memory bound in `{p}:helpers`. It rewrites the record every 4 minutes, so a record unwritten for 10 minutes means the relay is gone.
  - busmon treats the record as the agent's text: each field is stripped of controls and cut to a bound, and a time in the future reads stale.
- **code-intel's cell, after step 4 (code-intel-4b).** busmon shows the cell only for the roles that
  run the relay, read as the launcher reads them (`rolecfg.CodeIntelRoles`): none while
  `code_intel.enabled` is off for the project (its default), else this machine's `code_intel.roles`
  (the project's value first). It reads them at each slow poll: code-intel turned off, or a role
  taken out of the list, loses its ✓/✗ without a restart, whatever record its relay left.
  `agents forget`, busmon's forget and `retire --forget` (yours or the dispatcher's) delete the
  agent's `{p}:helpers` field with the rest. An agent page lists at most 16 backends, then
  "and N more".
- **Code intelligence from busmon (code-intel-busmon-toggle).** `code_intel.enabled` and `code_intel.roles` are the
  person's to set from busmon's Shift+C (Services), `PersonEdit` like `board.wip_limit`: `agentbus config set` and
  `unset` refuse them. Each has a "this project" row above the machine's: Enter writes the project's own value into
  `[project.<p>]` of config.toml (`config.SetProjectAsPerson`, busmon alone), d removes it and the machine's applies.
  busmon refuses every code_intel write when an agent runs it (its `AGENT_BUS_AGENT`, a registered agent among its
  ancestors, or an ancestry it cannot read). `code_intel.read_only_roles` stays the person's file alone. An unknown key
  in a `[project.<p>]` table now warns `unknown key` (it said "has no per-project value").
- **`agentbus code-intel bench --project <p> [--calls n] [--seed n] [--daemon] <worktree>...` measures code-intel (code-intel-finish G2).** Run by a person or master, never by the dispatcher; it prints one JSON report and stores nothing. It drives its own relay over MCP stdio, its backends started under your `code_intel` settings (in soft mode none starts unless `code_intel.soft_memory_ok` is on). Per worktree: M1 the cold first call, M2 the backend's memory after the load and at the end (its own cgroup in a hard mode, `/proc` otherwise), M3 p50/p95 of `--calls` (20) warm calls of each tool on exported names drawn with `--seed`, M4 references' locations and the share cut at 200, M5 a rename and M6 the first call after a checkout of `HEAD~1`, both in a scratch detached worktree that is removed after (your worktree is never edited). `--daemon` (exactly two worktrees) adds M7: two `gopls -remote=auto;<id>` forwarders in a runtime folder of the run's own, the daemon's parent, cgroup and memory, whether it survives the first forwarder's stop, and the daemon killed at the end.
- **`agentbus code-intel usage --project <p> [--json] [--days n]` shows how agents use code-intel (code-intel-finish G3).** The relay counts each tool call at its end, as its agent, in `{p}:ciuse:<day>`: one hash per UTC day, which Redis deletes 45 days after its first count (`EXPIRE NX`), so nothing needs pruning. It records the call's outcome (`answered`, `no-symbol`, or `refused:<reason>`, a fixed word such as `memory`, `worktree` or `owner`) and the latency (a sum and four buckets). `usage` reads the last `--days` (7, at most 45) and prints one line per agent and tool with the average, p50 and p95. Past 2 000 fields in a day, new calls count under `other`. A failed count never fails or holds up the call (at most 2 s); the relay says so once on its stderr. A reviewer's relay counts nothing, because its bus writes through the relay. The bench counts nothing. The counts are evidence, not proof: an agent could inflate its own, and nothing is decided on them.
- **A Codex rules role writes only as itself (codex-auto-approve step 1).** A role on a Codex profile
  with `reviewer_rules = "on"` has its `status`, `report` and `verdict` refused unless the holder
  proves the caller runs in that role's own terminal (exit 1, before the bus); `verdict --as <you>`,
  first after the verb, must equal `AGENT_BUS_AGENT` (exit 2). Passed calls are logged to
  `<state>/codex-rules/<project>.log`. The repository's `roles.toml` does not set it yet: put it in
  your own manifest (`ROLES_TOML`) until the release after this one.
- **`agentbus roles codex-allows` lists the broad allows in your Codex `default.rules`**
  (`$CODEX_HOME/rules/`, `~/.codex` by default; codex-auto-approve Q2): saved "don't ask again"
  answers that cover `agentbus deliver`/`promote`/`merge-queue`, `git push`/`merge`/`add`/`commit`,
  any `redis-cli`, `docker compose exec` or `ssh`, which every Codex session, reviewer-codex's
  included, runs outside its sandbox with no prompt. `--prune` is yours: refused for an agent and
  outside a terminal, it prints the exact diff, writes `default.rules.bak-<UTC time>` (0600) and
  removes them only on a typed `yes`. agentbus edits that file nowhere else.
- **Codex's question menus read blocked (codex-rate-limit-prompt).** A Codex menu whose question
  ends in "?" right above its `› 1.` selector (the rate-limit menu "Switch to <model> for lower
  credit usage?", which held reviewer-codex 15 minutes on 2026-11-16) is now the dispatcher's
  `blocked`: master gets `blocked: <agent> (codex) since … screen: "<question>"` and busmon shows the
  agent waiting with a blocked flag, instead of "idle" and a bare "agent unknown" escalation. A
  menu without a question mark still reads unknown. F12, attach's default prefix, is now recorded
  free for Codex (probe `agentbus term record codex f12-at-input`, codex-cli 0.169.0), so attach to
  a Codex agent no longer needs `--prefix`.
- **`bus-refused` health check** (codex-sandbox-network part 2, the person 2026-11-30): when a client's
  sandbox denies the broker (`EPERM`/`EACCES` on the dial), the `agentbus` CLI prints one more line,
  `agentbus: bus-refused: a sandbox denied the broker connection`; the dispatcher reads it among the
  last lines of the agent's settled screen, whatever the client, and publishes `bus_refused` (the
  episode's first reading) on `{p}:observed`. The check warns For you naming the agent and how long
  (attach and approve its call, or relaunch it on a profile that reaches the broker). It reads only
  the CLI's own words, as a line of its own (a grep, a diff or a quote of the marker is no refusal): a
  refusal by Codex's automatic review shows Codex's words and is not seen. `EACCES` is also what a
  unix-socket broker whose socket mode refuses the user returns, with no sandbox: the check's
  remediation says so.
- **Typing in the compose window no longer rebuilds the dashboard.** A key that only edits the window's
  field skips `refresh`. Those keys are: a rune but `@`, Enter in the text, Backspace, Del, the
  arrows, Home, End, PgUp, PgDn (Shift or not), Ctrl+Z and Ctrl+Y. The frame draws the window, the
  dialogs and the footer over the base kept from the last full frame (compose-input-latency step 1).
  Any other key, and any poll, tail event or resize, takes the full path and redraws the base. One
  function, `fieldEdit`, decides: the coming chat's input uses it. `BenchmarkComposeKeyLive` gives
  the figure at the live sizes (on this host, 17 ms → 3 ms a key, 14.9 MB → 1.4 MB).
- **The concierge's broker side (concierge step 1a):** a new ACL user `concierge` (created by
  `./setup.sh acl on` with the others) reads every project and writes only the host project
  `concierge`'s own keys, never another project's `cmd`, board or lease; a process under the
  registered concierge (its ancestry) logs in as it, never one that only sets
  `AGENT_BUS_AGENT=concierge`. An install with ACL on gets that user's password at the
  next `./setup.sh acl off` then `on`; until then `rotate-redis-password` refuses, naming its missing
  password file, and nothing can log in as `concierge` (no concierge runs before step 2). Three new kinds, `{concierge}:person` (the person's typed
  lines), `:rejected` and `:person:pinned`, are busmon's alone (`aclPersonOnly`): no agent, master,
  service or the concierge writes them. Four settings, read from step 2 on:
  `concierge.context_recent` (30), `concierge.context_read_max` (20), `concierge.person_maxlen`
  (2000), `concierge.person_max_age` (30 days).
- **The concierge role and its host project (concierge step 1b).**
  - **The role:** `roles.toml` gains `concierge`, a pop on Claude Code with Sonnet, then Codex read-only
    (`codex-review`). It has its own role file and the skill `skills/concierge/SKILL.md`: the person's
    language, sources, bounded reads, untrusted content, quotes only, and the answer and dialogue
    style. Its launch denies Edit, Write, delivery, merge, push and commit. It pops nothing.
  - **The host project:** a holder starts the `concierge` role only in the project `concierge`, and
    that project's holder starts nothing else: one per host, refused anywhere else before any
    launch. Nothing pops it yet; busmon's window (step 2) will.
  - **An ancestry that cannot be read:** the CLI and busmon used to connect as agent. They now keep
    the least rights the identity claims: a declared observer reads only, `AGENT_BUS_AGENT=concierge`
    gets the concierge user (a subset of agent's), and anyone else gets agent. The admin entry is still
    refused (security's note on 1a).
- **The concierge runs manual, as security did until security-auto** (concierge-manual, the person's typed answer):
  profile `claude-sonnet-manual`, and `[roles.concierge.tool_rules]` allows only these
  commands, typed exactly: its boot (`agentbus --project concierge status concierge idle
  "concierge online"`, `agentbus --project concierge subscribe --drain --brief concierge`),
  `agentbus config get` of `person.language`, `concierge.context_recent` and
  `concierge.context_read_max`, `agentbus projects`, `agentbus summary --all` and
  `agentbus mem person list`. No wildcard: a read with a free argument (a project's board, thread,
  asks or merge queue, a memory topic) prompts in its pane. Edits, delivery, merge, push and
  commit stay denied; the Codex fallback stays read-only. `claude-sonnet-manual` now ships in
  `roles.toml`, so `examples/roles.specialists.toml` no longer defines it (appending the old copy
  to a current manifest is a duplicate-key error).
- **A setting with a fixed set of values declares it in the registry** (config-closed-sets step 2):
  `config.Key.Options` on every closed key (notify.detail, the event lists, services.manager,
  delivery.forge, broker.acl…), and the file rule follows from it when the key has none of its own
  (a value among the options; a list a subset, none twice), with the same "want …" refusal as
  before (dispatch.self_repair's now reads "shadow (development mode only)"). busmon's own list of
  ←→ choices is gone: the page cycles the key's options when there are 6 or fewer and the key is no
  list, so Settings > Notifications > Detail is now chosen (`‹ summary ›`), no longer typed. A new
  String key must declare `Options` or be listed, with the kind of its value, in
  `openStringKeys` (`TestEveryStringKeyIsClosedOrListedOpen`); `Guarded` marks the keys a page must
  never flip on one key press (`TestGuardedKeys`; the page's use of it is step 3).
- **A conflicting approved PR goes back to its owner (conflict-owner §4, build B).** After the
  conflict check, each pass hands every conflict git confirmed to its owner, once per episode (the PR,
  or the branch in the git fallback, and its head; a base move under the same head is the same
  episode and sends nothing), with master's copy (wake=no): "Hand-off k of N". `{p}:conflicts` holds
  one field per PR (`pr:<n>`) or branch (`br:<digest>`), `last|count|first|escalated`, written by
  `FencedConflictTrack` under the dispatch lease (`first` from Redis `TIME`); every directive is a
  `FencedCmdOnce` with its mark in `{p}:quota` (`conflict:`, `conflict-copy:`, `conflict-esc:`).
  Past `conflict.max_handoffs` (default 3; 0 sends the first to master) or `conflict.escalate_after`
  (default 2h, from `first`, the owner held or not; 0 no time bound) master gets the escalation,
  woken, and the owner nothing more until the field goes. An owner `blocked` or `waiting` gets
  nothing and is not counted (the age still runs). The field goes, with its marks, when an approved
  head of the PR is clean or the PR is closed or merged (git fallback: the branch gone, or its tip
  in the base, approved or not: a reset or fast-forward resolves it; a read that fails keeps it); a fix
  in review or turned draft keeps it, so three failed fixes reach the cap. Only a
  pass that read everything forgets; a failed one touches nothing. What could not be written joins
  `conflict_check` ("conflicts: …"). The hand-off says rebase, resolve, test and have the new head
  reviewed: it is delivered as usual (only master and docs push here); it names `origin/<base>`, or
  the local `<base>` in local mode.
- **The merge queue's conflict check (conflict-owner §2, build A: detection; the hand-off is `conflict-owner-handoff.md`).** Each
  pass judges the approved heads and the PRs the forge flags with `git merge-tree --write-tree` against
  the base tip (`mergequeue.CheckConflicts`), oldest approved first. It runs in an empty bare repository
  made for the pass in the project's state directory and removed after, with only `PATH` and an
  isolated `HOME`, no global or system config or attributes, and `--attr-source=<empty tree>`, its
  objects through `objects/info/alternates`: no merge driver, hook or attribute of the repository
  runs, and no ref or `FETCH_HEAD` is written (absent heads are fetched once with `--refmap=`; local
  mode fetches nothing). git older than 2.42 is "too old", nothing judged. A confirmed conflict
  leaves the items for `Conflicting` with `branch`, `head`, `base_tip` and `files` (the first 10);
  a forge flag git finds clean is an item again; what git could not judge (absent head, time) stays as
  before and is named in the record's `conflict_check`, also printed by `agentbus merge-queue`.
  `mergequeue.ConflictOwner` (the board's claim or request branch, else a `<role>/` prefix that is a
  registered agent, else master) names the owner the hand-off goes to (build B).
- **`agentbus economy` measures the tokens read per task** (context-economy step 1, spec §5): read-only (it runs with no identity set), for the person or master on the project's host. It reads the sessions `{p}:sessions` records for the project (each session's main transcript under `$CLAUDE_CONFIG_DIR/projects`, else `~/.claude/projects`; a subagent's transcript is another context and is not read), the board's requests, the verdict ledger and the bus history. It prints per role (sessions, requests, boot (a session's first request, even before `--since`), context p50/p90/max, cache read, wakes, requests per wake, compactions), per task and role (hours inside the measure, a review challenged before `--since` included: its challenge found in the history (one read from 7 days before it, a second of the whole history only when a verdict in range is left); a verdict whose challenge is gone from the history is not counted, and the output says how many, requests, context, output, bytes read from the bus, rounds; `~` when overlapping windows of one session split a request, `session not proved` when a task's session is not the one `{p}:sessions` records for its agent), per message type and role, and the sources ranked by carry (a fresh byte counted once for each later request of its session before the next compaction). `--since 7d`, `--by role|task|type`, `--top 10`, `--json`. It prints counts, sizes, role names, task ids, entry types and command classes from closed tables (a control character as `\xNN` in the text output; `--json` is for programs and carries a cell's text as JSON escapes it, so a bidi override such as U+202E stays as is), never a body, a tool result, a prompt or a command line. A Codex session (step 1b) is read from its rollouts under `$CODEX_HOME/sessions`, else `~/.codex/sessions`, followed across a resumed session's files: one request per new running total, its tool outputs classed by the `exec_command` call's command. Every role runs as the same Unix user, so the rule that no agent runs it on another agent's log is a rule of use, not a boundary.
- **`agentbus show <id>` prints one bus entry whole (context-economy §8.3).** It reads what `history` reads,
  the archive on this host and then the live streams, through the same function. It prints the entry's
  stream, kind and time, who sent it and to whom, its ref, task, subject, head and decision when it has
  them, then its full text: a report's or a verdict's `full`, a cmd's command. Unlike `history --thread`,
  an entry whose ref is the id is not printed. A body's control and bidi characters print as visible
  escapes (`\x1b`, `‮`); newlines and tabs stay. A missing id exits 1, and anything but a full
  `<ms>-<seq>` id is a usage error. Observers may run it.
- **A message body past its cap is sent and warned (context-economy §7.1).** `bus.cap_challenge`
  (4096 bytes), `bus.cap_verdict`, `bus.cap_report` and `bus.cap_directive` (2048 each, the last for
  `cmd`, `reply` and `request send`) measure UTF-8 bytes, below the hard limits (`CmdMaxRunes`,
  `bus.report_full_max`). With `bus.caps = warn` (the default; `off` checks nothing) the command prints
  one line per type on stderr, `challenge: 5,120 bytes, over the 4,096 cap (bus.cap_challenge). …`, and
  sends. The person's entries (human=yes), agentbus's own notices and an ask are never capped. A
  reviewer's relayed verdict, reply or report is warned in its own command, before its outbox write.
  `enforce` comes with step 8.
- **Compact default listings** (context-economy step 5, spec §9.1). `agentbus request` prints one line per open request: task, target, state, age, `thread=<id>`, `from=`, and the board's delivery, a possible duplicate and the deadline when recorded, the caller's own first. `--json` gives the whole record and `--all` adds done ones. `agentbus board` shows the rows not done and the caller's own done rows of the last 24 hours, and says how many done rows it left out; `--all` shows every row, and `--json` is unchanged. `agentbus verdicts --subject <s>` keeps its roll-up, head, notes and exit code, but prints a verdict's text only on each reviewer's newest line, older ones carrying `findings=N`; `--full` prints every text. Nothing is refused. Security's exact `agentbus request` and `agentbus board` allows still read what they need: target and thread.
- **The wake line names the brief drain (context-economy §8.1).** The dispatcher now types
  `Run: agentbus --project <p> subscribe --drain --brief <agent>`: one line per entry, its body cut at
  `bus.read_clip` bytes (600 by default), on a character, then escaped, and ended
  `… (+N bytes: agentbus show <id>)`; a person's entry prints whole. `--drain` without `--brief` still
  prints JSON, every entry whole. Roles with an exact drain rule (security; the launch's `--project`
  spelling) allow both forms this release; the JSON form's rule goes in the next one.
- **The context alert escalates (context-escalation A, spec 2026-11-15-context-escalation-design.md §2, §3.1-3.3,
  §3.5, §5).** The alert's directive keeps its time (`FencedCmdOnceAt`, `context:<agent>:at`). An alerted agent
  with no hand-off standing (`bus.Handoff.VoidFor` against `{p}:agents`: same pid and start, same proved
  session, no `working` since) escalates once per episode when its known fill reaches `dispatch.context_urgent`
  (90, used only above `context_alert`; at or below it, off and logged once) or the alert is
  `dispatch.context_handoff_deadline` old (20m; 0 = off; at least 1m), on the publication's Redis time: master
  gets a directive that wakes it (`context-escalate:<agent>`, none when the agent is master), the person a notice
  (`context-person:<agent>`) and the desktop notification. The mark names are `bus.ContextMark` and kin
  (`bus/context.go`); an episode's end deletes them all, the alert's time included. The `context` check reads
  them: an escalation of the fill's session with no hand-off standing is a warn with reason `escalated`, For you
  (`escalated: coder 91% (no hand-off 27 min)`); the check never judges a threshold nor writes, and the
  notification relay skips it (the dispatcher's notices are its only rings). An episode ending in the session
  it alerted, no hand-off standing, with an automatic `compact_boundary` in the session's transcript after the
  alert (`tokens.AutoCompactAfter`, under the agent's `CLAUDE_CONFIG_DIR`, else the service's, else
  `~/.claude`) tells master once, `wake=no` (`context-compacted:<agent>`, episode `<session>|<alert at>`, kept
  apart). Not in A: the mid-turn hook (`{p}:nudge`) and the compaction ceiling (PR B).
- **A template's `[delivery] base` survives every rewrite (delivery-base-ui step 1):**
  `TemplateTeam` writes the table after `working_dir`, laid out as a person writes it by hand. `agentbus
  start`'s `regenerate` passes the base on, and `bootstrap`'s `write_template` passes `roles template
  --keep-base <template>`. A template holding only that table counts as unedited again, so
  `agentbus start` changes its team instead of refusing "edited by hand". **An undecodable
  template now stops `bootstrap new`** (and so `agentbus start`'s team change), naming the file and
  leaving it as it was: fix or move the file aside, then rerun. Before this, bootstrap overwrote it.
- **A project's delivery base is shown where it is set, offered, and written only by the person (delivery-base-ui, 2026-12-03).**
  - **Where it shows:** `agentbus config --project <p>`'s `delivery.base` row is the project's effective base and its source.
    The machine's value is a note on the same row, and `machine_value` and `machine_source` in the JSON. The key applies at
    the next run of each reader. busmon's Services group shows `Delivery base (this project)` above the machine's row,
    which is relabelled `Delivery base, projects without their own`.
  - **One writer:** `rolecfg.SetDeliveryBase` edits the template's `[delivery] base` line, or inserts the table as
    `TemplateTeam` renders it. It keeps `<p>.toml.prev`, reads the result back, and writes only the bytes the person saw
    in the diff. Its callers are the person's alone: `agentbus delivery-base [<branch> | --unset]` (a terminal, a typed
    `yes`, no `--yes`), busmon's row and For-you dialog (`y` on the diff), and `agentbus init`'s question. Each write
    leaves a `delivery-base` audit line.
  - **The offer:** For you offers a base when the template names none, and either the open PRs all target one other
    branch (the merge queue's new `pr_bases`, read only from a fresh record), or `dev`, `develop` or `development` is
    ahead of the base in local refs. With several ahead, none is chosen for you. `n` keeps the dismissal in
    `<state dir>/offers.json`, per set of branches. `agentbus start` prints the same as one line for a new template.
- **A project may deliver to its own base (dev-flow-step1).** A project template
  (`<projects-dir>/<project>.toml`) may set `[delivery] base = "dev"`: `agentbus deliver` then opens
  the PR into `dev` (`--base` still wins), and the conductor starts a change whose `missions.json`
  names no `base` from it. A project without the line keeps the machine's `delivery.base` (default
  `main`), as before. `agentbus config --project <p>` shows the base and where it comes from. A base
  that is not a branch name stops `deliver` (unless `--base` is given) and the conductor, with the
  template named: nothing is delivered to a base nobody chose. The conductor reads the base once, at
  start: after editing the template, run `agentbus --project <p> service restart missions`. The merge
  queue still records the machine's base until the next step reads the project's there too.
- **PRs go to `dev`; `main` takes only promotions (dev-flow-step2).** The roles and skills name the
  project's delivery base (`origin/<base>`, shown by `agentbus config --project <p>`) instead of
  `origin/main`, and the idle-implementer stall guard says "one PR per step from origin/<base>". The
  master role and skill gain the promotion by hand (the check on a clean worktree at the `dev` head,
  the ask in For you, the fast-forward push on the person's yes, a failure kept to master) until
  `agentbus promote` exists. CLAUDE.md and AGENTS.md state it for this project; decision note
  `docs/memory/decisions/2026-11-16-dev-branch-flow.md`. Plan-drift still reads `origin/main` until
  the next step.
- **A stale background count clears when the process tree shows none.** A hooks task that runs as a
  process of the client (a shell, a command monitor) is believed only while the dispatcher's process
  source, read, sees a descendant at work: the Stop list of a resumed session can keep tasks whose
  process is gone (master's `background task ×3`, busmon's `bg3`, 2026-12-15). The stall guard, the
  drain and busmon's `bgN` now leave them out; a subagent or a workflow, which runs in the client, is
  still counted; a tree not read changes nothing. The observation carries it as `bg_procs_read`.
- **The dispatch service starts its own build's holder when none answers.** After an update
  restarts dispatch on a new build, the first time the service holds the lease it installs and
  starts that build's holder, as `agentbus up` does. The older holders keep their agents until
  `agentbus holder drain` moves them; it never stops or restarts a holder.
  - A failure is a line in `dispatch.log`, tried again every 5 minutes while the lease is held.
  - If the installed agentbus was replaced since the service started, it refuses ("replaced
    since the dispatcher started"): restart the dispatcher. `agentbus up <project>` does the same
    by hand (agent-screen-blocked Q1).
- **The dispatch service's runtime is `internal/dispatchsvc` (dispatchsvc move, 2026-11-20).** Its health-check readers, stall
  checks, chores and reboot judge left `cmd/agentbus` whole, unchanged; both binaries keep their paths. The CLI reaches it
  through `Deps`, `Config`, `ForegroundConfig`, `Runtime` and `MergeQueueLive` only. `TestGuard` fails when the package
  imports the CLI or the screen, calls the mission runner, imports `os/exec` in a new file, runs a program not on its
  list or any shell, or imports a module package not on its list; a file path in an older note under `cmd/agentbus` for
  one of these files now reads `internal/dispatchsvc`.
- **A click on a Board card selects it; on the card already selected, it opens its window**
  (dev-review §B, `uxB2`). Its `◆` mark, on the card's second line, acts at one click: `◆ prompt` opens
  that agent's terminal, whether the wait was seen on its screen, declared, or is a retro prompt;
  `◆ ask` and `◆ merge` open the card's window, which sends nothing by itself; `◆ answer`, and a request
  with no question, open the chat at it. A report from another agent that waits for an answer opens in
  that agent's own thread, so the reply goes to it. A click on a group's line still folds it. Master's thread is now
  the pilot's, whatever its name: before, the chat of a pilot not named `master` listed no open
  question, and `T` opened on nothing.
- **A code-intel relay says where each language server stands** (dev-review §E1). Each backend in
  `{p}:helpers` has a `phase`: `starting` until it is initialized, `indexing` while a piece of work it
  reports (`$/progress`) is open, else `ready`; a record with none comes from an older relay and reads
  as ready. A backend is in the record from the start of its process, and one that ends by itself
  leaves it at once. The relay writes the record when a phase changes, not at each progress report. It
  now answers a server's own requests with no call in flight: gopls waits for the answer before it
  reports work. An agent's relay takes this at its next start.
- **busmon's header has an lsp badge, `lsp go`** (dev-review §E2), for the project's code-intel servers. It is hidden
  while `code_intel.enabled` is off, and until the relays' records have been read
  once for every role in `code_intel.roles`. A role taken out loses its record at once, even when that read fails.
  - **Its colour is the first of these that holds:** red, a live relay's record is in error, unreadable or stale (the
    agent page's rules); amber, a server starts or indexes; green, one is ready; dim, none runs and the next call
    starts it. `lsp off`: no relay runs, or the server is not installed on this machine. Without colours it says
    `go:err`, `go:idx`, `go:ok`, `go:idle`.
  - **The pointer on it, or a click, lists the servers:** version, state, agent and worktree, any error first.
  - **It takes only free room:** it is admitted after every other header item, so nothing moves or goes for it.
  - A new pinned server needs its word in `codeintel.Languages`; a test fails without one.
- **Your yes to merge leaves a record that any busmon can read** (`{p}:mergequeue:asked`, dev review F1):
  who and when, by PR number and head, kept 25 h. It only serves the screens: `agentbus merge approved` never
  reads it, and a yes whose record could not be written still stands (its audit line says "not marked").
  Nothing to do after the update: with `broker.acl` on, only busmon and admin may write the record, and a broker already in sync refuses
  it to every other user (this change alters no user's rules).
- **After your yes to merge, the card stops waiting for you at once** (dev review F2): it is in Merge as `merging · yes 12s
  ago`, in every busmon and after a restart, and `m` on it says `your yes is with master since 12s` instead of asking
  again. While it waits, busmon has the merge queue read every 30 s, so a merged PR goes soon after its merge. If it is
  not merged 10 minutes later, or is no longer mergeable (CI red, a conflict), the card waits for you again, amber and on the For you line, with `not
  merged yet · your yes holds until 14:32`, then `your yes has ended · m to give it again`; `merge.approval_max` (30m)
  sets that time, and one under 10 minutes brings the card back sooner. The inspector shows the words whole. With `broker.acl`
  off there is no yes to give and no card moves. When the flash says `its card is not marked for another busmon or a
  restart`, your yes did go to master: only the busmon you used knows it, for 10 minutes. The `other:` count of the other
  projects does not read these yeses.
- **The holder drain's acceptance tests (`tests/acceptance/holderdrain`) run the built `agentbus`, from two
  builds, on real holders.** Each test has a machine of its own under `/tmp/hd*`: its HOME, run directory and
  checkout, no service manager, `agentbus fake-client` as `claude`, the disposable test broker. Linux only (they
  read the clients in `/proc`). A step's tests (`drD1` to `drD3`) run when
  `holderdrain/testdata/acceptance-landed` lists it (the PR that builds the step adds its line) or when
  `AGENTBUS_ACCEPTANCE` names it, and skip otherwise. A step's check:
  `AGENTBUS_ACCEPTANCE=drD1 agentbus run --cap --test-broker -- go test ./tests/acceptance/holderdrain -count=1 -timeout 5m`.
  `drD2` needs `-timeout 15m`: one of its tests waits the 3 minutes that a drain gives a client to prove
  itself, and each drain looks at the background work for 11 s first. `drD3` runs busmon too, in a terminal
  emulator beside the real holders.
- **No start gives a role a second client while one is live in a terminal of the project** (dev-review step D1).
  `pop`, `up`, `init`, auto-pop, self-repair and `holder drain` first ask every holder of the project, whatever its
  build, then start with `sole`, which the holder judges again in the same step as the start. A role already live is
  refused and named with `agentbus attach <role>`. `reload` and `swap` replace a client they have just closed and are
  as before.
  - **A holder that gives no answer is unknown, never absent**: a silent socket, and one with no valid key file beside
    it, block every start of the project. The refusal names the socket, the unit and process its service manager
    gives, the agents last seen there and the command that ends it, which ends those agents too: you run it, agentbus
    never does. Without a service manager that command is `kill <supervisor>`, which now kills a holder still there
    10 s after its SIGTERM (`service stop holder` too); a supervisor started by an older agentbus still waits for good.
    A socket nobody listens on (a crashed holder's leftover) blocks nothing.
  - **A holder that is stopping still answers**, until its last terminal has ended: its live roles are refused on
    another build, and it starts nothing and takes no wake line. Its terminals end together, within 5 s (they ended
    one after the other). A holder of the same build started meanwhile is refused as beside a running one.
  - **`pop` holds the role's swap intent** (kind `pop`) from its look to its proof, and is refused while another
    operation holds it; `up` skips a role whose intent is held, or cannot be read (that one is a failure). The intent
    carries a nonce, and only its owner renews or ends it; so do `swap`, `retire` and `reload`. A pop's `begin` and
    `failed` lines in `agentbus swaps` are records: readers that ask "was it retired?" look past them.
  - **Auto-pop and self-repair**: a refused start is no failure. Auto-pop gives the start back and records why in
    `{p}:autopop`; a self-repair attempt that ends `nothing started` still counts in its attempts.
  - **Not covered**: a client started by hand outside the holder; two builds that start one role at the same moment
    when one of them is `up` or `init`; an agentbus older than this one, still running (its holder, when it stops,
    drops its socket before its clients end); a holder that runs but whose socket file was deleted; a client that
    outlives a crashed holder. That last one, tried on Linux: a client in its own scope ends with its holder's
    terminal (hangup), but one that ignores the hangup, or a child in its own session, lives on until that build's
    holder is back (2 s) and stops the stale scopes.
- **`agentbus holder drain <project>` is one action the person starts, and it ends by itself** (dev-review step D2).
  It waits for the agents at work instead of skipping them; `--once` is the former single pass, with its table.
  - **First it makes sure of the services.** One drain per project on the host (`drain.lock` in the project's state
    directory; the second is refused, exit 2, naming the first one's pid). The holder of this build must answer: it
    starts it as `up` does. A dispatcher of this host's services on another build is restarted, once nothing it is
    replacing is under way (5 min at most), and must be ready within 60 s; one the person stopped stays stopped; one
    outside the services ends the drain. Any failure here closes nothing and prints what to run.
  - **Who may run it:** the person. An agent is refused by its variables, by a registered agent above the process, or
    by any holder of this host above it.
  - **Two obstacles need the person's yes, each for one terminal:** background work that cannot be read, and a
    conversation that cannot be resumed (no session recorded, or a client whose resume is not verified: every client
    but Claude Code). One question at the end, on a terminal (what was typed before it is dropped); else exit 3 and the command, with
    `--unknown-background <agent>=<terminal>` and `--new-conversation <agent>=<terminal>`. An agent that a move would
    put on an unknown profile is left whatever the yes.
  - **The updater's drain (`--approved`) is one pass and starts no service.** It leaves an agent whose conversation
    cannot be resumed on either yes; the ask says so, and master's daily report carries the person's command. A lock
    held by another drain is exit 3: no failure is counted.
  - **Ctrl-C, a hang-up and a closed pipe end it between two moves**, exit 3; a move past its close is finished. A
    SIGKILL in a move can leave one agent stopped: the next drain names it with its command. `updates.drain_timeout`
    kills the updater's drain that way.
  - **`drain.ndjson`** (0600, beside the lock) is the last run, one line per change. Every agent of the project can
    write it: it holds no command, and each reader checks its names and makes the command itself.
- **busmon's `/drain` moves the agents left on an older holder build** (dev-review step D3); a click on the "holder
  draining" notice opens it too. It names each agent, its build and the target one, and on the yes runs
  `agentbus holder drain <project>` in a session of its own: closing busmon does not stop it. What a shell would show
  is in `drain.log`, in the project's state directory.
  - **The target build is the installed `agentbus`'s**, read from the new `agentbus build` line of `agentbus version`:
    a busmon left open over an update is itself an older build.
  - **It asks nothing when it cannot know:** a holder that gives no answer, a build it cannot read, a drain already
    running, a terminal too small to show every agent. It says which. With no holder on this machine it shows the
    command to run where the agents run.
  - **The drain is drawn under the alert line whoever started it**, one row per agent, its last line for a minute. A
    drain started in a shell is answered in that shell.
  - **The last question** (background work that cannot be read, a conversation that cannot be resumed) comes only after
    a drain that this busmon started. Its lines are exactly the pairs the yes passes. `/drain` asks again after a no.
  - **`drain.ndjson` is not trusted:** every agent can write it. A malformed name or id drops its line, every text is
    filtered, and no command is read from it. The drain checks each pair again before it moves anyone.
  - **Who may use it:** the person, by the same check in busmon as in `agentbus` (`agentcaller.RefuseDrain`). It is
    defence in depth, not a boundary.
- **A reply to agentbus is never an agent's backlog** (escalate-agentbus-noise). A retro, a
  friction signal or a trust reminder is sent from `agentbus` (or `retro`), and its target's reply
  is addressed back to that name. The dispatcher used to treat it as an unregistered agent and escalate
  `agentbus: no snapshot, escalating; N waiting` to master on every new reply. It now never wakes,
  groups or escalates `people`, `agentbus` or `retro` (`bus.SystemTarget`), even when an older
  dispatcher already made a group for one; those replies stay readable in the thread and roll off
  the cmd stream. An `agentbus` group left over from an older dispatcher is ignored.
- **busmon says why something is unknown (project-switch-ux item 2).** The dispatcher computes the
  health checks, the quota readings and the merge queue.
  - **When it does not run,** busmon names the reason instead of a bare `?` or "not computed yet":
    - "project stopped" when its services were stopped;
    - "dispatch down", "dispatch failed" or "dispatch gave-up" otherwise.
  - **Where it shows:**
    - For you's merge line reads "merge queue unknown: <why>";
    - the header's state line says the dispatcher's own state beside the `?` it causes, and the label on
      Health (the pointer on it, or a click) says "not measured (<why>)".
  - **When dispatch runs, or its state is unknown,** the old wording stays.
- **A role may be popped on another profile by name: alt_profiles (fable-profile-architect).** A
  role's `alt_profiles` in `roles.toml` list profiles `agentbus pop <role> --profile <p>` and a
  template tab's `--profile` may name, on the same provider too; unlike `fallback_profiles` they
  are never a quota escape (`swap` and the quota ask ignore them). A session started on one resumes
  on it (holder drain, `up`), never silently on the role's own. The shipped manifest adds
  `claude-fable` (Claude Code's `fable` alias, the models table's frontier) as architect's
  alternate: `agentbus pop architect --profile claude-fable`; plain `pop architect` stays on Opus.
  Fable counts against Anthropic's separate `7d-fable` window (`agentbus quota`), and a full window
  holds every Claude agent of the project today (the hold reads the provider's tightest window).
- **A plain `subscribe` keeps an open challenge or request (first-request-lost).** With no
  `--since` it floors at the server's now and acknowledges older entries unseen. A review sent to
  a freshly popped reviewer, who then armed a plain `subscribe` as its role's boot step says, was
  acknowledged unseen: the drain after it was empty (exit 64) and the gate stayed open. Below the
  floor, within 24h, it now also delivers a challenge whose gate is still open on the agent and a
  tracked request not yet accepted, as it already did a person's entry. The consumer
  group was never the cause: every path creates it 24h back, and a drain delivers such an entry.
- **busmon goes back to auto-scroll by itself (follow-resume).** The setting `display.follow_resume_after` (Display,
  "Back to auto-scroll after"; 0, the default, is off) returns Activity, once scrolled away from its newest lines,
  to auto-scroll after that long without input (a key, a click, the wheel), as G would; an expanded line closes
  with it. Nothing moves while auto-scroll itself is off (`display.follow`), or while a dialog waits for you.
  It applies at the next poll.
- On macOS a pop judged done is forgotten again: the forget's script compared the registration's `pid_start` through cjson, which prints a 16-digit macOS start as `1.7e+15`, so every pop-end forget read "another process is registered" and was held. It now compares the digits, as the other identity scripts do.
- **For you lists a `--needs` report only when it is addressed to the person** (foryou-needs-master):
  `agentbus report <agent> --to master --needs answer …` asks master, and no longer appears in busmon's
  For you, triage or Work view, nor counts in `agentbus summary`'s "reports (24 h)"; `--to <person>`
  does. An agent asks master; master asks the person.
- **foureyes records its own verdicts without Claude Code's auto mode check** (foureyes-verdict-allow, the person's
  answer to ask 1797949381322-0). Auto mode refused some of them as `[Self-Approval]`. `[roles.foureyes.tool_rules]`
  now allows `agentbus verdict --as foureyes …`, and the launch adds the `--project <p>` spelling for its own project;
  `roles/foureyes.md` gives that form. The CLI refuses an `--as` that is not `AGENT_BUS_AGENT`, not first, or given
  twice. Deliver stays denied; merge, `gate close` and another agent's verdict have no allow, so auto mode still decides
  them. What it costs: no classifier reads a foureyes verdict any more, one on a change of a role's own text included.
  Probed on Claude Code 2.1.355: a chain, `$( )`, backquotes, `<( )`, an output redirect and an input file from outside
  the working directory fall out of the allow. A plain `$NAME` does not: its value lands in the verdict's text, as it
  already did for `agentbus status foureyes …`. It takes effect at foureyes' next launch.
- **A Claude Code agent boots by itself (fresh-agent-boot).** Its launch passes one fixed first
  turn on the command line, after the role's system prompt: "Run the On boot steps of your role
  now." (`rolecfg.BootLine`), fresh or resumed (`--resume`), so an agent started by `up`, a pop, a
  reload or the self-repair no longer sits at an empty prompt, unbooted and "agent unknown", until a
  person types into it. Nothing types it: the dispatcher's lines stay the wake line and `/clear`.
  Codex and agy already take the role prompt as their first turn; Kimi and Grok are unchanged.
- **A plan task naming neither `board` nor `review` is reviewed under its id** (G8): the plan view reads the verdicts and the merge-queue item filed under the task id, as this team names subjects; before, such a task read no verdict at all ("no verdict yet" forever). A person's task and a mission task have no review subject, as before. `agentbus deliver --task` is unchanged: a task naming neither still proves its branch's verdicts. A gated task still needs an approval quoting its check verbatim (`check: <check> => exit 0 at <head>`).
- **A request done with a short `--commit` now gets its `merged` record** (plan-lifecycle §A2, G8): the
  merge queue's pass resolves the recorded commit (7 to 64 hex digits) in its own repository with
  `git rev-parse --verify`, judges the full sha, and writes `merged.head` as that full sha; a short
  commit that names no commit there, or more than one, is not judged and is tried again when the base
  moves. Before, only a full 40- or 64-digit commit was judged, so tasks closed with `--commit $(git
  rev-parse --short HEAD)` stayed "in review" in the plan.
- **A role that does not deliver is denied a direct push to the base and main, where its client can express it (guardrail-push-deny).**
  Every role without `delivers = true` (all but master and docs, which deliver and promote) gets, at each
  launch, denies of `git push` to the project's delivery base and to `main`, never committed: Claude Code in
  its `--settings` (`Bash(git push * dev)`, `* dev *`, `*:dev`, `*:refs/heads/dev`, `* +dev`, `* +refs/heads/dev`, `--all`, `--mirror`),
  grok as `--deny` flags in the same form (held even under `bypassPermissions`), agy as exact prefixes in its
  session file (each remote of the launch folder, no flag, `-u`, `--set-upstream`, `-f`, `--force`,
  `--force-with-lease`; the branch, `HEAD:<branch>`, `+<branch>`, `+HEAD:<branch>`, `<branch>:<branch>`). A feature branch push is not denied here; the push lock refuses it (push-lock).
  **Not covered: codex and kimi-cli.** Their deny rules live only in the person's own config (every session
  of that client on the host) or in a trusted project's folder, never in one session; the launch prints
  `note: a push to … is not denied for codex` and adds no deny; codex's line is not printed when the push lock
  holds (push-lock). **The limits:** agentbus enforces these
  rules only inside the client's session, not on the forge; a rule matches command text, so `git -C <dir>
  push`, an env prefix, a full path to git, `sh -c`, an alias or a bare `git push` on a branch that tracks
  the base pass. agy cannot name a flag after the branch or a `refs/heads/` target. For a plain push these
  denies are the barrier: the forge's branch protection here refuses only a force-push or a deletion
  (the person's correction, 2026-12-20), unless the person sets it to require a pull request, which
  `agentbus doctor setup` prints the steps for; the codex/kimi note says nothing in the session stops it. `agentbus deliver` and promotion push from agentbus itself, not through the client, and only
  master and docs run them: unaffected.
- **`roles/security.md` gives security's allowed commands one per line** (harness audit P4). Seven
  git commands were joined with `|`: typed as shown, the line was a pipeline no exact rule matches.
  `TestSecurityTypedCommandsAreExactRules` holds the block to the role's exact allow rules.
- **busmon's header icons for dispatch and missions changed** (header-icons-swap): with
  `display.icons = nerd`, missions is `nf-md-calendar_clock` (U+F00F0) instead of `nf-md-rocket_launch`,
  and dispatch is `nf-md-call_split` (U+F00FB) instead of `nf-md-send`. The codepoints come from Nerd
  Fonts v3.5.1's `glyphnames.json`. Without a Nerd Font, dispatch's fallback is `⇉` instead of `➤`,
  and missions keeps `⚑`. The F1 legend shows the new icons.
- **The relay of host commands (herdr exit §4.2, step 10a; wired in 10b).** After the cutover the holder
  refuses `Start`, `Close` and `Submit` from inside an agent's terminal, so a host command run there sends the
  dispatcher a host directive on `{p}:cmd` (`type host`, target `dispatch`, `wake=no`): a closed set of names,
  `{op, agent, profile, ignore_background, from}`, ops `up pop relaunch reload swap suspend resume retire drain`
  (`bus.HostOp.Validate`: an agent exactly when the op takes one, a profile only for swap and pop, every name a
  `ValidName`), never argv or text. The dispatcher's own goroutine (`dispatch/hostops.go`, beside the
  reconciliation) reads them every 250 ms while it holds the lease: one outside the set gets `refused: <why>`;
  otherwise `bus.FencedHostAccept` (one fenced change, Redis `TIME`) accepts it only within 5 s of its entry
  id and writes the `accepted` reply in the same step, or replies `expired`; an id more than 1 s ahead of the
  server clock (an explicit `XADD` id) is `refused` (security S10a-1); a directive already handled is `seen`. Accepted ones go to one serial worker (64 queued at most; a full queue fails the operation), joined
  when the loop ends, which marks the operation `running` under the lease (`bus.FencedHostRunning`, only from
  `accepted`) before it runs `HostOpsConfig.Run`, and runs nothing without the lease; it writes one outcome
  reply, `done` (no wake) or `refused`/`failed` (waking), plus a `host-op` event. `{p}:hostops` (runtime) keeps
  each directive's state; a dispatcher starting replies `not-run` to each `accepted` one (never started) and
  `unknown` to each `running` one (it may have acted: check before asking again), tells master, and never runs
  either late. The command side
  (`relayHostOp`) exits 0 on `accepted` and 1 on anything else; its deadline is 5 s after Redis `TIME` at the
  send (never after its own id: a forged entry ahead of the clock pushes later ids forward); with no reply by
  then, after a last read, it withdraws the directive (`bus.WithdrawHostOp`, a record in
  `{p}:hostops`, written only when there is none, atomic against the accept: a withdrawn directive is `seen` and never acted on, however late the
  dispatcher reads it; withdrawn too late, the dispatcher's reply is there and is the answer), and only then
  prints the spec's "the dispatcher did not answer within 5 s … Nothing was done" text. Since 10b, main sends
  the directive for each of those commands run with `AGENTBUS_TERM_ID` set, and the dispatch service's `Run`
  (`cmd/agentbus/hostrun.go`) runs it with the very command a shell runs, the sender as the caller.
- **herdr is gone (herdr exit, step 10b).** Every agent runs in a terminal of the project's holder; nothing
  execs herdr (`internal/noherdr` fails the suite on a Go `exec` of `herdr`, a read of `HERDR_BIN*` or
  `HERDR_SOCKET_PATH`, or a shell line running it; no allowlist). An agent's terminal is `AGENTBUS_TERM_ID`
  (the identity guard, `idea set`, `deliver`'s role check and the launcher's bind read it; `env_refs` may not
  set `AGENTBUS_*`), never `HERDR_PANE_ID`; these person-only checks read the caller's own environment, so
  they stop mistakes, not an agent that unsets the variables: only the holder's in-tree peer check is enforced
  (security S10b-1). Inside a terminal, `up` is refused at once (the person's command; the relay's sender is
  self-attested, so no up is relayed, and the dispatcher refuses a host `up` from anyone: reviewer-codex;
  `up --dry-run` runs, it starts nothing), and `pop`, `reload`, `swap`, `retire`,
  `suspend`, `resume` (with no words) and `holder drain` go through the dispatcher (`relayFromTerminal`): only
  the words the closed set carries (`pop --profile`, `swap --profile|--back`, `retire --forget --episode <ms>
  --reason <text>`, the end of a done pop the dispatcher asks master for; a reason is one line of at most 120
  characters, never starting with `-` (security S10b-4), recorded, never run), anything else (`--fresh`,
  `--now`, a `--reason` outside retire…) refused with exit 2, never dropped; the service runs the op in-process with the
  sender as the caller (`hostRunner`), so each command keeps its own authorisation: the person's commands
  (suspend, a suspended project's resume, holder drain) see the sender as `AGENT_BUS_AGENT` and refuse it;
  an op on the sender itself, `--ignore-background` from anyone (security S10a-3) and `relaunch` (no such
  command) are refused before anything runs; exit 0 is `done`, 2 `refused`, else `failed`, with the command's
  last line. The dispatcher prunes finished `{p}:hostops` records older than 24 h (`bus.HostOpsKeep`) at its
  first pass and hourly (security S10a-4). `agent-spawn` is gone: master pops with `agentbus pop <role>`
  (its rules `Bash(agentbus pop <role>)` and `Bash(agentbus pop <role> *)`, never a prefix), `setup` removes
  an `agent-spawn` link it made, recoveries name `agentbus --project <p> pop <role>`. The daily review's cron
  sends sentinel a bus directive (the dispatcher wakes it); its crontab line and the services' env file carry
  no `HERDR_*`; the suspend snapshot has no herdr session; `up` has no `--session`; self-repair's hold kind is
  `holder`. Rollback: reinstall the release tagged as the last with herdr.
- **How `agentbus holder drain` moves one agent (herdr exit step 6d2, dev-review D2, `holderdrain/`).**
  It finishes an older holder build's drain on the person's word, never automatically. Nothing is done
  while any holder socket of the project does not answer (its terminals would be unseen). Each agent
  whose live terminal is on an old build, in name order, one at a time, is moved by the reload
  protocol (`agentbus reload`'s, on the holder):
  1. the reload intent, so the dispatcher neither wakes nor clears it, and a wake being typed is
     waited out (10 s). It is the drain's own by its nonce: renewed right before the close, right
     before each start and every minute of the proof wait, and ended by the drain only while it is
     still its own; lost to another operation, it stops the drain at that step;
  2. the new holder's check that it can start this very launch (10 s), then the same idle process
     re-checked, and its terminal the role's only live one on every holder of the project: a holder
     that gives no answer stops the drain, another live terminal under the agent's name skips it
     (close that one by hand first);
  3. the old terminal closed and its program gone, so two clients never run one session;
  4. the new terminal started on the current build with its `{p}:resume` session and profile, once
     more when that start is known to run nothing (refused, or its program ended before its proof);
  5. its proof within 3 min: its client's own word, the session its SessionStart hook names on the
     very process in the new terminal. A client with no such hook is taken for moved once its program
     has run 10 s, and its line says so;
  6. the swap ledger's `reloaded` entry and a `relaunch` event.
  A second failed start or a missing proof stops the drain (exit 1); the ledger records it, and the
  drain prints the way back: `agentbus --project <p> pop <role> …` when no holder has the role live,
  else `agentbus --project <p> attach <role>`. An unproved new terminal is left running. An agent that
  declares or shows `working`, is `blocked`, has a person active, a typed unsent line, a swap in
  progress or background work running (spec 4.3b, judged over a 10 s CPU window after a first look)
  is waited for, or skipped with `--once`. Codex, Grok, Kimi and agy have no
  authoritative background source, so they always read unknown, and only the person's yes
  moves them. Only when every holder still answers and
  nothing is left on an old build does it run `service gc` and write `holder-drained`.
  `termhost.Term` now carries the terminal's client profile (`Profile`), which the look judges with.
- **`holder` warns `holder_restarted` (herdr exit step 6d2, `health/holder.go`).** When the
  current build's holder answers, the `holder` check also weighs every agent whose last proved
  identity is a holder terminal (its pane `<build key>/<terminal>`, a verified pid). An agent is
  lost when all of these hold:
  - the holder of that build answers and started after the agent's proof;
  - the agent's proved process is proved gone on this host: no such process, another start time
    for its pid, or another boot (a reboot ends it too); a lookup that fails otherwise, or a
    proof recorded without a start time, proves nothing and never makes an agent lost;
  - it was not declared `done`.
  A holder restart kills every process it held, so a terminal id the new holder reuses never hides
  a lost agent, and a terminal that ended by itself is not called lost. The holder's start is its
  socket's age on this host; the proof's age is on Redis's clock, each measured on its own clock.
  The warn names the build, how long ago it restarted and the agents lost. Nothing is relaunched by
  itself: `agentbus up` or self-repair brings them back, and sentinel only escalates (its runbook
  and the check's remediation say so). With the agents unread, the check judges as before. No agent
  runs on a holder before the cutover, so it stays OK until then.
- **`agentbus attach` (herdr exit step 7a, `cmd/agentbus/attach.go`, `attachkeys.go`).** `attach
  <agent> [--observe] [--prefix <key>]` finds the agent's live terminal (its role) among the
  project's holder sockets, the current build first, and streams it raw both ways
  (`holder.Client.ReadFrame`/`SendData`/`SendControl` after an `Attach` call). The way out is the
  prefix, `attach.prefix` (default `f12`; `f1`-`f12`, `ctrl+<letter>`, `ctrl+\`, `ctrl+]`, never
  `ctrl+c/d/h/i/j/m/q/s/z`, one rule in `config/attachkey.go`): `<prefix> d` detaches,
  `<prefix> <prefix>` sends one, `r`/`x` release or discard held keys (only while the holder
  holds some), any other key after it is dropped with a bell; legacy and kitty encodings, split
  reads, a kitty release or repeat of it dropped; a lone ESC goes after 30 ms. Attach asks the outer
  terminal for focus reports (`?1004h`) and turns `ESC[I`/`ESC[O` into `holder.Focus`, never keys:
  the holder's person-active judgement sees a blur (reviewer-codex); a program that enabled focus
  reporting gets none through attach, and one that turns it off (`?1004l` in its output, split
  between two frames or not: `focusWatch` keeps an open sequence across frames) has it turned
  back on at once. In kitty mode the repeat or release of the key that ended a pending
  prefix is dropped too (foureyes). **Gated per
  client**: the client profiles' `[keys]` table records `free`/`bound` per key as step 3 settled
  it (claude and grok: `f12` free, verified offline; codex: `f12` free by its
  `term record codex f12-at-input` probe, 2026-11-16; kimi and agy unknown until that probe is run
  and recorded for them); bound is refused naming the
  free keys, unknown is refused unless `--prefix` names the key (then a warning in the title),
  `--observe` is never gated and never types. Pending prefix and hold notices go to the outer
  terminal's title, never over the program's screen; detach restores the outer terminal
  (`attachRestore`). `TermInfo.Profile` names the terminal's client profile.
- **The agent row's terminal facts (herdr exit step 7b2, `cmd/busmon/hostfacts.go`).** Every 2 s
  busmon reads `{p}:events` (the whole stream at its start and after a gap of more than 500
  entries between two reads, else the newest 500) and the project's holders (List and Activity
  only), and puts on the agent's row: `blocked` (its latest blocked/unblocked event is a blocked
  one: the dispatcher saw its client's prompt; group 1, the page says on what), `draft` (its
  terminal that `agentbus attach` picks holds a typed, unsent line; the page says since when) and
  `bg work` (background work made the dispatcher skip an action less than 10 min ago on the
  broker's clock, the clock the events carry; the page quotes it). The events are a timeline: busmon
  keeps each agent's latest blocked/unblocked as it saw it, so `blocked` stays until the agent's own
  unblocked event, however many others follow; a busmon started after a `busmon --reset` trimmed the
  events sees none. Nothing shows while herdr hosts the agents. A failed events or clock read keeps
  the last facts; a holder that fails only loses the drafts.
- **busmon attach (herdr exit step 7b2, `cmd/busmon/termpreview.go`).** An agent's page (enter on
  the Agents panel) shows a read-only **Screen** section: the last 30 text lines of the agent's
  terminal on the project's holders that `agentbus attach` picks (the current build's holder first, its newest live one), read through `holder.Host` List and Screen every
  second while the page is on top (never under another page, never Submit), every line through
  `Preview` so no byte the program printed reaches busmon's terminal; no section while herdr hosts
  the agent, `not read: <why>` when the holder fails. `t` on the Agents panel or on the agent's page
  runs `agentbus --project <p> attach <agent>` through `tea.ExecProcess` (the `agentbus` beside
  busmon); detach (the prefix then `d`) returns to busmon, and a refusal (a bound or unverified
  prefix, no terminal) shows agentbus's last line in the status line. Spec 4.6's `enter`/`a` were
  taken (detail, silent agents): `t` instead.
- **The dispatcher on a terminal host (herdr exit step 9, `dispatch/hostruntime.go`,
  `dispatch/hostevents.go`).** `dispatch.HostRuntime` is a `Runtime` on `termhost.Host` judged by
  `agentstate`; **nothing runs it yet**: the services' dispatcher keeps herdr's `Runtime` until the
  cutover (step 10), and on herdr none of what follows happens. A pane is a `termhost.TermID`; the
  client comes from the launch profile (`Client`), never the screen; a screen is settled when the
  program wrote nothing for 800 ms (and nothing while it was read); `Focused` is a person active
  (a draft, a key within 3 s, or a non-observer viewer attached and not proven unfocused:
  `termhost.Activity.FocusedViewers`, from the holder's `focused_viewers`), so the wake waits as
  under herdr's focus rule ("pane focused"), never attempted; the identity is the host's child and
  its process tree. On a host
  the loop also: reports a **blocked** episode to master (enter: a waking directive `blocked: <agent>
  (<client>) since … — screen: "…"` after two settled looks of the `Blocked` signature in the
  observation pass; leave: `unblocked: <agent> after …`, `wake=no`; the escalation target itself
  blocked: a notice for the person), once per episode by `{p}:quota` marks `blocked:<agent>` /
  `unblocked:<agent>` (a restart inside a screen-only episode may send its enter again: the episode
  is in memory); tells the person when a line was pasted and **not seen** (`ErrNotLanded`: "wake
  line" or "/clear may be left unsent in <agent>'s input"); skips **auto-clear and pop-retire on
  background work** (`background work: process 'pytest'`; unknown counts as running, so Claude
  Code, whose subagent hooks are authoritative and not wired to the bus yet, is always skipped
  there: unless that wiring lands first, auto-clear and pop-retire pause for every Claude agent at
  the cutover); and writes `{p}:events` (`wake`, `wake-refused`, `wake-not-landed`, `blocked`,
  `unblocked`, `background-skip`) through `bus.FencedAppendEvent`, fenced by the dispatch lease.
- **`dispatch holder-behind`: no holder of the dispatcher's build runs, an older one does.**
  After an update restarts the dispatch service on a new build, the agents on an older build's
  holder are still read and woken. But a `pop`, a relaunch or a `reload` starts on the
  dispatcher's own build and fails. The state's detail names the builds that answer and which
  of them host an agent ("answers but hosts no agent" otherwise). `agentbus up <project>`
  installs and starts the missing holder beside the old one, without touching the agents.
  `waiting-holder` now means that no holder of the project answers (agent-screen-blocked §1).
- **holder drain reads the hook records (holder-drain-auto 1A).** The drain's runtime now reads
  each agent's hook record (`{p}:bgtasks:<agent>`, written by its Stop and SubagentStop hooks), as
  the dispatcher always did: one reader, `dispatch.HooksFrom`. A Claude Code agent whose last turn
  ended within the hour with nothing running no longer reads "background unknown: its hooks could
  not be read" in `holder drain`; one idle for longer still does, until the per-process record of
  step 1B. A record listing a running task or sub-agent skips the agent as running work.
- **One hook record per process, kept while it lives (holder-drain-auto 1B).** An agent's hook record
  moved from `{p}:bgtasks:<agent>` to `{p}:bgtasks:<agent>:<pid>-<start>`: a duplicate role process
  writes its own, and a reader reads only the process it judges. A local agent's record has no TTL;
  the dispatcher deletes the key of an ended process (its pid gone or reused) once a minute, fenced,
  and logs each deletion (`"op":"bgtasks-drop"`). It deletes the old per-agent keys the same way on
  its first pass. A relayed agent's record keeps a 7-day TTL. A record listing running work is not
  read after an hour, so a lost Stop never holds an agent; an empty one is read at any age, so an
  agent idle for hours no longer reads "background unknown" in `holder drain`. Each record now
  carries the hook's monotonic clock reading (`mono`) and its event's `session`. Until an agent's
  next Stop after the upgrade, it has no record under the new key and reads unknown, as before.
- **The holder records each terminal's last input (holder-drain-auto 1C).** A terminal's activity
  now carries the last time the holder wrote input to its program: a viewer's bytes (focus
  reports excepted), held bytes at their release, and both writes of a dispatcher submit, but
  never the emulator's answers to the program's own queries. It is stamped on the host's
  monotonic clock, for the drain's idle proof, and on the wall clock, for display. It lives in
  the holder's memory only: a restarted holder starts every terminal at none. An older holder
  does not report it, and its input reads unknown, not none. A failed clock read counts as input
  after any record.
- **Claude Code launches refuse turns from outside the terminal (holder-drain-auto 1D).** Every
  Claude Code launch's `--settings` now carries `"disableRemoteControl": true` and
  `"crossSessionInbound": "refuse"`, and its environment `CLAUDE_CODE_DISABLE_CRON=1` (set last,
  over any inherited value). So an agent takes no Remote Control session from claude.ai or the
  phone app, no cross-session message, and no session cron: `/loop` and scheduled tasks are off
  in agents. The launch also passes none of `--channels`, `--input-format`, `--sdk-url`. This is
  defence in depth for the drain's idle proof, which never rests on it (managed settings outrank
  `--settings`). It takes effect at each agent's next launch.
- **`holder drain --once` prints a table (holder-drain-ux).** A header names the build the agents move to
  and how many are on an older one; then one row per agent (agent, moved or skipped, why in
  plain words, what to do next), grouped by reason ("skipped: working (1)", "moved (2)"), and
  a last line. Two old terminals under one name are one row, the second noted on it: it holds no
  agent, is never moved, and stays until closed by hand; while its program lives, the agent stays too. `--json` prints the same report as one
  object (build, agents, a result per agent with its kind, reason and next action, exit,
  summary): busmon reads it, and the updater runs `holder drain --approved <ask> --json` and
  reads it, its log keeping the table. The first update to this release is run by the previous
  updater, which reads the drain's old lines: its report to master then lists no agent moved or
  left, while its exit code still decides; the next tick runs the new updater. An unknown background state says what was checked ("its
  process list could not be read") or "cannot inspect: its client reports none". A redis-server
  or valkey-server in an agent's tree still counts, named by the address its process title shows
  ("redis-server on /tmp/review-x/r.sock 2h, a test broker you can stop"): the holder reads that
  title only for those two programs, and only Redis's own form, never an argv.
- **The holder contains its screen emulator (holder hardening G1, part 1; spec §7.1).** Each terminal's
  x/vt emulator runs in its own goroutine (`holder/emu.go`, `emuLoop`) behind a 4 MiB queue. The read loop
  never waits on it: tail, viewers and `readSeq` move on. Its lock is `t.emu`; `t.mu` never runs it.
  - A full queue (a gap) or a recovered panic (`run`, with its lock released) latches the screen
    `invalid`.
  - No progress for 10 s with bytes waiting latches it `stuck`. That goroutine is abandoned, and no
    second one starts.
  - A read while the emulator is behind, past 200 ms, is `lagging` (not latched).
  - Screen, settle (submit) and a viewer's paint use the emulator only when caught up (`view`,
    `paint`, `parsedSeq == readSeq` under its lock).
  - `TermInfo.Screen` / `ActivityInfo.Screen` say the state, `ScreenGen` is raised on a latch, and
    `ScreenReq` refuses anything but ok with code `screen` (`termhost.ErrScreenUntrusted`). The
    dispatcher then reads an inspection error and waits: no wake, `/clear` or submit.
  - Nothing restores `ok` in place: the terminal is replaced (reload).
  - The read loop finds DA1, DA2 and DSR 5 queries in every chunk:
    - while the screen is trusted, each static answer stays pending until its reply is observed in
      what the emulator gave (in order; a Replies panic latches first; a latch during an answer pass leaves the
      pending answers to that pass, which retires what it saw and owes the rest, so no query is
      answered twice; a pass hung on a latched screen is abandoned by the watch; one pass at a time (`ansMu`),
      which rechecks the latch and marks itself under `t.mu` after taking the emulator's lock, and
      owes what is pending on a `Replies` panic even if already latched, reviewer-codex);
    - a latch writes the pending ones once (a query in the hang window before the stuck latch, or
      dropped by a gap: foureyes);
    - once latched, it answers at once, with x/vt's own strings, never a cursor position.
  - An untrusted screen's viewer is painted a notice (replace it with `agentbus reload` once the agent
    is idle), then the live output.
  - Part 2 brings health `holder` on invalid/stuck and `agentbus reload --replace-broken`.
  - `go test -race ./holder` passes. `./screen` fails on x/vt's known `Emulator.Close`/`Read` race,
    on dev too; the holder never calls `Close`, so the emulator goroutine is not in that path.
- **A dead holder is the person's (holder hardening H3).** Health `holder`'s fail goes to For you with
  `agentbus --project <p> service start holder`, and the desktop is rung once per episode through
  `FencedNotifyOnceForPerson`, mark `holder-down` holding the fail's since (Redis time; an unknown
  pass keeps it, ok or warn deletes it), so a restarted dispatcher does not ring twice; the
  notifier's fail line covers it (prefix `Holder down: `, never a second line). Its handler is
  master, not sentinel, who died with the holder. The warn `holder_restarted` stays in hand and,
  while `dispatch.self_repair` is on, says how many agents wait and when the last comes back at
  self-repair's pace (`selfrepair.ProjectPause`, one relaunch per pause, master first).
- **Before a release, run the holder's live check: `agentbus check holder-restart`** (or
  `scripts/holder-live-check.sh`). It brings up a disposable project of its own (`lc` + 6 hex:
  master and coder, never your team), kills its holder with SIGKILL, and times the restart, the
  relaunches (master first, one every 2 minutes, each on its session), the wakes and health
  `holder`; then it removes the project, also on a failure or Ctrl-C (`--keep` leaves it). About
  six minutes a round. `--clients fake` (the default) runs `agentbus fake-client` as `claude`, no
  quota; `--clients real` runs Claude Code, once its folder
  (`$XDG_STATE_HOME/agentbus/.livecheck/work`) is trusted: `cd` there, run `claude`, accept, quit.
  On a real machine its relaunches pass only with the holder's terminal numbering kept across a
  restart (step 1a). The soak run waits for its criterion (holder hardening spec §5).
- **Holder socket name, bounded (P0-2 B, `holder/rundir.go`).** A holder now listens at
  `<rundir>/agentbus/<project>/h-<id>.sock`, where `id` is the first 16 hex digits of its build
  key's sha256: 23 bytes whatever the key, so a dirty build's long key and a 32-byte project fit
  under `/run/user/<uid>`. Before listening, it writes `h-<id>.key` beside the socket (0600, the key
  in full), and its shutdown removes both. Every reader goes through `holder.ProjectSockets` or
  `SocketFor` and takes both names: the host's socket list and its calls, holder health
  (draining, leftovers), `attach`, busmon's projects page. A holder of an older build keeps its
  `holder-<key>.sock` after an upgrade and is still found, reached and drained. A new-format
  socket whose key file is missing, not a regular file, or names another key is ignored.
- **Holder socket path, per OS (P0-2, `holder/rundir.go`).** The holder's socket path limit is
  this OS's `sun_path` less its NUL: 107 bytes on Linux, 103 on macOS (and on any other OS). It was
  macOS's 103 everywhere, so on Linux a dirty build's long key (a 105-byte path) was refused: the
  holder never listened and the dispatcher waited for it. `agentbus up` now checks the path before
  it starts anything (`holder.SocketPathFits`, which creates nothing). A path too long for this OS
  refuses up with the path and the fix (a shorter `XDG_RUNTIME_DIR` or `TMPDIR`): `nothing
  started`. A socket name of bounded length, whatever the build key, is the next step.
- **A restarted holder numbers its terminals on (holder hardening, found by the endurance test).** Each holder
  process numbered its terminals from `t1`, so after a crash, a restart or a reboot the relaunched master
  got `<key>/t1` again, the dead master's pane: self-repair's proof ("a new process in a new pane",
  `replaced`) refused it for 60 s and every relaunch after a holder crash was escalated as failed. The
  holder now records its last number in `holder.Config.TermsFile`, `<state>/<project>/holder.<key>.terms`
  (`holderTermsFile`, set by `holderConfig`), and numbers on from it; an unreadable record numbers from
  `t1`, a failed write is ignored (the process still numbers on). One small file per build is left
  behind by `service gc`. `TestHolderRestartEndToEnd` (release gate) pins the recovery: crash, the
  same socket served again, `holder_restarted` naming both agents, both resumed master first and
  proved, woken again, `ok`; then a holder that never returns fails in For you.
- **Host commands from an agent's terminal reach the dispatch service (host-relay-timeout, 2026-11-16).** Since herdr
  exit 10b, `pop`, `reload`, `retire`, `swap`, `suspend`, `resume` and `holder drain` run inside an agent's terminal
  are relayed to the dispatcher, but only the foreground `agentbus dispatch` turned the relay on: the dispatch
  service (`service run dispatch`) never read a host directive, so each one ended `the dispatcher did not answer
  within 5 s ... Nothing was done` (seen with `reload sentinel` and `pop coder2` from master, on both the old and the
  new build). The service's dispatcher now runs the same relay (`serviceDispatchConfig`, `hostOpsConfig`). It takes
  effect when the dispatch service restarts on the new build.
- **The person is never an agent.** `agentbus ask <agent>` and `agentbus status <agent>` name the
  agent that asks or declares, never the person the questions go to. From another agent's terminal,
  the person's recorded name (`identity.as`) is refused for both, before any broker call (an
  agent of that name, the person's own shell and `ask --withdraw` still pass). `agentbus ask
  <person>` run in master's terminal once wrote the person into `{p}:agents` with master's terminal.
  busmon then listed them under Agents, and the dispatcher woke and escalated them. An entry under
  the person's `identity.as` is no agent, whatever terminal it names (person-never-agent): one
  written before that guard from an old holder's terminal no agent shares now once made the
  dispatcher escalate "pane gone" for every report to the person. The dispatcher skips it (it
  reads `identity.as` at start), busmon drops it, and `agentbus agents` leaves it out of the list
  (`agentbus agents <person>` still shows it). A human sender still in the capped cmd stream is
  skipped when its entry borrows another agent's terminal. A leftover entry is removed with
  `agentbus agents forget <person>` (`--force` if its status is recent), or busmon's d.
- **F6 sets an idea's state with one key** (ideas-triage part 2, the person's feedback): on the Ideas list and an idea's page, `y` decided, `l` later, `d` doing, `x` dropped, at once and as the person (the same refusals as the `s` picker, which stays), and `u` undoes this busmon's last change once (a compare-and-set from the state it set). There, `y` is no longer copy: `Y` copies the whole idea (title and text); every other page keeps `y` = copy, and `l` stays the Services page's log. Copy and the log are now page-offered keys (`pageOffers`), so no binding shadows another.
- **Ideas have a fifth state, `later`** (ideas-triage): kept for another time, neither decided nor dropped, between doing and dropped in the order of life (`agentbus idea set <id> later`, F6's picker and tab filter). Each F6 row now says its state in the state's colour, and an idea's text wraps to the page instead of being cut. An older busmon or agentbus lists a `later` idea under no section and refuses `later` as a state: update both on every host that triages.
- **A person named `anonymous` is nobody too (identity-anonymous-human, 2026-11-17).** With `AGENT_BUS_AGENT` unset,
  `AGENT_BUS_HUMAN=anonymous` or `[identity] as = "anonymous"` in config.toml no longer passes as the person's
  identity: a write from the shell is refused with the fix, as with no identity at all (reviewer-codex on #571).
- **busmon's header services carry icons and hover labels; the Agents footer line is gone**
  (busmon-kanban step 2; ui-state-line): with `display.icons = "nerd"` bus, health, dispatch and missions show
  a Nerd Font icon beside their name (`agent-font` uses ⇄ ♥ ⇉ ⚑; `off` none), the first thing to go for room. A
  running change reads `Missions tests 12/40` in the header instead of under the Agents table. Resting the pointer on a
  service, or clicking it, shows a one-line label of fixed words and the state word (gone on a key, a
  move off, or after 4 s); clicking health still opens F5. busmon now asks the terminal for every
  pointer motion; outside the idle view a motion is not input, so a resting pointer no longer holds
  off the idle view or Activity's follow resume. F1 lists the icons.
- **busmon's hover labels reach the gauges and the Agents flags** (busmon-kanban §7.2, step 2b): a pointer
  resting on a gauge's provider icon (`display.icons` nerd or agent-font, wide header) says that provider's
  quota state (`claude — usage quota of its accounts (busiest window 62% used)`, `held until 15:44`, `not
  measured yet`); on an agent's flags cell it says what each flag drawn there means (`held: its provider's
  quota is held, no wake · code-intel ✗: its code index is not working`). Fixed words only: a fallback
  profile, a lost agent's reason or a wake state the bus holds never reach a label. A click shows the same
  label (and still selects the agent); it goes on a move off, a key, or after 4 s, and never shows under a window.
- **busmon's "waits for you" count is the Board's one count** (busmon-kanban step 3; since `ux-b1.md` every entry, no longer every card): the header
  strip (decide + merge), the idle view's count and the projects page's "for you" now count the same
  thing; a card is placed from its task's records (Blocked > Merge > Review > In progress). A merge
  counts only when your `m` may do it; an approved merge still amber (CI, state) is the Merge column's
  and no longer in the strip. The stall-guard items are the alert line's, not counted. Stale, body
  lost, a review held past 24 h and an unclosed review are marks on a card, never a column of their
  own. Tab 1 still draws Now: the Board's renderer is step 4.
- **busmon's tab 1 is the Board** (busmon-kanban step 4): one card per task in the column of its
  stage, drawn In progress · Review · Merge · Blocked (`d` adds Done), a card's warning a
  `⚠` mark on it, never a column. Now's sections and its Flow line are gone:
  the column headers carry the counts. `←` `→` and `h` `l` move
  between the Board's columns that hold a card, over the empty ones (they still switch tabs on Plan and Activity; tabs stay on `1-3`),
  `↑` `↓` between cards, `enter` opens a card's drawer under the board (on a group card or a
  `› N queued` line it unfolds, as `space` does), `w` writes to the card's owner (an unclosed review's
  "close it if merged, else challenge a reviewer" written in, or the nudge of a marked or
  blocked card); nothing is sent until you send. A column needs 36 cells: below the four, the Board
  shows as many as fit and names the others in a `‹ … ›` strip beside the tabs, and the Agents panel
  folds to its one summary line (enter on it or a click unfolds it until the next resize). `f warn`
  (or `f ⚠`) keeps the marked cards only. `T`, `R` and `F2` are unchanged in this step.
- **busmon's Triage view is gone** (busmon-kanban step 5): `T` and `/triage` walk the Board's
  For you line (`ux-b1.md`) instead of opening a summary page. `n` `p`
  on an ask page and `u` on the summary went with the walk. `Tab` cycles the frames Agents › Board ›
  Plan › Activity › Agents at every width (the Plan's Releases column after the Plan while it is
  shown), `shift-Tab` back; `1-3` still jump straight to a tab.
- **busmon's card drawer says enough that `v` is not needed** (busmon-kanban PR2): a Board
  card's detail is at most ten lines (since `uxB2`, `enter` opens the card's window). The rule shows the card's age. Under it come, in order:
  what the card needs from you (an ask's open question, or a waiting agent's words); its last
  message in full (its thread's newest entry, else the waiting agent's report); its linked PRs
  (number, title, CI, approvals); and its plan's done and remaining (over the task's group, else
  the whole plan, with the next task). A message longer than the drawer ends with
  "… N more lines: v reads it". Older thread entries no longer show in the drawer; `v` still opens
  the full page.
- busmon's Requests view is gone (busmon-kanban PR4): `F2`, `r` and `/requests` no longer open the Board with the filter all, and the palette has no `/requests`. Every open thread, those between agents too, stays one filter away: `f`, type `all`, enter (F1's `f` line says so). The chat window that replaces it is a later step.
- **busmon's settings page chooses `person.language` from a list** (language-picker): Enter on "Your language" opens the ISO 639-1 table under the row, each entry its code, its own name and its English name (`fr  Français (French)`), the current value under the cursor; typing filters with the command palette's ranking (`fr`, `fran` and `french` all find it), and only a list entry can be written. `agentbus config set` and a hand edit of config.toml are still judged by the key's own rule (refused, or `invalid` and `en`). Any setting given `Options` in `config/keys.go` gets the same list.
- **The person's follow-up does not wait for the 60 s wake window (latency-1).** One prompt per agent per
  60 s still holds, except for an entry with `human=yes` once the agent has drained since its last wake: it
  is reserved on the next pass, one early wake per drain. The wake record's `drained` field keeps that fact
  when a later pass moves the progress marks (a cleared queue, a message held during a turn). `ReserveWake`
  is unchanged: `Decide` sets `Early`, and the loop asks it for the age it read instead of 60 s, so
  the lease, a pause and a newer wake still refuse. `human` proves nothing: a forged one gains that one
  earlier wake per drain.
- **A machine keeps the files of one life of a project's name** (project-admin design §2.2 to §2.4, `internal/life`).
  The broker names the life, `{p}:project-id`, and this putting of it on a broker, `{p}:project-copy`; the machine's mark,
  `<state>/agentbus/<p>/life`, says which it serves. `up`, `start`, `resume`, `init`, `pop`, `reload`, `swap`, `restore`, the
  services and busmon's delete compare the two (`life.Here.Look`) before they start or move anything:
  - **the same life**: they go on. A life restored on another broker is the same one; its earlier copies stay in the mark.
  - **nothing here**: `up`, `start`, `resume`, `init` take the machine, and set files of unknown origin apart in
    `past/unknown-<time>/`; `pop`, `reload` and `swap` say `agentbus up <p>` first.
  - **another life**: refused, nothing done, `agentbus -p <p> past close <id>` named. A service stops for good, with exit 0;
    `agentbus health` says why.
  - **the broker cannot say**: refused. A service exits 1, so its manager tries again.
  - **A delete closes the life here**: its files go to `past/<id>/`, 0700, and `life.json` there lists the steps done; a stopped
    close goes on at the next one. From a machine that never served the life, only the keys go. While the mark holds an earlier
    copy nothing is erased, and the template, settings and backups stay.
  - **`agentbus past`** lists what earlier lives left on this machine; **`past close <id>`** ends one that was deleted elsewhere. It is
    the person's, who types the project's name; it needs a broker that answers, any one, to tell who asks. With `--url` that broker is asked about the life; the
    environment's still says who calls, so it must answer too. `roles.toml` denies
    `past`, and `past close` after a global option; the command refuses an agent whatever the spelling,
    and whatever runs under a holder of this host, whichever broker `REDIS_URL` names.
  - **The update**: `service restart` of the new build writes the first mark, from the broker of the unit's own settings. A machine
    that was off at the update needs one `agentbus up <p>`.
  - No new project may be named `logs`, `updates`, `codex-rules` or `reviewer-auth`, and no mission change `history`, `past`, `life`, `marks-dispatch` or `marks-missions`: those
    folders are Agent Bus's. A project that has one of the four names all the same keeps its run files where they are when its
    life closes: that folder holds every project's files, so only what bears its id or its name exactly moves.
- **busmon's light theme paints its own background** (white) on every cell, so `display.theme = light` reads on a dark terminal too; dark keeps the terminal's background, and 16-colour or `NO_COLOR` never paint. Each role keeps a minimum contrast in both themes (4.5:1 for text and muted, 3:1 for the rest but frame lines; `theme_contrast_test.go`): Dim, the dark inactive tab and xiaomi's light colour were raised to meet it.
- **Login expiry, part 1: the reader and the identity (login-updates r9 §3.1-3.3, `loginexpiry/`).**
  No behaviour changes yet (part 2 runs the check). `loginexpiry.ReadFile` reads one field,
  `claudeAiOauth.refreshTokenExpiresAt` (Unix ms), from `<config dir>/.credentials.json`:
  - the path must be absolute and clean;
  - the file is checked with `Lstat`: a regular file, owned by this user, at most 64 KiB, and the
    same file once opened;
  - it is decoded into a struct holding only that field;
  - a value before 2020 or more than two years ahead is `not a time`, never an expired login.
  What leaves the reader is a time and a reason from one closed set (`invalid path`, `no file`,
  `not a regular file`, `not owned`, `unreadable`, `too large`, `no field`, `not a number`,
  `not a time`, `keychain entry not verified`, `keychain: exit <n>`). No token, other field, byte or
  decoder error is ever wrapped, logged or returned.
  On macOS the reader is `security find-generic-password -s "Claude Code-credentials" -w` (read
  only); it answers `keychain entry not verified` and runs nothing until the service name is
  verified on a Mac.
  An agent's `CLAUDE_CONFIG_DIR` is published with its status and its `bind`, and kept in the
  `claude_config_dir` snapshot field only with a proof, like `client_fp`; `/proc/<pid>/environ` is
  never read. The Claude profile declares `[login] source = "claude-credentials"`; no other client
  does.
- **Login expiry, part 2: the check and the warning (login-updates r9 §3.4-3.5,
  `dispatch/loginexpiry.go`).** The dispatcher reads each Claude Code agent's expiry with
  `loginexpiry.Read`, from the agent's own `claude_config_dir` (`~/.claude` when unset): once an
  hour, once a minute for a directory whose login has expired, and once per pass for agents
  sharing a directory. Only clients whose profile declares `[login] source` are read (Claude Code).
  Per agent: `ok`, `warn` (within `dispatch.login_expiry_warn`, default `72h`; `0` turns warnings
  off), `fail` (passed) or `unknown` with the reader's reason. A `warn` tells the person once per
  agent and expiry (`login-expiry:<agent>`, episode the expiry in ms):
  `coder's Claude login expires Thu 15:40 (2 days): run /login in its pane.` The new `login-expiry`
  health check (every 5 minutes) reports the loop's last results, worst first, and reads no file;
  it never notifies the person. An expired login holds its agent (part 3, `login-expiry-3a.md`).
- **Login expiry, part 3a: an expired login holds its agent (login-updates r9 §3.6,
  `dispatch/loginhold.go`).** On `fail` the dispatcher writes `hold-login:<agent>` in `{p}:quota`
  (fenced, its value the expiry in ms). While that field exists the agent gets no wake. One agent
  is held, not the provider, so other Claude agents keep working.
  - **What it had:** an agent with work (an accepted task, or `working`) gets a `{p}:held` record:
    provider `login`, since, tasks, branches, last report. This is run-budget §4's record, built
    here first.
  - **Notices, once per expiry:** the person (`login-expired:<agent>`):
    `coder's Claude login expired Thu 15:40: run /login in its pane. Its work is held (master told).`
    Master (`run-held:<agent>`): `coder is held (Claude login expired Thu 15:40, released after
    /login): accepted wiki-3 (feat/wiki-3). Reassign it, or wait.` Master's own expiry sends no
    directive, and the person's notice names master.
  - **Release:** the next read after /login (within a minute) finds a later expiry still ahead.
    The agent gets `Your Claude login is renewed. Work interrupted by it: …`, then its `{p}:held`
    field and its hold field are deleted, the hold field last. The same expiry, an older one, or an
    `unknown` read keeps the hold. An agent swapped to a client with no login expiry is released
    once the swap is over, with no resume message (the swap resumes it). `retire --forget` deletes both.
  - **Readers:** `bus.HeldReason(marks, agent, provider)` (`quota`, `login` or `""`) is read by:
    the dispatcher's wake skip, its clear and its pop-end judgement; `CannotAct`, whose reason now
    reads `master is held: its Claude login expired`; and team-stall (`t1 (coder, login held)`),
    quiet-agent, idle-implementer and idle-master (`held: its login expired`).
  - **busmon:** shows `coder: Claude login expired Thu 15:40, held` under the Accounts cards and in
    the agent's detail.
  - **Self-repair and pop facts (part 3b):** self-repair holds a login-held agent (hold kind
    `login`, "its Claude login expired: /login in its pane releases it") and never relaunches it, since
    a new process would hit the same expired login. `ReadPopFacts` gives `LoginHeld`, so a login-held
    pop is never judged done ("its login expired (held)").
- **An expired Claude Code login is told to the person (login-updates 2.1/2.4, `quota/claudeauth.go`,
  `dispatch/loginnotice.go`).** The dispatch service reads Claude's transcripts (`CLAUDE_CONFIG_DIR`,
  else `~/.claude`; `projects/*/*.jsonl` touched in the last 6 h, 256 KiB tails), at most once a
  minute: the newest entry the client wrote for an auth failure (`isApiErrorMessage`, `error:
  "authentication_failed"`, model `<synthetic>`, all client-set) with no served answer newer in any
  session means expired; a `/login` in any session clears it. One notice for the person (`for=person`,
  mark `login-expired:claude-code`, episode the host's local date of Redis `TIME`): at most one a day
  per project, sent even while paused, naming no agent (the login is the account's). Nothing else
  changes: no hold, no retry, nothing typed; an expired agent still costs one failed turn per wake.
  No credential file is read. Codex, Grok and agy (screen fixtures) and Claude's pre-expiry banner
  are later slices.
- **busmon says when a newer Codex is published (login-updates 4, `cmd/busmon/codexrelease.go`).**
  Beside the release check, under the same switch (`updates.check`, `AGENT_BUS_NO_UPDATE_CHECK=1`):
  the installed version is the oldest `client_fp` label among the project's Codex agents (no Codex
  agent, or no label: no request); the published one is `version` from
  `https://registry.npmjs.org/@openai/codex/latest`, asked at most once a day (cache
  `${XDG_CACHE_HOME:-~/.cache}/agentbus/client-codex.json`, on macOS `~/Library/Caches/agentbus/`,
  3 s, a 1 MiB answer at most, silent offline and cached for the day; only a plain version
  `N.N.N[-pre]` is kept or shown, from the registry, the cache or an agent's label), re-judged every hour in the background, never on the UI path. Newer: the header shows
  the whole line, `codex <new> available (installed <old>): npm install -g @openai/codex@latest`,
  after the release item and the first to go when space is short, and About's THIS BUILD a
  `codex` row with the command as its note. Nothing installs it; after the person does, the client
  fingerprint flow reloads the Codex agents. No line for Grok and agy (no version endpoint) or Claude
  Code (it updates itself).
- **Master answers the person as an assistant, not a relay** (`roles/master.md`, after "Answer a person on
  the bus"; the person's approved text, 2026-12-27). The answer comes first, in plain words, then its
  advice with the reason and the cost of the other choice; after an absence, one brief of what waits,
  what changed and what went wrong. Commit, gate and message ids stay out unless asked; PR numbers and
  the closing sources line stay. An ask's id goes in that line: it alone lets busmon match a
  report to the ask (`targets.named`). Advice is never consent. A running master follows it once relaunched.
- **`agentbus checkback <duration> "<what>"` (master-idle §4, part B).** An agent with work in flight off the bus
  (a test run, a build) says when to look again: one field per agent in `{p}:checkback` (a runtime kind), `{due_ms,
  what, set_id, count, first_set_id, norm}` written by a script on Redis `TIME` (`due_ms` = `TIME` + the duration,
  1m to 7 days). The same `what` again (trimmed, case folded: `norm`) adds one to `count` and keeps `first_set_id`;
  another `what`, or `--clear` then a new one, starts at 1. Plain one-line text (`health.SafeText`, no control
  character), at most 200 runes. An agent's write, no lease (as `status`); the identity guard checks set and
  `--clear`, the bare list (`agentbus checkback`, soonest due first, "due 3m ago" once past) is a read. It never
  expires by itself; `ForgetAgent` and `retire --forget`'s fenced script delete it. master's role and skill gain
  the rule: never end a turn with work in flight unless a tracked background task or a check-back covers it. The
  stall guard reading it (idle-master, and the person told about repeated postponements) is part C.
- **What master has not delivered is judged by git alone (master-idle §3.1, part A).** Each merge-queue pass
  (forge and `none` modes, the `gh` path too) reads origin's tips (`RemoteTips`), fetches the base, and writes
  `undelivered` in `{p}:mergequeue`: the approved deciding heads within 72 h that are no tip on origin, not
  dropped, whose plan task is not done, and that `mergequeue.Delivery` does not find in the base. Its test, per
  head, cheapest first: `InBase`; the branch's zero-context patch-id (`git diff -U0 <fork> <head> | git patch-id
  --stable`) among the base's (a squash); every non-merge commit's among them (a rebase-merge, only for a head
  with no merge commit in `<fork>..<head>`). The base's patch-ids are those of the non-merge commits since the
  judged forks, read once per pass; `Delivery` caches them by SHA across passes (a restart recomputes) and drops
  what left every range. Every diff runs `-U0 --no-ext-diff --no-textconv --no-renames` (and `show
  --no-show-signature`): no driver of the repository's config runs. Accepted risk (the person): a one-commit
  head whose `-U0` change equals an unrelated base commit's (the same version bump) reads delivered. A failed
  read fails the pass (the last list kept). `forge.None` (new): `auto` resolves an origin on an unknown host to
  it (was local); `deliver` pushes and prints no page. `agentbus merge-queue drop <head> "<reason>"` (only a
  `delivers` role or the person; a short SHA resolved against the approved heads, ambiguous refused) writes
  `{p}:mergequeue:dropped` (a record kind, `{reason, by, at}` from Redis `TIME`), `undrop` deletes it, the pass
  prunes drops past 72 h in its fenced write; `merge-queue` prints the undelivered and the dropped heads. The
  identity guard checks `drop`/`undrop` (no longer read-only).
- **`idle-master`, the stall guard for master with work in hand (master-idle §2-§5, part C).** A health check
  (every minute, `Handler: master`, never a fail) judging the escalation target: idle, `done` or its `waiting`
  answered (`WaitAnswered`) for `dispatch.master_idle_after` (15m, `0` off: `unknown`, `off`), a fresh observation
  not busy (unseen: `unknown`), no wakeable message (`Obligation(...).Wakes()`: the dispatcher's own wake covers
  it), not paused, its provider not held, and something in hand: the merge queue's `undelivered` heads (a pass
  older than three passes, or none, makes that source `unknown`: named beside other items, `unknown` alone), the
  requests addressed to it (board entries with a request, `requested` or `accepted`; a claimed task is not), its
  check-back once due. An open `waiting` is the person's turn (`ok`). The hook (`idle-master` joined the StallWake ids in `dispatch/health.go`) wakes master
  once per episode (8 bytes of SHA-256 of the sorted item keys `head:`/`req:`/`cb:`) through
  `bus.FencedCmdOnceAt`: mark `stall-master` and `stall-master:at` (the entry's id, Redis time) written with the
  entry in one change, so the cmd stream's cap or `busmon --reset` never loses the wake's time. Same episode, the
  wake at least `master_idle_after` old: one notice for the person (`stall-master-person`); the `:at` missing:
  none, the detail says `wake time unknown`; master cannot act (`dispatch.CannotAct`): the notice at once, no
  wake. On any pass, master's check-back set on the same `what` more than `dispatch.checkback_max` (3, `0`
  never) times is one notice (`checkback-person`, episode master + `what` + `first_set_id`).
- **`agentbus mem new` warns of a note with a similar title** (the person's brief §6): before it creates the note, it compares the new title's words with every existing note's title under `docs/memory` (decisions, lessons, open questions, journal: the first `# ` heading, else the file name) and lists each note sharing two words, or one when either title has only one; case, punctuation, a plural s, short and common words do not count. It is a warning on stderr: the note is still created, exit 0, so update or supersede the old note and remove the new one when it is a duplicate. A note it cannot read is named too, its likeness unknown.
- **Memory notices are about the holder unit, not an agent** (memory-alert-noise): an agent over its
  share of the unit's cap is only busmon's amber `mem` cell, since the share is no kernel limit.
  Master is told, wake=no, once per episode when the unit's total use reaches `limits.warn_at` of
  the unit's cap, naming its largest agent. Master is woken only when the unit stays at 90 % of its
  cap for 2 minutes. An episode ends after 5 minutes 10 points below its threshold, and none
  repeats within 30 minutes, so a capped test run no longer re-alerts on every pass. The dispatcher
  removes the old per-agent `memory:<agent>` marks it finds. `holder-memory` health is unchanged.
- **A delivered PR is a For you row within seconds, and only once both reviewers approved it.**
  `agentbus deliver` refuses a head that two reviewers did not approve (`--single-approval <reason>`
  in an emergency: the reason goes in the request's body and on the bus). After a delivery it marks
  the merge queue due (`{p}:mergequeue:due`, the broker's time). The dispatcher reads the mark every
  5 s and passes at once, the 5-minute pass staying the fallback, so the PR is a row in For you
  before the person can merge it. The queue's base is the project's, as deliver's (the template's
  `[delivery] base`, else `delivery.base`). The reminder popup (`waiting.popup_after`, Shift+C)
  lists merges with the other decisions; 0 turns it off.
- **busmon's merge popup no longer lags a merge by minutes** (merge-popup-stale). The popup lists the dispatcher's last pass, which reads GitHub's open PRs every 5 minutes, and a merge marks nothing due, so a PR you merged stayed listed until then (a squash merge too: the pass judges by the open list, not by the head's ancestry). Now, while the popup is open on a merge row or a merge page is shown, busmon marks the queue due at most every 30 s, the pass runs within seconds, and a merged PR leaves at busmon's next read. The popup's bottom border says `merge queue checked 12s ago`, with the failure when the last check failed. A PR still listed after you merged it takes `x merged` then `y`: the row leaves at once, your statement is recorded for a day (`{p}:mergequeue:said`, person-only under the ACL) with an audit line (`merge-said`), and the queue is marked due. A wrong statement hides that PR's head for a day; a new push (another head) shows it again. busmon still runs no git or gh.
- **`agentbus merge-queue` prints sections with aligned columns (the person's idea i30).**
  - **The sections:**
    - Ready to push: each PR's `#<n>`, subject, head, approvers, CI, and its one conflict state
      (`clean`, `conflict: <files>`, `unknown: <why>`), checked against the base the footer names;
    - Approved not pushed;
    - Superseded, awaiting a new head: open PRs approved only at an older head (merge-ready 1b's
      rows, `stale`, `rewritten` or `older: … (<why>)`, with the head approved and its
      approvers), then heads dropped as superseded in the last 24 h. Such a PR is never under
      Ready to push.
  - **The dropped heads** are one line, `dropped: N (X merged, Y superseded)`.
    `--dropped [--since 24h]` lists them.
  - **URLs** only with `--urls`; `--json` always has them.
  - **An unknown queue** (an unreadable record, a failed pass, not computed yet) is a `warning:`
    line, exit 0. `--strict` makes it exit 2, as every unknown did before. It exits 64 only when
    no section lists a row (ready, blocked, approved not pushed, an older approval, a recent
    superseded head); the dropped line alone does not count. `--dropped` exits 64
    when it lists none, and an unreadable list is a warning, never "none".
  - **`--json`** is the record as before, plus `warning`, `dropped_summary`, `superseded` and,
    with `--dropped`, `dropped_list`.
  - **Gone from the text:** the `conflict check:` line (each row says its own why) and the
    `approved but conflicting` line (those PRs are rows, `conflict: <files>`).
- **The merge queue stores a merge-ready verdict per row (merge-ready step 1a, spec
  2026-11-29-merge-ready-design.md §3, §4).**
  - **Where:** each item of `{p}:mergequeue` now carries its CI state (`green`, `red`, `unread`
    with a why, `none`), its conflict state (`clean` only on git's word this pass, `conflict`,
    `unknown` with a why), and the verdict: `ready`, `mergeable` and the amber `reasons`.
  - **Blocked rows:** a new `blocked` field holds the conflicting approved PRs as amber rows.
    `items` and `conflicting` are unchanged.
  - **Who computes it:** the dispatcher's pass, once, after the CI loop. A CI loop that failed
    this pass turns a green row into `CI not read`.
  - **Not shown yet:** busmon shows none of it until step 2. `agentbus merge-queue` prints the
    record as before.
- **An open PR approved only at an older head is now an amber row (merge-ready step 1b, the
  person's Q3).**
  - **The link:** its request on the board, by the PR's branch **and** the approval's subject
    (the task, or `pr-<task>`), never the branch alone.
  - **The row:** it goes to `{p}:mergequeue`'s `blocked` field, with these states:
    - `stale`: the approved head is an ancestor of the PR's, or master dropped it as
      superseded (`agentbus merge-queue drop <head> superseded`);
    - `rewritten`: it is not an ancestor;
    - `older`: git could not say.

    It names the approved head and its reviewers. Never mergeable: a fresh review of the
    current head is what it waits for.
  - **What the pass does:** it may fetch a PR's branch, objects only and no ref written, to
    judge it.
  - **Not shown yet:** busmon shows these rows from step 2.
- **busmon's merge rows show the pass's verdict (merge-ready step 2).**
  - **The popup:** each merge row is `PR <n>  ● ready  <age>` or `PR <n>  ▲ <first reason>  <age>`,
    then its title on at most two lines, the second cut with `…`. Merge rows sort ready first, then
    oldest, in their own slots. Every popup row is now 4 lines high.
  - **The merge detail:** the first line is the verdict, `● Ready to merge` or
    `▲ Not ready: <reason>; <reason>`. The reviewers' lines wrap at the pane's width and are never
    cut.
  - **Blocked rows** (a conflicting PR, a PR approved only at an older head) are merge rows too,
    amber, with their own detail page. `agentbus summary` counts and names them among the merges.
  - The `m` and `p` keys come with step 3.
- **The person merges from busmon with a yes that master checks once (merge-ready step 3).**
  - **`m`** on a merge row (the popup, or the merge page): on a row that is not mergeable the footer
    says `m: not ready — <first reason>` and nothing opens. On a mergeable row a confirm asks
    `Merge PR <n> (<head12>)?`, answered with `y` or a click (ui-merge-y); an amber row on `CI not read` alone states that reason
    first. The answer writes the yes's proof, `{p}:mergeyes:pr<n>-<nonce>` (the head, the broker's time,
    a day's life; under the broker ACL only busmon and admin may write it), then one typed reply
    to master, ref `merge:<n>:<16 hex nonce>`, qid the full head (`bus.TypedMergeApproval`). A
    reply alone, which any agent can append to the cmd stream, approves nothing. busmon refuses `m`
    in an agent's environment (`AGENT_BUS_AGENT`, a registered agent among its ancestors, an
    ancestry it cannot read) when it opens and again before it writes.
    `TestOnlyBusmonWritesMergeApprovals` holds the writer to `cmd/busmon/`.
  - **Only with the broker ACL enforced.** With `broker.acl` off every client can write every
    key, the proof included, so both the write and the check refuse unless the broker says
    otherwise (`bus.MergeACLEnforced`): the connection is an ACL user, not `default`, and the
    `default` user cannot log in with no password nor with any password the host knows
    (the connection's own and its broker URL's, `REDIS_URL`'s whatever user it names,
    `REDIS_PASSWORD`, `redis.env`, each ACL user's file).
    A probe that cannot tell refuses. On this default-off setup busmon's `m` says so and writes
    nothing; the person merges in their own shell, or turns the ACL on (`./setup.sh acl on`).
  - **`agentbus merge approved <pr> <head> <ref>`** is master's check before a merge, refused to
    any other caller. It passes once: busmon's proof and the typed reply at that ref and head,
    at most `merge.approval_max` old (30m, the person's, at most 24h), the merge queue current (its
    last pass succeeded and is at most 10 minutes old) and listing the PR mergeable at that head.
    The yes is then consumed in `{p}:merge:used` (a record, master's alone under the ACL). Exit 1 says
    why; nothing is consumed then, except an expired yes. The write, the use and the expiry are
    audit lines (`merge-approval`).
  - **`p`** picks `conflict`, `CI red`, `request changes` or `other`, then opens the compose window
    prefilled `[problem: <kind>] PR <n> (<head>): `. `request changes` and `CI red` go to the PR's
    author (its branch's request owner), with master's copy as a note that wakes nobody; the others
    go to master. During a triage walk `p` stays the previous item. On a merge page the footer
    shows `m merge` and `p problem` in place of the `Y copy checks` and `n p` hints; both keys still
    work.
- **Dropping a head from the merge queue is master's (broker-hardening step 4, ACL answer e).**
  - `agentbus merge-queue drop` and `undrop` refuse any agent but master, even docs, which
    delivers. docs asks master instead.
  - Master and the person then pass deliver's own check, as before.
  - **Where the barrier is:** the broker's ACL. `bus.ACLRules` gives `{p}:mergequeue:dropped` write to
    master and to the dispatcher (which prunes old drops), never to `agent`. It is enforced only once
    `broker.acl=on` (step 4b, not built yet); until then the CLI's refusal is a courtesy message.
- **The conductor's operations are master's (broker-hardening step 4, ACL answer d).** `agentbus mission
  load`, `retry`, `skip`, `reassign` and `abort` refuse another agent's environment. Master and the person pass;
  `mission status` and `show` stay open to everyone.
  - **Where the barrier is:** the broker's ACL. `bus.ACLRules` gives `{p}:missionops` write to
    master and the dispatcher, never to `agent`, and that is enforced only once `broker.acl=on`
    (step 4b, not built yet). Until then the CLI's refusal is a courtesy message.
- **A profile may follow its model's line: `follow = "generation"` beside an exact `model` (model-follow §3-§5, step 2).**
  The `model` is the floor. Each launch reads the model table and runs the highest listed id of the same
  prefix, codename, variant and generation (`gemini-4-hydrogen-high` → `gemini-4.1-hydrogen-high`); a new
  generation or codename is only held, never run. If the table cannot say (missing, failed or older than
  7 days), the launch runs the floor. If the floor is gone and nothing follows it, the role's first
  `fallback_profiles` entry runs, on every launch, else the launch is refused with what to do. The launch
  says each of these on stderr (`note: model-follow: …`). `follow` is refused with `tier`, without `model`,
  or on a client alias (`opus` already follows). A `tier` profile may add `family = "gemini"` (one of
  claude, gemini, gpt, grok, kimi), so agy's google tier never resolves to a Claude row; `models check`
  judges it the same way. Gemini rows now have tiers: `-low` fast, `-medium` workhorse, the other levels
  frontier; flash rows keep theirs. `roles doctor` and `swap --back` read a `family` tier and a follow profile
  as the launch runs them, a fallback launch on its fallback's model. The hourly `model-catalogue` check still
  judges a follow profile as a pinned model (its `newer` when the line moves is expected) until step 4. No
  shipped profile sets `follow` yet (step 5). The person's typed yes and the audit line come with step 3.
- **A follow profile's launch now keeps its trail on the bus (model-follow §4, §6, §7, step 3).**
  `roles launch` reads the profile's two records: `{p}:modelyes:<profile>` (the person's yes to a new
  generation or codename, made over today's floor; only busmon and admin may write it under the ACL users,
  and busmon's dialog that writes it comes with step 4) and `{p}:modelfollow:<profile>` (the id it last
  followed). A launch that followed records the id; one that followed, held a proposal, ran stale, fell back
  or was refused writes a `model-follow` audit line (actor the role, target the profile; History's Audit
  list), the entry's outcome `refused` only when the launch is. A dry run writes nothing. A bus it cannot
  reach, or records it cannot read, are said on stderr and the launch decides from the floor; a failed
  write never stops a launch. A floor changed by a PR leaves both records ignored. `roles doctor` and
  `swap --back` read the same records.
- **`agentbus broker run` is the native broker, and nothing uses it yet** (native-broker step 3): every project
  stays on Redis. It serves `<data home>/agentbus/broker/` (0700, one `<project>.db` each) on `broker.sock`, holds
  `broker.lock` while it runs, and makes no project. Two brokers on one directory, a directory open to others, or one
  on a network disk are refused with the reason. A `.db` file is the broker's alone: never open it for writing beside it.
  In Codex's read-only sandbox and in Claude Code's the socket is refused, as Redis's port is today.
- **The native broker has its service, and nothing installs it yet** (native-broker step 4). `agentbus up` starts it only
  when this machine has a project on it (`<data home>/agentbus/broker/<project>.db`), and none can be made there yet.
  `agentbus broker status` says what answers, its service and its projects; `start`, `stop`, `restart` and `remove` are the
  person's, refused inside an agent, and `remove` keeps the projects' files. One per host: `agentbus-broker.service`,
  `dev.agentbus.broker` under launchd (in `~/Library/LaunchAgents`, so it starts at login), or a detached
  supervisor with neither (log: `<state home>/agentbus/logs/broker.log`). The health check `native-broker` reads "not used on this machine" until then.
  `agentbus update` and its rollback restart it when it runs; `setup uninstall` offers to remove it.
- **A project on the native broker can be taken whole** (native-broker step 5, first part; still no project there). The broker gives a copy
  of a project's file while others write, puts one in its place (the former stays 14 days as `<project>.db.replaced`,
  and comes back by itself if the broker is killed in between; a file that would not open is refused first), makes, deletes and lists
  projects, and tells who watches which ones changed. At its opening, a file more than half free, by
  more than 16 MiB, is made smaller. `agentbus broker status` shows each project's size; the hourly health check
  `native-files` fails for a file that is damaged or does not open and warns past 256 MiB. Never copy a `.db` file by hand while the broker runs: its last
  writes may be in the `-wal` beside it.
- **`agentbus backup` and `restore` take a project of the native broker** (native-broker step 5, second part; still no project there). The archive
  holds its whole file, `native/<project>.db`, beside the Redis projects' lines. Such an archive is of format 2, which an older agentbus
  refuses. `restore --force` replaces the file, also a damaged one, and the former stays 14 days as `<project>.db.replaced`. A restore never
  moves a project from one broker to the other: it is refused when the project is on the other one here. The broker must be running
  (`agentbus broker start`). A native project nobody can copy is left out of the archive, which the others still have, and the run fails and
  names it; its earlier archive is kept. Until the audit trail is converted, a `--force` on a native project warns that its audit line is not written.
- **busmon shows the projects of the native broker live** (native-broker step 5, third part; still no project there): on the Projects page (`M`) and
  in the header's `other:`, the broker says which project changed and busmon reads that one again. Projects on Redis are read as before. What waits
  and who works are read too, now that the streams' rules are converted. A native project is opened, suspended and deleted there
  as any other. The daily backup waits up to two minutes for a native broker that restarts.
- **A project is opened where its file says** (native-broker step 6, first part; still no project there). One with a
  `<data home>/agentbus/broker/<project>.db` is on the native broker, any other on Redis; there is no setting. A native project needs no
  Redis, and is refused with `--host` or `--url`, which name one. Never put a file there by hand, nor take one away:
  the project would go on from what Redis last had of it.
- **The lists of projects cover both brokers** (native-broker step 6, second part; still no project on the native one): `busmon --list`, the
  Projects page, `agentbus summary` and `tokens`, a suspend of the whole host, the backup of every project, and the check that a command is the person's and no agent's. What Redis
  still has of a project that moved is not listed, and goes when the project is deleted. If a deletion says that it could not delete the file,
  delete the project again. While projects are on both brokers, a Redis that does not answer leaves no list and no deletion.
- **`AGENTBUS_TEST_MIRROR=1` runs the tests of `bus/` on both brokers**: each operation is done on Redis, then on a native file with the same
  records, and what differs is printed (`docs/testing-redis.md`). The copy itself is now `internal/bothbrokers`, which the script and these tests share;
  no program links it (`TestNoProgramKnowsBothBrokers`). A test where several write at once past the brokers goes in `manyWriters` (`bus/mirror_test.go`).
- **`scripts/redis-to-sqlite` moves a stopped project from Redis to the native broker** with `--move`; without it, it rehearses: a copy to a temporary
  file, every record compared, the file deleted. Redis is never written. Its README has the order of the commands, how to go back, and how an old
  archive goes through a disposable Redis. A module of its own, which `go test ./...` at the root does not reach: run its tests from its folder after a
  change to `broker/`, `bus/`, `service/` or `internal/bothbrokers`.
- **A cleared agent always resumes** (no-silent-wait S1): after the auto-clear, a proof of the new
  session that comes after the 30 s "not confirmed" hint still sends the resume directive (the hint no
  longer settles the clear). With no proof, master is woken at 2× `dispatch.clear_stall_after`
  (`<agent>'s pane shows no new session …`), and the person gets one notice at 3× naming the step
  (`in <agent>'s pane type: agentbus reports <id>`), which settles the clear. clear-stall no longer
  speaks of a record under a clear reservation for its session. With `clear_stall_after` = 0 the hint
  settles the clear, as before.
- **An open gate always has a live reviewer** (no-silent-wait S2, health `gate-owed`, master): every open gate
  (`AllGates`, an unregistered role's too) older than `dispatch.quiet_after` climbs a ladder by its reviewer, once per
  episode (the reviewer and its owed refs; marks `gate-owed:`, `gate-owed-master:`, `gate-owed-person:` + the role).
  Declared idle, live, not armed, its challenge read: a waking directive (`gate <ref> (<subject>, from <author>, open
  since <t>) is open: run agentbus gate <you>, then verdict, or verdict inconclusive with why`), master one period
  later, the person one more. Retired by the dispatcher as done with `auto_pop = any`: auto-pop starts it, its
  challenge's id against `end:<role>` aside, every cap and the person's hold applying (the loop re-reads the gate first);
  a decline or a failure, a challenge no longer retained, or still not running at 2x wakes master with `agentbus pop
  <role>`. Working, waiting, blocked, armed, quota-held, retired by master or the person, `auto_pop = off`, or its pane
  gone: never nudged, master at 2x, the person at 3x. A stuck screen (`dispatch.stuck_after`) or a client prompt is left
  to its own rule, said in the detail. Rungs 2 and 3 say what the reviewer is doing: `last tool <name> at <hh:mm>; last
  output <age> ago` (`output moving`, or `unknown` with its reason: no transcript for a non-Claude client, session not
  proved, no fresh reading). The usage snapshot gains `last_tool`, `last_tool_ts` (the transcript's last `tool_use`
  name, never its input). A challenge trimmed from the cmd history is owed, not "not judged"; review-queue keeps only
  its half-approved case.
- **An accepted request never idles silently** (no-silent-wait S3): idle-implementer also warns for an
  implementer holding an **accepted** request, idle past `dispatch.idle_after`, with no declared status,
  report or cmd of its own since the accept (a turn hook's flip is no word; a write in the accept's own
  second is not counted, the board keeping seconds). The agent gets a waking directive (`you hold
  <task>, accepted <t>, idle since <t>: continue it, agentbus request review <task>, or agentbus request
  block <task> <reason>`), master one period later, the person one more period later; each once per
  episode (the agent, its tasks and their accept times). Armed, hand-off declared, parked, quota-held,
  waiting, review or blocked: nothing. A cmd or report stream trimmed past the accept's second
  proves nothing: no rung, the detail says so.
- **A dispatcher notice for the person rings unless another event already rings it (no-silent-wait S4).** Each person notice the dispatcher writes now carries the `mark` of the check that wrote it, and the desktop/phone notifier drops only team-stall's (`stall`, covered by the team-stall event) and the holder's (`holder-down`, covered by the holder's fail). Before, it dropped every notice whose text began `Stall guard: `, so idle-master's notices to the person (master idle with work in hand, woken and idle again, a check-back postponed again and again) never rang; they now ring when `notify.on` is on, and show in busmon Activity as before. Entries written before this version have no `mark` and keep the old text rule.
- **A damaged `notify-last.json` no longer stops notifications** (spec config-closed-sets §2.1). The record was replaced by a rename without fsync, so a crash could leave it empty (xfs, ext4). Every dispatch pass then failed at its first read and nothing was sent again, and `agentbus notifications test` said "the outcome was not recorded". Writing the record now syncs the file before the rename, then syncs its folder. The next writer (a pass, a test, a setup), holding the host lock, moves a record that does not parse to `notify-last.json.bad`, replacing an older `.bad`. It then starts a fresh record carrying a `reset` field. The reset forgets the hour's counts, so up to `notify.max_per_hour` extra sends can go out in that hour. Until then, readers that only read (`agentbus notifications status`, busmon Settings, health) say "notify-last.json is damaged". After the reset, a target shows "record reset <when>" until its next outcome. Health is now Fail ("nothing is sent") when notify.on is set and no pass can work with the record: it cannot be read at all, or it is damaged and its folder cannot be written, so it cannot be set aside (a read-only mount, wrong permissions).
- **busmon's Now tab reads in plain words (now-tab-readability).** Master down and a dispatcher
  escalation that names no task are one red health line over the list, not task rows. Each row is
  its task, owner, state (never cut), what is going on in words ("silent 3h since accept", "waits
  foureyes 5d", "approved by foureyes, waits merge") and the next key ("! answer", "m merge",
  "enter, i nudge coder2"): no bus id or SHA on a row, and no prio column when no task has one.
  A review moves to Needs attention when a reviewer has held its gate at the current head over
  24 h; a board entry left in review with no open gate (approved, or merged under another subject)
  stays In progress. Waiting groups the tasks after the same blocker under one folded line
  ("3 after cleaning-5", enter opens it), and a plan title drops a lead-in that repeats the task's
  id. Enter opens a row's drawer, at most three lines (the last directive, the last reply, the
  keys); enter on the open row opens its page, the whole history; esc closes the drawer.
- **A turn lost to an API error (nsw-api-error).** Claude Code launches register `StopFailure` (run instead of `Stop`
  when an API error ends the turn) to `roles turn end`, never the check gate's `turn stop`: the agent reads idle at once.
  `bus.EffectiveState` also reads a **declared** `working` as idle after `dispatch.turn_stale_after` with the client
  seen ready, only for an agent whose turn hooks are proved to run (`bus.TurnHooksProved`: `claude-code` with its
  SessionStart hook's session proof, `ident_session_at`, for this process): an Esc or a lost end hook after the agent
  declared `working`. Grok, Codex and the other clients keep their declared `working`.
- **The observer role (the person, 2026-11-25).** A session agentbus does not launch, such as claude-ao
  (the Orchestrator), declared in roles.toml as `[roles.<name>] kind = "observer"`, with no other key:
  no profile, terminal or tool rules; start, pop, relaunch and self-repair never see it (it is kept
  out of the launch order), and `Resolve` refuses it. **Not declared in this repository's roles.toml yet:** the previous
  release's `agentbus update` reads the new roles.toml with its own loader, which refuses the kind, so
  the repository declares `[roles.observer]` one release after update-old-binary ships (a test pins
  it). Until then the person adds `[roles.observer] kind = "observer"` to their own manifest and sets
  `ROLES_TOML` to it, with `AGENT_BUS_AGENT=observer`, in that session: its entries carry its own name, never the person's. The CLI then
  allows only reads (agents, board, request, reports, thread, history, verdicts, asks, swaps,
  health, quota, usage, budget, tokens, models, merge-queue, audit, version, limits, help) and
  refuses every other command before the bus, also to a process under a registered observer whatever
  identity it claims (its ancestry is read only for a write, only when the manifest declares an observer) (`cmd`, `report`, `status`, `request send/accept`,
  `deliver`, `verdict`, `pop`, `retire`, `config set`, `subscribe`...). With `broker.acl` off that
  refusal is a convention: a process can still write Redis directly. With it on, the identity
  connects as the new `observer` ACL user (as does any process under a registered observer) (`-@all +@read +@connection -@dangerous +time %R~*`: every
  key read, nothing written, no script; TIME for the reads that date what they read), under any ancestry; an install with ACL on gets that user's
  password at the next `./setup.sh acl off` then `on`; until then
  `rotate-redis-password` refuses, naming its missing password file. A manifest that cannot be read limits nobody (as before).
  kind is the mechanism the external-wake spec's `kind = "external"` joins later.
- **A Codex role with `reviewer_rules = "on"` gets its own rules file at each launch** (onboarding-hardening §8.2, codex-auto-approve step 2): `$CODEX_HOME/rules/agentbus-<project>.rules` (`~/.codex` without `CODEX_HOME`), mode 0600, replaced whole every time; agentbus never edits your `default.rules`. The launch notice names the file.
  - It allows, with no prompt and outside the sandbox, only the rules spelling `agentbus --project <p> <verb> …`: the role's own `verdict --as <role>`, `report <role>`, `status <role>`, `subscribe --drain [--brief] <role>` and `gate <role>`, and `reports` and `thread` for anyone. An environment prefix, a redirection or `$(…)` matches no rule.
  - The file pins the binary: a `host_executable` line names the launch's own `agentbus` (`AGENTBUS_BIN`, else the launching binary, as given and resolved). When Codex resolves executables, an `agentbus` at any other path (a session's own build, an old `~/go/bin/agentbus`) matches no rule and asks. An `AGENTBUS_BIN` that is not an absolute path ending in `/agentbus` writes no file: a warning, and the role's calls ask.
  - The file is user-wide: your own Codex sessions match it too. So `agentbus` runs a rules role's writes and its drain only from that role's own session, proven by the holder, and refuses before any read any allowed call that carries `--host`, another `--project`, or words after `gate <role>` or `subscribe --drain <role>` (exit 2).
  - The binding covers every role the project's existing file names, not only the manifest's rules roles: after an upgrade an old file (one that still names `concierge`) keeps binding that name until a rules role's launch rewrites it. A file there that agentbus cannot read or parse binds every writer: `status`, `report`, `verdict` and `subscribe` then run only from their role's own holder terminal, and refuse from your shell; fix or delete the file.
  - `roles.toml` turns it on for its two Codex profiles, `codex-review-frontier` and `codex-review`: `reviewer-codex`, on the first, gets the file. A role that reaches such a profile only as a fallback (`concierge` on `codex-review`) gets none: its launch says so, its bus calls ask under the profile's own approval, and its calls are not bound to its terminal. Only a role's own profile or an alternate (`alt_profiles`) counts.
  - The pin is by path, but Codex still matches a bare `agentbus` by its name, whatever PATH resolves it to. So keep the agent's PATH clean: no relative or empty entry (`.`, `::`, a trailing `:`), and no directory Codex may write (its `writable_roots`, the workspace) ahead of the pinned `agentbus`; the sandbox's `writable_roots` is the limit of what a reviewer's own session could plant there.
- **A plan task can carry a check (onboarding step a1).** `docs/plans/*.json` takes `check` on a task (one line, 1
  to 200 printable characters: no control, format or bidi character) and `checks: "required"` on the plan, which makes every agent task
  carry one. busmon's task page shows it in full, and says so when it cannot draw a character as written. Nothing enforces it yet: done still derives as before. Ship
  this reader first: an older `agentbus` or busmon refuses a plan using these fields, so write none until the
  release holding it is installed.
- **A task with a check is done only with the check's proof (onboarding step a2).** Its approving verdict, recorded
  with `--head <sha>`, must quote the run in one line, `check: <the check> => exit 0 at <that sha>` (whitespace
  collapsed). The head must also be the task's result: the merge queue's head for a merge task, the request's full
  `--commit` for a `merge: false` task (a short sha counts as none). Otherwise the task stays in review as
  `approved, check not run`, `check failed`, or `approved, head changed` ("re-review: approved at …, now …"), and a
  recorded done counts only at the approved head (`plan done` records it from step a3). busmon keeps a verdict's
  evidence lines and shows the deciding one on the task page, or "check not run yet". Tasks without a check derive
  as before; a person's task with a check is unchanged until step a4.
- **`plan done` on a task with a check reads the merged head and checks it (onboarding step a3).** Master never
  types the head: `plan done <task>` reads it from the linked PR through the forge (GitHub's `headRefOid` with state
  MERGED, GitLab's `sha` with state merged; Bitbucket and none have no reader, so link such a delivery with
  `plan link --ref <branch>@<sha>`), from a ref's sha, or from a `merge: false` request's full `--commit`. It records
  done, and that head, only when the deciding approval quoted the check with exit 0 at exactly that head; otherwise
  it refuses and says what to ask for: "the merged head <sha7> was not approved with the check (approved: <sha7> or
  none); ask a reviewer to run the check at <sha7>", "check failed at …", or "cannot read PR <n>'s merged head: …"
  (fail closed). A task without a check, a person's task and a mission record done as before.
- **A person's task with a check is done only on their typed `passes` (onboarding step a4).** Ask the one question
  with `--task <task>` and the id `check-<16 hex>` (`plan.PersonCheckQID`: SHA-256 of the plan, the task id and the
  check), options `passes` and `fails`. `plan done <task>` recomputes the id from the active plan, takes the newest
  ask about the task holding it whose answer is the person's typed `passes` (`bus.TypedApproval`: the kept record
  says `passes`, not withdrawn, not the asker's own, and the typed reply entry agrees), and records the entry and
  the id; otherwise it refuses ("the person has not answered passes to its current check (id check-…)"). A record
  is kept 7 days: after that, ask again. Changing the check in a reloaded plan un-does the task (another id), and a
  board-delivered person task with a check is not done without that record. `plan load` refuses a mission task
  whose check is not its `missions.json` test, or whose `missions.json` it cannot read.
- **A plan can be adopted only through the person's yes (onboarding step b1).** `agentbus plan draft <path>@<commit> [--build <path>]`
  (master or the architect, never another agent or the person's shell) records the file and its `BUILD.md` in
  `{p}:plan:draft` and asks the person "Adopt plan …? id plan-…", with no recommended option; `plan draft show`
  says whether the yes holds, `plan draft --drop` deletes the draft. While a draft is recorded, `plan load` loads
  only that file at its commit, once the person typed yes, and refuses any other; a plan with `checks: "required"`
  loads only as an approved draft. The yes counts only in the drafter's own adoption ask, while that ask is kept
  (7 days after its answer): after that, run `plan draft` again. The yes may have left the cmd stream: the history
  archive is read too. A draft over an active plan is refused until step b2.
- **A draft over an active plan (onboarding step b2, spec §8.1, §8.5, §8.6).** `plan draft` now works while a plan
  is loaded. Its question says what it replaces, the file diff (in both, added, removed) and `STOPS` every task in
  hand that the draft leaves out; the qid binds the active plan's `<path>@<commit>` and those stops. Its context
  holds the state as derived when drafted (done, carried, stops, kept, dropped, added). `plan load` of the approved
  draft refuses when a task it drops came into hand since ("started since the draft: the architect re-drafts"),
  reports a stop that finished, prints each stop for master to wind down, and writes nothing when a dropped task's
  board field, facts, mission, the verdict ledger, the merge queue or the asks changed during the load ("run plan
  load again"). A failed read refuses both ("cannot tell whether <task> is in hand"). `--build none` drafts without
  a build sheet (not for a plan with `checks: required`). An answered adoption ask is kept 7 days; after that the yes
  no longer adopts, and `plan draft` asks again.
- **busmon shows a draft plan (onboarding step c1, spec §12.1, §12.3).** With a draft and no active plan, the Plan
  tab draws it instead of "no plan loaded": the frame `Plan  DRAFT v0`, the banner `DRAFT · inactive · awaiting
  typed=yes   ♙ ask <id>` (Enter answers it), every task `◇` muted and italic with its owner and check, and the
  build sheet's summary under the list. After the person's answer the banner reads `approved: master loads it`,
  `the architect is revising it` or `postponed (later)`, and it goes when master's load deletes the record. `+`, `-`
  and `d` do nothing on a draft (busmon writes nothing for it). A draft over an active plan is step c2.
- **`agentbus init status` reads an onboarding (onboarding step d1).** Read only, anyone may run it: the phase,
  mode, cycle and topics from `docs/onboarding/state.json` on branch `onboard/<project>` (local, else origin's
  copy as last fetched, never fetched for you), what waits for whom (the person's open onboarding asks, a draft
  awaiting the typed yes or approved for master to load, the plan's progress, the grade), and every place
  `state.json` disagrees with the live facts, the live one named the truth. `--json` prints the same facts,
  `--build` prints `BUILD.md` in full (the draft record's, what the yes binds, else the branch's). Exit 0 with
  an onboarding, 1 with none, 2 on a read error; a `state.json` of a later version is refused with "upgrade
  agentbus". `agentbus init` itself comes in step d2.
- **`agentbus init` starts an onboarding (onboarding step d2).** The person's command, refused from an agent (its
  environment and its process tree), like `init --resume`, `init --replace` and `init wrap-up`. It needs the
  project set up (keys on the broker, `master` and `architect` in the roles manifest), proceeds with a plan
  loaded (it prints the plan and names it in the directive), and refuses while an onboarding (branch
  `onboard/<project>`, locally or on origin, read with `git ls-remote`, never a prompt: in a session of its own with no controlling terminal, your ssh command with `-o BatchMode=yes` first, no askpass; an unreadable origin, an ssh command that is not plain `ssh` (a wrapper, shell syntax) or `GIT_SSH` alone is a warning and skips it) or a
  draft exists: `--resume` continues it, `--replace` drops the draft and restarts the interview (asked on a
  terminal, the flag is the confirmation without one; `init` itself writes no draft key). A `wrapped`
  onboarding starts its next cycle, named `, cycle <n>` in the directive. The mode is `existing` when the base
  holds a file other than `README*`, `LICENSE*`, `.gitignore`, `.gitattributes` at its root (`--existing`
  forces it). It starts the architect as `agentbus pop` does when no live terminal runs it, then sends it one
  `human=yes` directive (never `typed=yes`: agentbus composed it). `init wrap-up` re-sends the wrap-up after an
  approve as the newest verdict on `grade:<project>-<loaded plan>`, the onboarding at `v0`, `graded` or `wrapped`.
  A holder that does not answer leaves whether the architect runs unknown: refused, nothing sent. The setting
  `onboarding.scope_min_tasks` (10) is the size above which the architect asks a scope round before the draft;
  the architect's `agent-bus-onboard` skill reads it, the project's own value first
  (`agentbus --project <p> config get onboarding.scope_min_tasks`).
- **The onboarding's answers (onboarding step d3).** `agentbus init keep <reply id>...` (the architect's) copies the
  person's typed replies to onboarding asks (task `onboarding`, as the ask's kept record holds them) into
  `{p}:onboarding:answers`, a record a backup keeps, so the words outlive the cmd stream; it reads a rolled-out reply from
  the history archive, and one refused id keeps none. Each kept line prints its `hmac-sha256:` MAC, and `agentbus init
  mac <reply id>` prints one alone, for `state.json`. The key is 32 random bytes in
  `<user cache dir>/agentbus/onboarding-<project>.key` (0600, in a 0700 directory), made once on first need and never
  printed; a key that is a link, not a regular file, readable by others or not 32 bytes is refused, never replaced.
  `agentbus init forget-answers` deletes the kept answers, and `agentbus init --export-answers [<path>]` writes them as
  Markdown (default `.agent-bus/onboarding-answers.md`) only where `git check-ignore` says the path and its
  temporary file beside it (`.answers-export-*`) are ignored (a tracked file never is), through a fresh file renamed into
  place, never through a link or into an existing file; both are the person's, refused from an agent.
- **The architect has the `agent-bus-onboard` skill (onboarding step e1).** `roles.toml` adds it to the architect's
  skills: the flow `agentbus init`'s directive names (interview in at most 3 rounds of busmon asks, BUILD.md
  with a checkable definition of done, `scripts/check.sh`, the v0 draft for your typed yes, the grade and the
  wrap-up), with its templates held to the readers agentbus uses. A running architect picks it up at its next
  launch (`agentbus up`, or a new pop). `init keep` and `init mac` (step d3) and `init grade` (step f) come
  later: until then the skill stops at those steps and tells master.
  `agentbus --project <p> config get <setting>` now prints a per-project setting (the scope threshold) as that
  project's services resolve it: its `[project.<p>]` table, its env file, config.toml, the default; never your
  shell's environment.
- **The roles know an onboarded project (onboarding step e2).** In a repository with `docs/onboarding/state.json`
  on its base, the coders run BUILD.md's "How to verify" command first, report a red check before changing
  anything, never weaken a task's check, quote it in the PR, and finish a `merge: false` task with
  `request done --commit`. The reviewers run the task's check themselves, approve only on `exit 0` and record
  the line `check: <check> => exit <n> at <head>` with `--head`. Master loads an onboarding plan only after your
  typed yes, asks the architect for the grade at 100%, and delivers `onboard/<project>` after the load. Each
  agent reads it at its next launch.
- **The onboarding's grade is read by Go (onboarding step f1, §4.3, §11.1).** `agentbus init grade
  [--at <commit>] [--json]` grades the loaded plan: the newest verdict on `grade:<project>-<plan>`,
  `BUILD.md` read at that verdict's head (the graded commit), each DoD item by its id. An agent item
  passes only with its line `dod-<k> check: <its check> => exit 0 at <the verdict's head>`; a manual
  item (`person: …`) only with the person's typed `passes` to its current question, whose id
  (`grade-` + 16 hex) binds the project, plan, graded commit, item id, text and check, so an earlier
  grade's pass never counts; `fails` is fail, `criterion is wrong` is criterion-wrong; no line or no
  reply is `missing`. The grade passes only when the verdict approves and every item passes; exit 0,
  else 1, 2 on a read error. `--at` grades a commit before its verdict, to read the manual items'
  question ids (`items[].qid`). `init status` shows the grade, and its disagreement check now uses it;
  `init wrap-up` refuses unless the grade passes (an approve alone no longer does). The end-to-end
  acceptance test is step f2, after `init keep` and `init mac` (step d3).
- **busmon's tour names `agentbus init` (onboarding step g, §12.7).** Page one of the first-launch tour ends with "New
  project? Run agentbus init in your shell: it interviews you and drafts a plan."; the tour's version is 6, so a busmon
  that saw version 5 shows page one again once.
- **The docs describe `agentbus init` (onboarding step g).** The operational guide (English and French) has a section
  "A new project: `agentbus init`" and a row in its commands table, and the quickstart points to it. They were written
  from `agentbus init --help` and the onboarding-* fragments, not from a live onboarding. The one line "new project?
  `agentbus init`" on busmon's first tour page (spec §12.7) needs a `tourVersion` bump, so it is Go code: it is not in
  this PR.
- **Startup choices saved without starting (onboarding-hardening step 1).** `agentbus start <project>
  --folder <dir> --auto on|off [--roles ...] --save` writes the project's template and nothing else:
  no `up`, no `start.team`, no name recorded, no console. busmon's start panel (step 2) runs it, then
  `agentbus up`.
  - A team may now name a pop role (it launches as a template tab; its tier is unchanged). A role
    with `approval = "person"` (deploy, infra) is refused. Each profile is checked through
    `MayRunOn` (own, fallbacks, `alt_profiles`).
  - The answer is the template's `[start] auto`. With `auto = false`, every launch of the project
    lowers each builtin client to its ask-before-acting mode: Claude and grok `default`, Codex
    `workspace-write`, `on-request` and no `auto_review`, kimi and agy without a mode flag. Absent
    means today's launch. Every template rewrite keeps `[start]`, as it keeps `[delivery] base`.
  - `start --yes` and `--save` refuse an agent caller (`AGENT_BUS_AGENT`, or a registered agent
    among the ancestors). Where the broker cannot be read to check, they refuse too: run
    `agentbus start` without `--yes` in your own terminal.
- **Every Opus role starts at medium effort** (opus56-effort-medium, the person's answer to ask
  `1797946202603-0`): `reasoning = "medium"` on `claude-opus`, `claude-opus-fallback` and
  `claude-opus-manual` in `roles.toml`, so coder, coder2, foureyes, architect, security and infra launch
  with `--effort medium`. Before, no profile set a level and the one saved in a single pane
  (`modelSettings` in `~/.claude/settings.json`, written by `/effort`) became the whole team's at the next
  start: they ran at `xhigh`. A running agent keeps its level until it is relaunched; `/effort` in its
  terminal still wins for that session, and so does `CLAUDE_CODE_EFFORT_LEVEL` wherever it is set. Every
  project whose template names this `roles.toml` gets it too. A Claude Code whose `--help` lists no
  `--effort` is refused at launch ("lacks required launch flags"): update it. Sonnet, Haiku, Fable and the other vendors are
  unchanged. For another level, change `reasoning` in the profile, or give a role its own profile.
- **busmon's header counts what waits in the other projects (project-switch-ux item 3).**
  - **The counter:** "other: N for you · M merge (O)", summed over this broker's other projects.
    N is the for-you rows other than merges, M the merges waiting. It shows only when something
    waits.
  - **How it reads them:** every 2 minutes, 4 at a time, read-only, and only projects whose dispatch
    holds its lease. A stopped project is read on M and R as before.
  - **What counts:** a read that fails, or is older than the period plus its read time, drops out
    of the sum; it never counts as 0.
  - **`O`** opens the project with the most for-you rows as the header counts them (merges apart, then merges), by the same checked switch, so `B` comes
    back.
- **A project's history archive belongs to its id, not to its name** (project-lifecycle P0a). A project created again
  under a deleted one's name showed the deleted one's conversations (SEC-01). Each project now has a random id on its
  broker, `{p}:project-id`, which the dispatch service claims once and nothing replaces; it goes when the project's
  keys are deleted. The archive is `$XDG_STATE_HOME/agentbus/<project>/history/<id>/`, and every reader (busmon's chat
  and History page, `agentbus history`, `show`, `thread`, `economy`, `mem person`, the approval checks) opens it through
  that id alone. With the broker down no archive is read, since nothing says which one is the project's.
  - **After the upgrade:** the restarted dispatcher copies the project's archive into its new directory at its first
    pass, seconds for 256 MB. Until then the readers show the live streams and say `this project's archive is not ready
    yet: agentbus health history says why`; an approval or a retro whose reply is no longer in the stream says the same and waits. A project whose dispatcher you do not start again stays there.
  - **The broker's rules need `acl sync`** when `broker.acl` is on: the dispatcher may not write the new key before.
    `agentbus update` runs it; after an install from a checkout, run it yourself from busmon's row, or with
    `agentbus acl check`, then `agentbus acl sync --all --expect <digest>`. Until then nothing is archived, the streams keep their
    entries (`cmd` about a day), and the archive resumes with no gap once it has run.
  - **What is copied:** the entries the broker proves are this project's: those not older than the oldest entry any of
    its streams still holds. Older ones stay behind, and `agentbus history` and the History page count them: `<n> older entries
    kept under this name are not proved to be this project's: set apart in <path>`. An archive that two brokers fed is
    not copied at all; an entry that says other than the broker's entry of the same id shows one.
  - **The old files stay on the disk.** `history/*.jsonl`, copied or not, is never read, changed or pruned any more,
    `history.keep_days` included, and it holds conversations. Delete those files by hand if you do not want them; a later step will
    do it.
  - **`history.keep_days = 0`** still archives nothing, but the project gets its id, and its older archive stays readable.
  - **A new health check, `history`,** warns at the first failed attempt with the reason, and fails after an hour.
  - Going back to an older build brings the defect back, and that build does not see the archive in `history/<id>/`.
- **A backup and a restore follow the project's id** (project-lifecycle P0b). A backup took all of a project's
  `history/`, a deleted project's conversations of the same name included, and a restore wrote into that shared folder.
  A backup now takes `history/<id>/` alone, the id read at the same instant as the project's keys, and a restore writes
  there alone. `{p}:project-id` is a record, so a restored project is the same project, its history readable at once.
  - **A project with no id yet has its history left out of new backups:** `left out: state/<project>/history (nothing says
    yet which project of this name wrote it…)`, with `--secrets` and in the daily run too. That is every project whose
    dispatcher has not run since the upgrade, a suspended one included. The files stay on the disk; start its dispatcher
    once (`agentbus resume` or `up`), and before that keep a backup made before the upgrade: `backup.keep` counts the new ones.
  - **A backup from before the ids** may hold two projects' history. A restore of its keys and files together draws the
    project an id and copies what the restored streams prove, by the rules of the P0a note: `history: <n> entries copied to
    <path>`, and how many stay in the backup alone. `--files-only`, and a project with no key in the backup, leave the
    history out and say so. The copy holds the dispatch lease for its few seconds; it fails, counted refused, when a
    dispatcher has it, and the keys and the other files are restored all the same.
  - **A restore of the keys alone, or one whose history could not be copied,** leaves the dispatcher to look at what an
    older build kept in `history/`. It takes nothing there that is newer than the backup: a restore records where the
    streams ended, `{p}:restored`. One such entry, and none of that folder is copied; it stays on the disk. A project
    restored by an older build has no such record.
  - **Ctrl-C** stops a restore between two steps (`interrupted: only what is said above was done`) and removes what it had
    unpacked. A second one kills it.
  - **What is on this host already is not touched:** files kept in `history/` by an older build, or another id's, are neither
    read nor changed by a restore. A backup whose `project-id` is malformed restores nothing of that project.
  - An older build restores a new backup's files to the same place, but does not read them there.
- **A terminal is closed only once the holder proves it is the agent's own.** The dispatcher's park stop and pop end, `retire` and `swap` read the pane from `{p}:agents`, which any agent with broker credentials can write. They now close it only when the project's holder lists it alive, in the project, named for the role, with the program it spawned being the snapshot's process (same pid and start) or an ancestor of it (start times read now). Otherwise nothing is closed and the reason is given: the park stays stopping, the pop is not ended, and retire or swap exits 1. A holder that cannot be read refuses the close too (security F1, pane-close-binds-pid).
- **Self-repair and reload close an old terminal only if the holder lists it as that role's.** Both read the old pane from `{p}:agents`, which any agent with broker credentials can write. They now go through `termhost.CloseOwn`, which closes the pane only when the project's holder lists it in the project, named for the role. The old process is dead by then, so the holder's record of the name is the proof. If the check fails or the holder can't be read, nothing is closed and the relaunch stands. Self-repair's message to master and reload's stderr say why the old terminal was left (security F1b, pane-close-f1b).
- **`person.language` (env `AGENT_BUS_PERSON_LANGUAGE`, default `en`) is read by master's role
  skill only, through `agentbus config`.** Master writes to the person in it (reports to the
  person, ask question text, its pane) and to every agent in English; ask choice labels, peers
  answering the person, and the dispatcher's notices stay English. No code translates anything.
  A value that is not an ISO 639-1 code shows as `invalid` in `agentbus config`, warned
  `master writes English`, and resolves to `en`. A change reaches
  master at its next boot.
- **`agentbus mem person` (person-memory step 3).** The person's memory on this host, no project:
  `remember` (reads the quoted entry from the broker `bus.Connect` reaches, then the project's
  history archive), `recall [--json]`, `show`, `list`, `check` (exit 1 on a finding), `forget <id or
  topic>` and `purge [--yes]`. `forget` and `purge` are the person's: `agentcaller.Refuse` turns down
  `AGENT_BUS_AGENT` and an agent's process tree. `purge` names the commits that go and wants a typed
  `yes`. Forgetting an observation also clears any `supersedes` that pointed at it, in the same commit;
  a topic that does not parse can still be forgotten. The store's lock waits only as long as the
  caller's context (`personmem.Store.lock`), and `.gitignore` (`.lock`, `*.tmp`) goes in with the first
  commit.
- **`typed=yes` marks what the person typed** (person-memory step 1, spec `2026-11-21-person-memory-design` §4.3.1): busmon's directives and broadcasts (`Bus.TypedCmd`, `TypedNotify`) and an ask's answer, which also carries `said`, the chosen label or the free text alone. `human=yes` alone means "written in the person's name" (resume-all's summary, busmon's close, the suspend's resume directive, the idea move line, a person's gate close, `PersonNotice`) and is never a source for the person's memory. The subscribe JSON says `"typed": true`, additively within v1. Entries written before this carry `human=yes` only.
- **`person.name` (env `AGENT_BUS_PERSON_NAME`, default empty, group Identity beside `person.language`)**
  is the person's own name, a bus name. busmon writes as `--as`, then `AGENT_BUS_HUMAN` / `identity.as`,
  then `person.name`, and only then `pilot` (busmon-cli-flags item 3, the person's option A; `pilot`
  also names the lease). An invalid `person.name` is skipped, never a refusal to start. The settings
  page shows it as "Your name"; `identity.as` became "Your name on the bus". busmon is its
  only reader.
- **A plan grouped by chantier (plan-chantier).** `docs/plans/<name>.json` may list `groups` once (`{id, title}`, at
  most 12, the id a `bus.ValidName`, the title one line of 1 to 40 characters) and give a task `group`: each named
  group is listed, and a listed group with no task is refused (a typo would hide it). busmon's Plan board then
  draws one block per group instead of NOW, NEXT and LATER: a header (title, a bar of done cells then approved
  rows still in review, `done/total` counting Done only, `in progress: <id>` by `planInHand`'s rule on the group's
  rows, `waits for you: <id>`, the latter kept when the header is too wide; narrow: the title and the count), its
  open rows in board order, done rows folded into one DONE line until `d` shows them under their group. Order: a
  group waiting for the person, then one with a task in hand, then the rest in list order, `Other` (no group), then
  finished groups as one line. Unknown reads and plans without `groups` draw as before. `plan.Parse` refuses
  unknown fields, so an older `agentbus plan load` refuses a grouped plan and an older busmon fails to parse one:
  add `groups` to a plan only once a release carrying this is installed and the dispatch service restarted on it
  (`agentbus --project <p> service restart dispatch`: `agentbus up` leaves a running service whose unit did not
  change in its old process, even when the binary was replaced in place): the service parses the plan too
  (`plan.Load` in the stall checks, review-queue, the notify facts), and a service still on the old binary fails
  those reads (team-stall, review-queue, plan-drift unknown).
- **The Plan inspector shows a task's declared paths.** A plan task with `paths` (claude-bp §5, the
  globs master passes as `request send --paths`, and what `request accept` checks for overlap) gets a
  `paths <glob>, …` line in busmon's Plan inspector, after its Board and done lines; a task without
  paths draws none. It is seen in the inspector at the right (from 149 columns, with the chat closed): the
  strip under the tree shows only the inspector's first two lines.
- **An approval names its head (plan-lifecycle step 1a).** `agentbus verdict … approve` with no `--head` is refused:
  "an approval names the head it read: --head $(git rev-parse HEAD)"; a reject may still omit it. A mission subject
  (`mission:<change>/<id>@<full sha>`) names its own head: with no `--head` the verdict records that sha, and a
  `--head` that differs is refused. The conductor's review challenge, the skills' and roles' verdict lines and the
  help example now carry `--head`; `TestVerdictLinesNameTheHead` fails on any new approve line without it. Older
  verdicts with no head are never rewritten.
- **A done request's merge is recorded (plan-lifecycle step 1b).** This team closes requests with `request done` before
  the merge, so nothing was left in review for the close on merge. The merge queue's pass now judges the recorded
  `commit` (`request done --commit`) of each done request with the same Delivered test (ancestor, squash or rebase
  patch-ids) and writes `merged {head, base, pr, at}` on its board entry, fenced, once, waking nobody. A request is
  judged when it becomes done and again on each base move, for 30 days; the first pass goes back over the active
  plan's life, newest first, at most 500. A done request with no recorded commit gets no `merged`. The branch close
  (`closed_on_merge`) records its branch's PR now too, from the forge's list or the queue's last record.
- **A plan task finds its own work; one open request per task (plan-lifecycle step 1c-1).** `plan.Links` finds a
  task's work by the first rule that finds one: the requests sent with `--plan <task>` (oldest first), then the items
  `agentbus plan attach <task> req:<task>|pr:<n>` tied to it (master's, recorded on the task's fact), then its `board`
  field, then a board entry named as the task. A second `request send --plan <task>` is refused while another request
  for that task is open ("add a step to it (request step), or close it first"); one sent after it is done is a rework.
  Derive does not read the links yet: its done rules change in step 1c-2.
- **A plan task's done is derived from its linked work (plan-lifecycle step 1c-2).** A merge task whose work was found by
  `--plan` provenance or `plan attach` is done when nothing linked is open, its newest request is merged (`merged`, or
  `closed_on_merge`) and approved at that merged head: any verdict at that head counts, whatever its subject, and a
  reject there wins; an old approval with no head counts only on the request's own name or PR, once merged ("approval
  names no head"). `plan done` is refused on such a task ("<task> has linked work: its state comes from it") unless
  every linked request is done with no recorded commit; an earlier `plan done` stands until newer linked work shows the
  task unfinished. Tasks found by their `board` field or id are derived as before.
- **The plan's unplanned work is judged by the merge queue's pass (plan-lifecycle step 2a, spec
  §A3).** It writes `{p}:plan:unplanned`, fenced, dispatcher-only (ACL), one field per item.
  - **`req:<task>`:** a request closed on merge or recorded merged since the plan's load whose
    provenance is no task of the plan, attached to none, and matching no task by board field or
    id. A `--own` request is one; a `--plan` one is not.
  - **`pr:<n>`:** an off-bus PR, merged into the base since the load (gh's `pr list --state
    merged --search merged:>=<load>`, the merge queue's own reader) that no request references by
    number, branch, head or merge commit.
  - **Never listed:** an ignored PR (`plan ignore`), nor one attached to a task.
  - **A failed or cut forge read** keeps the previous off-bus items.
  - **Another forge, or no `gh`:** no forge call, the board only, and the notice "off-bus PRs not
    read: no forge reader for <forge>".
  - **No git history is read.**
  - **The hash belongs to one load:** it names the load it was judged for, so a new load reads
    empty until the next pass replaces it. A sorted item (step 2b) is kept by every pass.
  - **Not shown yet:** the Plan tab shows nothing of it until step 6. The sorts come in step 2b.
- **Unplanned work is sorted, and every sort is a record (plan-lifecycle step 2b, spec §A3, Q4).**
  - **The sorts:** `plan attach <task> <item>` (the task's work), `plan next add <item>` (appended to
    `{p}:plan:next`, which only the next plan's draft reads; the active plan never changes) and
    `plan ignore <pr>|pr:<n>|req:<task>` (not plan work; a request item ignores its PR). Each is
    reversed by `plan attach --undo`, `plan next drop` and `plan ignore --undo`, and an undo is a sort.
  - **The record:** on the item in `{p}:plan:unplanned`: the action, who, whether the person, when (Redis
    `TIME`) and why, written in the same script as the act. An item the pass has not listed is acted
    on with no record.
  - **Who:** master by the CLI, `--reason` required; the person with `--as <person>` from a shell no agent
    runs (busmon's keys come with the Plan tab's UNPLANNED section, step 6). Another agent is refused.
  - **The person wins:** master's sort of an item the person sorted or undid is refused, "the person sorted
    <item>: only busmon changes it"; the person changes master's. The mark also rides on the records a load
    keeps: the `plan:next` record and the task's attachment (`by`, `person`). So after a load, master still
    cannot drop the person's next item or undo the person's attachment. The one record with no mark is the
    ignore of an item the pass never listed: `plan:ignore` holds PR numbers only, and a load drops it.
  - **Changed:** `plan attach` and `plan ignore` need `--reason` from master and `--as` from the person;
    master's ACL user may now write `plan:unplanned` (the record), the agent user still not; a load or
    `plan clear` drops `plan:unplanned`; `plan:next` outlives a load (a master-only kind).
  - **A sorted item stays listed** by every pass, with its record, even once attached or ignored.
- **Every plan is adopted through a draft and the person's typed yes (plan-lifecycle step 3, spec §A4, Q2).**
  - **`plan load` takes no path:** `plan load`, or `plan load <qid>`, loads only the recorded draft the
    person approved. The old `plan load <path>@<commit>` is refused, approved draft or not, with "plans are
    adopted through a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load".
    There is no bypass flag. To recover a file written by hand, draft it.
  - **`plan draft --from <file>`** is `plan draft <file>@HEAD`. It is refused while the file has
    uncommitted changes (modified, staged or untracked), naming it. Any branch works, unpushed included.
  - **The draft records the file's blob** (`git rev-parse <commit>:<path>`). `plan load` re-reads it at that
    commit and refuses when it differs, or when the record has none (a draft made before this change):
    draft it again.
  - **At a minor release, docs publishes the release recap** as a report to the architect, which wakes it.
    The architect drafts the next plan (`agent-bus-onboard` §7), and docs never edits the plan.
- **The next plan's skeleton at a release (plan-lifecycle step 3b, spec §A4).** `agentbus plan next draft <path>`
  (master or the architect) writes the next plan for the drafter to finish: the active plan's tasks not done (ids and
  fields kept, `after` cut of the tasks left behind, unused groups dropped), one task per `plan next` item (`pr:<n>` is
  `pr-<n>`, `req:<task>` the task, suffixed `-2`… when the active plan has that id, its title from the item), and the first section of the repository's
  `NEXT-DIRECTIONS.md`, at most 5 items, the acceptance as the check. The goal and every new task's owner are blank, so
  `plan draft` refuses the file until the drafter fills them. It never writes over a file, and writes nothing with no
  plan loaded, a task whose state it cannot read, a corrupt `plan:next` or an unreadable `NEXT-DIRECTIONS.md` (a
  missing one is no direction). `plan draft` over an active plan adds to the question's context the `plan next` items
  the draft leaves out and the unplanned items nobody sorted (or whose sort was undone); a read that failed says
  "not read". The context is not in the question id.
- **`plan-stale` replaced `plan-drift` (plan-lifecycle step 4, spec §A5, the person's answer to Q3).**
  - **When it warns (never a fail):** two cases only, each silenced by a recorded draft of the next plan
    (`plan draft`). The loaded plan has had no open task for `plan.stale_after`, counted from the
    newest done or the load. Or a release tag `vX.Y.0`, newer than the load, closed the plan that
    long ago. Its tasks' states are derived as `plan show` derives them, and a task whose state is
    unknown counts as open.
  - **What it wakes:** master, once per episode (mark `plan-stale`), with a fixed line: "plan
    v0.34 has no open task: ask the drafter for the next plan". An episode is the cases that hold,
    for that load and that tag, so a reload or a new tag is a new episode.
  - **What it reads:** the broker, at Redis time. Its one git read is `git for-each-ref` of the
    dispatch service's checkout, run with `-c core.fsmonitor=false -c core.pager=cat` and its
    output capped; nothing fetches. Tags it cannot read leave the release case unjudged: the check
    reads unknown unless the open-task case already warns.
  - **`plan.stale_after`:** 24h by default, a duration in `config.toml`, the machine's, read on
    each pass.
  - **The old check:** `plan-drift` is gone, with its git-history reading. `agentbus health` lists
    "plan-drift: replaced by plan-stale" once, for one release. Asked for by name, it refuses
    with that line.
  - **The "stale" label follows it:** `plan show` (its header and `"stale"` in `--json`), busmon's
    header item and the Plan tab's header call the plan stale exactly when the `plan-stale` record
    reads warn (`health.PlanStale`): a warn not measured lately is unknown, not stale. The 7-day
    timer (`plan.StaleAfter`) is gone. The label's hint is now "master: ask the drafter for the
    next plan".
- **A person task can say what to run: `command`, shown as "Run:"** (plan-lifecycle-5, §A6). A
  plan file's `person` task may carry `"command": "<the exact command>"`, one line of 1 to 200
  printable characters; `plan draft` refuses it on any other task, and refuses control,
  format (bidi, zero-width) and other invisible characters in it. `plan show` prints it under the
  task (`Run: …`, and `run` in `--json`), `summary`'s Plan line after "waits for you", and
  busmon's plan task page as a Run row, only while the task waits for the person. A wait the
  plan did not write gets a derived command (`plan.PersonCommand`): a merge with a PR is `gh pr
  merge <n>` on GitHub and the PR's URL on GitLab or Bitbucket (delivery.forge and the checkout's
  origin, its host, owner and repository plain `[A-Za-z0-9._-]` or no URL; nothing on a forge with
  no request page, or with no checkout on busmon's machine); an
  open ask is "answer in busmon: For you, ask <id>" and `agentbus answer <id> <question> --choice
  <label>`. Nothing is run for the person: the command is text to read, from a plan the person
  approved.
- **busmon's Plan tab is redrawn (plan-lifecycle step 6a, §B).** (Its rows are now `ux-p2.md`'s.) A row is step, task, agent, state
  and priority, one line each. A task that waits on the one drawn above it gets `├─` or `└─`. The
  order puts in-hand work first, then ready tasks by priority, then waiting ones after what they wait
  on (Concierge's step 1 now comes before step 2). Groups are one line each, several open at a time
  (`ux-p2.md`). `f` filters the tab alone (`ready`,
  `@agent`, words), and Esc clears it. Colours are three (`ready` cyan, `for you` orange, the rest
  plain or dim). The drawer (`p`) keeps its old layout. Step 6b adds the releases overlay, the task
  page's new fields and the timeline; 6c the UNPLANNED section.
- **busmon's Plan tab, step 6b (plan-lifecycle §B4, §B5, §B7).** From 160 columns the strip under
  the list is 6 lines and shows the selected task's timeline, newest last. A task's page adds Spec
  (a plan file's new optional `spec`, a relative path: `plan load` refuses an absolute path, `..`
  or odd characters), Unblocks and Last. The Releases column lists the 5 latest releases, then one
  line per month (Enter opens a month, Esc folds it); a release with no plan file shows `–`, not
  0. The column itself stays until three-tabs step 5 turns it into the side pane.
- **busmon's Plan tab, step 6c (plan-lifecycle §A3, §B8, §B9).** Under the plan, UNPLANNED lists
  `{p}:plan:unplanned`: work merged since the load that no task links, newest first, with the
  merge-queue pass's notice when off-bus PRs were not read. On an item, `a` attaches it to a task
  picked among the plan's rows (Enter attaches, Esc cancels), `n` adds it to the next plan, `x`
  marks it not plan work and `z` undoes its sort; each is the person's sort (`bus.SortUnplanned`,
  as `plan attach`, `plan next add` and `plan ignore` with `--as`), refused in a busmon an agent
  runs and in a stopped project. Sorted items fold away until `d`.
- **The Plan view's bars are thin (plan-progress-bars).** The release bar (30 cells) and each group's bar (12) draw
  a heavy `━` fill over a dim `─` track, the remainder's eighth (`▏`–`▉`) at the leading edge
  (`finedraw.ThinBar`); every bar ends in one column, its `n/m` under the release's, while the line holds it
  (a long tail shortens the release bar first, as before). The fill is green for a done group, else the group's
  state colour (accent in progress, orange waiting for the person, red blocked, green approved); a group not
  started is the track alone. `display.rendering` applies: basic keeps whole `━` cells, a locale without UTF-8
  draws `=` and `-`. A group with tasks done and the rest not started now reads `in progress`, not `not started`.
- **busmon's Plan view, after the person's two reviews (views-redesign §4.1, §4.2).**
  - **The drawer:** gone (board-plan F): `p` and `P` show the Plan tab full screen.
  - **The board:**
    - one header line (the plan, a bar, done/total, what is left and what is for the person), then a
      rule (`planHeader`);
    - only the groups with open tasks are expanded (`▼`), and every finished group folds into one
      line, `▶ N groups done · M tasks`, an item Enter or `d` opens;
    - no blank lines;
    - the rows are aligned (glyph, title, owner, state word, age since the task's newest fact).
  - **Colours:** bars and state words take the state's colour (`planStateWord`, `planGroupState`):
    orange waits for the person, blue in progress or in review, green approved, grey done, red
    blocked. `‖` marks a task waiting on another.
  - **The strip:** the selected task's detail is a strip under a rule at the bottom (`planStrip`).
    It shows at every tier but the narrow one: in the tab through `listState.SetBottom`, and in the
    drawer through `pageRows`. Its last line holds the keys, said once (`planStripKeys`): the tab's
    frame has no footer then, and with a fold selected the strip keeps its rule and its keys.
  - **Sizing:**
    - The tab takes the lower zone's full height (plan-tab-r3): no Activity under it. What arrives
      in Activity meanwhile is counted on its tab, `1 Activity · 3 new` (`tabNotes`, from the feed's
      `seq` when Activity was last drawn, `activitySeen`: never while the idle view or a page
      covers it, `activityOnScreen`); a too narrow bar drops the note first.
      One blank row sits between the tab bar and the header line.
    - The drawer's free height goes to the active tab under it (`fitDrawer`, the layout's
      `Drawer`), but not when that tab is the Plan.
  - **Releases list (plan-tab-r3 item 5; an overlay since board-plan F):** `V` opens it over the
    Plan (`withReleases`, the layout's `Side`), never a column, never in the Tab order. Its rows: next
    with the decided ideas, the loaded plan highlighted, then the release tags newest first with
    their date and their plan's planned task count (a plan file holds no completion, so never
    "done"). Enter opens a release's plan read only (`ovRelease`). The source is the project's
    checkout on this machine (`projectCheckout`): `git for-each-ref` on `vX.Y.Z` tags and
    `docs/plans/*.json` decoded leniently, read every 5 minutes at the requests' cadence
    (`readReleasesDue`). A tag `vX.Y.0` closes plan `vX.Y`; a patch closes none. A busmon with no
    checkout here lists next and the current plan only.
  - **Lists:** a `ListItem` with `Wide` is drawn from the gutter. The tab removes a task row's mark
    with `dropCells` (two cells), because `FitLine` can merge the mark with a blank glyph.
- **The plan's writes are master's (broker-hardening step 4, ACL answer b).**
  - **Refused to other agents:** `agentbus plan load`, `link`, `done`, `note`, `ignore` and `clear` refuse
    another agent's environment (`AGENT_BUS_AGENT` other than master), and so do `attach` and `next add|drop`.
    A process under another registered agent is refused too, whatever its environment says.
  - **Still open:** master and the person; `plan show` to everyone. `plan priority` keeps its
    person-only rule.
  - **docs' delivery:** when docs (or any deliverer but master) delivers, its plan link becomes a
    directive to master carrying the command to run (`agentbus plan link <task> --pr <n>`).
  - **Where the barrier is:** the broker's ACL. `bus.ACLRules` gives the `agent` user no write on
    `{p}:plan`, `{p}:plan:facts` or `{p}:plan:ignore`, and that is enforced only with
    `broker.acl=on`. With it off the CLI's refusal is a courtesy: an
    agent calling the bus functions directly is not stopped.
- **busmon, after a project switch (M, o; project-switch-ux, PR 1).**
  - **Back:** `B` goes back to the project the switch left. The switch passes `--from=<p>`, so `B`
    toggles between the two.
  - **Stopped project:** when the project you switched to has no running dispatch, a banner under the
    header says "stopped project · read-only", with `S`, `M` and `B`.
  - **`S` starts its services:** it runs `agentbus service start` (dispatch, then missions), after a
    y. The agents stay down. It is the person's act, refused from an agent's environment, as `X`
    is.
  - **The stopped project is read-only:** while the banner shows, every write is refused with
    "stopped project: read-only, S starts services". That covers sends, answers, priorities,
    ideas, forget, resume, agentbus runs, settings, the notification set-up (notify.toml and
    config.toml's notify.*), the palette's follow, attach and the Projects page's delete. `S`,
    its y/n and navigation still work. It lifts as soon as dispatch runs.
  - **`o` alone still starts nothing.**
- **`agentbus projects` groups projects by state** (`cmd/agentbus/projects.go` gathers,
  `projects_text.go` draws): NEEDS ATTENTION (partly up: something runs and something that should does
  not), RUNNING, UNKNOWN, STOPPED, NOT STARTED (a template the broker has never heard of), LEFTOVERS (no
  template, nothing running); an empty group is not shown. Only NEEDS ATTENTION names what is down and
  the command for it: `agentbus up <p>`, `agentbus -p <p> resume` for a suspended project (a suspend
  stops the services and leaves the agents), `agentbus -p <p> service start` without a template. AGENTS is
  alive/total of the template's agents, plus `n?` for those nothing is known of: never counted dead, no
  more than a parked agent, which left on purpose (3/4 under RUNNING). UNKNOWN exists because the broker
  or the service manager can be unreadable: it is said once at the top, and a project it leaves in doubt
  is not called stopped; so is one whose template is there but does not parse. LAST ACTIVE is `busmon
  --list`'s time. On a narrow terminal the directory is shortened from its start, then dropped, then LAST
  ACTIVE; a pipe gets everything, without colour. `--json` keeps every field and value (its `dead` still
  counts a parked agent) and gains `state`: `attention`, `running`, `unknown`, `stopped`, `not_started`,
  `leftover`. It suggests no command that starts every project at once.
  Over a shared broker a project may live on another host, where its units and pids cannot be seen from
  here (`projects_hosts.go`): a service that host refreshes (`{p}:services`, 20 s) makes it RUNNING, with
  `on <host>: dispatch service` under the row and `elsewhere` in `--json`, and nothing it runs is called
  down here; an agent whose pid may be another host's is unknown, never dead. One that is not seen running
  is UNKNOWN (`last seen on <host>`), never a leftover: nobody is asked to clean up what may live
  elsewhere. With a template here it is STOPPED only when every agent of it is dead here: one never verified may
  live there. A broker that gives those records and not its clock leaves the project UNKNOWN: an old record is not
  a service that runs. An agent of another boot id is of an earlier boot of this host only when it was proved before
  this boot and the template, a unit or the records say the project ran here; with none of them the row
  says it cannot tell. A dispatcher run by hand writes no record: its project is judged by its agents.
- **`agentbus promote approved` works under the broker ACL (promote-noperm).** It used to delete the
  person's proof `{p}:promoteyes:<ask>` (busmon's alone), and master's user got
  `NOPERM No permissions to access a key`. It now records the used ask in `{p}:promote:used`
  (master-only, kept for the proof's life) and deletes only `{p}:promote:open`; the proof expires on
  its own. A script that only reads a key another user owns names it in ARGV, not KEYS: the broker
  checks a script's KEYS for read and write.
- **A role that does not deliver cannot `git push` to the project's repository: git itself refuses (push-lock).**
  At each launch the launcher adds `url.<target>.pushInsteadOf` rules to the client's `GIT_CONFIG_COUNT`,
  `GIT_CONFIG_KEY_n` and `GIT_CONFIG_VALUE_n`, for each remote of the launch folder and the usual spellings of its
  repository, so `git -C`, `sh -c`, a full path or an alias is refused too, feature branches included:
  `'/dev/null/agentbus-push-lock/this-role-does-not-push/ask-master-to-deliver' does not appear to be a git repository`.
  Fetch, pull, commit and worktrees work as before. master, docs and your own terminal push as before; a push you
  type inside a locked agent's client (`! git push`) is refused. Claude Code, codex, grok and agy are locked;
  kimi-cli and other adapters are not. No role with `delivers = true` in `roles.toml`: nobody is locked.
  A remote that could not be locked gives one line at launch: `note: a push to <remote> is not locked for <role>: …`.
  **To turn it off**, for this machine, in `config.toml` (yours alone; an agent's next launch applies it):
  ```toml
  [delivery]
  push_lock = "off"
  ```
  or for one project under `[project.<name>.delivery]`, whose word wins. The denies by text (guardrail-push-deny) stay.
  **It stops an agent that forgets, not one that means to: it is no security boundary**, the forge's branch rules are.
  Not covered: unset variables (`env -i`); an address with user info, a port, other capitals, an ssh host alias, no `.git`,
  or through a symbolic link; a remote added or changed since the launch; a remote whose address may hold a secret (any
  `?`, a user name other than `git` over ssh, a `<helper>::` address) or that only your own git config names: both
  reported at launch. A token written in an address's path looks like a repository's name: it is copied to the
  client's environment and, for codex, its arguments, which every user of the machine can read. Also not covered: codex with `GIT_CONFIG_*` entries of your own and a
  policy that drops them; a write through the forge's API (`gh api`, `gh pr merge`); an observer's session; a tool that
  sets its own `GIT_CONFIG_COUNT`.
- **The automatic update, step 4a: the quiet test and the check pass (quiet-update-auto §4.3,
  §4.5).** `agentbus update --auto --check` finds the release with a fetch that never prompts
  (`GIT_TERMINAL_PROMPT=0`; `GIT_SSH_COMMAND=ssh -o BatchMode=yes` unless the person set one; two
  minutes at most), says why it would not install it (a `docs/releases/<tag>.migrate` in the tag, or a
  failed automatic install of that tag in the history), and judges each project with a running
  `dispatch` or `missions` or an active holder: **in work** when an agent is `working`, an agent's
  status changed under 10 minutes ago (the broker's `TIME`), or a mission is `checking` or
  `integrating`. A read that fails defers (exit 1): it fails closed, holders included (a holder unit or supervised record it cannot read, through the managers' new `HolderUnitsStrict`), and so do a tag or an update history it cannot read. It records `last_check` and the
  `waiting` tag with its first date in `<updates>/auto.json`, and stages nothing. `--auto` alone is
  the person's act (refused under an agent); it installs from step 4b on (see quiet-update-auto-4b). `--auto --yes` is
  refused: `updates.auto = install` is its yes.
- **The automatic update, step 4b: `agentbus update --auto` installs** (quiet-update-auto §4.3 step 5)
  when `updates.auto = install` in `config.toml` (the person's yes given ahead); otherwise it is the
  check pass. A held update lock defers it, an unfinished update stops it (`--rollback` first), a
  skipped release (a `.migrate`, or a failed automatic install of that tag) is not installed, and any
  project in work or unreadable defers it. Then it installs as `agentbus update` does, restarting
  **every** project's running `dispatch` and `missions`, judging each project again right before its
  first restart: one now in work keeps its old services, listed with their `service restart` command,
  and nothing rolls back. A red service rolls the whole update back; the history line's kind `auto`
  with `ok=false` keeps that tag from being retried. Each pass ends in `auto.json`'s `last_pass`
  (installed, current, deferred, skipped, failed, rolled_back). The updater service and its window
  are step 4d; master's notices come with 4c.
- **The automatic update tells master, step 4c** (quiet-update-auto §4.6): each `agentbus update --auto`
  pass sends one report from `updater` to each touched project's escalation target (the project's
  `AGENT_BUS_ESCALATE_TO`, master by default), each kind once per tag or snapshot (`auto.json`'s
  `told`): an install without a wake, to the projects restarted (from, to, the services restarted and
  those left on the old build, the skills changed with their `skill-users` command, the undo); with a
  wake, to every project with services or a holder here, a rollback (the tag is not retried), a failed
  rollback (the manual commands), an interrupted update (`agentbus update --rollback <id>`), and a
  release waiting longer than `updates.max_wait` with the reason of the last pass (`auto.json`'s
  `last_pass.why`: the project and agent in work, or no pass since it was found); without a wake, a
  release that needs a migration. The check pass tells the long wait and the migration too, only with
  `updates.auto = install`. A broker that cannot be reached loses that notice (said on stderr), never
  the update; the history line and `auto.json` keep it. A failure before the snapshot (not staged)
  sends no notice: nothing changed, and the next pass tries again.
- **The automatic update, step 4d: the updater's loop (quiet-update-auto §4.1, §4.2).**
  `agentbus service run updater` is the updater service's process, one per host, no project: every
  5 minutes it reads `updates.auto` and `updates.window` afresh (a change needs no restart) and the
  state file `auto.json`. With `notify` it runs nothing. Inside the window, with no pass finished in
  this occurrence of it (a deferred pass is not finished: the next tick retries it), it runs
  `<bindir>/agentbus update --auto`; outside it, with the last check
  more than 24 hours old, `update --auto --check`, so `updates.max_wait` is counted on a host never
  awake in the window. A window that crosses midnight belongs to the day it starts; a pass or check
  dated in the future counts as none. Each pass is a child in its own process group: stopping the
  loop never kills a pass in flight. A developer build has no updater (it exits 0). Its unit is written
  and started by `agentbus up` from step 4e. Master's
  installed notice now also goes to each project left on the old build (in work at its restart), not
  only to the projects restarted.
- **The automatic update, step 4e: the updater's unit (quiet-update-auto §4.1).** On a managed
  build, `agentbus up` of any project writes and starts the updater when its unit is missing:
  `agentbus-updater.service` (systemd, `KillMode=process`) or `dev.agentbus.updater` (launchd,
  `AbandonProcessGroup`, its output in `<state>/agentbus/updater.log`), running
  `<bindir>/agentbus service run updater --env <config>/agentbus/updater.env`. That env file is
  written from up's shell like a project's (PATH, the broker, the Go variables a build needs), and
  the loop puts it in its environment, so each pass inherits it. One per host: a running updater
  is never rewritten or restarted (an update never restarts it), a stopped one gets its env file
  and unit rewritten and is started (so `up` repairs an updater that stopped on an unreadable env
  file, or whose agentbus moved), and a
  host updated by `agentbus update` gets it at its next `up`. A developer build writes none. Not
  yet: `services.manager = none` (up says so), `setup install` and `setup uninstall`, its line in
  `service list` and `service status`, and the updater health check (step 4f).
  Two limits until then: on Linux the systemd unit has no start at login (launchd's job does,
  `RunAtLoad`), so after a reboot run `agentbus up` to start it again; and a running updater keeps
  its unit and env file as written, so a moved bin dir or a changed PATH needs the updater stopped
  (`systemctl --user stop agentbus-updater`) before the next `up` rewrites them.
- **The drain after an update** (quiet-update-drain): an install (`agentbus update` or `update
  --auto`) that restarted a project's dispatcher runs the installed binary's `holder drain <p> --ask`.
  When terminals are still on an older build, that opens one ask from `updater` in busmon. Its
  question id binds the project, the new holder build and the release tag. Any install voids the
  earlier `auto.json` `drains` records. The updater's loop then runs `update --drains` at every tick
  with a record pending, whatever `updates.auto` says. It reads the answer: `No` drops the record. A
  typed yes runs `holder drain <p> --approved <ask>`, which checks the yes itself: from `updater`,
  this binary's build and tag, typed by the person; exit 2 otherwise; refused for a `dev` build and
  beside `--ignore-background`. The yes is proven by `{p}:drainyes:<ask>`, which busmon writes
  with the answer in one script (`TypedDrainApproval`, busmon's alone: an `aclPersonOnly` kind). The gate
  and the tick require it, matching the answer's question, choice and person, with the broker ACL
  enforced (`MergeACLEnforced`); an agent can forge the answer and its typed reply, never the
  proof. With the ACL off, busmon refuses the yes. Each tick keeps that answered ask readable (`KeepDrainAsk`, its expiry and its proof's pushed a week out): the gate reads who asked, so the yes holds until a newer install. Exit 3 retries the next tick. Exit 0 tells master without a wake.
  Three failures in a row wake master once, and the tries go on. The agents left are reported 24 h
  after the yes, then daily. An ask unanswered past `updates.max_wait` is told once. The second yes
  moves agents whose background state is unknown (nil, or judged unknown), never running work, nor an
  agent whose conversation cannot be resumed (Codex, Grok, Kimi, agy; dev-review D2).
  `holder-draining` stays amber past `limits.holder_drain_stale_after` while that yes is found. `updates.drain = "off"` opens no ask. `updates.drain_timeout` (10m) kills a
  drain child's process group.
- **`agentbus update` removes the old release trees nothing needs** (quiet-update-auto spec §5, the first
  build step). After a successful update, right after the old snapshots, each
  `${XDG_DATA_HOME:-~/.local/share}/agentbus/src/vX.Y.Z` that its clone lists as a worktree is removed
  with `git worktree remove` (never `--force`) unless it is the installed version, a kept snapshot names
  it (a rollback needs it), a holder build of it is still on disk (a unit or a binary copy), or it has
  changes (yours: kept and named). The old holders that neither run nor answer are collected first, so a
  forgotten one does not pin its tree. An unreadable fact keeps every tree, a snapshots directory or manifest that cannot be read or decoded included (an older format's snapshot still pins its trees: its own binary restores it). Nothing else under `src` is
  touched. `agentbus update --list` shows each tree and why it is kept.
- **The automatic update's settings** (quiet-update-auto §6, §7, the second build step; the person's answers):
  `updates.auto` (`notify` by default, or `install`), `updates.window` (`03:00-05:00`, local time, may
  cross midnight) and `updates.max_wait` (7 days), the host's, no env variable. `auto` and `max_wait` are
  set in `config.toml` alone (`agentbus config set` refuses them, busmon shows them); the window is also
  editable in busmon's Shift+C, as the person. **Nothing reads them yet:** the updater and
  `agentbus update --auto` come in the next steps, and busmon's help and the registry say so.
- **A reset is written with its day (quota settings step 1, 2026-11-16).** Every reset and time to come is written
  by `quota.ResetLabel`: `today 13:59`, `tomorrow 13:59`, `Wed 18 Nov 13:59` (the year only when it is not this
  one), in the dispatcher's quota messages (master's warning, an agent's, the drain's announcement), busmon's
  account cards and task estimates, and `agentbus quota`'s RESETS column (`in 23h29m (tomorrow 13:59)`).
  Before, a seven-day window's reset tomorrow read `13:59`, as if it were today's. `display.date_format`
  (Settings, Display: `relative` default, `iso`, `clock12`, a sample of each shown) has no environment variable:
  the dispatch service reads config.toml at each message, so a change applies with no restart. The pace sentence
  under a card wraps instead of being cut.
- **The quota thresholds default to 80 / 90 / 95 (quota-default-thresholds, the person's answer of 2026-12-03).**
  - **What changed:** `dispatch.quota_warn` 85 → 80, `dispatch.quota_drain` 85 → 90, `dispatch.quota_hold` stays 95.
    Every installation takes them at its next update. Values set in `config.toml` (yours, a project's, a provider's)
    are untouched.
  - **An unset drain:** before, it followed the warning. Now it is 90, raised to the warning and lowered to the hold
    in force. A warning set alone at 95 drains at 95, in order, with no fallback to the defaults. A hold set alone at
    85 drains at 85. Only a warning above the hold still breaks the order (the dispatcher then uses 80 / 90 / 95,
    logged once). A provider's own warning or hold moves its own unset drain the same way.
  - **On this host:** `dispatch.quota_hold = 85` in `config.toml` gives 80 / 85 / 85, and busmon's suggestion line
    says drain and hold fire together.
- **Three quota thresholds, per project, read each minute (quota settings step 2, 2026-11-17).** `dispatch.quota_warn`
  (85) warns master and tells agents with work to finish their step; the new `dispatch.quota_drain` ("start nothing
  new above"; unset, it follows the warning: today's behaviour) drains the run, which runs again once every window is
  under it; `dispatch.quota_hold` (95) holds the provider. `warn <= drain <= hold` is a rule: a broken order uses the
  defaults for all three (logged once per episode). A project's own values live in `config.toml`:
  `[project.<name>.dispatch]` with `quota_warn`, `quota_drain`, `quota_hold`, `quota_max_age`, read before the
  project's env file (`AGENT_BUS_QUOTA_*` from the shell at `up`), then the machine keys, then the defaults. The
  dispatch service re-reads them from the files with the readings, every minute, with no restart, and never from its
  own start-time environment; an unreadable `config.toml` keeps the last values. `busmon --delete` (Projects page too)
  removes the project's table. Quota directives and the drain notice, stored and read later, carry the absolute date
  (`resets Tue 17 Nov 13:59`), never "today" or "tomorrow".
- **Quota thresholds per provider (the person, 2026-11-25).** `dispatch.quota_warn`, `_drain` and `_hold`
  stay the defaults for every provider; a provider may have its own in config.toml's
  `[quota.<provider>]` table (`warn`, `drain`, `hold`; any valid provider id, a bus name), per project
  in `[project.<name>.quota.<provider>]`, project first, then the machine's. 0 or unset is the
  default's. The person's alone (busmon's Shift+C, which now also shows the three defaults, or
  config.toml; `agentbus config set` refuses them; no env variable); the dispatcher reads them each
  minute. Shift+C always lists anthropic, google, moonshot, openai and xai, and any other id
  config.toml sets. A provider no usage reader reads (none built in, none in quota.toml) keeps its
  thresholds, shown and inert: Shift+C labels it "(no usage reader)", `agentbus quota` gives it a
  "no usage reader" row. A provider's own value wins over the default wherever each is set. An unset
  drain follows the warning in force (the provider's); a drain the files set stays, raised to a
  provider's warning above it. Broken defaults are the registry's (85/85/95), a provider's own values
  still over them. `warn <= drain <= hold` is checked per provider once resolved: a broken set runs
  that provider on the defaults, logged once (`quota-order` with `provider`). A hold was already per
  provider (only its agents held; master's provider still pauses the project and drains the run).
  `agentbus quota` gains a WARN/DRAIN/HOLD column naming the source of each row's thresholds; with
  `--project` it reads that project's values, else the machine's. `[quota.claude] probe` is another
  key: `claude` is not a provider id.
- **Shift+C's quota thresholds are one table, the Quotas group (quota-settings §9):** after
  Services, rows Default then each provider a usage reader reads, columns warn, drain and hold.
  - **An inherited cell is a dim `·`, never 0.** The detail line under the table gives what
    applies, from the dispatcher's own resolution.
  - **Read-only cells:** a value set in the env, or in busmon's project's `[project.<p>]` or
    `[project.<p>.quota.<provider>]`, shows muted with `set elsewhere`; the per-project cell shows
    the machine value in the detail line.
  - **Folded providers:** those no usage reader reads sit behind `N without usage reader`; enter
    unfolds them.
  - **Editing:** enter edits a cell, enter again writes it and esc cancels. An empty input or 0,
    backspace, or d clears it back to inherit, with no y.
  - **Check before writing:** a write that would put warn ≤ drain ≤ hold out of order is refused
    in one line naming the provider and each level's origin, and nothing is written. The check
    covers the machine-wide set, busmon's project and every project that has a table in
    config.toml. A break already on disk is shown (`← order broken`), never repaired, and does not
    block an unrelated edit. The check runs under config.toml's lock, on the file as it is then:
    every writer of config.toml takes that lock, an flock on its directory, so two busmon editing at
    once never both pass checks that break the order together.
  - **The suggestion:** when two Default levels are equal, a dim line suggests 80 / 90 / 95.
    Nothing is written for it, and the registry's defaults are unchanged (Q9 open).
  - **Unchanged:** the config keys are the same, nothing is migrated, and `H` still opens History
    on this page.
- **busmon's round-3 acceptance tests (`tests/acceptance/busmon`) run only for a PR that has landed
  or is asked for.** Each test runs busmon's built binary in a pty on the disposable test broker. It
  runs when `cmd/busmon/testdata/acceptance-landed` lists its PR (`pr2` … `pr10`, one per line;
  each coder PR adds its own line) or when `AGENTBUS_ACCEPTANCE` names it (`pr3,pr4` or `all`),
  and skips otherwise; a PR so named fails without a test broker rather than skip. A step's check:
  `AGENTBUS_ACCEPTANCE=prN agentbus run --cap --test-broker -- go test ./tests/acceptance/busmon -count=1 -timeout 20m`.
  `tests/acceptance/**` is a guardrail path: a coder never edits it; a wrong test goes back to
  the architect.
- **busmon's Board groups key on the cause word** (board-plan-chat-r3 PR 3,
  §1.1, §3 C1 and C7, §6 Q1 A): the columns are In progress, Review, Merge, Blocked (`d` adds Done; the For you
  column is a line now, `ux-b1.md`).
  Merge holds what is approved; an empty column is narrow. Review no longer
  puts merge-ready cards first. Three or more cards of one column with the same cause word
  (`blocked`, `failed`, `unclosed`, `stale`, `body lost`, `conflict`) fold into one line
  `▸ <word>  n`, whoever owns them; a click or `enter` unfolds it, and `w` on a group nudges only
  when all its cards have one owner. B3's banner is gone: the header's `◆ N for you` stays on the
  Board. A card never draws its row's title: line 1 is the
  task's id, else the agent's name, or `PR <n>` for a merge with no task; the inspector has the title.
- **busmon's Board marks stale blockers and its inspector says what blocks and what to do**
  (board-plan-chat-r3 PR 4, §1.1 "Stale", §1.2, §3 C11 and C12, §6 Q4 A): a card in Blocked for
  more than 48 h shows its age red after `⧗` (`!` without UTF-8). On a Blocked card the Task inspector opens with
  *What blocks* (the card's stage, state and reason, its ⚠ marks, its review count, each item
  waiting on you, the task it waits on; else its owner's message), then *What to do*; a card in progress
  opens with its eight steps, then *What to do*; any other card with *What to do* alone, its words whole
  under its fields. *What to do* is the card's keys exactly as the footer draws them: the card's own keys (`!`, `m`, `y/n/x`, `t`, `w`, `r`, `v`)
  now lead the footer, so a narrow footer drops general keys first, and they replace the drawer's
  old keys line at the box's bottom. On a retro card, `y`, `n` and `x` open the retro's answer page
  with yes, no or later selected; nothing is sent until you answer there. A retro prompt waiting in
  an agent's terminal (an agent waiting with a message whose first word is `retro`) reads
  `y/n/x in the terminal · t go there`: busmon never answers it, and `t` attaches to that terminal.
  On every other card `y` still copies and `x` still closes an untracked thread.
- **busmon's In progress cards show a progress bar read from facts** (board-plan-chat-r3 PR 5,
  §3 C13, §3.1): line 2 is `owner · ▰▰▰▱▱▱▱▱ <step under way>` (`#`/`-` without UTF-8) over eight
  steps, each from one field and never inferred: accepted, branch (the board entry's or the
  request's), commits (`request.Commit`), PR opened (a merge item of that branch; `?` for the git
  fallback, `Number` 0), CI green (`{p}:cihist` at the head, then the item's CI; else `?`), review,
  approved (the ledger's approvals at the head against the class's count, 2 unclassified), merged
  (`closed_on_merge`; a task closed `done` without it shows `?`). The Task inspector lists the
  steps (✓ · ? ✗, `▸` on the one under way) under its fields (over *What to do* for a card in progress). busmon now
  reads `{p}:cihist` beside the merge queue and the verdict ledger with or without a plan. The bar
  stands still: its filled cells go from a light green on the first step to a dark one on merged, each
  step its own shade in every bar; one green in 16 colours, the glyphs alone under `NO_COLOR`.
- **busmon's Queue is one line under the Board, opened or closed** (board-plan-chat-r3 PR 6, §1.4):
  `▸ Queue  16 waiting · 9 other open · 0 requested   Q or click` is always drawn, at 0 too (not in a
  pane too short for one card and a line, nor over the narrow tier's detail). `Q`, or a click on that
  line, opens it with the focus in it, or closes it. Open, the line stays first, then the filters
  (`[` `]`), the table's header and one row per task (task, agent, state, what it waits for), and the
  Board gives up that height, about 40 % of its rows. The maximized mode is gone. A click on a
  task's row does nothing yet; `j` past the columns' bottom reaches the Queue, `esc` leaves it.
- **busmon's Plan draws stacked bars, and a click opens a group** (board-plan-chat-r3 PR 7,
  §1.5; since `ux-p2.md` several groups are open at a time; since `ux-p1.md` the plan's bar is 68 cells after its count, and a group has one under 100 columns only): the summary starts with a 40-cell bar of every task's stage, and each group's line has its own
  of 20 cells: green done, blue in review (`▓` once in the merge queue), green `▒` working, cyan ready,
  red blocked, grey `░` waiting, each stage with a task at least one cell. The counts follow in the same
  colours, and the percent is gone. On a narrow terminal the bars give up cells, then go, then the titles
  are no longer aligned, before a count is cut; without colour each stage keeps its own glyph (`█ ▓ ▒ ─ × · ░`, or `# = + - x . _` in ASCII).
  The opened row stays on its screen line,
  unless its first task would be off screen: then the list scrolls by the least that shows that task, on
  its last line (pr7b). A list too short for both keeps the row. `space` no longer
  opens every group. The wheel's scroll in the Plan now holds between two polls.
- **busmon's chat has no bars, bands or boxes, and asks you in a panel above the input** (board-plan-chat-r3
  PR 8). An agent's message is `● <agent>` with its text under it, yours starts `› `, the time at the right;
  a report is one line, `▸ REPORT · <headline>`. A message over 8 lines shows its first 5 and `▸ n more
  lines`: a click anywhere on it, or Enter on it in History, unfolds it and folds it back; the row a click
  acts on lights up under the pointer. A question is a line in the thread, `◆ <question>  answered 23:03`,
  with your answer once under it, `↳ you 23:03: <words>`. **Under 151 columns the focused item's question is
  in a panel above the input** (from 151, see `uxB3`): `↓` on an empty input, Ctrl+R or a click on it gives it the keyboard, `↑↓` choose
  (nothing is sent), Enter or a click on an option answers, Ctrl+T shows the next question. **Esc puts the
  question off first** (it stays pending and counted; Ctrl+R or Ctrl+T brings it back) **and closes the
  chat on the second press.** A drain, install, retro or promotion question still opens its own page. The
  agent's status is under the input, its three LEDs a space apart. `chat.backgrounds` is now off by
  default; Markdown code blocks have a background and inline code its own colour, everywhere busmon
  draws Markdown.
- **`/cleanup` in busmon settles the work that stands still** (board-plan-chat-r3 PR 9). busmon counts
  the tasks blocked over 48 h, the reviews with no gate open, the plan tasks still in review whose
  request is done and recorded merged, and the plan items with no movement for 7 days (one with no dated
  event is not counted). Past 10, a "Cleanup proposed" item is in For you, the chat and the count;
  opening it, or `/cleanup` at any time, shows what qualifies and sends nothing. **Enter there asks
  master** (recorded as yours, not as words you typed; the chat and your drafts stay as they are),
  which answers with an ask of at most 6 rows, each with its proposed verdict; busmon draws it
  as a table: `y` applies the row's, `n` keeps it as it is, `e` answers in your words, `A` applies every
  row you have seen after a question that names them. Master acts on answered rows only. The table is an
  ask from master whose question ids all start with `cleanup-`; while it is open it replaces the item. A
  row that does not fit the screen takes no `y` or `n`; one that has just come, or that an answer has
  just selected, takes none for half a second, so a held key answers one row.
- **The holder's reaper waits 2 seconds before taking an exited child it did not start.** It
  reaps the orphans a holder inherits as a subreaper. Taking any zombie at first sight raced the
  process's own commands (os/exec), whose `Wait` then failed with `waitid: no child processes`.
  In the test suite, where the release test runs a holder in the same process, that was the
  intermittent failure of git-running tests (`TestPlanDriftRealGit`, `TestMissionCLIRoundTrip`
  and others). An orphan is now reaped once it has stayed a zombie for the grace, keyed by pid
  and start time; a sweep runs every second as well as on each SIGCHLD.
- **Reboot-resume, part 1: the run record (reboot-resume spec §2, `lifecycle/`).** Nothing is
  judged yet, so behaviour is unchanged. Each project's state directory now holds two local
  files, written 0600 and replaced atomically (a temp file, fsync, rename, then fsync of the
  directory):
  - `run.json` (`{"boot","state","cause","at"}`):
    - the dispatch service writes `running` at its first lease, and `stopped` (cause `signal`) when
      SIGTERM or SIGINT ends it, but only over `running` of this boot;
    - `agentbus up` writes `running` before it starts the services;
    - `agentbus down` writes `stopped` (`down`) before it stops them;
    - `agentbus suspend` writes `stopped` (`suspend`) after its pause record and before the stop,
      and puts `running` back when the suspend is cancelled.
  - `unplanned.json` is the automatic-restart counter, `[]` for now. It is created before the first
    `run.json`. The dispatch service never recreates a lost one; `agentbus up` does.
  The boot id is `dispatch.BootID` (Linux `boot_id`, macOS `kern.bootsessionuuid`). Where it is
  unknown (the BSDs), nothing is written. A failed write is said and never stops the command.
- **After a reboot, the dispatch service judges once (reboot-resume A, with holder hardening H1 and H1b).**
  - **The judgement:** once it holds the lease, before any other loop (`dispatch.Config.Reboot`,
    `internal/dispatchsvc/reboot.go`), the dispatch service reads `run.json` (`lifecycle.Judge`) and records
    the verdict in `{p}:reboot` (fenced, at from Redis TIME). Only then does it write `running`, so a
    stop in between judges again. The verdicts are `intentional`, `suspended`, `restarting`,
    `unplanned` (with `why`) and `stopped` (with `why`).
  - **An unplanned stop** restarts the team only when, in order:
    - `services.unplanned_restart` is on (default on);
    - self-repair is `on`;
    - the holder answers within 2 minutes of the dispatcher's start (H1b: polled every 2 s;
      nothing written, counted or relaunched meanwhile; never for `intentional` or `suspended`);
    - the repository is intact (`repoIntegrity`: no `index.lock` in the git directory or a
      worktree's, `git fsck` exits 0 within 5 min, run with `core.fsmonitor=false` and
      `core.hooksPath=/dev/null`; a directory with no `.git` passes);
    - the count, kept in `unplanned.json` and written before anything is relaunched, stays within
      `services.unplanned_max` (3) in `services.unplanned_window` (24 h).
  - **A failed check or the limit:** the project is stopped by a fenced suspend (`by` dispatch;
    the services keep running). A lost or garbled counter reads `unplanned` (`counter missing`,
    `counter not written`), never empty.
  - **Who is told:** the person, once per boot (mark `reboot`); for a restart, master too.
  - **Self-repair** holds every agent (`HoldReboot`) while this boot's record stands with any verdict
    but `restarting`. It relaunches a reboot death as `BeginRebootRelaunch` (an `r`-prefixed attempt:
    the project's pause, never the role's own budget), and deletes the record once every required
    agent is alive (another boot's at once).
  - **Resume:** `agentbus resume` empties the counter.
  - **H1:** with `services.start_at_login` on, `up` and `service login` enable the current build's
    holder with the other services and disable every other build's (`service.HolderLoginStart`).
  - **Not in A:** busmon's popup (B), `services.start_at_boot` (C), and the retirement of
    `suspend.auto_resume` (with B, which replaces it).
- **A failed relaunch names the holder's command; a launch starts only its own role (recovery-hints, 2026-11-16).**
  A self-repair or reload that fails now says `recover with agentbus --project <p> pop <role> [--profile <p>]
  [--resume <session>], or agentbus up <p> --resume`, never the herdr-era `agent-launch <role> <project>` in a new
  pane, which started an agent the dispatcher cannot wake (followed once, it started three agents as master).
  `agent-launch` refuses a role that is not its environment's `AGENT_BUS_AGENT` (typed in master's terminal it
  launches only master; the holder sets each terminal's own) and a `--resume` session that `{p}:resume` records
  for another role. A `--resume` whose records cannot be read (broker down) is refused; a fresh launch reads none.
- **The acceptance tests of the redesign's Board (`uxB1`, `uxB2`, `uxB3`) are in `tests/acceptance/busmon`**
  (`ux_b1_test.go` to `ux_b3_test.go`, what they read on the screen in `ux_helpers_test.go`). The older tests whose
  rule changes ask `inForce` which one to hold. They run when `cmd/busmon/testdata/acceptance-landed` lists the PR (the
  PR that builds it adds its line) or when `AGENTBUS_ACCEPTANCE` names it, and skip otherwise. A PR's check:
  `AGENTBUS_ACCEPTANCE=uxB1 agentbus run --cap --test-broker -- go test ./tests/acceptance/busmon -count=1 -timeout 25m`.
- **A reject carries its findings** (code-intel-suggest §4.1). `agentbus verdict … --finding
  <kind>[,<kind>...] <author> reject`, the kinds fixed in `bus/findings.go` (`missed-reference`,
  `compile/type`, `test-failure`, `logic`, `design`, `style`, `other`). A reject without one, or with
  an empty or unknown kind, is refused and writes nothing; `--finding` on an approve or an
  inconclusive is refused. The rule is `Verdict.validate`'s, so the relay holds a hand-written outbox
  entry to it too: a reviewer with an older agentbus cannot reject through the relay until it is
  updated. The ledger stores `findings` as a JSON array in the list's order; an older entry, or one
  that does not parse, reads as none.
- **busmon no longer depends on tcell** (`remove-tcell`): the theme keeps its colours in its own
  `Color`/`Style` (`cmd/busmon/color.go`, tcell's semantics); the goldens are unchanged. `go.mod`
  drops `gdamore/tcell`, `gdamore/encoding` and `golang.org/x/text`.
- **`report --needs answer|read` (triage-dedupe step 1).** A report says it needs the person with the
  field `needs` (`bus.NeedsAnswer`, `bus.NeedsRead`, `Bus.ReportNeeds`); each `--to` notice carries it too
  (`Bus.ReportNotice`), so `subscribe`'s JSON shows `"needs"` (additive in v1) and `agentbus history` prints
  `report (needs answer)`. Any other value is refused before anything is written, and a value a hand
  write put on an entry reads as none. busmon reads it (triage-dedupe step 2, `triage-by-target.md`): a
  report is a triage item only with `needs`.
- **A request nobody can accept can still be closed.** A tracked request whose body cmd retention
  removed and the history archive does not hold (`availability: missing`), or that expired before anyone accepted it, refuses `accept`,
  and `done` needed an accept, so it stayed open forever (concierge-memory-opinion, 98 h). Its
  target, or its sender (usually master), now closes it with `agentbus request done <task> <why>`,
  unaccepted. The board entry records `closed_unaccepted` (`body missing` or `expired`), and the
  reply goes to the other side. A request whose body is there, in the stream or in the archive, still needs an accept (an archive
  that cannot be read refuses the close: run it again), and the sender never completes one its target accepted. The accept refusal names the command.
- **`rerere.enabled` is on in the shared repository, `rerere.autoUpdate` is not.** Master ran
  `git config rerere.enabled true` once (merge-conflicts spec §3, the person's yes of
  2026-11-21). The cache is shared by every worktree, so a conflict resolved once replays for
  the next agent who hits it. A replayed resolution stays unstaged: the agent still reads it,
  stages it, and runs the tests. Never set `rerere.autoUpdate`, and no agent resolves conflicts
  automatically. `git rerere forget <path>` drops a wrong recorded resolution.
- **The holder unit is capped (cap A) and survives an OOM kill inside it** (agent-resource-limits
  step 1). `agentbus up` writes `OOMPolicy=continue`, `MemoryHigh=60%`, `MemoryMax=70%` and
  `MemorySwapMax=4G` into the holder unit: a kill takes one process, never every agent (on
  2026-11-25 systemd's default `OOMPolicy=stop` stopped the whole unit). The values are the
  person's keys `limits.holder_memory_high`, `limits.holder_memory_max` and
  `limits.holder_swap_max` in `config.toml` (systemd's syntax, `off` for no line), never an env
  variable. They apply live: `up` rewrites the current build's unit when its text changed and
  reloads systemd, which caps the running holder at once, no restart. A limit set below the
  holder's current use makes the kernel reclaim or kill right away. launchd and the supervised
  holder get no cap.
- **`agentbus run --cap -- <command>` runs a command under a memory and a time cap** (agent-resource-limits
  step 2a). It needs no project and must come first on the line (`agentbus -p x run --cap` is refused):
  every word after `--` is the command's own. The command runs in its own process group with
  `oom_score_adj` +500; at the time cap the whole group is killed (exit 137, `killed at time cap`). The
  memory cap is `RLIMIT_AS` inside a holder or without a user manager (virtual memory: a failing
  allocation, not a kill, so `go test -race` needs `--mem off`, allowed only when the person set
  `limits.command_memory = "off"`), and a `systemd-run --user --scope` in a shell no holder runs. The
  defaults are the person's `limits.command_memory` (8G), `limits.command_time` (30m) and
  `limits.command_cpu` (0, none) in `config.toml`; `--mem`, `--time` and `--cpu` only narrow them.
- **Every `go test` the skills, `CLAUDE.md` and `docs/testing-redis.md` give runs through
  `agentbus run --cap` with its own `-timeout`** (agent-resource-limits step 2b): the suite
  `agentbus run --cap -- go test ./... -count=1 -timeout 25m`, a mutant `--mem 4G --time 5m`.
  `TestSkillGoTestLinesAreCapped` fails on a `go test` in a fenced block of those files, or in an
  inline span of a skill, without both. Needs step 2a's `run --cap` in the installed agentbus.
- **`holder-memory` watches the holder unit's memory** (agent-resource-limits step 3a). The holder
  reads its own unit cgroup when described (`memory.current`, `memory.max`, `memory.swap.current`,
  the `oom_kill` count; four small files, no process) and the dispatcher's check warns at
  `limits.warn_at` (80, a percentage like `dispatch.context_alert`; the person's, per host) of the
  unit's cap, or when the kernel OOM-killed a process in it since the last pass; master is told once
  per episode, as for every warn. Unknown: no cgroup (launchd, the supervised holder), "no memory cap
  on this host". The terminal of a kill is unknown until per-agent caps (step 4). Each process of a
  terminal's tree now carries `rss_kb`.
- **`holder-draining` names the drain's age and fails when it lasts** (agent-resource-limits step 3b).
  The detail reads `build v0.33.0: 3 terminal(s), draining for 21h`, the age being the current
  build's holder's (the drain began when it came). Past `limits.holder_drain_stale_after` (6h, the
  person's, per host) the check fails and names the agents still in the old build:
  `agentbus holder drain <project>` relaunches them onto the current build, one at a time
  (`agentbus --project <project> reload <agent>` for one). Never `service restart holder`: it
  restarts the current build and kills its agents. Nothing stops the old build by itself.
- **Each agent's memory and CPU in the observation** (agent-resource-limits step 3c, §5). Each verified
  agent's observation in `{p}:observed` gains `mem_bytes` (the resident memory of its terminal's whole
  tree, the agent's own process included, each process once), `top_bytes` and `top_pid` (its largest
  process's size and pid) and `cpu_pct` (the tree's CPU over the dispatcher's 10 s window, a
  percentage of one core: `180` is 1.8 cores; absent until the window's first sample, so after a dispatcher restart). A host that reads
  no RSS (no `/proc`) publishes no memory. No process name is published, as for `bg_procs` (spec §5);
  a reader on the same host may look `top_pid` up. busmon's columns and master's notice come next.
- **busmon shows each agent's memory and CPU** (agent-resource-limits step 3d, §5). `X` adds
  the `memory` and `cpu` columns to the agents' rows, at every width:
  the agent's terminal tree's resident memory and its CPU over the dispatcher's window (`180%` is
  1.8 cores), from a fresh observation of the agent's current process, a dash otherwise. The agent
  detail adds a Resources line with the largest process's size and pid, and its name only when a
  service record names busmon's own host, so `/proc/<pid>/comm` is the agents' (the observation carries
  no name; busmon through a tunnel shows size and pid). The amber at
  `limits.warn_at` and master's notice come with step 3e.
- **An agent near its memory cap turns amber, and master is told once** (agent-resource-limits step 3e, §5).
  Each agent's observation gains `mem_cap`: its share of its holder unit's cap (the unit's `MemoryMax`
  divided by the unit's terminals; cap B, one terminal's own cap, replaces it in step 4); none when the
  unit has no cap or does not answer. At `limits.warn_at` (80 %) of it, busmon's `mem` cell turns amber
  (busmon reads the setting at start, on its own host) and the agent detail reads `6.0G of 8.0G (75 %)`;
  the dispatcher tells the escalation target once per episode, naming the agent, its use and share, and
  its largest process's size and pid, never its name. The episode is the agent's process: a fresh reading
  below ends it, a relaunch starts another, a dispatcher restart repeats nothing. Sentinel is not woken.
  `holder-memory`'s warn at the cap now names the build's agent using the most: `..., most: coder 21.0G`.
- **`roles doctor` names the host's cgroup mode (resource-limits step 4a).** Its text ends with one line:
  `cgroup mode: scope, memory delegated, kill: cgroup.kill, linger on` when the systemd user manager delegates the
  memory controller (a holder could then cap each terminal in a scope, step 4b), or `soft: <reason>` (no user
  manager, memory not delegated, macOS), and `linger off: holder stops at logout` when linger is off. `--json` is
  unchanged. The new package `cgroot` finds an agent's cgroup (an `agentbus-*.scope` or `holder/agents/<…>`, the
  process in its `client` leaf) and the kill method (`cgroup.kill`, else freeze-and-kill, else none); nothing
  moves a process or starts a unit until step 4b.
- **The scope launch's pieces, not yet used (resource-limits step 4b-1).** `cgroot.ScopeArgv` builds §12.5's
  `systemd-run --user --scope --slice=agentbus.slice --unit=agentbus-<p>-<key>-<role>-<term>.scope -p Delegate=yes
  -p MemoryMax=… -p MemorySwapMax=… -p OOMPolicy=continue -- agentbus agent-enter -- <client>`; the build key's
  characters outside `[A-Za-z0-9._]` become `_` in the name. `agentbus agent-enter -- <client>` (internal, no
  project) moves its own pid into the scope's `client` leaf, enables `+memory +pids +cpu`, and execs the client
  under the same pid; outside a scope it says so on stderr and execs the client uncapped. The holder starts using
  them in step 4b-2.
- **Each terminal in its own scope, cap B (resource-limits step 4b-2, spec §12.5).** On Linux with `systemd-run` and
  `systemctl`, a holder starts each pane as `agentbus-<p>-<key>-<role>-<term>.scope` in `agentbus.slice`, its
  `MemoryMax` and `MemorySwapMax` from the new `limits.agent_memory_max` (`30%`) and `limits.agent_swap_max` (`2G`) in
  `config.toml`, read at each launch (`off`: none). When `systemd-run` ends before its exec (no user manager), the
  pane starts uncapped and the holder's log says `no scope`. The holder stops a terminal's scope when it ends, every
  scope of its build when it stops, and at start sweeps the project's scopes: its own build's, and another build's
  only when that holder neither answers nor runs (a manager that cannot say keeps it, logged `stale?`). This applies
  to a holder of this build, at its next start.
- **`agentbus run --cap` inside an agent's cap B (resource-limits step 4c, spec §6, §12.7).** In an agent's scope
  (or, later, its `holder/agents/<…>` cgroup), the command is born in its own `cmd-<pid>` cgroup beside the
  `client` leaf: `memory.max` from `--mem` (bytes), `memory.swap.max` 0, `cpu.max` from `--cpu`, no `RLIMIT_AS`.
  An OOM kill there is exact: exit 137 with `killed at memory cap <mem>`. What is left in it is killed and the
  cgroup removed on exit. An agent's scope is never escaped with `systemd-run` (before this step, a run inside a
  4b-2 scope took the user-manager row and left caps A and B). A cgroup that cannot be made falls back to
  `RLIMIT_AS`, said on stderr; a soft root changes nothing.
- **A delegated holder keeps its own cgroup tree (resource-limits step 4d-1), dormant until 4d-2.** In a holder
  unit marked delegated (`AGENTBUS_HOLDER_DELEGATED=1`, which 4d-2's unit text writes with `Delegate=yes`), the
  holder moves itself into `holder/self` with its own cap, the new `limits.holder_self_max` (2G, the person's, per
  host), and starts each pane in its own `holder/agents/<project>.<role>.<term>/client` with cap B
  (`limits.agent_memory_max`, `limits.agent_swap_max`, a percentage worked out from RAM), by `CLONE_INTO_CGROUP`;
  no `systemd-run`. A cap it cannot write sets none (both limits back to `max`) and the log says
  `no cap B: <reason>`; a terminal's cgroup it cannot make with cap B is made again uncapped, still the
  terminal's own, said the same way; one it cannot make at all refuses that start: a pane is never born in
  `holder/self`. A setup that fails
  partway is undone, and the holder runs as before. At a terminal's
  end what is left in its cgroup is killed and the cgroups removed. Without the marker nothing changes: scopes as
  in 4b. A nested cgroup that vanishes mid-kill no longer fails the wait.
- **Cap A moves to `agentbus.slice`, and the holder unit is delegated (resource-limits step 4d-2).** `agentbus up`
  writes `~/.config/systemd/user/agentbus.slice` with `limits.holder_memory_high`, `limits.holder_memory_max` and
  `limits.holder_swap_max`, one slice over every holder and every agent's scope on the host; the holder unit
  carries none of them now, and gets `Slice=agentbus.slice`, `Delegate=yes` and `AGENTBUS_HOLDER_DELEGATED=1`,
  so a new build's holder builds `holder/self` and `holder/agents/…` itself (4d-1). A slice limit changed alone
  applies at `up`'s reload. `up` refuses to rewrite a running holder's unit written without `Slice=`/`Delegate=`
  (the same build key re-upped) and writes nothing: drain it or update to a new build. `holder-memory` reads
  the slice once it has memory files.
- **`up` says whether linger is on; the holder's terminal lines carry `AGENT` and `PROJECT` (resource-limits
  step 4d-3).** Under systemd, `agentbus up` prints `linger: enabled` or `linger: disabled`; with `--yes` it runs
  `loginctl enable-linger $USER` itself (`linger: enabled (by --yes)`), and a refusal (polkit) is printed and fails
  nothing. Linger is never disabled. The holder's lines about one terminal (cap B, scopes, a latched screen) go to
  journald through its native socket with `AGENT=<role>` and `PROJECT=<p>`, so
  `journalctl --user AGENT=coder PROJECT=<p>` finds them; without the socket they go to stderr. A holder killed
  outright ends every agent it held (each is reported lost), as before.
- **`agentbus run --cap`'s command starts with its soft open-file limit raised toward the hard one**
  (agent-resource-limits §6, Linux). The helper execs it with a raw `execve` so that nothing allocates
  under its memory cap, so Go's restore of the original `RLIMIT_NOFILE` soft limit is skipped; an uncapped
  command keeps the original. `TestSkillGoTestLinesAreCapped` now also holds `docs/memory/PROTOCOL.md`.
- **A swap outside a role's profiles no longer costs its session on resume
  (resume-record-profile).** `agentbus swap --force` may put a role on any defined profile, and its
  SessionStart hook records that profile in `{p}:resume`; `up --resume`, the self-repair and `holder
  drain` used to refuse such a record (the role started fresh, or was not moved) (master lost its context on 2026-11-16). When
  roles.toml defines that profile for the role on the role's own client, the session now resumes, on
  the role's own profile (`rolecfg.ResumeProfile`, which the holder applies to every resume start): the recorded profile is a broker key and still never picks what runs, and
  up says so. A recorded profile of another client is still refused (its session is not this
  client's), as is one roles.toml no longer defines.
- **`agentbus answer` checks the process tree (retro step 2, spec §5).** Besides `AGENT_BUS_AGENT` and
  `AGENTBUS_TERM_ID`, an answer is now refused when a registered agent is among the caller's ancestors
  (`agentcaller.Refuse`, as `retro request` and `trust` do), and when the ancestry cannot be read; a host
  with no ancestry keeps the variable rule alone. A retro's approval is the person's typed answer, so an
  agent that unsets both variables must not answer in the person's name. Run `agentbus answer` from your own
  shell, or answer in busmon. The limit stays the one person-memory states: the same user can still write
  the stream directly until the broker ACL is on.
- **`request done` may send a retro.** After a done, `agentbus request done` counts the task's friction
  (`bus.TaskFriction`: reject verdicts on the owner's work, CI hand-offs to it, `blocked` and
  `wake-not-landed` events and escalations naming it, from its accept to its done). With any, it sends
  one tracked request `retro-<task>` from `agentbus` to the owner and prints `retro due: retro-<task>
  (…)`; a green task, a repeated done and a retro's own done send nothing. The owner reads `agentbus retro
  evidence <task>` and, with no lasting lesson, closes it with `agentbus retro none <task> "<root cause>"`
  (proposals come in the next step). `agentbus retro request <task>` is the person's own trigger, refused
  from an agent's process tree; it goes to master when the owner is no longer registered. Escalations now
  carry an additive `agent` field: friction reads it, never the text. A retro is known by its request's `retro_of`, never by its name: a real task may be called
  `retro-*`. Its name is `retro-<task>` (a long task: 17 characters and a hash), `-2`..`-9` when another task
  holds that name.
- **A retro's proposals reach the person (retro step 2, spec §4-§7).** The retro's owner files it with
  `agentbus retro propose <task> --file <retro.md>`: a `Root cause:` line and a table `n | lesson | evidence |
  destination | file | change`, 1 to 3 rows. Each evidence id must be in a stream, the verdict ledger or the
  history archive; each file under `skills/<name>/SKILL.md`, `roles/<name>.md` (destination `skill`), `AGENTS.md`,
  `CLAUDE.md`, `docs/memory/lessons/<note>.md` (`context`) and on `origin/<delivery base>`, or absent there for a
  `new skill`; no field may match a credential shape (the refusal names the field, never the value); a row equal to
  a rejected one (file, lesson in lower case with spaces collapsed) is refused (`agentbus retro rejected --file
  <f>`); over `retro.max_per_day` (project setting, default 3) the next is refused: close it with `retro none`. A
  target past `retro.prune_lines` (default 400) adds a note to the ask. The record goes to `{p}:retros` with each
  file's blob id, and its ask opens from the reserved author `retro` (one open at a time, the rest `queued`; never
  master's slot): one question `p<n>` a proposal, `yes`, `no` or `later`, the answers to master, woken. Only the
  person's typed `yes` approves (`RetroApproved`: the answer's reply now carries `qid`, so a yes binds to its
  question; while the ask's record is kept its choice must be yes too; the reply is read from the cmd stream, then
  the history archive, so one trimmed from the stream or reset away still counts; a yes neither proves is
  `unverified`: not applied, and never put on the rejected list; an unreadable archive stops route, it never
  rejects). Master runs `agentbus retro route <task>` once
  the ask closed (or after `retro withdraw <task>`): outcomes recorded, `no` rows stored as rejected,
  `retro-apply-<task>` sent to docs, the next queued ask opened. docs reads `agentbus retro show <task>` and ends
  with `agentbus retro close <task> --pr <n>` (docs alone closes it). `agentbus ask` refuses the author `retro`, and no role may take the
  name.
- **Retros are in the skills now, and busmon starts one (retro step 3).** The agent-bus skill says how an agent runs
  `retro-<task>` (evidence, root cause, at most three proposals, `retro propose` or `retro none`), the master skill
  how master routes a retro once its ask closes (`retro route`, `retro withdraw`; an ended pop's retro comes to
  master), and the docs skill how docs applies the person's approved rows (`retro show`, one commit per proposal
  with `Retro:` and `Approved-By:`, the record under `docs/memory/retros/`, `retro close`). In busmon, `/retro
  [task]` runs `agentbus retro request` after y, on the task named or the request selected on Requests.
- **A retro counts only its task's rejects** (retro-friction-subject): `TaskFriction` (the retro's
  friction, `agentbus retro`) keeps a reject verdict only when its subject is the task name or
  `pr-<task>`; the owner's rejects on other work inside a long-open request's window no longer count
  (a retro once listed 61 where about 8 were its own). A step's own subject (`<task>-1`, `cleaning-5a`)
  is not the task's either. CI hand-offs and stalls are counted as before.
- **A retro yes is proven like a merge yes (retro-peer-approval §6.4, step 1).** When you answer
  `yes` to a retro row on busmon's ask page, busmon also writes `{p}:retroyes:<task>-p<n>-<ask>`
  (only busmon may, under the broker ACL) holding the digest of the question it showed you. With
  `broker.acl` on, `retro route` counts a row as accepted only with that proof, for the person who
  answered and the row's text as it is now: an agent's answer in your name, or a row rewritten
  after your yes, reads `unverified`, never accepted. With the ACL off nothing is proven and the
  check stays as before (your choice for peer mode, Q1). A yes typed outside busmon (the CLI)
  carries no proof. The proof lives as long as the ask (7 days).
  - **A routed row stays bound to your yes.** `retro route` records each accepted row's digest.
    `retro show`, which docs applies from, calls a routed row accepted only while it is still that
    text and, with the ACL on, only while your proof holds; otherwise it reads `unverified · not
    applicable: <why>` and docs leaves it out. A retro whose ask two records name is refused until
    master withdraws the wrong one.
- **A retro row carries its exact text (retro-peer-2).** `retro propose` wants each row's change
  as a patch under the table (`Patch <n>:` and a fenced diff of the file on the base). It checks
  the patch with one parser and with `git apply --check` against `origin/<base>`, then files it
  with its digest. The person's ask shows the patch, so the yes binds those lines.
  - `retro show` prints each row's digest and patch. It reads an accepted row as `unverified`
    whenever its text is not the one approved, whatever the retro's state.
  - docs runs `agentbus retro apply <task>` instead of writing the words. It branches
    `retro/<task>` from the base and commits each accepted row's patch alone, with the trailers
    `Retro`, `Retro-Digest` and `Approved-By`. A file that moved on the base is a conflict to
    report, not applied.
  - A retro filed before this update has no patches: `retro apply` applies none of its rows, and a
    fresh retro proposes them again.
- **A retro row carries its scope and class (retro-peer-3).** The retro table needs a `scope`
  column (`project` or `general`) and takes an optional `escalate` column (`yes`).
  - `retro propose` checks a `general` row on the base. A row whose added text names this
    project, a path of the repository, an identifier of its code, its agents, a person, a bus id,
    a URL or a host is read as `project`; the row stores the kind of hit, never its value.
  - In agent-bus-monitor, the template source, a `project` row aimed at `skills/` or `roles/` is
    refused.
  - Each row's class (`bus.RetroClass`) is printed at propose, by `retro show` and in the
    person's ask: a removed or changed line, a weakening or check word, a protected file or word,
    a hidden character, a mixed-script word or any letter that is not ASCII (an accent too), an
    HTML character reference, an added comment, fence, `<details>`, raw HTML block or link
    reference, more than 3 sentences or 600 characters added. Markdown marks and HTML tags inside a word are removed before the word checks.
    Routing to the peers is the next step: every row still goes to the person.
  - Retros filed before this update have no scope: `retro show` prints none for them.
- `agentbus retro propose` no longer panics with `config: identity.as has no per-project value`: the person's names that narrow a general row (identity.as, person.name) are machine settings, read as every other reader reads them; a name that cannot be read (a config file that does not parse, a value the registry refuses) narrows the row to project, and a test refuses any `config.ProjectValue` on a key that is not a Project key.
- **A verdict's author must be the challenger of the challenge its `--ref` names.** `agentbus
  verdict --ref <id> <author> …` refuses, writing nothing, when `<id>` is open on the reviewer
  and was opened by another agent (the message names the challenger to use); master's and the
  conductor's challenges may name any author, and no ref, or a ref no longer open, is not
  checked. A wrong author used to put the verdict in the wrong agent's ledger, retros and
  wake (reviewer-codex's acl-sync-1 verdicts named coder for coder2's challenge).
- **The retros' rejected list is master's at the broker (security on retro-yes-parser):** it moved
  from `rej|` fields of `{p}:retros`, which every agent could write, to `{p}:retros:rejected`, a
  master-only kind. With `broker.acl` on, an agent's write or delete there is refused (NOPERM):
  only master's `retro route` and `retro unreject` write it. Propose still refuses a repeat by
  reading it. The `rej|` fields an earlier release left are still read until master's next route or
  unreject moves them, once: only a field naming a routed retro's row recorded rejected, with that
  row's file and lesson, is moved; any other (one an agent wrote) is dropped, and from then on no
  `rej|` field is read. The users.acl rules change: run `./setup.sh acl off` then
  `on` so the broker gets them. Until then `retro route` writes a rejection to the old field, so
  the loop keeps working without the new protection, and `retro unreject` is refused, naming that
  remedy. Also fixed: a retro record changed between read and write now retries, as it was meant
  to.
- **A retro answer that says yes in more words** ("1 — yes, apply it (typed=yes). …") is now
  `to confirm`: never applied, never put on the rejected list (only a bare `yes` approves). A row
  recorded rejected by the earlier parser is cleared by master with `agentbus retro unreject
  <task> <n>`: one change removes its rejected field and sets its outcome to confirm, refused
  unless the person's answer reads as a yes with words and the rejected list names that row, and
  unless the holder proves the caller runs under master's own terminal (AGENT_BUS_AGENT=master
  alone is refused).
- **A change to what the roles may do is risky: two approvals, one of them foureyes** (review-class-own-rules, security's
  finding on foureyes-verdict-allow). `roles.toml` (at any depth), `roles/**` and `rolecfg/**` are on
  `review.NeverSmall`. Before, `roles.toml` and `rolecfg/**` were normal and a role's prompt, a `.md`, was docs-only, so
  one approval delivered a change to the approving reviewer's own rules. As the rest of that list, it holds in every
  project: a repository whose own code sits in a root `roles/` (Ansible) now needs two approvals there. An open PR on
  these paths is judged by the new list once the dispatcher and the `agentbus` that delivers it are updated.
  The files that say what the ledger holds of an approval are on the list too, all under `cmd/agentbus/`:
  `verdictcmd.go` (the `verdict` command and the subject it records under), `verdictinconclusive.go` and `relayed.go` (the other two
  ways to the ledger), `verdicthead.go` (the commit it names), `verdictauthor.go` (the author it judges, and both
  providers), `identityguard.go` and `rulesbind.go` (the name it is recorded under, bound to the caller); and the proof
  that binding reads, `dispatch/ident.go` with `ident_*.go`, and `holder/host.go` (the terminals it looks for the caller
  in; the socket paths, wire and server under it are normal). `main.go` still calls `bindRulesCaller` before any command
  and is normal: `TestRulesBindingInMainBeforeTheBus` fails when the call goes. `mission/conductor.go`, which writes a
  skipped review's entry, is on it too. `TestLedgerWritersAreRisky` fails when a new file of the module writes a
  verdict and is not on the list, `TestWhatAnApprovalSaysIsRisky` when a function that decides what an approval says,
  or who says it, moves to a normal file.
- **`agentbus review pick <subject> --author <agent>` names the code reviewer to challenge**
  (review-diversity §2). It picks the first available role that reviews code, in `roles.toml`
  order (foureyes, then reviewer-codex), whose model family is not the author's. The family is
  the author's snapshot provider, or a reviewer's current profile's provider when it is stopped.
  On the shipped manifest a Claude author gets reviewer-codex and a Codex author gets foureyes.
  When none is available, it names one of the author's family with `same-model review` and why
  each other one is not. "Available" means running, or startable by auto-pop, and not quota- or
  login-held. "Running" is what `agentbus agents` shows (`bus.Presence`): a reviewer with a
  snapshot but no live terminal is stopped or lost, not running, and the line says so. When the
  holder can't be read, the declared state counts as running, and the line says that too. It writes nothing, and master still sends the challenge. A role's `reviews` is
  `code`, `security` or `design`. The ui advisors are `design`, so they are never picked for a
  code PR. The defaults are compiled in: `roles.toml` takes a `reviews` key only once a release
  that reads it is installed (the installed loader refuses keys it does not know), as with
  `auto_pop`. A merge queue row with no current approver that reviews code (`reviews = "code"`) of another
  family than the author's shows `same-model review` in `agentbus merge-queue` and on busmon's merge
  card: a security or design approve never clears it, and with `roles.toml` unread none does. The mark is computed
  from the verdicts' recorded providers, and an unknown provider never counts as another family.
  It blocks nothing. The family is declared by the agent, not proven, so it is advice only.
- **Reviewer broker users (`broker.reviewers`, the person's, empty until the relay ships).** With
  `broker.acl` on, a role it names (by its process tree, or by its name with no agent above it) logs in as `rev:<project>:<role>`: it reads its project only (no
  `SCAN`/`KEYS`/`RANDOMKEY`) and writes only its outbox, its inbox's group and its receiver/armed keys; a
  process whose ancestry cannot be read gets `rev:<project>:-`, which writes nothing. Each password
  lives alone at `$XDG_STATE_HOME/agentbus/reviewer-auth/<project>/<role>/redis.env` (else
  `~/.local/state/...`), 0600 in 0700, refused if open, foreign or a link; never in
  `~/.config/agentbus`. `./setup.sh acl on` writes them for every project with a template (run it
  again after adding or removing a project or a reviewer: it adds the missing users live, keeps the
  existing passwords, and deletes a reviewer user no longer made, with its file); `rotate-redis-password` rotates the ones with a file. Master, the concierge,
  observers and delivering roles are dropped from the list: they get no reviewer user, and
  `agentbus config` says so (`acl on` reads `ROLES_TOML`, else the checkout's `roles.toml`, and refuses
  when it cannot).
- **A reviewer's verdict, gate close, report and reply go through its outbox while broker.acl is
  on.** A process connected as `rev:<p>:<role>` writes `{p}:outbox:<role>` and waits up to 10 s for
  the relay (the dispatch service) to answer: applied prints what the verb printed before and
  exits 0; refused prints `refused by the relay: <reason>` and exits 1; no answer prints
  `queued, not applied yet: entry <id> …` and exits 75 (the entry stays and is applied or
  refused later: check `agentbus verdicts`, never resend blindly). `report --task/--done/--action`,
  the `gate close` sweeps and `--as` are refused for a reviewer; `rev:<p>:-` writes nothing. The
  other writes (status, the turn hooks, hand-off…) still go direct until PR 3b, so
  `broker.reviewers` stays empty by default until 3c. A reviewer's ancestry check now reads its
  own project's agents only (its ACL denies listing the others), and the reviewer's user is
  selected only under that reviewer's registered process in the project it connects to: a
  claimed `AGENT_BUS_AGENT` alone, or a reviewer registered in another project, gets `rev:<p>:-`
  (reads only). A reviewer not yet registered with a verified process therefore cannot write
  until 3b relays its first status and prove-session.
- **A reviewer's own writes go through its outbox too (PR 3b).** Under `rev:<p>:<role>`, status,
  the turn hooks' flip, the session proof, `handoff`, `checkback`, `background`, the background
  tasks, the helpers, usage and the resume record are sent by the bus writers themselves to
  `{p}:outbox:<role>` and wait up to 10 s for the relay, so every caller (the CLI, the hooks, the
  peer runner) takes the same path: refused exits 1 with `refused by the relay: <reason>`, no
  answer exits 75 with `queued, not applied yet` (the entry stays and is applied later). A
  write naming another agent is refused before anything is written (`this process writes as
  <role>`); `rev:<p>:-` writes nothing. The relay verifies a status's process on the dispatcher's
  host, so a reviewer's pane is its terminal's, never the payload's. The relay's verdict rule is
  now the CLI's (`bus.ChallengeAuthorOK`): a verdict on a challenge master opened may name the
  change's author. Subscribe on the inbox and the `broker.reviewers` default follow in 3c.
- **The relay applies a reviewer's outbox** (reviewer-acl-user §3, step 2a): the dispatch service (and `agentbus dispatch`) reads `{p}:outbox:<role>` for each role of `broker.reviewers` (master, the concierge, observers and delivering roles dropped) and applies `verdict` (approve or reject, only on an open challenge of that reviewer's gate, its subject and its challenger as the author), `gate-close` (a gate the reviewer opened) and `report` as the reviewer, under its lease. Each entry is answered once in `{p}:outbox:<role>:result` (`applied` or `refused` and why); a refusal is an audit line (action `relay`), never a wake. Step 2b adds `verdict inconclusive` (reported to master, the gate left open), `reply` (to an entry addressed to the reviewer), `status` (its process counts only in the reviewer's own terminal on the project's holder, else the status is recorded without it), the turn flip, the session proof, `handoff`, `checkback`, `background`, `bgtasks`, `helpers`, `usage`, `resume` and the delivery marks, each on the reviewer's own keys only; `context`, `sessions`, `tokens` and `audit` are refused (no agent writes them). The relay also copies each `{p}:cmd` entry addressed to a reviewer into `{p}:inbox:<role>`, which its subscribe reads from step 3 on. The `relay` health check says when an outbox waits (warn past a minute, fail past ten): then nothing that reviewer does is applied. With `broker.reviewers` empty (the default), or `broker.acl` off (any agent could then fill an outbox), nothing runs. An approve must name its head, as the CLI requires (a mission subject's sha when none is given).
- **`./setup.sh acl on` needs every active project's template on the broker's host.** It makes the
  reviewer users only for the projects with a template there (`~/.config/agentbus/projects/<p>.toml`);
  a project active on the broker (any key of its own, as `busmon --list` finds it) with none would have
  them left out on a first `on`, revoked with their password files on a rerun. With `broker.reviewers`
  set, `acl on` (dry run too) refuses that and names the projects, changing nothing: put the template
  there, `busmon --delete <p>` a retired project, or pass `--without-project <p>` to go on without its
  reviewer users. An unreadable broker refuses too. `rotate-redis-password` with `broker.acl` on refuses
  while a live `rev:` user would keep its old password (its project without a template here: the same
  three ways; one no longer made: run `acl on` first). A new project needs `acl on` again on that host;
  the rotation and `update` regenerate nothing.
- **reviewer-codex runs a challenged head's tests without asking (the person's yes, 1797238655356-0).**
  For a review challenge addressed to it, its role (`roles/reviewer-codex.md`) now treats three more
  steps as authorised in advance: its own review worktree at the head, its own disposable test broker
  (`agentbus run --cap --test-broker`) and the test run, all removed afterwards. Every other step still
  asks the person (the read-only `git log`, `git diff` and `git show` of a review never did), and a test still never points at the project's broker. This is the role's text: the
  Codex sandbox or client may still ask you to approve a call it blocks.
- **reviewer-codex runs on `gpt-6.3-astra`, openai's frontier model, at high effort** (the person,
  2026-12-22), through a profile of its own, `codex-review-frontier`. The effort is pinned because Codex's
  default for that model is `low`. Sandbox, approvals and Codex rules file are unchanged. A review uses more
  of the openai windows (`agentbus quota`). The concierge's fallback stays `codex-review`, on `gpt-6-luna`.
  A running reviewer-codex changes at its next launch.
- **Every Claude Code role starts in auto mode but security and infra** (roles-auto-mode, the person
  2026-11-24): coder, coder2, foureyes, architect (and `claude-fable`), sentinel, deploy and docs move
  from `bypassPermissions` or `acceptEdits` to `auto`; security and infra stay `manual`, master was
  already `auto`. Ask rules still prompt and deny rules still block; Claude Code's classifier decides
  the rest, and after 3 blocks in a row (20 in a session) it asks in the pane, which prompt-notify
  rings: a worker can now stop on a prompt where bypass never stopped. Workspace trust is still not
  pre-accepted (Claude Code has no flag or setting for it; first-run-trust option (b) stands), and
  Codex ignores a `-c projects."<dir>".trust_level` override (tried on codex 0.169). reviewer-codex
  runs read-only (its model: the reviewer-codex-stronger note), with `reviewer = "auto_review"` (Codex's `approvals_reviewer`: its
  automatic review answers escalations, the person no longer does; announced as elevated at launch),
  and every Codex agent's status line shows the tokens used (`tui.status_line`).
- **`agentbus roles doctor` reads as a table, notes and a conclusion.** Its columns are as wide as their
  widest cell. A verdict's why, an agy role's risk and a popping role's rules move under the table as
  `notes:`, each named by its agent. Code-intel marks what the person chose as optional (`–`: a role
  left out of `code_intel.roles`, a client it does not serve). With `code_intel.enabled` off, it shows
  one line, and a missing binary is "needed once code-intel is on", not an error. The last line is the
  `conclusion:` (problems, to check, optional and off), after the host's cgroup line. `--json` and the
  exit codes are unchanged.
- **The run, counted (run-budget §2 and §5, step 1).** `{p}:run` (a hash, runtime kind) is written only by the
  merge-queue pass, after its own write, through `bus.FencedRunPass` (fenced, Redis `TIME`): `started_at`,
  `paused_ms`, `seen_at`, `deliveries`, `state` (`running`; draining and stopped come with step 2), `since`, `why`,
  `drains`, and one `d:<head>` per head counted. Each pass judges every approved deciding head within 72 h
  (`mergequeue.RecentApprovedHeads`; the window on the broker's clock, `bus.ServerTime`, as the approvals' times
  are, `undelivered`'s too, and an unreadable clock fails the pass) with the same git test as master-idle (`Delivery`, its cache shared), in every
  mode, local included, after `undelivered`. No record: the first pass that judged them writes one with every
  delivered head as its baseline, counting none; a pass that could not judge them starts nothing and counts
  nothing (the queue's record is unaffected). Each later pass adds `now − seen_at` to `paused_ms` when `{p}:pause`
  held at the interval's start (a suspend, or a pause whose `until` is past `seen_at`) or when the interval is
  longer than three passes (15 min, a host asleep), and counts each head not yet counted once (`HSETNX`).
  `agentbus run` prints the state, the elapsed time and the deliveries against `run.max_duration` and
  `run.max_deliveries` (registry, `0` = no limit, default) and names a limit reached; nothing acts on it before
  step 2. `agentbus run reset` deletes the record, refused when `AGENT_BUS_AGENT` is set (the person only, as
  `deliver` recognises them: defence in depth); the identity guard reads the bare command as read-only.
- **The run drains and stops (run-budget §3, §4 first part, step 2).** On each merge-queue pass, after the run's
  write: `run.max_duration` or `run.max_deliveries` reached moves `{p}:run` to `draining` (`bus.FencedRunDrain`:
  `drains` + 1, the episode `<started_at>:<drains>`), and master gets one waking directive (mark `run-drain`) and
  the person one notice (mark `run-drain-person`), each by its own once-mark, told again on each pass of that state until written (none twice). While it drains, `request send` is
  refused to an agent (`bus.ErrRunDraining`, where the request is published) and allowed to the person (no
  `AGENT_BUS_AGENT`, as `deliver` recognises them: defence in depth); team-stall reads `ok` (`run draining: ready
  plan tasks wait`); idle-master still wakes master for undelivered heads. A run draining for a limit stops
  (`bus.FencedRunStop`) when nothing is in flight (a requested or accepted task, an undelivered head, an open gate (any gate key, a reviewer offline included),
  any gate key, a reviewer offline included; an agent working) or `run.drain_max` (default 2h, `0` = until nothing is in flight) after the drain began: state
  `stopped`, a kind-`run` pause a year ahead (any pause but a suspend replaced), one notice (mark
  `run-stop-person`) listing what was still in flight if `drain_max` cut it short. A pass that could not read the
  queue stops nothing. No quota release lifts the run's pause; `agentbus run reset` (the person) lifts it with the
  record. Quota, for a client that reports it: at `dispatch.quota_warn` each agent on that provider holding work
  (an accepted task, or working) is told once per window (mark `warn:<p>:<window>:<agent>`) to finish its step,
  commit its work on its branch, report what is left and start nothing new; master's provider drains the run
  with `why = quota:<p>` (announced like any drain, never stopped by the pass: the quota's own pause holds the
  project), and the run goes on when that provider is clear (every window under the warn threshold, no hold) or
  its hold is released; a limit reached meanwhile replaces `why`, and the run then stays draining. Not in step 2:
  `{p}:held`, the held directives and the silent client's screen hold (`run.screen_hold_max`).
- **security's review work is allowed outright only where the command is exact**
  (security-allow-rules, the person's typed answer). It ran on a manual profile until security-auto, and
  `[roles.security.tool_rules]` allows only these commands, typed exactly: the full suite in the
  review checkout, `agentbus run --cap --test-broker -- go test -C .worktrees/security-review ./...
  -count=1 -timeout 25m`, with and without `AGENTBUS_RELEASE_GATE=1` (a disposable Redis of its own,
  never the project broker); `go vet` there; removing that checkout; and `git status`, `git diff`,
  `git diff --stat`, `git log --oneline -20`, `git rev-parse HEAD`, `git worktree list`. No
  wildcard: a broad read allow filtered by ask rules was bypassed four times in review, so every
  command with a free argument has no allow rule: adding the checkout (it names a commit),
  `git show`, `git log -p`, `git diff-tree`, `git blame`, a focused test, `git fetch`, the redis
  tools and every bus command among them. Such a command prompted in the manual pane; since
  security-auto, Claude Code's auto mode decides it (it may run it, refuse it or ask). The test allow needs an agentbus with `--test-broker` (#950): an older
  one refuses the flag.
- **security starts in Claude Code's auto mode** (security-auto, the person on the bus,
  `1797194747240-0`: "oui sécurity en mode auto"). `[roles.security]` uses the `claude-opus` profile
  (permission `auto`) instead of `claude-opus-manual`; its exact allow rules are unchanged. A command
  they do not name no longer prompts by default: Claude Code's auto mode decides it. infra and the
  concierge stay manual. Relaunch security (or pop it again) to pick the profile up.
- security's pane no longer stops on a wake: `agentbus subscribe --drain security` and `agentbus gate security` are exact allows, and the launch adds the `agentbus --project <p> …` spelling of its four boot reads (request, board, the drain, gate) with the launch's project only. `verdicts --subject <s>` has no allow rule (a free argument): it prompted in the manual pane, and since security-auto Claude Code's auto mode decides it. Relaunch security to pick the rules up.
- **A popped security pane boots without a prompt** (security-boot-prompt). Its role text now gives its three boot commands exactly, each typed alone, and `roles.toml` allows exactly those: `agentbus status security idle "security online"`, `agentbus request`, `agentbus board` (the project from the launch's `AGENT_BUS_PROJECT`). The old text (`agentbus status idle …`, no name) left the pane to compose its own boot, a chain with `$AGENT_BUS_PROJECT`, which Claude refuses to match against any rule ("A variable in this command can't be checked before it runs"), so every pop waited for you. It was a manual-mode permission prompt, not Claude's first-time auto-mode notice: security launched with `--permission-mode manual` until security-auto. Anything else on the bus (`thread`, `subscribe`, `report`) has no allow rule: it prompted then, and auto mode decides it now.
- **`agentbus request` lists the open requests only**; `--all` adds the done ones (security-boot-requests). Every boot reads the bare list as "what is waiting", and it had grown to every request ever made (hundreds of KB). Security, whose allow rule is the exact command with nothing after it, filtered it with a script and stopped on a permission prompt at every boot. A reader that needs a closed request uses `--all` (with `--json` for every field) or `agentbus board`.
- **security's usual command forms of push, commit, reset, redis-cli, curl and wget are denied,
  whatever auto mode would decide.** Its `[roles.security.tool_rules]` deny `git push`,
  `git commit`, `git reset`, `redis-cli`, `curl` and `wget` beside `agentbus deliver`
  (security-denies): a deny wins over any allow and over auto mode's classifier. The denies match
  command text, not effect: another spelling or another program with the same effect matches
  none; no ask rule matches it; auto mode classifies it and may still ask the person after repeated
  blocks. Forms that pass, examples and not a complete list: `git -C <dir> push`, an env prefix
  (`FOO=1 curl`), a full path to the binary (`/usr/bin/curl`), `sh -c`, `git -c`, `git merge`,
  `git cherry-pick`, `git checkout`, `git restore`, `nc`, a python or bash `/dev/tcp` one-liner.
  Security also reaches the project broker through `agentbus` by design: this is not a sandbox.
  `agentbus verdict --as security` is not denied: security records its verdicts with it, and auto
  mode decides it. A running security pane takes the rules
  at its next pop.
- **The dispatch service's escalation target reaches every check (service-escalate-to).** Under
  `agentbus service run dispatch --escalate-to <agent>` (or `AGENT_BUS_ESCALATE_TO` in the project's env
  file), the stall checks (team-stall notice, clear-stall, review-queue, idle-implementer, plan-drift,
  idle-master), the self-repair watcher and the reboot judge now escalate to that agent, as the loop
  did; before, they still went to master. The foreground `agentbus dispatch --escalate-to` was not affected.
- busmon: the header's dispatch and missions items use a square (■ running, □ off or disarmed), never an agent's round state dot; missions reads "armed" or "disarmed" while the conductor runs. The Agents footer no longer repeats them: it shows only a run's progress ("N running · <change> · tests n/m") while missions run; paused and quota holds stay on header row 2.
- **busmon's Services page lists the project's holders, and `service stop holder <build>` stops
  an old one** (agent-screen-blocked §4, the person's Q5).
  - Each holder line shows its build, whether it runs (`running`, `not answering` when its unit
    runs but its socket does not answer, `inactive`), its uptime when known, and how many agents
    it hosts. They are read on busmon's own machine only.
  - A holder of another build than the dispatcher's that answers with no agent is flagged
    `old build, hosts no agent` with the commands:
    `agentbus --project <p> service stop holder <build>`, then `service gc`.
  - The stop refuses the current build's holder and a holder with a live terminal (`holder
    drain` moves them first), one that answers but cannot be listed, and one whose unit runs but
    whose socket does not answer (it may hold agents; `agentbus down <p>` stops every holder of the
    project, its agents with them), and one whose unit state cannot be read. It never kills an agent;
    `service restart holder --kill-agents` does.
  - When no holder of the dispatcher's build answers, the page says so and names `agentbus up`.
- **A service's log page reads (services-restart-buttons step 1).** F3, Enter on a card: each line has a level (a
  dispatch `escalate`, `blocked` or `unblocked` is attention, `none` muted; a text line saying `failed`, `error` or
  `panic` is an error), a decision reads `action  agent  reason  (rule N)` (the raw file keeps `high_id` and
  `latency_ms`), and the routine `none` decisions are folded (`a` shows them; the title counts them). `f` keeps the
  lines holding a word, Esc clears it. The page reads the log back, `.1` after it, until 200 lines that are not
  routine are found, within 8 MiB. The dispatcher now writes `"ts"` (RFC 3339, local zone) on every line it logs;
  older lines show no time.
- **Restart a service from busmon (services-restart-buttons step 2).** F3, on the dispatch or missions card: `X` asks
  `Restart <kind> of <p>? agentbus --project <p> service restart <kind>. y / n`; `y` runs that command as Z and the
  Projects page's `x` run agentbus (one run at a time, the output in the project's log, its last line the notice),
  and the card is read again when it ends. busmon refuses before asking in an agent's environment
  (`AGENT_BUS_AGENT`) or under a registered agent; the `agentbus service restart` command itself still accepts every
  caller (the sentinel's repair). Refused too: a service on another host (`restart it on <host>`), one not installed
  here, a run already going, and the Redis card (setup's job). Holders stay read-only.
- **busmon captures the attach prefix (settings-key-capture (2)).** In Settings, Enter on "Attach prefix key" arms
  a capture, "press a key…": the next key press is the value, read by its own name in lowercase (`f12`,
  `ctrl+x`), judged at once by the setting's rule (f1-f12 or ctrl+<letter>, not a reserved one) and the
  per-client free-key check, and written only when both pass. A refused key keeps the old value, says why and
  stays armed. Esc cancels; ctrl+c (quits busmon), ctrl+z (suspends), ctrl+s and ctrl+q (flow control) are never
  captured. `e` switches to the text entry, for a key an SSH session or tmux does not pass through.
- **Key names are case-insensitive (settings-key-capture (1)).** `attach.prefix` takes `F12` as `f12`, and
  `Ctrl+G` as `ctrl+g`: in busmon's Settings (Shift+C), in `config.toml`, in `AGENT_BUS_ATTACH_PREFIX`, in
  `agentbus attach --prefix` and in the client profiles' `[keys]` tables. The lowercase form is the one stored,
  whoever writes it. A reserved key (ctrl+c/d/h/i/j/m/q/s/z) is refused in any case.
- **Each setting says when a change applies** (settings-read-when): `live` (busmon applies it at once,
  or a service re-reads it at its next pass or check), `at the next run` (a command reads it each time),
  `on busmon restart`, `on service restart` (read once when dispatch, missions or the holder starts)
  or `on agent restart`; the slowest reader decides. It is `config/applies.go`, beside the registry
  (not in `config/keys.go`, which every settings PR edits), shown last in `agentbus config` (`applies`,
  also in `--json`), in busmon's Shift+C detail, and in the save message, which no longer says "next
  start of busmon" for a key busmon does not read. A service reads its env file when it starts, except
  the dispatcher's quota thresholds and reload policy (`sentinel.reload`), which reload it at each check,
  so an edit there applies live too. A new key needs its entry (`TestEveryKeySaysWhenItApplies`), and when you move a
  read from a service's start into a pass, or back, change its entry; busmon's own switch is held
  equal to the registry by `TestBusmonAppliesAgreeWithTheRegistry`.
- **`./setup.sh update` never runs `git pull`.** It fetches (three tries: a fetch can lose a ref
  lock to an agent's fetch in the same checkout), then `git merge --ff-only @{upstream}`. `git pull`
  merges what FETCH_HEAD marks for merge, and an agent's `git fetch` there rewrites FETCH_HEAD
  between pull's fetch and its merge: "fatal: Cannot fast-forward to multiple branches"
  (setup-update-fetch-race). A branch with no upstream is refused before any fetch.
- **Sibling steps run in series, enforced on the board** (sibling-enforce step 1). Each
  `request review --more` with a recorded base lists its branch in the request's `open_steps`. A
  review of another branch, and the target's `request done` (and `report --done`), judge every listed
  step in the agent's checkout with the dispatcher's own test (ancestor or same tree, squash, rebase;
  the remote tip; else the newer of the local tip and the recorded commit, refused when they diverge)
  and are refused while one is not
  merged; a judged merge leaves the list in the same script step, with a `step-merged` audit line.
  `--branch` is required while a step is open. The merge pass no longer closes a request whose last
  review merges with a step still listed (`parallel`): it steps it back to `accepted` (`open`).
  `agentbus request parallel <task> <reason>` (the sender or the person, never the target; audit
  `parallel`) lifts the review refusal, not done's; `--off` forgets no step. `agentbus request step
  <task> <branch> --abandon <reason>` (same people; audit `step-abandoned`) closes a step whose PR
  closed unmerged. busmon's Board and Plan rows show `parallel: <reason>`.
- **`agentbus deliver --dry-run` prints the change's size class** (single-approval step 1, spec
  2026-11-21-single-approval-design §3.2): from `git diff --no-renames --numstat -z` against the
  merge-base with the base, `size: small: N lines, M files`, `small (docs only)` (every path
  `docs/**` or `*.md`; within the same limits, the person's answer to §6 Q2), or `not small (<reason>)`: over the project's `small_max_lines` or `small_max_files` (150, 5), a binary
  or unreadable row, or a never-small path (`bus/**`, setup, broker and ACL files, secrets, CI,
  `skills/**`, the roles' `roles.toml`, `roles/**` and `rolecfg/**`, and the gate itself: `deliver.go`, the classifier `deliversmall.go`, the rule `deliversingle.go`, its glob matcher
  in `filepick/`, `mergequeue/**`, the files that record a verdict (`review-class-own-rules.md`), `config/**`). The single-approval rule reads it
  (`single-approval-2.md`).
- **One approval for a small change, per project** (single-approval step 2, spec
  2026-11-21-single-approval-design §3.1, §4; the person's §6 answers).
  - **The settings**, in `config.toml`'s `[project.<name>.delivery]` (then `[delivery]`, then the
    default; never an env variable): `single_approval` (`off`, or `small`), `small_max_lines` (150),
    `small_max_files` (5) and `same_provider_ok` (`off`, `docs`, `small`) are the person's:
    `agentbus config set` refuses them. `same_provider_ok` is read from the project's table only (a
    `[delivery]` line is ignored with a warning). `never_small` (globs added to deliver's defaults) only
    narrows the gate, so agents may set it.
  - **With `single_approval = "small"`,** `deliver` accepts one current approval on the head when:
    - no reviewer's latest verdict on the subject is a reject (`reject` or `changes`), on any head:
      an objection is answered by the one who raised it (§6 Q8);
    - the change is small (`size:` in `--dry-run`);
    - the approver is of another provider than the author (an empty provider is never "another"), or
      of the same one and the change is in `same_provider_ok`'s class: `docs` (every path `docs/**`
      or `*.md`) or `small`.
  - **The PR body and the bus** carry `single approval (small: N lines, M files; approved by R)`, or
    `single approval, same provider (small docs: …)`; `--dry-run` prints `approval: …`.
  - **Refusals** say which rule failed. Above the limits, two approvals or the person's yes with
    `--single-approval "<the person's yes, ask <id>>"`, as before. With two approvals nothing is read.
- **"1 approval" in the merge queue** (single-approval step 3a, spec 2026-11-21-single-approval-design
  §4.5): busmon's merge row ends `(1 approval)`, and its page has an `Approvals:` line naming the
  current approver, when the item's head has one current approver: a reviewer's latest verdict on the
  subject, an approve of that head. `bus.CurrentApprovers` (moved from `deliver`) counts it for both,
  and the merge queue's cache gains `approvers` per item (additive; `approvals` still lists every
  approve naming the head, stale and repeated ones included, so its length is no count). A cache
  written by an older dispatch shows nothing until its next pass.
- **One approval in busmon** (single-approval step 3b, spec 2026-11-21-single-approval-design §4.5,
  §4.8): Shift+C's Services group shows the five `delivery.*` single-approval rows with the values
  `deliver` reads for busmon's project (`[project.<p>.delivery]`, then `[delivery]` except for
  `same_provider_ok`, then the default), read-only: edit `config.toml` yourself; `same_provider_ok`
  says "no effect" while `single_approval` is off. When no independent verdict of the last 7 days was
  by a reviewer of another provider (both providers known and different, deliver's own rule), a line
  under the delivery rows and on each merge item's page says so: `... one approval needs
  delivery.same_provider_ok (now off)`, or, with `docs` or `small`, the same fact as information.
  busmon reads that ledger at most once a minute, a page at a time over the whole window (`bus.VerdictsSince`). A merge item's page also shows
  deliver's `delivered on one approval` trace for its head, taken only from a report by master or
  docs (the deliverers).
- **An escalation ends with a `resolved` cmd from the dispatcher** (wake=no, to the escalation target,
  `ref` = the escalation's id): on rule 1's clear, the agent's progress, an identity change, a re-arm,
  and its own pop end's forget; busmon's Now then stops showing it. A new message alone ends nothing
  (the wake record carries `esc_id`). Master's own `retire --forget` sends none, so an escalation of an
  agent retired by hand stays shown until it trims (stale-queue-drain §2).
- **A gone agent's untied queue is drained, not escalated** (stale-queue-drain §3): when its pane is
  gone with its process ended, or it is not registered and not retired, and nothing ties the queue
  (a person's entry, an open ask, request, task, gate or mission, a swap intent, a terminal named for
  it, an entry newer than the judged one or younger than the escalation threshold), the dispatcher
  acks it and tells the escalation target "drained N message(s) for <agent> …: <ids>". Nothing is
  deleted: `agentbus thread <id>` shows each; to have them delivered again, move the group back by hand
  (`XGROUP SETID {p}:cmd <agent> <id before the first>`). Any tie escalates as before.
- **foureyes and security declare their own state without a prompt** (status-allow-wildcard): each
  has one prefix allow, `Bash(agentbus status <role> *)`, and the launch adds
  `agentbus --project <p> status <role> *` for its own project. Another role's status, another verb,
  a chain with a part not allowed, or a `$( )`, backquote, `<( )` or redirect in the text has no
  allow rule (Claude Code 2.1.340, probed): Claude Code's auto mode decides it, for security too
  since security-auto. A "don't ask again" lands in the main checkout's
  `.claude/settings.local.json` and reaches every later pane in the repository, every role's:
  check what it allows before saying yes.
- **`agentbus summary` (status-summary step 2, §3.1, §3.3): where the project stands, read
  only.** `agentbus [--project p] summary [--all] [--json]` prints one line per section: For you
  (counts per kind from `attention`, the definition busmon's For you uses, plus the reports of the
  last 24 hours that ask for the person, never "unread"), Merge (each approved head, its CI red
  checks, or "CI not read (ci.loop off)", never "green"; "not computed" while the dispatch
  service has not computed the queue), Blocked (count, the first two with owner and reason, `+N
  more`), Plan (done/total, in progress, the first task waiting for the person, or "no plan
  loaded"), Team (counts by state, `0 failed` shown; anomalies from the `agent-launch`,
  `self-repair` and `idle-implementer` health records and the quota holds, never recomputed),
  Health (fail, then warn), then the sources line `↳ …`. A section that cannot be read is `? <reason>`
  and the exit is 1; usage is exit 2. Lines are clipped to the terminal, or 100 columns. `--json`
  carries `"v": 1`; `--all` needs no project and puts the projects waiting on the person first.
  The observer may run it. `agentbus status` with fewer than two positionals is now a usage
  error, exit 2, pointing to `summary`.
- Master answers "where are we" from `agentbus summary --json` first, and ends with its sources line (`↳ …`). The dialogue style for anything written to the person is stated once, in `skills/shared/dialogue-style.md`; master's skill points to it, and the concierge's will. An installed skill is a symlink to the repository's `skills/<name>`: its relative link to `../shared/` resolves from the repository directory, as its links to `../../docs/` already do (status-summary step 3).
- **A person's question or note never grants authority (status-summary step 4a).** A cmd entry may carry
  `intent=question` or `intent=note` (busmon's compose modes, a later step). `subscribe --drain` JSON gains
  `intent`, `context` (a chip's `<kind>:<id>`) and `draft_by`, additive in v1; `--brief`, `thread` and `history`
  prefix `[question: answer only]`, `[note]`, `[draft by <name>]` and append `[context <kind>:<id>]`. Any other
  intent value present, an empty one included, reads `unknown`, never as no intent. `bus.Event.Actionable()` (typed
  and no intent at all) is the one authority test: `TypedApproval` refuses a reply with an intent, and a test holds
  every other `.Typed` reader to a reviewed list. The answer guard skips a note and counts a question.
- **Every request names its source (status-summary step 4b).** `agentbus request send` needs exactly one of
  `--ref <id>` (the entry it comes from, the request threaded on it), `--plan <task>` (a task of the loaded plan) or
  `--own "<reason>"` (the sender's own initiative, one line); none or two is the usage line. `--ref` reads the entry,
  and its thread's root, from the cmd stream then the history archive, and refuses one with an intent (the person's
  question or note: `<id> is a question from the person: it starts no tracked work`) or one it cannot read. The
  board entry records `provenance` (`ref:<id>`, `plan:<task>`, `own`) and `reason`; `agentbus board` and busmon's
  request rows show `own: <reason>`. A script or habit that sends requests without a source now fails: add `--ref`
  to the directive, or `--own`.
- **busmon's compose window: a mode and a context chip (status-summary step 4c).** `Ctrl+N` cycles the message's mode:
  directive, question (sent as a directive with `intent=question`: an answer, no work) and note (`intent=note`,
  `wake=no`: read at the next wake). With no recipient a question or a note goes to master. The mode shows at the
  frame's top right, a question or a note in the For you colour, and resets when the window closes. `Ctrl+O`
  (`compose.context_key`: `ctrl+o`, `ctrl+g` or `ctrl+k`, applied live) attaches the row selected under the window
  as a chip in the text's first line (`[PR #841]`, `[board: task]`, `[ask <id>]`); only its id is sent, as
  `context=<kind>:<id>`. Backspace at the text's start removes it, the draft keeps it, and a broadcast with a mode
  or a chip is refused. The counter shows lines, and the runes against the limit only from 90 % of it.
- **busmon's ids as links, and the folded sources line (status-summary step 5a).** On a report's page and in an
  agent's last report, a PR (`#841`), a board task, an ask id and a stream entry id in the text are links, in the
  accent colour. `Tab` chooses the next (`Shift+Tab` the one before; the chosen one is drawn reversed), and `Enter`
  or a click opens its page: the merge queue's change, the task, the question, or the entry while it is in the
  Activity window. One with no page here says so on the flash line. `Enter` with no link chosen does what it did. A
  report's last line starting `↳ ` (master's sources line) is drawn dim and folded to `↳ N sources`; `s` on its page
  unfolds it, one source a line, its ids links too. The technical block's own id is no link.
- **A report's suggested actions (status-summary step 5b).** `agentbus report <self> --action open:<id>` (a PR `#841`,
  an entry or ask id, a board task) or `--action reply:<text>`, up to three, writes the report's additive field `actions`.
  busmon shows them as a bar under the report, `[1] open #841  [2] reply "yes, merge #841"`, on its page and on its For
  you row. On the report's page the number keys run them (its Context lines then open by a click); Enter never does, and
  in For you the digits keep switching tabs. `open` opens at once. `reply` is written only by master (`report master`,
  `AGENT_BUS_AGENT=master`, and from a process under master's verified client, the pid, start and this host's boot id `{p}:agents` holds:
  a variable set by hand in another terminal does not pass; one line, no separator or format character) and offered only on a report
  whose sender is master: it shows the text, the sender and the target, and sends only on `y`, as a directive from the person with
  `human=yes` and `draft_by=master`, never `typed=yes`, so it never passes a typed gate (`TypedApproval`). Each press
  writes one audit line, `open` or `reply` (`draft by master`), with the report's id.
- **A stuck screen rings the desktop once per episode** (`dispatch.stuck_after`,
  `AGENT_BUS_STUCK_AFTER` in whole seconds; default 2 minutes since board item 1, `0` off). A screen counts as
  stuck when it is settled, its client's signature reads it as neither ready, nor busy, nor a
  prompt, and it has not changed for that long in the same process. The ring says
  `<project>: <agent>'s screen has not changed for <d> and is not a prompt agentbus knows
  (<terminal>)`, never "waits on a prompt". It follows prompt-notify's suppressions (a declared
  blocked or waiting, an open ask, a swap, the pause), under its own mark `stuck:<agent>`. A
  client update that changes the idle screen can make several agents of that client stuck at
  once, one ring each. The observation gains `screen_since`, the time of the first reading of
  the current screen; no screen text is written (agent-screen-blocked §3).
- **busmon offers to start the team (reboot-resume §4, narrowed):** when the project's holder answers
  and no agent has a terminal (after a reboot, typically), busmon asks once "Start the team of <p>?";
  Start runs `agentbus up <p> --resume` as from your shell (its output in the project's suspend.log),
  Not now (the default button) asks nothing more until the team was seen up again and leaves
  "team down" with the command on the alert row. Not after `agentbus down` or a suspend (run.json),
  never in a busmon an agent started or a read-only one. `busmon.propose_team_start` (Attention, on)
  turns it off. `services.start_at_login` is different: it starts dispatch, missions and the holder
  at login, with no agent and no one asked.
- **`agentbus run --cap --test-broker -- <command>` brings its own test broker** (verdict-inconclusive
  §7.4): a fresh `redis-server` in `.tb-<pid>` under the working directory (unix socket, or
  127.0.0.1 on a free port when the path is too long), `AGENTBUS_TEST_REDIS_URL` set for the command,
  stopped and removed however it ends; refused (exit 2) with a preset `AGENTBUS_TEST_REDIS_URL`, no
  `redis-server`, the production broker as target, or no PING in 5 s. Reviewer-codex's sandbox adopts
  it with codex-sandbox-network part 1.
- **A folder's trust key stops at `GIT_CEILING_DIRECTORIES`, as git does (tests-tmp-git).** `trust.Key`
  (agentbus up, start and busmon's trust line) never steps up into a folder that variable lists; a
  relative entry is ignored. The test binaries of `trust` and `cmd/agentbus` set it to the temp root,
  so an empty `/tmp/.git` (a sandboxed command's leftover) no longer makes `/tmp` every test folder's
  repository; the release-update gate builds the previous release's archive with `-buildvcs=false`.
- **Every Claude Code launch denies the tools that reach past the team** (Timon evaluation §1.4): `ListAgents`, `SendMessage`, `SendToProject`, `SendToProjectContext`, `RemoteTrigger` and `PushNotification` are in the launch's `--settings` deny, whatever `roles.toml` or your `ROLES_TOML` says; a bare name keeps the deferred tool from loading at all (probed on Claude Code 2.1.337).
  - Why: they message another session of the machine, a cloud agent or your phone, off the bus: no stream records it and no 4-eyes gate sees it. The team talks through `agentbus`, and notifications go through `agentbus notify`.
  - What it costs: an agent can no longer send a follow-up to a subagent it spawned (`SendMessage`); it starts a new one. `AskUserQuestion` stays allowed: you may still talk in a pane. Codex, Kimi and agy launches are unchanged.
- **The Tokens page (U) reads its 7-day column per row** (tokens-layout): each project's sparkline is scaled to its own busiest day, so its shape shows, while the bar beside it compares projects; the right-hand number is the seven days' in+out (`7d total`), and the in/out columns are today's. The sparkline is 14 cells of daily data: `{p}:tokens` keeps one row per day, so a 6-hour resolution would need a bus change, which waits for the person. Bar rows are one line with a blank line between them, and an account window's name (`7d-fable`) is shown in full.
- **A Claude Code launch writes every `Bash(...)` deny and ask again in each form rtk runs a command in
  (tools-t0).** rtk's hook rewrites a command to `rtk <command>` before Claude Code matches its rules,
  and `rtk` is not a wrapper the client strips; its runners `rtk bypass`, `rtk proxy`, `rtk run`,
  `rtk err`, `rtk summary` and `rtk test` run the command after them unchanged. So `Bash(git push * dev)`
  alone no longer matched the push that runs, and an ask such as infra's `ansible-playbook` stopped
  asking. The launch adds `rtk <pattern>` and `rtk <runner> <pattern>` for each, derived from the lists
  (`rolecfg/rtkdeny.go`), never committed, and never an allow. A list holding any `Bash` rule also takes
  the forms that run any command whatever its words: `rtk -*`, `rtk rtk *`, and `rtk <runner> -*`,
  `rtk <runner> rtk *` for each runner, so `rtk run -c "…"` or `rtk bypass rtk git push …` is denied
  (or asked) whole; `rtk bypass <command>` stays outside them. Not covered: a command after a variable
  assignment (`rtk run X=1 git push`) or a wrapper (`rtk bypass timeout 5 git push`, `nice`, `nohup`,
  `env`, `command`), a rename (`cat` → `rtk read`), another rewriting hook, `sh -c`, a
  path to git. grok, agy, Codex and kimi launches are unchanged. The forge's branch protection stops only a
  force-push or a deletion of `dev`/`main`, so for a plain push these launch denies are the barrier.
- **For you holds one item per target (triage-dedupe step 2, `foldLines` in `cmd/busmon/tea_foryou.go`).**
  A merge item is keyed by its PR (`merge:pr:<n>`, else `merge:branch:<b>`), so a rebase keeps it; its
  page still opens by head (`attentionItem.Head`). A line naming exactly one live target (`#<n>`,
  `PR <n>`, a merge item's branch, an ask's id) attaches to that item (its mark, and "needs your answer"
  or "to read" when the line is a `--needs` report); a waiting agent's own newest report folds into its
  wait row. A report is an item only with `--needs`: naming no single target, its own `report:<id>`
  (rank `rankReport`, verb answer or read), replaced by the same sender's newer one naming the same
  targets; `answer` stays until the person writes to its sender, `read` until it is read. A plain
  report is Activity only. The header's unread badge counts Activity's unread marks
  (`activityUnread`), apart from For you's items.
- **An item's page ends with its Context (triage-dedupe step 3, spec §5).** The page of a For you
  item (a merge, an ask, a gate's thread, a waiting agent, a `--needs` report) lists, under its own
  fields, the messages attached to it: a report, directive or notice naming it (#<n>, PR <n>, its
  branch, the ask's id), a
  waiting agent's newest report, or a reply on its thread (its ref is the ask, the gate's challenge
  or the report). Newest first, at most 3, each "<n>  <sender>  <age>  <headline>"; a `--needs`
  report folded into the item comes first and says "needs your answer" or "for you to read"; more
  are counted ("n older in Activity"). `1`-`3` open one in full, and a click does; on an ask's page
  the digits choose an option, so only a click opens them. A page with nothing attached has no
  section. An agent page that is no waiting item's shows none. A page opened from its item keeps it, so
  a `--needs read` report read by opening it still shows its replies.
- **`T` opens a summary of the actions (triage-dedupe step 4, spec §4).** "Triage: N actions", what the
  walk did (answered, sent, read), one line per item in For you's order (as its row: kind, who, text,
  age), then the next plan task. ↑↓ choose, Enter opens the item's page above the summary, the walk at
  that item: `n`/`p` move through the items, a terminal act moves on by itself. Esc on an item's page
  returns to the summary; Esc on the summary ends triage. After the last item, or when the item on
  screen goes (its ask answered elsewhere), the walk returns to the summary, which replaces the end page
  (no skipped count: what still waits is listed). Enter on the plan line opens that task.
- **Activity's unread marks can be cleared in one go (triage-unread step 1).** In Activity, `N` marks read every
  unread line that no triage item holds, after a question (`mark 12 lines read?`); a line arriving meanwhile stays
  unread. `m` toggles the selected line, `z` undoes the last `N` or `m` once. On an agent's page `N` marks that
  agent's lines. A line a triage item holds (its own report, an ask's line, a waiting agent's newest report, a
  `--needs` line naming one item) is never marked: open it from `T`. The filter takes `is:unread` (`@master
  is:unread`). Marks stay this busmon's cache, as opening a line: nothing is written on the bus.
- **Triage's summary counts the unread lines it does not hold (triage-unread step 2).** Under the items, `T`'s
  summary shows `12 unread in Activity, none needs you → u` when Activity has unread lines no triage item holds
  (the set `N` marks); with none, the line is absent. `u` on the summary ends triage and selects the first such
  line in Activity; `u` again walks the unread lines as usual.
- **busmon has one rendering setting, `display.rendering` (`auto`, `fine`, `basic`; tui-rendering step 2).** `auto`
  is `fine` on a UTF-8 locale: bars and gauges draw eighths on a track from 256 colours up (16 colours and
  `NO_COLOR` keep whole cells), and the Tokens sparklines are braille by default now (they were blocks). `basic`
  is the old look. `display.graphs` still works this release, mapped (`block` basic, `braille` fine, `ascii`
  ascii) when `display.rendering` is not set; the settings page says which one decided. A locale without UTF-8
  draws every bar, gauge and sparkline in ASCII, whatever is set.
- **busmon's bars and gauges take colour ramps (tui-rendering step 3).** In `fine` from 256 colours up, each
  filled cell has its own colour along a ramp; in 16 colours the fill keeps one role colour, and `basic`,
  `NO_COLOR` and ASCII are unchanged. The Agents `context` column shows a known context fill as a 10-cell bar and
  its percent: amber from `dispatch.context_alert`, red from `dispatch.context_urgent` (busmon reads both
  at start; it shows the raw tokens only when no fresh fill is known). The account cards' window gauges take
  the usage ramp (amber 80 %, red 95 %). On Tokens the 7-day sparkline is two braille rows (28 cells when the
  row has room), the largest day printed beside it, and more than three projects with no tokens in the week
  fold into one line. The progress bar moves by eighths, and each In progress card in the kanban shows a
  short one.
- **Ctrl+L empties what is being typed in busmon** (ui-ctrl-l; the person, 1798395307989-0). It works in the
  chat, in the window's other uses (an ask's free answer, an idea, a memory), in the one-line input
  (message, palette, filters, the Board drawer's reply box) and in the agent selector's filter. Nothing is
  sent and the thread stays. In the window it is one undo step: Ctrl+Z brings the text back, a pasted
  block whole. A pasted image is its path in the text, so it leaves the message with it; its file stays
  under the attachments and Ctrl+V puts it back. The recipient, the mode and an attached row (the chip)
  are not typed: they stay. In History, Review and Decision the text has not the keyboard: the key
  does nothing. The chat names it in the help only, as Ctrl+Z: its footer has no room left at 120
  columns. The settings' and notifications' fields, the project picker and the typed confirmations
  (merge, promotion, ACL, delete) do not have it: short values, erased with Backspace.
- **An ordinary PR is merged from busmon with `m`, then `y` or a click on `[ Merge ]`** (ui-merge-y, the person's
  answer 1798374075081-0). The word `yes` is no longer typed. A PR that changes a guardrail path (roles,
  permissions, acceptance tests), or whose paths were not classified, still asks for the word `guardrail`.
  - **What never answers:** Enter, `m` (it opens the box), a paste, a held key's repeats, a click outside
    (it closes the box, as `n`, esc and `[ Cancel ]` do).
  - **A key with Alt closes the box, as esc does**, the guardrail one too: a terminal that delivers esc and the next
    key together makes them Alt and that key, so esc then a quick `y` would be read as Alt+y.
  - **Only what is on screen counts:** when the question or a button is cut off, or the terminal is too small,
    `y` and the click do nothing. `y` is judged at the press and again when it acts, 50 ms later.
  - **The PR is looked up again first:** when its head moved, it left the queue or it is no longer ready, the box
    closes and says that nothing was sent. When it became a guardrail change, the box asks for the word.
  - **Keys that arrive within 50 ms of each other are read as a paste**: press `y` alone. For 0.7 s after it, `y`,
    `e`, `s` and Enter are dropped, so a held key or the old `yes`, Enter does not reach the next card.
  - **The record is the same as before:** the proof, one reply to master with `typed=yes`, `said=yes`, and an audit
    line; `agentbus merge approved` checks the same things (one use, that head, its age). `typed=yes` on it now
    means that you answered this question in busmon, not that you typed the word.
- **A paste's line breaks are made one kind by the functions that take it** (ui-paste-cr; `pasteBreaks`, in
  `pasteCompose` and `notifyPaste`). LF, CRLF and a lone CR (what `tmux paste-buffer -p` sends) all give
  the `[Pasted …]` block in the chat, from the terminal or from Ctrl+V; the agent selector's filter and a
  notification field take the first line. A new function that takes a paste calls `pasteBreaks` too.
- **busmon's second line is the state line, on every page** (ui-state-line, mock-up E): the services on
  the left, the quotas on the right. The first line keeps the project, what waits for you, the pause, the
  pilot, the notices, the theme switch and the clock. No row is added.
  - **Signs:** `●` fine, green and still; `!` look at it, with a word; `?` not measured; `–` off or not
    started. There is no check mark. While the bus is down, every other service reads `?`; while the
    dispatcher does not run, Health reads `?` even if its last words were "2 to do".
  - **Quotas:** a held provider says `back HH:MM` after its figure (this replaces `‖ held by quota …`), with
    its day when that is not today (`back tomorrow 14:00`, as `display.date_format` writes it); an old reading
    says `45m old`, a forecast `~2h10 left`. With the bus down the last figures stay, without colour.
  - **When room is short, these go in order:** the icons, the bars, the forecast, the age and a run's tests, all
    but each provider's fullest window, the fine services (`● 3 others`, its dot grey when one of them is), the
    problems' words, the services' names but the problems' (`● 2  ? 1`), then the least used providers. A held
    provider goes last.
  - **The alert line** also says a broker that does not answer (first), and missions that failed, gave up or do
    not run. A health check "to do" is not broken: it has no alert.
  - **On a terminal under 12 rows** the header is one line: the services' short form, and each provider's fullest
    window as far as there is room. A problem named there keeps its click and its label; a count has none.
  - The lsp badge is unchanged (`lsp go`): it takes free room only, after the services.
- **busmon's quick light or dark switch** (ui-theme-toggle): `☾` (dark on screen) or `☼` (light), left of
  the clock on the first line. A click, also over the open chat, or `/theme` (`/` or Ctrl+P) shows the
  other theme at once and writes `display.theme` in `config.toml`. No letter key: `/theme` is the
  keyboard's way, and the one left when a narrow header has no room for the icon.
  - With `display.icons = "nerd"` the icon is the Nerd Font's full moon or sun (`nf-md-moon_waning_crescent`,
    `nf-md-white_balance_sunny`) and a blank cell, both cells clickable; `off` and `agent-font` keep `☾` and `☼`.
  - It writes `dark` or `light`, so it ends `auto`: `C` sets `auto` again.
  - Under `--theme` or `AGENT_BUS_BUSMON_THEME` the screen still switches, but nothing is written: the
    message line names which of the two decides at the next start (a project switch, `/project`, is one).
  - A write that fails leaves the new theme on screen and says it is not saved. On a stopped project
    opened read-only, the switch is refused, as every setting.
  - With NO_COLOR or without true colour the two themes share their colours: the choice is saved, only the
    icon turns, and the message line says so.
- **busmon's unread mark is an envelope (✉), and the badge opens the chat at the oldest unread entry.** The unread
  dot used to be the same glyph as an agent's working LED; it is now U+2709, in Activity's mark column,
  the header badge (`✉ 2 unread`, `✉ 2` below the wide tier), For you and master's last-message line.
  It counts only what is addressed to you by its own fields: an agent that waits for you shows in For
  you, its report to another agent is no longer counted. A click on it, or `u`, opens the chat on the
  sender of the oldest unread entry, scrolled to it; again, the next one, and the oldest after the
  last; with none, a flash says `nothing unread`. An entry no chat shows (a dispatcher's notice, an
  agent with no status, one older than the thread) opens its page. A plain message is read when the
  open chat on master shows it, or when the envelope goes to it in any agent's chat; a report once it
  is unfolded or its page opened; `c` and `master N new` leave a report unread. The envelope never
  sets Activity's filter: while one is on, Activity's title shows `filter: <text>  ×` and a click
  on it clears it, as Esc does. `is:unread` typed after `f` still lists the unread lines.
- **A project folder without Git starts without missions (up-git-repo, 2026-11-16).** A project needs no forge and no
  repository (the person's answer). Only the missions service (the conductor) needs Git, and it used to wait for
  one out of sight (`no Git repository in <dir>: run git init there`, seen only in its state). `agentbus up` (and
  busmon's picker, which runs it) now checks the template's `working_dir` and, without a repository, starts the
  project without missions and says once: `missions: not started: no Git repository in <dir> … To enable it: git
  init <dir>, then agentbus up <p>`. A missions service an earlier up left waiting is stopped. It never runs
  `git init` itself.
- **`agentbus update` reads the release's roles through the release's own binary.** The snapshot and the
  skills check ask the agentbus built in the update's temp dir (`agentbus roles skill-plan --json`, read
  leniently), so a key a release adds to `roles.toml` no longer stops the update from an older binary
  (v0.33 to v0.34 failed: `unknown fields in Codex options: reviewer`). A new binary without that command
  (an older release) leaves the running one to parse the tree, as before. This holds from the release that
  carries it on: an update from v0.34 or older still parses with the old loader, so a new `roles.toml` key
  waits one release after it. The release gate's `TestReleaseUpdateFromPrevious` builds the previous
  release and checks exactly that read.
- **An install names the project services left on the previous build, and restarts them on your yes
  (update-other-projects, 2026-11-16).** Each dispatch and missions service records the build it runs
  (`build` in `{p}:services`, `holder.BuildID`). After `setup.sh install` or `update`, setup asks the installed
  `agentbus service stale` which of this host's running services recorded another build (a record from before
  builds were recorded, or of another process, counts as older), lists each with its
  `agentbus --project <p> service restart <kind>`, and asks once `Restart these N services now? [y/N]`. `--yes`
  and no terminal restart nothing. Holders and agents are never touched. Seen 2026-11-16: three other projects
  kept the old binary after an install. The services started before this build list as
  `no build recorded` until restarted once.
- **busmon U page: inspect the 24h chart, and each agent's 24h.** Enter focuses the chart on its newest 15-minute bucket; ←→ step one bucket, and the line under the chart gives its local start and end and its exact input and output, or "no reading" for a gap the dispatcher's pass did not cover. Esc leaves the inspection before it closes the page. The agents panel adds a 24h sparkline per agent (input + output on that agent's own scale, shape only; the numbers stay authoritative), dropped first when the panel narrows. Without a 24h reading (only daily totals) enter does nothing and the arrows keep next/prev.
- **The U page is the Usage overview** (busmon-usage, PR3): account limits, the 24h chart and the seven
  days side by side, then the open project's agents and the insights: the open project only (the
  all-projects list is gone, and the page no longer scans the keyspace for it). The chart needs `{p}:tokens:q15`: before a dispatcher has written it the chart is left out
  and the seven days take its room; a bucket the pass did not measure is a gap, never a 0. Below 150
  cells the insights go under the agents, below 100 every panel stacks and the page scrolls. The
  agents' bars are each one's share of the project's day (100 % = the whole bar).
- **The tokens pass also writes `{p}:tokens:q15`** (usage overview PR1): the counts of `{p}:tokens` per
  15-minute bucket, the last 24 hours by Redis `TIME` (`_meta.from` is the first bucket), replaced whole
  each pass. A bucket with no field is a measured zero only while `_meta.partial` is false; while a
  restarted dispatcher is still rescanning, every bucket is a gap. busmon's U page reads it for the open
  project only (the 24h chart); the agents' ACL user cannot write it.
- **busmon's Board has a For you line, and no For you column** (`uxB1`, redesign plan §4.1): over the
  columns, `For you 3  T  ◆ merge <title>  ◆ answer <title>  ◆ read <title>`, oldest first; what does not
  fit is counted (`+2 more`). `T`, or a click on the header's `◆ N for you`, goes to the first entry, then
  to the next, wrapping, from any tab; a click on an entry goes to it. An entry with a card selects it (a
  filter that hid it is cleared, and busmon says so); one with none (a report, an agent that waits and holds
  no task, a draft, a promotion, an ask whose task the Board does not hold) opens the chat at it. Neither sends
  anything. A card with an entry stays in its stage's column, amber, first, and never in a group; a blocked
  one goes to Merge or Review when it is there too, else to In progress, as a queued or a done one does, and
  its second line says `blocked` or `done`. A plan task that is yours to decide is in In progress, `◆ yours`.
  The header, the line, the projects page and the calm screen show one number: every entry, so a card with
  two asks counts 2, and master's chat reply on a card counts nowhere (its card has `◆ answer`, not amber).
  "Nothing waits for you" is said only when the asks, the merge queue and the terminals of the agents at work
  were read; else `For you ? not known: questions, merges, coder` names what was not, and a line with entries
  adds `? merges, coder` (more than two agents are counted, `? 3 agents`). Master's last words are over the line, two rows at most. On a short
  screen master's sentence goes first, then the blank rows, then the diagnosis; the line stays to the last.
- **busmon's Board cards carry titles, and a card opens in a window** (`uxB2`, redesign plan §4.2): a card's
  first line is its plan task's title, else its request's first line, else its id. A request's title comes
  from the messages busmon has read since it started, so an old request can show its id. Where the task
  inspector is not drawn, a line under the columns gives the selected card in full:
  `▶ <title>  <owner> · <state> · <id>`. `enter`, or a click on the card already selected, opens the card's
  window over the columns: title, id, group, owner, state, what it waits for, and its actions as buttons that
  name their key; `v` still opens the whole page. Under 80 columns the first `enter` opens the detail, the
  second the window. A card with a question opens on the question, **with no option chosen**: a digit, an arrow
  or a click only chooses, and `enter` sends. On the Board `!` opens the same window, and a retro's `y`, `n`
  and `x` choose in it; no other key does for a retro. In a question's window `v` opens
  the whole question, not the task's page. A window the screen cuts answers nothing and says so; before that
  it cuts a long context, then drops its first line and its buttons (their keys still act). `esc` or a click outside closes and keeps a typed draft; `T` goes to the
  next thing that waits. The whole ask page (from Agents, Activity or `v`) is unchanged: a digit answers there.
- **busmon's chat is beside the page from 151 columns, and `c` opens or closes it** (`uxB3`, redesign plan
  §4.3): on every tab, at the right, `chat.width` percent of the screen (**40 by default, was 60**), 40 cells
  at least, 111 left to the page. It is open the first time busmon starts; open or closed is then remembered in
  busmon's local file. Beside the page it does not take the keyboard: `i`, or a click in its input, does, `esc`
  or a click on the page gives it back, the draft kept. Under 151 columns it opens over the page with the
  keyboard, as before; a resize under 151 closes the one beside, its draft kept, and it is back on a wide
  screen. **`c` is always master's chat; `w` now writes to the selected card's owner**, what `c` did on a card.
  With a question's window open `c` changes nothing and says so. Closed, the footer says `c chat · 2 new`.
  There is one pane at the right: the chat, or with it closed the task inspector, which the Plan now has at the
  right from 149 columns (beside the chat, the strip under the tree). Beside the page a question is one
  line of the thread, `A question waits for you about <task>  ← open`: the line, or `Ctrl+R` while you write,
  opens the card's window, the one place that answers it. A question no card holds
  (about no task, or one with no record) opens in the same window, from there, from `T` and from a click on the
  For you line; under 151 columns `T` still opens the chat at it. `/hide-older` takes the thread's messages off this
  screen and says how many, and whether a question still waits; again, they are back. Nothing is deleted or
  sent, and it is remembered per agent in the local file. The input grows to six lines (was eight).
- **busmon's Plan sets its groups against the states** (`uxP1`, redesign build plan §5.1). The first line is
  the plan's name, `21 of 34 merged` and a 68-cell bar. The word is `merged` only when every done task names a
  merge (a pull request, a delivered ref, or a request the merge closed), else `done`; `K done on the Board, not
  in the plan` stays. Then the Board's own diagnosis; a stall of the plan that it does not say keeps its amber `⚠`
  line. Then `You: one merge, two answers and one task of yours`, not drawn when there is nothing; `? merges`
  after it names a source not read.
  - **Eight columns, each with its total:** merged, merge, review, working, for you, blocked, ready, waits. Each task
    is in one: a merged task stays under merged whatever is asked on it, a merge you can do is under merge in amber,
    any other task that waits for you is under for you, else its stage's column. A group's row has `8/12`, then its
    tasks' numbers, `+3` for those with no room (amber when one of them waits for you). A click on a number opens the
    group and selects the task; one the filter hides is a click on the row. The groups' bars are gone.
  - **By width:** numbers from 120 columns; a count per cell from 100 to 119, or where the chat leaves the page under
    110 cells; under 100 the groups keep their bar and counts in words, and the first line its counts.
  - **The inspector is at the right from 149 columns** (was 120), where the columns keep 110 cells beside it; else
    the strip is under the list.
- **busmon's Plan unfolds, several groups open** (`uxP2`, redesign build plan §5.2). The tab opens with the first
  group that has a task to do. `enter` or a click on a group's row opens or folds it, the row held on its screen
  line; the others stay. **`F`** opens every group shown when one at least is folded, else folds them all. `j`/`k`
  stop only on the rows drawn. The groups open are in busmon's memory only and start again with another plan.
  - **A task's line:** its number (the order in the group), title, owner, state in words, priority mark, age. The
    state: `waits for you: question` (or `merge`, `prompt`, `answer`, `your task`), `in review · foureyes`,
    `blocked · <reason>`, `in progress`, `can start`, `after <title of the task it waits on>`, `merge queue` (a merge
    you cannot do yet), `? state unknown` after a failed read; `+1` counts the ones left out. The age is since the
    request's last change of state, the oldest open review or the oldest question. The tree's `├─`, the columns'
    names and the Impact column are gone: Impact is in the inspector.
  - **`W`** lists the same tasks under what each waits for, each heading with its count: Waits for you, Blocked, In
    progress, In review (the merge queue too), Can start now, Waits for another task; `State unknown` when a read
    failed, `Merged` after `d`. A heading with no task is not drawn. `W` again gives the groups back, the selected
    task's one open.
  - `F`, `W` and `d` keep the selected task selected and on its screen line while the list can scroll. A task that
    leaves the list hands the selection to its neighbour. A filter whose matches are all in folded groups opens
    the first of them.
- busmon's agents are a strip over every tab, one line by default: how many work, are free, held (`!`), not measured (`?`) or off (`–`), then who is held and why. `E` (or a click on a view's word) steps to those held or at work, then to all; the view is kept in busmon's local file. `X` adds the client, messages waiting, memory, processor and flags to the rows. `enter` or a click now opens an agent under its row, with its terminal (`t`), a message to it (`w`) and its page (`v`); `enter` opened the page before. The Board's width no longer folds the agents. Under 80 columns `4` still lists them all, and `enter` there opens the page.
- **A review that could not finish records `inconclusive`, never a reject (verdict-inconclusive step 1).**
  `agentbus verdict … <author> inconclusive "<what could not run, and why>"` (the cause and
  `--ref <challenge id>` required, `--head` optional) is in the ledger and the audit trail and counts for nothing: every reader takes a
  reviewer's latest verdict from its approves and rejects only (`bus.Conclusive`), so it never
  replaces an approve (deliver, the merge queue, single approval, the review queue's owed reviews, the
  onboarding grade). It closes no gate and sends nothing on the challenge's thread (busmon would read
  that as the answer): it publishes a report from the reviewer to master, first line
  `<s>: INCONCLUSIVE (challenge <ref>, head <head8>): <cause>`, then what of the reviewer's stands (its
  latest approve or reject, none, or that the ledger could not be read). `verdicts --subject` shows its line
  with `(counts for nothing: <r>'s approve at <head12> stands)`; busmon shows it muted. An older
  binary reads the value as a reviewer's latest (deliver refuses until the update).
- **`agentbus --version`, `-V` and `agentbus -v` are `agentbus version`** (protocol, then build), read before the
  command only and, like `version`, without a project.
- **busmon's IDEAS lists the idea notes too (views-redesign step 1).** Beside the broker's ideas (`agentbus idea`),
  Work's IDEAS and the Kanban's Ideas card list the notes of `docs/memory/open-questions/` still `proposed` or
  `active` (`memory.OpenQuestions`), read in the project's checkout on this machine: its template's `working_dir`,
  at the ideas' cadence. A busmon with no checkout (a laptop) lists the broker's ideas only. A note shows once: not
  when a plan task names its id or title, nor when a broker idea has its id, its title or the note as its `source`.
  A note's row says `note`; Enter shows its path (its triage panel is step 5), `y` copies its title. Notes that
  cannot be read are said ("the idea notes could not be read"), never "none".
- **busmon's For you no longer says "Nothing expected from you." while decisions wait (views-redesign step 2).**
  With nothing owed but the person's plan tasks to decide (Work's decide rows), the empty For you panel's first line
  reads `N decisions in the plan (3 Work)`, attention role, and the "Next for you" pointer stays under it; an owed
  request keeps its `Owed by you: N requests (Requests)` line, above. "Nothing expected from you." only when nothing
  is counted. The Kanban's cards that wait for you drop the repeated `decide · you`: the first line is the glyph and the title
  (a merge card's `merge PR N`), the second the age and the place (who asks, `#<plan task>`).
- **busmon's Board flags a late or lost tracked request (views-redesign step 3).** One line per task (TASK, OWNER,
  STATE, AGE), the alerts first, oldest alert first, then the open tasks newest first; done tasks are hidden, `d`
  shows or folds them, and the label says `N open · M done (d)`. An ALERT column appears only while a row has one:
  `no acceptance <age>` (requested, not accepted past `board.no_accept_after`, default 30m), `no reply <age>`
  (accepted, no reply past `board.no_reply_after`, default 2h), `body lost` (the request's body no longer in the
  stream, at once); both settings are in Shift+C's Display group, `0` off, applied at once. Enter on a tracked
  request opens its diagnostics (the request's page), on a plain task its task page. The frame's bottom border names
  who acts: `resend (dispatch)`, `cancel/reassign (master)`; busmon changes no request itself. With master's
  terminal gone (or no master entry), an alert row says `master is down; self-repair relaunches it` and
  cancel/reassign leave the footer. Work's `between agents` line still opens the Requests sub-view (its retirement
  waits for the person's decision on the untracked threads, notices, asks and their keys).
- **One Requests view, reached by `r`/`F2` from anywhere (views-redesign step 3b, the person's choice (a)).** `r`
  and `F2` now open the Requests sub-view (every thread: tracked requests, untracked threads, notices, directives,
  open asks, with `d`, `o`, `+`, `-`) from any panel, the Board included; the former read-only Requests page is
  retired. The sub-view is drawn under the tab it was opened from, and Esc, the tab bar and `←`/`→` go back to that
  tab; `d`, `o`, `+` and `-` do the same whatever opened it. Work's `between agents` line now opens the Board
  filtered to the rows between agents (no request to or from the person), its label `between agents · …`; Esc
  returns to Work on that line, and leaving the Board drops the filter.
- **busmon's Plan is the fourth tab, a roadmap (views-redesign step 4a).** `4` (`6` at the narrow tier) is the Plan
  tab, beside Activity, Board and Work (`←`/`→` step across the four); it is no longer an alias to Work's NEXT. `p`
  and `P` still open the same roadmap as a drawer. The tab's frame names the plan and its progress, never a for-you
  count; `d` shows DONE; Enter opens a task, Esc returns to the tab; `r` opened from it returns there. Sections: NOW (in progress, in review, answered,
  blocked), APPROVED (the needed approvals given, waiting for delivery or the merge; folded when empty), NEXT (not
  started and unblocked, the person's decisions among them, read `decide`), LATER (blocked by another task, then the
  low-priority tasks, blocked or not), DONE as a count. NOW and NEXT sort by priority, then file order. A plan task
  may carry `"priority": "high"` or `"low"` (`"normal"` and absent are the same); the row's first cell is `↑` or `↓`,
  else the state's glyph in NOW and `✓` in APPROVED. A task's dependencies read `after <first> +N`; the side panel
  lists them (`✓` when done), the tasks that wait on it (`unblocks`) and its priority. Below the wide tier (under 120 columns,
  no side panel) LATER and DONE fold to a line Enter opens (`LATER 3 · 1 ↑ (enter)`), in the tab and the drawer. A grouped plan keeps its groups, each group's rows in
  the roadmap's order. Raising or lowering a plan task's priority from busmon (`+`/`-`) is step 4b, not built.
- **A plan task's priority is the person's, on the broker (views-redesign step 4b).** `agentbus plan priority <task>
  high|normal|low --as <person>`, or `+`/`-` on a plan task in busmon (the Plan tab, the drawer `p`, a task's page),
  records it with the plan's facts in `{p}:plan:facts` (one script; `normal` is stored too, so it wins over the plan
  file's `priority`; the task's fact time is kept, since a priority is no progress; a reload keeps it while the task
  stays in the plan). The Plan reads the person's level over the file's. An agent is refused, as for `request
  priority`, and `roles.toml` denies `Bash(agentbus plan priority*)` to agents as a second layer. `request send`
  starts the request for that task at its level, read when it is sent: the plan task is the one whose `board` field
  names the request's task, else the one with its id and no `board` field. A request already sent keeps its own
  level (the command says so and prints the `request priority` line that moves it; nothing for a done request). The
  v0.29 plan's three `LOW:` titles are now `"priority": "low"`: a running plan takes it at its next `plan load`.
- **A title no longer hides an agent's screen (vt-osc-title, 2026-11-16).** x/vt v0.1.0 honours 8-bit C1 controls
  inside a string sequence: a byte 0x80-0x9F in an OSC, DCS, APC, PM or SOS payload ends or breaks it, and the rest
  is printed. Claude Code's turn-end title `✳ <project>:<agent>` (E2 9C B3, 0x9C is ST) landed on its input line,
  its ready signature failed, and the dispatcher deferred `agent unknown` until someone attached. `screen`'s
  `stringFilter` (strfilter.go), before x/vt and stateful across chunks and writes, drops every OSC 0/1/2 title
  and every string sequence whose payload holds such a byte (OSC 9 and 777 notifications with a glyph, an APC or
  DCS); everything else passes byte for byte. The holder tells every terminal it starts `TERM=xterm-256color` and
  `COLORTERM=truecolor` (what x/vt emulates), after its own environment and before the role's (a role's `TERM`
  wins): a service runs with `TERM=dumb`, and Claude Code under it drew its dim placeholder and prompt suggestions
  unstyled, which the ready signature reads as typed text. Agents started before the fix keep `TERM=dumb` until
  they are started again. The health check `screen-unknown` (For you, `agentbus attach
  <agent>`) names each agent declared idle whose screen the dispatcher has read `unknown` for 10 minutes
  (`health.ScreenUnknownAfter`), among the clients with a ready signature only: such an agent cannot be woken.
- **The wip limit in busmon (wip-limit §3.5, step 3).** busmon reads `board.wip_limit` for the shown
  project (`[project.<name>.board]`, then `[board]`; again on a project switch) and stamps each poll's
  agents with their in-flight requests: tracked, `accepted`, the agent the target (review, blocked and
  queued are not counted). The Agents row carries `wip n/m` among its flags, in the attention role at
  the limit, nothing at 0 or with none held; the agent's page an **In flight** row with each request's
  age, one past `board.no_reply_after` marked as the Board marks it; a queued request to an agent at
  its limit reads `waits: <agent> at wip limit` on the Board and in the Requests view. Saving the key
  in Shift+C restamps the rows at once and flashes `wip limit n: applies at each agent's next accept`.
  busmon only shows the limit: the bus enforces it at a first accept.
- **`board.wip_limit`: the work-in-progress limit's setting** (wip-limit r2 §3.3; the person's answers):
  requests an agent may hold accepted when it starts a new one, default 2, 0 no limit; per project
  (`[project.<name>.board]` over `[board]`), no env variable. **The person's alone, from busmon's
  Shift+C or `config.toml`:** a new `PersonEdit` flag makes `agentbus config set` and `unset` refuse it
  ("set it in busmon (Shift+C) or config.toml"); busmon's settings page writes through
  `config.SetAsPerson` / `UnsetAsPerson`, which no other package may call (a test scans for them).
  `PersonOnly` keys (`backup.after_*`) stay read-only in busmon. **Enforced by `agentbus request accept`:** a first
  accept is refused while the agent holds that many requests `accepted` (naming them). A resume, and a first accept of a request the person marked `high`, are never
  refused; once accepted, a `high` or resumed request still counts as held, like any `accepted`
  one. A request in `review` or `blocked` is not `accepted`, so it does not count. `agentbus request
  review <task> [--branch <b>] [<note>]` marks a step in review. `request send` to an agent at its
  limit is queued with one line on stderr naming what it holds and the agents under their limit. The
  row's detail text in Shift+C says what the value implies. **It is on by default (2):** upgrading
  enables the limit at once; `0` turns it off.
- **The Work tab's Kanban columns are parted by rules like its frame's lines (work-bars-wider).** The rules between
  the columns are drawn in the Work frame's own style, its colour whole while the panel has the focus and faded when
  it has not, instead of the dim line colour; they stay inset one row from the band's top and bottom.
- **busmon's Work Kanban takes colours and a card hierarchy (work-view-polish step 1, idea i29).** Each column has an
  accent on its heading and on its cards' left border `▎`: For you amber, In progress green, Next blue, Ideas a dim
  violet (new role, `purple` on 16 colours); a column that counts no item is dim. A card's title is its first line,
  bold; the agent's name, a badge in a stable colour, and its `#tag` are a dim second line. An idea is one line, its
  title alone. NO_COLOR keeps the same words.
- **busmon's Work Kanban shows an In progress card's stage** (work-view-polish step 2):
  `build › review › merge`, its request's own bright (accepted is build, review is review, a head the
  merge queue holds approved is merge), then its age; a card with a progress bar keeps the bar. A
  working agent with no accepted request shows its request in review; an idle one stays free.
