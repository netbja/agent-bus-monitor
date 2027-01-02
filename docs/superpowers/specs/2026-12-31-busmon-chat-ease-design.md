# busmon's chat, easier to use: design

Status: **approved by the person** on 2026-12-31 (ask `1798707897367-0`), with yes to the three questions of §8.
Asked by the person (`1798707579942-0`), task `chat-ease`. Read on `origin/dev` at `83e27d491`, which has
the chat beside the page (`uxB3`) and not yet `uxR1`.

"Beside" is the chat at the right of the page (151 columns or more); "over" is the chat covering the page
(narrower). The chat's two panes are the **messages** and the **input**.

## 1. What happens today

| Point | Today | Where |
|---|---|---|
| Active pane | Tab to the messages, and the input keeps its cursor **and** its bright bar. The bar has one shape, bright or not, so without colour nothing tells them apart. The hints do follow the pane | `drawComposeInput`, `drawComposerBox`, `composeHints` |
| Esc in the input | beside: the keyboard goes back to the page, the chat stays. Over: the chat closes | `closeCompose` |
| Two fast Esc | **often one key**: the terminal library joins two Esc received within 50 ms into `alt+esc`, which busmon reads as one Esc. Measured: joined at 10 ms apart, separate at 120 ms | `keyIs` ignores Alt |
| `c` in the messages | it does **not** close the chat: it is typed in the input, as every free letter is | `chatStateKey` |
| Mouse | an action runs on the button's press; its release and a drag are ignored | `Update`, `click` |
| Header | no sign that the chat is open. A click on `master N new` opens it | `headerClick` |

## 2. The active pane

```
 inactive messages, active input          active messages, inactive input
│  Chat  @master          Directive ▼ ✕ ││  Chat  @master          Directive ▼ ✕ │
│ ─ Messages ────────────────────────── ││ ▸ MESSAGES ────────────────────────── │
│   ✓ report from coder           10:02 ││┃  ✓ report from coder           10:02 │
│   the push lock is merged             ││┃  the push lock is merged             │
│ ───────────────────────────────────── ││ ───────────────────────────────────── │
│ ╭ ▸ WRITE ──────────────────────────╮ ││ ╭ Write ────────────────────────────╮ │
│ ┃ ❯ my draft█                       │ ││ │ ❯ my draft                        │ │
```

- **Each pane gets a title, on a line that is already drawn:** the rule under the chat's header, and the top
  of the input's box. No row or column is lost.
- **Active:** `▸`, capitals, bold, accent colour, and a heavy bar `┃` at its left. **Inactive:** plain and dim.
  The mark, the capitals and the bar's shape hold with no colour.
- **The cursor is drawn in the input only while it is active.** The draft stays readable, dim.
- The messages' title says what is active there: `MESSAGES`, `REPORT`, `QUESTION`, `AGENTS`.
- With the keyboard on the page, both are inactive.

**Better than a border per pane:** a border around the messages costs two rows and two columns of a chat
that can be 40 cells wide, and `uxR2` removes the chat's frame beside the page. Titles stay with both.

## 3. Close and open: one path

`×`, Esc Esc, `c` and the chevron call the same function: the draft is saved, the keyboard goes to the page,
and beside, "closed" is remembered for the next start, as `c` does today. With a question's window open they
change nothing and say so, as `c` does today.

### 3.1 The close button
- `✕` at the end of the chat's header row, after the mode; the click takes one cell on each side too.
  When the row is short, it is the last thing kept. It works whoever has the keyboard.
- **On the header row, not on the border:** `uxR2` removes the border beside the page. `✕` is the sign busmon
  already has for "remove" on a card's chip.
- The rest of that row still opens the agent selector.

### 3.2 Esc Esc
- **The first Esc acts at once, as today.** The second closes the chat when it comes within 500 ms, with no
  key, click or paste between them.
- **`alt+esc` counts as two Esc.** Without it, the faster the person presses, the less it works.

| What the first Esc did | Counts |
|---|---|
| input, beside: gave the keyboard to the page | yes: the second closes the chat, and the page does not receive it |
| input, over: closed the chat | done; a second one within 500 ms is dropped, so it does not clear the page's filter or selection |
| messages: back to the input | yes |
| report: back to the messages | yes |
| report: folded its technical details | no |
| closed the `@` list or the agent selector, cleared a selection, put a question off | no |

After an Esc that does not count, the next one is a first Esc.
**What changes for the person:** two fast Esc from the input, beside, no longer clear a selection on the page.
A slower second one still does.

### 3.3 `c`
- On the page: as today. In the messages and in a report: closes the chat (new, see question 1).
  **Changed by the person on 2027-01-02** (`chat-click-focus`): there it is typed in the input, as every free letter.
- In the input, the agent selector's filter and a question's panel, it is text, as today.

### 3.4 The chevron
- Last item at the right of busmon's header, after the clock: `‹` closed, `›` open. The arrow says which way the
  chat will move. Its label on hover: `open the chat (c)` or `close the chat (c)`.
- It does what `c` does on the page, in both layouts. A narrow header drops it before the theme icon.
- **No bell:** the `For you` line and `master N new` already say it.

### 3.5 Hints
`Esc Esc close` shows wherever one Esc does not close the chat, so not in the input over the page, where
one is enough: there the hint becomes `Esc close`. Beside, the input's `Esc draft` becomes `Esc page`, which is
what it does. Help (F1) says all of §3.

## 4. Select with the mouse

- **Where:** the messages and the input of the chat, one pane at a time. A drag that leaves its pane stops at
  its edge.
- **Release copies**, through the same call as `y`, and the footer says `3 lines copied`. No key: in the input
  a letter is text. The highlight stays until the next key, click or change of the thread's width.
- **In the input** the drag makes the selection Shift+arrows makes today, so Delete and typing act on it.
- **What is copied is the text, not the screen:** no bar, no time at the right, and a paragraph cut by the
  chat's width comes back as one line. A copied command must run when pasted.
- **A plain click keeps its action, but on release instead of on press,** in the messages only. busmon cannot
  know at the press whether a drag follows, and a report would unfold under the pointer. A click is a press and
  a release on the same cell. An option of a question's panel, a button and a hint still act on press.
- A new message during a drag does not move the selection: it is kept by message, row and column.
- A release that never comes (the pointer left the window): the next motion with no button ends the drag, and
  nothing is copied.
- **Shift+drag** is untouched: the terminal keeps it for itself. Help says so, with Option for iTerm2.
- Not here: scrolling while dragging past the edge, double-click on a word, the Board and the pages.

## 5. The PRs

| PR | Content | Files | When |
|---|---|---|---|
| 1 `ce1` | §2 | `chat_focus.go` (new), `chat_frame.go`, `tea_compose.go` | at once: `uxR1` touches none of them |
| 2 `ce2` | §3 | `chat_close.go` (new), `chat_beside.go`, `chat_keys.go`, `chat_frame.go`, `tea_compose.go`, `header.go`, `queue_strip.go`, `header_hover.go`, `keys.go`, `tea_update.go` | after `uxR1` merges: it changes the last three |
| 3 `ce3` | §4 | `chat_drag.go` (new), `chat_rows.go`, `tea_model.go`, `tea_update.go`, `tea_compose.go`, `keys.go` | after PR 2 |

- **`uxR2` starts after PR 2, or PR 2 after `uxR2`; never both at once.** `uxR2` changes `chat_frame.go` and every
  golden, and the chevron changes the header, which most goldens show. I recommend PRs 1 and 2 first: they are
  small, and `uxR2` then restyles their marks with the rest.
- `uxR3` to `uxR6` share no chat file with these. `uxR4` to `uxR6` change `keys.go`, and `uxR6` the header's
  click in `queue_strip.go`: a few lines each, and whichever comes second rebases.
  `uxR7` (one table of keys) comes after and must keep `Esc Esc` and `c`.
- New code sits in new files, with one call from the old ones.
- Each PR brings its operator note, F1's text and the redesign plan's §4.3. One approval each, by the review
  class; `agentbus review class` on the head decides.

## 6. Tests

Each through real keys or clicks, then the drawn screen, at 236, 151, 150 and 80 columns.

- **PR 1:** Tab, Shift+Tab, a click and Esc each move the mark; exactly one pane is marked, none with the
  keyboard on the page; the cursor is in the input only when active; the same with no colour.
- **PR 2:** every row of §3.2's table; two Esc in one write, 100 ms and 600 ms apart; a key, a click and a
  paste between them; the draft after each of the four ways to close, and after a restart; `c` as text in the
  input; the click beside `✕` still opens the selector; `✕` and the chevron after a resize and on a screen too
  small for them.
- **PR 3:** a click on a report, a long message, a question and a plain message does what it does today; a drag
  over each does not; the exact copied text of a wrapped paragraph and of a code block; a message that arrives
  during a drag; a lost release; Shift+drag is not taken.

## 7. How it goes wrong

| Failure | Answer |
|---|---|
| A held Esc repeats and closes the chat | the draft is kept, and `c` brings it back |
| A slow link delivers two slow Esc together | they read as a fast pair: the chat closes, draft kept |
| The terminal or tmux refuses the clipboard | busmon is not told, as with `y` today: Help names Shift+drag as the way round |
| A drag redraws too often | only when the selected cell changes |

## 8. Questions for the person: the answers are yes, all three

1. **`c` in the messages closes the chat.** Today it types a "c" in the draft, as every free letter does.
   Yes means a message can no longer be started with a "c" from there: Esc or Tab first. **Recommended: yes**,
   it is what the request says.
2. **A click in the messages acts when the button is released.** It is the price of selecting there.
   **Recommended: yes.**
3. **Two fast Esc from the input close the chat instead of also clearing the page's selection.**
   **Recommended: yes.**
