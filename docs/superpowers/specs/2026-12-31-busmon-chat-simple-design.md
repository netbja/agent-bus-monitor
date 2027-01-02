# busmon's chat, simpler to read: design

Status: **draft**, for review. The person answered §9 (ask `1798731100123-0`). Asked by the person (`1798729942743-0`, relayed by
timon), who approved the mock-up: "C'est parfait pour le chat, envoyer cet spec à master." Task `chat-simple-spec`.
Read on `origin/dev` at `c102edf95`. The mock-up is on the person's machine, not in the repository:
the folder `busmon-maquette/chat` of timon's workspace (`BRIEF.md`, `captures/both.png`, `chat.js`). What it
decides is written here, so a coder needs only this document.

It goes on from `2026-12-31-busmon-chat-ease-design.md` (**chat-ease**): `✕`, Esc Esc, `c`, the chevron and the mouse
selection stay. "Beside" and "over" have its meaning. The **card** is what waits for the person, above the input.

**Not here:** the false "waiting" (request `1798729979147-0`). This design relies on it: an agent that declares
`waiting` with no open ask is no item for the person.

## 1. The brief, checked against the code

| The brief says | The code |
|---|---|
| An open item has no row in the thread, so Ctrl+T shows nothing | True for a merge, a wait and any page item (`inboxRows`, `chat_inbox.go:336`). Two exceptions: a report in the thread is scrolled to (`inboxMsgKey`), and over the page a question's panel changes |
| Ctrl+R on a `wait` opens the agent's page, where nothing is decided | True (`inboxAct`, `nowPage`, then `openForYouPage` → `pushAgent`) |
| Reports are cut on one line under REPORT | True for a folded one (`chatReportRows`, `chat_report.go`): head and first line only, plus 5 rows of a long one |
| 500 ms without a click on a new question | True, for a question's panel only (`panelArm`, `chat_panel.go`) |
| Enter on an empty input does nothing | True while `input.enter_sends` is on, its default (`config/keys.go:198`). Off, Enter is a new line and Ctrl+S sends |

**Four things the brief does not say, which this design settles:**

1. **A report is read when it is unfolded** (the person's answer A, dev-review §Q1). With whole messages nothing is
   unfolded any more: §3.4, answer 1.
2. **"Read the changes" has nothing to open.** busmon has no view of a diff. A merge's page shows the PR, its
   approvals, what the reviewers checked and its link (`mergePage`, `mergequeue.go:102`), and busmon opens no browser: §4.7, answer 2.
3. **busmon does not remember its own merge yes as its own.** `keepSent` is called for the chat's messages alone
   (`chat.go:654`), so the person's own merge shows the `?` of an unverified sender. "✓ You approved" needs it: §3.3.
4. **Beside the page a question is answered in its card's window only** (`uxB3`, plan §4.3; `chatPanelQuestion`
   returns none when wide). The mock-up answers it in the chat: §4.5.

## 2. What it looks like

```
 master ▾                                                 ✕
                     ┌ the person's words, a block at the right ┐
 Whole words of master, as plain text, with **bold**, lists
 and code.

 · An update that asks nothing, muted, whole.
                          15:45
                    ✓ You approved the merge of PR #1447

 ● ● ●  reading the review of PR #1449 · 2 min
▌ Merge PR #1449 into dev?                          1 of 2
▌ Corrections of #1447 · approved by foureyes · at 3f2a91c0
▌  [ Merge ]  [ Details ]  [ Later ]

  Write to master…
 Enter send   ↓ decide   Alt+Enter new line   Tab messages    F1 keys
```

**One place has the keyboard, and one mark says so:** the cursor in the input, the selected button of the card, or the
bar beside the selected message. Never two; none with the keyboard on the page. This replaces chat-ease §2's titles
(`MESSAGES`, `WRITE`). With no colour the selected button keeps a sign of its own (`›` before it) and the
selected message its bar.

## 3. The messages

### 3.1 The kinds

| Kind | What it is, from the entry's fields | Drawn |
|---|---|---|
| Yours | an entry in the person's name that **this busmon sent** | a block at the right, own background, at most 78 % of the width; no name, no time |
| In your name | the same, not sent by this busmon | plain, at the left, under `<name>? not sent from this busmon` (§3.3) |
| What you did | a merge yes or an answer this busmon sent | one muted line at the right, `✓ You approved the merge of PR #1447 ┃` (§3.3) |
| A message | a `cmd` of the agent to the person; a report with `needs` or with actions; the agent's first report after an entry of yours | plain text at the left, whole |
| An update | any other report of the agent | same place, muted, `·` in front, whole |

- **Whole:** through `renderMarkdown`, as today. Over 19 rows: the first 16 and `▸ n more lines` (today 8 and 5).
- **Never a word REPORT**, no frame. A report from another agent than the thread's starts with that agent's name.
- **"The first after yours"** compares ids in the thread as loaded; an entry in your name that you did not send
  does not count. A wrong guess costs a muted line, never a lost one: both are whole.
- An answer stays under its question, as today (`chatAnswerRows`).
- `chat.backgrounds` off, 16 colours or none: no block; your words keep the right side, a `›` in front and a `‹` at each row's end (§3.3).

### 3.2 Time
A line in the middle when 15 minutes or more passed since the message before, and at each new day with its date
(`Thu 12-31 15:45`): without the date, two days read as one. The exact time of a message is in the header while it is
selected. `chat.timestamps` keeps its meaning: off, only the days are drawn.

### 3.3 Who wrote it

Today every line of an agent has a dim `?`: a bus name is not bound to who wrote the entry, and `typed=yes` proves
nothing (chat-ui-v2-plan §5). Marking all of them tells none from another. The security role's answer
(`1798730238446-0`) is taken in here.

- **An agent's message:** no mark on its row. Selected, the header says `master · 15:47 · sender not verified`; on a narrow
  terminal the name and the time are cut before those words. F1 keeps the reason, the legend goes. A row from another
  agent than the chat's starts with that agent's name.
- **A row's last two cells say whose words it holds** (corrected on 2026-12-31: this design said that no agent's text is ever at the right, and a text padded
  with U+2800, or with spaces in a code block, was there, cell for cell the line of busmon).

  | The row's end | Its words are |
  |---|---|
  | a space and a dim `┃` | busmon's: `✓ You approved…`, `✓ You answered: …`, a report's outcome, `sending…`, the first row of a settled card |
  | a space and a dim `‹`, or the background of your words | yours |
  | both blank | somebody else's, wherever they stand |

  Everything an agent can write stops two cells before the end: its words, the background of a code block, a question's title, its name, an entry in the
  person's name (below). Only the **first row** of a sentence of busmon has `┃`, the one that starts with its own words: an answer and an outcome quote an
  option, which an agent wrote. The state beside a question's title (`answered 15:47`) has no sign, since that row holds the title.
  A line of time in the middle can be imitated: it says nothing of what anyone did. Nor do busmon's other rows with no sign: `not sent from this busmon`,
  `▸ n more lines`, the older messages not shown.
  **It holds where the terminal draws each character in the cells busmon counts.** A font that draws one wider, or a terminal that reorders right-to-left
  text, can move an agent's words over the last cells: best effort there. Nothing is decided on it.
- **Until `cs3`, a settled card leaves two rows, at the left** (from `cs3` on, §4.8). Today it is one, `✓ merge · coder · <title> · you said yes 15:47`:
  a title an agent wrote, and a "you" read from the broker, where any agent can write a yes or an answer.

  ```
  ✓ a yes is recorded 15:47                                      ┃
    merge · coder · <title>
  ```

  The first row is busmon's words alone, so it is signed and a long title cannot cut it: `answered`, `answered 1/2`, `closed`, `left the queue`,
  `a yes is recorded`, `resumed`, `resolved`, then the time. The second holds the kind, the agent, the title and, for one question, the answer in quotes: its
  last two cells are blank. **Neither says who did it**, no "you" and no name: what the person did is said by `✓ You approved…` and `✓ You answered…` only,
  from the record of what this busmon sent (below).
- `✓ You approved…` is at the right, on the person's side. The mock-up has it at the left. The card is never drawn from a message's text.
- **An entry in the person's name that this busmon did not send** says so in words, on its first row, at the left:
  `<name>? not sent from this busmon`. Never cut, folded or said by colour alone. Any agent can write such an entry. It
  is also what the person's own message from another machine looks like, so it never says "forged".
- **What busmon sent is kept with what it was,** beside its id (`localcache.go`): a message; a merge yes, with its PR and
  head; an answer, with its ask, question and value. Today only a chat message's id is kept: `gotMergeYes` drops its own.
  `✓ You approved` and `✓ You answered` are drawn from that record, never from the text: the person can type "approve &
  merge PR 5" as a message. It says "approved", never "merged".
- **An answer is "you" only when a kept one has the same ask, question and value.** Else it is marked. This closes a fault
  of today's code, low severity, read and not reproduced: `chatMarks` marks an answer only when the thread has a `cmd`
  entry of someone else, so one written straight to the ask's record reads as the person's.
- **It knows the newest 500 of them** (`chatSentKeep`), and only from `cs1` on. An older entry, or a merge yes from before
  `cs1`, reads `not sent from this busmon`; F1 says so. It is a wrong doubt, never a wrong trust.
- The header says "sent from this busmon" for these, never "verified": an agent on the host can write that file.
  **Nothing is decided on what is drawn:** the merge and the ask keep their own proofs.

### 3.4 When a report is read

The person's choice, "shown to its end" (answer 1): a report without `needs` is read once **its last row was on screen in the open chat for 2 seconds and
the person then pressed a key or clicked in the chat**. The 2 seconds are this design's addition, for a report that comes while they type: they look
at the input, and the next letter must not read it. It is best effort: nobody can prove that a text was read. A chat left open beside the page while they are away reads nothing.
One folded at 16 rows is read once unfolded, as today. **A report with `needs` is never read by being shown:** it is a
card, and only its button clears it. `m`, the page and Activity read one as today.

### 3.5 With the messages selected
`↑ ↓` select, `Enter` unfolds a long one or opens a report's page, `y` copies, `R` replies, `Esc` goes back. The page
has the sources, the actions and the details, so the chat's own unfolded report (`chatReview`) goes. A typed letter other than those
goes to the input, `c` too (the person's answer of 2027-01-02, `chat-click-focus`; before, it closed the chat).

## 4. The card

### 4.1 What it shows
The items of the header's count, one at a time, oldest first, `1 of 2` when there are more: the same list as
the Board's `For you` line (`inboxOpen`), so the counts agree. Question; one or two lines of facts; buttons.
**That is master's chat. The chat of another agent shows that agent's own open questions only**, as today
(`chatQuestions`): never a merge, a report or another agent's question. Its `1 of 2` counts those.
**It never names a fact it does not have:** an unread field is left out.

| Item | Question | Buttons (the first is selected) |
|---|---|---|
| Merge | `Merge PR #n into <base>?`, then its title, who approved, the short head, and any reservation (`same-model review`, CI not read) | Merge, Details, Later |
| Merge of a guardrail change | the same, and `changes a guardrail` | Merge…, Details, Later. `Merge…` opens today's dialog, where the word is typed |
| Ask with options | its question, `question 1 of 3` when it has several | its options, one a line, the recommended one first selected; then `In my own words…`; `Later` on the last line |
| Ask without options | its question | Write my answer, Later |
| Typed proof, promotion, draft, delivery base, access rules, cleanup | its words | Open, Later. Its own dialog or page answers it |
| Report, `needs` answer | the report's first line | Reply, Later. The whole report is in the messages, scrolled to |
| Report, `needs` read | the same | I have read it, Later |
| Agent stopped by a prompt, or stuck | `<agent> is stopped in its terminal` | Open its terminal, Later |
| Request, plan task, review for the person | its words | Open, Later |

A test walks every kind that `recordPlace` puts For you, as `TestChatInboxEveryKindRunsItsPage` does today: a new kind with
no row here fails.

**Later** is on every row, so no item can hide the next one. It sends nothing. It shows the next item, and **the keyboard goes back to the input**, so a second Enter never reaches
the next item's `Merge`. After the last item it comes back to the first; with only one, it folds the card. The mock-up
kept the keyboard on the card. `Esc` is not Later: the same item stays (§4.4).

### 4.2 Keys

| Where | Key | Does |
|---|---|---|
| Input, empty | `↓` | goes to the card, unfolding it |
| Input, with text | `↓` | the text's, as today. `Shift+Tab` goes to the card, the draft kept |
| Card | `← →`, or `↑ ↓` for options | choose. They stop at the ends |
| Card | `Enter` | presses the selected button |
| Card | `Esc`, or a letter | back to the input, the letter in it. Digits select an option, as today; they never send |
| Anywhere in the chat | `Tab` | input, messages, card, input: today's cycle |

- **After a decision, Later, or a card that left, the keyboard is in the input.** The next card needs its own `↓`.
- `Ctrl+R` and `Ctrl+T` are no longer shown. Until `uxR7` both do what `↓` does, also with a draft.
- `y` and `n` are letters on the card. In the merge dialog (from the Board, the merge page) they stay answers.
- **The line of keys follows the setting:** with `input.enter_sends` off it says `Ctrl+S send`, `Enter new line`.
  The mode, the attached row and the agent selector keep their keys (`Ctrl+N`, `Ctrl+O`, `Ctrl+A`), in F1.
- **The input's block says the mode and the attached row only when they are not the default.** A question sent as
  a directive starts work, so a mode that is not drawn is always the directive.

### 4.3 The card is the confirmation of a merge

The person asked that one Enter confirms (`1798724142551-0`), and the mock-up merges with `↓` then Enter. So **the card
replaces the dialog for an ordinary merge from the chat.** A second question would ask the same words twice. It keeps every
guard of the dialog, through the same functions (`mergeDrawn`'s rule, `sendMergeYes`), not a copy.

A press on **any** button that sends (merge, option, "I have read it") counts only when:

1. **the key that brought there is not the one that sends:** `↓` twelve times, then nothing, sends nothing;
2. it is one press: not a paste, marked or not (`deferDelay`), nor a repeat of a held key, nor joined to an Esc: `Esc` and
   Enter in one write is a no;
3. the screen drawn now shows the card's question, the selected button and, for a merge, its short head; at the press, and
   again when it acts;
4. **that same card has been drawn for 500 ms** (`panelArm`, now for keys as well as clicks). "Same" is the item's key
   and, for a merge, its head; for an ask, its question;
5. the live record still has it: the PR at that head, mergeable, in a queue not stale, **and still no guardrail change**; the question not answered.

The yes names the exact head, as today. When 4 or 5 fails, the footer says why and nothing is sent. After a yes, `y`, `e`, `s`
and Enter are dropped for 700 ms, as after the dialog (`mergeAfter`).

**A PR that becomes a guardrail change at the same head**, before the press or between the press and the act: nothing is sent,
the footer says `this PR changes a guardrail path now`, and the card becomes the guardrail row of §4.1, whose button opens the
dialog. Never the other way while it is drawn. This is the dialog's own rule (`syncMergeBox`, `merge_y.go:213`).

**A card that changes while it has the keyboard** (that, a push, an answer elsewhere): the keyboard goes back to the input
and the footer says what changed. The card never becomes another one under the finger.

### 4.4 Esc, with chat-ease's pair

| Esc in | Does | First of a pair |
|---|---|---|
| card | to the input, the card stays | yes |
| input, card unfolded | folds it: `2 things wait for you   ↓ show` | yes |
| input, no card or folded | as chat-ease: beside, the page gets the keyboard; over, the chat closes | yes |
| messages | to the input | yes |
| the `@` list, the agent selector, a selection | closes or clears it, as chat-ease | no |

So Esc Esc closes the chat from everywhere but the last row. **One change to chat-ease §3.2:** putting a question off counted
as no first Esc; folding the card does. The pair sends nothing and the item still waits. A folded card stays folded when
another item comes: its count grows, in amber. Opening the chat again unfolds it.

### 4.5 One card, two doors
Beside the page, the chat's line "A question waits for you ← open" goes, and the card answers there. The Board's window stays.
Both use the one funnel (`answerCmd`, `sendMergeYes`), which refuses a second answer. While a window is open
over the page, the chat's card takes no key and no click.

### 4.6 Room
The card takes at most what leaves the messages 4 rows. Longer, its options scroll around the selected one, as the panel does.
With no room for its question, one fact line and one button, it is folded, and `↓` opens the item's page.
Buttons that do not fit on a row go to the next.

### 4.7 Details, on a merge

It **only opens a page**: it approves nothing, sends nothing, and the card stays, with the same count. The person's limits
(`1798731886399-0`):

- **Which page.** The PR's "Files changed" page if the forge has one, else the PR's page. **The forge's reader gives the URL**,
  busmon never builds one: `ReadGitHub` (`mergequeue/forge.go`), the one reader there is, fills a new optional field of the
  queue's row, `files_url`, from the `url` that `gh` gives. A row without it opens `url`. A row with neither (no
  forge, or no reader for it) opens busmon's own merge page, as today.
- **When a browser is tried.** On Linux: `DISPLAY` or `WAYLAND_DISPLAY` is set, `xdg-open` is on the `PATH`, and neither
  `SSH_CONNECTION` nor `SSH_TTY` is set. On macOS: `open`, and no SSH either. The link is one argument, never through a shell; the
  program runs apart from the screen and is given 5 seconds to fail. **Still running after them, it is left running, never killed**: `xdg-open` can stay as long as
  the browser it started. It is not read again.
- **The link is always shown**, whole, under the card's facts, wrapped and never cut: an opener that ends well does not prove that a
  page came up. Beside it: `sent to your browser` (it ended well, or still runs after 5 seconds), `no browser here` or `the browser did not open`; nothing before one of them is known. The
  button becomes `Copy the link` and keeps the keyboard; pressed, it copies by the terminal (`copy`, OSC 52, which works over SSH). So
  Enter twice opens, then copies. With no room for the whole link (§4.6), busmon's merge page opens too: it has the link, and `y`
  copies it there.
- **Only the page of this very PR is opened.** The whole link must be, letter case aside, `https://<host>/<owner>/<repo>/pull/<number>`, alone or with `/files`:
  the first three from `origin` (`localForgeOf`, `work_ideas.go`, which busmon reads at its start), the number from the row. The whole text is compared, not its parts:
  nothing can stand before, inside or after it, no user name, port, query, fragment or `..`. A link with a character outside ASCII is refused first, since Go's
  `EqualFold` takes `ſ` for `s`. That is GitHub's shape, the one reader there is; another forge opens nothing until its reader brings its own.
  The row comes from the broker, which agents can write: with the repository alone compared, it could open another PR, which the person reads before they merge this
  one, or a download. Any other link is shown and can be copied, with `not this PR's page`.

No view of the diff in busmon, and no plan task for one.

### 4.8 What a card leaves in the messages

The person's choice, "Only my actions" (ask `1798749365609-0`). **A card leaves a line only for what the person did with it from this busmon:**

| They | Line, at the right, signed `┃` |
|---|---|
| approved a merge | `✓ You approved the merge of PR #101` (§3.3) |
| answered a question | its question, and `✓ You answered: …` under it (§3.3) |
| read a report with `needs: read` (`I have read it`, or its page opened) | `✓ You read coder's report` |

- The third is kept as the first two are (§3.3), with the report's id, and drawn at the time they did it, also after a restart. `m` in Activity, which
  makes the report unread again, takes it away, and its card comes back. A reply to a report that asks for one is their own message: no line besides it. The report itself stays in the messages, with no outcome on its head.
- **Anything that ends without them leaves no line:** a PR that left the queue, a yes given elsewhere, a promotion answered elsewhere, an agent that went on. It is in Activity. The cost: a card can go while they look; §4.3's footer says why only when the card had the keyboard.
- A question answered elsewhere keeps its question in the messages with `<name>? not sent from this busmon` (§3.3): it is a message, not a card.

## 5. What master does

One line above the card, in place of today's status line under the input. Working: three dots and its own words with their
age. Otherwise its state's words, muted. No words: its state. A stale observation says `offline`, never the last
words. **Amber is for what waits for the person, and nothing else.** "needs your decision" goes: the card says it.

## 6. The PRs, and where they land

| PR | Content | Files | Size |
|---|---|---|---|
| 1 `cs1` | §3 but 3.4, §5: whole messages, blocks, updates, time, who wrote it | `chat_rows.go`, `chat_report.go`, `chat_status.go`, `chat_frame.go`, `chat_focus.go`, `chat_keys.go`, `merge_keys.go`, `localcache.go`, `chat_inbox.go` | normal |
| 2 `cs2` | §3.4: when a report is read | `chat.go`, `markread.go`, `unread.go` | small |
| 3 `cs3` | §4 for asks and pages; the keys; Esc; beside | `chat_card.go` (new, in place of `chat_panel.go`), `chat_decision.go`, `chat_inbox.go`, `chat_beside.go`, `chat_close.go`, `keys.go` | normal |
| 4 `cs4` | §4.3: the merge on the card | `chat_card.go`, `merge_y.go`, `merge_keys.go` | small, on its own because it sends a yes |
| 5 `cs5` | §4.7: Details opens the PR | `bus/mergequeue.go`, `mergequeue/forge.go`, `derive.go`, `older.go` (the two that write a row), `chat_card.go`, `openurl.go` (new) | small |

- **Between `cs1` and `cs2`** a report is read as today, by selecting it and Enter. Nothing is read by accident.
- **Between `cs3` and `cs4`** a merge's card has `Merge…`, which opens the dialog. Until `cs5`, `Details` opens busmon's merge page.

**Order proposed: chat-ease PR 2, `cs1` to `cs5`, chat-ease PR 3, `uxR2`.**

- PR 3 selects text over the messages' rows, which `cs1` writes again: before `cs1` it would be built twice.
- `uxR2` changes every golden and `chat_frame.go`, so it cannot run beside these. After them it restyles the chat once. The cost:
  the redesign waits for six small PRs. The other order also works, `uxR2` right after PR 2, if master prefers the
  redesign first; what must not happen is both at once.
- The blocks use the backgrounds the theme has (`BlockPerson`); `uxR2` gives them its own.
- The false-waiting build and `merge-enter` land before `cs3` and `cs4`: both change the same items.
- `uxR7` removes the two hidden keys. The redesign plan's §4.3 and §6.7 are corrected by `cs3`, each PR brings its operator
  note and F1's text.

## 7. Acceptance tests

Written by the architect on a branch of their own, before `cs1`; steps `cs1` to `cs5` in
`knownPRs`. Through real keys and clicks, at 236, 151, 150 and 80 columns.

- **`cs1`:** no text an agent writes reaches a row's last two cells, and an option quoted in an answer has no sign; the signs are read in the pane's own last cells, never where a text ends; a settled card says its outcome first and never who (§3.3); a report of 5 lines is whole, one of 20 rows shows 16; no `REPORT`; an update has its `·`; the first report after the
  person's message has none; the day is said. Who wrote it, security's four: an agent's update with the exact text of a
  `✓ You approved` line does not draw as one; an entry in the person's name with `typed=yes` and a merge's text has its
  words and no `✓`, at 40 columns too; an answer in the ask's record with no entry, or with another value than the one
  sent, is marked; a real merge yes and a real answer have their `✓` and no mark, also after a restart.
- **`cs2`:** a report shown while nobody touches the chat stays unread; one key in the chat reads it; a key within 2 s of its last
  row does not; one with `needs` stays.
- **`cs3`:** each row of §4.1, §4.2 and §4.4; `↓` twelve times; Enter twice answers one question, not the next; every row has Later; a
  question with options, then a merge: Later shows the merge, the question still open, the keyboard in the input; Later, then
  Enter again after 500 ms, sends nothing; Esc on a question keeps it; the chat of `coder` shows no merge and no question of another
  agent; what ends without the person leaves no line, a report they read leaves one, also after a restart, until it is unread again (§4.8); Esc and Enter in one write; a paste; a card replaced within 500 ms; a terminal of 3 rows and a resize; an answer given elsewhere; exactly one mark.
- **`cs4`:** `↓`, Enter is one yes at the head drawn; a push between the two is none; a guardrail change opens the dialog, and a PR
  that becomes one at the same head, before Enter, sends nothing and then asks the word; two PRs, Later, then Enter: none; the
  second of two PRs gets no yes from a held Enter.
- **`cs5`:** with a recording `xdg-open` first on the `PATH`: `files_url` is opened, once, as one argument; without it `url`; with neither,
  busmon's page. No display, each SSH variable, no `xdg-open`, one that fails, one that still runs after 5 s and is not killed: the link is whole on screen at 80
  columns, with its words, and the button copies it. A link that is not, whole, this PR's page is shown and never opened: another host, repository or PR, a user name, a port, a query, a download, a `..`, a letter that folds to another, not `https`.
  In each, no yes is sent and the count is the same. The reader's test has a `gh` answer of another host than github.com.

**Tests that change with it:** `TestPR8QuestionPanelAnswersTyped`, `TestPR8LongMessageFoldsAndToggles`, `TestPR8AnswerDrawnOnce`,
`TestDrCReportReadOnceUnfolded`, `TestUxB3AQuestionIsAnsweredInOnePlace`. Each asks `inForce` which rule to hold. The
list is from a search of the names; the test branch confirms it with a run.

## 8. How it goes wrong

| Failure | Answer |
|---|---|
| Enter by habit merges | it needs `↓` first, on an empty input, then a card 500 ms old |
| A click on `Merge` by accident | one click merges now, where it took two acts (open, then click): the button is on screen even with the keyboard on the page. The approved mock-up has it. The guards of §4.3 hold, 500 ms included; no more than those. The person is to be told |
| An agent writes "You approved…" in the person's name | §3.3: the row says it was not sent from here, no `✓`, and the merge checks its own proof |
| A report is marked read while the person is away | §3.4 |
| An important report has no `needs` and is muted | it is whole, and still counted unread; `needs` is what makes it a card |
| Twenty updates push a message away | the card holds what waits; the rest scrolls, as today |
| The card hides the messages on a short screen | §4.6 |

**Not checked:** the person's own terminal, and 16 colours on it. The mock-up's shades are `uxR2`'s to settle, at 4.5:1 or more.

## 9. The person's answers

Ask `1798731100123-0`, 2026-12-31.

1. **A report is read when it was shown to its end** and they then use the chat: §3.4. This replaces "when unfolded", of 22 December.
2. **"Read the changes" is `Details`, which opens the PR's page**, with their limits: §4.7. No view of the diff.
3. **A settled card leaves a line only for what they did** (ask `1798749365609-0`): §4.8.

To tell them: one click on `Merge` merges, where it took two acts (§8).
