package main

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
)

// The broker ACL drift on busmon's screens (acl-sync §2, §6; PR 2b): one row
// on the Health page (F5), one on Now (Needs you when the person's yes is
// what it waits for), and v on that row: the confirm box with the exact
// lines and their digest, where the person types yes. The yes never leaves
// busmon's process tree: busmon passes the digest to its own child.

const (
	aclHealthID    = "broker-acl"
	aclHealthTitle = "Broker ACL"
	aclNowKey      = "acl:drift"
	aclConfirmWord = "v on the Board's ACL card"
)

// aclHealth is the Health page's ACL row: its place, its state, the command
// a For-you row carries, and the facts Enter opens.
type aclHealth struct {
	place   guardian.Place
	sym     string
	role    Role
	state   string
	command string
	at      time.Time
	lines   []string
}

// aclHealthOf places the drift: unknown (refused, not checked yet, a failed
// check, another host's) is Not measured, never fine; the person's lines, a
// block, a guarded removal, an unknown user or a failed addition are For
// you; only in sync or ACL off is Fine.
func aclHealthOf(v aclView) aclHealth {
	h := aclHealth{place: guardian.PlaceNotMeasured, sym: "?", role: RoleMuted, at: v.At}
	switch {
	case v.Refused != "":
		h.state = "not checked: " + Preview(v.Refused)
		return h
	case v.At.IsZero():
		h.state = "not checked yet"
		return h
	case !v.Known:
		h.state = "cannot be checked: " + Preview(v.Err)
		return h
	}
	r := v.Rep
	h.lines = aclText(r)
	if r.Digest != "" && r.State == aclDrift {
		h.lines = append(h.lines, "digest "+r.Digest)
	}
	if len(v.Added) > 0 {
		h.lines = append(h.lines, "added on their own: "+strings.Join(shownUsers(v.Added), ", "))
	}
	if v.AddErr != "" {
		h.lines = append(h.lines, "the automatic addition failed: "+Preview(v.AddErr))
	}
	h.state = Preview(r.Summary)
	switch r.State {
	case aclOff, aclInSync:
		h.place, h.sym, h.role = guardian.PlaceFine, GlyphDone, RoleOK
	case aclElsewhere, aclRemote:
		h.state = Preview(cmp.Or(r.Note, r.Summary))
	case aclDrift:
		h.place, h.sym, h.role = guardian.PlaceForYou, GlyphBlocked, RoleAttention
		h.command = "enter: the lines"
		switch {
		case len(r.Blocked) > 0:
			h.role = RoleError
		case len(v.personLines()) > 0:
			h.command = aclConfirmWord
		case v.AddErr == "" && len(r.autoAdds()) == len(r.Lines):
			h.place, h.sym, h.role, h.command = guardian.PlaceInHand, GlyphWorking, RoleAccent, "" // busmon adds them
		}
	}
	if v.AddErr != "" && h.place != guardian.PlaceForYou {
		h.place, h.sym, h.role, h.command = guardian.PlaceForYou, GlyphBlocked, RoleError, "enter: the lines"
	}
	return h
}

func shownUsers(us []string) []string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = aclShown(u)
	}
	return out
}

// row is the list row.
func (h aclHealth) row(now time.Time, width, nameW, noteW int, selected bool) Line {
	lr := listRow{Sym: h.sym, Role: h.role, Name: aclHealthTitle, State: h.state}
	if !h.at.IsZero() {
		lr.Age = humanAge(now.Sub(h.at))
	}
	switch h.place {
	case guardian.PlaceForYou:
		lr.Note = Line{S(RoleAccent, h.command)}
	case guardian.PlaceInHand:
		lr.Note = Line{S(RoleMuted, "(busmon)")}
	}
	return lr.line(selected, width, nameW, noteW)
}

// facts are the lines under the open row.
func (h aclHealth) facts(width int) []Line {
	out := make([]Line, 0, len(h.lines))
	for _, l := range h.lines {
		out = append(out, FitLine(Line{S(RoleText, "      "), S(RoleMuted, l)}, width))
	}
	if len(out) == 0 {
		out = append(out, FitLine(Line{S(RoleText, "      "), S(RoleMuted, "no line")}, width))
	}
	return out
}

// addACL is Now's ACL row (§2): Needs you when the person's yes applies
// lines; Needs attention when the drift is there but nothing the yes can
// apply (a block, a guarded removal, an unknown user, a failed addition).
// None when in sync, off, unknown or another host's: Health says those.
func (b *nowBuilder) addACL() {
	v := b.in.acl
	if !v.Known || v.Rep.State != aclDrift {
		return
	}
	person := len(v.personLines()) > 0
	attention := len(v.Rep.Blocked) > 0 || v.AddErr != ""
	for _, l := range v.Rep.Lines {
		if l.Blocked != "" || l.Kind == "?" {
			attention = true
		}
	}
	if !person && !attention {
		return // only reviewer additions, busmon's own
	}
	rec := nowRecord{Kind: "acl", ID: v.Rep.Digest, Section: nowAttention, Word: "blocked", At: v.At, alertAt: v.At}
	if person {
		rec.Section, rec.Word = nowNeedsYou, "confirm"
	}
	switch {
	case len(v.Rep.Blocked) > 0:
		rec.Note = Preview(v.Rep.Blocked[0])
	case v.AddErr != "":
		rec.Note = "the automatic addition failed: " + Preview(v.AddErr)
	default:
		for _, l := range v.Rep.Lines {
			if l.Blocked != "" {
				rec.Note = Preview(l.Blocked)
				break
			}
		}
	}
	row := b.row(aclNowKey)
	row.Subject, row.Owner = Preview(v.Rep.Summary), b.in.self
	row.Records = append(row.Records, rec)
}

// aclDialog is v's confirm on Now's ACL row: the drift as it was shown, the
// typed word, the last note, a sync in flight.
type aclDialog struct {
	rep   aclReport
	typed string
	note  string
	busy  bool
	top   int // the first line shown when they do not fit
	seen  int // the furthest top reached: every line was on screen once it reaches len-room
}

// aclSyncMsg is the person's sync's outcome.
type aclSyncMsg struct{ o aclSyncOutcome }

// aclRefusal is why this busmon may not change the broker's ACL: an agent
// runs it, or its ancestry cannot be read; "" when it may.
func (m *Model) aclRefusal() string {
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "changing the broker's ACL", "busmon")
}

// openACLConfirm is v on Now's ACL row: the box, when the person's yes
// applies lines and this busmon is the person's.
func (m *Model) openACLConfirm() tea.Cmd {
	v := m.snap.acl
	switch {
	case m.cfg.acl == nil:
		m.ui.flash, m.ui.flashErr = "the broker ACL is checked by the busmon on the broker's host", true
	case len(v.personLines()) == 0:
		m.ui.flash, m.ui.flashErr = "v: nothing here waits for your yes "+GlyphDash+" F5 shows the ACL row", true
	default:
		if why := m.aclRefusal(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		m.ui.acl = &aclDialog{rep: v.Rep}
	}
	return nil
}

// aclTypedMax bounds the box's field.
const aclTypedMax = 8

// aclDialogKey: the typed word, Enter sends, ↑↓ scroll the lines, Esc closes.
func (m *Model) aclDialogKey(k Key) tea.Cmd {
	d := m.ui.acl
	if d.busy {
		return nil
	}
	switch {
	case k.Code == keyEscape:
		m.ui.acl = nil
	case k.Code == keyUp:
		d.top = max(0, d.top-1)
	case k.Code == keyDown:
		d.top = min(d.top+1, max(0, len(m.aclDialogRows())-1))
		d.seen = max(d.seen, d.top)
	case k.Code == keyBackspace:
		if d.typed != "" {
			_, n := utf8.DecodeLastRuneInString(d.typed)
			d.typed = d.typed[:len(d.typed)-n]
		}
		d.note = ""
	case k.Code == keyRune && utf8.RuneCountInString(d.typed) < aclTypedMax:
		d.typed += string(k.Rune)
		d.note = ""
	case k.Code == keyEnter:
		return m.aclYes()
	}
	return nil
}

// aclYes runs acl sync --all for the digest the box shows, after the
// refusal is checked again. Anything but yes runs nothing.
func (m *Model) aclYes() tea.Cmd {
	d := m.ui.acl
	if strings.TrimSpace(d.typed) != "yes" {
		d.note = "type yes to apply these lines, esc to cancel"
		return nil
	}
	// The yes applies only what the box has shown (reviewer-codex on 2b):
	// a box too small to draw runs nothing, nor one with lines never on screen.
	room, shown := m.aclDialogShown()
	if !shown {
		m.ui.flash, m.ui.flashErr = "the Broker ACL box is too small to show its lines: enlarge the window, then enter again", true
		return nil
	}
	if need := len(m.aclDialogRows()) - room; need > 0 && d.seen < need {
		d.note = "↓ to the last line first: every line is shown before yes"
		return nil
	}
	if why := m.aclRefusal(); why != "" {
		m.ui.acl = nil
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	w := m.cfg.acl
	if w == nil {
		m.ui.acl = nil
		m.ui.flash, m.ui.flashErr = "the broker ACL is checked by the busmon on the broker's host", true
		return nil
	}
	d.busy = true
	ctx, digest, by := cmp.Or(m.cfg.ctx, context.Background()), d.rep.Digest, m.cfg.self
	return func() tea.Msg { return aclSyncMsg{o: w.SyncAll(ctx, digest, by)} }
}

// gotACLSync: a changed drift is shown in the box again, to be confirmed
// anew; else the box closes with what was done, and the drift is checked.
func (m *Model) gotACLSync(msg aclSyncMsg) {
	o := msg.o
	defer m.cfg.acl.Kick()
	if o.Changed != nil {
		m.ui.acl = &aclDialog{rep: *o.Changed, note: "the drift changed since you confirmed: look again"}
		return
	}
	m.ui.acl = nil
	if o.Err != "" {
		m.ui.flash, m.ui.flashErr = "broker ACL not synced: "+Preview(o.Err), true
		return
	}
	s := "broker ACL synced: " + strconv.Itoa(len(o.Applied)) + " line"
	if len(o.Applied) != 1 {
		s += "s"
	}
	s += " applied"
	if len(o.Warn) > 0 {
		s += " " + GlyphDash + " " + Preview(o.Warn[0])
	}
	m.ui.flash, m.ui.flashErr = s, len(o.Warn) > 0
}

// aclDialogRect is the box's place: centred, as tall as its lines allow.
func (m *Model) aclDialogRect() Rect {
	w := min(96, m.width-2)
	h := min(len(m.aclDialogRows())+8, m.height)
	return Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
}

// aclDialogRows are the box's lines wrapped to its width, never cut: the
// digest binds every token of a line, so every token is shown (security on
// 2b: a long ~ detail was cut with an ellipsis).
func (m *Model) aclDialogRows() []Line {
	if m.ui.acl == nil {
		return nil
	}
	w := max(1, min(96, m.width-2)-4)
	var rows []Line
	for _, l := range aclText(m.ui.acl.rep) {
		rows = append(rows, wrapIndented(l, w, "  ")...)
	}
	return rows
}

// aclDialogMinW: the question whole, inside the frame.
const aclDialogMinW = 45

// aclDialogShown: the box can be drawn with its question, its digest and at
// least one line, and room is how many lines it shows at once. A box that
// cannot be shown is not drawn, and its yes runs nothing.
func (m *Model) aclDialogShown() (room int, ok bool) {
	r := m.aclDialogRect()
	return max(0, r.H-7), r.W >= aclDialogMinW && r.H >= 8
}

func (m Model) drawACLDialog(g *grid) {
	d, r := m.ui.acl, m.aclDialogRect()
	if _, ok := m.aclDialogShown(); !ok {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	text := m.aclDialogRows()
	room := max(0, r.H-7) // the frame, the summary, the digest, the question, the field, the note
	top := min(d.top, max(0, len(text)-room))
	var lines []Line
	lines = append(lines, Line{S(RoleText, Preview(d.rep.Summary))})
	for i := top; i < len(text) && i < top+room; i++ {
		lines = append(lines, text[i])
	}
	if more := len(text) - top - room; more > 0 {
		lines[len(lines)-1] = Line{S(RoleDim, fmt.Sprintf("  %s %d more (↓)", GlyphEllipsis, more+1))}
	}
	lines = append(lines, Line{S(RoleMuted, "digest "+d.rep.Digest)})
	lines = append(lines, Line{S(RoleText, "Apply these lines to the broker? Type yes")})
	lines = append(lines, Line{S(RoleMuted, "> "), S(RoleText, d.typed), S(RoleAccent, "▏")})
	switch {
	case d.busy:
		lines = append(lines, Line{S(RoleMuted, "applying…")})
	case d.note != "":
		lines = append(lines, Line{S(RoleError, d.note)})
	}
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: Line{{Text: "Broker ACL", Role: RoleText}},
		Label: Line{{Text: "type yes " + GlyphNone + " enter apply " + GlyphNone + " ↑↓ lines " + GlyphNone + " esc cancel", Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	for i, l := range lines {
		if y := r.Y + 1 + i; y < r.Y+r.H-1 {
			drawLine(g, r.X+2, y, r.W-4, FitLine(l, r.W-4), false)
		}
	}
}

// aclShown is a user's name on screen (S5).
func aclShown(u string) string { return Preview(bus.ShownACLUser(u)) }
