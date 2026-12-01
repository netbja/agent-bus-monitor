# A review that could not finish is inconclusive, not a reject (verdict-inconclusive)

Status: r4, for review (r4: the reader tables checked against origin/dev `3cc60cb9`, master; r1: foureyes and reviewer-codex, the notice's thread, §4; r2: reviewer-codex, GOCACHE in §7.4 and the display readers in §3). Source: the person's follow-ups 2 and 3 (typed, 2026-12-01 21:44, to coder,
relayed by master as task `verdict-inconclusive`, directive 1796157917356-0). Base: origin/dev
`00ef9f74`. One question for the person (§9).

## 1. What happened

On 2026-12-01, reviewer-codex re-ran its checks on two heads it had already approved,
`fix-whereami-keys@8406a0d2` and `work-view-polish-2@2459cb09`. Both runs stopped because Codex's
sandbox refused the disposable broker's unix socket ("sandbox denied connection to the disposable
Redis Unix socket (bus-refused)"). Each reject still carried its earlier `exit 0` (ledger
1796156913023-0 and 1796156913060-0). Both rejects became reviewer-codex's newest verdicts, so both
subjects read REJECTED. Master had to ask for the approves to be recorded again
(1796156998323-0 and 1796156998347-0).

This was not the first time. Two earlier rejects on `codex-sandbox-network-2` were "review
unfinished" (1796130824014-0, 1796132336516-0):

- `git worktree add` failed because `.git/worktrees` is read-only in the sandbox.
- The test run's approval was still pending.

The cause is in the role text. `roles/reviewer-codex.md` says "If a review is unfinished, record
`reject` with what is unfinished". Nothing else lets a reviewer end a turn without blocking the
change.

## 2. The decision: a third value, `inconclusive`

A verdict's `decision` becomes `approve`, `reject` or `inconclusive`. An inconclusive verdict:

- is recorded in the ledger like any verdict, with the reviewer, subject, message, ref and head (if
  any);
- **counts for nothing.** It never approves, never rejects, and never replaces that reviewer's
  earlier verdict, at the same head or any other. The state it leaves is the state the ledger had
  without it.
- **leaves the gate open**: the review is still owed (§4).

**Why not a flag on `reject`.** Every reader that compares a decision to `"reject"` would count it
(§3 lists ten). An older binary, which knows no flag, would still read REJECTED, and that is the
bug. A new value fails safe in older binaries:

- `RollUp` already skips any decision it does not know.
- An older `CurrentApprovers` treats the entry as the reviewer's latest, so the approver drops out.
  deliver then refuses, which blocks rather than lets an unapproved change through. That lasts only
  until the update.
- Two older readers do not fail safe, both small and only until the update (foureyes on r1): an
  older `halfApproved` reads an inconclusive at the head as having approved, so an owed-review
  notice is hidden; an older busmon shows `INCONCLUSIVE` in the attention role.

## 3. The readers: one rule, kept in `bus/`

The rule: **every reader takes "a reviewer's latest verdict" from the conclusive entries only**
(approve or reject). It lives in `bus/` as one function:

```go
// Conclusive is vs without its inconclusive entries, order kept.
func Conclusive(vs []Verdict) []Verdict
```

`RollUp` and `CurrentApprovers` call it themselves, so their callers do not change. The other
readers that pick a latest verdict call it, or skip the value inline where they only match
`approve`. The tables below cover every non-test reader of a verdict's decision on origin/dev
`3cc60cb9` (2026-12-01; no change in them since `00ef9f74`), found with
`git grep -n -e '\.Decision\b' -e '\["decision"\]' -- '*.go'`. The hits that are other types'
`Decision` fields (`dispatch` clear decisions, `selfrepair`, `health/stall.go`, `stallchecks.go`)
are not verdicts and are left out. Every reader that **decides**:

| Reader | Today | Change |
|---|---|---|
| `bus.RollUp` (`bus/verdicts.go`): deliver, verdicts, mission conductor, plan (`derive`, `linked`, `evidence`, `done_guard`), merge queue | skips unknown values | through `Conclusive` (explicit, tested) |
| `bus.CurrentApprovers` (`bus/approvers.go`): deliver, single-approval, merge queue (`derive`, `older`) | latest per reviewer, **any** value | latest **conclusive** per reviewer: the fix for §1 |
| `oneApproval` (`cmd/agentbus/deliversingle.go:52`) | latest per reviewer; a reject (or `changes`) refuses | latest conclusive |
| `health.halfApproved` (`health/reviewqueue.go:174`) | latest per reviewer; another value at the head counts as **having approved** | latest conclusive. Today an inconclusive entry would hide a review still owed. |
| `onboard.Grade` (`onboard/grade.go:83`), `initgrade` | the newest verdict on the grade subject | the newest conclusive one. The caller picks it; `Grade` stays as it is. |
| `approvalsOn` (`cmd/agentbus/deliver.go:593`), `mergequeue/derive.go:102`, `plan/linked.go:96` | match `approve` only | none |
| `bus.Friction` (`bus/friction.go:90`) | counts `reject` | none: an infrastructure failure is not the author's friction |
| `bus.AppendVerdict` (`bus/stream.go:632`) | refuses anything but approve or reject | accepts `inconclusive`. It refuses one with an empty message, since the cause is required. |
| `AuditActions` (`bus/audit.go:38`) | approve, reject, … | adds `inconclusive` (the audit line written by `AppendVerdict`) |

The readers that only **show or carry** the value (reviewer-codex on r2) take every entry,
inconclusive included, unfiltered; none decides anything:

| Reader | What it does with an inconclusive entry |
|---|---|
| `cmd/agentbus/verdicts.go`: the per-subject lines (`:72`), the overview (`:116`), `hasSelfApprove` (`:100`) | prints it (§5); `hasSelfApprove` matches `approve` only, no change |
| `internal/dispatchsvc/reviewqueue.go:90` | copies it into `health.ReviewVerdict`; `halfApproved` (above) skips it |
| `history/read.go` (the archive and `agentbus history`) | prints it as written |
| `cmd/agentbus/initgrade.go:79`, `:102` | prints the grade's decision; with the caller's newest-conclusive pick (above) it is never `inconclusive` |
| busmon `tea_signals.go:384`, `recap_model.go:303`, `plan.go:392` | prints it (§5: muted role) |
| `bus.Verdicts`, `bus.VerdictsAfter` (`bus/stream.go:685`, `:710`) | parse the field from the stream as written; every reader above gets it from them |
| `bus.AppendVerdict`'s write (`bus/stream.go:643`) and audit line (`:664`) | write it as given (the deciding table has the change) |
| `verdicts --json` | carries it as written (additive) |

The build step greps `\.Decision` (non-test) again at its own base and adds any new reader to one
of the two tables, under drift-check-on-step-prs.

## 4. The command

```
agentbus verdict --subject <s> [--head <sha>] --ref <challenge id> <author> inconclusive "<what could not run, and why>"
```

- **`--head` is optional**, as for a reject. Given, it is checked like any head (the same
  `resolveVerdictHead`). Omitted, the entry names no head.
- **The message is required.** It says what could not run and why: "bus-refused: the sandbox denied
  the disposable socket".
- **The live notice stays off the challenge's thread.** busmon counts any `reply` or `verdict` cmd
  on a thread as its answer (`cmd/busmon/requests_view.go:276` marks it answered;
  `cmd/busmon/tracking.go:363` drops it from the open threads; foureyes on r1). So the command sends
  no cmd with the challenge's ref. It publishes a report from the reviewer to master
  (`bus` report path, as `agentbus report <reviewer> --to master`): first line `<s>: INCONCLUSIVE
  (challenge <ref>, head <head8>): <message>`, the author named in the text. Its notice is a new
  thread, so the challenge reads open in busmon, and no busmon reader changes.
- **No gate closes** (`verdictGates` is not called). The command prints `inconclusive recorded on
  <s>; the gate on <reviewer> stays open (the review is still owed)`.
- **A self-verdict** (`reviewer == author`) is recorded and counts for nothing, as today.

A gate left open is how master sees the debt: `agentbus gate <reviewer>` and the review queue still
list it. Once the cause is fixed, master asks the reviewer to finish with a directive on the
same thread, **not a new challenge** (follow-up 1, the person's: never re-challenge a reviewer whose
approve at that head is in the ledger).

## 5. Display

- **`agentbus verdicts --subject <s>`.** The roll-up header is unchanged, because the state ignores
  the entry. The entry's line reads `inconclusive` with its text, plus `(counts for nothing: <r>'s
  approve at <head12> stands)` when that reviewer's latest conclusive verdict is an approve. The
  overview lines need no change (they print the value). `exitForState` is unchanged.
- **busmon.** The signal card (`tea_signals.go:384`) and the recap row (`recap_model.go:303`) show
  `INCONCLUSIVE` in the muted role, not the attention role. It is not the person's to act on;
  master fixes the cause. The plan card's reviewer list (`plan.go:392`) prints the value as it
  does today. For you is unchanged.
- **`verdicts --json`** is unchanged in shape. A consumer sees the new value (additive).

## 6. When a reviewer records which: the reviewer guidance

These go in `roles/reviewer-codex.md`, `roles/foureyes.md` and the 4-eyes section of
`skills/agent-bus/SKILL.md`. The rule applies to every reviewer, not only Codex.

- **`inconclusive`**: a step the review needs could not run, for a cause outside the change. Examples:
  - the sandbox or the client refused a socket, a write, a worktree or a test run;
  - an approval was refused or is still pending;
  - the disposable broker is unreachable or stale;
  - the challenge names a check or file that does not exist.

  Say what could not run and what it needs. Do **not** `reply --ref` the challenge: a reply on its
  thread reads as the answer in busmon (§4). The command's report to master is the notice. An
  earlier verdict of yours stands.
- **`reject`**: a finding in the change. A check that runs and fails is a reject. When the failure
  could be the environment (a timing test, a stale broker), run the same check at the base: if it
  fails the same way there, the result is `inconclusive`.
- **Partial evidence is never an approve.** An approve still needs every step the review requires,
  at that head, as today.
- The rule "never end a turn without a verdict for each open challenge" is kept. An inconclusive
  verdict meets it: the ledger says you stopped and why.

Reviewer-codex's line 59 changes from "record `reject` with what is unfinished" to the rule above.
The usage line (`approve|reject`) becomes `approve|reject|inconclusive` in the role, the skill and
`verdict`'s usage text. `TestSkillGoTestLinesAreCapped` does not apply (no `go test` line changes).

**codex-auto-approve.** If option A is built, its allowed prefix
`agentbus --project <p> verdict --as <role>` covers the new value; nothing is added. **The reviewer
ACL relay** (the person's option 1, ask 1796131440701-0) must accept `inconclusive` as a decision.
It is a write by the assigned reviewer like any verdict, and the relay's authority check applies
unchanged.

## 7. The person's point (3): reviewer-codex reaching the disposable broker

### 7.1 Probed on this host (codex-cli 0.169, 2026-12-01)

`codex sandbox -c … -- redis-cli -s <dir>/r.sock ping`, against a disposable `redis-server` on a
unix socket:

| Codex sandbox | Unix socket | Notes |
|---|---|---|
| `read-only` (reviewer-codex today) | **refused**: `Operation not permitted` | the §1 failure |
| `workspace-write` | **refused** | |
| `workspace-write` + `sandbox_workspace_write.network_access=true` | **PONG** | also `curl https://example.com` → 200: the whole network |
| a named permission profile with `network.unix_sockets = {"<sock>" = "allow"}` (with or without `features.network_proxy`, network on or off) | the sandbox does not start (`bwrap: execvp …/codex: No such file or directory`) | Codex's docs describe `unix_sockets` as proxying for macOS |

On Linux, Codex 0.169 has **no way to open one socket without opening the network**. Its seccomp
filter denies `connect` for every family, unix included, unless `network_access` is on.

How the earlier `exit 0` runs got through: they were escalations that someone approved, which run
outside the sandbox. The 2026-12-01 re-runs were not escalated, or were not approved, so they ran
inside the sandbox and were refused.

### 7.2 The overlap with codex-sandbox-network

**Point (3) is codex-sandbox-network part 1.** It is not a separate change.

- Part 1 is `workspace-write` with network, the working directory a dedicated empty 0700 directory,
  and `/tmp` and `$TMPDIR` excluded. It is built and held on `coder/codex-sandbox-network-held`
  (`a9061029`).
- Part 1 gives the reviewer the socket.
- Part 1 is held until the reviewer ACL user ships (step b, the person's order, codex-sandbox-network
  §0). That user is now the outbox plus dispatcher relay of ask 1796131440701-0.
- With nothing narrower on Linux (§7.1), point (3) waits for (b) too.

Until then, nothing changes: a check run needs an approved escalation, as today. With §2–§6, a run
that is refused records `inconclusive` and no longer reverses an approve. That fixes the harm
behind point (3) now, without waiting for part 1.

### 7.3 What part 1 is missing for a check run (probed under its flags)

Part 1 makes the sandbox writable only in its own directory. The review flow in
`roles/reviewer-codex.md` assumes more than that:

1. **No `git worktree add`.** It writes `.git/worktrees`, which Codex keeps read-only. Probed:
   `fatal: could not create directory of '.git/worktrees/wt': Read-only file system`. This is the
   same failure as 1796130824014-0.

   Instead: `git clone --quiet --shared --no-checkout <checkout> <dir>/review-<task>`, then
   `git -C <dir>/review-<task> checkout --detach <head>`. That writes only in `<dir>` and works
   under part 1's flags (probed: clone ok, `go test ./bus` ok).
2. **The disposable broker lives only for the command that starts it.** A `redis-server
   --daemonize yes` started inside the sandbox answered PONG within that command and was gone once
   it exited (probed). So the broker and the tests are one command.
3. **The socket path must stay under 108 bytes.** Probed: `Failed opening Unix socket: unix socket
   path too long`. `$XDG_STATE_HOME/agentbus/codex-sandbox/<project>/<role>/` reaches about 118
   bytes for a 32-character project and role.
4. **`GOCACHE` and `TMPDIR` must point inside `<dir>`**, since `/tmp` is excluded.

### 7.4 Proposed: `agentbus run --cap --test-broker`

Items 2 to 4 become one flag on the existing capped runner, for every agent, not only the
reviewer:

```
agentbus run --cap --test-broker -- go test ./... -count=1 -timeout 25m
```

The runner:

- makes a fresh 0700 directory under the working directory, named `.tb-<pid>` (a short name), and
  checks that the socket path is under 104 bytes. If it is not, the runner refuses and names the
  path.
- starts `redis-server --port 0 --unixsocket <dir>/r.sock --save '' --appendonly no` in the
  foreground as its child, and waits up to 5 s for PING.
- sets `AGENTBUS_TEST_REDIS_URL=unix://<dir>/r.sock`.
- makes sure Go's writable paths are writable (reviewer-codex on r2): for each of `GOCACHE`,
  `TMPDIR` and `GOTMPDIR`, the value the command would use (set, or Go's default: `go env GOCACHE`,
  `os.TempDir()`) is kept when the runner can create and remove a file there; otherwise it is set
  inside `<dir>` (`<dir>/gocache`, `<dir>/tmp`) and the runner prints one line naming each one it
  moved (`--test-broker: GOCACHE not writable here, using a fresh cache in <dir>`). A fresh cache
  makes that run slower, never wrong. The reviewer's role passes a lasting
  `GOCACHE=<its sandbox dir>/gocache`, which is writable under part 1, so its runs keep a cache.
- runs the command under the same caps.
- stops the broker and removes the directory however the command ends.

The runner refuses in four cases:

- `AGENTBUS_TEST_REDIS_URL` is already set (one source of the test broker);
- `redis-server` is not on `PATH`;
- the socket path is too long;
- PING does not answer.

The exit code is the command's, or 2 for a refusal.

Each run gets a broker that is fresh by construction. That also removes three failures recorded in
memory: a stale `/tmp/fyr*` broker whose BLOCK never times out, a broker lost at a reboot, and a
probe that left state in the test broker. No new dependency: `redis-server` is already what
`docs/testing-redis.md` asks for.

Under part 1, the reviewer's check becomes the clone (item 1), then `GOCACHE=<its sandbox
dir>/gocache agentbus run --cap --test-broker -- <check>` in the clone, with no escalation. The role text changes in the part 1 PR,
not before: until then the reviewer still escalates.

## 8. Tests

- `bus`: `Conclusive` keeps order and drops only `inconclusive`. Cases for `RollUp` and
  `CurrentApprovers`:
  - approve(h), then inconclusive(h): still approved by that reviewer;
  - reject, then inconclusive: still REJECTED;
  - inconclusive only: PENDING, with no approver.

  `AppendVerdict` accepts `inconclusive`, refuses it with an empty message, and writes the
  `inconclusive` audit action.
- `oneApproval`: a reviewer's approve, then its inconclusive, is not "a reject while it stands".
- `health.halfApproved`: an inconclusive at the decider's head still lists that reviewer as owing
  the review.
- `onboard`/`initgrade`: an inconclusive newer than the grade's approve does not fail the grade.
- `verdict` CLI:
  - no gate closes;
  - no cmd entry carries the challenge's ref; the report to master carries the `INCONCLUSIVE` line;
  - `--head` is optional;
  - an empty message is refused.
- `verdicts`: the `(counts for nothing …)` note appears, and the header is unchanged.
- busmon (`requests_view`, `tracking`): after `verdict … inconclusive` on a challenge, the
  challenge still reads open (not answered) and stays in the open threads.
- **§1 as a regression test.** Ledger: foureyes approve(h), reviewer-codex approve(h), then
  reviewer-codex inconclusive(h). deliver finds two current approvers and the merge queue lists it
  mergeable.
- `run --test-broker`, on a host with `redis-server` (skipped without it, and named in the skip):
  - the URL is set in the child;
  - the broker is gone and the directory removed after exit 0, after exit 1 and after a time cap;
  - each refusal is tested, including a preset `AGENTBUS_TEST_REDIS_URL` and a long path;
  - a `GOCACHE`, `TMPDIR` or `GOTMPDIR` pointing at a read-only directory is moved into `<dir>` and
    named on stderr; a writable one is kept unchanged.

Mutants: drop the `Conclusive` call from `CurrentApprovers` (the §1 test must fail), close the gate
on inconclusive, and send the notice with the challenge's ref.

## 9. Order and the question for the person

1. **Step 1, now**: §2–§6 (bus, CLI, display, reviewer guidance), its own PR. This fixes §1.
2. **Step 2, now**: §7.4 `run --test-broker`, its own PR. It helps every agent today, and inside a
   sandbox it is the only way a test broker survives long enough (§7.3).
3. **Step 3**: part 1 of codex-sandbox-network, once (b) ships, with §7.3's clone and
   `--test-broker` in reviewer-codex's role text. This is point (3).

**Q1. Build `run --test-broker` now (step 2), for every agent?**

- **A (proposed):** yes. It is small and helps every agent at once. Reviewer-codex's sandbox can use
  it only once part 1 ships.
- **B:** only with part 1, as part of step 3.

The rest needs no decision of the person's: the order (b) before part 1 is already theirs.

## 10. Not covered

- **Lifting (b)'s hold**, or opening only the socket on Linux. Codex 0.169 cannot do the second
  (§7.1).
- **A dispatcher notice on an inconclusive verdict.** The open gate and the reply to master carry
  it. The health check `bus-refused` (codex-sandbox-network §4) already warns when a sandbox
  refuses the broker.
- **Re-recording verdicts already in the ledger.** The ledger is append-only; the four
  "unfinished" rejects of §1 stay as they are.
