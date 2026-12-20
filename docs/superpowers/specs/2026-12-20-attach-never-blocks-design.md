# An attached terminal never hides an agent (attach-never-blocks)

- **Request:** `attach-never-blocks`, master's directive `1797768361521-0`. The person's words, relayed:
  he should not have to detach or close windows; attach is for debug or support, exceptional.
- **Base:** every `file:line` is read at `origin/dev` **`d950c6b8e`** (2026-12-20). Log lines come from
  the dispatcher's own log on the person's machine, `~/.local/state/agentbus/agent-bus-monitor/dispatch.log`.
- **Revision 2** (replaces `15cb40a75`), after foureyes' reject `dnpkv7akzw5s`: `/clear` and `/compact`
  go through the same `Submit` as the wake, so the holder's guard ages a person **only for a wake
  line** and stays strict for the two others (§4.1, §4.2, §4.6, H1's tests).
- **Status:** study, no production code. Section 6 holds the questions for the person; section 7 the steps.
- **Rule kept:** the dispatcher never types into a pane a person is using. This spec changes what
  "using" means, not the rule.

## 1. The measured case

2026-12-20, agent `architect`, from the dispatcher's log (`grep '"agent":"architect"' dispatch.log`):

| Time | Line |
|---|---|
| 09:23:44 | `defer`, `reason: pane focused`, rule 8 |
| 09:24:15 | `focus-notify`, pane `…/t9`, 1 waiting |
| 09:33:55 | `escalate`, `pane focused, escalating` |
| 13:06:05 | `defer`, `pane focused`, pane `…/t10` (a new session of the same agent) |
| 13:06:35 | `focus-notify`, 1 waiting |
| 13:16:14 | `escalate` |
| 13:21:18 | `focus-notify`, 3 waiting; `escalate` again |
| 13:33:36 | `focus-notify`, 4 waiting; `escalate` again |

Between 09:23 and about 12:45 two entries waited unread: a reviewer's reject and master's directive
relaying the person's own widened brief. Nothing was broken. Every mechanism ran as written: the wake
was deferred, one desktop notice was shown, master was told after ten minutes, and master wrote to the
person in busmon. The agent stayed unreachable for three hours all the same. In the afternoon it
happened again within twenty minutes, on a pane the person had typed one line into.

## 2. What counts as "focused" today

One fact decides it, computed in two places that must agree:

- **The holder owns it.** A viewer is one attach. A viewer that types (`agentbus attach`, no
  `--observe`) is `focused` "from the moment it attaches, until a focus-out" (`holder/attach.go:23`,
  set at `:471`: `focused: !f.Observe`). It changes only when the attach client forwards the outer
  terminal's focus report (`holder/attach.go:509-514`; the client asks the terminal for those reports,
  `cmd/agentbus/attach.go:214`, and forwards them, `:312`). An observer never counts (`:19-20`).
- **The dispatcher reads it.** `Activity.FocusedViewers` is the count of such viewers
  (`holder/attach.go:458-462`, `holder/reply.go:90`). `PersonActive` is true when "a draft stands, a
  viewer typed within quiet of now, or a focused viewer is attached" (`termhost/host.go:77-80`), and
  the dispatcher's `Focused` is that value (`dispatch/hostruntime.go:158`). Rule 8 then waits:
  `wait(8, "pane focused", T)` (`dispatch/decide.go:302-303`).
- **The holder's own guard reads the same thing.** `Submit` refuses with `person_active` when a draft
  stands, a viewer typed within `dispatch.person_quiet` (3 s), a typing viewer is attached and not
  proven unfocused, or an Escape is pending (`personActive`, `holder/submit.go:63-80`; the refusal, `:117-125`).

What `PersonActive` compares and what it drops: it compares the draft flag, the count of focused
viewers, and the age of the last typed byte against `quiet`. It drops **how long the focused viewer
has shown no sign of a person**. Example inputs: a viewer attached at 09:00 that never sent a key and
never sent a focus-out reads "person active" at 12:00, the same as one that typed two seconds ago.

So "focused" today means **"a typing attach is connected and its terminal has not said it lost the
focus"**. It has no age. Three ordinary situations keep it true with nobody there:

1. The window stays the focused window of its screen while the person is away from the keyboard, or
   reads another screen.
2. The outer terminal does not send focus reports at all (a multiplexer with focus events off, a
   terminal that ignores the request). The holder then never hears a focus-out, and the dispatcher
   cannot tell this case from the first: **which window the person looks at is a fact neither the
   holder nor the dispatcher can see.**
3. busmon's own attach: busmon hands its terminal to `agentbus attach <agent>`, a typing attach
   (`cmd/busmon/termpreview.go:243`, `:254-255`). A person who opens an agent from busmon "to look"
   is, for the holder, at its keyboard until he detaches.

## 3. What exists against it, and why it was not enough

| Mechanism | Where | Its gap |
|---|---|---|
| Focus notice: one desktop notice once the oldest waiting message is `dispatch.focus_notice` (30 s) old | `dispatch/focusnotify.go:28-78`, `config/keys.go:455` | Once per oldest message, on the desktop only (`notify-send`; nothing when it is absent, `:68-70`). Its text asks for what the person refuses: "leave the pane and it is woken at once" (`:73-74`). |
| Escalation to master after 10 minutes | `dispatch/decide.go:249-254`, `dispatch/loop.go:133` | Master cannot act: it never types into a peer's pane. It can only write to the person, who is the one not looking. |
| The wake's reason on the agent's page in busmon | `cmd/busmon/detail_agent.go:215-216` | One line on a detail page. `git grep -n -E 'pane focused\|FocusedViewers' d950c6b8e -- cmd/busmon` finds no other display: the agents list does not say "attached". |
| The attach itself | `cmd/agentbus/attach.go:274` draws one notice line, for held keys only (`holder/wire.go:165-172`) | The one screen the person is known to have open says nothing about messages waiting. |

None of them bounds the wait. The wait ends only when the person acts.

## 4. Design

### 4.1 Presence has an age (the holder writes it)

The dispatcher cannot see whether a person is there, and a better guess from outside would be one more
check of a negative. The decision moves to a fact the owner writes: the holder records, per typing
viewer, **the last time that viewer showed a person**: its attach, each key it sent, each focus-in.
Mouse and focus-out reports do not count (they are not typing today either, `holder/attach.go:245`).

- `ActivityInfo` gains `viewer_present_at` (ms, the newest of the typing viewers' times; omitted when
  none is attached). Additive: an older holder's reply has no such field, and the dispatcher then
  reads the presence as **unknown and keeps today's rule** (attached means active). Never the reverse.
- A new setting, `dispatch.focus_idle` (machine, duration, default per Q1): a focused viewer counts as
  a person only while its presence is younger than that.

`PersonActive` becomes: a draft stands, **or** a viewer typed within `person_quiet`, **or** a focused
viewer is attached whose presence is younger than `focus_idle`. Two things are unchanged on purpose:

- **A draft holds without limit.** Text a person typed and did not send is never typed over, whatever
  its age. That case is made visible instead (§4.3).
- **`focus_idle = 0` is today's behaviour**: an attached typing viewer always counts.

Both readers change together, the dispatcher's (`termhost/host.go:79`) and the holder's guard
(`holder/submit.go:63`): if only the dispatcher changed, it would attempt a wake that `Submit` still
refuses with `person_active`. One rule, two paths into it, one test each.

**The holder ages a person for a wake line only.** `Submit` is one request for three lines: the wake,
`/clear` and `/compact` (`dispatch/hostruntime.go:383`, `:391`, `:396`), and its frame names which
(`Submit.Kind`, `holder/wire.go:132-133`; the holder already reads it, `holder/submit.go:158`, `:166`).
Its check runs under the input lock (`holder/submit.go:113-117`): it is the last guard, and the only
one free of a race with a key. So `personActive` takes the line's kind: for the wake it applies
`focus_idle`; for `/clear`, `/compact` and **any kind it does not know** it is today's strict rule,
unchanged (an attached typing viewer not proven unfocused refuses, whatever its age).

### 4.2 The destructive lines keep the strict rule

`Focused` also guards `/clear` (`dispatch/clear.go:112`), `/compact` (`dispatch/compact.go:66`) and the
closing of a finished pop's pane (`dispatch/popdone.go:104`). A wake line in front of a person who is
reading costs nothing: the agent starts working. A `/clear` in front of him erases what he is reading,
and a closed pane takes it away. So the dispatcher's input carries two facts instead of one:

- `Focused` (unchanged meaning: any typing viewer attached and not proven unfocused, a draft, a recent
  key): read by clear, compact and pop-close, exactly as today. For `/clear` and `/compact` this is
  the outer of two guards, read before the lock; the inner one is the holder's strict check at
  `Submit` (§4.1), which this spec leaves as it is for those two lines. Pop-close does not go through
  `Submit` (it closes the terminal): the dispatcher's `Focused` is its one guard, today and after.
- `PersonAt` (the aged fact of §4.1): read by rule 8 for the wake line only, and by the last
  re-inspection before a wake is typed (`dispatch/loop.go:847`).

### 4.3 The person sees it where he is

- **In the attach** (optional step H2, Q3): while a wake for this terminal's agent waits on the
  person, the attach draws its one notice line: `3 messages wait for architect: it is woken after 2 min
  without a key`. With a draft standing: `3 messages wait for architect behind your unsent text: send
  it or erase it`. The text is fixed and built by the attach client from two numbers and one word; it
  never carries a message's text. How the holder learns it is §5.
- **In busmon's agents list:** a mark on the agent's row while a wake waits on a person there. The
  fact is already published and already polled: the dispatcher's `focus:<agent>` mark
  (`dispatch/focusnotify.go:16`, written fenced at `:55`) in the marks busmon reads every poll
  (`cmd/busmon/poll.go:195`). The row gains `attached · N waiting`; the wake's reason stays on the
  detail page.
- **The desktop notice says what will happen**, not what to do: `<project>: <agent> has N message(s)
  waiting. You are attached to its terminal: it is woken after <focus_idle> without a key.` With a
  draft: `… waiting behind unsent text in its input: send it or erase it.` With `focus_idle = 0`, the
  current text stays. It is still one notice per oldest message.
- **The wait reasons say which case it is:** rule 8's reason becomes `person at the terminal`,
  `unsent text in the input` or (strict rule, older holder) `pane focused`. `focusNotice` and busmon's
  mark match the three by prefix today (`dispatch/focusnotify.go:38-39`, `dispatch/decide.go:336`): the
  step that renames them updates both lists and tests each reason through the notice.

### 4.4 How a wake resumes

Nothing new is needed. The dispatcher re-inspects the pane at every pass and again right before it
types (`dispatch/loop.go:847`). Once the last key is older than `focus_idle` and no draft stands, rule
8 no longer applies and the next pass wakes the agent; `Submit` takes the input lock, and keys that
arrive during it are held and replayed as today (`holder/hold.go`). A person who starts typing again
is `PersonAt` again at his first key.

### 4.5 Attach stays a typing attach (Q2)

With §4.1 an attach left open no longer hides the agent, which is what the person asked for. Opening
read-only by default would add a mode switch (a key to take the keyboard, a viewer that changes kind
on the wire) to protect against a case that is then already bounded, and it would put one more
keystroke before every answer to a client's prompt, which is what attach is for. Not proposed; Q2
lets the person choose otherwise. `agentbus attach --observe` exists today for a pure look
(`cmd/agentbus/attach.go:375`).

### 4.6 The guarantee and its limits

**Guarantee:** the dispatcher never types a line into a pane whose input holds text a person typed and
did not send, nor within `dispatch.person_quiet` of a person's key.

It depends on: the holder seeing every viewer byte before the program does (`holder/attach.go:246-253`)
and `Submit` holding the input lock (`holder/submit.go:117`). The 3 s quiet and the new `focus_idle` are
**timing heuristics, best effort**: they infer a person from the age of a key.

Not covered, each with its test:

| Input | What happens | Test |
|---|---|---|
| A person reads the screen and touches no key for longer than `focus_idle` | the wake line is typed in front of him; the agent starts working | presence older than the setting, no draft: wake attempted |
| The same, for `/clear` and `/compact` | never typed while a typing viewer is attached: refused by the dispatcher's `Focused` and, under the lock, by the holder's `Submit` (§4.1, §4.2) | dispatcher: each of the two with an idle attached viewer, no attempt; holder: a `Submit` of each kind on an idle attached viewer answers `person_active` |
| The same, for pop-close | never closed while a typing viewer is attached; one guard, the dispatcher's `Focused` (no `Submit` on this path) | an idle attached viewer: the pane is not closed |
| A `Submit` whose kind the holder does not know | strict rule | an unknown kind on an idle attached viewer: refused |
| A person's first key lands in the same instant as the wake | the key is held during `Submit` and replayed after (existing hold) | existing hold tests; one new: a key at presence = `focus_idle` exactly |
| An older holder (no `viewer_present_at`) | strict rule, as today | a reply without the field: attached means active |
| The holder's clock steps | presence is compared on the holder's monotonic clock, as `InputMono` is (`termhost/host.go:66-69`) | a wall-clock jump does not age or refresh a presence |
| An observer | never counts, today and after | unchanged tests |
| A terminal that sends no focus reports | bounded by `focus_idle` like any other; before, unbounded | a viewer that never sends a focus frame: woken after the delay |

## 5. Authority: who may make the attach show a notice (step H2 only)

Step H2 adds one holder request, `WakeHeld{term, waiting, draft}`, sent by the dispatcher when it
defers a wake on `PersonAt`, and cleared when it no longer does. The holder forwards it to that
terminal's typing viewers as a control frame; the attach client draws the fixed line. Nothing is
written to the program's input: it is not a pane write, and no second pane writer appears.

| Question | Answer |
|---|---|
| Who matches | the same callers as `Submit`: a process of the same user (`CheckSameUser`, `holder/peer.go:32`) that is **not** inside one of the holder's terminals. By name: the dispatcher (the intended caller), busmon, a shell of the person's. Every agent (each entry of `bus.ACLRoles` that runs in a terminal) is in-tree and refused, the way it is refused a submit (`holder/server.go:427`) or a typing attach (`:435`). |
| What names or proves the caller | the peer's pid and uid as the kernel reports them on the socket (`holder/peer.go:11-13`), then the holder's own in-tree test (`holder/server.go:296-298`, S2b); no argument, no environment variable |
| Who can write that input | nobody writes the pid. The in-tree test is as strong as S2b is for `Submit`: a process that leaves its terminal's tree passes both, and this request adds nothing to what such a process could already do with `Submit` |
| What a forged one could do | show a false count on the person's attach line. It cannot type, wake, hold or release anything. The numbers are clamped (0 to 999) and the text is the client's. |
| Under the planned stages (broker ACL users, kernel fence) | unchanged: the request goes over the holder's socket, which neither stage opens to agents |

H1 and D1 grant nothing: they narrow when a wake is deferred and add no caller, key or rule.

## 6. Questions for the person

The first option of each is the recommendation.

**Q1. After how long without a key may an agent be woken in a terminal you are attached to?**
- **A (recommended): 2 minutes.** Long enough to read a screen; an agent is never hidden longer than that unless you left unsent text in its input.
- B: 30 seconds. Faster, and the wake line appears more often while you are still reading.
- C: never (today's rule), with the clearer notice and the mark in busmon only. The three hours of 2026-12-20 can happen again; you would see it sooner.

**Q2. Should attach open read-only by default?**
- **A (recommended): no.** With Q1 answered A or B an idle attach no longer blocks anything, and a typing attach is what answering a prompt needs. `--observe` stays for a pure look.
- B: yes, from busmon only: it opens an observer, and a key takes the keyboard. One more step to build, one more keystroke before each answer.

**Q3. A line in the attach itself that says messages are waiting?**
- **A (recommended): yes** (step H2). It is the one screen you are known to be looking at.
- B: no: the mark in busmon and the desktop notice are enough.

## 7. Steps

Sized for one coder session each. `K` = `config/keys.go` (the hot file).

| Step | Content | Section | Depends on |
|---|---|---|---|
| H1 | holder: presence time per typing viewer; `viewer_present_at` in the activity reply; `personActive` aged by `dispatch.focus_idle` for a wake line only, strict for the other kinds; the setting | §4.1, §4.6 | Q1 |
| D1 | dispatcher: `PersonAt` beside `Focused`; rule 8 and the pre-type re-inspection read `PersonAt`; clear, compact, pop-close keep `Focused`; the three wait reasons; the notice texts | §4.2, §4.3, §4.4 | H1 |
| B1 | busmon: the mark on the agents row from the `focus:<agent>` mark | §4.3 | D1 (the reasons) |
| H2 | holder request `WakeHeld`, the attach's notice line, the dispatcher's two calls | §4.3, §5 | D1, Q3 |
| O1 | `agentbus attach --observe` from busmon behind a key | §4.5 | Q2 = B only |

File overlap (● writes):

| File | H1 | D1 | B1 | H2 |
|---|---|---|---|---|
| `config/keys.go` (K), the settings golden count | ● | | | |
| `holder/attach.go`, `holder/submit.go`, `holder/reply.go`, `holder/host.go` | ● | | | ● (`attach.go`) |
| `termhost/host.go` | ● | | | |
| `dispatch/hostruntime.go`, `dispatch/decide.go`, `dispatch/focusnotify.go`, `dispatch/loop.go` | | ● | | ● (`focusnotify.go`) |
| `dispatch/clear.go`, `dispatch/compact.go`, `dispatch/popdone.go` | | (read only: tests added, no edit) | | |
| `cmd/busmon/agents.go`, its golden files | | | ● | |
| `holder/wire.go`, `holder/server.go`, `holder/client.go`, `cmd/agentbus/attach.go` | | | | ● |
| `docs/operator-notes.d/attach-never-blocks.md` (new) | ● | | | |

Order: **H1**, then **D1**; then **B1 ∥ H2** on disjoint files except `dispatch/focusnotify.go` and
`holder/attach.go`, which H2 edits after D1 and H1 have merged. `K` is written by H1 alone. H1 changes
the holder, which serves every agent's terminal: its PR is in the risky paths (two reviewers), and it
ships with the holder's own drain, never by killing the holder.

Tests each step owes (one per path into the rule):

- H1: presence set at attach, refreshed by a key and by a focus-in, not by a mouse report or a
  focus-out; `personActive` at `focus_idle` minus and plus one tick, with and without a draft, with an
  observer only, with two viewers (the newest presence wins); `focus_idle = 0`; the reply's field
  present, and absent with no typing viewer; on an idle attached viewer a `Submit` of the **wake**
  line lands, and a `Submit` of `/clear`, of `/compact` and of an unknown kind is each refused
  `person_active`; with a draft every kind is refused; a wake at `focus_idle = 0` is refused.
- D1: each row of §4.6; a reply without the field keeps the strict rule; each of the three reasons
  through `focusNotice` (set, repeated, cleared) and through the escalation; the notice text for each
  case and for `focus_idle = 0`.
- B1: the row with and without the mark, with a draft, at the list's narrow width; a golden.
- H2: the request from the dispatcher shown on the attach line; refused from inside an agent's tree;
  a count over 999; cleared when the wake lands; an observer gets none; an older attach client that
  does not know the frame ignores it.

## 8. Out of scope

- Typing a wake into a pane whose input holds a person's unsent text, under any delay.
- A key in the attach to "yield" or "wake now": the person asked not to have to do anything.
- Telling whether the person is looking at the window: no source the holder or the dispatcher can read.
- Changing what master does on an escalation: it still cannot type into a peer's pane.
