# The question of a merge, in a window that says what is merged (merge-box)

Status: for review. Task `merge-box-spec`. Base read: `b1b14c42a` (dev), and `coder/chat-simple-4` at `a8d83d314`, which landed since as #1484 with the same `cmd/busmon`; this branch is on `99c332637`.
The brief and its mock-up, by Timon, approved by the person (1798808799114-0): `BRIEF.md`, `merge.js`, `captures/` in
`/home/sysnet/.timon/workspace/home/busmon-maquette/merge/`. The mock-up is the look; this text is the rule where they differ (§9).
It changes what `m` opens (`merge_keys.go`, `merge_y.go`). What a yes is, who checks it and what master does with it do not change.

## 1. The short version

Today the box says "Merge PR 1480" twice, and nothing of the change. The new one says what is merged, who approved it, how big it is, and in orange only what is
not ordinary: a yes already given, a merge that adds nothing, a change of the project's own checks, a CI that was not read.
It has a third button, `Read the code`. Every guard of the yes stays, and the typed word gets those it lacks.

Three PRs: two facts in the merge queue, the window, then the same facts on the chat's card.

## 2. What is true today

| Needed | Found |
|---|---|
| The title, the approvers and their time, the guardrail paths, why the CI was not read, same-model | On the row (`bus.MergeItem`), not in the box |
| The base | `MergeQueueRecord.Base`. The chat's card reads it already (`cardMergeFor`) |
| A yes given and not merged | `mergeYeses.of`: `yesBack`, `yesEnded`. The Board's card says it, the box does not |
| The size; "adds nothing" | **Nowhere.** §3 |
| What a mergeable row can carry as a reason | Two kinds: the CI not read, and `check.sh never ran on this head`. Every other reason blocks `m` (`Readiness`, `mergequeue/readiness.go`) |
| "Drawn now" | `mergeDrawn` reads one line of question and two buttons from the cells |
| Enter on the typed word | `mergeWordSent` compares the word and sends. It does not read the screen, tell a paste or a held key, nor start the 700 ms |
| A queue that is no longer read | The chat's card refuses a yes then (`mergeQueueOld`, `cs4`). The box does not |
| A click in the typed word's box | Ignored (`mergeClick`) |
| What is behind a modal box | `drawModalBox` already greys it |

## 3. Two facts in the queue (`mb1`)

Both are found by the dispatcher's conflict check (`CheckConflicts`, `mergequeue/conflict.go`), in its isolated repository, with no attribute, hook or driver of the project, and stored on the row (`Judged.Apply`).
Both are additive: an older busmon ignores them, and a row without them says nothing of them.

| Field of `bus.MergeItem` | What it is |
|---|---|
| `adds_nothing`, true or absent | git merged the head cleanly in this pass, and the tree it returned is the tree of the base's tip |
| `size`, `{"files":N,"added":N,"deleted":N,"test_data":N}` or absent | What the head changes since its merge base with the base's tip: the same range as the guardrail paths (`changedPaths`) |

- **`adds_nothing`** compares the first line of `git merge-tree --write-tree`, which the check already runs and drops, with `git rev-parse <tip>^{tree}`. Probed on git 2.98.0, in a throwaway repository: a branch whose commit the base has under another id, and a
  branch with an empty commit, both return the base's own tree; a branch that adds one file more, or removes one, does not. On a conflict (exit 1) git prints a tree too: it is never compared.
- **`size`** comes from `git diff-tree -r --no-renames --numstat -z <merge base> <head>`. With `-z` each path is one record, `added<TAB>deleted<TAB>path<NUL>`, never quoted; a binary file has `-` for both counts: it is a file, with no lines.
  A path with a folder named `testdata` is counted in `test_data` and nowhere else. A rename is two files, as in the guardrail paths.
- **A read that fails leaves the field out**, never a zero: git failed or timed out, or a record that does not parse. It changes no verdict: neither field is read by `Readiness`, by `review.Classify` nor by `merge approved`.
- **The sizes are read last**, once every candidate of the pass is judged, in the time that is left: a candidate the pass does not reach is not checked, and `m` is refused on it. So a slow size costs a size, never a merge.
- `adds_nothing` is true of the base's tip the pass read. A base that moves back in the next five minutes makes it false until the next pass. It decides which button is selected and nothing else, so the worst case is one more key.

## 4. The window (`mb2`)

```
╭─ Merge PR #1460 into dev? ──────────────────────────── 3 wait for you ─╮
│                                                                        │
│  busmon: a declared wait with no ask is not a decision for the         │
│  person                                                                │
│  false-waiting · coder · commit 0e22e4fe1998                           │
│                                                                        │
│  ✓  approved by reviewer-codex and foureyes, 19m ago                   │
│     60 files  +378 −260  and 456 test data files                       │
│  !  You said yes at 19:29, and it is not merged yet.                   │
│                                                                        │
│  [ Merge ]  [ Read the code ]  [ Cancel ]                              │
│                                                                        │
╰────────────────────────────────────────────────────────────────────────╯
 Enter merge   ← → choose   F read the code   Esc cancel
```

### 4.1 What it says, from top to bottom

| Row | From | When it is not known |
|---|---|---|
| The question, on the border: `Merge PR #n into <base>?` | the row, the record's base | no base: `Merge PR #n?` |
| `3 wait for you`, at the right of the border, when more than one does | the rows that are mergeable and whose yes is not with master | |
| The title, two lines at most, the second cut with `…` | the row. A last ` (<task>)` that repeats the task is left out | no row |
| `<task> · <author> · commit <12 characters>` | the task's card the Board joins this head to, and its owner | the commit alone: a PR with a card of its own names no task. It is never cut; the two others are |
| `✓  approved by A and B, 19m ago` | `Approvers`, `ApprovedAt` | no row. Too long for one line: without its age, then `approved by 3 reviewers` |
| `60 files  +378 −260  and 456 test data files` | `size` (§3). `1 file`. No second part when it is 0. Test data alone: `456 test data files`, with no zeros before it | no row |
| The warnings, in orange, one each, two lines at most | §4.2 | |
| The buttons | §4.3 | |

Every text that comes from outside (title, branch, names, paths, reasons) goes through `Preview`, as today. None can write on the border.

### 4.2 The warnings

In this order. Each says one thing that is not ordinary; with none, the window has no orange.

| When | It says |
|---|---|
| `adds_nothing` | `It adds nothing: dev has all of it already.` With no base known: `the base has all of it already` |
| `yesBack` at this head | `You said yes at 19:29, and it is not merged yet.` |
| `yesEnded` at this head | `Your yes of 19:29 has ended.` |
| A guardrail change | `It changes 3 of the project's own checks, in tests/acceptance/busmon and 2 more folders.` One: `It changes one of …`. At the root: `in the top folder`. The count holds the row's own `+N`; its folders are not known, so it then ends with `and more` |
| The paths were not classified | `Its files could not be read: it is treated as a change of the project's own checks.` |
| Each of the row's `Reasons` | its words, as they are: `CI not read: checks pending`, `check.sh never ran on this head` |
| `SameModel` | `same-model review` |

A yes of an older head is no warning: the record is of a PR at a head. A yes that is with master opens no window, as today (`yesRefusal`).

### 4.3 The buttons and the keys

`[ Merge ]`, `[ Read the code ]`, `[ Cancel ]`. On a guardrail change, `Type the word guardrail to merge.` is on the row above, and its field is in the place of `Merge`. The pills are today's; `uxR2` restyles them with the rest.

- **Selected as it opens: Merge, or the field.** `Cancel` when it adds nothing, on both forms: there is nothing to say yes to. `y` still merges an ordinary one.
- **`Read the code`** opens busmon's merge page, until the page of the code exists (`code-of-card-spec`). Esc there comes back to the question, opened anew: its checks are made again, and what was typed is gone. After a yes, or once another page or view is opened, Esc is the page's own again.
  The window opened from that page has no such button: it is under it.

| Key | Ordinary | The field is selected | Guardrail, another button is selected | Today in the box |
|---|---|---|---|---|
| `←` `→` | choose; they stop at the ends | the same | the same | the same on an ordinary PR, nothing on a guardrail |
| `Enter` | presses the selected button | with the whole word: merges. Else the note | presses it | the same |
| `y` | merges | a letter | goes to the field, and is its letter, as any small letter | the same |
| `n` | cancels | a letter | goes to the field | the same |
| `F` | `Read the code` | a letter | `Read the code` | nothing. On the Board and a page, `F` opens the worktree (`keys.go:383`, `:516`) |
| `Esc`, and any key with Alt | cancels | cancels | cancels | the same |
| `m` | nothing | a letter | goes to the field | the same |

- **A click** presses a button, on both forms, and selects the field. Outside the window it cancels. Elsewhere in it, nothing.
- **The footer says what Enter does now**, then the other keys: `Enter merge`, `Enter read the code`, `Enter cancel`. On the field: `Enter merge` once the word is whole, and no Enter before. The border has no list of keys any more.
- **A note** (a paste, a word that is not whole, §5's refusals that keep the window open) is in the footer, in red, in place of the keys, until the next key.

### 4.4 Where it stands

- 72 columns, or the panel less 4. Opened from the Board: under its card when there is room down to the footer, else in the middle. From a page or the chat: in the middle.
- Behind it all is grey, but the card it is about.
- **On a low terminal** the blank rows leave first, from the bottom, then the size, then the title's second line, then the title. Never the question, the commit, who approved, a warning, the word's row or the buttons. When these do not fit, no yes counts (§5), and the footer says
  `make the terminal taller to answer`. Where busmon itself says `terminal too small`, it says only that.

### 4.5 After the yes

- The window closes, the card says `merging` as today, and on the Board **the selection goes to the card of the next PR that waits for a yes**: the next one in the Board's order, then from its start. With none, it stays. It opens only with its own `m`.
- The footer: `your yes for PR #1477 is with master: 2 more wait, m opens the next`; with none, what it says today. Off the Board, without `m opens the next`. When its record could not be marked, today's words stay whole.
- A yes that could not be written says so, and the selection does not come back: the card it was about waits again in its place.

## 5. When a yes counts

The guards of today's box, for the word as for a yes. What is new is in bold.

1. **One press.** Not a paste, marked by the terminal or not (`deferDelay`), nor a repeat of a held key, nor a key that came with an Esc. **The Enter that follows the word too:** one that comes within 50 ms of the word's last letter is a paste's, and the note says to press it alone. So is one that another key follows within 50 ms.
   A paste that the terminal marks writes nothing in the field, as today.
2. **The screen drawn now shows all that the yes is about:** the question on the border, the commit, **each warning, whole as it was laid out**, the word's row and the field with the word, and every button. Read from the cells, at the press and again when it acts.
3. The live queue has the PR at that head, mergeable, and no yes is with master.
4. **The queue is current:** the test of the chat's card, `mergeQueueOld`, which is that of `merge approved`. Else nothing is sent and the footer says when it was last read.
5. **The window follows its row.** The facts drawn are the live row's, at the same number and head. A row that becomes a guardrail change asks for the word from then on, never the other way, as today (`syncMergeBox`). **A warning that appears or changes while the window is open holds the yes for 500 ms**: the footer
   says `this changed: read it, then answer`. So no Enter on its way answers a line nobody has read. A warning that leaves holds nothing.
6. After a yes, **the word's too**, `y`, `e`, `s` and Enter are dropped for 700 ms.

Rules 3 and 4 close the window when they fail, and the footer says why, as today. Rules 1, 2 and 5 keep it open.

**Not covered:** a paste that the terminal does not mark and whose keys come more than 50 ms apart reads as typing. It is best effort, as today. The screen is what busmon drew, not what the terminal shows of it.

## 6. The chat's card (`mb3`)

- **The same facts in the same words**, from one function that both call: the title; `approved by A and B, 19m ago · commit <12>`; the size; each warning on its own row. They replace `at <head>`, `changes a guardrail` and the joined reasons of `cardMergeFor`.
- **Every warning is drawn, or the card takes no yes.** When a short card has no room for one, its first button is `Merge…`, which opens the window. `cs4` already holds this for the commit: in a narrow chat `commit` and its id may be on two rows, and only the id must be drawn.
- **A merge that adds nothing** has `Later` selected first, as the window has `Cancel`.
- §5's rule 5 is there already: a card that changes is another card, and waits its own 500 ms (`cardArm`). Its id takes the warnings in.
- **The context of a question.** An ask's card shows the first two lines of its `context`, cut with `…`, under the question. Every question with a context has a button `Details`, before `Later` and on its row, which opens the question's page, where the context is whole
  (`askpanel.go:166`). Today the card shows none of it, and the person answers without having seen that there is one. Digits and the option selected first do not change.

## 7. The PRs

| PR | Content | Files | Waits for |
|---|---|---|---|
| `mb1` | §3 | `mergequeue/conflict.go`, `bus/mergequeue.go` | nothing: it can be built now. `cs5` adds `files_url` to the same struct, in another place |
| `mb2` | §4, §5 | `merge_keys.go`, `merge_y.go`, `merge_box.go` (new: the facts and the layout), `confirm_dialog.go` (the grey but the card), `now_shell.go`, `tea_reader.go` (Esc back to the question), `keys.go`, F1's text | `cs5`, `mb1` (`cs4` has landed) |
| `mb3` | §6 | `chat_card.go`, `merge_box.go` | `mb2` |

- `mb2` can be reviewed without `mb1`'s dispatcher running: a row without the two fields has no row for them.
- Each brings its operator note and adds its name to `acceptance-landed`. `mergeDialogRect`, `mergeAbove` and `mergeButtons` go, replaced by one layout that the drawing, the click and the "drawn now" test all read.
- Then the drain line (`dl2`, `dl3`), as master ordered (1798808806343-0). `keys.go` and the help text are the only files they share.

## 8. Acceptance tests

Written by the architect on this branch, merged before any of the three PRs starts. Steps `mb1`, `mb2`, `mb3`, all in `tests/acceptance/busmon`.

- **`mb1`** calls `CheckConflicts` and `Judged.Apply`, the entry the dispatcher uses, on a real repository, and reads the row's JSON.
- **`mb2` and `mb3`** run busmon in a terminal, on a broker of their own. They write the queue as the dispatcher does, with the two facts as JSON, so they need neither `mb1` nor a dispatcher.
- **Landed tests that change**, each by asking whether the step is in force: `mergeQuestion` (`dr_merge_card_test.go`), which now also matches the border; `Type guardrail` (`merge_y_test.go`, `cs4_test.go`); `changes a guardrail`
  (`cs4_test.go`); `→` from Merge to Cancel, which passes by `Read the code` (`merge_enter_test.go`).
  In `TestDrF2TheYesMovesTheCard`, `m` right after the yes asks about the next PR (§4.5), never the same one, and the word and its Enter are two writes (§5, rule 1). The first ones were found by `grep -rn "mergeQuestion\|Type guardrail\|changes a guardrail\|\[ Cancel \]\|KeyRight" tests/acceptance/busmon`, at the base; the last two by running the landed tests on the prototype.

Each line is a wrong build that breaks one sentence alone. Each was made from a throwaway prototype, and its test failed for that reason.

| Sentence | Wrong build | Test |
|---|---|---|
| §3 `adds_nothing` is the two trees being one | never set | `TestMb1TheTwoFacts` |
| | set for a head that only removes a file | same |
| | set on a conflict | same |
| §3 `size` is since the merge base | since the base's tip | same |
| | without `-z`: git quotes a path | same |
| | renames followed | same |
| §3 a folder named `testdata`, counted apart | `testdata` anywhere in the path | same |
| | counted as a file too | same |
| §4.1 `3 wait for you`, when more than one does | never; for one alone | `TestMb2WhatItSays` (2 builds) |
| §4.1 the title, two lines | three | same |
| §4.1 a fact not known has no row | a size of 0 | same |
| §4.1 the title does not repeat the task | it does | `TestMb2TheTaskOfIt` |
| §4.1 the author | left out | same |
| §4.2 each warning, in orange | one left out (adds nothing, yes back, yes ended, not classified, reasons, same-model) | `TestMb2TheWarnings` (6) |
| | `+N` not counted; one folder too many; not orange | same (3) |
| | the top folder named `.` | same |
| §4.3 Cancel first when it adds nothing | Merge first; the field first with the word asked | `TestMb2WhatIsSelected`, `TestMb2TheField` |
| §4.3 the arrows stop at the ends | they go round | `TestMb2WhatIsSelected` |
| §4.3 the footer says what Enter does | it does not follow; it names Enter before the word is whole | same, `TestMb2TheField` |
| §4.3 a letter goes to the field | lost on another button | `TestMb2TheField` |
| §4.3 Esc comes back from the code | it ends on the Board | `TestMb2ReadTheCode` |
| §4.3 no such button from the page | there is | same |
| §4.3 `F`, and a click on it | each does nothing | same (2) |
| §4.3 a click, with the word asked too | ignored; anywhere closes | `TestMb2AClickWithTheWordAsked` (2) |
| §4.4 under its card | in the middle | `TestMb2WhereItStands` |
| §4.4 grey, but the card | the card too; nothing | same (2) |
| §4.4 what leaves first | the size before the blank rows; a warning | `TestMb2OnALowTerminal` (2) |
| §4.4 the footer says why | it does not | same |
| §4.5 the next card is selected | it stays; one whose yes is with master | `TestMb2TheNextOne` (2) |
| §4.5 what is left is said | today's words | same |
| §5.1 the word's Enter | taken from a paste; taken when a key follows it at once | `TestMb2TheWordIsGuarded` (2) |
| §5.2 drawn now | for no form; for all but the word | `TestMb2OnALowTerminal`, `TestMb2TheWordIsGuarded` |
| §5.4 the queue is current | not asked | `TestMb2AQueueThatIsOld` |
| §5.5 follows its row | it does not | `TestMb2AWarningThatComesHoldsTheYes` |
| §5.5 a new warning holds the yes, one that leaves does not | nothing holds; both hold; only one more warning holds, not another in its place | same (3) |
| §5.5 the word, from then on | taken back | `TestMb2TheWordIsAskedFromThenOn` |
| §5.6 the 700 ms after the word | nothing dropped | `TestMb2TheWordIsGuarded` |
| §4.1 a text from outside makes no row of its own | a reason's line break starts one | `TestMb2HostileTexts` |
| §6 the same facts | a warning in other words; no size | `TestMb3TheSameFacts` (2) |
| §6 `Later` first when it adds nothing | Merge first | `TestMb3AddsNothing` |
| §6 every warning, or the window | the short card merges; it says `Merge…` and merges | `TestMb3EveryWarningOrTheWindow` (2) |
| §6 a new warning is another card | the same card | `TestMb3AWarningThatComes` |
| §6 two lines of context, cut with `…` | three; no `…` | `TestMb3TheContextOfAQuestion` (2) |
| §6 `Details` | it answers; it is there with no context | same (2) |

**Not tested from outside**, so the coder's unit tests hold them:

- §3, "a read that fails leaves the field out": git that fails or times out between two calls, a numstat record that does not parse. From outside, a head with no common ancestor stops at the merge, before the size is read.
- §3, the sizes read last. §4.1, a change of test data alone. §4.2, adds nothing with no base known.
- §4.1, which of the three forms of "approved by" a narrow window takes; two approvers of the same name.
- §5, rule 1's repeat that the terminal reports as one, and the exact 50 ms and 700 ms: they need a clock that the test moves, as `merge_y_test.go` in `cmd/busmon` has today.
- §5, a warning that changes during the 50 ms of a yes that waits: the yes is dropped.
- §4.3, `n`, `m` and a key with Alt in the new window: the landed tests of `mergeY` press them on an ordinary PR, none with the word asked. Esc on the page once another page was opened.
- §4.3, the note is red, and goes with the next key. §4.4, the window opened from a page or the chat is in the middle.
- §4.5, a yes that could not be written; the footer off the Board.

## 9. Where this differs from the mock-up

- It says `test data files`, not `reference screens`: what is counted is a folder named `testdata`, whatever is in it.
- A merge that adds nothing still says that it changes the project's own checks, since the word is still asked.
- The question opened from the merge page has no `Read the code`: it would open the page it is over.
- The notes are on the last row, in place of the keys, not in the window: a note that came would move the buttons.
- The buttons keep the look `[ Merge ]` until `uxR2`.

Nothing is open for the person.
