package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// The Board's motion model (board-plan-refinements §8, PR G; the package's
// animation directive with amendment D): each card's last events, one
// transition per card, global limits, and the one 50 ms tick. It owns no
// workflow state: a card's column and stage are the board's, applied at
// once; motion only says how the change is drawn. PRs H to J draw the
// strip, the ink and the shuttle from it.

// motionKeep events a card keeps; motionDrawn at most drawn on its strip.
const (
	motionKeep  = 12
	motionDrawn = 10
	motionFrame = 50 * time.Millisecond
	motionInks  = 3 // inks drawn at once, the whole Board
	motionFlies = 1 // shuttles at once
)

// The timings first tried (§8): strip, ink, shuttle. PR J compares them
// with 800/1600/850 on the same captured events.
var motionTimings = struct{ Strip, Ink, Shuttle time.Duration }{1200 * time.Millisecond, 2600 * time.Millisecond, 1150 * time.Millisecond}

// motionKind is what an event on a card was: its strip glyph's class.
type motionKind int

const (
	motionStatus    motionKind = iota // ·
	motionDirective                   // ›
	motionApprove                     // ✓
	motionChallenge                   // ✕ (a challenge, or a reject)
	motionMove                        // » a column change
	motionMessage                     // ‹ the person's message sent from the card (its chip)
)

// motionEvent is one entry of a card's history.
type motionEvent struct {
	ID   string
	Kind motionKind
	At   time.Time
}

// motionPrimary is a transition's one primary effect: the ink of the line
// that changed, or the shuttle of a column change (which replaces the ink).
type motionPrimary int

const (
	primaryNone motionPrimary = iota
	primaryInk
	primaryShuttle
)

// transition is a card's one running change: the event it shows, when it
// began, whether the strip slides, and its primary effect. Each effect's
// duration is judged apart; the transition ends with the longest.
type transition struct {
	EventID string
	Start   time.Time
	Strip   bool
	Primary motionPrimary
	InkRow  int    // the ink's line: its index in the card's text (cardText)
	InkOld  string // that line's text before the change: struck first (board-plan I)
	// A shuttle's source: the column the card left and the card that
	// followed it there ("" the last), where its ghost folds (board-plan J).
	From boardCol
	Next string
}

func (t transition) dur(p motionPrimary) time.Duration {
	switch p {
	case primaryInk:
		return motionTimings.Ink
	case primaryShuttle:
		return motionTimings.Shuttle
	}
	return 0
}

// End is when the transition's longest effect ends.
func (t transition) End() time.Time {
	d := t.dur(t.Primary)
	if t.Strip {
		d = max(d, motionTimings.Strip)
	}
	return t.Start.Add(d)
}

// live: some effect of the transition still runs at now.
func (t transition) live(now time.Time) bool { return now.Before(t.End()) }

// motionCard is what the motion model reads of a board card: its key, its
// column and its step line, and whether it is drawn now.
type motionCard struct {
	Key     string
	Col     boardCol
	Line    string
	Visible bool
	Next    string // the card after it in its column, "" the last
}

// motionTickMsg is a motion frame; a frame whose generation is old (after a
// resize, a mode change, leaving the Board) is dropped.
type motionTickMsg struct {
	gen int
	at  time.Time
}

type cardMemo struct {
	col  boardCol
	line string
	next string
	// A line that changed with no event yet (the poll ahead of the stream):
	// its old text and row, and when, so an event within inkJoin inks it.
	old     string
	oldRow  int
	changed time.Time
}

// inkJoin is how long after a card's line changed its event may still ink it.
const inkJoin = 2 * time.Second

// motionState lives behind a pointer, like the lists: Model is copied.
type motionState struct {
	hist    map[string][]motionEvent // card key -> its last events, oldest first
	trans   map[string]transition
	memo    map[string]cardMemo // the last build's column and line per card
	pending map[string]string   // card key -> its newest live event since the last build
	primed  bool                // a build has recorded the cards: the next can tell a change
	gen     int
	armed   bool             // a motionTickMsg of gen is outstanding
	ticks   int              // motion frames handled (the idle measurement counts them apart from the poll)
	view    string           // the Board's view the transitions belong to (tab, filter, columns shown)
	clock   func() time.Time // nil: time.Now (tests pin it)
}

// Now is the motion clock: a transition starts and is drawn on it, not on
// the poll's.
func (s *motionState) Now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func newMotion() *motionState {
	return &motionState{hist: map[string][]motionEvent{}, trans: map[string]transition{}, memo: map[string]cardMemo{}, pending: map[string]string{}}
}

// motionKeyOf is the card an Activity event belongs to (§8): its tracked
// task's card, else its thread's; "" for none.
func motionKeyOf(e bus.Event) string {
	switch {
	case e.Task != "":
		return "task:" + e.Task
	case personFromCard(e):
		return cardKeyOfContext(e.Context)
	case e.Kind == "cmd" && e.Ref != "":
		return "thr:" + e.Ref
	}
	return ""
}

// motionKindOf classes an event for the strip.
func motionKindOf(e bus.Event) motionKind {
	if e.Kind != "cmd" {
		return motionStatus
	}
	if personFromCard(e) {
		return motionMessage
	}
	switch e.Type {
	case "directive":
		return motionDirective
	case "challenge":
		return motionChallenge
	case "verdict":
		if verdictDecision(e.Message) == "approve" {
			return motionApprove
		}
		return motionChallenge
	}
	return motionStatus
}

// personFromCard: e is a message the person sent from a card, its chip's
// context naming one (board-plan-refinements §7: ‹ on the card's strip).
// human=yes is the writer's word: the strip only draws it.
func personFromCard(e bus.Event) bool {
	return e.Kind == "cmd" && e.Human && cardKeyOfContext(e.Context) != ""
}

// verdictDecision is a verdict cmd's decision, its body's first word.
func verdictDecision(msg string) string {
	for i := 0; i < len(msg); i++ {
		if msg[i] == ':' || msg[i] == ' ' {
			return msg[:i]
		}
	}
	return msg
}

// record keeps e in its card's history: distinct by id, the last
// motionKeep. A live event is pending for the next build's transition.
func (s *motionState) record(key string, ev motionEvent, live bool) {
	if key == "" {
		return
	}
	for _, h := range s.hist[key] {
		if h.ID == ev.ID {
			return
		}
	}
	h := append(s.hist[key], ev)
	if len(h) > motionKeep {
		h = append([]motionEvent(nil), h[len(h)-motionKeep:]...)
	}
	s.hist[key] = h
	if live {
		s.pending[key] = ev.ID
	}
}

// event records an Activity event: live when it arrived after busmon's
// start and outside the backfill.
func (s *motionState) event(e bus.Event, live bool) {
	s.record(motionKeyOf(e), motionEvent{ID: e.ID, Kind: motionKindOf(e), At: bus.IDTime(e.ID)}, live)
}

// Strip is a card's history as its strip draws it: at most motionDrawn,
// newest last.
func (s *motionState) Strip(key string) []motionEvent {
	h := s.hist[key]
	return h[max(0, len(h)-motionDrawn):]
}

// Transition is a card's running transition at now.
func (s *motionState) Transition(key string, now time.Time) (transition, bool) {
	t, ok := s.trans[key]
	if !ok || !t.live(now) {
		return transition{}, false
	}
	return t, true
}

// running counts the live transitions of a primary effect at now.
func (s *motionState) running(p motionPrimary, now time.Time) int {
	n := 0
	for _, t := range s.trans {
		if t.Primary == p && t.live(now) {
			n++
		}
	}
	return n
}

// build reads the board after each refresh. A column change records a »
// and asks a shuttle; a pending live event slides the strip and, when the
// step line changed, asks the ink. on is the setting (and a palette with
// the shades): off, the history moves and nothing animates. The first build
// after startup or a settle records the cards only. A card not drawn now
// (scrolled out, its column or group hidden) ends its transition, a new
// event or not. A card past the global limits, or not drawn, is its end
// state at once: never queued.
func (s *motionState) build(view string, cards []motionCard, now time.Time, on bool) {
	if view != s.view { // the tab, the filter or the columns shown changed: settle first
		s.settle()
		s.view = view
	}
	present := map[string]bool{}
	for _, c := range cards {
		present[c.Key] = true
		prev, seen := s.memo[c.Key]
		memo := cardMemo{col: c.Col, line: c.Line, next: c.Next}
		if seen && prev.col == c.Col && prev.line == c.Line && now.Sub(prev.changed) < inkJoin {
			memo.old, memo.oldRow, memo.changed = prev.old, prev.oldRow, prev.changed // still waiting for its event
		}
		s.memo[c.Key] = memo
		id, has := s.pending[c.Key]
		if !on || !c.Visible { // not drawn now: a running transition ends at once, event or not (reviewer-codex r2)
			delete(s.trans, c.Key)
		}
		if !s.primed || !seen {
			continue
		}
		t := transition{Start: now}
		switch {
		case prev.col != c.Col:
			mv := motionEvent{ID: "move:" + c.Key + ":" + now.Format(time.RFC3339Nano), Kind: motionMove, At: now}
			s.record(c.Key, mv, false)
			t.EventID, t.Strip, t.Primary = mv.ID, true, primaryShuttle
			t.From, t.Next = prev.col, prev.next
		case has:
			t.EventID, t.Strip = id, true
			if prev.line != c.Line {
				t.Primary = primaryInk
				t.InkRow, t.InkOld = changedLine(prev.line, c.Line)
			} else if !prev.changed.IsZero() && now.Sub(prev.changed) < inkJoin { // the line came first
				t.Primary, t.InkRow, t.InkOld = primaryInk, prev.oldRow, prev.old
				memo.changed = time.Time{}
				s.memo[c.Key] = memo
			}
		case prev.line != c.Line && s.strippedOnly(c.Key, now):
			// The board's new line after its event (the poll behind the
			// stream): the event's transition becomes the ink from now.
			old := s.trans[c.Key]
			t.EventID, t.Primary = old.EventID, primaryInk
			t.InkRow, t.InkOld = changedLine(prev.line, c.Line)
		case prev.line != c.Line: // no event yet: remembered for one that follows
			memo.oldRow, memo.old = changedLine(prev.line, c.Line)
			memo.changed = now
			s.memo[c.Key] = memo
			continue
		default:
			continue
		}
		if !on || !c.Visible { // its transition ended above
			continue
		}
		delete(s.trans, c.Key) // a newer event settles the card's old transition first
		limit := map[motionPrimary]int{primaryInk: motionInks, primaryShuttle: motionFlies}[t.Primary]
		if t.Primary != primaryNone && s.running(t.Primary, now) >= limit {
			continue // drawn as its end state, the strip updated
		}
		s.trans[c.Key] = t
	}
	for k := range s.memo {
		if !present[k] {
			delete(s.memo, k)
			delete(s.trans, k)
			delete(s.hist, k)
		}
	}
	clear(s.pending)
	s.primed = true
}

// inking reports a live ink on any card.
func (s *motionState) inking() bool {
	now := s.Now()
	for _, t := range s.trans {
		if t.Primary == primaryInk && t.live(now) {
			return true
		}
	}
	return false
}

// strippedOnly reports a live transition of key that only slides the strip:
// its event came before the board's line changed.
func (s *motionState) strippedOnly(key string, now time.Time) bool {
	t, ok := s.trans[key]
	return ok && t.live(now) && t.Primary == primaryNone
}

// changedLine is the first line of a card's text (lines joined by "\n")
// that differs, and its old text ("" when the card had fewer lines).
func changedLine(old, cur string) (int, string) {
	o, c := strings.Split(old, "\n"), strings.Split(cur, "\n")
	for i := range c {
		if i >= len(o) {
			return i, ""
		}
		if o[i] != c[i] {
			return i, o[i]
		}
	}
	return min(len(c), len(o)-1), o[min(len(c), len(o)-1)]
}

// settle ends every transition at once (their end state) and makes any
// outstanding frame stale: a resize, a mode change, leaving the Board. The
// next build records the cards again without motion.
func (s *motionState) settle() {
	s.gen++
	s.armed = false
	clear(s.trans)
	clear(s.pending)
	s.primed = false
}

// alive: a transition still runs at now.
func (s *motionState) alive(now time.Time) bool {
	for _, t := range s.trans {
		if t.live(now) {
			return true
		}
	}
	return false
}

// motionTick arms a motion frame (tea.Tick; a test reads its delay).
var motionTick = tea.Tick

// cmd arms the one motion frame, frame from now, while a transition lives
// and none is outstanding; nil at rest. frame is motionFrame, or a second
// while a text field owns the keyboard (Model.clockFrame).
func (s *motionState) cmd(now time.Time, frame time.Duration) tea.Cmd {
	if s.armed || !s.alive(now) {
		return nil
	}
	s.armed = true
	gen := s.gen
	return motionTick(frame, func(t time.Time) tea.Msg { return motionTickMsg{gen: gen, at: t} })
}

// tick takes a frame: false for a stale one (dropped, nothing re-armed);
// true moves the frames on and drops the transitions that ended.
func (s *motionState) tick(msg motionTickMsg) bool {
	if msg.gen != s.gen {
		return false
	}
	s.armed = false
	s.ticks++
	for k, t := range s.trans {
		if !t.live(msg.at) {
			delete(s.trans, k)
		}
	}
	return true
}

// motionGlyph is a strip event's glyph, an ASCII one under ASCII drawing.
func motionGlyph(k motionKind) string {
	ascii := drawCaps().Mode == finedraw.ModeASCII
	switch k {
	case motionDirective:
		return pick(ascii, ">", GlyphPrompt)
	case motionApprove:
		return pick(ascii, "+", GlyphDone)
	case motionChallenge:
		return pick(ascii, "x", GlyphChallenge)
	case motionMove:
		return pick(ascii, "*", GlyphMove)
	case motionMessage:
		return pick(ascii, "<", GlyphChoiceL)
	}
	return pick(ascii, ".", GlyphNone)
}

// shuttleEnds are the capsule's ends (▐ title ▌), ASCII [ ] under ASCII.
func shuttleEnds() (string, string) {
	if drawCaps().Mode == finedraw.ModeASCII {
		return "[", "]"
	}
	return GlyphCapsuleL, GlyphEighth4
}

func pick(ascii bool, a, g string) string {
	if ascii {
		return a
	}
	return g
}
