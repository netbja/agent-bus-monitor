# Operations guide: running a team with agent-bus

**English** · [Français](OPERATIONAL-GUIDE.fr.md)

This guide is for the person who runs the team: starting a project, giving it work, watching it,
merging what it delivers, updating the tools and stopping. The [README](../README.md) covers
installation and what each piece is. `agentbus help <command>` gives any command's exact flags.

In the examples the project is `myapp`. `-p myapp` is short for `--project myapp`; you can
`export AGENT_BUS_PROJECT=myapp` instead.

## 1. The picture

- **Your machine runs, per project:**
  - **the holder**, a user service that hosts every agent's terminal;
  - **the dispatcher**, a service that wakes agents when work waits for them, escalates silences,
    relaunches dead agents and watches quotas, context and health;
  - **the missions conductor**, a service that drives large changes.
- **The agents** (master, coder, foureyes, sentinel, and pop roles on demand) talk over the Redis
  bus.
- **What they never do:**
  - nothing types into an agent's terminal except the dispatcher's one-line wake (and `/clear` after a
    declared hand-off, `/compact` when none comes);
  - the dispatcher never runs repository code.
- **You** watch in `busmon`, answer in busmon, and step into an agent's terminal with `t` (busmon) or
  `agentbus attach`.
- **Closing busmon** or your terminal stops nothing: the services and the agents keep running.

## 2. Start a project

From the project's folder:

```bash
agentbus start              # deduce, show, ask only what is missing, then start and open busmon
agentbus start --dry-run    # the plan only
agentbus start --yes        # take the deduced values
```

`start` deduces the project's name from the folder, your name, and the team, which is the boot roles
or `--roles master,coder,foureyes:review`. It then runs `agentbus up myapp <path>` and opens busmon.

`agentbus up myapp ~/code/myapp` does the same without the deduction, and without opening busmon.
Its useful flags:

- `--as <your-name>`;
- `--resume` resumes the agents' sessions;
- `--escalate-to <agent>` names who gets escalations (master by default);
- `--reload on|propose|off`;
- `--dry-run`.

**What to expect the first time:**

- **The client's trust dialog.** When Claude Code or Codex has never opened the folder, `up` starts that
  client's first agent alone and says which agent waits on its trust dialog. Attach to it (`t` in
  busmon), answer, and its other agents start.
- **busmon needs a project.** Run `busmon -p myapp`. `busmon --list` lists the broker's projects, and
  `busmon --new` the templates.
- **Who you are.** busmon writes as you (`--as`, `AGENT_BUS_HUMAN`, or `agentbus identity set
  <name>`, else `person.name`, then `pilot`).

**Reach an agent:**

```bash
agentbus -p myapp attach master            # F12 then d comes back; F12 F12 sends one F12
agentbus -p myapp attach coder --observe   # watch only
agentbus -p myapp screen coder --lines 20  # its last screen, read-only
```

While you are attached, the last row of your terminal says how to leave (`attach.bar`, on by default).
The prefix key is `attach.prefix` (default `f12`). Kimi and agy roles need `--prefix <key>`, with a
key the client lets through: `f1`-`f12`, `ctrl+<letter>`, `ctrl+\` or `ctrl+]`.

**Grow or shrink the team.** master pops a role when the work needs it. You can do it too:

- `agentbus -p myapp pop architect` adds a role, and `--profile <p>` picks one of its profiles;
- `agentbus -p myapp retire architect` removes it;
- a finished pop is closed by the dispatcher itself.

## 3. Give the team work

| | Small task | Large change |
|---|---|---|
| Size | an hour to a day; one feature or fix | several days; several agents in parallel |
| Who drives | master, in its conversation | the conductor, from a plan in Git |
| What you do | write the request, answer questions, merge | approve the plan, decide escalations, merge |

### A new project: `agentbus init`

For a project with no plan yet, run this in your shell (an agent cannot run it):

```bash
agentbus -p myapp init              # an empty repository
agentbus -p myapp init --existing   # read the repository as existing, even nearly empty
```

`init` checks that the project is set up, starts the architect if it is not running, and sends it
the onboarding. Then:

1. **The interview.** The architect asks you up to 3 rounds of questions in busmon (*For you*). On
   an existing repository it reads the code first and offers what it found as the recommended answer.
2. **The files.** It commits `BUILD.md` (goal, constraints, a checkable definition of done),
   `scripts/check.sh` and a v0 plan on the branch `onboard/<project>`.
3. **Your yes.** The plan shows in the Plan tab as a draft. Nothing runs until you answer the ask
   with a typed yes; an agent's yes, or an edit of the file after your yes, adopts nothing. Master
   then loads the plan.
4. **The grade.** When the tasks are done, a reviewer checks each item of the definition of done.
   `agentbus -p myapp init grade` prints the result item by item. Once every item passes, `init
   wrap-up` has the architect recap and propose what comes next.

`init status` shows the phase and what waits for whom. `init --resume` continues an interrupted
onboarding from its `state.json`, and `init --replace` drops the draft and restarts the interview.
`init keep`, `init forget-answers` and `init --export-answers` handle your typed answers; see
`agentbus init --help`.

**Not done:** this section was written from `agentbus init --help` and the operator notes
(`docs/operator-notes.d/onboarding-*.md`); an onboarding was not run for it.

### A small task: ask master

1. **Write the request in busmon** (`i`), with the goal and how you will judge it done:
   ```text
   @master Add CSV export to the reports page. Done when: an Export button downloads the
   current filter as CSV, with tests, reviewed, delivered as a PR.
   ```
   You can also attach to master and type there.
2. **master dispatches.** coder takes the task, works test-first on its own branch, then challenges
   the reviewers `agentbus review class` names: one, or foureyes and one other when the change
   touches a risky path.
3. **Watch** the board and the activity in busmon. When an agent needs a decision, master asks you
   with a question you answer in busmon (*For you*).
4. **Delivery.** Once the needed approvals name the exact commit, master delivers it, and the PR appears in
   your merge queue (section 5).

### A large change: missions

A change that takes days must not depend on one conversation, so its plan lives in Git:

1. **Ask for a plan, not code:**
   ```text
   @master Plan "auth-v2" as missions: docs/changes/auth-v2/brief.md and missions.json on a
   branch, committed; send me the commit. Do not start it.
   ```
   For a design-heavy change, master pops the architect first.
2. **Review the plan.** Each mission names:
   - its `agent` and its `reviewer` (never the same);
   - its `depends_on`;
   - the `allowed_paths` it may touch;
   - its `test`;
   - a `brief`.
   The change has its own `test`, and optionally `"docs": "docs"` to have the docs agent update the
   documentation at the end.
3. **Load it** at the reviewed commit:
   ```bash
   agentbus -p myapp mission load docs/changes/auth-v2/missions.json@<commit>
   ```
   The conductor then works mission by mission:
   - it sends each mission when its dependencies are in, independent ones in parallel;
   - it checks each delivery (allowed paths, tests green);
   - it opens the review;
   - it merges the approved mission into `change/auth-v2`, never into your base;
   - it runs the change's suite.
4. **Follow it:** `agentbus -p myapp mission status auth-v2`, `mission show auth-v2/t3`.
5. **A blocked mission** (failed tests, a rejected review, too many attempts) goes to master, who decides
   or asks you:
   - `mission retry <change>/<id>`;
   - `mission reassign <change>/<id> <agent>`;
   - `mission skip <change>/<id> --reason …`;
   - `mission abort <change> --reason …`.

   To change the plan, commit a new `missions.json` and load it again. Unchanged missions keep their
   state.
6. **The end.** master gets a `complete` notice, and delivers `change/auth-v2` once it is reviewed.

## 4. Watch the team

**busmon** (`busmon -p myapp`):

- **The header's second line** shows the services on the left and the quotas on the right: `●` fine, `!` look at it,
  `?` not measured, `–` off. `Dispatcher waiting for the holder` says what it says, and `Dispatcher no holder of its
  build` means agents still run on an older build (section 7). `back 14:00` on a quota: its agents are held until then.
- ***For you*** lists what waits for you: questions, decisions, PRs to merge, notices.
- **The agents** show each agent's state:
  - `working`;
  - `idle`;
  - `blocked`;
  - `waiting`, meaning a person must decide;
  - `done`.

  Its context fill and quota show beside it.
- **The Plan tab** (`2`) shows the loaded plan. Its first line is the plan's name,
  `N of M merged` (`done` when a done task had no merge) and a bar of every task's stage (green done,
  blue in review, cyan ready, red blocked, grey `░` waiting). Under it come the Board's diagnosis and,
  when something waits for you, `You: one merge and two answers`. Then one row per group, under eight
  columns with their totals: merged, merge, review, working, for you, blocked, ready, waits. A row has
  `8/12` merged, then the numbers of its tasks under their state, amber when they wait for you; `+3`
  counts the ones with no room. A click on a number opens the group and selects that task. Under 120
  columns a cell is a count; under 100 each group has a bar and its counts in words. The first
  group with a task to do is open at first. A click on a group's row, or Enter, opens or folds it, the
  others stay as they are, and the line you pressed stays where it was. `F` opens every group, or folds
  them all when all are open. Each task is one line, in the order of the numbers: its number, title,
  agent, state in words (`can start`, `in review · foureyes`, `waits for you: question`,
  `after <the task it waits on>`…), priority mark and how long it has been so. `W` lists the same tasks
  under what each waits for (you, blocked, in progress, in review, can start now, another task); `W`
  again gives the groups back. Done tasks stay folded until `d`. `f`
  filters the list (`f ready`, `f @coder2`), and Esc clears the filter. From 149
  columns, with the chat closed, an inspector at the right shows the selected task's step, agent,
  state and what it unblocks; narrower, or with the chat beside the page, a strip under the list
  shows its first two lines. Enter opens a task: its state, owner,
  check, review, Spec (the plan file's `spec` path), Unblocks, Last (its newest event) and its
  timeline; `p` or `P`
  opens the plan as a drawer. Under the plan, UNPLANNED lists the work merged since the load
  that belongs to no task (a request with no plan task, a PR merged off the bus), newest first; its
  header says when off-bus PRs could not be read. Select an item and sort it: `a` attaches it to a
  task (pick the task in the list, Enter attaches, Esc cancels), `n` adds it to the next plan (the
  release draft reads it; the active plan never changes), `x` marks it not plan work, `z` undoes
  its sort. A sorted item folds away until `d`, and the strip shows who sorted it, when and why.
  Your sort is yours: master's CLI cannot change it. From 130 columns a Releases
  column sits on its right (`V` shows or hides it): the next release's decided ideas, the current
  plan, the 5 latest releases one per line (`N tasks` from its plan file, a dim `–` with none),
  then the older ones one line per month; Enter on a month lists its releases, Esc folds it again.
  Enter on a release opens its plan, read only.
- **Keys:**
  - `F3` the services and the holders, with their logs (Enter);
  - `F5` measured health;
  - `M` every project of this machine;
  - `U` tokens;
  - `H` history;
  - `F1` every key.

**From a shell:**

```bash
agentbus -p myapp agents                  # declared states
agentbus -p myapp service status          # dispatch and missions: state, last record, log path
agentbus -p myapp service logs dispatch -n 100
agentbus -p myapp health                  # measured health and its notes
agentbus quota                            # every provider's usage windows
agentbus -p myapp merge-queue             # what waits for your merge
agentbus -p myapp audit                   # who approved, merged, pushed or forced what (90 days)
```

**Quotas.** The dispatcher reads usage windows locally:

- near the limit (`dispatch.quota_warn`, 80 %) the agents holding work are told to finish their step;
- at `dispatch.quota_drain` (90 %) the run drains: nothing new starts; unset, it is 90 raised to the
  warning and lowered to the hold you set;
- at `dispatch.quota_hold` (95 %) that provider's agents are held until the window resets;
- a provider may have its own thresholds, `[quota.<provider>]` `warn`, `drain`, `hold` in config.toml or
  busmon's Shift+C (any provider id; 0 = the default above; without a usage reader they do nothing); one provider at its hold never holds the others, and
  `agentbus -p myapp quota` shows which thresholds apply to each row;
- `agentbus swap <role> --profile <fallback>` moves a role to another profile, and `--back` returns it.

**Pause.** `agentbus -p myapp pause --for 2h` (or `--until 18:00`, `--until-reset`) wakes nobody
until then, and `agentbus -p myapp resume` ends it early.

**A stuck agent:**

1. Read its screen (`agentbus screen <agent>`), or attach.
2. If it sits on a client prompt, answer it there.
3. If its process died, the dispatcher relaunches it in a new terminal (self-repair, at most
   `dispatch.self_repair_per_day` a day). `agentbus -p myapp self-repair reset <agent> --as <you>`
   clears a crash loop.

## 5. Review, delivery and merging

- **4-eyes.** Every change is reviewed by someone other than its author: one reviewer, or two
  with foureyes for a risky change (`agentbus review class`; `review.depth = off`, two always). A verdict names
  the exact commit it read (`agentbus verdict --head <sha>`); a push after an approval needs a new
  approval. `agentbus -p myapp verdicts --subject <s>` shows the state.
- **Delivery.** `agentbus deliver <branch>` belongs to master and the docs agent. It pushes the
  approved head and opens the PR:
  - with `gh` on GitHub, `glab` on GitLab;
  - with the page to open when the CLI is missing, and on Bitbucket;
  - in local mode, with no `origin`, it gives you the `git merge` to run.
- **The base.** The PR goes to the project template's `[delivery] base` (in
  `~/.config/agentbus/projects/<project>.toml`), else `delivery.base` (default `main`).
  - `agentbus config --project myapp` shows which applies.
  - After changing the template, run `agentbus -p myapp service restart missions`.
- **Merging is yours.** The merge queue (`agentbus merge-queue`, and *For you* in busmon) lists each PR
  on an approved head, with its reviewers. You merge on the forge.
- **Promotions.** With a `dev` base, `main` moves only by master's fast-forward to a released `dev`
  head, and only on your yes.
- **The CI loop** (GitHub with `gh`):
  - when a PR's checks have finished and one failed, the author is woken with the failing checks and
    their links;
  - after `ci.max_handoffs` hand-offs (default 3) the loop stops for that PR, and you get a notice;
  - `agentbus -p myapp ci reset <pr>` gives the author more tries, and is yours alone;
  - a check that never finishes keeps a PR silent: silence is not "green";
  - `ci.loop = false` turns the loop off.
- **The run budget** is off by default. Set `run.max_duration` (e.g. `8h`) or `run.max_deliveries`.
  - At the limit, the run drains: master is told, agents can no longer send new requests, and you
    get a notice.
  - It stops when nothing is in flight, or after `run.drain_max` (2h), and the project pauses.
  - `agentbus -p myapp run` shows the run, and `agentbus -p myapp run reset` starts a new one.

## 6. A team that runs for days

- **Context.**
  - At `dispatch.context_alert` (80 %, Claude Code only) an agent writes a hand-off report and
    declares it (`agentbus handoff`).
  - The dispatcher then types `/clear` (`dispatch.auto_clear`, on by default), and the agent
    resumes from its report.
  - No hand-off 10 minutes after the fill reached `dispatch.context_urgent` (90 %): the dispatcher
    types `/compact` into the idle pane, once, and tells master (`dispatch.auto_compact`, on by
    default, yours to turn off in busmon's settings).
  - Claude Code compacts on its own at its auto-compact window, about 400K tokens by default on a 1M
    model since v2.1.334: that can come before the thresholds above. A Claude Code profile pins the
    window with `options.autocompact` (`"1m"`, `"400k"`, `"auto"`; see `docs/AGENT-PROFILES.md`).
- **Reload after a client update.** `agentbus -p myapp reload <role>` restarts an idle agent on its
  role, resuming its session; `--fresh` starts a new one. sentinel proposes or does it, following
  `--reload on|propose|off`.
- **Notifications on your phone or desktop.** Set them up with `agentbus notifications setup`, then
  `agentbus notifications test`. The targets live in `notify.toml`, and `notify.*` chooses which events
  are sent.
- **Backups.** `agentbus backup` writes one archive of every project of this machine: Redis keys,
  settings, templates, roles and history, with secrets left out and listed.
  - `backup.schedule` makes it automatic.
  - `agentbus restore <archive>` puts it back. It refuses a live project.
  - A project's history goes with its id: a backup holds the project's own, and a restored project is
    the same project. Both commands say so when they leave a history out.
- **History.** `agentbus -p myapp history` re-reads the past, `history.keep_days` and `history.max_mb`
  bound the archive, and busmon's `H` shows it.
- **After a reboot.**
  - With `services.start_at_login` on, the services and the holder start at login.
  - The dispatcher then judges the stop. After an unplanned stop it relaunches the agents on their
    sessions, when `services.unplanned_restart` allows it, the repository is intact, and it is
    within `services.unplanned_max` (3 restarts in 24 h). Otherwise it suspends the project.
  - You are told once per boot, and `agentbus -p myapp resume` brings a suspended project back.
  - Without it, `agentbus up myapp --resume` brings the team back. When the holder runs but no agent
    has a terminal, busmon offers to run it for you, once, on your yes (`busmon.propose_team_start`,
    on by default; not after `agentbus down` or a suspend).
- **Before a planned reboot:**
  - `agentbus suspend --all --reason "OS updates"` pauses every project, lets running turns end, records a
    snapshot and stops the services. `agentbus -p <p> suspend` suspends one project.
    Without `--all` or a project it still means every project, with a warning; the next release refuses it.
  - After the reboot, `agentbus resume --all` (or `agentbus -p myapp resume`) brings back the
    services, then the agents on their sessions, then lifts the pause.

## 7. Update the tools

`agentbus update` installs the latest release tag, with a snapshot to roll back to
(`--check` prints the plan, `--rollback` restores, `--list` shows the snapshots). It refuses a
`dev` build, which is updated from its clone. Its automatic mode is not built. The path from a
clone:

1. **Update and install:**
   ```bash
   cd ~/agent-bus-monitor && ./setup.sh update
   ```
   It pulls with `--ff-only` and rebuilds. It then lists this machine's dispatch and missions services
   still on the old build, and restarts them on your yes. It never touches holders or agents.
2. **The new holder.** On its new build, the dispatcher starts that build's holder. The agents stay
   on the old holder until you move them, and busmon's header says `Dispatcher no holder of its build`.
3. **Move the agents**, one at a time, each on its conversation and its profile:
   ```bash
   agentbus holder drain myapp
   ```
   Run it from your own shell; an agent's is refused. It first starts the new build's holder if it
   does not answer, and restarts a dispatcher still on the old build (wakes pause for a moment). It
   then moves each agent when it is free and waits for those at work. Leave it running: Ctrl-C is
   safe at any time, a move under way is finished.

   At the end it asks once about the agents that waiting cannot free: those whose background work
   cannot be read (it ends with their terminal) and those whose conversation cannot be resumed (they
   start a new one). Every Codex, Grok, Kimi and agy agent is both. Without a yes they stay, exit
   code 3, and it prints the command that moves them. `--once` makes one pass and waits for nobody.
   `--ignore-background` also moves an agent whose background work is running.

   If a move fails, the drain stops there and prints the command to run for that agent: `pop …
   --resume …` when it is stopped, `attach …` when it runs or may run. After a drain that was killed,
   run it again: it names any agent the first one left stopped.

   After `agentbus update`, or an automatic update, you can let the updater do this step. busmon's
   For you shows an ask from `updater`: "Move myapp's agents to <tag>". Answer `Yes` and it moves
   each idle agent within 5 minutes, then retries the busy ones every 5 minutes until a newer
   update. The second yes also moves an agent whose background state is unknown: its background
   shells end. Neither moves an agent whose background work runs, nor one whose conversation cannot be
   resumed (every Codex, Grok, Kimi and agy agent): for those, run `agentbus holder drain myapp` and
   answer its question. `No` moves nothing. Master hears when it is done, after 3 failures in a row, and
   about the agents still left 24 hours after your yes, then daily. `updates.drain = "off"` in
   `config.toml` turns the ask off. Your yes counts only from busmon, so no agent can answer it for you:
   the native broker checks it by itself, Redis with its ACL on (`./setup.sh acl on`). On a Redis with the ACL off, busmon refuses the
   yes: run `agentbus holder drain myapp` yourself.
4. **The old holder goes.** When every agent is on the new build, `holder drain` removes the old
   build's holder itself. `agentbus -p myapp service gc` does the same by hand, and health's
   `holder-leftovers` check points to it.
5. **Reopen busmon** so it runs the new binary.

`agentbus -p myapp service restart holder --kill-agents` restarts the holder in one go and kills
every agent it holds. It is refused without the flag. `agentbus up myapp --resume` then brings the
agents back.

## 8. Stop

| What | Command |
|---|---|
| Nobody woken for a while | `agentbus -p myapp pause --for 2h` / `resume` |
| Every project asleep, to be resumed | `agentbus suspend --all` / `agentbus resume --all` |
| Stop a project's services, holder and agents | `agentbus down myapp` (deletes nothing; `agentbus up myapp --resume` brings it back) |
| Tell the agents the work is over | `agentbus -p myapp shutdown` (refused while work is in flight) |
| Remove a project's services | `agentbus -p myapp service remove` |
| Delete a project's bus keys | `busmon --delete myapp` (only asleep; backs it up, then asks) |
| Remove agent-bus from the machine | `./setup.sh uninstall` (asks at each step) |

## 9. Traps

1. **The project is required.** Pass `-p <p>` or export `AGENT_BUS_PROJECT`. Names are lowercase: a
   letter, then letters, digits, `-` or `_`, 32 at most.
2. **Arguments have an order.** In `agentbus status <agent> <state> <message>`, the message comes
   last. `--ref abc`, `--ref=abc` and `-r abc` work, while `-ref abc` and bundled short flags do not.
3. **An exported `AGENT_BUS_*` stays with the services.** `agentbus up` copies them into the
   project's environment file. Unsetting one in your shell changes nothing until the next `up`
   without it.
4. **An attached terminal is the agent's.** What you type there goes to the agent's client. Run
   `agentbus` commands from your own shell.
5. **Silence from the CI loop is not green.** The loop reads GitHub only, and acts on a PR only once
   all its checks have finished.
6. **A self-hosted GitLab** whose host name does not start with `gitlab.` reads as no forge. Name it
   so, or set `delivery.forge`, which applies to every project on the machine.

## 10. Commands at a glance

| Task | Command |
|---|---|
| Start, stop | `agentbus start`, `agentbus -p <p> create [<path>]` (starts nothing), `agentbus up <p> [--resume]`, `agentbus down <p>` |
| Agents | `agentbus -p <p> agents`, `attach <a>`, `screen <a>`, `pop <role>`, `retire <role>`, `reload <role>`, `swap <role> --profile <f>` |
| Services | `agentbus -p <p> restart`, `service status`, `service logs <kind> -n 100`, `service restart <kind>`, `agentbus holder drain <p>`, `service gc` |
| New project | `agentbus -p <p> init [--existing\|--resume\|--replace]`, `init status`, `init grade`, `init wrap-up` |
| Work | `agentbus -p <p> board`, `request`, `mission load\|status\|show`, `merge-queue`, `ci reset <pr>`, `run` |
| Questions | `agentbus -p <p> asks --open`, `answer` (busmon is easier) |
| Watching | `busmon -p <p>`, `agentbus -p <p> health`, `agentbus quota`, `agentbus tokens`, `agentbus projects`, `agentbus -p <p> info` |
| Sleep | `agentbus -p <p> pause`, `resume`, `suspend`, `agentbus suspend --all`, `agentbus resume --all` |
| Safety | `agentbus backup`, `agentbus restore`, `agentbus notifications` |
| Settings | `agentbus config [--project <p>]`, busmon `C` |
