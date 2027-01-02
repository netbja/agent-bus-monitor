# The chat: three marks to find your way

Status: for review, with its acceptance tests. Task `chat-marks-spec` (1798890558949-0). Base read: `7dfb6130f` (dev).
The brief and its mock-up, by Timon, approved by the person (1798887832959-0): parts B, C and D. The mock-up is the look; this text is the rule where they differ (§7).
It goes on from `2026-12-31-busmon-chat-simple-design.md`, called "chat-simple" below. Part A of the brief is another task, `chat-click-focus`.

## 1. What changes

1. The message in question has a background: the one selected, or the one the card is about.
2. A small arrow shows as soon as the end of the chat is not on the screen.
3. A line, `3 new`, stands above the first message the person has not been shown.
4. `Ctrl+T` goes to the next thing that waits. Today it does what `Ctrl+R` does.

Nothing else of the chat changes: no message, no button, no guard of a press.

## 2. What the code does today

| Fact | Where |
|---|---|
| A selected message has a thin bar and no background | `chatHistory`, `chat_keys.go` |
| A card that takes the keyboard brings its report in view, and nothing for a question or a merge | `cardScroll`, `chat_card.go:591` |
| `Ctrl+R` and `Ctrl+T` both call `chatCardGo`. After the open-question hint, `Ctrl+T` answers in that question's panel | `tea_compose.go:981`, `:1012` |
| `↓ N new` shows only when something came while the person was higher up. It is on the rule, or on the agent's status when a card is drawn | `chatTail` (`chat.go:523`), `chatRuleLine`, `chatNewAt` |
| `N` counts every entry added, the person's own included | `chat.go:522` |
| `chat_seen` moves to master's newest message while the chat on master is open, the person higher up or not | `chatSeenAdvance`, `chat.go:380` |
| Scrolled up, the rows being read stay put when something comes | `chatLayout`, `chat_frame.go:198` |
| At the end, they do not: a new message pushes up a message that is selected | the same: it asks for `back > 0` |
| A question with no answer has no row in the messages: its card alone asks it | `chatMarks`, `chat_rows.go` ("the card asks it") |
| A message of master sent as a directive, and not answered, waits for the person: it has a card, `Open` and `Later` | `addThreads`, `now_model.go`; `cardFor`, `chat_card.go` |
| There is no empty row under the messages: the agent's status is there | `chatZonesCard`, `chat_frame.go:80` |

## 3. The message in question (`cm1`)

| State | Background | Bar |
|---|---|---|
| A message is selected | blue | blue |
| The card has the keyboard | amber, on the message the card is about | amber |
| The keyboard is in the input, or outside the chat | none | none |

- On every row of the message, over the chat's whole width, the person's own block and code included. The empty row above it and the one below it, among the messages, take half of it (`▄`, `▀`). A row with text, or the line of §5, takes none.
- The bar stays on every row: with no colour it is the only mark. With 16 colours, the bar alone too.
- The colours are two roles of the theme, made by `uxR2` or added by `cm1`. Every text on them is at 4.5:1 at least, dark and light: muted text is drawn as normal text there.
- It is brought in view once, when the card or the message takes the keyboard. If the person scrolls away, they stay there.

**The message a card is about:**

- **A report:** its message (`reportRowKey`). **A message they have not answered:** that message.
- **A question:** its row, which it has once one of its questions is answered. Before that it has none, and its card stands alone: to draw the question in both places would say the same thing twice (chat-simple, `TestCs3TheKinds`).
- **A merge:** master's last message, in the chat shown, that names this PR and no other. It names a PR by the PR's address, or by `PR`, `PR #` or `pull request` and its whole number. `PR 14` is not in `PR 149`. An address in another repository is another PR.
- Numbers joined to one of these by `,`, `and`, `&`, `/` or `-` are named too: `PRs 14, 15` names two. So `PR 14, 3 files` names two as well: the card then stands alone, which is the safe side.
- A number alone, `#14`, does not count: it can be a step, a question or an issue. Nor does a branch or a commit.
- With no such message, a stopped agent, a request, a PR without a number, or a message no longer in the chat: no background, and the chat does not scroll. The card says what it is about by itself.

## 4. `Ctrl+R` and `Ctrl+T` (`cm1`)

| Key | The keyboard is in the input or the messages | The card has it |
|---|---|---|
| `Ctrl+R` | the card shown takes it | nothing |
| `Ctrl+T` | the same | the next item, and the first after the last. The keyboard stays on the card |

- **`Ctrl+T` decides nothing.** The item it brings is a new card: its first button is selected, and no press counts for 500 ms (`cardArm`, chat-simple §4.3). With one item, nothing moves. When the next card has no room, it is folded and the input gets the keyboard: no page opens.
- It is not `Later`, which gives the keyboard back to the input.
- After the open-question hint, `Ctrl+T` still answers in that question's panel.
- A draft is kept by both.
- The card's line of keys says `Ctrl+T next` when more than one thing waits. It never adds a row of keys: with no room for it on the last one, it is left out.
- **`uxR7` keeps both keys.** This replaces chat-simple §6 ("removes the two hidden keys") and the redesign plan's §6.7; `cm1` corrects both texts.

## 5. The end, and what is new (`cm2`)

### 5.1 The arrow

- Shown when the last row of the messages is not on the screen, and only then.
- ` ↓ ` on a quiet background; ` ↓ 3 new ` on blue when master wrote since the person left the end. The number counts messages to the person, not their own.
- In the middle of an empty row under the messages, which `cm2` adds above the agent's status. The row is there whether the arrow is or not, so nothing moves when it comes.
- It is taken only when the messages keep 5 rows at least. Else the arrow is at the right of the status.
- Its ends are round with `icons = "nerd"`, square otherwise. With no colour: `[ ↓ 3 new ]`.
- A click on it, or `End`, goes to the end. `↓ N new` leaves the rule and the status.

### 5.2 The line

- Above the first message of master that came while the end was not on the screen, and above its time when one is drawn. A closed chat, a page over it and the idle view count as not on the screen.
- The arrow's label, `3 new`, in the middle of a thin `─` line that fades at both sides. With 16 colours or none, a plain line. It counts master's messages from the line to the end, those that come later included.
- **It stays when the person comes down,** and when they close the chat and open it again. It goes when they send a message, or decide on a card: an answer, in their own words too, a yes to a merge, by the card or by the typed word of a guardrail change, `I have read it`. A message in their name that this busmon did not send does not remove it: any agent can write one (chat-simple §3.3). `Later`, `Ctrl+T` and a letter typed do not remove it: they may still be reading.
- If they go up again and more comes, it moves above the first of those. While it is on the screen it stays where it is, and counts them too: to take it away would move what they read.
- It is one row with an empty row on each side. It is no message: `↑ ↓` and a click pass over it, and it is never copied.

**Where it starts** is one id per chat, kept by busmon while it runs: the newest message the person had been shown.

- The first time busmon opens the chat on master, it is `chat_seen`, read **before** `chatSeenAdvance` moves it. None known: no line.
- While the end is on the screen and no message is selected or in question, it follows the newest message.
- The line is above the first message of master with a later id. Older messages that the history brings late never make one, in whatever order they come.
- `chat_seen` itself does not change, and nothing new is written on the bus or the disk.
- The chat of another agent has no `chat_seen`: what was there when it first opened is not new.

### 5.3 What is read does not move

When something comes, the rows on the screen stay where they are in two cases: the end is not on the screen (today), and **a message is selected or in question** (new, also at the end). Then the arrow shows, since the end is no longer on the screen. The line appears under them, so it moves none. It goes by the person's own act only.

## 6. The PRs

| PR | What | After |
|---|---|---|
| `cm1` | §3, §4 | `uxR2`, `chat-click-focus` |
| `cm2` | §5 | `cm1` |

Files: `chat_rows.go`, `chat_frame.go`, `chat_scroll.go`, `chat_status.go`, `chat_card.go`, `chat_keys.go`, `tea_compose.go`, `keys.go`, `theme.go`. Each PR brings its operator note and the help page.

## 7. Where this differs from the brief

| The brief | Here | Why |
|---|---|---|
| A merge: the last message of master that names the PR | Only one that names it alone, and not by `#14` | Master's rule (1798890558949-0): without ambiguity, else the card alone |
| The arrow is on the empty row under the messages | `cm2` adds that row | It does not exist today |
| The line goes when they write | When they send | The mock-up does it so; a letter typed is not yet an answer |
| A question has a row | Only once it has an answer; else the card alone | So it is today, on purpose |
| The line always moves when more comes | Not while it is on the screen | What is read does not move |
| Nothing said about a short chat | Under 5 rows left, the arrow goes on the status | A short chat would lose a message's row |
| Selected at the end, a message does not move | Written as a change | Today it does |

## 8. Acceptance tests

`tests/acceptance/busmon/cm1_test.go` and `cm2_test.go`, through busmon in a terminal. They name no colour, only a hue and a contrast, since `uxR2` may change the values. A test that gives a range says why here:

- The arrow and the line are in the middle of the chat within 3 cells: half of an odd width, and the frame that the chat has or not.
- The line takes three quarters of the chat at least: its margins are the look's.

They were run on a throwaway build of both PRs, and each wrong build below fails its test.

| Sentence | Test | Wrong builds it catches |
|---|---|---|
| §3 blue, every row, the whole width, half of the empty rows | `TestCm1TheSelectedMessage` | the first row only; the text's width only; amber; no upper half, no lower half; the empty rows whole |
| §3 every text at 4.5:1 | `TestCm1EveryTextIsRead` | muted text kept; an accent kept |
| §3 no colour: the bar alone | `TestCm1WithoutColour` | half rows with 16 colours; no bar |
| §3 the card's message | `TestCm1TheCardsMessage` | another agent's report, a question, an unanswered message not found; blue; amber while the input has the keyboard; not brought in view |
| §3 brought in view once | `TestCm1BroughtInViewOnce` | brought back after each scroll |
| §3 a merge's message | `TestCm1AMergesMessage` | `1014` for `101`, in words and in an address; another repository; any PR among several; the second of a list missed, with each of its signs; `#101` alone; upper case only; no word's edge; the first message, not the last; the person's words; the branch; the head; no address |
| §4 `Ctrl+T` goes round and decides nothing | `TestCm1NextDecidesNothing`, `TestCm1NextWithAMerge` | it stays; stops at the last; gives the input the keyboard; keeps the button's place; reads the report; answers; the 500 ms not started again on a merge; a merge's yes sent; `Ctrl+R` goes on too |
| §4 from a message, a draft, one thing | `TestCm1NextFromWhere` | either key dead on a message; the draft lost; the button reset with one thing |
| §4 the line of keys | `TestCm1TheKeyIsSaid` | said with one thing; never; in the input; on a row of its own |
| §5.1 the arrow | `TestCm2TheArrow` | only with news; always; no row of its own; not in the middle; the two colours exchanged; the person's words counted; the old `↓ N new` kept; a dead click |
| §5.1, §5.2 the look | `TestCm2ItsLook` | round ends always, never; no brackets; no fade; on one side only |
| §5.1 5 rows at least | `TestCm2AShortChat` | 4 and 6 rows; no arrow on the status; a click that misses it there |
| §5.2 it stays, it goes | `TestCm2TheLineStays`, `TestCm2TheLineGoesWithADecision` | gone at the end; a fixed number; kept after a send, an answer, own words, a report read, a yes, a guardrail's yes; gone with a message from elsewhere; gone with a letter, with `Later`; a line for what comes at the end; one message too low; no empty row |
| §5.2 it moves | `TestCm2TheLineMoves` | never; also while on the screen |
| §5.2 where it starts | `TestCm2WhatCameWhileClosed`, `TestCm2AnotherAgentsChat` | nothing after a closed chat; `chat_seen` not read; a line over the whole history, for master and for another agent; never for another agent |
| §5.2 older messages that arrive late | `TestCm2LateHistory` | a line for one, higher up and at the end; one counted |
| §5.2 no message | `TestCm2TheLineIsNoMessage` | the arrows stop on it; a click on it selects |
| §5.3 what is read stays | `TestCm2ASelectedMessageStays` | a selected message moves; the card's moves; the chat stays still for good |

**Seen, and not in these PRs:** when the chat opens with more new messages than it has rows, the line is above the screen and nothing says so. A mark for it is a question for the person, after they have used this.

**Not tested, on purpose:**

- The line after the idle view, and under a page opened over the chat: the same rule as a closed chat, and the coder's unit tests.
- After the open-question hint, `Ctrl+T` answers in that question's panel: `cmd/busmon` holds it today (`tea_ported_test.go`).
- The next card with no room, and the line above a time.
- That a copy has nothing of the line: `y` copies the message as it was written (`chatPicked`), never its rows.
- 256 colours, and the person's own terminal.
