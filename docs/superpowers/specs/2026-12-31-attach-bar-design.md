# The attach bar: how to leave an agent's terminal, always on screen

- Status: **built** (r4: r3 with what building it changed, marked *r4*). r3 is r2 with the person's answers (§8); r2 answers one review of r1 (by an agent, with runs). Nothing is open for the person.
- Asked by the person, 2026-12-31, with a screenshot of `agentbus attach architect`: the way out (`F12 then d`) stands only in the window's
  title. They want it visible **in the terminal**: a small box, or something laid over the screen. They agreed that a reserved row be compared.
- Base read: `efe229bd` (dev). Changes the display rule of [herdr-exit](2026-11-10-herdr-exit-design.md) §4.6 (pending prefix and notices in the
  title), not its keys.
- Marks: **[measured]** in a cloud container (§7); **[code]** read at the base or in the named source; **[assumed]** to be checked.
- Not here: other keys, a menu, a multiplexer, busmon's own pages.

## 1. The short version

`agentbus attach` keeps the **last row** of the person's terminal for itself. The agent's program is told it has one row less.

```
  ⏵⏵ auto mode on (shift+tab to cycle)
 [F12 then d] leave  ·  architect  ·  Ctrl-C goes to the agent
```

The change is in `cmd/agentbus` only. The holder, its protocol and the agents already running are untouched, so it works with the next attach
after an update, without a holder restart. busmon's `t` runs the same command, so it gets the bar too.

## 2. Today

- A full-screen banner says it for 2 s, or until a key (`attachBanner`, `attach.go`) **[code]**. Then it is gone.
- The outer terminal's title says it for the whole attach. A title is far from the prompt, and a tab, a tiling desktop or a full-screen window
  may cut or hide it. The pending prefix and the holder's "keys held" notice are shown there too, and nowhere else.
- Attach is a raw stream: the program's bytes go to the person's terminal as they are, after the holder's filter. Attach does not know what is on
  the screen, nor where the cursor is.

## 3. The choice

| | A small box over the screen | **A reserved last row** |
|---|---|---|
| Hides the agent's text | yes, wherever it stands | no |
| Survives the agent's redraws | only if redrawn after each output | yes |
| Scrolling | moves up with the text: a box redrawn after each write left **93 copies** in 387 lines of screen and history **[measured]** | does not move |
| Taking it away | needs what was under it: an emulator in attach, or a new holder call | nothing is under it |
| Native scrollback, selection, copy | polluted | kept (§4.2) |
| Cost | all of the above | one row, and a small rewrite of the stream (§4.1) |

**The reserved row.** The box is what the row *looks like*: its first words are a small inverted block. A clean box over the text would need attach to redraw
the whole screen itself, as tmux does, and the terminal's own scrollback would be lost.

The row is the **last** one, not the first: it is next to the prompt, where the eyes are. And terminals keep scrolled lines in their history
only when the scrolled region starts at the first row (Konsole, `Screen::scrollUp`: `if (_topMargin == 0) addHistLine()` **[code]**).

## 4. How it works

The terminal has `R` rows. Attach sends `rows: R-1` in `holder.Attach` and `holder.Resize`, sets the scroll region to `1;R-1`, and draws the bar on row `R`.

### 4.1 What is rewritten in the program's output

A new small type, `attachBar`, sits between `cl.ReadFrame` and `write`. It passes everything through, except:

| The program writes | Attach writes |
|---|---|
| a scroll region (`CSI t ; b r`), or its reset (`CSI r`) | the same, `b` absent or above `R-1` made `R-1`; a region that is then empty is dropped |
| a row above `R-1` in `CSI … H`, `f`, `d` | `R-1`. A program asks for row 999 to find the bottom |
| an erase that reaches the bar: `CSI J`, `0J`, `2J`, and `?J`, `?0J`, `?2J` *(r4)* | the same, then the bar again. Before a `2J`, the bar's row is erased first *(r4)*: some terminals keep the erased screen in their history |
| a switch of screen (`?47`, `?1047`, `?1049`) | the same, then the margins (whole region on entering the other screen, the kept one on coming back) and the bar |
| a reset (`ESC c`, `CSI ! p`), `ESC # 8`, `?3` | the same, then the margins and the bar |

The rewrite is needed in practice: Claude Code 2.1.358 writes `ESC 7`, `CSI r`, `ESC 8` as it starts **[measured]**. Without it, the
next line feed on the last row would scroll the bar away.

- **Drawing the bar:** `ESC 7`, the margins, origin mode off, row `R`, plain style, the text, origin mode on again if the program had it, `ESC 8`, in one
  write with the bytes that made it needed, so it does not blink. Origin mode is written back because not every terminal's `ESC 8` restores it: xterm.js and
  our `screen.Screen` do not **[measured]**.
- **The saved cursor is the program's.** A terminal has one slot for it on each screen. Between a program's own save (`ESC 7`, `CSI s`, `?1048h` *(r4)*) and its restore, attach
  does not draw: the bar waits. The flag is kept **for each screen**, starts clear on entering the other screen, and is cleared by a reset. With one flag for both,
  `ESC 7` then `?1049h`, an old and common start, left the margins out and the agent scrolled over the bar **[measured]**.
- **Never inside a sequence or a character.** Drawing waits for the end of both, whether the stream or the person's key asks for it. Frames can end inside one:
  the holder's filter passes `ESC (` before its last byte (`filter.go`, `stEsc`) **[code]**. So `attachBar` reads `ESC`, intermediate bytes and a final byte as one sequence.
- What it keeps is small: the end of an open sequence, bounded as in `focusWatch`; the margins and the flag of each screen; origin mode.

- **After a change of size on the other screen** *(r4)*, a terminal gives the normal screen's cursor back where its own resize left it, which can be the bar's row: the shell then wrote
  over the bar after `vi` **[measured, tmux]**. So the first `?1049l` after it is followed by the margins (tmux resets them there), then up one row and down one row: from the bar's row that
  gives the row above, from any other the same one, but for the first row, which gives the second.
- **Before the program enters the other screen** *(r4)*, the bar's row is erased: the terminal keeps the normal screen aside, and would bring it back, after a change of size, with the old
  bar in the middle. Not when the program has just saved its cursor (`ESC 7`, then `?1049h`): then the old bar can show again.
- **While the terminal is too small for the bar** *(r4)*, the output passes as it is but is still read, so that the bar comes back knowing which screen is shown.
  A sequence not yet whole waits for its end there too: when the bar comes back in the middle of one, it is rewritten like any other.
  The bar's margins are reset where a drawing would be allowed: not between the program's save of the cursor and its restore, nor inside a string, a sequence or a character. A first paint, which
  starts with `CSI H`, takes the reset in any case: both put the cursor at the top.

**Known limits.** To remove them attach would need to know the cursor and the style, so an emulator of its own. No recorded program meets one.

1. A program that restores a cursor it did not save since its last restore, with a bar drawn in between, lands where the cursor was at that drawing.
   Leaving the other screen without having entered it does the same.
2. A program that ends its region above `R-1` and moves below it (a line feed, `CSI B`) can write its last line on the bar's row. The next drawing of the
   bar erases that line until the program draws it again.
3. A line that fills the width, then an erase that redraws the bar, then more text: the last column is overwritten instead of wrapping.

### 4.2 What stays as it is

The terminal's history, selection and copy; colours; the keys; the first paint and the repaint of a slow viewer (they start with `CSI 2 J`, so the
bar follows them); what the dispatcher reads, since the holder's emulator has the program's size.

### 4.3 The mouse

A click on row `R` would tell the program of a row it does not have. In the SGR form (`CSI < b ; x ; y M|m`): a press or a wheel there is dropped, and so is the
release of a dropped press; a move, or the release of a press made above, is sent with `y = R-1`. The bar is not a button: a stray click must not leave the terminal.
A program that asks for pixels (`?1016`) gets its reports as they come *(r4)*, and so does one that uses the old form (`CSI M` and three bytes), the bar's row included.
A mouse report does not end the wait after the prefix; today it counts as the second key **[measured]**.

### 4.4 A change of size

A terminal that changes size may leave the old bar anywhere on the screen: terminals differ, and attach cannot know. Only the holder can redraw, and it does so for a new
viewer. So, when a bar is shown before or after the change:

1. At each `SIGWINCH`, at once: the margins for the new size. Konsole resets them at every resize **[code]**.
2. 150 ms after the last one, if the size did change, even if it is the old one again *(r4: a bar may have been drawn at a size in between)*: a **second attach** to the same terminal, on a new connection, with the new size. There is always a viewer, so the
   dispatcher never sees the terminal as free. If it fails, or the holder does not answer within 2 s *(r4)*, the old connection stays and gets a plain `Resize`.
   A lone Esc still waiting is sent first *(r4)*, or it would join the next key and hide the prefix.
3. On the old connection, `Resize` with the new size, **then** `Detach`. Without the first, an Esc typed just before makes the holder put the agent back at the old size
   as the old viewer leaves (`removeViewer`, `settle`, `activeViewer`) **[measured]**.
4. The old stream is read to its end, which does not end the attach. Only then are the keys typed meanwhile sent on the new connection, and its first paint written. Sent
   earlier, they overtook older ones in 7 runs of 25 while the holder was submitting a line **[measured]**.
5. The held state starts clear: the holder tells a new viewer of a hold only while there is one. The last focus state is sent again, because a new viewer counts as focused.

**One change for two people on the same agent:** resizing a window takes the size, as typing in it does. Today only typing does. The other gets it back at their next key.

### 4.5 When there is no bar

| Case | Then |
|---|---|
| fewer than 10 rows or 30 columns | no bar; banner and title as today. Judged again at each change of size |
| `--observe` | no bar in this version: an observer cannot take a row from the agent. Banner and title as today |
| `attach.bar = false` | as today |
| two people attached to one agent | each has their bar. The last who typed or resized sets the size (§4.4); the other one's screen may be cut, as today |

### 4.6 Leaving

`attachRestore` also leaves the other screen, resets the region, clears row `R` and leaves the cursor there, so that no bar stays in the shell. **It is the last write:** a flag set under
`outMu` drops every later one. Today the connection closes after the restore (`defer` order in `runAttach`), so an output frame can still follow it **[code]**; with a bar, that frame could
set the region again. After a `kill -9`, the row stays, like every other mode today: `reset` cleans it.

## 5. What the bar says

The key is always the one in effect (`attach.prefix` or `--prefix`), through `config.AttachKeyLabel`.

| State | Text |
|---|---|
| normal | `[F12 then d] leave · architect · Ctrl-C goes to the agent` |
| the prefix is pressed | `[F12 …] d leave · F12 send F12 to architect · another key: back` |
| the prefix is pressed while keys are held *(r4)* | `[F12 …] d leave · r send the 12 keys held · x drop them · another key: back` |
| the holder holds keys | `[F12 then d] leave · 12 keys held: F12 r sends, F12 x drops`; why they are held stays in the title |
| a key not verified for the client | `[F12 then d] leave · architect · F12 is not verified for kimi: press it twice to send it to the program` |

- The way out comes first and is never cut. What does not fit is cut at the right, with `…`, on whole characters.
- The block is reverse video, bold; the rest is plain or faint. No colour of ours, so it reads on a light or dark theme and with `NO_COLOR`.
- Nothing from the agent goes into it: its role name and our words only.
- The title keeps what it says today.

**The keys must work as the bar says.** Two gaps of today, fixed in the same PR:

- `F12 D` rings the bell (`plainKey`, `k == 'd'`) **[code]**. `D` leaves too. `r` and `x` stay lowercase: one of them drops keys.
- When the agent's program asks for the kitty keyboard, a terminal that has it adds Num Lock (128) and Caps Lock (64) to the modifiers: F12 comes as `CSI 24;129~`, and
  `kittyEvent` takes only `1`. **With Num Lock on, F12 then goes to the agent and nothing leaves** **[measured on the scanner]**. Both bits are ignored, for the prefix and for
  the second key, and the code is read before its `:` (`CSI 100:68;2u`).

**The banner goes when the bar is shown** (§8). The agent's screen comes at once. The banner also guards the person: an Enter typed too early must not answer a dialog they have
not seen. So nothing typed goes to the program until 500 ms after the first paint; the prefix and what follows it work. The terminal's focus reports still go to the holder *(r4)*: without them, a person who looked away
would count as at the terminal.

## 6. Setting and work

One key in `config/keys.go`: `attach.bar`, boolean, `true` by default, read by `agentbus attach`, shown in busmon's settings beside `attach.prefix`.

One PR into dev, medium: `cmd/agentbus/attachbar.go` and its tests, `attach.go`, `attachkeys.go` (`D`, the mouse), the setting, `README.md`, both guides, and
the fragment `docs/operator-notes.d/attach-prefix.md` edited in place. `cmd/agentbus` holds the way a person types to an agent: the review
depth is the one its paths give.

| Test | Wanted |
|---|---|
| each recorded stream (codex's `f12-at-input`, plus a new inline recording that scrolls), and random operations outside the known limits, through `attachBar` into a `screen.Screen` of `R` rows, and raw into one of `R-1` | rows 1 to `R-1`, cursor and history (`Snapshot(n).Scrollback`) identical; row `R` is the bar |
| the same, cut at every byte | the same |
| each line of the table in §4.1, alone | as written there |
| a prefix pressed between the program's `ESC 7` and `ESC 8`, inside a CSI, between `ESC (` and `B`, inside a 3-byte character | the bar is drawn after it; the program's bytes are whole |
| `F12 d`, `F12 D`, both in kitty form with Num Lock, with Caps Lock, `F12 F12`, `F12 z` | leaves each time; then sends one, and rings; the bar is back to normal after these two |
| a hold notice, then its end | the text of §5, then the normal one |
| a click on row `R`, a wheel there, a drag from above ending there, a mouse move after the prefix | nothing; nothing; a release at `R-1`; the wait goes on |
| 24 to 50 rows, 50 to 24, 24 to 8, 8 to 24, five changes in 100 ms, during a hold, a hold that ends during the switch, while unfocused, just after Esc, while keys are typed | one bar on the screen; one new attach; the agent at the new size; keys in order, none lost; the hold and the focus right |
| Enter before the first paint, and 100 ms after it; `F12 d` then | not sent; not sent; leaves |
| detach, and the program's own end | row `R` is empty, the region is the whole screen, nothing is written after, output still flowing included |
| `attach.bar = false`, `--observe`, 9 rows | today's bytes exactly |

By hand, once, before the merge: attach to Claude Code and to Codex in the person's own terminal, scroll back, select, resize while the agent works, leave to busmon and to a shell. `screen.Screen` cannot
show how a real terminal moves its rows on a resize; copies of the bar in the history after one are accepted, on the screen they are not.

## 7. What was tried

2026-12-31, cloud container, Node 22, `@xterm/headless` as the person's terminal, 120 columns, 40 rows for the bar and 39 for the reference; a prototype of §4.1 in JavaScript.
The stream went in pieces of 997 bytes, compared after each piece that ended outside a sequence.

| Stream | Pieces | Differences with the reference | Bar lost | Bar lost without the rewrite |
|---|---|---|---|---|
| Claude Code 2.1.358, its first screens, no login | 4 | 0 | 0 | 0 |
| Codex 0.169.0 (`f12-at-input`, recorded at 40 rows) | 7 | 0 | 0 | 3 |
| bash, `seq`, `clear`, `git log` | 9 | 0 | 0 | 9 |
| less | 20 | 0 | 0 | 18 |
| vim | 17 | 0 | 0 | 12 |
| top | 23 | 0 | 0 | 21 |
| made up: 300 inline redraws that scroll, as Claude Code draws | 101 | 0 | 0 | 96 |

The history had the same length on both sides (348 lines on the last one).

Then 55,348 random operations in 660 runs (moves, erases, regions, scrolls, saves, origin mode, both screens, `ESC # 8`), compared after each one: **no difference** in
text, cursor or bar. Kept out: the three known limits, and a switch to the screen already shown. A first series, on r1, was wrong (a weak random generator) and hid three defects
that §4.1 now covers.

The review ran the attach on a real holder, with Go tests of its own, for the figures of §4.4.

**Not tried:** a real agent at work, Konsole itself, kitty, VTE, tmux or ssh in between, a change of size, the mouse, a login session of Claude Code.
Konsole's rule for the history and the margins was read in its source, not run.

**The build** *(r4)*, same day. The Go `attachBar` against xterm.js the same way: 37,458 random operations in three series, no difference. The whole attach on a real holder, by tests (sizes, keys,
leaving under output) and by hand in tmux with a shell, `less` and `vi`, over 14, 18, 9 and 12 rows: that is where the cursor after `vi` was found. Still not tried: Konsole, kitty, VTE, macOS, and an agent
with a login at work.

## 8. Decided by the person

1. **The 2 s banner goes when the bar is shown: answered, 2026-12-31, yes.** The agent's screen comes at once, with keys ignored for its first half second. The banner stays only
   where there is no bar (§4.5).
2. **The reserved last row, always visible: chosen, 2026-12-31,** on a picture of it, over a box laid on the screen.

## 9. Sources

- `cmd/agentbus/attach.go`, `attachkeys.go`; `holder/attach.go` (`paint`, `fanOut`, `resize`), `holder/filter.go`; `screen/render.go`.
- Konsole, `src/Screen.cpp`, `scrollUp`, `setMargins`, `clearToEndOfScreen`, `resizeImage`, master read on 2026-12-31: <https://github.com/KDE/konsole>.
