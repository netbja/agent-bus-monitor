# Quota thresholds as busmon settings: design (P1-10)

Status: r3, the person's answers (§8, 2026-11-16) folded into the design; built. r4 (2026-12-01,
subject `quota-table-spec`) adds §9, the Quotas table, for review; not built.
Asked by: the person's reliability plan (directive 1794830959056-0, item 10), through master.
Base: origin/dev `e6d9cfcc` (r1, r2); r3 on origin/dev `510244c9`.

The person's three requests:

- **(a)** An editable "start nothing new above" threshold, separate from the warning threshold, plus
  `quota_hold`, per project. They need validation, and the services must be restarted or reloaded
  for them.
- **(b)** The drain shown with its reason, the current usage, and the reset as a date and a time.
  It said "13:59" for tomorrow's 13:59.
- **(c)** `agentbus run reset` does nothing while usage is above the threshold: the drain comes back
  silently. It must say so. The person also needs an explicit "override the drain until <time>"
  action in busmon.

## 1. What exists today

Read from the code at the base, with the lines that do it.

### 1.1 The settings

`config/keys.go:240-264` holds the registry rows:

| Key | Env | Default | What it does |
|---|---|---|---|
| `dispatch.quota` | `AGENT_BUS_QUOTA` | on | the whole quota policy |
| `dispatch.quota_warn` | `AGENT_BUS_QUOTA_WARN` | 85 | warn **and** drain (§1.2) |
| `dispatch.quota_hold` | `AGENT_BUS_QUOTA_HOLD` | 95 | hold the provider's agents; pause the project if it is master's |
| `dispatch.quota_max_age` | `AGENT_BUS_QUOTA_MAX_AGE` | 30m | an older reading is unknown for the policy |
| `dispatch.quota_long_hold` | `AGENT_BUS_QUOTA_LONG_HOLD` | 2h | a hold longer than this asks master for a decision |

- **Validation:** both thresholds are a positive percent (`filePositivePercent`). Nothing checks
  `warn < hold`.
- **Where they are read:** `serviceQuota` (`cmd/agentbus/quotacmd.go:195-212`) reads them **once,
  when the dispatch service starts**, through `config.Machine`: the env first, then `config.toml`.
  A change applies only after the dispatch service restarts.
- **Per project:** the only per-project source is the service env file (`Paths.EnvFile(project)`,
  `service/env.go`), which `up` writes and the unit loads. It sits above `config.toml`. No screen
  edits it.
- **busmon:** the keys are in the Services group (`config/group.go:30-32`), but the Settings page
  shows only `servicesOnPage` (`cmd/busmon/settings_page.go:89`), and the quota keys are not on it.
  They are reachable only by editing `config.toml` or the env file by hand.

### 1.2 What `quota_warn` triggers

`dispatch/quota.go:134-164`. For each provider in use, for each usable window at or above
`WarnPct`, three things happen:

1. **Agents with work are warned:** `quotaWarnAgents`, run-budget §4. Once per window and agent,
   each agent on that provider holding an accepted task or `working` gets "finish your step,
   commit … start nothing new".
2. **The run drains:** if the provider is master's (`coord`), `quotaDrainRun` calls
   `FencedRunDrain(why = quota:<p>)`. The run enters `draining`. Master and the person are told
   once per drain episode (`quotaDrainTell`, marks `run-drain` / `run-drain-person`, episode
   `<run start>:<drains>`).
3. **Master is warned:** once per window (`warn:<p>:<window>` mark) master gets the directive
   `Quota <p> 88% (five_hour, resets 13:59): finish what is in flight, start nothing new.`

So today "warn" and "start nothing new" are **one threshold**.

**The drain ends** (`FencedRunQuotaRelease`) when the provider is not held and every usable window
is under `WarnPct` (`warnClear`, quota.go:224 and :402), or at the hold's release (`release`,
quota.go:312).

**`quota_hold`** (quota.go:166-238) holds the provider. Its agents are not woken. If it is
master's provider, the project pauses until the reset plus 2 minutes (`FencedQuotaPause`).

### 1.3 The times shown

- **Format:** every quota message formats the reset as `Format("15:04")`: quota.go:157 (master's
  warn), :455 (the agents' warn) and :473 (the drain's detail).
- **Why "13:59" was wrong:** a `five_hour` window resets within 5 hours, but a `seven_day` window
  can reset tomorrow or in six days. So "resets 13:59" can mean a time that is a day or more away.
  That is the field report.
- **busmon:** the account cards use `resetClock` (`cmd/busmon/account_cards.go:110`). It shows
  `15:04` when the reset is within 24 h, else `Mon 15:04`. Tomorrow 13:59 seen at 14:30 today is
  within 24 h, so busmon also shows "13:59".
- **`agentbus run`** (cmd/agentbus/run.go:42-99) prints the state, `since`
  (`2006-01-02 15:04`), `why` (`quota:anthropic`) and "drain until the quota's release". It does
  not print the usage or the reset.
- **busmon does not read the run at all:** no `bus.Run` reader in `cmd/busmon`. A drain reaches
  the person only as the one-time notice `<p>: the run drains for anthropic's quota (88%,
  seven_day, resets 13:59): …`.

### 1.4 `run reset` during a quota drain

- **What it does:** `agentbus run reset` (run.go:24-37, `bus.RunReset`) deletes `{p}:run` and lifts
  a kind-run pause. It prints "the next merge-queue pass starts a new run".
- **What follows:** the next merge-queue pass creates a running run. The next quota pass finds the
  same window still at or above `quota_warn` and drains it again (quota.go:146-150). The new run
  has a new start, so a new episode, and the drain is told again through master's directive and
  the person's notice. Nothing at reset time says this will happen. To the person, the reset
  "does nothing".
- **No way out:** besides turning the whole policy off (`dispatch.quota = off`, restart) or raising
  `quota_warn` (restart), there is no way to run past the drain.

## 2. Design

Every choice below is the person's answer (§8); none is left open.

### 2.1 Three thresholds, one per act (request a)

- **New key `dispatch.quota_drain`:** "start nothing new above", a percent, read by dispatch.
  - Default: the warning's, 85, so a person who sets nothing keeps today's behaviour (Q1).
    *Superseded by Q9's answer (§9.8): the defaults are 80 / 90 / 95, and an unset drain is 90,
    raised to the warning and lowered to the hold in force.*
  - It alone triggers act 2 (the run drains).
- **`dispatch.quota_warn`** keeps act 3, master's one warning per window, and act 1: agents with
  work are told to finish their step at the warning, before the drain (Q2).
- **`dispatch.quota_hold`** is unchanged.
- **Release:** `warnClear` becomes `drainClear`. A drained run returns to running when every usable
  window is under `quota_drain`, not under `quota_warn`.
- **Validation:**
  - In the registry, each key is a percent in (0, 100]. A file value outside that is refused, as
    today.
  - Across keys, `warn ≤ drain ≤ hold` is a rule (Q3). The busmon page checks it before it writes
    (as `settingRefusal` does for `attach.prefix`) and refuses a set that breaks it, naming the two
    keys.
  - The dispatcher checks it at each read (§2.2). A broken order found on disk (a hand edit) uses
    the registry defaults for all three, logged once per episode, never the last good set: the
    file the person sees is what is judged (foureyes on r2).

### 2.2 Per project, and applied without a restart by hand (request a)

**Two facts constrain where a project's value can live.**

- **`up` rewrites the project's env file whole.** It builds the file from its own `AGENT_BUS_*`
  environment (`service.CollectEnv`, `envPrefixes`) and replaces the file with `WriteEnvFile`. It
  carries over only `AGENT_BUS_ESCALATE_TO` and the reload mode, each with its own code
  (`cmd/agentbus/up.go:431-448`). Any other key written there by someone else is gone after the
  next `up`. That is why `auto_clear` set in the env file needs `AGENT_BUS_AUTO_CLEAR=1 agentbus up`.
- **The dispatcher's process environment is a start-time copy.** The unit loads the env file into
  the dispatcher's environment when it starts, and `config.Machine` reads the environment before
  `config.toml`. So a dispatcher that re-reads the files at each pass, but still asks
  `config.Machine(os.Getenv)`, keeps the start-time value: a change would never apply, and a value
  removed from the file would stay.

**Where a project's value lives: a `[project.<p>]` table in `config.toml` (Q4).**

- A new resolver layer for these keys: the project's table, above the machine keys of
  `config.toml`. `up` never rewrites `config.toml`, so nothing is carried over.
- **Precedence (Q4b):** the value set in busmon (the project's table) wins over a shell variable. In
  order: the project's table, then an `AGENT_BUS_QUOTA_*` the project's env file carries (the
  person's shell at `up`), then the machine keys of `config.toml`, then the registry default.
- `projects delete` removes the project's table with the project (a step of its own in §4).

**Applying a change: re-read each minute (Q5).**

- **What the dispatcher reads, for these four keys only** (`dispatch.quota_warn`, `_drain`,
  `_hold`, `_max_age`): `config.toml` (the project's table, its machine keys) and the project's env
  file, read from disk, in the order above.
  - **The process environment is not consulted** for these keys: it is a start-time copy (above),
    so the start-time value would win and a value removed would stay.
  - Every other key keeps today's resolution.
- **When:** the thresholds are re-read **with the readings**, every `q.Every` (60 s, `quotaPass`),
  not at every reconcile tick. A change applies within a minute with no restart.
- **A file that cannot be read** (missing, unparsable): the last thresholds read stay in force and
  the dispatcher logs it once per episode. A dispatcher that has never read one uses the registry's
  defaults. A broken order is §2.1's rule, not this one.

**busmon page.** A "Quota" group on the Settings page, for the **current project only** (Q6): no row
edits a machine-wide default.

- **Rows:** "Warn master at", "Start nothing new above", "Hold agents at", each a percent, written
  to the project's table.
- **Source:** each row shows where its value comes from (`this project`, `env at up`, `machine`,
  `default`). `D` removes the project's own value, and the next source shows.
- **Date format** (§2.3) is a row of the Display group, a machine-wide display preference.

### 2.3 The drain shown (request b)

- **Dates in every quota message.** The reset is written with a date whenever it is not today,
  using one helper (`quota.ResetLabel(t, now)`) for both the dispatcher's messages and busmon's
  cards:
  - today: `today 13:59`;
  - tomorrow: `tomorrow 13:59`;
  - further: `Wed 18 Nov 13:59`.

  It applies to quota.go:157, :455 and :473, and to `resetClock`. That is the default (Q7).
- **The format is adjustable in Settings (Q7).** A new registry key `display.date_format` (Display
  group, a choice with ←→ as `display.theme` is), read by busmon and the dispatcher at each use:
  - `relative` (default): `today 13:59`, `tomorrow 13:59`, `Wed 18 Nov 13:59`;
  - `iso`: `2026-11-18 13:59`;
  - `clock12`: `today 1:59 PM`, `tomorrow 1:59 PM`, `Wed 18 Nov 1:59 PM`.

  English day and month names in every format. The page shows a sample of each choice, built from a
  fixed time, so the person sees what they pick.
- **busmon shows the run:**
  - **Header:** when the run is `draining` or `stopped`, a line under the project header, e.g.
    `Run draining · anthropic seven_day 88% ≥ 85% (start nothing new) · resets tomorrow 13:59 ·
    since 14:02`.
  - **Agents page:** the same line, with what is in flight (the list `runInFlight` builds) when it
    is draining for a limit.
  - **Source:** `{p}:run` plus `{p}:budget`, read on busmon's existing refresh. No new broker key.
- **`agentbus run`** prints the same facts: the provider, the window, the usage, the threshold, and
  the reset with its date.

### 2.4 `run reset` says what will happen, and an override (request c)

**`run reset`.** Before deleting the run, `run reset` reads `{p}:budget` for master's provider. If
a usable window is at or above `quota_drain`, it still resets (it is the person's act), and prints:

```
run reset: a new run starts, but anthropic's seven_day window is at 88% (start nothing new above 85%):
it will drain again at once. To run anyway: agentbus run override --until <time>
```

**The override.** A new person-only command, `agentbus run override --until <time>`, and the
matching busmon action on the run line (`o`, with a time field). An agent environment is refused,
as `run reset` is.

- **Record:** it writes `override_until` (Unix ms) and `override_by` into `{p}:run`, unfenced like
  `run reset`. It is the person's act, not the dispatcher's.
- **Its effect:** while `now < override_until`, the quota pass does not drain the run for a quota
  (act 2), and a run already drained for a quota returns to running.
- **Unchanged:**
  - master's warning (act 3) and the agents' notice (act 1) are still sent;
  - the hold at `quota_hold` still holds: the override passes only the drain (Q8);
  - the run budget's own limits (duration, deliveries) are not overridden.
- **When it ends:** the next pass applies the thresholds again. The person gets one notice when it
  starts and one when it ends (marks `run-override` / `run-override-end`, episode =
  `override_until`).
- **Limits:**
  - `--until` must be in the future, and at most 24 hours ahead or the tightest window's reset,
    whichever comes first (Q9). A later time is refused, naming the bound that applies.
  - `--until` takes `HH:MM` (today, or tomorrow if passed), `tomorrow HH:MM`, or a duration (`2h`).
- **`agentbus run override --clear`** ends it early.

## 3. What does not change

- The hold at `quota_hold`, the project pause for master's provider, the long-hold question, the
  screen hold of run-budget §4, and every fenced write.
- The run budget's duration and delivery limits, and `run.drain_max`.
- `dispatch.quota = off` still turns the whole policy off.

## 4. Steps (one PR each, each gated by foureyes)

1. **Dates:** `quota.ResetLabel`, used in the three dispatcher messages, `resetClock` and
   `agentbus quota`, with `display.date_format` and its Display row (§2.3). This is request (b)'s
   field bug.
2. **`dispatch.quota_drain`:** split from `quota_warn` (§2.1), the order rule, the `[project.<p>]`
   layer, and the dispatcher re-reading the keys from files each minute (§2.2).
   `projects delete` removes the project's table in the same step.
3. **`run reset`:** the warning, then `run override` and its record, the dispatcher honouring it,
   and the notices (§2.4).
4. **busmon:** the run line (§2.3) and the Quota settings group with the override action
   (§2.2, §2.4).

## 5. Tests

- **Dates (step 1):**
  - `ResetLabel` today, tomorrow, in 3 days, across midnight and across a DST change (a fixed
    zone). This is the field case: tomorrow's 13:59 seen at 14:30 reads `tomorrow 13:59`.
  - The dispatcher's three messages carry the date. busmon's card shows it.
  - `display.date_format`: each of `relative`, `iso`, `clock12` on the same times; an invalid value
    is refused by the registry; the Display row shows a sample per choice; a change applies at the
    next message and the next redraw, with no restart.
- **Thresholds (step 2):**
  - **Between warn and drain:** at 86% with warn 80, drain 90, master is warned and agents with
    work are told to finish their step (Q2), but the run is not drained.
  - **At drain:** at 91% it drains.
  - **Release:** the drained run returns to running under 90%, not under 80%.
  - **Default:** with `quota_drain` unset, it behaves as today (one threshold), so the existing
    quota tests pass unchanged.
- **Order:** the page refuses warn 90 / drain 80 and writes nothing. A dispatcher that reads a
  broken order (at start or at a refresh) uses the defaults for all three and logs it once per
  episode, never the last good set.
- **Applied live:**
  - The project's value changed on disk between two refreshes is applied on the second, with no
    restart.
  - The machine value applies when the project sets none.
  - A value removed from the file is gone at the next refresh, even though the dispatcher's
    process environment still holds it from its start (the field case foureyes raised).
  - The process environment's start-time `AGENT_BUS_QUOTA_DRAIN` never wins over a newer file
    value.
  - An unreadable file keeps the last values and logs once.
  - The thresholds are read at the readings' refresh, not at every reconcile tick (a counted
    reader).
- **Survives `up`:** busmon sets drain 90 for the project, `agentbus up <p>` runs, and drain is
  still 90: `up` writes no `config.toml`.
- **Precedence (Q4b):** a shell carrying `AGENT_BUS_QUOTA_DRAIN=70` at `up`, against busmon's 90:
  the dispatcher reads 90. With no project value, it reads 70 (the env file), then the machine
  key, then the default.
- **Project deleted:** `projects delete` removes `[project.<p>]` from `config.toml`, and leaves every
  other line as it was.
- **`run reset` (step 3):** above the drain threshold it prints the warning and the override
  command; under it, today's line. Either way the run is reset.
- **Override:**
  - While active, a pass at 88% does not drain, and a quota-drained run returns to running.
  - At `override_until` the next pass drains again, and the person is told once at each end.
  - `--until` in the past, more than 24 hours ahead, or past the reset is refused, naming the bound
    (Q9). An agent environment is refused.
  - The hold at `quota_hold` still holds while an override is active (Q8).
  - `--clear` ends it.
- **busmon (step 4):**
  - The run line appears for draining and stopped runs and is absent for running ones. Goldens
    cover light and dark.
  - The Quota group writes the current project's table only (no row writes a machine key), shows
    the source of each value, and `D` removes the project's value.
- Every dispatcher write stays fenced: a lost lease writes nothing.

## 6. Interplay

- **Swap:** a swapped master (coordinator on another provider) drains on its new provider's
  threshold. That is `coord` as today.
- **Pause and suspend:** a paused or suspended project is not drained or released by the override.
  The override writes only `{p}:run`.
- **Several projects:** each project's dispatcher reads its own table. A machine key of
  `config.toml` (edited by hand: busmon edits only the current project, Q6) applies to every project
  that sets none, each at its next refresh.

## 7. Not in scope

- **Later (the person's next feature):** quota reliability per provider (Codex and Grok readings, which
  can be hours old, and how a drain meets a running turn), with its own spec. This spec keeps one set
  of thresholds for the project.
- Per-agent or per-provider thresholds. One set per project, applied to every provider; the person
  can ask for per-provider values later.
- Changing how readings are collected (`quota.claude.probe`, readers).

## 8. The person's answers (2026-11-16, through master's ask)

1. **Drain default:** the warning's, 85 (today's behaviour).
2. **"Finish your step" to agents with work:** at the warning threshold.
3. **Order:** `warning ≤ drain ≤ hold` is enforced.
4. **Where a project's values live:** a `[project.<name>]` table in `config.toml`.
   - 4b. busmon's value wins over a shell variable.
5. **Applying a change:** the dispatcher re-reads the thresholds each minute; no restart.
6. **Settings page:** it edits only the current project's values; no machine-wide default.
7. **Date format:** `today 13:59` / `tomorrow 13:59` / `Wed 18 Nov 13:59`, and the format is
   adjustable in Settings (user friendly).
8. **Override:** it passes only the drain; the hold still holds.
9. **Override length:** at most 24 hours or the window's reset, whichever comes first.
10. **Other providers:** a separate, next feature (§7, Later), not this spec.

## 9. r4: the Quotas table (the person, 2026-12-01)

Source: the person's typed directive "Settings: simplify quotas", the last section of
`agent-bus-monitor-doc/directive-archi-plan-lisibilite.md`, relayed by master as task
`quota-table-spec` (cmd 1796131853455-0). It amends §2.2's busmon page and the quota-per-provider
rows (#790, built with no spec of its own). The config keys are unchanged, and nothing is
migrated.

### 9.1 Today (origin/dev `a55bfec1`)

- **The rows.** The quota rows sit in the Services group of Shift+C
  (`cmd/busmon/quotaprovider_settings.go`). There are 18 of them:
  - the three defaults, `dispatch.quota_warn`, `_drain` and `_hold`;
  - three per provider for `config.QuotaProviders` (anthropic, google, moonshot, openai, xai),
    `quota.<p>.warn|drain|hold`;
  - plus three for any other provider that `config.toml` sets.
- **0 means "use the default".** A provider's key defaults to 0 (`newQuotaProviderKey`), so
  every unset row reads 0.
- **No usage reader.** A provider that no usage reader reads (`quotaReaders`: the built-ins found
  on the host and `quota.toml`'s) is labelled "(no usage reader)": its thresholds are stored and
  do nothing.
- **The order is not checked at input.** `warn ≤ drain ≤ hold` is only in the help text. Only the
  dispatcher acts on a broken order, by using the defaults for that provider (`config/keys.go:435`).
- **Per project.** The overrides (`[project.<p>.quota.<provider>]`, `[project.<p>]`'s
  `dispatch.quota_*`) are read by the dispatcher (`config.ProjectValue`), and are not shown.
- **This host** (`~/.config/agentbus/config.toml`, read 2026-12-01): `dispatch.quota_hold = 85`,
  with warn and drain at their default of 85. So all three fire together at 85.

### 9.2 A Quotas group, one table

- A new group, `config.GroupQuotas`, titled "Quotas", after Services, holds:
  - `dispatch.quota_warn`, `dispatch.quota_drain` and `dispatch.quota_hold`;
  - every `quota.<p>.<level>` key.

  `dispatch.quota`, `_max_age`, `_long_hold` and `quota.claude.probe` stay in Services, and stay
  hidden from the page as today.
- **It is drawn as one table**, not as rows of keys:

  ```
   Quotas                      warn    drain   hold
   Default                     85      85      85      ← set here
   anthropic                   ·       ·       ·
   openai                      80      ·       ·       ← overridden
   moonshot                    ·       ·       ·
   2 without usage reader (enter shows them)
   % of the provider's window. warn notifies, drain finishes the current run, hold pauses.
  ```

  - **Rows:** `Default`, then each provider that a usage reader reads, in `QuotaProviders`
    order, then any other provider read. One row per provider.
  - **Columns:** `warn`, `drain` and `hold`, as a percent of the provider's window.
- **A cell's text:**
  - **An inherited value** is a dim `·`, never `0`. It means "the value the dispatcher resolves
    for this provider". That value comes from `dispatch.QuotaThresholds.For` (`dispatch/quota.go:87`),
    the one rule, which busmon already imports `dispatch` for. It is not always the Default row's
    number: an unset drain follows the warn in force, and a set default drain is raised to at
    least the provider's own warn. The detail line (§9.3) gives the resolved number.
  - **The Default row's cells** are always numbers: plain when `config.toml` sets them, dim when
    they are the registry's default. An unset Default drain shows the warn's number, dim,
    because it follows the warning (`DrainSet` false).
  - **A value set in `config.toml`** shows its number, in plain text.
  - **A value set elsewhere** (an `AGENT_BUS_QUOTA_*` env for a Default cell) shows its number,
    muted, and is read-only, as today's `fromElsewhere` rows are. The row ends with today's
    "set elsewhere" marker and the source.
  - **The row's end hint**, dim, is one of:
    - `← set here`, on the Default row when it sets a cell;
    - `← overridden`, on a provider row with at least one number of its own;
    - nothing otherwise.
- **Per project** (the person's point 6). A provider or Default cell whose current project
  (busmon's project) has its own value in `[project.<p>]` or `[project.<p>.quota.<provider>]`
  shows the project's number, muted, with the marker `set elsewhere: [project.<p>…]`. That is
  what the dispatcher applies for this project (`config.ProjectValue`). The cell is read-only on
  this page, as `projectDeliveryRows` draws the delivery keys (`cmd/busmon/delivery.go:221`).
  The machine value is not shown under it. The detail line (§9.3) names it when the cell is
  selected.
- **Providers with no usage reader** are folded behind one selectable line: `N without usage
  reader (enter shows them)`, or `(M set)` when some of them set a value. `enter` unfolds them in
  place, under a dim label "no usage reader: kept, does nothing", and `enter` on that label folds
  them again. The fold is per session.

  This is not `H`, as the directive's text suggested: `H` is busmon's global History
  (`keys.go:306`).

### 9.3 Navigation, editing, validation

- `↑` `↓` move between rows, the fold line included. `←` `→` move between the three columns.
  The selected cell is drawn as busmon draws a selected row (`Theme.Selected`).
- `enter` edits the selected cell, a number typed in place; `enter` again writes it, and `esc`
  cancels.
- **Clearing returns to inherit.** An empty input or `0` written, or `backspace` on a cell not
  being edited, removes the key from `config.toml`:
  - the provider's `quota.<p>.<level>`;
  - or, for a Default cell, `dispatch.quota_<level>`, which returns to the registry default.

  It asks for no `y`: the cell shows what applies next. Today's `d` on a cell does the same.
- **Validation at input** (the person's point 4). Before any write, busmon builds the
  `QuotaThresholds` that the change would give, machine-wide and for busmon's current project with
  its `[project.<p>…]` values. It refuses the write when either of these holds:
  - the defaults are out of order (`defaults()` not ok);
  - any provider shown in the table resolves through `For` with the source `QuotaFromOrder`. That
    is the fallback the dispatcher would silently take.

  The refusal is one line naming the first broken provider, with each level's origin:
  `refused: openai warn 92 (Default) > drain 90 (own)`. Nothing is written. A Default change is
  thereby checked against every provider that inherits from it.
- **A break already on disk** (a hand edit) is shown, not repaired. The row's hint becomes
  `← order broken: the dispatcher uses the defaults` (§2.1's rule, unchanged).
- **The detail line**, under the table for the selected cell, gives:
  - the key's full name and its source (`quota.openai.warn · config.toml`);
  - for an inherited cell, its resolved value (`· = 85, from Default`);
  - for a per-project cell, the machine value under it.
- **The help** is one line, the person's words: "% of the provider's window. warn notifies, drain
  finishes the current run, hold pauses." The per-key help texts (`quotaSettingHelp`, the three
  `settingHelps`) are no longer drawn on this group. Shift+C's `?` keeps the full text.

### 9.4 The suggested thresholds (the person's point 7)

- **Nothing is written.** busmon shows the suggestion and never applies it.
- When the resolved Default row puts two levels at the same percent, a dim line follows the help:

  ```
  suggested: 80 / 90 / 95: today warn and drain fire together at 85
  ```

- The person's `config.toml` is changed only by the person's own edit on this page, which is
  their typed act.
- **Whether the registry's own defaults change** (`dispatch.quota_warn` 85 → 80, `_drain` 85 →
  90, `_hold` 95 unchanged) is Q9: a default change reaches every installation on its next
  update.

### 9.5 Colours

The tab palette of plan-lifecycle r6 §B2.1 (spec `plan-readability-spec`):
- `RoleAccent` only on the selected cell's mark;
- dim for `·`, the hints, the help, the suggestion and the fold line;
- plain text for numbers set here;
- muted for the values set elsewhere;
- the refusal line in bold plain text, not `RoleError`.

### 9.6 Tests

- Goldens of the Quotas group at 80 and 120 columns. The fixture has:
  - a Default row set here, and one at its defaults;
  - a provider with one override and one with none;
  - a per-project value;
  - an env-set Default cell;
  - two providers without a usage reader, one setting a value, folded and then unfolded;
  - the suggestion line.
- A `NO_COLOR` golden of the same fixture. `·`, `← overridden`, `set elsewhere` and the selected
  cell stay distinguishable without colour (the selected cell is reverse video under
  `PaletteNone`, `Theme.Selected`).
- A palette test, §9.5's roles only.
- **Editing:**
  - a number written, then cleared by an empty input, by `0`, by `backspace` and by `d`: each
    clear removes the key and shows `·`;
  - a Default cell cleared returns to the registry default;
  - a per-project or env cell is not editable.
- **Validation:**
  - an edit breaking its own row is refused, with the line;
  - a Default change breaking an inheriting provider is refused, naming that provider;
  - a change breaking only the current project's resolved set is refused;
  - nothing is written on a refusal (the file is unchanged byte for byte);
  - a broken order on disk is shown with its hint.
- **Navigation:** `←` `→` move across columns, `↑` `↓` across rows and the fold line; `enter` on
  the fold line unfolds and folds; `H` on this page still opens History.
- The suggestion line appears when two Default levels are equal, and not otherwise; no write
  happens in any case.
- `config.GroupQuotas` holds exactly the keys of §9.2, and Services no longer lists them.

### 9.7 Build step

One PR, owner coder, which does not depend on plan-lifecycle step 6:
- `GroupQuotas`;
- the table renderer and its input;
- the validation, by calling `dispatch.QuotaThresholds.For` and `defaults()` (exported as
  `Defaults`), so busmon and the dispatcher share one rule and one resolution: no second copy of
  `ordered`;
- one operator-note fragment, `docs/operator-notes.d/quota-table.md`.

### 9.8 Question for the person

- **Answer (the person, typed, 2026-12-03, entry 1796279391081-0): 80 / 90 / 95.** Built by
  `quota-default-thresholds`. An unset drain is the default 90, raised to the warning in force and
  lowered to the hold in force (`dispatch.UnsetDrain`). So a warning set alone at 95 drains at 95,
  in order, never falling back to the defaults; a hold set alone at 85 drains at 85. Only a
  warning above the hold still breaks the order. A provider's own warning or hold moves its own
  unset drain alike. The suggestion line (§9.4) now shows only when two levels meet.
- **Q9. The registry's defaults.** Recommended: change them to 80 / 90 / 95, so that a person who
  sets nothing is warned before the run drains, and the run drains before agents are held. This
  takes effect on every installation at its next update, and the operator note says so. Your own
  `dispatch.quota_hold = 85` stays until you change it on the page. The alternative is to keep
  85 / 85 / 95 and show only the suggestion line (§9.4).
