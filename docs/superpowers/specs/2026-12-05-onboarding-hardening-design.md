# Starting a project without entering a terminal (onboarding-hardening)

- Status: r1, spec only, for review (subject `onboarding-hardening-spec`: foureyes, reviewer-codex,
  security). Not built. Questions Q1 to Q4 (§10) are for the person.
- Date: 2026-12-05. Author: architect. Base: origin/dev `b5575013`.
- Source: the person's typed directive `1796479091096-0` (onboarding feedback from the pg-slow-demo
  run, marked urgent), relayed by master as task `onboarding-hardening-spec`. "Directive" below
  means that text.
- Related, not repeated here:
  - `first-run-trust` (2026-11-10): option (b) built. agentbus reads trust and never writes it.
  - `codex-sandbox-network` r3 and `codex-auto-approve` r6: the reviewer's bus calls.
  - `agentbus-start`: the assistant screen in a plain terminal.
  - `project-onboarding` r7: `agentbus init`, the interview by asks.
- Split off: "the first request to a new agent looks lost" (empty drain, exit 64, gate still open)
  is coder's task `first-request-lost`, a bug fix in `bus/`. This spec depends on it only for step 6
  (§9).

## 1. What the person asked, and what went wrong

The four requests:

1. When a project starts, a window asks what to work on, and `w` writes to master.
2. At startup the person chooses each agent's client and model (claude, codex, agy, kimi, grok…).
   Installed clients are detected, and the choice can be changed later in busmon.
3. At startup the person chooses whether to accept auto mode in the working folder.
4. All of this works without entering an agent's terminal, for every client.

Three problems seen on pg-slow-demo:

- **reviewer-codex never reached the bus.** It is read-only, so its sandbox refuses `127.0.0.1:6380`,
  and it asked for an escalation only when told to.
- **Delivery needs two approvals** (`bus.CurrentApprovers` ≥ 2 in `deliver`), but the default team
  has one reviewer: master, coder, foureyes and sentinel. reviewer-codex is a `pop`. P1 was never
  delivered.
- **The first request to a new agent looked lost.** This is task `first-request-lost`, out of scope
  here.

## 2. What exists (origin/dev `b5575013`)

| Need | Already there | Missing |
|---|---|---|
| Choose the team and clients | `agentbus start`'s assistant (`start_ask.go`: `askTeam`, `askClient`): toggles boot roles and picks a client among the role's own profile and its fallback_profiles. It writes the template (`rolecfg.TemplateTeam`: one tab per role with `--profile`), then runs `up` | It runs in a plain terminal, not busmon. It offers fallbacks only, and no role has a non-Claude fallback. `busmon --new` only picks an existing template |
| Detect models | `agentbus models` (readers per client, 24 h cache); `models check`; `roles doctor` | Nothing offers that table as a choice |
| Change client later | `agentbus swap <role> --profile p` closes the pane and relaunches on the profile, limited to the role's own and fallback profiles unless `--force` | No busmon action |
| Auto mode | Per profile, `options.permission` (Claude, grok, kimi, agy) or Codex's `reviewer = "auto_review"`. Built in `rolecfg/launch.go:build` | No per-project choice. Today every Claude role except security and infra starts in auto mode, with no question |
| What to work on | busmon's `w` (`ActAskOrWrite`) answers the open ask, or opens compose to master when none is open | Nothing invites it at start |
| Folder trust | `trust` reads Claude's and Codex's flags. `up` posts one ask per untrusted client, from `bus.SystemSender`. busmon's For you names the dialog's choice | The answer still has to be given in the pane |
| Codex bus access | `reviewer_rules` option plus the caller binding (`rulesbind.go`, #959); `roles codex-allows [--prune]` (#946); the reviewer ACL relay (#1002 to #1017) | **No code writes the role's rules file**: codex-auto-approve step 2 is not built, and no profile sets `reviewer_rules`. codex-sandbox-network part 1 is held (`a9061029`) |
| Second reviewer | `start.team` key; template tabs; `delivery.single_approval` (`small`) | Not in the default team |

## 3. The one seam: a start plan the person settles in busmon, applied by `agentbus start`

Every startup choice (team, client per role, second reviewer, auto mode, trust) is a fact of the
**project template**: the person's file, `<ProjectsDir>/<p>.toml`, which `agentbus start` already
writes and `up` already reads. No new store is needed. The design adds two things.

- **A non-interactive `agentbus start`** that takes every choice as a flag. busmon calls it, so
  busmon writes no template and launches nothing itself:

  ```
  agentbus start <project> --folder <dir> --roles master,coder:codex-coder,foureyes,reviewer-codex \
                 --auto on|off [--trust claude-code,codex] --yes
  ```

  - `--roles` exists. `--auto` and `--trust` are new.
  - `--yes` exists and skips the assistant screen.
  - Each flag is checked as the screen checks it: a role may only run on a profile it is allowed
    (`rolecfg.MayRunOn`), and a missing client cannot be chosen.
- **busmon's start panel**, the front end. It opens where `busmon --new` opens the picker today, and
  from a new palette entry, "Start or change a project". It reads the facts below, then runs the one
  `agentbus start` line, shown in full before Enter.
  - the template (or nothing, for a new project);
  - `roles.toml`;
  - `agentbus models --json`;
  - the trust readers.

  The panel is the person's act. `agentbus start` does not refuse an agent caller today. Step 1
  adds that refusal for the new flags `--auto` and `--trust`, with the registered-ancestor check
  `roles codex-allows --prune` uses (`agentcaller.Ancestor`). An agent must not be able to choose
  auto mode or write trust for the person.

This keeps one writer of the template (`agentbus start`) and one launcher (`up`, then the holder).
busmon only gains a form. **Testing seam:** `agentbus start`'s argument parsing and template write,
with a fake `up` (prior art: `start_test.go`). The panel is tested as a busmon view model that turns
selections into exactly that argv (prior art: busmon's compose and ask-panel model tests).

## 4. Request 2: client and model, detected, changeable later

### 4.1 What the panel offers per role

For each role of the team, the panel lists the profiles the role may run on:

- its own profile;
- its `fallback_profiles` and `alt_profiles`;
- **new:** its `start_profiles`, a list in `roles.toml` that the person writes. It is the menu
  offered at start, distinct from quota fallbacks.

Each line shows:

- the client;
- the model;
- whether the client is installed (`start`'s `clientLines` today);
- whether `agentbus models` knows the model (`models check`'s verdict);
- the launch mode (§5).

A profile whose client is missing is shown dimmed, with its install hint, and cannot be chosen.

"Auto-detection" means that list, filtered by what is installed. agentbus never writes a profile on
its own: a model detected but named by no profile is shown as `not in roles.toml: add a profile`,
with no action. Writing `roles.toml` from busmon is not proposed. It is the release-gated manifest,
and its profiles carry security options.

### 4.2 Which profiles ship

Today no boot role has a profile on another maker. The panel would therefore offer Claude only,
which is the gap the person saw. Shipped `start_profiles` (proposed; Q2 sets the list):

| Role | Offered at start |
|---|---|
| coder | claude-opus (own), claude-sonnet, codex-coder (new: workspace-write, on-request, auto_review) |
| foureyes | claude-opus (own), codex-review, agy-review |
| second reviewer (§8) | codex-review (own, reviewer-codex), agy-review (a new `reviewer-agy` role) |
| master, sentinel | own profile only. master's skills and tool rules are written for Claude Code: changing its client is a separate spec |

kimi and grok profiles exist, but only for the interface advisors. They are not offered for coding
or review until a run proves they reach the bus and follow the skills. That is unchecked, so the
panel does not show them for those roles.

### 4.3 Changing later in busmon

On an agent's detail page, a new action **Change client** lists the same profiles (§4.1), then runs
`agentbus swap <role> --profile <p>`. The command is shown before Enter.

- swap is unchanged. It closes the pane, relaunches the role and proves the new identity.
- A profile from `start_profiles` counts as allowed for swap, as fallbacks do today. No `--force`
  comes from busmon.
- swap's same-provider refusal stays as it is.
- The action also writes the choice into the template (through `agentbus start ... --yes`, which
  then does not relaunch). The next `up` keeps the new client. An option for a swap that is not
  saved is §10 Q2's second part.

## 5. Request 3: auto mode for this folder, a launch flag

### 5.1 The choice

The panel asks once per project: **Accept auto mode in `<folder>`?** The answer is saved in the
template as `[start] auto = true|false`.

- **yes:** each role launches in the mode `roles.toml` gives it. That is today's behaviour: auto
  for every Claude role except security and infra.
- **no:** every role launches in its client's ask-before-acting mode. The mode can only go down,
  never up. Roles that are manual stay manual whatever the answer.

The flag can only take permission away. Nothing in this choice grants a mode that `roles.toml` does
not already grant. `bypassPermissions`, `--dangerously-skip-permissions`, `--yolo` and Codex's
bypass are never produced by it. So the choice needs no new security argument: its worst case is
today's launch.

`rolecfg/launch.go:build` takes the answer as a parameter. With `auto = false`, it maps each
profile's mode to its client's ask mode before building the argv. `elevated` then reports
nothing elevated.

### 5.2 Per client (checked on this host, 2026-12-05)

| Client (version) | roles.toml "auto" launches | `auto = false` launches | Checked |
|---|---|---|---|
| Claude Code 2.1.337 | `--permission-mode auto` | `--permission-mode default` | `--help` + used daily |
| Codex 0.169.0 | `-c approvals_reviewer=auto_review` (escalations judged by Codex's reviewer) | that key dropped: escalations go to the person | `--help`; used by reviewer-codex |
| agy 1.5.23 | `--mode auto` | `--mode` omitted (default) | `--help` only, **behaviour unchecked** |
| kimi 2.3.3 | `--auto` | no flag (default) | `--help` only, **behaviour unchecked**. See below |
| grok 1.0.92 | `--permission-mode auto` | `--permission-mode default` | `--help` only, **behaviour unchecked** |

**kimi: the directive's table is reversed on the installed kimi.** kimi 2.3.3's `--help` describes
the two flags like this:

- `--yolo`: "Ask When Needed: routine edits and commands run automatically; risky actions, questions
  and plans still ask". This is the reasonable auto mode.
- `--auto`: "Never Ask: … everything runs and is decided automatically". This is the bypass.

`rolecfg` maps `permission = "auto"` to `--auto`, so a kimi profile set to auto would launch with no
prompts at all. No shipped kimi profile sets it today: ui-kimi is on default. The build fixes the
mapping: `auto` becomes `--yolo`, and a new value `never-ask` becomes `--auto`, elevated. That
needs a test, and an operator note, since it changes what an existing manifest value launches.

**Claude's first-time auto notice.** The directive notes that `skipAutoPermissionPrompt` exists in
user or managed settings, documented for an auto mode the person chooses. This spec does not write
it: it is the person's own Claude Code settings file. Whether a role launched with
`--permission-mode auto` shows a one-time notice in its pane is **unchecked**. Step 2 (§9) checks it
on a fresh `CLAUDE_CONFIG_DIR`. If a notice shows, busmon's trust ask (§7) names it the same way.

## 6. Request 1: what to work on, at start

After `agentbus up` has started the team, busmon shows a **start window**:

- **When:** once per `up` of the project. `up` writes the start's id into `{p}:startup`, a
  new string key with a TTL of 1 day (key helper in `bus/`, as `bus.PauseKey`). busmon remembers the last id
  it showed, per project, in its local state. Only master's `online` status opens the window: the
  person's words have to reach someone.
- **What it shows:**
  - one line of state: the active plan's next task, open requests, and the last report;
  - a text field: "What should the team work on?".
- **Keys:**
  - `Enter` sends the text to master as the person's typed directive, by the same path as busmon's
    compose (`composeSend`).
  - `w` opens the full compose window to master. That is today's `ActAskOrWrite` with no open ask.
  - `o` runs `agentbus init <p>` for a project that has no `BUILD.md`. This is the onboarding of
    `project-onboarding`; the line shows only when the file is missing.
  - `Esc` closes the window. Nothing is sent.
- **Why not an ask:** an ask's answer is a reply to `people` with `wake=no` (`bus/asks.go`), and it
  takes the sender's single open-ask slot. Routing it to master would be a second meaning for the
  same record. The window uses only what busmon already writes.
- **Remote broker:** the window needs nothing local, so it works against a tunnelled broker too.

Testing seam: the busmon model given a fresh `{p}:startup` id and master online shows the window
once. A second poll does not reopen it, and `Enter` produces exactly one typed directive to master.

## 7. Request 4 and the trust question

### 7.1 What still needs a terminal, per client

| Moment | Claude Code | Codex | agy, kimi, grok |
|---|---|---|---|
| Choose team, client, auto | busmon (§3 to §5) | busmon | busmon |
| Folder trust dialog | **pane** (no flag or setting; key `projects[<root>].hasTrustDialogAccepted` in `~/.claude.json`, the live state file) | **pane** (`[projects."<root>"] trust_level = "trusted"` in `$CODEX_HOME/config.toml`; a `-c` override is ignored, checked on 0.169) | first-run-trust §3: no trust store found (kimi 2.2, grok 1.0.77, agy 1.5.4); **unchecked on the versions installed today** |
| A permission prompt during work | pane; prompt-notify rings, and busmon shows `prompt` | pane, unless auto_review or a rule (§8) answers it | pane |

Everything except the trust dialog and in-work prompts moves to busmon. In-work prompts stay where
the client puts them: busmon names them and never answers them, because the dispatcher types only
its fixed line.

### 7.2 The decision to put to the person: who answers the trust dialog

Today the trust of a folder is recorded only by the person, in the pane: agentbus reads it and
never writes it (first-run-trust option (b), the person's answer 2026-11-10). The directive proposes
reversing that for the folder the person named, on their explicit yes. The choices:

- **A. agentbus writes Codex's trust; Claude Code's stays in the pane until a write is proven safe
  (recommended).**
  - **The Codex write** happens on the person's typed yes in the start panel, which runs
    `agentbus start --trust codex`. agentbus, never an agent, writes one key,
    `[projects."<root>"] trust_level = "trusted"`, to `$CODEX_HOME/config.toml`.
    - **Before the write:** a backup of the file (0600, beside it), with its path printed.
    - **The folder:** only the template's `working_dir`, at the key Codex reads (`trust.Key`).
      Every other byte of the file is kept. The resolved path must lie strictly inside home and
      not be `~` or `/` (first-run-trust §5 (c)).
    - **Format check:** the write is refused, and the ask falls back to the pane, unless the
      installed Codex version is one whose format this build checked. The test reads the key back
      through `trust.CodexTrusted`.
    - **Revoke:** a new `agentbus trust revoke <p>` removes exactly the entries written, which are
      recorded in the template.
  - **Claude Code** keeps the pane dialog, named in For you as today. `~/.claude.json` is rewritten
    by every running Claude Code. A Claude team is running whenever a second project starts, so a
    write risks being lost or overwriting newer account state (first-run-trust §5 (c), not
    disproved). Step 3 (§9) first tests a write while Claude Code runs, against a separate
    `CLAUDE_CONFIG_DIR`, never the person's file. If the test proves the write safe, a later PR adds
    `claude-code` to `--trust` on the same terms.
  - **busmon's trust row** gets one key: `a` attaches the person to that pane (the holder's attach,
    the person's own act), so answering is one key from busmon and no terminal has to be found.
    busmon never sends the dialog's keys itself.
- **B. No write, as today; only the attach key.** The person answers each dialog in the pane,
  reached by `a`. No client file is ever written. A dialog remains per new project and client.
- **C. agentbus writes both, Claude Code too, now.** Claude Code's write would only be allowed while
  no Claude Code runs on the host. With this team up, that refuses almost always, so C gives Claude
  Code nothing until the race is solved. Its risk is the one first-run-trust measured.

**What trusting does, whatever the choice.** Trusting lets the client run the repository's own
settings, hooks and MCP servers. For a repository the person did not write, the dialog was the one
warning. So the panel shows the following before asking for the typed yes:

- what the folder carries: `.claude/settings.json` and its hooks, `.mcp.json`,
  `.codex/config.toml`, `AGENTS.md`, `CLAUDE.md`, listed by name only;
- whether the folder is a clone of a remote the person does not own (git remote host and owner).

### 7.3 Risks of A, for the security review

- **A format change.** Codex changes the file format and the written key is ignored or breaks
  parsing. Mitigation: the version allowlist, the read-back, and the backup.
- **A concurrent write.** Codex writes `config.toml` while agentbus does. Codex writes it when the
  person trusts a folder in its own dialog. The write is an atomic replace after a read. A Codex
  session writing between the two loses agentbus's key (the folder then asks again, the safe
  direction) or agentbus loses Codex's newer change. The backup and the printed path are the
  remedy. This race is narrower than Claude's, but it is real, and the panel says so.
- **The user layer.** `$CODEX_HOME` is user-wide, so the trust also applies to the person's own
  Codex sessions in that folder. That is the meaning of trusting a folder; it is stated in the
  panel.

## 8. Codex's bus access, and the second reviewer

### 8.1 What blocks reviewer-codex today, and what is checked

Checked with `codex execpolicy check` on codex-cli 0.169.0 (scratch rules file, 2026-12-05):

| Rule | Command | Result |
|---|---|---|
| `["agentbus", ["subscribe","status","report","verdict","gate","reports"]]` allow | `agentbus status reviewer-codex idle x` | allow |
| same | `agentbus verdict --subject s x approve y` | allow |
| same | `agentbus deliver x` | no match (prompts) |
| same | `agentbus -p p status a idle` | **no match**: a global flag before the verb defeats the prefix |
| same | `bash -lc 'agentbus status a idle'` | no match in `check` |

Codex's docs, read through Context7 from `codex-rs/prompts/.../on_request.md`, add two points:

- A command matched by an allow rule runs **outside the sandbox**. That is what lets it reach Redis.
- Rules are **not evaluated** for a command with an environment prefix (`FOO=bar cmd`), a
  redirection, a substitution or a wildcard.

So `AGENT_BUS_PROJECT=p agentbus …`, `agentbus … 2>&1` and `msg=$(…)` never match any rule. The
call then falls back to the read-only sandbox, which refuses the socket.

Two more facts:

- **The person's own `~/.codex/rules/default.rules`** already allows all of `agentbus` (line 1).
  codex-auto-approve §2 found this, and `roles codex-allows --prune` is built to remove it on their
  yes. That broad allow did not help on pg-slow-demo. This fits the forms above: the reviewer's
  calls were wrapped. It is **inferred, not proven** (the pg-slow-demo session's rollout file would
  show the exact commands; step 5 reads it).
- **The scoped rules of codex-auto-approve** (`agentbus-<p>.rules`, pinned to `--project <p>` and to
  the role) are designed, and the CLI side is built (#959). The launch write of that file is
  **not built**, and the shipped profile does not set `reviewer_rules`.

### 8.2 What to build

The order is the directive's verbs, on codex-auto-approve's design rather than a new one.

1. **Build codex-auto-approve step 2** (the launch writes `$CODEX_HOME/rules/agentbus-<p>.rules`,
   mode 0600, every launch, byte for byte) and set `reviewer_rules = "on"` on `codex-review`.
2. **Extend the verbs** to those the directive lists that are not writes: `subscribe`, `gate` and
   `reports` (read-only), plus `thread`, which codex-auto-approve §1 counted. All are pinned like the
   others: `["agentbus", "--project", "<p>", [verbs], ...]`.
   - Read verbs need no role pin. They name no author, and the reviewer ACL user's read rights bound
     them.
   - `subscribe <role>` does pin the role, because it acknowledges that role's entries.
   - `gate <role>` reads only.
3. **One spelling.** Every allowed call has the form `agentbus --project <p> <verb> …`:
   - no environment prefix;
   - no redirection;
   - no `$(…)`;
   - the message passed as plain trailing words. `report` and `verdict` take no `--file` today; a
     multi-line message needs one, which is an open point for step 5. It must not become a way to
     pass a file the sandbox could not read.

   The reviewer's skill paragraph says exactly this, with the reason. The launch prompt of a rules
   role carries the line too, so the agent does not need to be told. This answers "it did not ask
   until told to": with the spelling right, there is nothing to ask.
4. **A failed bus call names the fix.** codex-sandbox-network part 2's health check (built) already
   flags an agent whose calls are refused. Its remedy text gains: "a Codex call outside the rules
   spelling falls back to the sandbox: use `agentbus --project <p> <verb> …`".

**The `CODEX_HOME` caveat.** `$CODEX_HOME/rules/` is user-wide. The person's own Codex sessions
load `agentbus-<p>.rules` too. codex-auto-approve §4 A answers this: every write verb pins the role,
and the CLI binds that role to its own session through the holder's proof, so a person's session
(or another agent) cannot use the rule to write as reviewer-codex. The read verbs it adds here
expose only what that user's broker rights already allow. A team-only `CODEX_HOME` would remove the
caveat, but it would also drop the person's Codex login and history for the team's sessions; Codex
keeps its auth in that folder. That is not proposed. Q4 asks whether the person wants it anyway.

### 8.3 The second reviewer starts with the team

The panel's team list (§3) gets a line, **Second reviewer**, set by default:

- the first installed client among codex (role `reviewer-codex`) and agy (new role
  `reviewer-agy`, profile `agy-review`);
- **none** when neither is installed. The line then says: "deliveries will need
  `delivery.single_approval = small` or a second Claude reviewer". The Claude choice adds `coder2`
  as a reviewer only by the person's choice, since it is the same provider as the author.

The choice is written as an ordinary team tab in the template. The role stays `tier = "pop"` in
`roles.toml`, which is unchanged. A template lists any role it starts, as `start.team` already
allows.

A new project's default team, when started from busmon, becomes master, coder, foureyes, sentinel,
plus the second reviewer. `start.team`, when the person set it, still wins.

**Order matters:** reviewer-codex in the default team is useful only once §8.2 lands. Step 6 (§9)
comes after steps 4 and 5.

## 9. Build: small PRs, in series

| Step | PR | Owner | Depends on |
|---|---|---|---|
| 1 | `agentbus start` non-interactive: `--auto`, the `[start]` table, `start_profiles` in `rolecfg`; `launch.build` takes the auto answer and lowers each client's mode; kimi `auto` → `--yolo`, new `never-ask` → `--auto` (elevated) + operator note | coder | — |
| 2 | busmon start panel (§3 to §5): profiles per role, install and model state, the auto question, the argv shown before Enter, palette entry; plus the check of Claude's first-time auto notice on a fresh `CLAUDE_CONFIG_DIR` (a note in the PR, not code) | coder | 1 |
| 3 | trust per Q1: with A, `start --trust codex` (version allowlist, backup, read-back, revoke) and busmon's `a` attach on the trust row; plus the Claude write test against a separate `CLAUDE_CONFIG_DIR`, whose result is reported and decides a later PR | coder, security review | 2, Q1 |
| 4 | codex-auto-approve step 2 (launch writes the rules file) + `reviewer_rules = "on"` + the read verbs (§8.2 items 1 and 2) | coder, security review | — |
| 5 | the one spelling: skill paragraph, launch-prompt line, health-check remedy text; reading pg-slow-demo's rollout to confirm or refute §8.1's inference | coder | 4 |
| 6 | second reviewer in the panel and the default team (§8.3), `reviewer-agy` role per Q3 | coder | 2, 5, `first-request-lost` |
| 7 | start window (§6): `{p}:startup` written by `up`, busmon's window, `Enter`/`w`/`o`/`Esc` | coder | 2 |
| 8 | busmon **Change client** on the agent page (§4.3) | coder | 2 |

Steps 4 and 5 do not depend on the panel and can start at once. They fix pg-slow-demo's blocker
first. Every step that changes `roles.toml` runs the release gate before its challenge.

## 10. Questions for the person (French-ready, recommended option first, one per question)

**Q1. Folder trust: who answers "do you trust this folder?"**
Context: today you answer it in the agent's pane, and agentbus only reads it (your choice of
2026-11-10). Writing it saves that step but reverses that choice, and Claude Code's file is
rewritten constantly by every running Claude.

- **A (recommended):** agentbus writes Codex's trust after your typed yes in busmon (with a backup,
  for that folder only, revocable). Claude Code stays in its pane, reachable from busmon with one
  key, until a test proves writing its file is safe.
- **B:** no write at all. Only the busmon key that opens the right pane.
- **C:** agentbus writes both now. Claude Code's would be refused whenever another Claude runs,
  which is almost always.

**Q2. Which clients to offer at start for coder and foureyes?**
Context: today every boot role is Claude only. kimi and grok have not been tested on the bus for
coding or review.

- **A (recommended):** coder: Claude Opus, Claude Sonnet, Codex. foureyes: Claude Opus, Codex,
  agy. kimi and grok later, after a trial.
- **B:** Claude only, as today, but busmon shows the panel.
- **C:** every installed client for every role, untested ones marked "untested".

Second part: should a client change made in busmon also be saved for the next startup?
Recommended: yes.

**Q3. The second reviewer at startup?**
Context: delivery requires two approvals, and the default team has only foureyes. P1 on
pg-slow-demo was never delivered.

- **A (recommended):** start a reviewer from another maker with the team, Codex if installed,
  otherwise agy. If neither is installed, busmon warns you.
- **B:** keep popping it on demand, but busmon warns at the first approval that a second one will
  be needed.
- **C:** allow delivery with one approval for small changes by default
  (`delivery.single_approval = small`).

**Q4. Codex's rules apply to your own Codex sessions too (`~/.codex/rules`). OK?**
Context: the agentbus rules file only lets reviewer-codex write in its own name, proven by the
holder. Your sessions could read the bus with it, not write as the reviewer.

- **A (recommended):** yes, shared `~/.codex` as today.
- **B:** a separate Codex folder for the team. Your sessions are isolated, but you must log Codex in
  again for the team, and its history is separate.

## 11. Out of scope

- The fix for the first request that looked lost (`first-request-lost`, coder).
- Changing master's client.
- Writing `roles.toml` or a client's settings file from busmon.
- Answering any in-work permission prompt for the person. The dispatcher stays the one automated
  pane writer, with its fixed line.
- kimi and grok as coders or reviewers until a live trial.
