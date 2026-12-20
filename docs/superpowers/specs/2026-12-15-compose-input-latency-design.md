# Typing in busmon stays fluid under load (compose-input-latency)

Status: spec r1, for review. Base: origin/dev `10a6d0abc`. No code in this change.

The person's report (`agentbus show 1797357762431-0`, point 2): typing in the compose window is
laborious when the CPU is high; the cursor moves in jerks, and a held backspace goes on deleting
after the key is released. A terminal does not do this.

## 1. What was measured

All figures are from this host (12 threads, Xeon E-2276M) on 2026-12-15, while the team was
working (load average 7 to 15). They are orders of magnitude, not budgets.

### 1.1 busmon is itself a large part of the load

The installed busmon (`v0.36.0-138-gc6dd02995`, pid 10652) had used 2,580 s of CPU in 4,572 s
of life (56%), and three 2 s samples of `top -b -p` read 70 to 80% of one core, with nobody
typing. So the "CPU very high" the person sees while typing is partly busmon's own.

### 1.2 One key press costs more than the keyboard's repeat interval

A temporary benchmark (not committed; §7 makes a permanent one) on the test fixture grown to the
live sizes (500 Activity lines, the cap `feedCap`, `cmd/busmon/main.go:528`; 762 requests, the
live board has 765 rows), at 220x60, with the message window open, one `Update` and one `View` per
key:

| Measure | Time per call | Allocated |
|---|---|---|
| Key press, fixture as shipped (8 lines, 2 requests) | 7.8 ms | 2.2 MB |
| Key press, live sizes | 45 ms | 8.9 MB |
| `refresh()` alone, live sizes | 27 ms | 7.1 MB |
| `View()` alone, live sizes | 20 ms | 1.8 MB |
| One fade frame (`fadeMsg` + `View`), live sizes | 24 ms | 8.9 MB |

A keyboard repeats a held key about 25 to 30 times a second (assumed: the usual X and terminal
default; not probed on the person's machine), one event every 33 to 40 ms. At 45 ms a key, and
more when the cores are contended, busmon falls behind a held key.

### 1.3 Where the time goes

CPU profile of the live-size key benchmark (5 s, 300 keys):

| Share of the key's cost | Function |
|---|---|
| 39% | `Model.View` → `Model.frame` → `grid()` and `(*grid).render` |
| 31% | `(*Model).refresh` (`fillLists` 13%, `workOf` 8%, `teamOf` 7%) |
| 26% | `lineClusters`, in both halves: grapheme segmentation by `uniseg` of every drawn line |
| 12% | `(*grid).render`, of which `lipgloss.Style.Render` 10% |
| 4.5% | `Model.drawCompose`: the only part the key changed |

## 2. The cause

Four facts, each read in the code at the base:

1. **Every key press rebuilds the whole dashboard.** `(*Model).key` ends with `m.refresh()` for
   every key, whoever owns the keyboard (`cmd/busmon/tea_update.go:83-84`). `refresh` recomputes
   the unread marks over the whole feed, For you, the Requests view, the Work model, the Board, the
   layout and every list's rows (`cmd/busmon/tea_model.go:620-672`). A letter typed in the window
   changes none of them.
2. **Every message redraws the whole screen.** Bubble Tea calls `View` after each message
   (`charm.land/bubbletea/v2@v2.1.0/tea.go:907`). `Model.frame` reuses the last frame only after a
   pointer motion that kept its target (`cmd/busmon/tea_cache.go:43-53`,
   `cmd/busmon/tea_model.go:339-346`); any other message paints every cell again.
3. **Keys are handled strictly one at a time.** The program's message channel is unbuffered
   (`tea.go:620`): while one key is handled, the next ones wait in the terminal's buffer, and each
   is then paid in full. Nothing drops or merges them. A held backspace that outruns the handling
   leaves a queue; the queue goes on deleting after the key is up. This is the report's
   "backspace erases a lot".
4. **The animations run the same full path, all the time the team works.** A fade frame every
   100 ms (`fadeFrame`, `cmd/busmon/agents.go:647`) is scheduled while any agent pulses, an ask is
   open, a gauge slides or a notice shows (`animated`, `cmd/busmon/tea_signals.go:97-110`), and its
   handler calls `m.refresh()` (`cmd/busmon/tea_model.go:404-412`) although only the clock moved.
   The Board's motion adds a frame every 50 ms while a transition lives (`motionFrame`,
   `cmd/busmon/motion.go:23`). At 24 ms a frame, ten frames a second is a quarter of a core before
   any input, and the allocation (8.9 MB a frame) keeps the collector busy. These frames sit in
   the same queue as the keys: a key waits behind them.

A terminal's line editor does none of this: a key there costs microseconds, so the repeat never
outruns it.

The chain: a busy team → animation frames at 10 to 20 a second, each a full rebuild → busmon
near one core → each key 45 ms or more, queued behind frames → a held key outruns the handling →
jerky cursor, and deletions that continue after release.

## 3. The invariant

> A key that only edits a text field costs a time that does not grow with the project's data, and
> no clock-driven frame recomputes data.

Three rules follow, each testable without a clock:

- **R1.** A field edit calls no `refresh` and redraws nothing under the window.
- **R2.** A frame whose only cause is time (fade, motion, the idle breath) calls no `refresh`.
- **R3.** While a text field owns the keyboard, clock-driven frames are at most one a second.

## 4. Options

### A. A fast path for field edits (recommended, step 1)

Split `grid()` at the seam it already has: everything drawn before `if m.ui.compose != nil`
(`cmd/busmon/tea_view.go:103`) is the **base**; the window, the dialogs and the pause popup drawn
after it are the **top**. The view cache keeps the base's cells with the model state they were
drawn from. A key that is a field edit:

- runs the field's own edit only, no `refresh`;
- keeps the cached base, draws the top onto a copy of it, and renders that.

"Field edit" is an allowlist, not a guess: inserting text, deleting (backspace, delete, by word),
moving the cursor, selecting, undo and redo, in the window's text or recipient field, when the key
neither closes the window, sends, opens a popup or dialog, nor changes the mode. Any other key
takes today's path, unchanged. The footer row belongs to the top for this purpose, since a typed
key clears the flash it shows (`cmd/busmon/tea_update.go:101-103`).

Expected cost of a key: the top's draw (`drawCompose`, about 2 ms at live sizes) plus one render
of the cells, where today it is 45 ms. A poll, a tail event or a resize still rebuilds the base as
now, so what is behind the window stays live.

What it does not fix: the render still styles every cell (12% of today's cost, 5 ms), and the idle
load of §2.4.

### B. Clock frames stop recomputing, and slow down while the person types (recommended, step 2)

- The `fadeMsg` handler updates `m.now` and marks what its animation draws, without `refresh`
  (R2). What a fade frame needs from the model (the pulse level, the gauge's slide, the notice's
  fade) is a function of `now` read at draw time already (`fadeLevel`, `barView`).
- While a text field owns the keyboard (the window, the message line, a filter, and the coming
  chat), `scheduleFade` and the motion's `cmd` arm at one second, not 100 and 50 ms (R3). A
  transition's end state is drawn at once, as `motion.settle()` does on a resize
  (`cmd/busmon/tea_model.go:370`).

This cuts the idle load for everyone, typing or not, and removes the frames a key waits behind.
The person's `display.animations` (`config/keys.go:206`) already turns the fade off whole; this
option keeps animations on and makes them cheap.

### C. A cheaper line draw (recommended, step 3)

`lineClusters` segments every line with `uniseg`, a quarter of both halves' cost. A line whose
bytes are all printable ASCII needs no segmentation: each byte is one cluster of width one. Most
of the dashboard's text is. The fast path must give the same clusters as `uniseg` on ASCII input;
a test compares the two over the goldens' lines and over generated ASCII.

### D. Coalescing frames behind a frame tick (not recommended now)

Let `Update` only record the change, and draw at most once per 16 ms from a tick. It bounds the
backlog for every key in every mode, but `refresh` also computes state the next key reads (the
layout, a list's clamped selection, the page on top), so deferring it changes behaviour across
the whole keyboard, and every golden test that reads a frame after a key would have to pump a
tick. A is the same gain on the path the person reported, with a closed list of keys.

### E. Dropping repeated keys (rejected)

Dropping queued backspaces when the handling is late would lose keys the person did press. The
queue is the symptom; A removes its cause.

### Recommendation

A, then B, then C, as three PRs in that order; D only if measurements after C still show a
backlog in list navigation. A alone answers the report; B is what brings busmon's own CPU down.

## 5. The coming chat (board-plan refinements §7, PR K)

The chat is a text field kept open for a whole exchange, over a tab that "keeps drawing behind
it". It is the worst case for today's path and the reason to state A as an interface, not a
special case of the window:

- one function decides "this key is a field edit of the field that owns the keyboard", used by
  the window today and by the chat's input in K;
- the base/top split takes the chat pane as a top layer the same way;
- R3 applies while the chat's input has the focus. Master's `master is working…` line is a
  clock-driven frame under R3: once a second is enough for it.

K is built on A's interface; it adds no second fast path.

## 6. What must not change

- What the person sees: every frame after a key is cell for cell what today's path would have
  drawn. The goldens are the proof (§7).
- `View` stays pure, and rows are still built on the update path only
  (`cmd/busmon/tea_view.go:12-13`).
- No key is dropped, merged or reordered.
- The animations' look at rest and their timings, outside a focused text field.

## 7. Tests

Timing assertions flake on a loaded host, so the rules are held by counters and by equality:

- **R1:** with the window open at live sizes, each key of the allowlist leaves a `refresh` counter
  and the base's build counter unchanged; each key outside it (send, close, `@` popup, Tab to the
  recipient's completion) raises them. One case per key of the allowlist and per excluded key.
- **Equality:** for every key of the allowlist, the frame from the fast path equals the frame
  from today's full path on a twin model. Run over the existing compose tests' key sequences
  (`cmd/busmon/compose_test.go`, `compose_select_test.go`, `compose_paste_test.go`).
- **A stale base is never shown:** a poll, a tail event and a resize arriving between two keys
  each rebuild the base before the next frame.
- **R2:** a `fadeMsg` and a `motionTickMsg` leave the `refresh` counter unchanged, and the
  existing fade and motion goldens stay as they are.
- **R3:** with a field focused, the armed fade and motion delays are one second; without, 100 and
  50 ms. The delay is read as `hoverTick` already lets a test read one
  (`cmd/busmon/header_hover.go:129-130`).
- **C:** the ASCII path and `uniseg` give the same clusters and widths; a line with one
  non-ASCII byte takes `uniseg`.
- **A permanent benchmark**, `BenchmarkComposeKeyLive`, beside `BenchmarkHistoryKeyReal`
  (`cmd/busmon/history_bench_test.go:56`), on the fixture grown to 500 lines and 760 requests: the
  figure a PR quotes before and after, never an assertion.

## 8. Steps

| Step | Content | Rules | Depends on |
|---|---|---|---|
| 1 | Base/top split in the view cache; the field-edit allowlist; the window's keys on the fast path; the benchmark | R1 | none |
| 2 | Clock frames without `refresh`; one-second frames while a field is focused | R2, R3 | none (disjoint from 1 except `tea_cache.go`: after 1) |
| 3 | ASCII path in `lineClusters` | none | none |

Each is one PR from `origin/dev`, both reviewers. Step 1 edits `tea_view.go`, `tea_cache.go`,
`tea_update.go` and `tea_compose.go`, which PR K also edits: 1 merges before K starts.

## 9. Open points

- **The person's check.** The measure that matters is the person's hand: after step 1, a held
  backspace in the window on a busy team stops when the key is released. Master asks for it as
  the step's live check.
- **The repeat rate** in §1.2 is assumed, not read from the person's terminal. It changes no
  rule; it only says how far behind today's path falls.
- **Reading busmon's CPU.** No profiler could be attached to the running busmon (no `perf` on
  this host). §1.1 is its measured total; §2.4's split between fade and motion frames is derived
  from the code and the benchmark, not sampled live. Step 2's PR quotes the live figure before
  and after.
