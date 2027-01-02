package main

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The signal inventory (busmon Charm spec, "Signals"): every one driven by
// the snapshot and the tick, none by a draw. The bell rings once per new
// ask id, new observed-prompt episode and stuck screen, unless
// bell = false; the waiting fade is a fadeMsg scheduled only while an agent
// waits, with fade on and a palette that has the shades; the reminder after
// PopupAfter, never over the compose window or another dialog.

// signalState is what the signals remember, behind a pointer like the lists.
type signalState struct {
	rung          map[string]string // agent -> what it was rung for: its prompt's or its stuck screen's since, or its status's time
	rungAsks      map[string]bool   // ask ids rung for
	bells         int               // bells rung (what the tests count)
	sounds        int               // sounds played (sound.go)
	started       time.Time         // the first poll: the U page's skeleton shows for skeletonFor after it
	tourHold      bool              // a bell rang on this update: the tour waits for the next
	tourShown     bool              // the tour opened by itself this session
	fading        bool              // a fadeMsg is scheduled
	keyAt         time.Time         // the person's last key or paste (keyClock): R3's second for the chat pulse
	visitRecorded bool              // the first poll recorded this visit
	cache         *busmonCache
	readDirty     bool      // a read mark waits for the cache's save
	seenPending   []string  // report notices the person opened, for {p}:seen
	mergeDueAt    time.Time // busmon's last due mark of the merge queue (merge_said.go)
	// mergeOwn are the merge yeses this busmon sent, by bus.MergeSaidField
	// (merge_yes.go): only the shell's goroutine reads or writes them.
	mergeOwn map[string]bus.MergeAsk
}

func newSignals(c *busmonCache) *signalState {
	return &signalState{rung: map[string]string{}, rungAsks: map[string]bool{}, mergeOwn: map[string]bus.MergeAsk{}, cache: c}
}

// ring decides the signals after a poll, as busmon always has: one per new
// ask id (its waiting declaration covered), per observed-prompt episode (its
// since), per stuck screen; a declared wait alone rings nothing. It returns the
// events they are (busmon-sounds): prompt for a blocked pane, decision for
// the rest.
func (m *Model) ring() []string {
	s := m.sig
	var events []string
	ring := func(e string) {
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	seen := map[string]bool{}
	for _, n := range asksFor(m.snap.agents) {
		seen[n] = true
		a := m.snap.agents[n]
		key, event := "status:"+a.stateAt.String(), "decision"
		switch {
		case promptBlocked(a): // one ring per blocked episode of its tab
			key, event = "prompt:"+a.obsSince.String(), "prompt"
		case screenStuck(a): // one per screen, whatever is declared over it
			key = "stuck:" + a.obsScreenSince.String()
		}
		switch {
		case a.askID != "":
			if !s.rungAsks[a.askID] {
				s.rungAsks[a.askID] = true
				ring("decision")
			}
			s.rung[n] = key
		case s.rung[n] != key:
			s.rung[n] = key
			ring(event)
		}
	}
	for n := range s.rung {
		if !seen[n] {
			delete(s.rung, n)
		}
	}
	return events
}

// bell is the terminal bell, written raw (a terminal marks the tab even when it
// is hidden).
func (m *Model) bell() tea.Cmd {
	m.sig.bells++
	return tea.Raw("\a")
}

// animated: the waiting word fades, the U page shimmers, a gauge slides, a
// notice fades in or the chat's LEDs pulse now. The pulse needs no true
// colour: its levels have colours, or glyphs, on every palette.
func (m *Model) animated() bool { return m.chatPulsing() || m.fadeOthers() }

// fadeOthers: an animation other than the chat's pulse is due, each of them
// on true colour only.
func (m *Model) fadeOthers() bool {
	if !m.cfg.settings.Fade || !th.Animated() {
		return false
	}
	if len(asksFor(m.snap.agents)) > 0 || m.tokensSkeleton() || m.barView().moving() || m.notice.cur != nil {
		return true
	}
	for _, a := range m.snap.agents {
		if pulsing(a, m.now) {
			return true
		}
	}
	return false
}

// fadeTick arms a fade frame (tea.Tick; a test reads its delay).
var fadeTick = tea.Tick

// typing: a text field owns the keyboard (the message window or its file
// field, the message line or a reply, a filter), no dialog or popup over it
// (the owners Model.key serves first). The coming chat counts once built.
func (m *Model) typing() bool {
	u := &m.ui
	if u.dialog != nil || u.about != nil || u.wt != nil || u.pausePopup != nil || u.merge != nil || u.promote != nil ||
		u.acl != nil || u.base != nil || m.cleanupOn() || u.reminder != nil || u.askChoose != nil || u.del != nil || m.settingsCapturing() != nil {
		return false
	}
	switch m.mode() {
	case ModeCompose, ModeComposeFile, ModeFilter, ModeInput:
		return true
	}
	return false
}

// clockFrame is a clock-driven frame's delay: d, or a second while the
// person types (compose-input-latency R3), so a key never waits behind
// frames that only move the clock.
func (m *Model) clockFrame(d time.Duration) time.Duration {
	if m.typing() && d < time.Second {
		return time.Second
	}
	return d
}

// scheduleFade schedules the next fade frame while one is due and none is.
func (m *Model) scheduleFade() tea.Cmd {
	if m.ui.idle { // no fade frame under the idle view (§6), but the breath's own, when set under 1 s
		if m.sig.fading || !m.idleFrames() {
			return nil
		}
		m.sig.fading = true
		return fadeTick(idleBreathFrame, func(t time.Time) tea.Msg { return fadeMsg(t) })
	}
	if !m.animated() || m.sig.fading {
		return nil
	}
	m.sig.fading = true
	return fadeTick(m.fadeDelay(), func(t time.Time) tea.Msg { return fadeMsg(t) })
}

// keyClock is the clock a key's time is read from (a test pins it).
var keyClock = time.Now

// keyed records the person's key or paste: the chat pulse keeps R3's second
// for a second after it.
func (m *Model) keyed() { m.sig.keyAt = keyClock() }

// fadeDelay is the next fade frame's delay. The chat's pulse, with no key in
// the last second, arms the next pulse frame's start, so each frame is drawn
// at its start and held its 160 ms (fadeFrame's 100 ms too when another
// animation runs and no field owns the keyboard). Otherwise fadeFrame, or a
// second while a field owns the keyboard (compose-input-latency R3): master's
// choice B (1797702293695-0), the pulse at full speed again a second after
// the last key.
func (m *Model) fadeDelay() time.Duration {
	quiet := m.sig.keyAt.IsZero() || keyClock().Sub(m.sig.keyAt) >= time.Second
	if !m.chatPulsing() || !quiet {
		return m.clockFrame(fadeFrame)
	}
	p := pulseFrame.Milliseconds()
	next := time.Duration(p-m.now.UnixMilli()%p) * time.Millisecond
	if !m.typing() && m.fadeOthers() {
		return min(fadeFrame, next)
	}
	return next
}

// afterPoll are the signals of a new snapshot.
func (m *Model) afterPoll() tea.Cmd {
	var cmds []tea.Cmd
	if events := m.ring(); len(events) > 0 {
		if cmd, signalled := m.signal(events); signalled {
			m.sig.tourHold = true // the tour never opens over a bell or a sound
			cmds = append(cmds, cmd)
		}
	}
	cmds = append(cmds, m.scheduleFade(), m.recordVisit(), m.readWaitScreens())
	return tea.Batch(cmds...)
}

// afterUpdate opens what waited for the person to be free: the reminder.
func (m *Model) afterUpdate() tea.Cmd {
	if m.width == 0 {
		m.cleanupSync() // nothing is drawn: what it showed is no longer shown
		return nil
	}
	m.maybeTour()
	var frames tea.Cmd
	if m.notice.advance(m.now, m.noticeHeld()) { // its frames, from the moment it shows
		frames = m.scheduleFade()
	}
	var save tea.Cmd
	m.cleanupSync()      // the cleanup table follows its ask, before the chat under it comes back
	m.chatResume()       // the chat a page or a dialog suspended, once they are closed (chat-v3-plan §2.1)
	chat := m.chatSync() // before the save: nothing it reads is saved
	m.chatEndsSync()
	if c := m.chatState(); c != nil {
		m.chatCardSync(c) // after all that may be over it, or change it
	}
	if m.sig.readDirty {
		m.sig.readDirty = false
		save = m.saveCache("local busmon cache not saved")
	}
	m.pruneReminder()
	reminder := m.maybeReminder()
	// The Board's motion frame: armed while a transition lives and none is
	// outstanding, never at rest (a column change's fade, board-plan-chat-r3 §1.3).
	return tea.Batch(chat, m.cardMark(), save, m.writeSeen(), reminder, m.mergeDue(), frames, m.motion.cmd(m.motion.Now(), m.clockFrame(motionFrame)))
}

// seenWriter is the writer's read receipt (report-one-row §5 B), optional so
// a writer without it keeps working.
type seenWriter interface {
	MarkSeen(ctx context.Context, person string, ids ...string) error
}

// writeSeen sends the pending read receipts in a command; a failure is a
// header note, never retried: the local mark stays the person's state.
func (m *Model) writeSeen() tea.Cmd {
	ids := m.sig.seenPending
	m.sig.seenPending = nil
	w, ok := innerWriter(m.cfg.w).(seenWriter)
	if len(ids) == 0 || !ok || m.cfg.self == "" || m.readOnly() { // read-only: no receipt, quietly (readonly.go)
		return nil
	}
	ctx, self := m.cfg.ctx, m.cfg.self
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		cc, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		return cacheSavedMsg{err: w.MarkSeen(cc, self, ids...), note: "read receipt not written"}
	}
}

// recordVisit, once, at the first poll: it records this visit, the
// floor of what reads unread next time.
func (m *Model) recordVisit() tea.Cmd {
	s := m.sig
	if s.visitRecorded {
		return nil
	}
	s.visitRecorded = true
	m.cache_().LastVisit = m.now.UnixMilli()
	return m.saveCache("last visit not saved")
}

// unreadEvents are the Activity entries still unread for the person.
func (m *Model) unreadEvents() []bus.Event {
	var out []bus.Event
	for _, fl := range m.feed.feed {
		if fl.sep || fl.mark != markUnread {
			continue
		}
		if len(fl.personNotices) == 0 {
			out = append(out, fl.ev)
			continue
		}
		for _, n := range append([]bus.Event{fl.ev}, fl.notices...) { // a report row: its notices to the person
			if slices.Contains(fl.personNotices, n.ID) && !m.feed.unread.read[n.ID] {
				out = append(out, n)
			}
		}
	}
	return out
}
