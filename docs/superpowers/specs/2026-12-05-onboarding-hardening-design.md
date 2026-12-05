# Starting a project without entering a terminal (onboarding-hardening)

- Status: r2, spec only, for review (subject `onboarding-hardening-spec`: foureyes, reviewer-codex,
  security). Not built. Questions Q1 to Q5 (§10) are for the person.
  - **r2 answers the three r1 rejects:**
    - **foureyes:**
      1. `ParseTeam` takes boot roles only. The change is now named (§3.2).
      2. The subscribe rule now matches the dispatcher's wake line (§8.2).
      3. `start` always runs `up`. A save-only path, `start --save`, is defined (§3.1).
      4. kimi: there is no mapping bug. The lowering table alone carries kimi (§5.2).
      5. The lowering is given for every value (§5.2).
      6. `{p}:startup` gets a key kind and a writer (§6).
      7. `start_profiles` is dropped: the existing `alt_profiles` is reused, so there is no new role
         key and no schema change (§4.1).
      8. Revoke covers only the template's `working_dir` key, and only while it holds the value
         written (§7.2).
      - One correction to that verdict: `rolecfg.MayRunOn` does exist (`rolecfg/config.go`). It
        admits the role's own profile, its fallbacks and its alternates.
    - **security:**
      - F1: the Codex trust write's input checks, encoder, semantic diff, file handling and revoke
        (§7.2 A).
      - F2: exact rule shapes, `gate` pinned so `gate close` never matches, the flag audit as a build
        requirement with its test, and Q5's wording (§8.2, §10).
      - L1: the lowering table, stating what still runs without asking (§5.2).
      - L2: no version gate is needed, because lowering only removes flags (§5.2).
      - L3: reviewer-agy waits for its reviewer user (§8.3).
      - N1: agent callers are refused for every non-interactive start (§3.1).
      - N2: what an agent can do with `{p}:startup` is stated (§6).
    - **reviewer-codex:** `never-ask` is removed. The folder choice never raises a mode, and an
      elevated mode in `roles.toml` is shown as such in the panel (§5.1). Saving a swap is its own
      question (Q3).
  - **r3, reviewer-codex r2:** `subscribe --drain <role>` is bound to the role's own session. Another
    session is refused before it consumes anything. The caveat, step 4's test and Q5 now say the
    same thing (§8.2, §9, §10).
- Date: 2026-12-05. Author: architect. Base: origin/dev `b5575013`.
- Source: the person's typed directive `1796479091096-0` (onboarding feedback from the pg-slow-demo
  run, marked urgent), relayed by master as task `onboarding-hardening-spec`. "Directive" below
  means that text.
- Related, not repeated here:
  - `first-run-trust` (2026-11-10): option (b) built. agentbus reads trust and never writes it.
  - `codex-sandbox-network` r3 and `codex-auto-approve` r6: the reviewer's bus calls.
  - `agentbus-start`: the assistant screen in a plain terminal.
  - `project-onboarding` r7: `agentbus init`.
- Split off: "the first request to a new agent looks lost" is coder's task `first-request-lost`.
  Step 6 (§9) depends on it.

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
- **The first request to a new agent looked lost.** This is task `first-request-lost`.

## 2. What exists (origin/dev `b5575013`)

| Need | Already there | Missing |
|---|---|---|
| Choose the team and clients | `agentbus start`'s assistant (`start_ask.go`: `askTeam`, `askClient`). It writes `start.team` to the person's config and then always runs `up`; `up … new` writes the template (`rolecfg.TemplateTeam`); finally `start` opens busmon or a console. `rolecfg.ParseTeam` accepts boot roles only, on their own profile or a fallback. `MayRunOn`, the launch check, also admits `alt_profiles` | A plain terminal only. No way to save without starting. No pop role in a team. No role has an alternate on another maker |
| Detect models | `agentbus models` (readers per client, 24 h cache); `models check`; `roles doctor` | Nothing offers that table as a choice |
| Change client later | `agentbus swap <role> --profile p`: closes the pane, relaunches, proves the identity. Own and fallback profiles only, unless `--force`; a same-provider target needs `--force` | No busmon action; alternates refused without `--force` |
| Auto mode | Per profile: `options.permission` (Claude, grok, kimi, agy); Codex `sandbox`, `approval`, `reviewer`. Built in `rolecfg/launch.go:build`. `elevated()` names elevated modes | No per-project choice |
| What to work on | busmon's `w` (`ActAskOrWrite`) answers the open ask, or opens compose to master when none is open | Nothing invites it at start |
| Folder trust | `trust` reads Claude's and Codex's flags. `up` posts one ask per untrusted client, from `bus.SystemSender`. busmon's For you names the choice | The answer is given in the pane |
| Codex bus access | `reviewer_rules` option plus the caller binding (`rulesbind.go`, #959); `roles codex-allows [--prune]` (#946); the reviewer ACL relay (#1002 to #1017) | No code writes the role's rules file (codex-auto-approve step 2). No profile sets `reviewer_rules`. codex-sandbox-network part 1 is held (`a9061029`) |
| Second reviewer | `start.team`; template tabs; `delivery.single_approval` (`small`) | Not in the default team |

## 3. The one seam: a start plan the person settles in busmon, saved by `agentbus start --save`

Every startup choice (team, client per role, second reviewer, auto mode, trust) is a fact of the
**project template**: the person's file, `<ProjectsDir>/<p>.toml`. `up` already reads it. busmon
gains a form; `agentbus start` stays the only writer of the template's choices, and `up` stays the
only launcher.

### 3.1 `agentbus start --save`: write the template, start nothing

```
agentbus start <project> --folder <dir> --roles master,coder:codex-coder,foureyes,reviewer-codex \
               --auto on|off [--trust codex] --save
```

- **`--save` writes the template and does nothing else.** It does not run `up`, does not write
  `start.team`, and does not open busmon or a console.
  - The template is written with `rolecfg.TemplateTeam`, with the tabs and `--profile` as `up … new`
    writes them today, and keeps the `[delivery]` base.
  - It also writes a new `[start]` table: `auto = true|false` and, after a trust write, `trust`
    (§7.2).
  - For an existing template, every other table and every non-agent tab is kept. Only the agent
    tabs and `[start]` are replaced.
- **busmon then starts the team itself** with `agentbus up <project>`, exactly as `busmon --new`'s
  picker does today (`pick.go:upRunner`). Change client (§4.3) saves and then swaps.
- **No agent may call it** (security N1). Every non-interactive start (`--save`, and today's
  `--yes`) refuses a caller with a registered agent among its ancestors, using the check
  `roles codex-allows --prune` uses (`agentcaller.Ancestor`).
  - The interactive screen is the person's own already: an agent has no terminal to answer it.
  - The template stays a file the local user can write. The refusal stops an agent from using
    agentbus to rewrite the person's choices; it is not a boundary against an agent editing the
    file. §7.2 does not trust the template for that reason.
- **Validation**, as the screen does it:
  - each `role:profile` must satisfy `MayRunOn`;
  - a role whose client is confirmed missing cannot be chosen;
  - `--folder` must be an existing directory.

### 3.2 A pop role in a team

Today `ParseTeam` takes boot roles only, on their own profile or a fallback. `fileTeam` (the
`start.team` rule in `config/keys.go`) applies the same rule. Both change in step 1:

- **A pop role may be named in a team** (the person's choice, written by `start`). It launches as
  a template tab, as a boot role does. Its tier in `roles.toml` is unchanged: master still pops it
  elsewhere, and self-repair still treats it as not `required`.
  - Only `master` stays mandatory.
  - A role with `approval = "person"` (deploy, infra) is refused in a team: its pop is gated on the
    person's own prompt, and a template tab would skip that gate.
- **The profile check becomes `MayRunOn`**: own, fallbacks and `alt_profiles`. This replaces the
  own-or-fallback check.

**Testing seam:** `start --save`'s argument parsing and template write, with `up` faked (prior art:
`start_test.go`). The panel is a busmon view model that turns selections into exactly that argv
(prior art: busmon's compose and ask-panel model tests).

## 4. Request 2: client and model, detected, changeable later

### 4.1 What the panel offers per role

For each role of the team, the panel lists the profiles `MayRunOn` admits: the role's own profile,
its `fallback_profiles` and its `alt_profiles`.

`alt_profiles` is reused as the start menu. It already means "profiles the role may be put on by
choice, never a quota escape". It is schema 2 today and `MayRunOn` already admits it, so no new
role key and no schema change are needed (foureyes 7).

Each line shows:

- the client;
- the model;
- whether the client is installed (`start`'s `clientLines`);
- whether `agentbus models` knows the model (`models check`'s verdict);
- the launch mode, with `elevated()`'s text when the mode is elevated (§5.1).

A profile whose client is missing is shown dimmed, with its install hint, and cannot be chosen. A
model detected but named by no profile is shown as `not in roles.toml: add a profile`, with no
action. busmon never writes `roles.toml`: it is the release-gated manifest, and its profiles carry
security options.

### 4.2 Which profiles ship (Q2 sets the list)

No boot role has a profile on another maker today, so the panel would offer Claude only. Proposed
`alt_profiles`:

| Role | Own | Proposed alt_profiles |
|---|---|---|
| coder | claude-opus | claude-sonnet, codex-coder (new: `sandbox = "workspace-write"`, `approval = "on-request"`, `reviewer = "auto_review"`) |
| foureyes | claude-opus | codex-review |
| reviewer-codex (second reviewer, §8.3) | codex-review | none |
| master, sentinel | own profile | none. master's skills and tool rules are written for Claude Code; changing its client is a separate spec |

- **`checkAlternates`** refuses an alternate that is also a fallback, and allows the same
  provider. claude-sonnet as coder's alternate is therefore valid.
- **agy, kimi and grok are not offered** to coding or review roles until a live trial proves they
  reach the bus and follow the skills. agy has a reviewer profile (`agy-review`), but §8.3 explains
  why it waits.
- **The release check:** a `roles.toml` change runs `AGENTBUS_RELEASE_GATE=1` and the release
  check's update from the previous binary. The changes are new profiles, new `alt_profiles` values
  and the changed `ParseTeam`. An older binary reads them without error: `alt_profiles` and the
  profile keys are already known to it.

### 4.3 Changing later in busmon

On an agent's detail page, **Change client** lists the profiles of §4.1. On Enter, busmon runs the
command, which it showed first:

```
agentbus swap <role> --profile <p>
```

swap closes the pane, relaunches the role and proves the new identity. Two changes to it, both in
step 8:

- an alternate counts as allowed without `--force`, as `MayRunOn` already says;
- the same-provider refusal does not apply to an alternate. That refusal stops a quota escape,
  which an alternate never is: `checkAlternates` allows the same provider for that reason.

`--force` is never sent from busmon.

**Saving the change** for the next startup is Q3. With the recommended answer, busmon first runs
`agentbus start <p> --save` with the team as it will be, then the swap.

## 5. Request 3: auto mode for this folder, a launch flag

### 5.1 The choice

The panel asks once per project: **Accept auto mode in `<folder>`?** The answer is saved as
`[start] auto = true|false`.

- **yes:** each role launches exactly as `roles.toml` says, as today.
- **no:** each role launches in its client's ask-before-acting mode (§5.2).

The panel lists each role's mode before the question. A mode `elevated()` reports (Claude
`bypassPermissions` or `dontAsk`, Codex `approval = "never"` or `danger-full-access` or
`auto_review`, kimi `yolo` or `auto`, grok `bypassPermissions` or `dontAsk`, agy `skip` or `auto`)
is marked `elevated`. **The folder choice never raises a mode.**

- "yes" launches what the manifest already launches today, elevated modes included. Those are
  already announced at launch by `elevated()`, and they are the manifest's choice, written in the
  release-gated file.
- "no" lowers every mode in the table below.
- r1's kimi `never-ask` value is withdrawn: this spec adds no mode (reviewer-codex).

`rolecfg/launch.go:build` receives the answer. With `auto = false` it rewrites the profile's
options through the table below before building the argv; `elevated()` then reports what is left.

### 5.2 The lowering, for every value

| Client (version on this host) | Values lowered under `auto = false` | Lowered to | Left as is |
|---|---|---|---|
| Claude Code 2.1.337 | `auto`, `acceptEdits`, `dontAsk`, `bypassPermissions` | `default` (no `--permission-mode`) | `default`, `manual`, `plan` |
| Codex 0.169.0 | `approval = "never"` → `on-request`; `sandbox = "danger-full-access"` → `workspace-write`; `reviewer = "auto_review"` → removed (escalations go to the person) | as shown | `read-only`, `workspace-write`, `on-request`, `reviewer_rules` (§8) |
| kimi 2.3.3 | `yolo`, `auto` | no flag (default) | `default`, `plan` |
| grok 1.0.92 | `acceptEdits`, `auto`, `dontAsk`, `bypassPermissions` | `default` | `default`, `plan` |
| agy 1.5.23 | `accept-edits`, `auto`, `skip` | no `--mode` (default) | `default`, `plan`, `sandbox` |

- **Two things still run without asking under `auto = false`** (security L1):
  - the role's `tool_rules` allow list, which Claude Code applies in every mode;
  - a Codex role's agentbus rules file (§8).

  These are the manifest's narrow allows; the panel says so beside the question.
- **A test per value:** each row's values are lowered, and no lowered launch contains a value
  `elevated()` reports. Prior art: `launch_test.go`'s per-client argv tests.
- **kimi** (foureyes 4, security L2):
  - `build` passes `--<permission>` as written. `permission = "yolo"` launches `--yolo` ("Ask When
    Needed" on 2.3.3), and `auto` launches `--auto` ("Never Ask"). `elevated()` already reports both.
  - There is no mapping bug. The directive's table, which calls `--auto` kimi's reasonable mode,
    does not match 2.3.3. Kimi's auto mode, in that sense, is `yolo`.
  - Lowering only removes the flag, so it does not depend on the kimi version and needs no version
    gate.
  - Whether `auto` changed meaning across kimi versions concerns a profile that sets it. None ships.
- **agy, kimi and grok:** the flags come from `--help` on this host. **Their behaviour in each mode
  is unchecked.**
- **Claude's first-time auto notice:** the directive names `skipAutoPermissionPrompt` (user or
  managed settings). This spec does not write it: it is the person's own settings file. Whether a
  role launched with `--permission-mode auto` shows a one-time notice in its pane is **unchecked**.
  Step 2 checks it on a fresh `CLAUDE_CONFIG_DIR` and reports the result.

## 6. Request 1: what to work on, at start

After `agentbus up` has started the team, busmon shows a **start window**:

- **When:**
  - Once per `up` of the project.
  - `up` writes the start's id to `{p}:startup`, a new string key with a TTL of one day.
    - Its key helper goes in `bus/`, like `bus.PauseKey`.
    - Its kind is `KeyRuntime` in `bus/keykinds.go`, beside `pause`.
    - It falls in the runtime class that the agent ACL user may already write.
    - `up` runs as the person (from busmon) or as master (master holds only `up --resume
      --dry-run`, which starts nothing and writes no key).
  - busmon remembers the last id it showed, per project, in its local state.
  - The window opens only after master's `online` status: the text must reach someone.
- **What it shows:**
  - one line of state: the active plan's next task, open requests, and the last report;
  - a text field: "What should the team work on?".
- **Keys:**
  - `Enter` sends the text to master as the person's typed directive, through the same path as
    busmon's compose (`composeSend`).
  - `w` opens the full compose window to master. That is today's `ActAskOrWrite` with no open ask.
  - `o` runs `agentbus init <p>`. The line shows only when the project has no `BUILD.md`.
  - `Esc` closes the window. Nothing is sent.
- **What an agent can do** (security N2): `{p}:startup` and master's status are writable by
  agents. An agent writing them can at most reopen the window once. Nothing is sent without the
  person's Enter.
- **Why not an ask:** an ask's answer goes to `people` with `wake=no` (`bus/asks.go`), and it takes
  the sender's single open-ask slot. Routing it to master would give the same record a second
  meaning.
- **Remote broker:** nothing local is read, so it works over a tunnel too.

**Testing seam:** busmon's model, given a fresh id and master online, shows the window once. A
second poll does not reopen it, and `Enter` produces exactly one typed directive to master.

## 7. Request 4 and the trust question

### 7.1 What still needs a terminal, per client

| Moment | Claude Code | Codex | agy, kimi, grok |
|---|---|---|---|
| Choose team, client, auto | busmon (§3 to §5) | busmon | busmon |
| Folder trust dialog | **pane**: no flag or setting; the key `projects[<root>].hasTrustDialogAccepted` is in `~/.claude.json`, the live state file | **pane**, or §7.2 A: `[projects."<root>"] trust_level = "trusted"` in `$CODEX_HOME/config.toml`; a `-c` override is ignored (checked on 0.169) | first-run-trust §3 found no trust store (kimi 2.2, grok 1.0.77, agy 1.5.4); **unchecked on today's versions** |
| A permission prompt during work | pane; prompt-notify rings, busmon shows `prompt` | pane, unless `auto_review` or a rule (§8) answers it | pane |

Everything except the trust dialog and in-work prompts moves to busmon. busmon names in-work
prompts and never answers them: the dispatcher types only its fixed line.

### 7.2 The decision to put to the person: who answers the trust dialog

Today the person records a folder's trust only in the pane. agentbus reads it and never writes it
(first-run-trust option (b), the person's answer 2026-11-10). The directive proposes reversing that
for the folder the person named, on their explicit yes.

- **A. agentbus writes Codex's trust; Claude Code's stays in the pane until a write is proven safe
  (recommended).**
  - **When:** on the person's typed yes in the start panel, which then runs `start --save --trust
    codex`. agentbus, never an agent (§3.1), writes one key in `$CODEX_HOME/config.toml`:
    `projects[<root>].trust_level = "trusted"`.
  - **The root** (security F1 a; first-run-trust §5 (c)):
    - It is the template's `working_dir`, resolved (`EvalSymlinks`), at the key Codex reads
      (`trust.Key`).
    - It must be a clean absolute path strictly inside the resolved home, and never `~` or `/`.
    - It must hold no control character, no `"` and no `\`. Otherwise the write is refused and the
      file is unchanged.
  - **The write** (security F1 b, c, e):
    - **Encoding.** The file is decoded with the TOML library already used (`BurntSushi/toml`). The
      key is set in the parsed document and written with that library's encoder, never formatted
      by hand. If keeping the person's comments and layout needs a line edit, the key is quoted by
      the library's string encoder, never by `fmt`.
    - **Check after the write.** The file is decoded before and after. The only semantic difference
      allowed is `projects[<root>].trust_level`. Any other difference restores the backup, and the
      write is refused.
    - **The backup.** It is opened with `O_EXCL|O_NOFOLLOW`, mode 0600, beside the file, and its
      path is printed.
    - **The replace.** It is atomic, in the same folder, and keeps the file's mode. A symlinked
      `config.toml` or `CODEX_HOME` is refused.
  - **The person's own setting** (security F1 d): if the root already holds `trust_level =
    "untrusted"`, the panel shows it, and only a yes that names it changes it.
  - **The Codex version** must be one whose format this build checked. The write is read back
    through `trust.CodexTrusted`. Otherwise it is refused, and the pane dialog stays, named in For
    you.
  - **Revoke** (security F1 f, foureyes 8): `agentbus trust revoke <p>` removes only the key of the
    template's current `working_dir`, and only while its value is still `"trusted"`. It never reads
    a list of entries from the template, which any local process can edit. It is a person's command
    and refused for an agent (§3.1). It goes through the same backup and replace.
  - **Claude Code** keeps the pane dialog, named in For you as today:
    - `~/.claude.json` is rewritten by every running Claude Code, and a Claude team is running
      whenever a second project starts. A write risks being lost, or overwriting newer account
      state (first-run-trust §5 (c), not disproved).
    - Step 3 first tests a write while Claude Code runs, against a separate `CLAUDE_CONFIG_DIR`,
      never the person's file. A later PR may add `claude-code` to `--trust`, on the same terms,
      only if that test proves the write safe.
  - **One key to the pane:** busmon's trust row gets `a`, which attaches the person to that pane
    through the holder's attach (the person's own act). busmon never sends the dialog's keys
    itself.
- **B. No write, as today; only the `a` key.** No client file is ever written. One dialog remains
  per new project and client.
- **C. agentbus writes both, Claude Code too, now.** Claude Code's write would be allowed only
  while no Claude Code runs on the host. With a team up that is refused almost always, so C gives
  nothing more than A until the race is solved.

**What trusting does, whatever the choice.** Trusting lets the client run the repository's own
settings, hooks and MCP servers. For a repository the person did not write, the dialog was the one
warning. Before asking for the typed yes, the panel shows:

- what the folder carries, by name only: `.claude/settings.json` and its hooks, `.mcp.json`,
  `.codex/config.toml`, `AGENTS.md`, `CLAUDE.md`;
- whether the folder is a clone of a remote the person does not own (the remote's host and owner).

### 7.3 Risks of A, for the security review

- **Injection through the path.** A path holding quotes, backslashes, brackets or newlines could
  add keys to the person's user-wide Codex config. It is closed by F1's path checks, the encoder
  and the semantic diff (§7.2). Tests:
  - a root with `"`, with a newline, and with `]` plus a newline is refused, and the file is
    byte-identical afterwards;
  - a write that would change any other key restores the backup.
- **A format change in Codex.** Closed by the version allowlist, the read-back and the backup.
- **A concurrent write.** Codex rewrites `config.toml` when the person trusts a folder in its own
  dialog. A Codex write between agentbus's read and its replace can go either way:
  - agentbus's key is lost: the folder asks again, which is the safe direction;
  - or Codex's newer change is lost.

  The backup and its printed path are the remedy. The race is narrower than Claude's, but real, and
  the panel says so.
- **The user layer.** `$CODEX_HOME` is user-wide, so the trust also applies to the person's own
  Codex sessions in that folder. That is what trusting a folder means, and the panel says it.

## 8. Codex's bus access, and the second reviewer

### 8.1 What blocks reviewer-codex today, and what is checked

Checked with `codex execpolicy check` on codex-cli 0.169.0 (scratch rules files, 2026-12-05):

| Rule (allow) | Command | Result |
|---|---|---|
| `["agentbus", [six verbs]]` | `agentbus status reviewer-codex idle x` | allow |
| same | `agentbus deliver x` | no match |
| same | `agentbus -p p status a idle` | **no match**: a global flag before the verb defeats the prefix |
| same | `bash -lc 'agentbus status a idle'` | no match in `check` |
| `[…, "subscribe", "--drain", "reviewer-codex"]` and `[…, "subscribe", "--drain", "--brief", "reviewer-codex"]` | `agentbus --project p subscribe --drain reviewer-codex` / `… --drain --brief reviewer-codex` | allow / allow |
| same | `… subscribe reviewer-codex` (plain) / `… subscribe --drain coder` | no match / no match |
| `[…, "gate", "reviewer-codex"]` | `… gate reviewer-codex` | allow |
| same | `… gate close reviewer-codex x` | no match |
| same | `… gate reviewer-codex close` | **allow**: trailing arguments are free (§8.2 item 4) |

Codex's docs, read through Context7 from `codex-rs/prompts/.../on_request.md`:

- A command matched by an allow rule runs **outside the sandbox**. That is what reaches Redis.
- Rules are **not evaluated** for a command with an environment prefix (`FOO=bar cmd`), a
  redirection, a substitution or a wildcard. So `AGENT_BUS_PROJECT=p agentbus …`, `agentbus … 2>&1`
  and `msg=$(…)` match no rule, and the call falls back to the read-only sandbox.

Two more facts:

- **The person's `~/.codex/rules/default.rules` already allows all of `agentbus`** (line 1;
  codex-auto-approve §2). `roles codex-allows --prune` is built to remove it on the person's yes.
  That allow did not help on pg-slow-demo. This fits the forms above, if the reviewer's calls were
  wrapped; it is **inferred, not proven**. Step 5 reads that session's rollout file.
- **codex-auto-approve's scoped rules** (`agentbus-<p>.rules`, pinned to `--project <p>` and to the
  role): the CLI side is built (#959). The launch write of the file is **not built**, and no
  profile sets `reviewer_rules`.

### 8.2 What to build, on codex-auto-approve's design

1. **codex-auto-approve step 2:** the launch writes `$CODEX_HOME/rules/agentbus-<p>.rules`, mode
   0600, byte for byte at every launch. Set `reviewer_rules = "on"` on `codex-review`.
2. **The rules file adds** (each line pinned by `--project <p>` first; `<role>` is the rules role):
   - `subscribe --drain <role>` and `subscribe --drain --brief <role>`: the dispatcher's wake line
     and the skill's form. A plain `subscribe` does not match, which is intended, because it
     acknowledges older entries unseen (foureyes 2).
   - `gate <role>`: listing only. `gate close …` never matches, because its third token is `close`.
     `rolecfg` refuses a rules role named `close`, or any other gate sub-verb.
   - `reports` and `thread`: read verbs that name no author.
   - The write verbs stay as codex-auto-approve shaped them: `verdict --as <role>`, `report
     <role>`, `status <role>`.
3. **One spelling, with a fixed order:**

   ```
   agentbus --project <p> <verb> <the pinned tokens, in the order above> <the rest>
   ```

   - no environment prefix;
   - no redirection;
   - no `$(…)`;
   - the message as plain trailing words. `report` and `verdict` take no `--file` today. A
     multi-line message stays an open point for step 5, and must never become a way to pass a file
     the sandbox could not read.

   This spelling goes in the reviewer's skill paragraph and in the launch prompt of a rules role.
   It answers "it did not ask until told to": once the spelling is right, there is nothing to ask.
4. **A flag audit inside the CLI** (security F2 b, c). A matched call runs unsandboxed, and a
   prefix leaves its trailing arguments free. So whenever the caller is a rules role, the CLI
   refuses, before any read or write:
   - any flag of the allowed verbs, global flags included, that reads or writes a local path, or
     that selects a broker URL, user, password, config or projects directory. The audit lists them
     at the head the rules ship with. `extractFlag` scans every argument, so a word of a message can
     be a flag;
   - trailing arguments where the verb takes none: `gate <role> close` is refused;
   - `--project` with a value other than the rules file's project.

   **The test** runs each allowed prefix with each such flag and with a trailing sub-verb, and
   expects a refusal with nothing read or written.
5. **A failed call names the fix.** The remedy text of codex-sandbox-network part 2's health check
   (built) gains one line: "a Codex call outside the rules spelling falls back to the sandbox: use
   `agentbus --project <p> <verb> …`".

**The `CODEX_HOME` caveat.** `$CODEX_HOME/rules/` is user-wide, so the person's own Codex sessions
load `agentbus-<p>.rules` too, in any repository, including one whose instructions are hostile.

- **Write verbs** pin the role, and the CLI binds that role to its own session through the holder's
  proof (codex-auto-approve §4 A). Another session cannot write as reviewer-codex.
- **`subscribe --drain <role>`** acknowledges the role's waiting entries, so it is bound like the
  write verbs. The CLI runs it only from the role's own session, proven by the holder
  (`rulesbind.go`'s proof extended to `subscribe`).
  - From any other session (the person's Codex, another agent), the rule still matches, but the
    CLI refuses before any read or acknowledgement. No entry of the role is consumed.
  - Test (step 4): a faked second session's `subscribe --drain reviewer-codex` is refused; the
    role's pending and unread entries are unchanged; the role's own session then drains them.
- **Read verbs** (`reports`, `thread`, `gate <role>`): they run unsandboxed and without a prompt in
  any of the person's Codex sessions. They read what the reviewer user may read, and they
  acknowledge nothing.

**It narrows today's exposure:** the person's `default.rules` already allows all of `agentbus`. Q5
says this plainly. A team-only `CODEX_HOME` would remove the caveat, but Codex keeps its login and
history in that folder, so the team's sessions would need their own login.

### 8.3 The second reviewer starts with the team

The panel's team list (§3) gets a line, **Second reviewer**:

- **Default:** `reviewer-codex` when Codex is installed. It goes into the template as a team tab: a
  pop role in a team (§3.2), tier unchanged.
- **None** when Codex is missing. The line then says: "deliveries will need
  `delivery.single_approval = small` or a second reviewer".
- **reviewer-agy is not offered yet** (security L3). A reviewer's verdicts are proven only once its
  role is in `broker.reviewers`, with its own broker user and relay, and its sandbox's bus access
  is checked. Until then its verdicts are as forgeable as an agent's. A later spec adds it on those
  terms.
- **The default team**, when started from busmon, becomes master, coder, foureyes, sentinel and the
  second reviewer. `start.team`, when the person set it, still wins.

**Order:** reviewer-codex in the default team is useful only once §8.2 lands, so step 6 comes after
steps 4 and 5.

## 9. Build: small PRs, in series

| Step | PR | Owner | Depends on |
|---|---|---|---|
| 1 | `start --save` (template only, no `up`, no `start.team`, no console); agent callers refused for `--save` and `--yes`; `ParseTeam` and `fileTeam`: a pop role in a team, except `approval = "person"` roles, and the check through `MayRunOn`; `[start] auto`; `build`'s lowering (§5.2) with a test per value | coder | — |
| 2 | busmon start panel (§3 to §5): profiles per role, install and model state, elevated marks, the auto question, the argv shown before Enter, then `up`; palette entry. Ships the `alt_profiles` of Q2 (release gate + update from previous). Also checks Claude's first-time auto notice on a fresh `CLAUDE_CONFIG_DIR`, as a note in the PR | coder | 1, Q2 |
| 3 | trust per Q1. With A: `--trust codex` and `trust revoke` per §7.2 with §7.3's tests, plus busmon's `a` on the trust row. Also the Claude write test against a separate `CLAUDE_CONFIG_DIR`, reported | coder, security review | 2, Q1 |
| 4 | codex-auto-approve step 2, `reviewer_rules = "on"`, the added lines (§8.2 items 1 and 2), the flag audit and its test (item 4), `subscribe --drain` bound to the role's own session with its test (§8.2 caveat) | coder, security review | — |
| 5 | the one spelling: skill paragraph, launch-prompt line, health-check remedy text; reading pg-slow-demo's rollout to confirm or refute §8.1's inference | coder | 4 |
| 6 | the second reviewer in the panel and the default team (§8.3) | coder | 2, 5, `first-request-lost` |
| 7 | start window (§6): `{p}:startup` (kind, helper) written by `up`, busmon's window, `Enter`/`w`/`o`/`Esc` | coder | 2 |
| 8 | busmon **Change client** (§4.3); swap accepts alternates without `--force`, same provider included; save per Q3 | coder | 2, Q3 |

Steps 4 and 5 do not depend on the panel and can start at once: they fix pg-slow-demo's blocker
first. Every step that changes `roles.toml` runs the release gate before its challenge.

## 10. Questions for the person (French-ready, recommended option first, one decision each)

Five questions, so two asks: Q1 to Q4, then Q5.

**Q1. Folder trust: who answers "do you trust this folder?"**
Context: today you answer it in the agent's pane, and agentbus only reads it (your choice of
2026-11-10). Writing it saves that step but reverses that choice. Claude Code's file is rewritten
constantly by every running Claude.

- **A (recommended):** agentbus writes Codex's trust after your typed yes in busmon: for that
  folder only, checked, with a backup, revocable. Claude Code stays in its pane, one key away in
  busmon, until a test proves writing its file is safe.
- **B:** no write at all. Only the busmon key that opens the right pane.
- **C:** agentbus writes both now. Claude Code's would be refused whenever another Claude runs,
  which is almost always.

**Q2. Which clients to offer at start for coder and foureyes?**
Context: today every startup role is Claude only. agy, kimi and grok have not been tried on the
bus for coding or review.

- **A (recommended):** coder: Claude Opus, Claude Sonnet or Codex. foureyes: Claude Opus or Codex.
  The others after a trial.
- **B:** Claude only, as today, but chosen in busmon.
- **C:** every installed client for every role, the untried ones marked "untried".

**Q3. A client changed in busmon: kept for the next startup?**
Context: changing an agent's client in busmon restarts it on the new one. The question is whether
the next start of the project keeps it.

- **A (recommended):** yes, the change is saved in the project.
- **B:** no, this session only. The next start returns to the saved choice.

**Q4. The second reviewer at startup?**
Context: delivery requires two approvals, and the default team has only foureyes. P1 on
pg-slow-demo was never delivered.

- **A (recommended):** start reviewer-codex with the team when Codex is installed. Otherwise
  busmon warns you at startup.
- **B:** keep popping it on demand, with a warning at the first approval that a second one is
  needed.
- **C:** allow delivery with one approval for small changes by default
  (`delivery.single_approval = small`).

**Q5. Codex's agentbus rules also apply to your own Codex sessions (`~/.codex/rules`). OK?**
Context: they let any Codex session of yours, in any repository, run a few agentbus reads
(reports, threads, the reviewer's gate) without asking and outside its sandbox. They do not let it
write in the reviewer's name, nor read the reviewer's waiting messages: both are refused unless
the call comes from the reviewer's own session, proven by the holder. Your saved rules already allow all of
agentbus today, so this narrows it.

- **A (recommended):** yes, keep one shared `~/.codex`.
- **B:** a separate Codex folder for the team. Your sessions are isolated, but the team needs its
  own Codex login, and its history is separate.

## 11. Out of scope

- The fix for the first request that looked lost (`first-request-lost`, coder).
- Changing master's client.
- Writing `roles.toml` or a client's settings file from busmon.
- Answering any in-work permission prompt for the person: the dispatcher stays the one automated
  pane writer, with its fixed line.
- agy, kimi and grok as coders or reviewers until a live trial; reviewer-agy until its reviewer user
  exists (§8.3).
