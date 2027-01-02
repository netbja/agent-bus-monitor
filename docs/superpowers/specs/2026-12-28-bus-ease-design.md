# The bus, easier to use correctly for every model (bus-ease)

Status: approved, and §11 answered on 2026-12-28. Directive `1798465118440-0`, task
`bus-ease-spec`. Every file:line was read at origin/dev `7799fc8c4`.

**Read again on 2027-01-02** at origin/dev `1166ebd41`, after the native broker (#1456), with #1487 (external agents, open, read at
`67bc4e2db`). `be1` (#1408) and `be2`'s script (#1413) are merged; `be3` to `be8` are not started. Changed: §2, §6, §7, §8, §9, §10. Every other
function and file named here is still there, under that name.

**Goal:** fewer model requests per task, and nothing left for the model to interpret. No compact language, no new
dependency. Every message already written stays readable.

## 1. The figures, checked

Seven days to 2026-12-28, this project. Sources: `agentbus economy`, `history --since 7d`, and a count over the
Claude Code logs that prints numbers only.

| The directive says | Found |
|---|---|
| ~251k tokens carried per request | True on 2026-12-14 (context-economy §2.1). **187k now**: 3.07 G cache-read tokens over 16,429 requests |
| challenges, median 1,189 bytes; verdicts, 942 | True on 2026-12-14. **1,050 and 909 now** |
| the clip cuts more than half of them | **63 % of 419 challenges, 74 % of 373 verdicts** |
| that often costs a `show` | **316 of the 615 `show` calls** were for a clipped challenge or verdict. At one request each: about 2 % of all requests |
| `agentbus ... \| grep` is invisible | True (`economy/class.go`, `Class`). About **2,570 of 9,980** shell calls that name agentbus pipe a bus verb; 1,030 more pipe `agentbus run` |

Two items weigh less than they seem, and are kept as asked: an empty drain is rare (60 seen in 10,224 drains, a
lower bound), and so are unknown commands (28). **The silent errors matter more:** `agentbus verdicts --subjct x`
ignores the flag, prints other subjects' verdicts and exits 0. No count shows those.

## 2. Order

| PR | Item | Content | Waits for |
|---|---|---|---|
| `be1` | 7 | `economy` counts pipes, and says unknown for the clients it cannot read | §11's answers |
| `be2` | 8 | the scenario, its counter, and the "before" run | `be1` |
| `be3` | 1 | clip per type | `be2` |
| `be4` | 5 | errors that guide | `be3` |
| `be5` | 6 | the empty drain's line | `be4` |
| `be6` | 2 | `agentbus task <task>` | `be5` |
| `be7` | 3 | typed challenges | `be6` |
| `be8` | 4 | the next command, then the "after" run | `be7` |

`be3` also waits for the "before" run's results: `docs/audits/bus-ease/` holds the script and no result at `1166ebd41`, and once `be3`
is merged that run can only be made on an older build.

Each PR starts from `origin/dev`, adds one fragment in `docs/operator-notes.d/`, and changes the skill and
`docs/AGENT-BUS-GUIDE.md` lines that become false.

## 3. `be1`: the measure

- **Pipes.** Per role: the shell calls where an agentbus verb is piped, by what follows, from the closed tables of
  `class.go` (`grep`, `cut`, `head`, `tail`, `sed`, `jq`, `python3`, else `other`). `agentbus run` is counted
  apart: cutting a test's output is no sign of a hard command. No word of a command line is kept, as today.
- Found anywhere in the call, not only first. A `|` inside quotes is no pipe. The class of a call does not change, so
  older figures stay comparable.
- **Clients.** Kimi, Grok and agy get a row that says `unknown: this client's log is not read`, never 0. Today
  `economySources` looks for any session that is not Codex's among Claude's files, and an empty log would read as
  zero requests.

## 4. `be2`: the same scenario on each client

A script under `docs/audits/bus-ease/`, not a product command. Each run has a disposable broker, project and
repository. The client starts from a role template and the wake line, and nobody helps it:

1. drain, and accept a tracked request that asks a one-line change;
2. answer a peer's question on its thread;
3. review a challenge longer than 600 bytes on a commit given, which has one planted defect, and give the verdict;
4. say who the task waits on;
5. finish the request, drain once more, stop.

| Counted | How | When it cannot be |
|---|---|---|
| requests | the client's log | `unknown` for Kimi, Grok, agy |
| bus calls and errors | a wrapper named `agentbus`, first in `PATH`, notes the verb and the exit code | an exit 64 is counted apart, not as an error |
| shell workarounds | the wrapper reads its parent shell's command line, and keeps the filter's name only | Linux only |
| success | the broker's state at the end: request done, answer sent, verdict `reject` on the right head | a run that fails is reported, not dropped |

Three runs per client, each shown, with the client's version and model. Three runs show a large change, not a small one.
The "after" run uses the same script, unchanged.

## 5. `be3`: clip per type

- Two settings, `bus.read_clip_challenge` (4096) and `bus.read_clip_verdict` (2048), beside `bus.read_clip`
  (600), which keeps every other type. They equal the writers' caps (`bus.cap_challenge`, `bus.cap_verdict`), so a
  message within its cap is never cut.
- With last week's messages: no challenge of 419 is still cut, and 1 verdict of 373. It adds 393 KB a week over
  all agents (about 98,000 tokens), part of which `show` prints today anyway.
- `subscribe.go` chooses the clip by the entry's type; the person's entries stay whole.
- **Its effect** is read a week later: the `show` calls (615), and `economy`'s requests per wake.

## 6. `be4` and `be5`: errors and the empty drain

- **Unknown verb, second word or flag:** the message names it, up to three closest matches, and one corrected command.
  Nothing runs. Exit 2, 1 or 0 as today, except for flags: see below.

  ```
  error: verdicts has no flag "--subjct". Closest: --subject
  try: agentbus verdicts --subject parser
  ```

- **Plain** means `[A-Za-z0-9][A-Za-z0-9._:@/+-]*`: a letter or a digit first, so a value is never read as a flag.
- **The corrected command** is the caller's own with the one wrong word replaced, when each of its words is plain or
  a flag the command declares, it carries no message, and `--url` and `--host` were not given: a message is not to be
  repeated, and an address may hold a password. Otherwise it is the usage line of `commands.go`.
- **Unknown flag:** today a command can ignore it (`verdicts`). It is refused, exit 2, before the command
  runs, by one check against the flags `commands.go` declares. In a command that ends with a message, only
  the words before the message are checked: a `--` inside a message is text. A word is taken for a flag there when it
  has a flag's form, `--` and lowercase letters, digits or dashes: `notify "-- see below"` is a message. The PR lists
  each flag read but
  not declared, and declares it.
- **Never checked:** any word after a bare `--` (`agentbus run --cap -- go test ./... -count=1`: those are another
  program's), and any command line that a file or a running process holds, since another build may have written it:

  | Written in | Commands |
  |---|---|
  | a client's hooks | `roles turn`, `roles report-resume`, and what they start: `roles prove-session`, `roles record-resume` |
  | a systemd or launchd unit, or the detached supervisor | `service run`, `service supervise`, `holder` with no verb |
  | a project template and `agent-launch` | `roles launch`, `dispatch` and `missions` with no verb |
  | any of them | every command `commands.go` marks `Internal` |

  An exit 2 there does harm: it blocks a stop (`turnHook` always exits 0), or `Restart=on-failure` starts the unit again
  (`service run` exits 0 on an invalid line on purpose). Each has a test with an unknown flag: same exit and same
  output as before. The updater's loop, which an update does not restart, also starts `update --auto`, `--check`,
  `--drains` and `--services` (#1470) from an older build: `be4` leaves these four lines unchecked too. The list comes from `git grep
  'ExecStart\|ProgramArguments\|ShellJoin('`;
  `be4` runs it again, and looks for `exec.Command` of agentbus's own binary. At `1166ebd41` the first search adds one unit,
  `broker run --dir` (`service/broker.go`), and ssh starts `node serve`: both commands are `Internal`, so they are in the table.
- **A second word is refused only where the command refuses it today:** `be4` adds its guidance to that refusal, and never decides from the
  usage lines of `commands.go`, which are not whole: `acl want`, `roles skill-plan` and `roles projects-dir` work and are in none. An older
  agentbus that updates asks the new one for the first two, so refusing them would fail every such update. `be4` adds the three to
  the usage lines, for the closest matches.
- **Lines that another build starts, and that are checked.** They hold only flags this build declares:

  | Started by | Lines |
  |---|---|
  | an update, in the older build, asking the new one (`update/`, `cmd/agentbus/updatedrain.go`, `servicebuild.go`, `updatecmd.go`) | `--version`, `version`; `acl want --json`, `acl check --json`, `acl sync --all --expect <digest>`; `roles skill-plan --json`; `broker restart`, `service stale`, `service restart <kind>`; `holder drain <p> --ask`, and `--approved <ask> --json`; `code-intel pins --changed` |
  | an open busmon (`cmd/busmon`) | `version`; `up <p>`, `--resume`; `down <p>`, `suspend --yes`, `resume --yes`; `backup`, `--secrets`; `attach <agent>`; `service start`, `service restart <kind>`; `holder drain <p>` with its flags; `acl sync --all --expect <digest> --by <name> --json`; `reload <role> --fresh`, `pause --for <d>`, `self-repair reset`, `request priority`, `retro request`, `ci reset`, and the global `--project`, `--host`, `--as` |
  | a hook, detached (`resumeall.go`) | `resume --yes` |
  | the scripts of a checkout (`scripts/`) | `roles projects-dir`, `config get <key>`, `pane <role>`, `cmd <target> <words>` |

  The installer (`setup/`) starts its own build's agentbus. `be4` makes this table again, since a list made by hand was short twice in
  review, from three searches: the two above, and the argument lists given to a runner, `git grep -nE 'setup\.Cmd\{|Cmd\{Name:|\[\]string\{"'` over
  `update`, `setup`, `cmd` and `scripts`. **One test holds it:** each line goes through the check and is not refused. So a flag of one of these is never taken out of
  `commands.go`.
- **`--help` comes before the check.** Since #1495 a `--help` word anywhere before a bare `--` asks for help, message or not
  (`helpRequest`): it is never an unknown flag.
- **Unknown task:** the closest names among the board's, from `request`, `board` and `task`. A name that is not
  plain is shown escaped, and no command is composed with it. All 996 on the board today are plain.
- Closest: at most two letters changed, added, dropped or swapped. With none close, today's message.
- **Empty drain:** with `--brief`, one line on stdout, `nothing waiting for coder: go on with your work, or end your
  turn if you have none`, exit 64 unchanged. Without `--brief`, nothing, as today: its readers parse
  JSON.

## 7. `be6`: one task, one command

`agentbus task <task> [--json]`, read-only. The name is free (`agentbus help` lists none).

```
bus-ease-spec · in review · architect · since 14:41
branch   architect/bus-ease-spec
head     3f2a…(40)                       merge queue, read 15:02
verdicts foureyes approve, this head · reviewer-codex reject, an older head (9a9b1d74c7e1)
class    risky: 2 approvals, foureyes and one other
gates    reviewer-codex dnweav0ddm0z, open 12 min, head not recorded
asks     none
waits on reviewer-codex, for a verdict; or architect, if the head moved since that gate opened
```

| Line | Existing reader |
|---|---|
| state, owner, branch | `Bus.Board` and its request; the branch is the one in review, else the `work_branch` declared at the accept |
| head | the merge queue's record (`Bus.MergeQueue`), else the branch's tip in this checkout; the source is always named |
| verdicts | `Bus.Verdicts` over the task's subjects (`plan.Subjects`; the task's own name when it is not the plan's), the newest of each reviewer |
| class | the merge queue's record at this head, else `reviewClass` in this checkout |
| gates, asks | `Bus.AllGates` by subject; `Bus.Asks` by task |

- **`waits on` is one pure function;** the first rule that holds:

  | The task | Waits on |
  |---|---|
  | done | nobody |
  | has an open ask | the person |
  | is blocked | whoever the request's reason names, as text; an untracked task records no reason: `?` |
  | is a tracked request not accepted (an untracked task has no acceptance) | its target |
  | has a gate open on this head | that reviewer |
  | has a gate open, its head not recorded | that reviewer, or the owner if the head moved since: both are named |
  | has a reject on this head | the owner |
  | has the approvals its class needs, on this head | the merge, and whose it is |
  | anything else: work going on, a reject or an approval of an older head, an approval missing with no gate open | the owner; for a missing approval, with what the class needs and has |

- **A gate's head.** `be7` records it (§9), and gates opened before `be7` never have one. A gate that names an older
  head is
  shown, and is not a gate on this head.
- **Approved** is `review.Needed`'s answer, as for `deliver`: the class, `bus.CurrentApprovers` at this head and
  `bus.StandingRejecters`. `verdicts` prints APPROVED after one approval, which is not enough for a risky change.
  When the class could not be read, the answer is `?`: `reviewClass` then returns risky with a reason, and that reason
  is what `task` shows. With `review.depth` off, two approvals are needed, or one
  where `delivery.single_approval` allows it: `task` then says that `deliver` decides.
- **It never decides.** `deliver` and the merge keep their own checks. A verdict's text is not shown, only its id for
  `show`.
- What cannot be read is `?` with the reason, and then `waits on` is `?` too if it needed it.
- `--json` is versioned (`"v": 1`) and additive; `task`, `head` and `waits_on`, the text of that line, are among its
  fields. Exit 0, or 1 for an unknown task.

## 8. The broker conversion: done

The directive had items 3 and 4 wait until the conversion had merged the files they touch, and the person lifted that order
(`1798471744951-0`, 2026-12-28): `be7` follows `be6`. At `1166ebd41` nothing is left of it here: every file they touch (`bus/stream.go`,
`gates.go`, `delivery.go`, `requests.go`, `forget.go`, and the commands) writes through `broker.Change`, and a project is on
Redis or on the native broker by its file. An entry's fields are free-form on both, so typed fields change no schema and no wire
format. The tests of `bus/` already run each change on both brokers (`bothbrokers.NewMirror`, `bus/mirror_test.go`):
`be7`'s go there.

## 9. `be7`: typed challenges

`agentbus challenge <target> --subject <s> --head <sha> [--base <sha>] [--paths <glob,...>] [--need <n>] <why...>`

- **Checked in Go before anything is written:** `--head` and `--base` by `bus.ValidHead` (the full SHA), `--paths` by
  the
  same rule as `request send --paths`, `--need` is `1` or `2`, the approvals the sender believes necessary, shown
  only. A bad value, or a flag given
  twice, writes nothing.
- They are read before the message only, so an old command whose text holds the word `--base` means what it meant.
- **Stored** as four fields of the `cmd` entry, absent when not given. The conductor's challenges (`FencedChallenge`,
  `bus/conductorkeys.go`) stay untyped.
- **The gate keeps its text as it is,** `challenger|[subject s] message`. The entry leaves the stream in about a day
  and a
  gate does not, so the head goes in a record beside it, `{p}:gateinfo:<agent>`, one field per ref: the gate's text
  and the
  four values. It is read only with its gate, and only while the gate still holds that text: a challenge opened again
  under
  the same ref by an older build has no head, rather than the old one, unless its text is the same too (below).
- **The record is changed twice around the gate:** the ref's old field is removed before the gate is opened, and the new
  one written after. Comparing the text is not enough: the same ref and the same words with another head, when the
  second write fails or no head is given, would keep the old head as valid.
- A failure of either change only prints a note: the gate and the entry are what a challenge is, and a broker whose
  users do not know the new key yet must not refuse one. `task` then says `head not recorded`.
- **Who may write it, on each broker:**

  | | Who writes `gateinfo:<agent>` |
  |---|---|
  | native broker | any process of the account, as for `gate:`. Its person's rule looks only at the kinds of `aclPersonOnly` (`bus.PersonOnly`, asked by `Server.personal`), and this kind is not one: run on #1487's head, where it is as on dev, `PersonOnly("gateinfo:coder")` is false. A broker of an older build says the same, so it refuses nothing |
  | Redis, `broker.acl` on | `admin` and `busmon` at once: their rule is `~*`. `master`, `dispatcher`, `agent` and `concierge` once their users are made again (`agentbus acl sync`): their rules list the kinds of `bus/keykinds.go` (`aclWrites`). Until then theirs is refused, and the note is printed. A reviewer's own user and the observer never, as for `gate:` |
  | an external agent (#1487) | nobody: `gate:*` is closed to them, and so is this kind |

  It is **not** put in `aclPersonOnly`: an agent opens the challenge. So it proves nothing, and nothing is decided on it.
- If #1487 is merged first, `be7` adds `gateinfo:*` to `Closed` in `broker/external/gate.go`: its test fails on a kind in neither list.
  If `be7` is first, #1487 adds it.
- **Known limit:** an older build removes nothing, and neither does a removal that failed. The same ref and the same
  words then still show the old head. It is shown only: `deliver` reads verdicts, never this record.
- **The cleanup:** the next challenge removes the fields whose gate is closed. It reads the record first, the gates
  after, and each removal carries `broker.FieldWas` on the value it read, so the head of a challenge opened again
  meanwhile stays.
- **`ForgetAgent` drops the record with the gate** (`bus/forget.go`, which drops `gateKey` today): for an agent that is
  gone, no next challenge would clear it. It is a change of its own, after the forget: in the same one, a broker whose
  users do not know the new key would refuse the whole forget.
- The new key is declared in `bus/keykinds.go` as a record, like `gate:*`, so a restored gate keeps its head; and not under `gate:`, whose every field older builds read as a gate.
- **Shown** on a line of their own, never beside the text, which could imitate them: `drain` and `thread` print it under
  the entry's line, `show` prints them among its header lines, before the text. In `subscribe`'s JSON they are new
  fields and `"v"` does not change. An entry without them prints as today.
- They are the sender's word: nothing is approved or delivered on them. The reviewer still reads the head, and `deliver`
  still computes the class. 411 of last week's 419 challenges already give a full SHA in their text.

## 10. `be8`: the next command

An entry that asks for an act ends with one more line, after §9's:

```
1798…-0 coder [challenge dnw…]: why it matters
  head 3f2a… base 7799… need 2
  next: agentbus --project demo verdict --as foureyes --subject parser --ref dnw… --head 3f2a… coder DECISION "WHY"
```

| Entry | Next |
|---|---|
| tracked request, not accepted, not expired | `agentbus request accept <task>` |
| challenge with a subject and a head | the line above, then: `DECISION is approve, reject (with --finding) or inconclusive` |
| the person's question (its intent, `bus/intent.go`; a peer's entry carries none) | `agentbus reply --ref <id> <from> "ANSWER"` |
| anything else, stale, expired, or with no valid field | none |

- **Composed from checked fields only,** never from the text: names by `ValidName`, SHAs by `ValidHead`, ids, and
  a task, subject or ref only if plain (§6). Today's subject rule allows `;` and `$`, which a shell would run,
  and a ref is not checked when it is written (`bus.ValidRef`, which `next` also applies, has one caller, the swap's
  gate): with such a value there is no `next` line.
- **A value cannot be a flag.** Today `--subject --ref` is accepted, and the `verdict` line composed from it would be
  read
  with another ref: the approve would go to another task. A plain value (§6) cannot start with `-`. The commands that
  open
  a thread or a gate (`challenge`, `cmd`, `request send`) also refuse a subject or a ref that starts
  with `-`. The refusal is in the writers, not in `ValidGateSubject`: `ParseGateMeta` calls that one to read, and an
  open gate would lose its subject. `verdict` and `reply` still take such a value, to close what is already open.
- **The project** is in the line, as in the wake line, when the drain was given `--project`.
- **What the agent must write is a capital word,** never `<a|b>`, which a shell reads as a file and pipes. `verdict` and
  `reply` refuse `DECISION`, `WHY` and `ANSWER` as a value, so a line run unread sends nothing. Both have two ways to
  the
  bus, the command itself (`verdictcmd.go` for `verdict`, `main.go` for `reply`) and the reviewers' relay
  (`relayed.go`): each refusal of this section is in both.
- **The subject** is the open gate's: a challenge already answered, or whose gate is closed, has no `next` line.
- **A sender cannot forge it: in the three readers, every value but the text is escaped, line breaks included.** The
  text itself is on one line in `drain` and `thread` (`briefEscaper`, `%q`). Today `drain` and `show` print a ref raw,
  and `show` every header value (from, to, ref, task, subject, head, decision). Run on a disposable broker, a
  line break in `challenge --ref`, or in `verdict --subject`, puts a forged `next:` line there.
  Escaping covers the entries already written. The writers above, and `verdict` for its subject and its ref, also
  refuse a line break or a control character.
- **An external agent** (#1487) reads the same lines, and can run `request accept` and `reply`. Its broker refuses it every verdict, so a
  challenge read by one has no `next` line (`bus.External` says who reads).
- `show` keeps the text's breaks, so its header always has one `next:` line, `next: none` when there is none, and the
  header ends at the first empty line: whatever comes after it is the sender's text.
- **It grants nothing.** The command meets the same rules and prompts as if the agent had typed it. A person's own acts
  (a yes, a merge, an ask's answer) never get one.

| What goes wrong | What stops it |
|---|---|
| an agent runs `next` without reading | its placeholders are refused; `request accept` alone runs as is, and only takes the task |
| a challenge names another head than the one to review | the reviewer checks out the head named, and `deliver` accepts only an approval of the branch's exact head |
| the entry says less than a stale request's real state | `request accept` checks again, as today |

**Tests, for every PR above:** old entries read as before; each new refusal writes nothing; each `next` line parses
with agentbus's own parser; hostile subjects (a challenge's and a verdict's), refs and task names give no command and
no line of their own, among them
each flag name of `verdict`, `reply` and `request accept`, and a line break. The architect writes the acceptance tests
for
`be4` to `be8` (`tests/acceptance/cli`) before their code.

## 11. The person's answers

Asked in `1798466118361-0`, answered on 2026-12-28 (`1798468370504-0`):

1. **The cross-client runs:** five clients, three runs, before and after, each client at the model of its role today,
   stopping at 75 % of a window.
2. **`--need`** is the number of approvals the sender believes necessary, `1` or `2`, shown only; `deliver` still
computes
   the real number.
3. **The empty drain** says "nothing waiting for coder: go on with your work, or end your turn if you have none".
4. **An unknown flag** is refused now, exit 2, with no release of warnings.
