# Suggest code-intel when the numbers show it would help (code-intel-suggest)

Status: spec r2, for review. Base: origin/dev `1aff4c6f`.
r2, the person's answer to Q1 (relayed by master, cmd `1797168977147-0`; text appended to
`directive-code-intel.md`): every reject carries `--finding`, from a fixed list of kinds, several
allowed. A reject without one is refused with the list. It goes in the reviewer instructions for
every model. There is no keyword fallback: old untagged rejects are ignored by the stats. The
findings are meant for retros and review-diversity later too. D3 is rewritten, and §4.1 says how findings are written. Q2 is still
open.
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
| Enable | runs `agentbus code-intel install` in busmon's terminal (`tea.ExecProcess`, as `cmd/busmon/memory_actions.go:283` does); on its success, `code_intel.enabled = true` for the project | The install asks for its own typed `yes`. busmon then lists the `agentbus reload <role> --as <person>` commands for the roles in `code_intel.roles` |
| Not now | `code_intel.suggest_after = <today + 30 days>` for the project | No card before that date |
| Never | `code_intel.suggest = never` for the project | No card again. The person removes the line to undo it |

If the install refuses (busmon runs under an agent's terminal, an unpinned platform, a checksum
mismatch), nothing is written and the card shows the install's own message and the command.

`code_intel.suggest` and `code_intel.suggest_after` are new `PersonEdit` keys (busmon writes
them, `agentbus config set` refuses them, `config/keys.go:87`). `code_intel.enabled` is PersonOnly
today, which busmon cannot write (Q2).

**D10. The trial (point 4).** On Enable, busmon writes the baseline:
`<state home>/agentbus/code-intel/<project>/trial.json`, `{enabled_at, before: {window, reject
share by finding, compile_red, tokens≈ per task, grep and read per task}}`. It is computed at the
press, so the comparison does not depend on how long `{p}:tokens` or `{p}:ci` keep their history.
After 14 days the card comes back as **code-intel: 14 days on**, with before and after side by side,
and two buttons: Keep (deletes `trial.json`) and Turn off (`enabled = false`, then the reload
commands). A number with no data on either side shows `no data`, never a delta.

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

**What it does not cover.** An agent running an older installed agentbus writes a reject with no
findings until it is updated: the check lives in the binary. The stats ignore such a reject, as the
person asked. Test fixtures that write a reject must give a finding: 23 test files construct one
(`git grep -l 'Decision: *"reject"' -- '*_test.go'`).

**Later readers** (out of scope here): retro evidence and review-diversity read `findings` too.

## 5. Who may do what

| Act | Who matches | What proves the caller | Who can write that input | Holds under the ACL? |
|---|---|---|---|---|
| Compute and show the suggestion | anyone (read-only) | nothing needed | - | yes: reads `{p}:verdicts`, `{p}:ci`, `{p}:tokens` and the plan, which every agent user may read today |
| Write `suggest`, `suggest_after`, `enabled` | busmon's press | busmon is the person's process. config.toml is a file of the person's uid | **every agent runs as the same uid and can write config.toml too** | not concerned (a file, not a key) |
| Install the binaries | the person's terminal | the install's own ancestry check, which refuses an agent or a process under one (code-intel §10, step 3) | - | not concerned: the terminal path needs no ACL |

What this is not: a boundary against an agent that edits config.toml, the same as every PersonOnly
and PersonEdit key today (`config/keys.go:87-92`: "A discipline, not a boundary"). An agent that
enables code-intel by hand still cannot install the binaries, and the relay starts no backend
without them.

## 6. Questions for the person

**Q1. Answered (r2):** `--finding` on every reject, required, from a fixed list of kinds, several
allowed, with no keyword fallback (§4.1).

**Q2 (open). May busmon write `code_intel.enabled` on your Enable press?**
- **A (recommended):** yes. The key becomes PersonEdit (busmon writes it, `config set` still
  refuses). It protects as much as PersonOnly does today: both are lines in your file.
- B: no. Enable runs the install, then shows the config.toml lines for you to add yourself.

## 7. Build: plan items, in order

No priorities set; the person sets them.

0. Prerequisites, from the code-intel report: `code-intel-help-text`, `code-intel-on` (the person),
   `code-intel-live-check`.
1. **`suggest-settings`**, alone (it edits the hot settings registry): `code_intel.suggest`,
   `suggest_after`, `suggest_rules`, and `enabled` as PersonEdit if Q2 is A.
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
4. **`suggest-card`**: the For you item, the three buttons and the install through `ExecProcess`
   (D8, D9). After 2.
5. **`suggest-trial`**: `trial.json` and the 14-day comparison card (D10). After 4.

Tests:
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
