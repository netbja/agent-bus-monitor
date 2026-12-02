# A project's delivery base: shown where it is set, offered, written only by the person (delivery-base-ui)

Status: r5 (r4: reviewer-codex, init's choice list for all three candidates), the person's answers folded in (§8: Q1 = B, Q2 = A; reply 1796249281780-0, relayed by
master in directive 1796249333127-0, task `delivery-base-ui-answers`). r3 was approved by foureyes
and reviewer-codex and merged as #953. Earlier rounds: r2 (reviewer-codex, a stale merge-queue
record), r1 (foureyes, the template rewrite on a team change, and the registry row). Source: the
person's typed request, relayed by master on 2026-12-02 (task `delivery-base-ui-spec`, directive
1796248178827-0). Base: origin/dev.

## 1. Today

- **Where the base lives.** A project's base lives in its template,
  `~/.config/agentbus/projects/<p>.toml`, under `[delivery] base`:
  - `rolecfg.TemplatePath` and `rolecfg.DeliveryBase` read it (`rolecfg/deliverybase.go:15`, `:25`);
  - it takes precedence over the machine key `delivery.base` (default `main`, `config/keys.go:776`);
  - `forge.ProjectDeliveryBase` (`forge/deliverbase.go:12`) returns the base and its source.

  Every user calls `forge.ProjectDeliveryBase` at each use, with no cache: requests, missions,
  `init`, retro, the board-drift, losable and merge-queue chores. Only `deliver` reads
  `rolecfg.DeliveryBase` itself (`cmd/agentbus/deliver.go:121`). So a new value applies at the next
  call, with no restart.
- **The person added the table by hand** to this project's template, and this machine has no other
  writer for it: no command writes the template's `[delivery]` table, and
  `rolecfg.TemplateTeam` never renders one (`rolecfg/template.go:67`).
- **`agentbus config` shows two answers.** Live on 2026-12-02, installed `v0.35.0-2`:
  - the key row reads `delivery.base main default … on service restart`;
  - the footer reads `project agent-bus-monitor: … delivery base dev (template …/agent-bus-monitor.toml)`
    (`cmd/agentbus/configcmd.go:189`, `:426`).

  The row is the machine key; the effective value is only in the footer.
- **busmon's settings page** shows `delivery.base` from `config.toml` alone (`settingsGroups`,
  `cmd/busmon/settings_page.go:110`), so it reads `main (default)`. Editing it writes the machine
  key in `config.toml`, which this project's template then overrides: the edit appears to do
  nothing.
- **A side effect of the hand edit.** `agentbus start` changes a team only in a template that
  `regenerate` reproduces byte for byte (`cmd/agentbus/start.go:343`). A template carrying
  `[delivery]` never matches, because `TemplateTeam` does not write one. So start now refuses
  team changes for this project, with "was edited by hand".

## 2. Show the effective value and its source

With a project (`--project` or `AGENT_BUS_PROJECT`):

- **`agentbus config`.** The `delivery.base` row shows the project's effective value and its source:
  `dev  template ~/.config/agentbus/projects/agent-bus-monitor.toml`. The machine value follows on
  the same row as a note, `(machine: main, default)`, and its applies column is the registry's
  (below). The JSON row gains two additive fields, `machine_value` and `machine_source`, set only on
  this row. A template that does not decode reads `unknown`, with the existing warning. Without a
  project the row is unchanged.
- **busmon settings page.** In the Delivery group, two rows:
  - `delivery base (this project)`: the effective value and its source. The template, the machine
    key or the default each say which. Editable as §3 below.
  - `delivery.base (machine)`, relabelled `delivery base, projects without their own`: today's row,
    editable as today, with the note "this project uses its template's dev" when a template
    overrides it.
- **The registry row itself** (foureyes on r1). Today `config/keys.go:776` declares `delivery.base`
  read by "agentbus deliver, agentbus missions, dispatch" and applied on service restart
  (`config/applies.go:75`). In fact every reader resolves it at each call (§1).
  - It becomes `AppliesRun`.
  - Its `ReadBy` lists the readers: deliver, missions, requests and request steps, init, retro,
    and the dispatcher's board-drift, losable and merge-queue chores.
  - A value from the environment still reaches the services only at their restart, as for every
    key: their environment is frozen at `up`.
- **busmon's Delivery and merge-queue headers**, which today name no base, gain nothing. The two
  rows above are the one place to read it.

## 3. The writer, and its fence

**One function**, `rolecfg.SetDeliveryBase(env, project, base string) (old string, err error)`. A
`base` of `""` removes the table.

- **It refuses, writing nothing**, in four cases:
  - a `base` that is not `config.ValidBranchName`;
  - a project with no template (init or start writes the template; §5);
  - a template that does not decode;
  - a result that does not read back right (below).
- **The edit.**
  - If the template equals what `regenerate` writes for it (it was never edited by hand), the new
    bytes are that regeneration with the new base.
  - Otherwise it is a line edit. It replaces the `base =` line inside the `[delivery]` table, or
    inserts `\n[delivery]\nbase = "<b>"\n` after the top-level keys, before the first table.

  Either way it then decodes the result. The base must read back as `<b>`, and `name`,
  `working_dir` and the tabs must decode the same as before. Otherwise it refuses.
- **The write.** It keeps the file's mode, writes a temp file in the same directory, syncs it, then
  renames it over the template. It first keeps the previous bytes as `<p>.toml.prev`, one copy that
  each write replaces.
- **The template format.** `TemplateTeam` gains the base and renders `[delivery]` exactly as the
  person wrote it today: after `working_dir`, a blank line, `[delivery]`, `base = "dev"`.
  `relaunch.Template` gains `Delivery.Base`, and `regenerate` passes it on. The person's current
  file, and any file this function writes, then counts as unedited again, which ends §1's start
  refusal. A test holds the person's layout byte for byte.
- **Every template writer keeps the base** (foureyes on r1). Once the "edited by hand" check
  passes, a team change rewrites the template whole, through this chain:
  1. `agentbus start` (`cmd/agentbus/start.go:264`, `up … new --roles <team>`);
  2. `scripts/bootstrap` `write_template` (`scripts/bootstrap:81`);
  3. `agentbus roles template` (`cmd/agentbus/roles.go:210`);
  4. `rolecfg.TemplateTeam`.

  None of them carries a base, so the project would fall back to `main` with no message. Each
  writer, and what it does:

  | Writer | Change |
  |---|---|
  | `rolecfg.TemplateTeam` (and `rolecfg.Template`, its wrapper with no team) | takes `base`; `""` renders no table |
  | `regenerate` (`start.go:371`) | passes `tpl.Delivery.Base` |
  | `agentbus roles template` | gains `--keep-base <path>`: the base `rolecfg.DeliveryBase` reads from that file, `""` when it has none. An undecodable file is refused, and nothing is printed. |
  | bootstrap `write_template` | passes `--keep-base "$template"` whenever `$template` exists, so every rewrite keeps the base, whatever started it |
  | `rolecfg.SetDeliveryBase` (above) | the only writer that changes the base |
  | backup restore (`backup/restore.go`) | restores the template's bytes whole, base included: no change |

  So no path rewrites a template without its base. A base changes only through `SetDeliveryBase`.
- **The audit.** After each write it appends the line
  `bus.AuditAfter{Action: "delivery-base", Actor: <the person's name>, Target: <p>, Detail: "<old> → <new>"}`.
  `delivery-base` joins `AuditActions`. The line is best effort: a broker that is down never undoes
  the write.

**Who calls it: the person's process only.**

- **The CLI** is `agentbus delivery-base [<branch> | --unset]`.
  - With no argument, it prints the effective value and its source.
  - To change the base, it is refused from an agent: `agentcaller.Refuse`, the guard of `agentbus
    init` (`cmd/agentbus/initstart.go:80`).
  - It needs a terminal. It prints the diff and reads a typed `yes`. There is no `--yes`.
- **busmon** is the person's process (`--as`). The page row and the For-you offer (§4) show the same
  diff and write on `y`, as the page's other writes do (`cmd/busmon/settings_ui.go:303`), after the
  same `agentcaller.Refuse` check.
- **No agent and no service writes it.** The dispatcher and master never call `SetDeliveryBase`.
  When master or the architect believes the base is wrong, they say so in an ask. The person then
  sets it from busmon or the CLI.

## 4. The offer

busmon computes the offer for the open project, at load and on its slow refresh. The check runs
local git and reads the bus only, with no network.

- **When.** The project has a template with no base, and one of these holds:
  - **(a) PR bases.** The open, non-draft PRs all target one branch other than the effective base.
    Today the merge queue reads each PR's base (`mergequeue/derive.go:134`, `res.Bases`) but uses
    it only within its pass (`internal/dispatchsvc/mergequeuechore.go:543`, `:555`). The record
    (`bus.MergeQueueRecord`, `bus/mergequeue.go:202`) does not keep it. So the record gains one
    additive field, `pr_bases`: open non-draft PRs counted by base, as `{"dev": 3}`. It is written
    in the chore's existing fenced write, beside `base`, on a successful pass only, together with
    `items` (a pass with no open PR writes `{}`). An absent field reads as no signal.
  - **Only a fresh record counts** (reviewer-codex on r2). A failed pass updates `attempted_at` and
    `reason` but keeps the last success's `items` (`FencedPutMergeQueue`), and so its `pr_bases`.
    Signal (a) therefore reads `pr_bases` only from a record that passes the test merge approval
    already applies (`bus/mergeapproval.go:278`):
    - `reason` is empty;
    - `items_at` is non-zero and equal to `attempted_at`;
    - `items_at` is at most `bus.MergeQueueFresh` (10 min) before the broker's `TIME`.

    That test becomes one method, `MergeQueueRecord.Fresh(now time.Time) bool`, and both callers
    use it. Any other record — failed, stale, expired (`MergeQueueTTL`), or unreadable — gives no
    signal (a). busmon then judges on (b) alone, and a row already shown on (a) is withdrawn at
    the next refresh. It never offers a branch from data older than the freshness bound.
  - **(b) A development branch ahead.** The candidates are `dev`, `develop` and `development`, in
    that order (the person's Q1 = B). A candidate counts when:
    - `refs/remotes/origin/<candidate>` exists in the template's `working_dir`;
    - it is not the effective base;
    - it has commits that `origin/<effective base>` lacks (`git rev-list --count`, one call per
      candidate, local refs only).

  When (a) holds, (a) names the branch, whatever (b) finds. Live on 2026-12-02, (b) held for this
  project with `dev` alone: 38 commits.
- **Several candidates ahead** (b only). busmon never chooses between them:
  - The row names each one with its count, in the candidate order: `… origin/dev is 38 commits
    ahead of main, origin/develop 4: deliver to which?`.
  - `Enter` opens a choice of those branches, with none pre-selected. `←→` picks one, and the
    template diff (§3) for that branch follows. `y` writes it. Esc writes nothing.
  - `n` dismisses the offer for that set of branches. The dismissal key is the project and the
    sorted set, so the row comes back when a branch joins or leaves the set.
  - With one candidate, the row is the single-branch row below, unchanged.
- **What.** A For you row: `agent-bus-monitor delivers to main (default), but 3 open PRs target dev:
  deliver to dev?`, or `… origin/dev is 38 commits ahead of main …`.
  - `Enter` shows the template diff (§3), and `y` writes it.
  - `n` means "not for this project". busmon keeps the dismissal in its own state file, keyed by
    project and branch, or the set of branches when several are named
    (`<paths.StateDir(project)>/offers.json`, beside the history and `suspend.log`). The row comes
    back only if what it names changes. A For you row
    that busmon computes has a precedent: the pause row (`cmd/busmon/pausebanner.go:60`).
- **Never silent.** Nothing is written without the `y` on the diff.

## 5. init, start and onboarding

- **`agentbus init <p>`** is already the person's act at a terminal (`initGuard`), and it reads the
  base for the onboarding directive (`cmd/agentbus/initstart.go:69`). Before that read, if the
  template has no base and §4's (b) holds in the repository, it asks on the terminal:
  - **One candidate:** `origin/dev is N commits ahead of main: deliver to dev? [yes/no]`. A typed
    `yes` calls `SetDeliveryBase`.
  - **Several:** it lists them with their counts and asks `deliver to which? [<every candidate
    found, in candidate order>/no]`. The choice list is built from the candidates found, never
    written out by hand. With `dev` and `develop` ahead it reads `[dev/develop/no]`; with all three,
    `[dev/develop/development/no]`. A typed name from that list calls `SetDeliveryBase` with it.
    A name not in the list is refused, and the question is asked again.

  Anything else keeps the base and says how to change it later. Without a terminal it prints that
  line and asks nothing. The onboarding directive then names the base it resolves (the onboard
  skill's `base <base>`, `skills/agent-bus-onboard/SKILL.md:12`).
- **`agentbus start`**, when it writes a new template, asks nothing, because it often runs
  without a person. When (b) holds, it prints one line naming each candidate: `origin/dev is ahead
  of main: agentbus delivery-base dev, or busmon's For you`. With several, the line is `origin/dev,
  origin/develop are ahead of main: agentbus delivery-base <branch>, or busmon's For you`.
- **The onboarding skill** gets one line: the architect never sets the base; when the interview
  shows the team works on a branch other than the resolved base, the architect asks the person.

## 6. Tests

- **`rolecfg.SetDeliveryBase`:**
  - An unedited template is regenerated with the base, and it still equals `regenerate`.
  - A hand-edited template gets the line edit: the base line is replaced, or the table inserted
    before the first `[[tabs]]`. Its other bytes stay as they were, and `.prev` holds the old
    bytes.
  - `--unset` removes the table.
  - Each refusal writes nothing: an invalid name, a missing template, an undecodable template, and
    a read-back mismatch (forced by a stub).
- **The person's layout:** `TemplateTeam(…, base "dev")` reproduces this project's live template
  shape, and `agentbus start`'s "edited by hand" check passes on it.
- **A team change keeps the base** (foureyes on r1). `agentbus start` adds a role to a project
  whose template has `base = "dev"`, through the real bootstrap with stubbed services. The new
  template still has `[delivery]`, `base = "dev"`, byte for byte where the layout is, and
  `ProjectDeliveryBase` still returns `dev`. Also: `roles template --keep-base` with a file that
  has no base renders no table, and with an undecodable file it fails with nothing printed.
- **The guard:** with `AGENT_BUS_AGENT` set, or under an agent's ancestry, `agentbus delivery-base
  dev` is refused. Without a terminal it is refused too.
- **The display:**
  - The `config` row with a template base shows `dev template …` and the machine note.
  - Without a project, the row is unchanged.
  - The JSON row carries `machine_value` and `machine_source`.
  - busmon's page shows both rows with their sources. A golden covers it.
- **The offer:**
  - Signal (a) alone, (b) alone, and both: (a) names the branch.
  - **Freshness.** A record whose last pass failed (`reason` set, older `items_at`), or whose
    `items_at` is older than `MergeQueueFresh`, gives no signal (a), even with `pr_bases` present.
    A row offered on (a) is withdrawn once the record goes stale. `Fresh` keeps merge approval's
    present cases.
  - The merge-queue chore writes `pr_bases` (count per base, drafts left out) in its fenced
    write; a record without the field gives no signal (a).
  - No row when the template has a base, or after `n` for the same branch.
  - The row comes back when the branch changes.
  - **Q1's candidates.** Each of `dev`, `develop` and `development` alone offers that branch. A
    candidate equal to the effective base is never offered. `develop` and `dev` both ahead give a
    row naming both, in the order dev then develop, with no branch pre-selected; `y` writes only the
    branch picked. A dismissal of `{dev, develop}` hides that row and not a later `{dev}`-only row.
    (a) holding names its branch even when (b) finds others.
  - `init` with two candidates asks `deliver to which? [dev/develop/no]`, and writes only the typed
    name. With all three ahead, the choice reads `[dev/develop/development/no]`, and typing
    `development` writes `development` (reviewer-codex on r4). A name outside the list writes
    nothing and asks again.
  - `y` writes, and the audit line follows on a test broker.
- **init** asks only on a terminal, writes only on `yes`, and the directive names the new base.

## 7. Order

One build PR. §3's `TemplateTeam` and `regenerate` change comes first in it, because it also
unblocks `agentbus start` for this project. If master prefers, it can go first as a fix of its own.

## 8. Questions for the person

- **Q1. Which branches can §4's signal (b) offer?**
  - A (proposed): `dev` only. Signal (a) still offers whatever branch the open PRs target.
  - B: `dev`, `develop` and `development`.

  **Answer (the person, typed, 2026-12-02, reply 1796249281780-0): B.** §4 offers all three, and
  lists several when more than one is ahead.
- **Q2. Should the CLI exist, or only busmon and init?**
  - A (proposed): yes, `agentbus delivery-base`, for a person working without busmon (over
    SSH).
  - B: busmon and init only, so there is one fewer write path.

  **Answer (the person, typed, 2026-12-02, same reply): A, yes.** §3's
  `agentbus delivery-base [<branch> | --unset]` stays as specified.

## 9. Not covered

- **A per-project base for other delivery keys.** The single-approval keys are per project in
  `config.toml`, a different table, unchanged here.
- **Changing the base of open PRs.** A new base applies to the next `deliver`. PRs already open keep
  theirs, and the merge queue shows them as today.
- **Writing the template from an ask's typed answer.** That would need a service to write the
  person's file, a new writer that this spec avoids.
