package main

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
)

// The typed promotion (busmon-future §6.1, step 3): master's open record
// {p}:promote:open is the one source of what the dialog shows and binds
// (the ask is agent-writable); the person types yes, and busmon writes the
// yes with its proof (bus.TypedPromotionApproval, busmon's alone), which
// master checks with agentbus promote approved before pushing. No digit and
// no single key approves: the ask panel opens this dialog instead (§6.3).

// promoteReader is the optional read of master's open promotion (the bus
// implements it).
type promoteReader interface {
	PromoteOpen(ctx context.Context) (bus.PromoteRecord, bool, error)
}

// readPromote is master's open promotion, nil when none; false when it
// could not be read (the last record is kept).
func readPromote(ctx context.Context, b busReader) (*bus.PromoteRecord, bool) {
	pr, ok := b.(promoteReader)
	if !ok {
		return nil, true
	}
	rec, open, err := pr.PromoteOpen(ctx)
	if err != nil {
		return nil, false
	}
	if !open {
		return nil, true
	}
	return &rec, true
}

// promoteDialog is the typed confirm, its record fixed when it opened.
type promoteDialog struct {
	rec   bus.PromoteRecord
	typed string // the field
	note  string // its last word: "type yes", a refusal
	busy  bool   // the yes is being written
}

// promoteTypedMax bounds the field.
const promoteTypedMax = 8

// promoteApprovalWriter writes the person's promotion yes: *bus.Bus.
type promoteApprovalWriter interface {
	TypedPromotionApproval(ctx context.Context, person, askID, sha string) (string, error)
}

// promoteYesMsg is the write's outcome.
type promoteYesMsg struct {
	sha string
	id  string
	err error
}

// promoteOpen is master's open promotion when its ask is open and master's:
// what Now draws a row for.
func (m *Model) promoteOpen() (bus.PromoteRecord, bool) {
	p := m.snap.promote
	if p == nil {
		return bus.PromoteRecord{}, false
	}
	for _, a := range openAsks(m.snap.asks) {
		if a.ID == p.Ask && a.From == "master" {
			return *p, true
		}
	}
	return bus.PromoteRecord{}, false
}

// promoteRefusal is why this busmon may not approve a promotion: an agent
// runs it, or the project is read-only; "" when it may.
func (m *Model) promoteRefusal() string {
	if m.readOnly() {
		return readOnlyLine
	}
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "approving a promotion", "busmon")
}

// openPromotion opens the dialog on master's open promotion: refused, the
// flash says why and nothing opens.
func (m *Model) openPromotion() tea.Cmd {
	rec, ok := m.promoteOpen()
	if !ok {
		m.ui.flash, m.ui.flashErr = "not master's open promotion: master proposed none, or another", true
		return nil
	}
	if why := m.promoteRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	m.ui.reminder = nil
	m.ui.promote = &promoteDialog{rec: rec}
	return nil
}

// promoteFromAsk is the ask panel's answer on a promotion's question (§6.3):
// master's open one opens the dialog; any other is refused. Nothing is
// answered from the panel.
func (m *Model) promoteFromAsk(a bus.Ask, qid string) tea.Cmd {
	if rec, ok := m.promoteOpen(); ok && a.ID == rec.Ask && qid == bus.PromoteQID(rec.Sha) {
		return m.openPromotion()
	}
	m.ui.flash, m.ui.flashErr = "not master's open promotion: no digit answers it", true
	return nil
}

// refusePromoteAnswer is any answer path on a promotion's question (the
// input line, the answer window, its send): nothing is answered; master's
// open promotion opens the dialog, any other is refused; text the person
// typed is kept as a message draft to the ask's author.
func (m *Model) refusePromoteAnswer(a bus.Ask, qid, text string) tea.Cmd {
	if strings.TrimSpace(text) != "" && bus.ValidName(a.From) {
		m.keepMessageDraft(composeDraft{to: a.From, body: text})
	}
	return m.promoteFromAsk(a, qid)
}

// promoteDialogKey: the field takes the typed word, enter sends yes, esc
// closes with nothing written.
func (m *Model) promoteDialogKey(k Key) tea.Cmd {
	d := m.ui.promote
	if k.Code == keyEscape {
		if !d.busy {
			m.ui.promote = nil
		}
		return nil
	}
	if d.busy {
		return nil
	}
	switch {
	case k.Code == keyBackspace:
		if d.typed != "" {
			_, n := utf8.DecodeLastRuneInString(d.typed)
			d.typed = d.typed[:len(d.typed)-n]
		}
		d.note = ""
	case k.Code == keyRune && utf8.RuneCountInString(d.typed) < promoteTypedMax:
		d.typed += string(k.Rune)
		d.note = ""
	case k.Code == keyEnter:
		return m.promoteYes()
	}
	return nil
}

// promoteYes writes the person's yes for the dialog's record, after the
// refusal is checked again. Only the exact word yes sends.
func (m *Model) promoteYes() tea.Cmd {
	d := m.ui.promote
	if d.typed != "yes" {
		d.note = "type yes to promote, esc to cancel"
		return nil
	}
	if why := m.promoteRefusal(); why != "" {
		m.ui.promote = nil
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	w, ok := innerWriter(m.cfg.w).(promoteApprovalWriter)
	if !ok {
		m.ui.promote = nil
		m.ui.flash, m.ui.flashErr = "promotion: no bus to write to", true
		return nil
	}
	d.busy = true
	ctx, person, ask, sha := cmp.Or(m.cfg.ctx, context.Background()), m.cfg.self, d.rec.Ask, d.rec.Sha
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		id, err := w.TypedPromotionApproval(c, person, ask, sha)
		return promoteYesMsg{sha: sha, id: id, err: err}
	}
}

func (m *Model) gotPromoteYes(msg promoteYesMsg) {
	m.ui.promote = nil
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "promotion yes not sent: "+Preview(msg.err.Error()), true
		return
	}
	m.ui.flash, m.ui.flashErr = "your yes to promote dev "+msg.sha[:8]+" went to master, who checks it then pushes", false
}

// promoteDialogRect is the dialog's place: centred, tall enough for the
// check's lines.
func (m *Model) promoteDialogRect() Rect {
	n := 0
	if m.ui.promote != nil {
		n = len(m.ui.promote.rec.Check)
	}
	w, h := min(76, m.width-2), min(n+8, m.height)
	return Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
}

// drawPromoteDialog is §6.1: the question with the record's sha, master's
// check lines under "master says:" (a claim, not busmon's measure), the
// count, then the field.
func (m Model) drawPromoteDialog(g *grid) {
	d, r := m.ui.promote, m.promoteDialogRect()
	if r.W < 24 || r.H < 4 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	lines := []Line{{S(RoleText, "master says:")}}
	for _, c := range d.rec.Check {
		lines = append(lines, Line{S(RoleMuted, "  "+Preview(agentstate.Strip(c)))}) // the bus refuses control characters; a whole sequence goes all the same
	}
	lines = append(lines, Line{S(RoleText, fmt.Sprintf("fast-forward of %d commits; the tag and the release stay yours", d.rec.Count))}, nil,
		Line{S(RoleText, "Type yes to confirm:  "), S(RoleText, d.typed), S(RoleAccent, "▏")})
	switch {
	case d.busy:
		lines = append(lines, Line{S(RoleMuted, "sending…")})
	case d.note != "":
		lines = append(lines, Line{S(RoleError, d.note)})
	}
	title := "Promote dev " + d.rec.Sha[:8] + " to main ?"
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: Line{{Text: title, Role: RoleText}},
		Label: Line{{Text: "esc cancel", Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	for i, l := range lines {
		if y := r.Y + 1 + i; y < r.Y+r.H-1 {
			drawLine(g, r.X+2, y, r.W-4, FitLine(l, r.W-4), false)
		}
	}
}
