package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// spinArm is one frame the spinner armed: its delay and its message.
type spinArm struct {
	d   time.Duration
	msg tea.Msg
}

// spinArms records every spinner frame armed; the program never runs them:
// a test feeds a frame's message back itself.
func spinArms(t *testing.T) *[]spinArm {
	t.Helper()
	var got []spinArm
	old := chatSpinTick
	t.Cleanup(func() { chatSpinTick = old })
	chatSpinTick = func(d time.Duration, f func(time.Time) tea.Msg) tea.Cmd {
		got = append(got, spinArm{d: d, msg: f(shellNow)})
		return nil
	}
	return &got
}

// spinShell is the chat's fixture shell with animations on, as busmon's
// default is.
func spinShell(t *testing.T) Model {
	t.Helper()
	m := chatShell(t, 120, 40, &fakeWriter{}, t.TempDir())
	m.cfg.settings.Animations = true
	return m
}

// withAgent is the shell after a poll where agent's record is set by edit.
func withAgent(t *testing.T, m Model, agent string, edit func(a *agentState)) Model {
	t.Helper()
	snap := shellFixture(shellNow)
	for _, a := range snap.agents {
		a.judgedAt = shellNow
	}
	edit(snap.agents[agent])
	return step(t, m, pollMsg{snap: snap, at: shellNow})
}

// chatStatusText is the rule above the chat's input, as drawn.
func chatStatusText(t *testing.T, m Model) string {
	t.Helper()
	for _, l := range paneText(m) {
		if strings.Contains(l, " "+m.ui.compose.chat.agent+" "+GlyphNone+" ") {
			return l
		}
	}
	t.Fatalf("no status line in the chat:\n%s", strings.Join(paneText(m), "\n"))
	return ""
}

// T§7, plan §6: the status line says the agent's state, from the states the
// model has, each with its mark; offline with no registration or a stale
// observation.
func TestChatStatusLineSaysTheAgentsState(t *testing.T) {
	spinArms(t)
	for _, c := range []struct {
		name string
		edit func(a *agentState)
		want string
	}{
		{"working, since its declaration", func(a *agentState) { a.state, a.stateAt = "working", shellNow.Add(-12*time.Second) }, chatSpinFrames[0] + "  coder " + GlyphNone + " working " + GlyphNone + " 12s"}, // the wave, two spaces (chat v2.1 §2)
		{"a decision the person owes", func(a *agentState) { a.state = "waiting" }, GlyphGate + " coder " + GlyphNone + " needs your decision"},
		{"a wait the person answered", func(a *agentState) {
			a.state, a.stateAt, a.answeredAt = "waiting", shellNow.Add(-time.Hour), shellNow.Add(-time.Minute)
		}, GlyphDone + " coder " + GlyphNone + " answered"},
		{"blocked", func(a *agentState) { a.state = "blocked" }, GlyphChallenge + " coder " + GlyphNone + " blocked"},
		{"idle", func(a *agentState) { a.state = "idle" }, GlyphIdle + " coder " + GlyphNone + " idle"},
		{"done", func(a *agentState) { a.state = "done" }, GlyphDone + " coder " + GlyphNone + " done"},
		{"not registered", func(a *agentState) { a.registered = false }, GlyphIdle + " coder " + GlyphNone + " offline"},
		{"a stale observation", func(a *agentState) { a.obsAt = shellNow.Add(-time.Hour) }, GlyphIdle + " coder " + GlyphNone + " offline"},
		{"a fresh observation", func(a *agentState) { a.obsAt = shellNow.Add(-5 * time.Second) }, " coder " + GlyphNone + " working " + GlyphNone + " 2m"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := openChat(t, spinShell(t), "coder")
			m = withAgent(t, m, "coder", c.edit)
			if got := chatStatusText(t, m); !strings.Contains(got, c.want) {
				t.Errorf("status line %q, want %q", got, c.want)
			}
		})
	}
}

// T§7: one chain. Opening the chat on a working agent arms one frame, at
// 140 ms (chat v2.1 §2) though the chat's input owns the keyboard (plan §9 Q1, A); a frame
// moves the spinner and arms the next; a frame redraws the top over the kept
// base, never the thread's rows nor the markdown, and refreshes nothing.
func TestChatSpinnerOneChainAndOnlyTheTop(t *testing.T) {
	arms := spinArms(t)
	m := openChat(t, spinShell(t), "coder")
	if len(*arms) != 1 || (*arms)[0].d != chatSpinFrame {
		t.Fatalf("after the open: %d frames armed %v, want one at %v", len(*arms), *arms, chatSpinFrame)
	}
	if !m.typing() {
		t.Fatalf("the chat's input should own the keyboard")
	}
	ch := m.ui.compose.chat
	_ = m.View()
	bases, refreshes, renders, rows := m.cache.bases, m.cache.refreshes, markdownRenders.Load(), len(ch.rows)
	before := chatStatusText(t, m)
	const n = 51 // a frame past a full turn: the glyph drawn differs from the first
	for i := range n {
		last := (*arms)[len(*arms)-1].msg
		m = step(t, m, last)
		if len(*arms) != i+2 {
			t.Fatalf("frame %d: %d frames armed, want %d (one per frame taken)", i, len(*arms), i+2)
		}
		if !m.fieldEdited {
			t.Fatalf("frame %d: the base was not kept", i)
		}
		_ = m.View()
	}
	if m.cache.bases != bases || m.cache.refreshes != refreshes || markdownRenders.Load() != renders || ch.dirty || len(ch.rows) != rows {
		t.Errorf("%d frames: %d bases drawn (was %d), %d refreshes (was %d), %d markdown renders (was %d), dirty %v, %d rows (was %d)",
			n, m.cache.bases, bases, m.cache.refreshes, refreshes, markdownRenders.Load(), renders, ch.dirty, len(ch.rows), rows)
	}
	if m.spin.frames != n || m.spin.frame != n%len(chatSpinFrames) {
		t.Errorf("%d frames taken, frame %d; want %d and %d", m.spin.frames, m.spin.frame, n, n%len(chatSpinFrames))
	}
	if after := chatStatusText(t, m); after == before || !strings.Contains(after, chatSpinFrames[m.spin.frame]+"  coder") {
		t.Errorf("the spinner did not move: %q then %q", before, after)
	}
}

// T§7: closing the chat stops the chain; its frame in flight is dropped and
// re-arms nothing. Ten opens and closes arm one frame each, never two at once.
func TestChatSpinnerStopsOnCloseAndDropsStaleFrames(t *testing.T) {
	arms := spinArms(t)
	m := spinShell(t)
	for i := range 10 {
		m = openChat(t, m, "coder")
		if len(*arms) != i+1 {
			t.Fatalf("open %d: %d frames armed, want %d", i, len(*arms), i+1)
		}
		inflight := (*arms)[i].msg
		m = keys(t, m, kEsc)
		if m.ui.compose != nil {
			t.Fatalf("open %d: the chat is still open", i)
		}
		frame := m.spin.frame
		m = step(t, m, inflight)
		if len(*arms) != i+1 || m.spin.frame != frame {
			t.Fatalf("close %d: the old frame armed %d (want %d) or moved the spinner (%d → %d)", i, len(*arms), i+1, frame, m.spin.frame)
		}
	}
}

// T§7: no frame while the agent does not work, and the chain stops when it
// stops working; back at work, one new chain.
func TestChatSpinnerFollowsTheAgentsState(t *testing.T) {
	arms := spinArms(t)
	m := openChat(t, spinShell(t), "ui-grok") // idle
	if len(*arms) != 0 {
		t.Fatalf("an idle agent: %d frames armed", len(*arms))
	}
	m = keys(t, m, kEsc)
	m = openChat(t, m, "coder") // working
	if len(*arms) != 1 {
		t.Fatalf("a working agent: %d frames armed, want 1", len(*arms))
	}
	inflight := (*arms)[0].msg
	m = withAgent(t, m, "coder", func(a *agentState) { a.state = "idle" })
	m = step(t, m, inflight)
	if len(*arms) != 1 {
		t.Fatalf("the agent went idle: %d frames armed, want still 1", len(*arms))
	}
	m = withAgent(t, m, "coder", func(a *agentState) {})
	if len(*arms) != 2 {
		t.Fatalf("back at work: %d frames armed, want 2", len(*arms))
	}
	m = step(t, m, inflight) // the first chain's frame, still stale
	if len(*arms) != 2 {
		t.Fatalf("the first chain's frame re-armed: %d frames", len(*arms))
	}
}

// T§7: a static spinner, no frame, where it must not move: the blocks not drawn
// (the * fallback), animations off (a static ●, plan §10).
func TestChatSpinnerStaticWhereItMustNotMove(t *testing.T) {
	for _, c := range []struct {
		name  string
		set   func(t *testing.T, m *Model)
		glyph string
	}{
		{"ASCII", func(t *testing.T, m *Model) { withRendering(t, finedraw.ModeASCII) }, "*"},
		{"animations off", func(t *testing.T, m *Model) { m.cfg.settings.Animations = false }, GlyphWorking}, // plan §10: a static ●, not a frame
	} {
		t.Run(c.name, func(t *testing.T) {
			arms := spinArms(t)
			m := spinShell(t)
			c.set(t, &m)
			m = openChat(t, m, "coder")
			if len(*arms) != 0 {
				t.Errorf("%d frames armed, want none", len(*arms))
			}
			if got := chatStatusText(t, m); !strings.Contains(got, c.glyph+" coder "+GlyphNone+" working") {
				t.Errorf("status line %q, want the static %q", got, c.glyph)
			}
		})
	}
}

// T§13's sizes: the chat on a working agent, one spinner frame taken, its
// status line above the input.
func TestChatStatusGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			withPalette(t, "dark", false, 1<<24)
			arms := spinArms(t)
			m := chatShell(t, size[0], size[1], &fakeWriter{}, t.TempDir())
			m.cfg.settings.Animations = true
			m = openChat(t, m, "coder")
			m = step(t, m, (*arms)[0].msg)
			m.paint = newPainter(th)
			base := fmt.Sprintf("chat-status-%dx%d-dark", size[0], size[1])
			checkGolden(t, base+".txt", m.grid().plain()+"\n")
			checkGolden(t, base+".ansi", m.View().Content+"\n")
		})
	}
}

// A 16-colour terminal (tmux reports 256 colours) still spins: a frame
// changes a glyph, not a colour (live check on the demo bus, where the
// palette is 16 colours).
func TestChatSpinnerSpinsInSixteenColours(t *testing.T) {
	withPalette(t, "dark", false, 256)
	if th.Animated() {
		t.Fatalf("the fixture's palette animates: the test needs one that does not")
	}
	arms := spinArms(t)
	openChat(t, spinShell(t), "coder")
	if len(*arms) != 1 {
		t.Fatalf("%d frames armed under 16 colours, want 1", len(*arms))
	}
}
