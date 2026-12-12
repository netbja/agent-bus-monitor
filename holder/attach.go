package holder

import (
	"github.com/netbja/agent-bus-monitor/termhost"
	"net"
	"strings"
	"time"

	"github.com/creack/pty"

	"github.com/netbja/agent-bus-monitor/screen"
)

// viewerQueue bounds a viewer's pending output chunks; a viewer that falls
// further behind is repainted from the emulator instead (spec 4.4, a slow
// viewer never blocks a program).
const viewerQueue = 256

// viewer is one attach (spec 4.6). An observer never types, never resizes
// and never counts as a person at the terminal.
type viewer struct {
	observe    bool
	focused    bool // focused from the moment it attaches, until a focus-out (spec 4.5)
	cols, rows int
	out        chan []byte // filtered output, in order
	ctl        chan []byte // the holder's control frames to it (hold notices)
	repaint    bool        // fell behind: its next write is a first paint
	filter     outputFilter
	in         inputScan // its input read as a stream (t.mu held)
	// painting: its first paint is being rendered (paint): output read
	// meanwhile waits in pend, behind the paint.
	painting bool
	pend     [][]byte
}

// addViewer registers v and queues its first paint, rendered from the
// emulator: what an empty outer terminal needs to show the screen.
func (t *terminal) addViewer(v *viewer) {
	t.mu.Lock()
	if t.viewers == nil {
		t.viewers = map[*viewer]bool{}
	}
	t.viewers[v] = true
	v.repaint = true // nothing reaches it before its first paint
	if t.holding && !v.observe {
		t.noticeTo(v)
	}
	if !v.observe && v.cols > 0 {
		t.activeViewer(v)
	}
	t.mu.Unlock()
	t.paint(v)
}

// paint gives v its first paint, rendered from the emulator only when the
// screen is caught up (holder hardening G1): the emulator's lock held, so
// the render is the screen at exactly the bytes read when v starts taking
// chunks again; the output read while it renders waits in v.pend, behind
// it. A screen that is not caught up within lagWait leaves v to repaint on
// its next write (lagging), or paints a notice instead of the screen
// (invalid, stuck: the live output follows). v is registered, marked
// repaint (fanOut skips it).
func (t *terminal) paint(v *viewer) {
	deadline := time.Now().Add(lagWait)
	for {
		if !t.lockEmu(time.Until(deadline)) {
			t.mu.Lock()
			st := t.screenState()
			if st == ScreenOK || st == ScreenLagging { // busy: v repaints on its next write
				t.mu.Unlock()
				return
			}
			t.paintNotice(v, st)
			t.mu.Unlock()
			return
		}
		t.mu.Lock()
		st := t.screenState()
		if st == ScreenOK {
			for len(v.out) > 0 { // its stale chunks: the paint replaces them
				<-v.out
			}
			v.repaint, v.painting, v.pend = false, true, nil
			v.filter = outputFilter{osc52: v.filter.osc52}
			t.mu.Unlock()
			if t.afterPaintRegister != nil {
				t.afterPaintRegister()
			}
			var b []byte
			err := t.run(func(s screen.Screen) { b = s.Render() })
			<-t.emu
			t.mu.Lock()
			if err != nil {
				t.latch(ScreenInvalid, err.Error())
				b = noticePaint(ScreenInvalid)
			}
			v.painting = false
			select {
			case v.out <- b:
			default:
				v.repaint = true
			}
			for _, c := range v.pend {
				select {
				case v.out <- c:
				default:
					v.repaint = true
				}
			}
			v.pend = nil
			t.mu.Unlock()
			return
		}
		<-t.emu
		if st != ScreenLagging {
			t.paintNotice(v, st)
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		if !time.Now().Before(deadline) {
			return // still behind: v repaints on its next write
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// paintNotice paints v a notice instead of an untrusted screen, the live
// output following it. Called with t.mu held.
func (t *terminal) paintNotice(v *viewer, st string) {
	for len(v.out) > 0 {
		<-v.out
	}
	v.repaint = false
	v.filter = outputFilter{osc52: v.filter.osc52}
	select {
	case v.out <- noticePaint(st):
	default:
		v.repaint = true
	}
}

// noticePaint is the first paint of a screen the holder no longer vouches for.
func noticePaint(st string) []byte {
	return []byte("\x1b[H\x1b[2J[agentbus: this terminal's screen is " + st + "; the live output follows. Replace it with agentbus reload <agent> once the agent is idle]\r\n")
}

func (t *terminal) removeViewer(v *viewer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !v.observe { // a lone ESC right before the detach was the Escape key
		t.settle(v, time.Now(), true)
	}
	delete(t.viewers, v)
	if t.last == v {
		t.last = nil
	}
}

// fanOut hands one output chunk to every viewer, filtered for it; called
// with t.mu held, after the emulator took the chunk. A full queue marks the
// viewer for a repaint instead of blocking the program.
func (t *terminal) fanOut(chunk []byte) {
	for v := range t.viewers {
		if v.repaint {
			continue
		}
		b := v.filter.filter(chunk)
		if len(b) == 0 {
			continue
		}
		if v.painting { // behind its first paint (paint)
			if len(v.pend) >= viewerQueue {
				v.repaint = true
			} else {
				v.pend = append(v.pend, b)
			}
			continue
		}
		select {
		case v.out <- b:
		default:
			v.repaint = true
		}
	}
}

// nextFor is what to write to v next: a repaint (its stale chunks dropped,
// the screen rendered now, with t.mu held so nothing is lost or doubled)
// when it fell behind, else its next chunk. ok is false once the terminal
// ended and v's queue is empty, or the viewer left (stop).
func (t *terminal) nextFor(v *viewer, done, stop <-chan struct{}) (byte, []byte, bool) {
	for {
		t.mu.Lock()
		repaint := v.repaint
		t.mu.Unlock()
		var retry <-chan time.Time
		if repaint {
			t.paint(v) // its paint, or a notice, is its next chunk
			t.mu.Lock()
			repaint = v.repaint
			t.mu.Unlock()
			if repaint { // the emulator still behind: try again shortly
				retry = time.After(lagWait) // collected unstopped (Go 1.23)
			}
		}
		select {
		case b := <-v.ctl:
			return FrameControl, b, true
		case b := <-v.out:
			return FrameData, b, true
		case <-stop:
			return 0, nil, false
		case <-retry:
			continue
		case <-done:
			select {
			case b := <-v.out:
				return FrameData, b, true
			default:
				return 0, nil, false
			}
		}
	}
}

// activeViewer makes v the most recently active viewer: its size is the
// terminal's (spec 4.6). Called with t.mu held.
func (t *terminal) activeViewer(v *viewer) {
	t.last = v
	if v.cols > 0 && (v.cols != t.cols || v.rows != t.rows) {
		t.resize(v.cols, v.rows)
	}
}

// resize sets the PTY's and the emulator's size. Called with t.mu held.
func (t *terminal) resize(cols, rows int) {
	t.cols, t.rows = cols, rows
	_ = pty.Setsize(t.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	t.queueResize(cols, rows) // in order with the output, by the emulator goroutine
}

// input writes a viewer's bytes to the program under the input lock (the
// lock Submit takes too, step 5d) and records the activity: the time it
// typed and the draft (spec 4.5). Mouse and focus reports are no typing.
func (t *terminal) input(v *viewer, b []byte) {
	t.mu.Lock()
	t.typing(v, b)
	if !focusReportsOnly(b) {
		t.noteInput() // at arrival, held or not (holder-drain-auto §3.1 C)
	}
	t.mu.Unlock()
	t.deliver(b)
}

// focusReportsOnly: b holds nothing but a viewer's focus reports (ESC [ I,
// ESC [ O), which are no input (holder-drain-auto §3.1 C). One cut across
// two frames is not recognised and counts as input: fail closed.
func focusReportsOnly(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for len(b) > 0 {
		if len(b) < 3 || b[0] != 0x1b || b[1] != '[' || (b[2] != 'I' && b[2] != 'O') {
			return false
		}
		b = b[3:]
	}
	return true
}

// typing records a viewer's bytes as the person's activity (spec 4.5), at
// their arrival, held or not. Called with t.mu held.
func (t *terminal) typing(v *viewer, b []byte) {
	now := time.Now()
	t.settle(v, now, false)
	draft, typed := v.in.feed(t.draft, b, now, t.escWait)
	if typed {
		t.typedAt = now
		t.activeViewer(v)
	}
	if draft && !t.draft {
		t.draftSince = now
	}
	t.draft = draft
}

// settle counts v's pending lone ESC as the Escape key once escWait has
// passed, or at once when force (a focus-out, a detach): typed at the
// ESC's own time, a draft started. Called with t.mu held.
func (t *terminal) settle(v *viewer, now time.Time, force bool) {
	ok, at := v.in.expire(now, t.escWait, force)
	if !ok {
		return
	}
	if at.After(t.typedAt) {
		t.typedAt = at
	}
	if !t.draft {
		t.draft, t.draftSince = true, at
	}
	t.activeViewer(v)
}

// inputScan reads one viewer's input as a stream (spec 4.5): a sequence cut
// across two frames is read as one (reviewer-codex). Any key starts a draft
// and an Enter (CR, the kitty encoding CSI 13 u) ends it; what is not the
// person typing is skipped: SGR and X10 mouse reports, focus reports, and the
// viewer terminal's replies to queries (foureyes), which a key never
// produces: a CSI ending in R, n, y, c or t (DSR, DECRPM, DA, window reports)
// and any string (DCS, OSC, APC, PM, SOS: XTVERSION, colour reports, kitty
// graphics replies). A lone ESC waits escWait for the bytes of a sequence;
// nothing in that time, it was the Escape key (reviewer-codex): resolved by
// the next frame, by expire (Activity read) or at once on a focus-out or a
// detach.
// xterm's modified F3 (CSI 1 ; m R) reads as a cursor report: no typing.
type inputScan struct {
	state  byte      // 0 ground, 'e' after ESC, '[' in a CSI, 'O' after SS3, 's' in a string, 'x' ESC in a string, 'm' X10 mouse bytes
	params []byte    // a CSI's parameters and intermediates
	skip   int       // X10 mouse: bytes left
	strBEL bool      // the string is an OSC: BEL ends it too
	escAt  time.Time // when the pending ESC came (state 'e')
}

// escWait is how long a lone ESC waits for the rest of a sequence before it
// is the Escape key (terminals send a sequence's bytes together; vim's
// ttimeoutlen is of this order).
const escWait = 100 * time.Millisecond

// expire resolves a pending ESC as the Escape key once wait has passed
// since it came, or at once when force: true and the ESC's time. Nothing
// pending: false.
func (s *inputScan) expire(now time.Time, wait time.Duration, force bool) (bool, time.Time) {
	if s.state != 'e' || !force && now.Sub(s.escAt) < wait {
		return false, time.Time{}
	}
	s.state = 0
	return true, s.escAt
}

// csiMax bounds the parameters kept (a key's are a few bytes).
const csiMax = 64

func (s *inputScan) feed(draft bool, b []byte, now time.Time, wait time.Duration) (bool, bool) {
	typed := false
	key := func(enter bool) {
		typed, draft = true, !enter
	}
	if ok, _ := s.expire(now, wait, false); ok && len(b) > 0 { // the ESC came long before: the Escape key
		key(false)
	}
	for _, c := range b {
		switch s.state {
		case 0:
			switch c {
			case 0x1b:
				s.state, s.escAt = 'e', now
			case '\r':
				key(true)
			default:
				key(false)
			}
		case 'e':
			switch c {
			case '[':
				s.state, s.params = '[', s.params[:0]
			case 'O':
				s.state = 'O'
			case 'P', ']', '_', '^', 'X':
				s.state, s.strBEL = 's', c == ']'
			case 0x1b: // ESC ESC: the first is the Esc key
				key(false)
				s.escAt = now
			default: // Alt and a key
				s.state = 0
				key(c == '\r')
			}
		case 'O': // SS3 and its key (F1-F4, keypad)
			s.state = 0
			key(false)
		case '[':
			if c >= 0x20 && c <= 0x3f { // parameters and intermediates
				if len(s.params) < csiMax {
					s.params = append(s.params, c)
				}
				continue
			}
			s.state = 0
			if c == 'M' && len(s.params) == 0 { // X10 mouse: three bytes follow
				s.state, s.skip = 'm', 3
				continue
			}
			if !csiReply(s.params, c) {
				p := string(s.params)
				key(c == 'u' && (p == "13" || strings.HasPrefix(p, "13;")))
			}
		case 'm':
			if s.skip--; s.skip == 0 {
				s.state = 0
			}
		case 's':
			switch {
			case c == 0x07 && s.strBEL:
				s.state = 0
			case c == 0x1b:
				s.state = 'x'
			}
		case 'x':
			if c == '\\' {
				s.state = 0
			} else if c != 0x1b {
				s.state = 's'
			}
		}
	}
	return draft, typed
}

// csiReply: a CSI that is no key: a mouse or focus report, or a terminal's
// reply (DSR R and n, DECRPM y, DA c, window reports t).
func csiReply(params []byte, final byte) bool {
	switch {
	case len(params) > 0 && params[0] == '<' && (final == 'M' || final == 'm'): // SGR mouse
		return true
	case len(params) == 0 && (final == 'I' || final == 'O'): // focus in, out
		return true
	}
	switch final {
	case 'R', 'n', 'y', 'c', 't':
		return true
	}
	return false
}

// activity is the terminal's ActivityInfo: its output, the viewers' typing
// and draft, and the viewers that may be at it (non-observers not proven
// unfocused, spec 4.5).
func (t *terminal) activity() *ActivityInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for v := range t.viewers { // a lone ESC older than escWait was the Escape key
		t.settle(v, now, false)
	}
	a := &ActivityInfo{Draft: t.draft, Viewers: len(t.viewers), Screen: t.screenState()}
	ms := func(at time.Time) int64 {
		if at.IsZero() {
			return 0
		}
		return at.UnixMilli()
	}
	a.OutputAt, a.ViewerTypedAt = ms(t.outAt), ms(t.typedAt)
	inputMono := t.inputMono
	a.InputMono, a.InputAt = &inputMono, ms(t.inputAt)
	if t.draft {
		a.DraftSince = ms(t.draftSince)
	}
	for v := range t.viewers {
		if !v.observe && v.focused {
			a.FocusedViewers++
		}
	}
	return a
}

// attach serves one viewer on c until it detaches, its connection ends or
// the terminal ends: the reply, a first paint, then the filtered output as
// data frames; from the viewer, its input (never an observer's) and its
// focus, resize and detach frames.
func (s *Server) attach(c *net.UnixConn, t *terminal, f Attach) {
	v := &viewer{observe: f.Observe, focused: !f.Observe, cols: f.Cols, rows: f.Rows,
		out: make(chan []byte, viewerQueue), ctl: make(chan []byte, 16), filter: outputFilter{osc52: s.cfg.OSC52}}
	// Registered before the answer (holder-submit-flake): once its Attach is
	// answered, the viewer is a person at the terminal for every submit. Its
	// first paint waits in v.out until the stream starts, after the answer.
	t.addViewer(v)
	defer t.removeViewer(v)
	if err := WriteFrame(c, FrameControl, Reply{}.encode()); err != nil {
		return
	}
	if s.cfg.afterAttachReply != nil {
		s.cfg.afterAttachReply()
	}
	stop := make(chan struct{})
	go func() {
		defer close(stop)
		for {
			typ, body, err := ReadFrame(c)
			if err != nil {
				return
			}
			if typ == FrameData {
				if !v.observe {
					t.input(v, body)
				}
				continue
			}
			req, err := DecodeControl(body)
			if err != nil {
				continue
			}
			switch r := req.(type) {
			case Detach:
				return
			case Release, Discard:
				if !v.observe { // an observer holds no key and ends no hold
					t.endHold(r == Release{})
				}
			case Focus:
				t.mu.Lock()
				if !r.In && !v.observe { // a lone ESC before a focus-out was the Escape key
					t.settle(v, time.Now(), true)
				}
				v.focused = r.In && !v.observe
				t.mu.Unlock()
			case Resize:
				if v.observe {
					continue // an observer never resizes
				}
				t.mu.Lock()
				v.cols, v.rows = r.Cols, r.Rows
				if t.last == v {
					t.resize(r.Cols, r.Rows)
				}
				t.mu.Unlock()
			}
		}
	}()
	for {
		typ, b, ok := t.nextFor(v, t.outDone, stop)
		if !ok {
			return
		}
		if err := WriteFrame(c, typ, b); err != nil {
			return
		}
	}
}

// noteInput records that the holder writes input to the program now
// (holder-drain-auto §3.1 C): the wall time for display and the host's
// monotonic clock for the idle proof. A failed read is unknown
// (termhost.InputMonoUnknown), never "nothing typed". Called with t.mu held.
func (t *terminal) noteInput() {
	read := t.monoNow
	if read == nil {
		read = termhost.MonoMillis
	}
	m, err := read()
	if err != nil || m <= 0 {
		m = termhost.InputMonoUnknown
	}
	t.inputAt, t.inputMono = time.Now(), m
}
