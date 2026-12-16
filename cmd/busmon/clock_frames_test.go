package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// compose-input-latency step 2 (§4 B): a frame whose only cause is time
// recomputes no data (R2), and while a text field owns the keyboard the
// clock's frames come at most once a second (R3). Held by counters, by
// equality with the full path, and by the armed delays, never a clock (§7).

// animatedShell is the shell with every fade source the fixture can hold:
// master's open ask (its word fades), coder pulsing (working, its pane seen
// running a turn), and the anthropic gauge sliding after a moved window.
// Two calls build two models that share nothing.
func animatedShell(t *testing.T, fullPath bool) Model {
	t.Helper()
	withPalette(t, "dark", false, 1<<24)
	m := newShell(shellConfig{project: "agent-bus-monitor", self: "charlie", settings: busmonSettings{Fade: true}})
	m.cfg.fullPath = fullPath
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = step(t, m, tailMsg{events: shellEvents(shellNow)})
	m = pollAgain(t, m, shellFixture(shellNow), shellNow)
	s := shellFixture(shellNow)
	s.agents["coder"].obsBusy, s.agents["coder"].obsAt = true, shellNow
	w := s.budgets["anthropic"]
	w.Windows = append(w.Windows[:0:0], w.Windows...)
	w.Windows[0].UsedPct += 20
	s.budgets["anthropic"] = w
	m = pollAgain(t, m, s, shellNow.Add(time.Second))
	if !m.sig.fading || !pulsing(m.snap.agents["coder"], m.now) {
		t.Fatalf("the fixture does not animate: fading %v", m.sig.fading)
	}
	return m
}

// R2: a fade frame and a motion frame run no refresh.
func TestClockFramesSkipTheRefresh(t *testing.T) {
	pinLocal(t)
	m := animatedShell(t, false)
	_ = m.View()
	r := m.cache.refreshes
	for i := range 5 {
		m = step(t, m, fadeMsg(m.now.Add(100*time.Millisecond)))
		m = step(t, m, motionTickMsg{gen: m.motion.gen, at: m.now.Add(time.Duration(i) * time.Millisecond)})
		_ = m.View()
	}
	if m.cache.refreshes != r {
		t.Errorf("clock frames ran %d refreshes, want none", m.cache.refreshes-r)
	}
}

// R2's proof that nothing froze: every frame of a run of fade frames, with a
// poll a second as live, is cell for cell what the full path (a refresh each
// frame) draws: on the shell, with the Agents panel unfolded (the rows'
// fade), and on the Usage page (its gauge and shimmer in the page body),
// where the frames must also move.
func TestFadeFrameEqualsTheFullPath(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		page  string
		open  func(Model) Model
		moves bool
	}{
		{"shell", func(m Model) Model { return m }, false},
		{"agents unfolded", unfoldAgents, true},
		{"usage", func(m Model) Model { return keys(t, m, 'U') }, true},
	} {
		page := c.page
		fast, full := animatedShell(t, false), animatedShell(t, true)
		if fast.feed == full.feed || fast.motion == full.motion {
			t.Fatal("the twins share state")
		}
		fast, full = c.open(fast), c.open(full)
		start := fast.now
		levels, frames := map[int]bool{}, map[string]bool{}
		for i := 1; i <= 25; i++ {
			at := start.Add(time.Duration(i) * 100 * time.Millisecond)
			var msg tea.Msg = fadeMsg(at)
			if i%10 == 0 {
				busy := func() snapshot { // one each: the twins share no agent
					snap := shellFixture(shellNow)
					snap.agents["coder"].obsBusy, snap.agents["coder"].obsAt = true, at
					return snap
				}
				fast, full = pollAgain(t, fast, busy(), at), pollAgain(t, full, busy(), at)
			}
			fast, full = step(t, fast, msg), step(t, full, msg)
			if a, b := fast.View().Content, full.View().Content; a != b {
				t.Fatalf("%s, frame %d: the fade frame differs from the full path's\nfast:\n%s\nfull:\n%s", page, i, fast.grid().plain(), full.grid().plain())
			}
			levels[fadeLevel(at)] = true
			frames[fast.View().Content] = true
		}
		if len(levels) < 3 {
			t.Errorf("%s: the run crossed %d fade levels, want the fade to move", page, len(levels))
		}
		if c.moves && len(frames) < 3 {
			t.Errorf("%s: %d distinct frames, want the fade drawn", page, len(frames))
		}
		if fast.cache.refreshes >= full.cache.refreshes {
			t.Errorf("%s: the fast twin refreshed %d times, the full %d", page, fast.cache.refreshes, full.cache.refreshes)
		}
	}
}

// armedTicks records the delays the fade and the motion arm, for one Update.
func armedTicks(t *testing.T) *[]time.Duration {
	t.Helper()
	var got []time.Duration
	oldF, oldM := fadeTick, motionTick
	t.Cleanup(func() { fadeTick, motionTick = oldF, oldM })
	fadeTick = func(d time.Duration, f func(time.Time) tea.Msg) tea.Cmd { got = append(got, d); return tea.Tick(d, f) }
	motionTick = func(d time.Duration, f func(time.Time) tea.Msg) tea.Cmd { got = append(got, d); return tea.Tick(d, f) }
	return &got
}

// R3: while a text field owns the keyboard (the message window, the
// message line, a filter) the fade frame arms at one second, the motion
// frame too; with none, or a dialog over the window, 100 and 50 ms.
func TestClockFramesSlowWhileTyping(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name   string
		open   func(m *Model)
		typing bool
	}{
		{"no field", func(*Model) {}, false},
		{"the message window", func(m *Model) { m.openMessageCompose("", "coder") }, true},
		{"the message line", func(m *Model) { m.ui.line = lineMessage }, true},
		{"a filter", func(m *Model) { m.ui.line = lineFilter }, true},
		{"a dialog over the window", func(m *Model) {
			m.openMessageCompose("", "coder")
			m.ui.dialog = &confirmDialog{}
		}, false},
	} {
		m := animatedShell(t, false)
		c.open(&m)
		if m.typing() != c.typing {
			t.Fatalf("%s: typing %v, want %v", c.name, m.typing(), c.typing)
		}
		got := armedTicks(t)
		m.sig.fading = false
		m = step(t, m, fadeMsg(m.now.Add(100*time.Millisecond)))
		m.motion.armed = false
		m.motion.trans["probe"] = transition{Start: m.now, Strip: true} // live from now (the strip's run)
		_ = m.motion.cmd(m.now, m.clockFrame(motionFrame))
		want := []time.Duration{fadeFrame, motionFrame}
		if c.typing {
			want = []time.Duration{time.Second, time.Second}
		}
		if len(*got) != 2 || (*got)[0] != want[0] || (*got)[1] != want[1] {
			t.Errorf("%s: armed %v, want %v", c.name, *got, want)
		}
	}
}

// A fade frame at which an agent ages out of the Agents panel (dormant)
// would list other rows: that frame takes the full refresh, and draws what
// the full path draws; the next one, the roster unchanged, none.
func TestFadeFrameRosterChangeRefreshes(t *testing.T) {
	pinLocal(t)
	at := shellNow.Add(2 * time.Second)
	sleepy := func() snapshot {
		s := shellFixture(shellNow)
		s.agents["coder"].obsBusy, s.agents["coder"].obsAt = true, at
		s.agents["sleeper"] = &agentState{state: "idle", stateAt: at.Add(-time.Hour), lastSeen: at.Add(-dormantAfter + 50*time.Millisecond), registered: true}
		return s
	}
	fast, full := animatedShell(t, false), animatedShell(t, true)
	fast, full = unfoldAgents(pollAgain(t, fast, sleepy(), at)), unfoldAgents(pollAgain(t, full, sleepy(), at))
	if !strings.Contains(fast.lists.agentNames, "sleeper") {
		t.Fatalf("the sleeper is not listed: %q", fast.lists.agentNames)
	}
	r := fast.cache.refreshes
	for i, d := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond} {
		fast, full = step(t, fast, fadeMsg(at.Add(d))), step(t, full, fadeMsg(at.Add(d)))
		if a, b := fast.View().Content, full.View().Content; a != b {
			t.Fatalf("frame %d: differs from the full path's\nfast:\n%s\nfull:\n%s", i, fast.grid().plain(), full.grid().plain())
		}
	}
	if strings.Contains(fast.lists.agentNames, "sleeper") {
		t.Errorf("the sleeper is still listed: %q", fast.lists.agentNames)
	}
	if got := fast.cache.refreshes - r; got != 1 {
		t.Errorf("%d refreshes over the two frames, want 1 (the roster's change)", got)
	}
}
