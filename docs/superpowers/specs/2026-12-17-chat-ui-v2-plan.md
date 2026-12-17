# Chat UI v2: build plan (chat-ui-v2-plan)

- Status: plan r3; C0 and S3 merged, the rest not built. Subject `chat-ui-v2-plan`.
  - r2, master `1797463058114-0`: the chat settings (§10, slice C0b); Q1 and Q2 decided by the
    person (§9).
  - Q3 decided (§9): one capped `-race` pass of S1's tick tests.
  - r3, reviewer-codex (reject at `3cf63f95`, verdict `1797486147623-0`; foureyes' nits in
    `1797486025627-0`): the execution state brought to origin/dev `e58d6eb4b`. C0 merged as #1201
    (`d4558add1`), S3 as #1200 (`9c11a0e6a`); §0, §3 and §7 say so and name the next slices; §8 records
    board-redesign merged (#1199) and its Q6 decided.
- Date: 2026-12-17. Author: architect. Base: origin/dev `466b127f1`; every file:line is at that sha.
- **The task is the reference**: `/data/projects/agent-bus-monitor-doc/chat-busmon-ui_v2.md` (cited
  "T§n") and the mock-up `/data/projects/agent-bus-monitor-doc/Go Bubble Tea Chat Terminal Mockup.png`.
  This note does not restate them. It says what exists, who builds which slice in which files, and
  answers the four questions master asked: §5 grouping, §4 root cause, §6 Glamour, and how it fits
  board-redesign (`2026-12-16-board-redesign-design.md`).
- Source: master's directive `1797462739733-0` (thread `1797462721631-0`); the person approved v2.

## 0. Where it stands, and what starts next

- **Done: C0** (coder): the move-only split of `chat.go` (§2), merged as #1201 (`d4558add1`):
  `chat_frame.go`, `chat_rows.go`, `chat_status.go`, `chat_scroll.go` exist on dev.
- **Done: S3** (coder2): the Markdown cache bound, merged as #1200 (`9c11a0e6a`; §7 says what it built).
- **Next, in parallel:** **C0b** (coder, the settings, §10) and **S1** (coder2, the status line and
  spinner); then **C1**, and the rest of §3's order. Do not redo C0 or S3.

## 1. What exists on dev

| T§ | Exists [code] | Missing |
|---|---|---|
| T§1 overlay, 60 % | `chatRect` (`chat.go:638`); the thread drawn on a cell grid (`drawLine`, `Seg`/`Role`), not lipgloss strings | — |
| T§2 header | the frame title draws `Chat · @agent` and the mode on the right (`chat.go:878-887`, the mode label `:883`) | client, ctx, separators, badge; the input's own recipient line |
| T§3 messages | time, name, body through `renderMarkdown` and the cache (`chat.go:820-845`) | left bar per author colour, the person's name, a background for the person's block |
| T§4 identity | `" (unverified)"` and `"you? (unverified)"` (`chat.go:776`, `:829`) | the compact mark (§5) |
| T§5 questionnaire | pending questions listed and answered from the input (`chatAsks`, `chatAnswer`, `chat.go:82`, `:112`); each answer is its own reply line | the grouped block (§4) |
| T§6 Markdown | `renderMarkdown` (`markdown.go:86`): headings, bullets, numbered lists, quotes, fences (`markdown.go:30-34`), bold/em/code spans (`:168`); a cache by (id, width, palette) (`tea_cache.go:37-46`) | checklists; a bound on the cache (it never evicts) |
| T§7 working | the rule above the input says `master is working…`, static (`chat.go:914-915`) | the status line, the spinner |
| T§8 composer | multiline input, drafts, paste, send (`tea_compose.go`, `drawComposeInput` `:1345`) | the look: prompt `❯`, focus bar, 2-8 lines |
| T§9 footer | the compose foot row (`drawComposeFootRow`, `tea_compose.go:1371`); hints from the binding table (`keys.go`) | one chat footer, the shell's chat hints hidden while it is open |
| T§10 scroll | sticks to the bottom (`back == 0`), `↓ N new` (`ch.fresh`, `chat.go:911-912`), page keys (`chatScroll`, `:854`) | End to the bottom, position kept on resize (to check) |
| T§11 palette | `theme.go` roles; filled badges already (`theme.go:288-290`) | the person's block background as one theme role |

- **No Bubbles in `go.mod`**: only `bubbletea/v2` and `lipgloss/v2`. T§7's "existing Bubbles spinner"
  does not exist here; busmon's own tick pattern does (§6). Adding Bubbles for ten frames is not
  worth a dependency (T§1 "no unnecessary dependencies").

## 2. Files and owners

**C0 (coder, move only)** splits `chat.go` (932 lines) by owner. Functions move unchanged:

| New file | Gets | Owner after C0 |
|---|---|---|
| `chat.go` | the model: `chatView`, `chatEntry`, load, tail, send, `chatEntryOf`, asks, answers | coder |
| `chat_rows.go` | `chatRows` and its helpers (the thread drawn as lines) | coder |
| `chat_frame.go` | `drawChat`, `chatZones`, `chatRect`, `chatLayout`, chip row; the rule line becomes a call to `chatStatusLine(ch) Line` | coder |
| `chat_status.go` | `chatStatusLine` (today's rule text, moved) | coder2 |
| `chat_scroll.go` | `chatScroll`, `back`/`fresh` handling | coder2 |

Shared files, one writer at a time: `theme.go` (coder: C2's roles), `tea_cache.go` (coder2: S3),
`tea_compose.go` and `keys.go` (coder: C4), `motion.go`/`tea_signals.go` (coder2 reads, does not
edit: S1 copies the pattern into `chat_status.go`). The `chatView` struct is in coder's `chat.go`:
coder2 adds its fields (the spinner's generation, the scroll anchor) through coder, in C0 itself
(empty fields, named in C0's PR), so no later slice edits the other's file.

## 3. Slices (each a small PR into dev, goldens at T§13's 120×35, 160×45, 190×50, 220×60)

| Slice | Owner | T§ | Files | Needs |
|---|---|---|---|---|
| C0 split (**done**, #1201) | coder | — | `chat*.go` | — |
| C0b settings | coder | §10 | `config/keys.go`, `settings.go`, `settings_page.go`, `settings_ui.go`, `chat.go` (history days) | C0 |
| C1 header | coder | T§2 | `chat_frame.go` | C0 |
| C2 messages + identity mark | coder | T§3, T§4, T§11 | `chat_rows.go`, `theme.go` | C0 |
| C3 questionnaire block | coder | T§5 | `chat.go` (entry fields), `chat_rows.go` | C2 |
| C4 composer + footer | coder | T§8, T§9 | `tea_compose.go`, `keys.go` | C0 |
| S1 status line + spinner | coder2 | T§7 | `chat_status.go` | C0 |
| S2 scroll | coder2 | T§10 | `chat_scroll.go` | C0 |
| S3 cache bound (**done**, #1200) | coder2 | T§6, T§12 | `tea_cache.go` | — |
| C5 checklists | coder | T§6 | `markdown.go` | — (any time) |

Coder's order: ~~C0~~ → C0b → C1 → C2 → C3 → C4 (C5 slots anywhere). Coder2's: ~~S3~~ → S1 → S2.

## 4. T§5: questionnaire grouping, by ask id

- **The correlation exists and is reliable.** Each answer is a reply `cmd` written by one Lua script
  with `ref` = the ask id and `qid` = the question (`bus/asks.go:358`); `bus.Event` reads both
  (`QID`, `bus/stream.go:323`, `:352`). The ask's hash holds its title, questions and answers for
  `askRetention` = 7 days after it closes (`bus/asks.go:48-49`), beyond the chat's 3-day window.
- **The block**: entries whose `ref` names one ask and that carry a `qid` fold into one block, drawn
  at the first answer's time; head `▼ <ask title>  n/m answered`, a row per question (`✓` header and
  the person's `said` words, or `·` unanswered); folded `▶ <title> · n/m answered · <time>`. `m` is
  the ask's question count from the hash; without the hash (past 7 days), `n answered`, no `m`.
- **Nothing persisted changes**: the entries stay as read (`ch.entries`), in id order; the fold is
  drawn in `chatRows`. Expansion state is kept per ask id in `chatView` (survives a refresh; a new
  `chatView` on reopen starts folded for a fully answered ask, open for a partial one).
- **Not grouped**: an agent's "Question <qid> closed" reply (`bus/asks.go:393`) carries `ref` but no
  `qid` field; it stays an individual line (no text matching, T§5).
- `chatEntry` gains `ref`, `qid`, `said` (C3, from `chatEntryOf`). Keys: `enter` on an empty input
  over the focused block toggles it (board-redesign §4.1's focus rule); no new key.
- Tests: a 5-question ask answered in five replies is one block `5/5`; 3 of 5 is `3/5` with two `·`;
  a reply with `ref` but no `qid` is its own line; two asks never merge; folded state survives a
  poll; the ask past its hash reads `n answered`.

## 5. T§4: why "unverified", root cause

Two different causes, neither legacy data:

1. **Agent lines**: `agentHead` appends ` (unverified)` to every agent line, unconditionally
   (`chat.go:776`). A message's `from` is written through the shared agent ACL user and is not bound
   to the process that sent it (board-plan-refinements §3.2, "placement only"); no message carries
   verification metadata. So every agent line is unverified by design, and the label is true.
2. **The person's lines**: `you` is drawn only for an id busmon itself sent and kept (`keepSent`,
   up to `chatSentKeep` = 500 ids, `chat.go:31`, `:619`); every other person entry reads
   `you? (unverified)` (`chat.go:829`): a message sent from another busmon, from the CLI, before the
   local file was kept, or past the 500. `human=yes` and `typed=yes` are fields the agent ACL user can
   write, so they prove nothing.

C2's change (display only, semantics kept): the name, then a dim `?` where today's text says
unverified (the mock-up's `?`); the person's configured name (`person.name`, `config/keys.go:263`)
instead of `you`, bare for an id busmon sent, with `?` otherwise. `enter` on a line opens its page,
which keeps the full wording ("sender not verified: …"). Nothing is ever drawn verified that is not
today. **A real binding is a protocol change**: per-agent ACL users or a signed `from`; out of scope,
reported here as T§4 asks.

## 6. T§7: the status line and its one tick chain

- **States, only those the model has** (`agentState`, `main.go:545`): `working` → spinner, `master ·
  working · <since stateAt>`; `waiting` (a person must decide) → `◆ master · needs your decision`;
  `blocked` → `✕ master · blocked`; `idle` → `○ master · idle`; `done` → `✓ master · done`; no
  registration or stale observation → `○ master · offline`. T§7's "waiting for architect" and
  "answered" have no source: not drawn.
- **One chain**, copied from `motionState` (`motion.go:400-420`): a generation number and an
  `armed` flag; armed only while the chat is open on an agent whose state is `working`; a tick of an
  old generation is dropped and re-arms nothing; closing the chat, switching agent, or the state
  leaving `working` bumps the generation. No goroutine, no Redis read, no `refresh`.
- **A tick redraws the status line only**: it must not set `ch.dirty` or rebuild `ch.rows`. Tests:
  `markdownRenders` (`markdown.go:83`) unchanged over 50 ticks (the fade test's prior art); one armed
  tick at most after open/close ×10; no tick with the chat closed or the agent idle.
- **Braille fallback**: under `drawCaps().Mode == finedraw.ModeASCII` the spinner is a static `*`,
  as board-plan I and J pick their ASCII glyphs (`board_ink.go:58`, `board_shuttle.go:193`).
- **Conflict, Q1**: `clockFrame` stretches any clock frame under 1 s to 1 s while a text field owns
  the keyboard (`tea_signals.go:131-139`, `clockFrame` at `:134`, compose-input-latency R3). The chat input always owns it,
  so T§7's 120 ms would run at 1 s.

## 7. T§6: Glamour or not

**Not Glamour.** busmon draws a cell grid of `Seg`/`Role` (`drawLine`), not ANSI strings: Glamour's
output would have to be parsed back into cells, and its colours would bypass the theme
(`th.Palette()`, part of the cache key, `tea_cache.go:38`). It would add a dependency tree for one
missing feature: the existing renderer already covers 7 of T§6's 8 items (§1); C5 adds checklists
(`- [ ]`, `- [x]` → `☐`/`☑`) in `markdown.go`. Sanitizing already happens (`DetailText`, `Preview`
drop controls). S3 added the missing bound (the cache map never evicted, `tea_cache.go:37-46` at
`466b127f1`). As built in #1200, which is the record: entries sit in buckets by id kind, width and
palette; a kind keeps its two most recently asked buckets (the last two widths), a bucket the entries
of its last two passes; a 500-message thread re-read at three widths holds two widths' worth.

## 8. Fit with board-redesign, and which lands first

- **Chat v2 lands first.** The person approved it to proceed. The board spec merged as #1199
  (`3d9f09acb`); its Q6 is decided ("Stay on slot"), recorded by the follow-up `board-redesign-q6`.
  Board-redesign's steps 1-2 (`board_*.go`) do not touch chat files and can follow
  whenever a coder is free.
- **One block for asks.** Board-redesign §4.1's ask card (open) and §5's cleared line, and this
  plan's T§5 block, are the same object: the block of §4 here, open while questions are open, folded
  with `n/m answered` once done. Board-redesign step 3 then adds the other kinds as blocks of the
  same shape in `chat_rows.go`, after C3.
- **Order inside the chat, bottom up**: composer, status line (T§7), the pending band (board §4.1),
  the thread. The header count `◆ N for you` is busmon's header strip, not the chat header: no
  overlap with C1.
- **Ctrl+T** (board Q4, decided): C4's footer is built from the binding table, so the hint appears
  when board step 3 binds it; C4 does not add it early.

## 9. Questions: all decided

Q1 and Q2 answered by the person, relayed by master in `1797463058114-0`; Q3 in `1797463188775-0`
(the person's ask `1797462944856-0`, "Run once"), 2026-12-17.

1. **Decided: A** (full speed while typing, the status line only, proven by the latency benchmark). **The spinner while the person can type.** A (recommended): the spinner's tick is exempt from
   `clockFrame` because it draws only the status line over the kept base (compose-input-latency
   §4 A's mechanism), so a key still never waits behind a full frame; S1 proves it with the compose
   latency benchmark (`compose_bench_test.go`). B: keep the rule, 1 s frames while the chat is
   open (the spinner steps once a second).
2. **Decided: A** (the blue background plus the left bar). **The person's block background (T§3).** A (recommended): one theme role with a background,
   as the filled badges do (`theme.go:288-290`). B: the left bar only, no background.
3. **Decided: run once.** One `-race` pass of S1's tick tests, in S1 only, under `agentbus run --cap`
   with a memory cap raised for that run; no other `-race` run in this plan. **Race detection (T§13).** `-race` exceeds the memory cap (agent-bus skill). A (recommended): no
   `-race` run unless the person grants it for S1's tick tests. B: run it once, capped higher, on
   the person's yes.

## 10. Chat settings (the settings page, `C`)

The person asked for the settings a standard chat has, only those with a real use. Existing keys
are reused where one already says it. Every **new** key is added in **one slice, C0b**: a setting
touches four shared files (`config/keys.go`, `settings.go:103-114`, `settings_page.go:71`,
`settings_ui.go:261`, `:1225`) and the registry's golden count, and two PRs adding one setting each
have merged into a red `dev` before. C0b adds the keys and their page rows; each feature slice then
only reads its key.

| Key | Default | Values | Use | Read in |
|---|---|---|---|---|
| `chat.width` (new) | `60` | percent, 40-80 | a narrow terminal keeps the Board readable; a wide one gives the thread room | C1 (`chatRect`) |
| `chat.timestamps` (new) | `clock` | `clock` (15:04), `relative` (follows `display.date_format`), `off` | the person reads times, or wants the room | C2 |
| `chat.backgrounds` (new) | `on` | `on`, `off` | the person's blue block (Q2) off on a light or low-colour terminal; the left bar stays | C2 |
| `chat.history_days` (new) | `3` | 1-7 | how far back a thread is read on open (today the constant `chatDays`, `chat.go:28`); 7 is the ask hash's life (`askRetention`) | C0b |
| `display.animations` (exists, `config/keys.go:211`) | `true` | bool | the spinner follows it: off → a static `●` | S1 |
| `input.enter_sends` (exists, `config/keys.go:195`) | `true` | bool | the composer and the chat footer honour it (`Enter send` or `Ctrl+S send`) | C4 |
| `compose.context_key` (exists, `config/keys.go:190`) | `ctrl+o` | as today | the footer shows the chosen key | C4 |
| `person.name` (exists, `config/keys.go:263`) | `""` | text | the name on the person's messages (§5); empty → `you` | C2 |

Not proposed, each with its reason: hiding the identity mark (§5: a security-relevant mark is never
hidden, T§4); grouped answers on/off (§4: no use for the ungrouped form, the lines stay one `enter`
away); composer height (T§8 fixes 2 to 8 lines); a spinner style (one spinner, T§7).

Tests (C0b): each new key's default, bounds and page row; `chat.width` at 40 and 80 keeps the
Board's narrowest column legible at 120×35; `chat.history_days` past 7 refused by the registry.
