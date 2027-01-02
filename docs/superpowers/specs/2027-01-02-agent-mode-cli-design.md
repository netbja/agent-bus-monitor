# Agent mode for the CLI, and a guide that matches the binary (agent-mode)

Status: draft for review. Directive `1798907450080-0`, task `agent-mode-cli-spec`; the person's six answers are in §9. Every
file:line was read at origin/dev `a1ace34c7`.

**Goal:** an agent reads what agentbus prints without `grep`, `sed`, `jq` or Python, and never follows instructions written for
another build. No new dependency; no change to the broker, the wire format, stored messages or busmon's screens.

[bus-ease](2026-12-28-bus-ease-design.md) stays as it is. What it defines (clips, guiding errors, the empty drain, `agentbus task`,
typed challenges, the `next:` line) is not defined again here: agent mode prints those forms unchanged.

## 1. What was measured

**Variables.** Each client was run once with a clean environment, and only names were printed.

| Client | Its shell has | Sub-agents and hooks |
|---|---|---|
| Claude Code 2.1.358 | `CLAUDECODE` | both have it (run) |
| Codex 0.180.0 | `CODEX_THREAD_ID` | not checked |
| Grok 1.0.116 | `GROK_AGENT` | not checked |
| Kimi 2.11.0 | `KIMI_CODE_SESSION_ID` | read in its code, not run: no access on this account |
| agy | not known | its installed file is cut short and does not start |

`AGENT_BUS_AGENT` and `AGENTBUS_TERM_ID` are ordinary variables of the agent's process, so its children inherit them unless the client filters its
environment. A Claude hook started with `AGENT_BUS_AGENT` had it.

**Commands whose output is piped**, seven days to 2027-01-02, Claude Code logs, each command counted once:

| Command | Runs | Piped | Most used after the pipe |
|---|---|---|---|
| `verdicts` | 1494 | 1322 | cut 829, head 620, tail 338, grep 231 |
| `request` | 1223 | 490 | grep 295, head 152 |
| `show` | 646 | 444 | tail 266, sed 96, head 88 |
| `screen` | 439 | 439 | tail 434, grep 190, cut 139 |
| `reports` | 654 | 278 | head 198 |
| `gate` | 591 | 233 | cut 123, head 83 |
| `board` | 248 | 186 | grep 118, head 98 |
| `deliver` | 235 | 171 | tail 144 |
| `review` | 245 | 148 | head 100 |
| `agents` | 499 | 131 | cut 85, grep 74 |

`agentbus economy` counts a shell call once, whatever it holds, so its totals are lower. These figures rank; they are not a baseline.
They tell which filter was used, not what it looked for.

## 2. Order

| PR | Content | Waits for |
|---|---|---|
| `am0` | each internal reader asks for its format (§5) | nothing: no output changes |
| `am1` | the mode, `--output`, the drain, then `verdicts`, `request`, `show`, `screen` | `be8` and its "after" run |
| `am2` | `reports`, `gate`, `board`, `deliver`, `review`, `agents` | `am1` |
| `am3` | the other commands that print lists or records | `am2` |
| `am4` | `agentbus guide`, the embedded text, its tests, the health check (§6) | `be8` and its "after" run |
| `am5` | `agent-bus/SKILL.md` shortened | `am4` |
| `am6` | `agent-bus-master/SKILL.md` shortened | `am5` |
| `am7` | a running agent is told that its skill changed (§7) | `am4` |

Why after `be8`, and not among `be3` to `be8`: bus-ease compares a "before" run with an "after" run. Agent mode or a shorter skill
merged between them would be counted as bus-ease's effect. bus-ease's "after" run is then agent mode's "before".

A command changes only in the PR that converts it. Until then it prints, in every mode, what it prints today.

## 3. The mode

One function decides, in a package of its own; every command asks it, and none reads a marker itself. The first rule that holds:

1. `--output agent` or `--output person`;
2. `AGENTBUS_OUTPUT`, with the same two values;
3. a marker that is set and not empty: `AGENT_BUS_AGENT`, `AGENTBUS_TERM_ID`, then `CLAUDECODE`, `CODEX_THREAD_ID`, `GROK_AGENT`, `KIMI_CODE_SESSION_ID`;
4. person: today's output.

- `--json` wins over all of them, and prints the same bytes in every mode.
- "stdout is not a terminal" is not a rule: it may be a script.
- **A wrong value** of `--output` is refused, exit 2, before the command runs. A wrong `AGENTBUS_OUTPUT` counts as unset: refusing it
  would break each command that inherits it, a client's hooks among them.
- **The flag is read only after the verb.** It is never a global flag: the shipped rules match a command from its start
  (`Bash(agentbus deliver *)`, `roles.toml`; `DeliverProjectDenies`, `rolecfg/toolrules.go`), so `agentbus --output agent deliver x`
  would pass beside them. There it is refused, exit 2.
- **The new flags that take a value, `--output` and `--limit`, are taken off once, in `main`, before any guard reads the command.** Several guards
  read the first word that is not a flag as the sub-command: with `agents --output agent forget x` they would read `agent`, and let a write
  pass as a read. Taken off first, each guard reads the words it reads today:

  | Guard | What it reads |
  |---|---|
  | `observerRead` (`observerguard.go`) | the words that do not start with `-`: the first, or whether there is any |
  | `readOnlyCommand` (`identityguard.go`) | the first of those words |
  | `relayedCommand` (`relayed.go`) | `gate`'s first word, `close` |
  | `forceAct` (`auditcli.go`) | the first word, then the target after it |
  | `auditRulesCall`, `rulesWriter` (`rulesaudit.go`, `rulesbind.go`) | the words after `gate <agent>` and `subscribe --drain <agent>`; the agent a drain reads for |

  Only a command that declares the flag has it taken off, and never from a message: in `request done <task> <reply…>`, the reply's words stay. The search
  stops where a message starts, as bus-ease's `be4` stops its check of unknown flags: one function for both. A flag given twice, without a value, with a wrong one, or as `--output=agent` is refused, exit 2:
  `extractFlag` takes the first one only and leaves the rest in the words. The broker flags are still looked for in the
  whole line (`auditRulesCall`'s `raw`), so `--host`, `--url` or another `--project` is refused wherever it stands.
- **A command that ends with a message** and prints only an id (`report`, `cmd`, `notify`, `reply`…) does not have the flag: an
  `--output` in a message stays text.
- `AGENTBUS_OUTPUT` is no setting: it has no key in `config/keys.go`, since a value in `config.toml` would change what a person sees everywhere.
- agy gets its marker in a later PR, once it has been run.
- **Known limit:** a person who types in an agent's terminal, or runs a command through the client, gets agent mode.
  `--output person` gives them their own.

**It is presentation only.** No check of who the caller is reads the mode or `AGENTBUS_OUTPUT`. Anyone can set or remove these variables, so the worst a false one does is to show the
other form. Exit codes and writes are the same in every mode.

## 4. The output

```
subject=parser state=approved verdicts=3 shown=1
id=1798899155645-0 reviewer=foureyes decision=approve head=22ba2a5d4b6a…(40) ref=do0p2hzxh8ki current=yes text="Both points… (+812 bytes: agentbus show 1798899155645-0)"
2 older: agentbus verdicts --subject parser --limit 3
```

- **No** colour, box, padding, banner, spinner or pager.
- **One record is one line** of `name=value` fields, in a fixed order, a field added only at the end, before the text. Ids and SHAs are whole. A
  field with no value is left out; one that could not be read is `?`.
- **The text comes last.** A value with a space, a quote, `=` or a control character is quoted, its line breaks and control characters
  escaped: a message cannot forge a line or a field. The drain's `briefEscaper` (`cmd/agentbus/subscribe.go:140`) is not enough here: it
  escapes line breaks, tabs and the backslash, and leaves quotes and other control characters, such as ESC, as they are.
- **Newest first, and bounded** (`verdicts` prints the oldest first today): 20 records by default, `--limit <n>` for another number, 0 for all, as `history` has it today. When some are left, the last line says how many, and
  the command that shows them.
- **Cut text says so,** with the command that prints the rest, as the drain does today.
- **Nothing found** is one line, `no open request`, with today's exit code.
- Notes and errors stay on stderr.

**Three commands keep their own form:**

- `subscribe --drain` takes the form of `--brief`, as bus-ease leaves it; `--json`, new there, prints today's JSON lines. A `subscribe` that waits,
  and `--loop`, stay JSON in every mode: agents read their `rearm` field. `--brief` stays accepted. `--brief` with `--json` is refused, exit 2.
  **The audit of a Codex rules call changes with it:** today it skips `--drain` and `--brief` only, and would refuse `subscribe --drain --json <agent>`. It
  uses `parseSubscribeArgs` instead, the command's own parser, which learns `--json`: once its flags are taken off, a drain has the agent and nothing else, or it is
  refused. `rulesWriter` uses that parser already, so the agent it binds is the agent drained, never `--json`. The flag enters `rulesVerbFlags`, reviewed. The rules file
  does not change: the wake line needs no flag to be compact, and a form that no rule matches asks, as today.
- `show` prints one record line, an empty line, then the text as it was written. bus-ease §10's rule holds: the header ends at the first
  empty line. `--body` prints the text alone. It is never cut: this is where the other commands send for the rest.
- `screen` prints the agent's screen as it is, without the empty lines at its end.

**Filters become flags on evidence.** §1 says that `grep` follows `request`, not what it looks for. Each of `am1` to `am3` first counts, on the
logs of this host, what its commands' `grep` words match: a task, an agent, a state, a subject, a SHA, or something else. It keeps the
counts, never the words. A flag is added for a kind that is at least a fifth of them and that no flag covers today; the PR shows the count.

## 5. `am0`: the internal readers

Some readers run inside an agent's environment: a Claude hook has `CLAUDECODE` (§1), and the dispatcher runs a relayed command with the
sender as `AGENT_BUS_AGENT` (`getenvAs`, `cmd/agentbus/hostrun.go`). Two guards, since either alone leaves a gap:

- **Each reader sets `AGENTBUS_OUTPUT=person` for the command it starts.** Not the flag: an older agentbus, which an update or a rollback may
  start, does not know it, and ignores the variable. A reader of JSON keeps `--json`.
- **Some commands never have an agent form,** because an older build, which sets nothing, or a script reads their text: `version`, `identity`, `config get`, `pane`,
  `roles` (all but `doctor`), `service`, `broker`, `acl`, `update`, `holder`, and every command marked `Internal` in `commands.go`. They do not
  have the flag.

| Reader | What it reads |
|---|---|
| busmon | `version` (`about.go:291`, `drain.go:70`); `acl … --json` (`aclsync.go`); the last line of what it starts: `up`, `down`, `backup`, `suspend`, `resume`… (`startRunFor`) |
| the dispatcher's relay, in its own process | the last line of `up`, `pop`, `reload`, `swap`, `retire`, `holder drain` (`outcomeLine`, `hostrun.go`): its `getenvAs` answers `person` for `AGENTBUS_OUTPUT` |
| the installer (`setup/`) | `version`, `identity`, `service list`, `service stale`, `broker status`, `models --refresh`, `acl check --json` |
| an update (`update/`, `updatedrain.go`) | `version`, `service stale`, `broker restart`, `acl want`, `acl check` and `roles skill-plan` with `--json`, `acl sync`, `holder drain … --json`, `update --restore` |
| the scripts | `roles projects-dir`, `exists`, `field`, `tier`, `validate`, `template`; `config get`; `pane` |
| a client's hooks | `roles turn`, `roles report-resume`, and what they start |
| `fake-client` | `subscribe --drain --brief`: the same form in both modes |
| the bus-ease scenario | its own project's `budget --json`; what its clients read is what it measures |

The list comes from three searches at `a1ace34c7`: `exec.Command`; `setup\.Cmd\{|Cmd\{Name:|\[\]string\{"`; and, in `scripts/`, `AGENTBUS_BIN` and `agentbus`.
`am0` runs them again and places each hit. No reader of the JSON of `subscribe --drain` was found; `docs/AGENT-BUS-GUIDE.md` tells agents to
run it without `--brief`, and `am1` changes those lines. A script outside this repository cannot be seen: the release notes say to add `--json`.

**The variable must not reach an agent.** busmon starts `up`, which starts agents. `roles launch` therefore removes `AGENTBUS_OUTPUT` from the
client's environment.

## 6. `am4` to `am6`: the guide

`agentbus guide` lists the topics, one line each with its size. `agentbus guide <topic>` prints one. No project, no broker, no network; the
same text in both modes.

- **One source:** the files of `skills/`. The binary embeds them (`go:embed`, from a small package in `skills/`, since an embed cannot reach
  a parent directory). A topic is a skill (`agent-bus`) or a file of its `references/` (`agent-bus/gating`, or `gating` when only one skill has it).
- **The first line names the build:** `agent-bus/gating, agentbus v0.37.0`. The directive asks that the skill state its version. The file itself
  does not: between two releases its text changes and a number in it would not. What is compared is the text.
- **Health:** the check `installed-versions` today looks only at where each skill's link points (`skillsMatch`, `healthchecks.go:900`). It also compares each
  linked skill of ours, references included, with the embedded text. A difference is a warning that names it: `skill agent-bus-master is not the one of
  agentbus v0.37.0: run agentbus update`. Where the skills are links into a working checkout, as in this project, the warning is true from
  the merge of a skill change to the next update.
- **Names are tested.** Every `agentbus` command in `skills/` and `roles/` has a verb and flags that `commands.go` declares. `TestOnboardSkillNamesRealCommands`
  does this for one skill: it is extended, not copied. bus-ease's `be4` completes the usage lines first.
- A topic does not repeat a command's flags: it names `agentbus help <command>`, which prints them from `commands.go`.

**The shorter skills.** `SKILL.md` keeps the rules, what an agent does on a wake, and the most used commands; the details become topics. Limits, held by a test:
`agent-bus` 16 KB (35 today), `agent-bus-master` 30 KB (87 today). The files stay in `references/` with their relative links, so a client
that reads files needs no `guide`.

- **No rule is lost:** the PR has a table with each section and each "never" or "must" sentence of the old file, and where it is now. A rule on safety or
  approval stays in `SKILL.md`, word for word; only its explanation moves. The reviewers check the table against the old file.
- Tests that look for a sentence in a skill (`TestSkillsCarryTheRetro` and its like) keep the sentence they look for.

## 7. `am7`: an agent that is running during an update

It read its skill when it started; the binary may now be newer. `roles launch` writes, in this host's state directory, a digest of each skill file of
the role. At each `subscribe --drain` in the compact form, agentbus compares them with its embedded text. When one differs, it ends with one line:

```
note: agent-bus changed since you read it: agentbus guide news
```

`agentbus guide news` names the files that changed and the topic of each, and records that they were read: the line stops. Without a record (an agent started
outside the launcher), there is no line. An empty drain shows no note, so its exit code and its text stay bus-ease's. The record grants nothing: a false one only hides or shows a note.

## 8. Tests

The architect writes the acceptance tests (`tests/acceptance/cli`) before the code of each PR, as for bus-ease; this PR holds the text only.

- **Golden tests** per converted command: person, agent and `--json`. Person and `--json` are compared with the build before the PR.
- **The mode:** each rule of §3 alone, and each pair in conflict; an empty marker; a wrong value of the flag and of the variable; `--output` before the
  verb; `--output` in a message.
- **The guards of §3:** for each, a write with `--output agent` and with `--limit 5`, before and after its sub-command, by a caller it refuses: still refused, nothing
  written; the matching read still passes. Each flag given twice too. `request done t use --limit 5` keeps its whole reply. A build that takes the flags off after the guards fails them.
- **A rules-bound drain:** `subscribe --drain --json <agent>` and `--drain <agent> --json` pass and drain that agent. Still refused: a word after the agent, `--host`, `--url`, another
  `--project`, another role's name. `gate <agent> --output agent` passes, `gate <agent> close` does not.
- **Hostile text** in each free field: a line break, a quote, ` decision=approve`, ESC. One record stays one line, with the same fields.
- **Each internal reader of §5** runs with the six markers set: same result as with none. A build that removes either guard fails one of them.
- **No right depends on the mode:** every refusal made to an agent (`answer`, `deliver`, `holder drain`, `retro apply`…) is run with `AGENTBUS_OUTPUT` at `person`, at `agent` and
  unset: same exit code, nothing written. A second test reads the imports: no package that decides a right imports the mode.
- **The guide:** each topic is the file's own bytes after the first line; a verb or a flag that does not exist, added to a skill, fails the test.
- **The measure:** the bus-ease scenario, unchanged, on the five clients, after `am7`: fewer shell workarounds than bus-ease's "after" run, and no more requests. A client whose
  log cannot be read stays `unknown`. One that cannot start, as Kimi and agy today, is reported as not run.

## 9. The person's answers

Asked in `1798907807676-0`, answered on 2027-01-02:

1. **Detection:** our markers first, then the clients' (§3).
2. **Names:** `--output` and `AGENTBUS_OUTPUT`, values `agent` and `person`.
3. **The drain:** the compact form is the default in agent mode, and `--json` gives the JSON (§4).
4. **Order of the commands:** in batches, the most piped first (§2).
5. **The guide** replaces the details of `SKILL.md` (§6).
6. **One source,** embedded, and compared by the health check (§6).
