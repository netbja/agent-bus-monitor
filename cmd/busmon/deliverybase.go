package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// A project's delivery base in busmon (delivery-base-ui §2-§4): the offer in
// For you, computed at the requests' cadence from local git and the merge
// queue's record (baseoffer), and the dialog that shows the template's diff
// and writes it on y (rolecfg.ApplyDeliveryBase), the person's act only.

// forYouBaseKey is For you's offer row: never an item, never counted.
const forYouBaseKey = "project:delivery-base"

// baseOfferReader computes the open project's offer at now (the broker's
// time) from rec (nil: not read); nil when there is none or it is dismissed.
type baseOfferReader func(ctx context.Context, rec *bus.MergeQueueRecord, now time.Time) (*baseoffer.Offer, error)

// serverTimer reads the broker's TIME (the bus implements it).
type serverTimer interface {
	ServerTime(ctx context.Context) (time.Time, error)
}

// localBaseOfferOf is project's offer reader on this machine: its template's
// working_dir is read here; offers the person dismissed (offers.json) are
// left out.
func localBaseOfferOf(project string, getenv func(string) string) baseOfferReader {
	path := offersPath(project, getenv)
	return func(ctx context.Context, rec *bus.MergeQueueRecord, now time.Time) (*baseoffer.Offer, error) {
		o, ok, err := baseoffer.Compute(ctx, getenv, project, rec, now)
		if err != nil || !ok {
			return nil, err
		}
		if path != "" && loadDismissed(path)[o.Key()] {
			return nil, nil
		}
		return &o, nil
	}
}

// readBaseOffer refreshes st's offer: the record just read, judged at the
// broker's time (no broker time: signal (a) is not read). A failed read
// shows no offer: it never offers from what it could not read.
func readBaseOffer(ctx context.Context, b busReader, st *shared) {
	if st.baseOfferOf == nil {
		return
	}
	st.mu.Lock()
	rec, read, recErr := st.mergeQ, st.mergeQRead, st.mergeQErr
	st.mu.Unlock()
	var recp *bus.MergeQueueRecord
	now := time.Now()
	if t, ok := b.(serverTimer); ok && read && recErr == "" {
		if at, err := t.ServerTime(ctx); err == nil {
			recp, now = &rec, at
		}
	}
	o, err := st.baseOfferOf(ctx, recp, now)
	st.mu.Lock()
	defer st.mu.Unlock()
	if err != nil {
		o = nil
	}
	st.baseOffer = o
}

// offersPath is <state dir>/offers.json, busmon's dismissals of the offer
// (§4); "" when the state directory cannot be named.
func offersPath(project string, getenv func(string) string) string {
	p, err := service.PathsFrom(getenv)
	if err != nil {
		return ""
	}
	return filepath.Join(p.StateDir(project), "offers.json")
}

type offersFile struct {
	Dismissed []string `json:"dismissed"`
}

// loadDismissed is the dismissed offers' keys (project and sorted branches);
// none when the file is absent or unreadable.
func loadDismissed(path string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var f offersFile
	if json.Unmarshal(b, &f) == nil {
		for _, k := range f.Dismissed {
			out[k] = true
		}
	}
	return out
}

// dismissOffer adds key to the dismissals, the file written whole through a
// temp file renamed over it.
func dismissOffer(path, key string) error {
	if path == "" {
		return errors.New("no state directory to keep the dismissal in")
	}
	d := loadDismissed(path)
	d[key] = true
	var f offersFile
	for k := range d {
		f.Dismissed = append(f.Dismissed, k)
	}
	slices.Sort(f.Dismissed)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".offers.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// forYouBaseRow is For you's offer line, when there is one.
func (m Model) forYouBaseRow() (ListItem, bool) {
	o := m.snap.baseOffer
	if o == nil || m.cfg.project == "" {
		return ListItem{}, false
	}
	return ListItem{Key: forYouBaseKey, Selectable: true,
		Line: Line{{Text: "Delivery base", Role: RoleAttention, Bold: true}, {Text: " " + GlyphNone + " ", Role: RoleMuted}, {Text: Preview(o.Text()), Role: RoleText}}}, true
}

// baseDialog is the delivery base's dialog: the branches to choose among
// (none chosen when several), the template's diff for the chosen one, y to
// write it; n dismisses an offer.
type baseDialog struct {
	project string
	offer   *baseoffer.Offer // nil: opened from the settings page
	choices []string         // "" in it: unset
	sel     int              // -1: none chosen
	plan    *rolecfg.DeliveryBasePlan
	err     string
	busy    bool
}

// baseWriter appends an audit line (the bus implements it).
type baseWriter interface {
	AuditAfter(ctx context.Context, e bus.AuditEntry)
}

// baseWrittenMsg is the write's outcome.
type baseWrittenMsg struct {
	project, old, base string
	err                error
}

// baseRefusal is why this busmon may not write the base: read-only, or an
// agent runs it.
func (m *Model) baseRefusal() string {
	if m.readOnly() {
		return readOnlyLine
	}
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "setting a project's delivery base", "busmon")
}

// openBaseOffer is Enter on the offer row.
func (m *Model) openBaseOffer() tea.Cmd {
	o := m.snap.baseOffer
	if o == nil {
		return nil
	}
	return m.openBaseDialog(o, o.Branches())
}

// openBaseDialog opens the dialog on choices; one choice is planned at once.
func (m *Model) openBaseDialog(o *baseoffer.Offer, choices []string) tea.Cmd {
	if why := m.baseRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	d := &baseDialog{project: m.cfg.project, offer: o, choices: choices, sel: -1}
	if len(choices) == 1 {
		m.basePick(d, 0)
	}
	m.ui.base = d
	return nil
}

// basePick plans choice i.
func (m *Model) basePick(d *baseDialog, i int) {
	d.sel, d.plan, d.err = i, nil, ""
	p, err := rolecfg.PlanDeliveryBase(m.env, d.project, d.choices[i])
	if err != nil {
		d.err = err.Error()
		return
	}
	d.plan = &p
}

// baseDialogKey: ←→ choose among several, y writes the plan shown, n
// dismisses an offer, Esc closes.
func (m *Model) baseDialogKey(k Key) tea.Cmd {
	d := m.ui.base
	if d.busy {
		return nil
	}
	switch {
	case k.Code == keyEscape:
		m.ui.base = nil
	case (k.Code == keyLeft || k.Code == keyRight) && len(d.choices) > 1:
		i := d.sel
		switch {
		case i < 0 && k.Code == keyRight:
			i = 0
		case i < 0:
			i = len(d.choices) - 1
		case k.Code == keyRight:
			i = (i + 1) % len(d.choices)
		default:
			i = (i + len(d.choices) - 1) % len(d.choices)
		}
		m.basePick(d, i)
	case k.Code == keyRune && k.Rune == 'y' && d.plan != nil && d.plan.Changes():
		return m.baseWrite(d)
	case k.Code == keyRune && k.Rune == 'n' && d.offer != nil:
		m.ui.base = nil
		if err := dismissOffer(offersPath(d.project, m.env), d.offer.Key()); err != nil {
			m.ui.flash, m.ui.flashErr = "the offer stays: "+err.Error(), true
			return nil
		}
		m.snap.baseOffer = nil
		m.ui.flash, m.ui.flashErr = "not offered again for "+strings.Join(d.offer.Branches(), ", "), false
		m.refresh()
	}
	return nil
}

// baseWrite writes the plan shown, the refusal checked again (the dialog may
// have been open a while); the audit line follows, best effort.
func (m *Model) baseWrite(d *baseDialog) tea.Cmd {
	if why := m.baseRefusal(); why != "" {
		m.ui.base = nil
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	d.busy = true
	plan, person := *d.plan, m.cfg.self
	w, _ := innerWriter(m.cfg.w).(baseWriter)
	ctx := cmp.Or(m.cfg.ctx, context.Background())
	return func() tea.Msg {
		if err := rolecfg.ApplyDeliveryBase(plan); err != nil {
			return baseWrittenMsg{project: plan.Project, err: err}
		}
		if w != nil {
			w.AuditAfter(ctx, bus.DeliveryBaseAudit(person, plan.Project, plan.Old, plan.New))
		}
		return baseWrittenMsg{project: plan.Project, old: plan.Old, base: plan.New}
	}
}

// gotBaseWritten closes the dialog and says what changed; the offer goes,
// and an open settings page reads its rows again.
func (m *Model) gotBaseWritten(msg baseWrittenMsg) tea.Cmd {
	m.ui.base = nil
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "delivery base: "+msg.err.Error(), true
		return nil
	}
	m.snap.baseOffer = nil
	m.ui.flash, m.ui.flashErr = fmt.Sprintf("%s delivers to %s (was %s) from the next run of each reader", msg.project, cmp.Or(msg.base, "the machine's base"), cmp.Or(msg.old, "none")), false
	m.refresh()
	if m.settingsPageOpen() != nil {
		return m.settingsCmd(func() error { return nil })
	}
	return nil
}

// baseDialogRect is the dialog's place: centred, tall enough for the diff.
func (m *Model) baseDialogRect() Rect {
	w, h := min(84, m.width-2), len(m.baseDialogLines(84))+2
	h = min(h, m.height)
	return Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
}

// baseDialogLines are the dialog's lines: the offer, the choice, the diff,
// what y and n do.
func (m *Model) baseDialogLines(width int) []Line {
	d := m.ui.base
	var lines []Line
	if d.offer != nil {
		lines = append(lines, wrapSpans([]mdSpan{{text: Preview(d.offer.Text()), role: RoleText}}, width-4, "", "")...)
	}
	if len(d.choices) > 1 {
		l := Line{S(RoleMuted, GlyphArrowL+" ")}
		for i, c := range d.choices {
			role := RoleText
			if i == d.sel {
				role = RoleAccent
			}
			l = append(l, Seg{Text: " " + c + " ", Role: role, Bold: i == d.sel})
		}
		l = append(l, S(RoleMuted, " "+GlyphArrowR))
		lines = append(lines, l)
		if d.sel < 0 {
			lines = append(lines, Line{S(RoleMuted, "←→ choose the branch to deliver to")})
		}
	}
	switch {
	case d.err != "":
		lines = append(lines, Line{S(RoleError, Preview(d.err))})
	case d.plan != nil && !d.plan.Changes():
		lines = append(lines, Line{S(RoleMuted, "the template already says so: nothing to write")})
	case d.plan != nil:
		for _, l := range strings.Split(strings.TrimSuffix(d.plan.Diff(), "\n"), "\n") {
			role := RoleMuted
			switch {
			case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
				role = RoleOK
			case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
				role = RoleError
			}
			lines = append(lines, Line{S(role, Preview(l))})
		}
	}
	if d.busy {
		lines = append(lines, Line{S(RoleMuted, "writing…")})
	}
	return lines
}

// baseDialogHint is the frame's label: the keys that apply now.
func (d *baseDialog) hint() string {
	var keys []string
	if len(d.choices) > 1 {
		keys = append(keys, "←→ choose")
	}
	if d.plan != nil && d.plan.Changes() {
		keys = append(keys, "y write")
	}
	if d.offer != nil {
		keys = append(keys, "n not for this project")
	}
	return strings.Join(append(keys, "esc cancel"), " "+GlyphNone+" ")
}

func (m Model) drawBaseDialog(g *grid) {
	r := m.baseDialogRect()
	if r.W < 20 || r.H < 3 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	d := m.ui.base
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: Line{{Text: "Delivery base of " + d.project, Role: RoleText}},
		Label: Line{{Text: d.hint(), Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	for i, l := range m.baseDialogLines(r.W) {
		if y := r.Y + 1 + i; y < r.Y+r.H-1 {
			drawLine(g, r.X+2, y, r.W-4, FitLine(l, r.W-4), false)
		}
	}
}
