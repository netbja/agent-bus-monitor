# The code of a card, and a card in progress that shows the work (code-of-card)

Status: for review, with its acceptance tests. The person's three answers (ask 1798879571254-0) are in §4.1 and §4.2. Task `code-of-card-spec`. Base read: `c42c06157` (dev).
Two briefs by Timon, from the person's requests of 31 December and 1 January: `code/BRIEF.md` and `encours/BRIEF.md` in
Timon's workspace under `busmon-maquette/`. Their mock-ups are the look; this text is the rule where they differ (§9).
It keeps the person's answers of 22 December on reading changes in busmon: branch `architect/diff-view-review`,
`docs/superpowers/specs/2026-12-08-busmon-future-design.md` §7.6 to §7.8, called "the December design" below.

## 1. The short version

- A card in progress has eight steps in their real order. Four of them fill while the agent codes, from git. A mark moves only while the agent works on that card.
- The violet bar, its percentage and its end time go, on the Board, in the inspector and on the Plan tab.
- Each card that has code has a sign with its number of files. `F` opens a full page with the files and their changes, merged or not. It never opens an empty window.

Four PRs, in this order, after `uxR7`: `cc1` the steps, `cc2` the sign and the page, `cc3` reading at ease, `cc4` the merge and the editor.
`cc1` needs `uxR3` (the agents' moving mark). `cc4` needs `mb2` (the question's window).

## 2. What is true today

| Needed | Found |
|---|---|
| The branch of a card in progress | `work_branch`, read by the steps since #1483 (`board_progress.go:61`). Not by `F`: `worktreeWant` reads the entry's branch and the review's (`worktree_overlay.go`) |
| Code and commits while the agent codes | Nowhere on the Board. "commits" is `r.Commit`, written by `request review` and `request done` |
| `accepted_at` | Written by the **first** accept only (`bus/requestrules.go`, `accept`). A resume changes `updated` |
| What a merge records | `merged` and `closed_on_merge`: the **branch's** head, the base, sometimes the PR. Never the squashed commit. `delivered`: the PR, its head, its branch, its base |
| The squashed commit | In git: on the base's first-parent line, its title ends with `(#<PR>)`. Found in 25 ms for #1437 and #1490, and in 26 ms for a number that is not there |
| A branch's fork point after a squash | Still right: the head is no ancestor of the base. After a merge commit or a fast-forward, `merge-base` **is** the head, and the difference is empty |
| The guarded git reader | `worktree_git.go`: no `GIT_*`, no prompt, no hook, no filter, no external diff, no fetch, bounded in time and size. It reads a worktree only |
| Cost on this machine | 171 branches in 3 ms, 206 worktrees in 26 ms, a card's counts in 33 ms from its worktree and 6 ms from two commits, its status in 10 ms |
| An agent at work | `pulsing` (`agents.go:670`): declared working, and its terminal seen busy less than 60 s ago |
| The card an agent works on | No such fact |
| What the person opened | `busmonCache` (`localcache.go`), kept on this host for each project |

## 3. One reader for both (`cc1`, completed by `cc2`)

One module in `cmd/busmon`, beside `worktree_git.go` and behind its guards. It is asked for a card's code and returns one of three answers:
**the code** (where it is, its two ends, its files with their counts), **none** with one sentence, or **not known** with one sentence. No caller sees git.

**It never writes in the repository, its index included**: an agent commits there at the same time, and git takes the index's lock to write it. Today's guards do not hold this.
`GIT_OPTIONAL_LOCKS=0` stops `git status`, and not `git diff`, which still writes the index when one of the files it is asked about was only touched (git 2.98.0, tried on a scratch repository). `cc1` adds `-c diff.autoRefreshIndex=false` to `wtGitFlags`, which stops it.

### 3.1 Where the code is

The first line that applies. "Branch" is `work_branch`, else the review's, else the entry's, else the local branch `<owner>/<task>`, else the branch of a worktree named after the task.

| The card | Its code |
|---|---|
| Accepted or blocked, its branch in a worktree here | From the merge base to the worktree, files not committed included |
| Accepted or blocked, its branch here with no worktree | From the merge base to the branch |
| Accepted or blocked, no branch found, and a commit recorded | That commit, as the next lines |
| Any other, with a PR whose commit is on the base's line | That commit against its parent: "PR #1437, merged into dev on 30 Dec 21:49" |
| Any other, with a head recorded | From the merge base to that head |
| Any other, its branch here | From the merge base to the branch |
| Nothing of these | None: "no code yet: no branch and no commit to read" |

- **The PR** is the first known of `merged.pr`, `closed_on_merge.pr`, `delivered.pr` and the merge queue's row of this branch. **The head** is the queue row's, else `merged.head` or `closed_on_merge.head`,
  else `delivered.head` when its branch is the review's, else `commit`. A delivery can carry a later head than the review: `chat-simple-5` has `d53f0ce7e` and delivered `33f39c777`.
- **The commit of a PR** is a commit of `origin/<base>`'s first-parent line whose title **ends** with `(#<PR>)`; the newest if there are several. `--grep` finds candidates, the end of the title decides:
  a revert's title can name another PR in its middle.
- **A head already in the base** (a merge commit, a fast-forward): the merge base is taken with `review_base`. If that gives nothing either: none, "its commits are in dev, and the bus does not say where they start".
- **"Not merged" is never said** because a head is no ancestor of the base. Without a PR's commit or a merge record, the line says the branch or the commit, and the number of commits, nothing more.
- **A commit that is not here**: not known, "this head is not on this machine: git fetch origin, then F again". No checkout here: not known, with today's sentence. busmon fetches nothing.
- Branch names, heads and PR numbers come from the bus, which agents write: a branch is read as `refs/heads/<name>` after `wtBaseName`, a head only when `ValidCommitID` holds, and none can be an option.

### 3.2 What is counted

- The files between the two ends, with their lines, as `git diff --numstat --no-renames`. A file under a folder named `testdata` is not counted; the page tells how many there are.
- In a worktree, a file git does not follow yet counts as a file and adds no line (`--untracked-files=all`, git's ignored files left out).
- So the counts equal `git diff --shortstat` without `testdata`, plus those new files.
- **Commits**: those from the merge base to the branch.
- **Last written**: the newest of the changed files' times, read with `Lstat`, a link never followed.

### 3.3 When it reads

- Never while drawing. One read at a time, in a command, each bounded as today.
- Every 10 seconds, only while the Board is shown: the branches' tips in one call, then the cards **in progress**.
- Another card is read once for its ends, when its row is on the screen or it is selected. It is read again when a tip, a head or a PR changes. Done cards that are not drawn are never read.
- Until the first answer a card has no sign and its git steps are `?`. A read that fails after a good one keeps the good one for 60 seconds, then says not known.

## 4. A card in progress (`cc1`)

### 4.1 The eight steps

Each has its fact and its time. They replace today's list and its order.

| Group | Step | Done when | It says |
|---|---|---|---|
| In progress | `accepted` | the request is accepted | its time |
| | `branch` | a branch is known (§3.1) | the branch. Its time: none |
| | `code` | the review is asked | `50 files +1761 −2566`, and when a file was last written |
| | `commits` | at least one commit | their number, and the last one's time |
| Review | `review` | as today (`reviewSteps`) | who reads it, and since when |
| | `approved` | as today | `by foureyes`, and when |
| Merge | `PR` | the PR is open | `#1478`, `CI red` in red when it is |
| | `merged` | a merge record, or the PR's commit in the base | `into dev`, and when |

- `·` no fact, `?` the source is silent, `✓` done. On a machine without the code, `code` and `commits` are `?`, never a zero. A commit on the bus still makes `commits` done, with no number.
- **CI is no step.** Green says `CI green`, red `CI red`, not read says nothing.
- **`code` is done when the review is asked** (the request is in review or done, or a reviewer was asked), not at the first file: until then it is the step under way. Its fact is shown from the first file.
- **The step under way** is the first that is not done of `accepted`, `branch`, `code`, `review`, `approved`, `PR`, `merged`. `commits` goes along with `code` and is never the one.
- **It does not go back in a round.** A step seen done, and a share seen reached, stay while busmon runs; `code` says `no change now` if the files went back. A round ends when a step's merge sends the request back to its agent (`merged_steps` grows), and when a request the merge closed is reopened (`reopened.at` changes, `bus/reopen.go`). Another request under the same name (another `id`, once the first is dropped from the board) has its own. Code read before a round began is not counted in it: the card says `?` until its next read.

**The bar** is eight cells: one `▰` for each step done, in today's shades, then one cell for the step under way, then `▱`. The person asked that it count the step under way (ask 1798879571254-0, question 3).
How far that step is, is an **estimate**, from what has happened and never from the time: the time was measured and is wrong (the brief, "Why, measured", 2).

| The step under way | A quarter `▎` | Half `▌` | Three quarters `▊` |
|---|---|---|---|
| `branch`, `review`, `PR` | | | |
| `code` | a file changed | one commit, or a commit whose number is not known here | two commits or more |
| `approved` | a reviewer asked about it is at work (`pulsing`) | one approval of the two it needs | |
| `merged` | the PR is open | its CI is green | the person's yes is given |

- Nothing of its row has happened: the cell is `▱`. The furthest one that happened decides.
- **It shows as an estimate**: its cell is in the muted colour, never in a step's green, and its shape is not a step's. So it is told apart with no colour too. In ASCII it is `=`, beside `#` and `-`.
- **The inspector says it in words**, under its bar: `3 of 8 steps done, code about half (estimate)`. Without a share: `3 of 8 steps done`. Its bar is the same eight, as thin marks, the mark under way filled by the same share in the muted colour.
- The cells never move with the time alone.

### 4.2 The mark

After the bar on the card, and on the step under way in the inspector. The first line that applies:

| The state | The mark | The inspector says |
|---|---|---|
| The card waits for the person | today's `◆` and its word, no mark | today's words |
| Its agent works on another card | `○` | `coder works on <that card's name>` |
| `pulsing`, and the dispatcher runs | the Agents list's moving mark (`uxR3`) | `coder is at work on it` |
| Held, off or not measured (`standingOf`) | the Agents list's mark | the reason the list gives |
| Something in the background | a still `●` | `coder works in the background` |
| Nothing moved for 20 minutes | `!`, amber, bold | `Nothing has moved for 33m. w asks coder.` |
| Anything else | the Agents list's mark, still | `coder is free` or `coder says it is working` |

- **The card it works on** is, of its accepted cards, the one the bus changed last (`updated`). It is a guess, since no agent declares it, and the person chose it (question 1). With one card there is nothing to guess.
- **"Nothing moved"**, for 20 minutes and never on a busy agent's second card (question 2), compares now with the newest of: the last file written, the last commit, the accept, and the end of the agent's last turn (`obsSince`). It needs the code to be known and the agent to be observed: otherwise it is not said.
- Nothing else on the card changes with the time alone. With `display.animations` off, no colour or a stopped bus, the mark stands still.

### 4.3 The card's second line

`coder · ▰▰▰▊▱▱▱▱ ● coding        󰈮 50`

What leaves first when there is no room: the word, then the owner, then the bar with its mark. A word is whole or not there. A quiet card says `! quiet 33m` before its owner, and keeps it when its bar goes.
The sign (from `cc2`), `⚠`, and `◆` with its word are never cut. When these three do not fit together, `◆` loses its word.
The word is `coding` once a file changed, else `starting`.

### 4.4 The inspector

From top to bottom, for a card in progress, in review or to merge:
the name and its age; the title, three lines at most; the bar; the three groups, the one under way in strong; the mark's sentence; `What to do` with today's keys; `master asked coder at 10:37`.
Then today's plan task, group and release, and the exchange, as the room allows.

- The lines `Owner`, `Requested by`, `Started` and `Age`, the line `accepted … ago` and the violet line go: each of their facts is said once above.
- A blocked card keeps `What blocks` first. A card of the Queue, and one with no request, keep today's lines.
- On a narrow inspector, the time goes before the fact, and `50 files +1761 −2566` becomes `50, +1761 −2566`, then `+1761 −2566`.

### 4.5 What goes

`progressLine`, `planProgressLine`, `ownerPaces` and what only they use. No percentage of time and no `ends ~` is left on the Board, in the drawer or on the Plan tab: the person agreed to both on 1 January.
The PR greps their names in the whole repository, and edits `docs/operator-notes.d/r3-pr5-progress.md`.

## 5. The sign and the page (`cc2`)

### 5.1 The sign

- At the right of the card's second line, in every column: `󰈮 50` (U+F022E) when `display.icons` is `nerd`, else `±50`.
- A card whose code is none or not known has no sign.
- **Blue and bold** until the person has opened this commit, then muted. A new commit makes it blue again; a file that changes with no commit does not.
  What was opened is kept in `busmonCache`, as the task and the commit, the newest 500.
- A click on it opens the page. A click beside it selects the card, as today.

### 5.2 The selected card's line

`PR #1437, merged into dev on 30 Dec 21:49 · 4 files +1255 −0`, or `branch coder/merge-enter, 4 commits · 12 files +413 −105`, after the state where `selectedLine` is drawn (the chat in the inspector's place, or a narrow screen), and in the inspector in place of the `code` step's fact when the code is a merged PR's.
The footer and `What to do` name `F read the code` only when there is code.

### 5.3 `F`

On a Board card and on a task's, a request's or a plan task's page. On the Plan tab `F` stays the groups' key (`keys.go:373`).

- There is code: the page opens, over the whole screen. Today's overlay goes, and what it said of the worktree is in the page's head.
- None, or not known: nothing opens, and the line at the bottom gives the sentence of §3.1.
- The code is not read yet: the line says `reading…`, and the page opens when the answer comes, unless another key was pressed or another card selected since.

### 5.4 The page

```
 The question of a merge, in a window                                     Esc close
 coder · branch coder/merge-enter, 4 commits · 12 files +413 −105
 worktree .worktrees/merge-enter, 2 behind origin/dev · 3 files not committed

 Code 5                          │ cmd/busmon/merge_y.go                     7 changes
▌ merge_y.go          +120 −31   │ ··· line 88  func (m *Model) mergeKey
   merge_keys.go        +14 −2   │    88    case k.Code == keyEnter:
                                 │    89 −    return nil
 Tests 6                         │    89 +    return m.mergeSure()
   merge_enter_test.go  +201     │
                                 │
 ▸ 31 test pictures, folded      │
```

- **At left**, in three groups with their counts: Code, Tests (`_test.go`, or under `tests/`), Documents (`.md`). In a group, the biggest change first, then by name. Files under `testdata` are one folded line; Enter on it lists them.
- **At right**, the selected file's changes at once: line numbers, a green or a red background, the changed words stronger (the December design's rule and its limits), no colour of the language yet.
- **Under 100 columns**, one side at a time: the files, then the changes with Enter, and Esc comes back.
- The third line is there only with a worktree here. For a card in review it says `the worktree has moved since: 2 commits after this head, 3 files not committed`, and the page still shows the head.
- A file git does not follow: `new, not in git yet`, and no content, as today. A binary file: `binary, not shown`. A difference over 5 000 lines or 4 MiB is cut, and says so.
- Every path and line goes through `Preview` or `DetailText`: agents write them.
- **What is shown does not move under the reader.** The page keeps the two ends it opened on. When the code changed since, its second line ends with `changed since: F reads it again`.

| Key | Act |
|---|---|
| `↑` `↓`, `j` `k`, PgUp PgDn, Home End | the file, or the text when it has the focus |
| Enter, Tab | to the text; Tab comes back |
| `n` `N` | the next and the previous change, then the next file's first |
| `]` `[` | the next, the previous file |
| `y` | copies the path |
| `F` | reads again |
| Esc, `q` | back one step |

The page owns its keys, in its own table, as the December design says. None of them writes anything.

## 6. Reading at ease (`cc3`)

All of it is the December design's, kept as accepted:
- the colours of the language, by chroma, in the theme's own colours, with its limits (256 KiB, 300 ms a file, the lexer by the file's name);
- `d`: the whole file, its new lines marked; `d` again, its changes;
- `f`: search in the file;
- `s`: side by side from 160 columns.

**Every letter is at 4.5:1 at least** on its background, the changed words and the comments included, dark and light.
With `NO_COLOR`, `+` and `−` alone carry the change.

## 7. The merge and the editor (`cc4`)

- **On a card with a PR to merge**, the page shows the queue row's head: the commit the yes is bound to. Its guardrail files come first, in a group of that name.
- **`m`** closes the page and opens the question (`mb2`) for the head that was read. If the row has another head by then, or left the queue, no question opens and the line says why. The question's own guards are unchanged, and it sends nothing by being opened.
- **The question's `Read the code`** opens this page in place of busmon's merge page. Esc comes back to the question, opened anew, as the merge-box design says (§4.3 there). With no code to show, or not known, it opens the merge page as today: §5.3's "nothing opens" is for `F` on a card or a page, and here the person has left the question to read.
- **`e`** opens the file in the person's editor after one confirmation, with every rule of the December design's §7.6: a worktree here, no link followed, refused to an agent's busmon, and the two warnings.

## 8. Out of scope

- Why merged tasks stay in Review (§10).
- Writing, accepting or refusing a change in busmon. Code of another machine than this one.
- An agent's declared current card.

## 9. Where this differs from the briefs

| The brief | Here | Why |
|---|---|---|
| Nothing reads `work_branch` | It is read since #1483 | The separate fix landed |
| A merged commit comes from `merged` and `delivered.pr` | From the PR's number, in git | The bus has the branch's head, never the squashed commit |
| One source order for all | A card in progress reads its worktree first | After a review that asks for changes, the recorded head is the old one |
| A card quiet for 20 minutes | Only when its agent has no other card in hand | The second card of a busy agent is not forgotten, it waits |
| The mock-up says "4 commits, not merged" | "4 commits" | The brief's own rule: a squash cannot be told by ancestry |
| The first file fills `code` | It starts it, and the review ends it | The person wants the bar to count the step under way: `code` has to be one while the agent codes |
| The bar fills up to the last step done (today) | It counts the steps done | A PR opened before its approval must not draw three steps as done |

## 10. Found on the way, for master

`agentbus board drift` lists four merged tasks still in Review (`chat-simple-5`, `dev-scrub-red`, `drain-line-dl1`, `idea-add-help`). The dispatcher can close them by itself (`FencedRequestMerged`), and did not. This is the separate point of the brief, and not part of this spec.

Today's `F` overlay writes the index of the worktree it shows, by the `git diff` that lists its files, so a commit of its agent at that moment can fail on `index.lock`. `cc1` ends it, since the overlay's git has the same flags.

## Acceptance tests

Under `tests/acceptance/busmon`, gated `cc1` to `cc4` in `knownPRs`: `cc1_test.go` to `cc4_test.go`, and `cc_helpers_test.go`. Each runs busmon in a terminal, on a project with a repository of its own.
Landed tests that say the opposite, adapted behind `inForce(t, "cc1")`: `TestDrAInspectorByState` (a card in review starts with its steps too), `TestPR5EachStepFromItsOwnFact`, `TestPR5CIAndMergedFromTheirSources` (other steps, CI no step any more), `TestDrAProgressBarStandsStill` (a commit alone fills three cells).
`columnsDrawn` leaves out the frame's own list of the columns on a narrow screen, which it took for their headers.

Each sentence was proved on a throwaway prototype: the wrong build beside it, alone, makes its test fail.

| Sentence | Test | The wrong build |
|---|---|---|
| §3 the repository's programs are never run, its index never written | `TestCc1OnlyReads` | the guards of the environment left out; `diff.autoRefreshIndex` left as it is; the same for the git behind `F` alone |
| §3.1 the PR's commit: the title ends with its number | `TestCc2TheSign` | the number anywhere in the title |
| §3.1 the delivery's head before the review's | `TestCc2TheSign` | the delivery not read |
| §3.1 a head already in the base: `review_base` | `TestCc2TheSign` | `review_base` not read |
| §3.1 the branch named after the owner and the task | `TestCc2TheSign` | only the bus's branch |
| §3.1 no checkout here: no sign, and why | `TestCc2NoRepositoryHere` | the reason not said |
| §3.2 a new file counts, `testdata` does not | `TestCc1TheWorkFillsTheSteps` | new files left out; `testdata` counted |
| §4.1 `code` is done at the review, `commits` at the first | `TestCc1TheWorkFillsTheSteps` | `code` done at a commit |
| §4.1 `?` and never a zero with no code here; a commit on the bus counts | `TestCc1WithNoCodeHere` | a zero; `·` for `?`; the bus's commit not read |
| §4.1 the share of `code`, `approved`, `merged` | `TestCc1TheWorkFillsTheSteps`, `TestCc1TheBusFillsTheSteps` | two commits as one; one approval as none; a green CI as none |
| §4.1 CI red in red; three groups | `TestCc1TheBusFillsTheSteps` | red as plain text; a step in the wrong group |
| §4.1 a round never goes back, the next starts again | `TestCc1TheBarDoesNotGoBack` | the share follows the files; `merged_steps` not read |
| §4.1 a reopen starts a round, and so does another request of that name | `TestCc1AReopenStartsAgain`, `TestCc1TheSameNameAgain` | `reopened` not read; the name alone; the code read before |
| §4.1 closed with no merge record is `?` | `TestCc1Merged` | `·` |
| §4.2 each line of the mark's table, but the first | `TestCc1TheMark` | the second card at work; the oldest card the current one; held, background and declared not told apart; the mark still |
| §4.2 it stands still with no animation or no dispatcher | `TestCc1TheMarkStandsStill` | each of the two not read |
| §4.2 quiet: from the newest of four facts, all known; its mark amber and bold | `TestCc1Quiet` | each fact left out; 16 and 23 minutes; an agent not seen; a muted mark; one not bold |
| §4.2 not before 20 minutes, and from then on | `TestCc1QuietAtTwentyMinutes` | 5 seconds early; 10 seconds late |
| §4.3 the word leaves, then the owner | `TestCc1WhatLeavesFirst` | the owner first; the owner never there |
| §4.4, §4.5 each fact once | `TestCc1EachFactOnce` | the age given twice |
| §5.1 the sign's two looks; blue until this commit is opened | `TestCc2TheSign`, `TestCc2TheSignSaysWhatIsNew` | the looks swapped; a new commit not new; a file makes it new; not kept |
| §5.1 a click beside the sign selects | `TestCc2AClickOnTheSign` | it opens |
| §5.2, §5.3 `F` named only with code, and opening nothing without | `TestCc2WhereTheCodeIs` | always named; it opens |
| §5.4 the groups, the order, the changes, the words, the colours behind | `TestCc2ThePage` | tests by name only; by name alone; 30 lines around; no word marked; removed as added |
| §5.4 the keys | `TestCc2ThePageKeys` | `N` does nothing; `n` stops at the end; the arrows never scroll the text; a binary file with no words |
| §5.4 one side under 100 columns, Esc one step back | `TestCc2OneSideAtATime` | two sides at 99; Esc closes all |
| §5.4 nothing moves under the reader, and it says so | `TestCc2ThePageHoldsStill` | the text follows; not said |
| §5.4 a card in review shows its head, and says its worktree moved | `TestCc2TheWorktreeMoved` | the branch shown; not said |
| §6 the language's colours, their limit, 4.5:1 | `TestCc3Colours`, `TestCc3EveryLetterIsRead` | a comment as text; no limit; today's blue on white; today's grey on green |
| §6 `d`, `s`, `f`, and no colour | the other `TestCc3…` | removed lines in the whole file; side by side at 159; a search that stays, or moves with no match; no `−` |
| §7 the queue's head, its guardrail files first | `TestCc4TheQueuesHead` | the branch's head; no such group |
| §7 `m` for the head read only; back to the question | `TestCc4MAsks`, `TestCc4ReadTheCode` | another head asked about; Esc to the Board |
| §7 `Read the code` with no code to show: the merge page | `TestMb2ReadTheCode` | nothing opens |
| §7 the editor: asked once, its whole path, no link, not an agent's | `TestCc4TheEditor`, `TestCc4NoEditor` | `e` twice opens; a short path; a link, a folder that is one; an agent's busmon |

**Not tested**, for the reviewer of each PR to read in the code:
- §3.1: a head whose start the bus does not say; a worktree found by its folder's name. §3.3: no read while the Board is not shown, and the 60 seconds after a failed read.
- §4.1: three quarters of `merged` (the yes given); the cell in ASCII. §4.2: a card that waits for the person has `◆` and no mark.
- §4.3: the bar leaving a quiet card: no column busmon draws is that narrow. §4.4: what a narrow inspector shortens.
- §5.3: `reading…`, and `F` on a page. §5.4: a file git does not follow, the limits of 5 000 lines and 4 MiB, the folded test pictures opened.
- §3: that git's optional locks stay off. With `diff.autoRefreshIndex=false`, `TestCc1OnlyReads` passes with the locks on too: no command the reader runs writes the index then.
- §5.4: that each path and line goes through `Preview` or `DetailText`. `TestCc2HostileText` reads what reaches the terminal, and passes with either left out, because the grid cleans the text again. It proves the result, not the two calls.
- §6: the 300 ms limit. §7: the warning about approvals before the editor, and a read-only project.
