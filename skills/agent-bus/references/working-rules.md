# Running tests, the shared tree, the budget and hand-offs: the detail

Moved unchanged from [SKILL.md](../SKILL.md), which keeps each rule in short form.

## Running tests: caps and kills

- `agentbus run --cap` comes first on the line (no `-p` before it); every word after `--` is the
  command's own. The defaults are the person's (`limits.command_memory`, by default `auto`, from
  the machine's size, and `limits.command_time`, 30m); `--mem`, `--time` and `--cpu` only narrow them.
  A larger value is refused, but for `--mem` under `auto`: it is lowered, with one line on stderr.
- At most `limits.command_slots` runs go at once on the machine, every project and `agentbus check`
  counted (`auto`: one for each 4 cores and 4 GiB, at least 1). One more prints `waiting for a slot`, waits
  `limits.command_wait` (10m), then exits 75 with `not run`: no test ran, so report no result from it.
  (`agentbus check` exits 1 there, as for any check that is no pass, and says `no check run`.)
  The time cap starts once the slot is held. A run started inside a run takes no slot. If your client
  stops a command before the wait and the run can end, start it in the background.
- A gated role's Stop waits 30 seconds for a slot. Without one, no check runs and no try is counted, but
  `request done` refuses until `agentbus check` passes.
- Killed at a cap: exit 137 and one line, `killed at time cap 30m0s`, or `killed by signal 9 (memory cap
  not proven)`. Under a holder the memory cap is `RLIMIT_AS`: an allocation fails instead of a kill,
  with the command's own status and no line. A mutant that loops or eats memory is killed this way:
  count it as killed.
- `-race` exceeds `RLIMIT_AS`: ask the person, who alone can set `limits.command_memory = "off"`.

## Shared working tree

The team usually shares ONE physical checkout. Read-only git (`log`, `diff`, `show`,
`status`) is always safe; anything that moves HEAD or rewrites the tree is a coordination
act, because the same files are on every peer's screen:

- **Never `git checkout`/`git switch` on your own** — it yanks the tree from under the peer
  whose branch is currently checked out (typically mid-review). Branch switching is master's
  call, announced on the bus.
- **Work on a branch named `<role>/<task-slug>`**, created when master hands you the tree.
- **Never leave uncommitted changes behind.** Before you hold, hand off, or go idle: commit,
  or `git stash push -m "<role>: <task>"`. Loose changes ride along on the next checkout and
  silently land in someone else's review.
- **Pop only your own stash** (match the `<role>:` tag), and only once your branch is the
  one checked out. The full dance is: stash → wait for the current branch to merge → your
  branch checked out → pop.
- **A tracked file has exactly one writer at a time.** The one-task-in-flight rule is what
  makes that true — don't edit outside your dispatched task.

## The session budget

Agents on the same provider/account share its subscription window. Mixed teams
may use different accounts; consult the budget for your own provider before a large
task (broad survey, subagents, long plan):
```bash
agentbus budget     # account session/weekly % per provider, with reset times
```
- **< 75%** — work normally.
- **≥ 75%** — economy mode: small steps, no exploratory sweeps, finish what's in flight.
- **≥ 90%** — hold: commit or stash, report, go idle until the reset.
Missing provider usage is unavailable, not zero. Do not infer your budget from
another provider’s row. The numbers are as fresh as the sentinel's last `agentbus refresh`; if they look stale, say
so on the bus instead of finding out by hitting the wall mid-task.

## Hand-off after a context warning

`report` prints the entry id; `handoff` refuses another agent's report and any caller that is not
your verified client in its current session. The declaration is your idle: it writes your `idle`
status in the same step, so no separate `status` is needed (one written before it no longer counts
against the `/clear`). The record is what lets a fresh session (after `/clear`) resume from that
report. Any report or any status other than `idle` you write after it deletes it (busmon's
`handoff` flag goes), and so does a change of session or process. So declare it last and do not
start new work after it. `agentbus handoff` lists every record, pending or void. If the stall
guard wakes you because your hand-off is not cleared, run exactly the command it gives you.
