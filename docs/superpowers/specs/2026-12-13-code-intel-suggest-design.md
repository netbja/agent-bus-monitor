# Suggest code-intel when the numbers show it would help (code-intel-suggest)

Status: spec r6, for review. Base: origin/dev `1aff4c6f`.
r2, the person's answer to Q1 (relayed by master, cmd `1797168977147-0`; text appended to
`directive-code-intel.md`): every reject carries `--finding`, from a fixed list of kinds, several
allowed. A reject without one is refused with the list. It goes in the reviewer instructions for
every model. There is no keyword fallback: old untagged rejects are ignored by the stats. The
findings are meant for retros and review-diversity later too. D3 is rewritten, and §4.1 says how
findings are written.
r3, the person's answer to Q2 (relayed by master, cmd `1797169035650-0`; reply to ask
`1797168693354-0`, appended to the same file): the Enable button, option 1. busmon writes
`code_intel.enabled` for that project only. Only busmon, the person's UI, may write it: never an
agent, and never the CLI on an agent's behalf. The write keeps config.toml's comments and
formatting, backs up the previous file, and logs an Activity entry. The card's Turn off, and the
14-day review, write it back. §4.2 is new; D9, D10, §5 and §7 follow it.
r4, foureyes' reject of r2 (verdict on `dnjnaa6grcwr`) and security's approve with notes (on
`dnjnaa8y1wb1`):
- busmon away from the project's host (foureyes, blocking): new §4.3. There the card has no buttons
  and shows the commands to run on the host, and S1 shows no data.
- An older reviewer binary on the relay path is refused, not written untagged (foureyes 2).
- The test fixtures are named by a search, not a count, and raw `XADD` fixtures stay (foureyes 3).
- `validate` holds the whole rule, tested on a raw outbox entry (security 1).
- The score's inputs are agent-writable, so the score is advice and its text is drawn safely
  (security 2).
- `trial.json` is checked before it is believed (security 3).
- Enable writes only on the install's exit 0, and the card shows its exit status (security 4).
- busmon runs agentbus by the full path it shows (security 5).
r5, the r3 verdicts, which crossed r4: foureyes' reject of r3 (`1797169315338-0`) and security's
approve of r3 (`1797169327698-0`). r4 already answered their r2 points. New in r5:
- busmon's read-only mode (a stopped project) writes nothing, as the delivery base checks first
  (foureyes; §4.3).
- The notify line names the roles of `code_intel.roles` (foureyes nit).
- A dotted `code_intel.enabled` line under `[project.<p>]` is replaced in place, and the
  read-back is a strict whole-file parse (security a).
- Backups are created exclusively, never overwritten, and pruned by exact name (security b).
- Nothing reads a backup back, and a future restore must show the diff first (security c).
r6, reviewer-codex's reject of r5 (verdict on `dnjnaa7rzm5q`): a `trial.json` forged by an agent
(same uid), dated 14-30 days back with invented numbers, passed r5's check. The guarantee r5
claimed is removed. The comparison is advice from a file any agent can edit, a named limit, as
the score is (D10, §5). With it, two non-blocking notes from the r5 approvals:
- the trial's age window counts from the 14-day mark (foureyes);
- `{p}:services` is agent-writable, so "on the host" is routing, not a boundary (security; §4.3).
Author: architect, from the person's typed request relayed by master (cmd `1797168218202-0`; the
text is in the person's `directive-code-intel.md`, second part, points 1-5). Builds on
[code-intel](2026-11-26-code-intel-design.md); "the relay", "backend", "pins" and the
`code_intel.*` keys mean what they mean there.

## 1. Goal

For each project, busmon suggests turning code-intel on when the project's own recent numbers say it
would help. It never turns it on by itself. The person sees why (the numbers), what would be
installed, and the exact command. They answer Enable, Not now or Never. If they enable it, busmon
shows a before/after comparison 14 days later and asks whether to keep it.

## 2. Prerequisite (point 5): met

The backend routing is built. The relay starts gopls over LSP from the pinned directory
(`cmd/agentbus/codeintelcmd.go:362`, `codeintel/tools.go:34`). "no backend yet" in `agentbus help
code-intel` is stale text (`cmd/agentbus/commands.go:1032`), corrected by plan item
`code-intel-help-text`. Before this spec is built, the live check owed by code-intel §11 step 2
(plan item `code-intel-live-check`) must show that it works on this host. A suggestion for something
that has never run here would be a promise nobody has checked.

## 3. The signals: what we already collect, and what we do not

Each signal is counted per project over a rolling 14 days. "Live" is agent-bus-monitor on
2026-12-13, measured from `agentbus verdicts --json` and `git ls-tree` at `1aff4c6f`.

| # | Signal (the person's point 1) | Collected today? | Source, or what is missing | Live |
|---|---|---|---|---|
| S1 | Repo size: files and lines per language | **No**, but cheap | `git ls-tree -r` of `origin/<base>` in the project's checkout, lines counted per extension; languages named by code-intel's server markers (`go.mod`…) | 2 114 Go files, ~416 000 lines; 24 sh, 2 py |
| S2 | Rejects whose findings cite missed callers or references | **Text yes, category no** (r2: the `missed-reference` finding, §4.1) | `{p}:verdicts` keeps each reject's `message`/`full` (`bus/stream.go:180`, `Verdict`), with no category field | 410 rejects in 14 days, on 160 subjects. A keyword match hits 31 subjects, but a sample of 6 hits held 1-2 real missed references. **Keywords are too noisy** (§4) |
| S3 | Rejects for a broken build or type errors | **Text yes, category no** (r2: the `compile/type` finding, §4.1) | The same ledger. The reviewers' `check: <cmd> => exit <n>` line is a convention, not a field | 27 rejects with a failing check line in 53 days, **0** of them `go build`/`go vet` |
| S4 | CI red on compile or type-check after a push | **No** | The CI loop reads each check's name and conclusion live (`mergequeue/ci.go:27`, `ghCheck`), but `{p}:ci` keeps only a digest and a count per PR (`bus/ci.go:170`, `CIEntry`) and forgets it after merge | **No data**: this repository has no `.github/workflows` |
| S5 | Tasks tagged refactor, rename or move | **No tag exists** | `plan.Task` has no tag or kind field (`plan/plan.go:66`); requests neither. Only the title | (title match only) |
| S6 | Grep and read-file calls per task | **No** | The token pass reads every Claude and Codex transcript incrementally (`tokens/claude.go`, `tokens/codex.go`) but counts only tokens, not tool calls | none |
| S7 | Tokens per task | **Per day, agent and provider; not per task** | `{p}:tokens`, field `<day>\|<agent>\|<provider>` (`bus/tokens.go:22`). Per task needs a join with each request's `accepted_at`→`responded_at`, approximate under a WIP limit of 2 | per agent-day only |

What the live numbers say about the person's example thresholds (point 2):

- "≥3 rejects for missed references" fires on this team every two days whatever the cause. 410
  rejects in 14 days makes a count meaningless. The threshold must be a **share of rejected
  subjects**, and it must read a category that a person can trust (§4).
- "≥20 % of PRs red on compile" can never fire here: there is no CI. A signal with no source is
  shown as `no data`, never as 0 %.
- "repo > 50 k lines with refactor tasks planned" fires on S1 alone (416 k lines). It needs S5,
  which today is a title match.

## 4. Decisions

**D1. One module computes the suggestion: `codeintel/suggest`.** Its interface is one pure function:

```go
// Score: the signals of one window, the thresholds, the person's answers → one suggestion.
func Score(sig Signals, rules Rules, now time.Time) Suggestion
type Suggestion struct {
    Suggest bool
    Reasons []Reason // each met rule: the signal, its value, the threshold, the evidence (ids)
    NoData  []string // signals with no source in this project
    Servers []Server // what would be installed: from codeintel.DefaultServers ∩ S1's languages
}
```

The collectors are thin adapters around it: the ledger, the checkout, the plan, `{p}:tokens`. Tests
drive `Score` through a table, and each collector against a fixture. No collector writes anywhere:
the score is computed on read, so there is no new Redis key, no fence and no ACL change.

**D2. Who computes it.** `agentbus code-intel suggest [--json]` prints the suggestion, read-only,
from any shell. busmon calls the same function at most once an hour and keeps the result in memory.
Counting S1 costs about 10 ms for 2 000 files (measured `git ls-tree`). Counting the lines reads each
blob once, at most once an hour.

**D3. S2/S3 come from the reject's findings, and only from them (the person, Q1).** §4.1 says how
they are written. S2 is the share of rejected subjects with a `missed-reference` finding. S3 is
the share with `compile/type`. Both are counted only over rejects that carry findings. A reject
written before the build, or by an older binary, has none and is not counted. Until 14 days of
rejects carry findings, S2 and S3 show `collecting (n days)`. Keywords are not used anywhere: they
were measured above at 1-2 right out of 6.

**D4. S4 records the red checks' names, additively.** The CI loop's hand-off episode adds the
failing checks' names to its `{p}:ci` field (additive JSON). A check counts as compile-red when its
name matches `code_intel.suggest_rules`' `compile` pattern (default `build|compile|vet|typecheck|tsc`).
A project without CI shows `no data`. The rate is red-on-compile episodes ÷ PRs that ran checks
in the window.

**D5. S5 is a title match over the plan's open tasks.** The default is `refactor|rename|move|
extract|split`. The reason line names the matched task ids, so the person sees exactly what
matched. A tag field is not added (one task's title is enough evidence for a suggestion that a
person reviews).

**D6. S6 counts tool calls in the existing token pass.** The pass adds `grep`, `read` and `calls`
counts to `TokenRow` (additive). `grep` is a Claude `Grep` call or a shell call whose command starts
with `grep`/`rg`; `read` is a `Read` call or `cat`/`sed -n`/`head`. The Codex function-call names are
checked in its rollout format at build time. Per task (S7) is the approximate join, labelled `≈`.
Neither S6 nor S7 is a rule in the first build. They are shown on the card and in §5's comparison.

**D7. The rules, in config (point 2).** One project key, `code_intel.suggest_rules` (List, the
person's), default:

```
window=14d, missed_reference=15%, compile_type=5%, compile_red=20%, loc=50000+refactor
```

Each rule is met or not met. The suggestion is shown when any rule is met, and each met rule is one
reason line with its numbers and its evidence ids. A share is computed over rejected subjects, not
verdicts. `loc=50000+refactor` means more than 50 000 lines **and** at least one open task matching
D5.

**D8. The card (point 3): one For you item.** It comes from `attention` like every For you item
(`cmd/busmon/tea_foryou.go:38`, `forYou`). Its content:

- **Why:** the met rules, each with its value, its threshold and its evidence (subjects or task ids).
- **What:** the languages found (S1) and the servers that would be installed, with the pinned
  version and the disk size from `codeintel/pins.toml`. A language with no pinned server is named
  as not covered.
- **How:** the exact commands, the same as `agentbus code-intel suggest` prints.
- **Buttons:** Enable, Not now (30 days), Never for this project.

**D9. The answers, all in the person's config.toml, written by busmon alone.** No broker key is
involved:

| Button | Writes | Effect |
|---|---|---|
| Enable | runs `<agentbus> code-intel install` in busmon's terminal (`tea.ExecProcess`, as `cmd/busmon/memory_actions.go:283` does). `<agentbus>` is the full path the card's How line shows, never a `PATH` lookup. Only when that process exits 0: `code_intel.enabled = true` for the project (§4.2) | The install asks for its own typed `yes`. busmon then lists the `agentbus reload <role> --as <person>` commands for the roles in `code_intel.roles` |
| Not now | `code_intel.suggest_after = <today + 30 days>` for the project | No card before that date |
| Never | `code_intel.suggest = never` for the project | No card again. The person removes the line to undo it |

Any other end writes nothing: the install refuses (an agent ancestor, an unpinned platform, a
checksum mismatch), the person types anything but `yes`, or interrupts it. The install's output
goes to the terminal busmon hands over, not to busmon, so on return the card shows `install exited
<n>: see the output above` and the command, to run again. Enable is offered only on the host (§4.3).

`code_intel.suggest` and `code_intel.suggest_after` are new `PersonEdit` keys (busmon writes
them, `agentbus config set` refuses them, `config/keys.go:87`). `code_intel.enabled` becomes
PersonEdit too (the person, Q2). All three are written per project, through §4.2's writer.

**D10. The trial (point 4).** On Enable, busmon writes the baseline:
`<state home>/agentbus/code-intel/<project>/trial.json`, `{enabled_at, before: {window, reject
share by finding, compile_red, tokens≈ per task, grep and read per task}}`. It is computed at the
press, so the comparison does not depend on how long `{p}:tokens` or `{p}:ci` keep their history.
The project is checked with `ValidName` before the path is built, and the file is written 0600 with
`files.WriteAtomic` (`internal/files/atomic.go:36`). busmon reads it only if it parses whole and
its `enabled_at` is neither in the future nor more than 44 days old (the 14 days of the trial, then
30 for the person to look). Otherwise the card says `trial record unreadable` and shows no
comparison.

**A named limit (reviewer-codex on r5): the record is not proof.** Every agent runs as the person's
uid and can write `trial.json`. A forged record that parses, dated 14 to 44 days back, with invented
`before` numbers, passes that check and shows a false comparison. The check only catches a broken or
implausible file. So the comparison is advice, like the score (§5):
- the card labels the before column `recorded by busmon at Enable (<date>): a file on this
  machine, not a proof`;
- the `after` column is always computed live, from the same sources as the score;
- neither button acts on the numbers. Keep and Turn off are the person's choice, and Turn off
  goes through §4.2's writer and its refusals.

A forged record can mislead the person's choice. It cannot enable or disable anything.
After 14 days the card comes back as **code-intel: 14 days on**, with before and after side by side,
and two buttons: Keep (deletes `trial.json`) and Turn off (`enabled = false` through §4.2, then the
reload commands). A number with no data on either side shows `no data`, never a delta.

**Turn off at any time (the person, Q2).** While `code_intel.enabled` is true for busmon's project,
its row on busmon's settings page (Shift+C, the Code intelligence group) offers Turn off, through
the same writer. Nothing else in busmon writes the key.

### 4.2 busmon's write of `code_intel.enabled` (the person, Q2)

**What exists.** `config.SetAsPerson` (`config/write.go:61`) writes a PersonEdit key. It replaces
the key's own line or adds it under its table, keeps every other byte, comments included
(`config/write.go:50-55`; `TestSetKeepsTheTrailingComment`), checks that the edited text reads back
with that one change, and renames a temporary file over the old one, 0600, under the file's lock
(`lockFile`, `config/write.go:85`). `TestOnlyBusmonWritesAsThePerson`
(`config/wiplimit_test.go:79`) fails the suite if any package outside `cmd/busmon/` calls
`SetAsPerson` or `UnsetAsPerson`. What it lacks:
- **A project table.** `Lookup` (`config/keys.go:1021`) knows only machine names (and
  `quota.<provider>.<level>`), so no writer can reach `[project.<p>.code_intel]`. Searched:
  `grep -n -i project config/write.go` at `603fb3d1` finds only `RemoveProject`.
- **A backup.** The temporary file replaces the old one, and nothing keeps it.

**The writer, in `config`:** `SetProjectAsPerson(path, project, name string, v any) (backup string,
err error)`, and `UnsetProjectAsPerson`, its counterpart.
- It refuses a key that is not `Project` and `PersonEdit`, and a project that is not
  `validName`.
- It writes `name`'s leaf under `[project.<project>.<group>]`, the table appended when missing,
  with `set`'s own line edit, read-back check, temporary file and lock.
- **The key is written where it already is (security a).** The project loader flattens
  `[project.<p>] code_intel.enabled` and `[project.<p>.code_intel] enabled` into one leaf, and
  TOML refuses a key set twice: a second copy would make the whole file unparsable, and every
  setting would fall back to its default. So an existing line in either form is replaced in place,
  and only when neither exists is the table appended. The read-back is a strict parse of the whole
  file, which refuses a duplicate key, so a write that would make one is refused.
- **The backup (security b, c).** Under the lock, before the rename, it copies the file as read there
  to `config.toml.bak-<UTC yyyymmddThhmmssZ>`, 0600, in the same directory.
  - The backup is created with `O_CREATE|O_EXCL`, and `-1`, `-2`… are added on `EEXIST`, so two
    writes in one second keep both earlier states, and a planted symlink is never followed.
  - It then removes all but the 10 newest backups. Only regular files whose name matches the exact
    pattern count, and only those are removed.
  - A failed copy refuses the write. A missing config.toml has no backup, and the answer says so.
  - Nothing reads a backup back. They are as writable by an agent as config.toml itself, so a
    restore, if one is ever built, must show the diff before copying it back.
- `TestOnlyBusmonWritesAsThePerson` gains both names.

**The callers, in busmon only:** Enable (D9), Turn off (D10, the trial card and the settings row).
Each:
1. Refuses under an agent first, with `agentcaller.Refuse(ctx, getenv, ancestor, "turning
   code-intel on or off", "busmon")`, as the delivery base does (`cmd/busmon/deliverybase.go:180`).
   A busmon run from an agent's terminal never writes, and shows the config.toml lines instead.
2. Writes through `SetProjectAsPerson` for busmon's own project only, and only on the project's
   host (§4.3). No other project is offered.
3. Logs the Activity entry, after a write that succeeded:
   - an audit line, new action `code-intel` in `bus.AuditActions` (`bus/audit.go:38`), with
     actor the person, target the project, and detail `enabled false → true, backup <file>`;
   - a `Notify` from the person in the activity feed: `code-intel on for <p> (config.toml backed
     up to <file>): reload <roles> to apply`, where `<roles>` is `code_intel.roles` for the project,
     as D9 lists them.

   A failed log does not undo the write; busmon says the log failed.

**Who else can write it.** The CLI cannot: `agentbus config set` and `unset` refuse a PersonEdit
key (`config/write.go:121`, `personEditRefusal`). An agent that edits config.toml with its own
shell is not stopped (§5).

### 4.3 busmon away from the project's host (foureyes, blocking on r2)

The person also runs busmon on a laptop, through a tunnel (`README.md:296`). There, every act
here would land on the wrong machine:
- `code_intel.enabled` is read by the host's launcher (`config/keys.go:957`, MachineOnly and
  Project), so a write to the laptop's config.toml changes nothing that runs.
- The install would put gopls on the laptop.
- `trial.json` would land in the laptop's state home.
- S1 has no checkout to count. `projectCheckout` returns "" there (`cmd/busmon/compose_at_popup.go:56`).

**Read-only first.** A busmon in read-only mode (a stopped project, `m.readOnly()`,
`cmd/busmon/readonly.go:38`) writes nothing here and shows `readOnlyLine`. The delivery base checks
it the same way, before the agent refusal (`cmd/busmon/deliverybase.go:177`).

**On the host** means both of these:
1. The project's checkout exists here: `projectCheckout` is not "".
2. This machine's hostname (`hostname`, `cmd/busmon/agentusage.go:66`) is the host recorded by
   the project's dispatch service record (`bus/services.go:40`, `Host`). busmon already compares
   them for each service (`cmd/busmon/services_cards.go:109`).

No record, or a record that cannot be read, is **away**: busmon fails closed.

**This is routing, not a boundary (security, r5 note).** Agent users can write `{p}:services`. A
forged `Host` can do one of two things, and neither enables anything a launcher reads:
- it can make a busmon on a laptop write that laptop's config.toml, which no launcher reads;
- it can hide the buttons on the host, which fails closed.

The install keeps its own agent refusal and typed `yes` either way.

**Away from the host**, busmon:
- shows the card's reasons, with S1 as `no data` and the score computed without it;
- shows the commands to run in a shell on the host: `agentbus code-intel install`, the config.toml
  lines, and the reloads;
- offers no buttons, and the Turn off row is read-only with the same lines;
- writes no `trial.json`, so no comparison is shown there.

`agentbus code-intel suggest`, run on the host, prints the full suggestion.

### 4.1 A reject's findings (the person, Q1)

**The kinds**, a fixed list in `bus/`, in this order: `missed-reference`, `compile/type`,
`test-failure`, `logic`, `design`, `style`, `other`. There is no setting for them: a kind added or
renamed is a reviewed change to `bus/` and to the instructions.

**The CLI.** `agentbus verdict … <author> reject --finding <kind>[,<kind>…] [message]`.
- Several kinds are given comma-separated in one flag. A kind given twice counts once.
- Without `--finding`, or with an unknown or empty kind, the reject is refused, and nothing is
  written: `verdict reject needs --finding <kind>[,<kind>...]: missed-reference, compile/type,
  test-failure, logic, design, style, other`.
- `--finding` on `approve` or `inconclusive` is refused: `--finding is for a reject only`.
- The flag is parsed in both CLI paths: the direct one (`cmd/agentbus/main.go:573`) and the one a
  reviewer's ACL user sends through the outbox (`cmd/agentbus/relayed.go:105`). The outbox entry
  carries it as the argument `findings`.

**The rule is in `bus/`, so every writer is held to it.** `Verdict.validate` (`bus/stream.go`,
"AppendVerdict's checks, the relay's too") refuses a reject with no valid finding. It is called by
`AppendVerdict` and by the relay's `planVerdict` (`bus/relay.go:253`, `v.validate()`).

The ledger's writers, from `git grep -n 'AppendVerdict(\|VerdictsKey(' -- '*.go'` at `ff7b29ca`,
excluding tests:

| Writer | Writes a reject? | Effect |
|---|---|---|
| `cmd/agentbus/main.go:610`, the `verdict` command | yes | needs `--finding` |
| `bus/relay.go:307`, the relay's verdict (a reviewer's ACL user) | yes | the outbox's `findings` argument, checked by `validate` |
| `cmd/agentbus/verdictinconclusive.go:31` | no, inconclusive only | unchanged |
| `bus/relay.go:347`, the relay's inconclusive | no | unchanged |
| `mission/conductor.go:359`, a skipped review | no, approve only | unchanged |

The other hits only read the ledger (`bus/friction.go:84`, `:301`, `bus/retros.go:1038`,
`bus/stream.go:704`, `:733`, `plan/draftdiff.go:121`).

**Stored as JSON.** Field `findings`, a JSON array of kinds in the list's order, for example
`["missed-reference","logic"]`. It is not a comma-joined string: a set of names is encoded as JSON
(lesson from the delivery-base lock). `verdictValues` writes it; the reader parses it into
`Verdict.Findings []string`, and a field that does not parse reads as no findings. The field is
additive: older readers ignore it.

**Where reviewers read it (every model).** The generated lines and the instructions that show a
verdict command, from `git grep -l 'agentbus verdict' -- roles/ skills/ docs/AGENT-BUS-GUIDE.md`
and `git grep -n 'approve|reject' -- '*.go'` at `ff7b29ca`:
- `roles/foureyes.md`, `roles/reviewer-codex.md`: the reject line shows `--finding` and the list.
- `skills/agent-bus/references/gating.md` and the verdict sentence of `skills/agent-bus/SKILL.md`:
  the rule, once. Every reviewer loads this skill, whatever its model, the security role included.
- `skills/agent-bus/references/missions.md` and the conductor's challenge text
  (`mission/conductor.go:596`, `Answer: agentbus verdict …`): the reject form with `--finding`.
- `skills/agent-bus-master/SKILL.md`, `docs/AGENT-BUS-GUIDE.md`: the syntax.
- The usage and help: `cmd/agentbus/commands.go:242`, `main.go:583`, `relayed.go:115`.

**`validate` holds the whole rule (security 1).** A reviewer's ACL user can write an outbox entry
by hand, not only through `relayedEntry`, so `planVerdict` trusts nothing the CLI checked.
`Verdict.validate` refuses a reject with no finding, an empty or unknown kind, and any finding on
`approve` or `inconclusive`. The CLI's checks only give the message earlier.

**What it does not cover.**
- **The direct path, with an older binary.** An agent running an older installed agentbus writes a
  reject with no findings until it is updated, since the check lives in the binary. The stats
  ignore such a reject, as the person asked.
- **The relay path, with an older binary** (foureyes 2). The relay runs the new `validate`, so a
  reviewer whose `relayedEntry` is older cannot reject at all. Its entry is refused with the list,
  never written untagged. The reviewer must update its agentbus before its next reject.
- **A raw `XADD` to `{p}:verdicts`.** Any agent user can append to the ledger directly, bypassing
  `validate` (§5). Such an entry is untrusted, as every ledger entry already is.

**The tests that write a reject must give a finding.** They are not a count. Find them with
`git grep -n -E 'Decision: *"reject"|"reject"' -- '*_test.go'` at the build's base. That search
covers the `Verdict` literals and the CLI argv and outbox args (at `603fb3d1`: `bus/outboxsend_test.go`,
`bus/relay_test.go`, `cmd/agentbus/{deliversingle,initcmd,initstart,relayed,relayedacl,verdicthead,
verdictlines}_test.go`, `cmd/busmon/verdictinconclusive_test.go`, and the literal fixtures).
Fixtures that write the ledger with a raw `XADD` stand for old entries: keep them untagged.

**Later readers** (out of scope here): retro evidence and review-diversity read `findings` too.

## 5. Who may do what

| Act | Who matches | What proves the caller | Who can write that input | Holds under the ACL? |
|---|---|---|---|---|
| Compute and show the suggestion | anyone (read-only) | nothing needed | **every agent user**: `{p}:verdicts` takes a raw `XADD` past `validate`, and the plan, `{p}:tokens` and `{p}:ci` are agent-written too | yes: every agent user may read them today |
| Write `suggest`, `suggest_after`, `enabled` (§4.2) | busmon's press, for busmon's own project | busmon refuses when an agent is among its ancestors (`agentcaller.Refuse`, as `deliverybase.go:180`). `config set` refuses a PersonEdit key. Only `cmd/busmon` may call the person's writers (`TestOnlyBusmonWritesAsThePerson`) | **every agent runs as the same uid and can write config.toml with its own shell** | not concerned (a file, not a key) |
| The Activity entry | busmon, after its write | busmon's broker user (`ACLEntryBusmon`, `cmd/busmon/main.go:735`) | agent users can also append to `{p}:audit` and notify | yes, as the delivery base's audit line today |
| Install the binaries | the person's terminal | the install's own ancestry check, which refuses an agent or a process under one (code-intel §10, step 3) | - | not concerned: the terminal path needs no ACL |

**The score is advice, not proof (security 2).** An agent can inflate or hide any signal. That
can make a card appear or disappear, but it cannot enable anything: only the person's press does. The same holds for `trial.json`'s `before` numbers (D10): an agent can forge them, and the card
says they are not a proof.
Every text on the card that came from those inputs is drawn through `Preview` or `DetailText`
(`cmd/busmon/cells.go:40`, `:54`): the subjects (free text), the task titles and ids, and the
install's exit line.

What this is not: a boundary against an agent that edits config.toml, the same as every PersonOnly
and PersonEdit key today (`config/keys.go:87-92`: "A discipline, not a boundary"). Such an edit
leaves no backup and no Activity entry: the audit line and the backups say what busmon wrote, not
everything that changed the file. An agent that enables code-intel by hand still cannot install the
binaries, and the relay starts no backend without them.

## 6. Questions for the person

**Q1. Answered (r2):** `--finding` on every reject, required, from a fixed list of kinds, several
allowed, with no keyword fallback (§4.1).

**Q2. Answered (r3):** busmon writes `code_intel.enabled` for its project only, never an agent or
the CLI; comments and formatting kept, the previous file backed up, an Activity entry logged; Turn
off and the 14-day review write it back (§4.2).

## 7. Build: plan items, in order

No priorities set; the person sets them.

0. Prerequisites, from the code-intel report: `code-intel-help-text`, `code-intel-on` (the person),
   `code-intel-live-check`.
1. **`suggest-settings`**, alone (it edits the hot settings registry): `code_intel.suggest`,
   `suggest_after`, `suggest_rules`, `enabled` made PersonEdit, and §4.2's `SetProjectAsPerson` /
   `UnsetProjectAsPerson` with the backup.
1b. **`reject-finding`**, independent of everything else here, so it can start now and collect
   its 14 days early: §4.1 in full (`bus/` kinds and `validate`, both CLI paths, `findings` stored
   as JSON, the instructions and the conductor's line, the 23 test fixtures). It is useful on its
   own (retros, review-diversity). It edits `bus/stream.go`, `bus/relay.go`, `cmd/agentbus` and
   the skills, so it runs alone against other PRs touching the verdict command.
2. **`suggest-score`**: `codeintel/suggest` (D1, D5, D7), the S1 collector, the S2/S3 collectors
   over `findings` (D3), and `agentbus code-intel suggest [--json]`. After 1 and 1b.
3. **`suggest-signals`**, in parallel with 2 on disjoint files: the red checks' names in `{p}:ci`
   (D4) and the tool-call counts in `TokenRow` (D6). Each additive, each with a reader test that an
   old record still parses.
4. **`suggest-card`**: the For you item, the three buttons, the install through `ExecProcess`, the
   settings row's Turn off, the agent refusal and the Activity entry (D8, D9, §4.2). After 2.
5. **`suggest-trial`**: `trial.json` and the 14-day comparison card (D10). After 4.

Tests:
- `validate` on a raw outbox entry (one `relayedEntry` did not build): a reject with no
  `findings`, an unknown kind, an empty kind, and `findings` on an approve and on an inconclusive
  are each refused by `planVerdict`, and nothing reaches the ledger.
- §4.3: with busmon away from the host (another hostname in the dispatch record, or no checkout),
  the card has no buttons, shows the host commands, and S1 reads `no data`. A press of the Enable,
  Turn off, Not now or Never key does nothing.
- The install: exit 0 writes `enabled`. A typed `no`, an interrupt and a refusal each write
  nothing and show the exit status.
- `trial.json`: unparsable, an `enabled_at` in the future, or more than 44 days old gives no
  comparison card. A valid-looking record backdated 20 days, with invented `before` numbers, shows
  the comparison with the `not a proof` label and the live `after` column. Its numbers change no
  button's effect.
- §4.2's writer, the duplicate key: an existing `code_intel.enabled = false` line under
  `[project.<p>]` is replaced in place, with no `[project.<p>.code_intel]` table appended; a file
  that would end with the key twice is refused, unchanged.
- The backup: two writes in one second leave two backups, the first not overwritten; a symlink
  at the backup's name is not followed and the write takes the next name; a file that does not
  match the exact pattern is never pruned.
- busmon read-only (a stopped project): Enable, Turn off, Not now and Never write nothing and show
  `readOnlyLine`.
- §4.2's writer: a comment and the order kept byte for byte in a `[project.<p>.code_intel]`
  table, added and changed; another project's table untouched; the backup equals the file before
  the write and is 0600; the eleventh backup removes the oldest; a backup that cannot be written
  refuses the write; a key that is not Project and PersonEdit is refused; `agentbus config set
  code_intel.enabled` is refused.
- busmon: with an agent ancestor stubbed (`stubAgentCaller`), Enable and Turn off write nothing and
  log nothing; after a write, one audit line `code-intel` and one notify line.
- `reject-finding`: a reject without `--finding`, with an unknown kind, or with an empty one is
  refused on both paths (direct, and an outbox entry through `planVerdict`), with nothing written
  to the ledger, no cmd and no gate closed. Several kinds are stored as a JSON array in list order,
  a duplicate once. `--finding` on approve or inconclusive is refused. An old entry with no
  `findings` field, or one that does not parse, reads as none. The conductor's challenge text shows
  `--finding`.
- `Score` gets a table test: each rule met and not met, a no-data signal, Never, a Not now date
  not yet reached.
- Each collector is tested on a fixture: a disposable broker for the ledger and `{p}:ci`, a scratch
  repository for S1.
- busmon: a golden for the card and the comparison. One test checks that a refused install writes
  nothing.

## 8. Out of scope

- Turning code-intel on without the person's press. Never: the person, "never auto-enabled".
- Suggesting a server that is not pinned (Python, TypeScript and Rust wait for code-intel step 5).
  The card names such a language as not covered.
- A host-wide suggestion. It is always per project.
