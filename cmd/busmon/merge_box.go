package main

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// The window m opens on a merge (merge-box §4): what is merged, who approved it, how
// big it is, and in orange only what is not ordinary. One layout says where each row
// and each button is: the drawing, the click (mergeClick) and "the screen drawn now
// shows it" (mergeDrawn) all read it.

// mergeFacts is what the question of a merge says, each text safe to draw and on one
// line. A fact that is not known is empty, and has no row.
type mergeFacts struct {
	ask, base string // the question up to the base, and the base
	title     string
	task      string // the task's card the Board joins this head to, and its owner
	author    string
	commit    string
	by        []string // who approved, the longest form first
	size      string
	warns     []string
}

// mergeFactsOf is what there is to say of it now.
func (m *Model) mergeFactsOf(it bus.MergeItem) mergeFacts {
	f := mergeFacts{ask: fmt.Sprintf("Merge PR #%d", it.Number), base: safeLine(m.snap.mergeQ.Base), commit: "commit " + safeLine(shortHead(it.Head)),
		title: safeLine(it.Title), by: approvedBy(it, m.now), size: mergeSizeWords(it.Size), warns: m.mergeWarnings(it)}
	if r, ok := m.mergeTask(it); ok {
		f.task, f.author = safeLine(strings.TrimPrefix(r.Key, "task:")), safeLine(r.Owner)
		if t, cut := strings.CutSuffix(f.title, " ("+f.task+")"); cut {
			f.title = t
		}
	}
	return f
}

// safeLine is a text from outside on one line, safe to draw.
func safeLine(s string) string { return textfmt.OneLine(Preview(s)) }

// question is the window's question in at most w cells: a base too long for it is cut.
func (f mergeFacts) question(w int) string {
	const into = " into "
	if room := w - Width(f.ask+into+"?"); f.base != "" && room > 1 {
		base := f.base
		if Width(base) > room {
			base = Truncate(base, room)
		}
		return f.ask + into + base + "?"
	}
	return f.ask + "?"
}

// mergeTask is the task's row that it is joined to; false for a PR with a card of its
// own.
func (m *Model) mergeTask(it bus.MergeItem) (nowRow, bool) {
	for _, r := range m.nowM.Rows {
		if strings.HasPrefix(r.Key, "task:") && slices.ContainsFunc(r.Records, func(rec nowRecord) bool {
			return rec.Kind == "merge" && rec.ID == it.Head && rec.pr == it.Number
		}) {
			return r, true
		}
	}
	return nowRow{}, false
}

// approvedBy is who approved it and how long ago, then the same without its age, then
// how many; nil when nobody is named.
func approvedBy(it bus.MergeItem, now time.Time) []string {
	var names []string
	for _, a := range it.Approvers {
		if a = safeLine(a); a != "" && !slices.Contains(names, a) {
			names = append(names, a)
		}
	}
	n := len(names)
	if n == 0 {
		return nil
	}
	who := names[0]
	if n > 1 {
		who = strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	out := []string{"approved by " + who, "approved by " + textfmt.Count(n, "reviewer")}
	if it.ApprovedAt > 0 {
		out = append([]string{out[0] + ", " + humanAge(max(0, now.Sub(time.UnixMilli(it.ApprovedAt)))) + " ago"}, out...)
	}
	return out
}

// mergeSizeWords is what the head changes; "" when it was not read.
func mergeSizeWords(s *bus.MergeSize) string {
	if s == nil {
		return ""
	}
	data := textfmt.Count(s.TestData, "test data file")
	if s.Files == 0 && s.TestData > 0 {
		return data
	}
	out := fmt.Sprintf("%s  +%d %s%d", textfmt.Count(s.Files, "file"), s.Added, GlyphMinus, s.Deleted)
	if s.TestData > 0 {
		out += "  and " + data
	}
	return out
}

// mergeWarnings are what is not ordinary in it, in the order they are read (§4.2).
func (m *Model) mergeWarnings(it bus.MergeItem) []string {
	var out []string
	if it.AddsNothing {
		base := safeLine(m.snap.mergeQ.Base)
		if base == "" {
			base = "the base"
		}
		out = append(out, "It adds nothing: "+base+" has all of it already.")
	}
	switch st, _ := m.snap.mergeYes.of(it, m.now); st {
	case yesBack:
		out = append(out, "You said yes at "+m.snap.mergeYes.at(it, m.now).Local().Format("15:04")+", and it is not merged yet.")
	case yesEnded:
		out = append(out, "Your yes of "+m.snap.mergeYes.at(it, m.now).Local().Format("15:04")+" has ended.")
	}
	if w := checksWarning(it); w != "" {
		out = append(out, w)
	}
	for _, r := range it.Reasons {
		if r = safeLine(r); r != "" {
			out = append(out, r)
		}
	}
	if it.SameModel {
		out = append(out, "same-model review")
	}
	return out
}

// checksWarning says how many of the project's own checks it changes, and where; ""
// when it changes none.
func checksWarning(it bus.MergeItem) string {
	if !it.Classified {
		return "Its files could not be read: it is treated as a change of the project's own checks."
	}
	n, cut := 0, false
	var dirs []string
	for _, p := range it.Guardrail {
		if k, err := strconv.Atoi(strings.TrimPrefix(p, "+")); err == nil && strings.HasPrefix(p, "+") { // the row's own cut: "+N"
			n, cut = n+k, true
			continue
		}
		n++
		dir := safeLine(path.Dir(p))
		if dir == "." {
			dir = "the top folder"
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	if n == 0 {
		return ""
	}
	out := fmt.Sprintf("It changes %d of the project's own checks", n)
	if n == 1 {
		out = "It changes one of the project's own checks"
	}
	if len(dirs) > 0 {
		out += ", in " + dirs[0]
		switch {
		case cut:
			out += " and more"
		case len(dirs) > 1:
			out += " and " + textfmt.Count(len(dirs)-1, "more folder")
		}
	}
	return out + "."
}

// mergeWaiting are the PRs that wait for the person: mergeable, their yes not with
// master.
func (m *Model) mergeWaiting() int {
	n := 0
	for _, it := range m.snap.mergeQ.Items {
		if st, _ := m.snap.mergeYes.of(it, m.now); it.Mergeable && st != yesWith {
			n++
		}
	}
	return n
}

// mergeBtn is a button of the window.
type mergeBtn int

const (
	btnMerge mergeBtn = iota // on a guardrail change, the field of its word
	btnRead
	btnCancel
)

// mergeBtnWords are the buttons' words.
var mergeBtnWords = map[mergeBtn]string{btnMerge: mergeButton, btnRead: readButton, btnCancel: cancelButton}

// buttons are the window's, from left to right.
func (d *mergeDialog) buttons() []mergeBtn {
	if d.onPage {
		return []mergeBtn{btnMerge, btnCancel}
	}
	return []mergeBtn{btnMerge, btnRead, btnCancel}
}

// wordWhole: the field holds the word.
func (d *mergeDialog) wordWhole() bool { return strings.TrimSpace(d.typed) == guardrailWord }

// What leaves a low window first (§4.4).
const (
	rowStays = iota
	rowBlank
	rowSize
	rowTitle2
	rowTitle
)

// mergeSpot is a button, or the field, in its row: x from the row's first cell.
type mergeSpot struct {
	b    mergeBtn
	x, w int
}

type mergeRow struct {
	line  Line
	drop  int // when it leaves; rowStays: the yes is about it, so it must be on the screen
	spots []mergeSpot
}

// mergeLayout is the window as it is laid out on this screen.
type mergeLayout struct {
	box      Rect
	question string
	rows     []mergeRow
	fits     bool // it has every row that stays
	card     Rect // the card it is about, zero when that is not drawn
}

const (
	mergeBoxW = 72
	mergePadX = 3 // from the window's edge to its text
	fieldW    = 2 + mergeTypedMax + 1
)

// mergeLayoutOf lays the open question out.
func (m *Model) mergeLayoutOf() mergeLayout {
	d := m.ui.merge
	l := mergeLayout{}
	area := m.width
	if c, ok := m.boardCardRect(d.card); ok {
		l.card, area = c, m.layout.Footer.W
	}
	w := max(8, min(mergeBoxW, area-4))
	f := m.mergeFactsOf(d.it)
	l.question = f.question(w - 6) // drawFrame's: the corners, a cell of line and a space each side
	rows := d.mergeRows(f, max(1, w-2*mergePadX))
	room := m.height - 1 - 2 // the last row is the keys'
	for drop := rowBlank; drop <= rowTitle; drop++ {
		for i := len(rows) - 1; i >= 0 && len(rows) > room; i-- {
			if rows[i].drop == drop {
				rows = slices.Delete(rows, i, i+1)
				if drop == rowTitle2 { // the line above it says it is cut
					rows[i-1].line[0].Text = wrapWords(f.title, w-2*mergePadX, 1)[0]
				}
			}
		}
	}
	l.fits = len(rows) <= room
	l.rows = rows[:max(0, min(len(rows), room))]
	h := len(l.rows) + 2
	l.box = Rect{(area - w) / 2, max(0, (m.height-1-h)/2), w, h}
	if y := l.card.Y + l.card.H; l.card.H > 0 && y+h <= m.height-1 { // under its card
		l.box.X, l.box.Y = max(0, min(l.card.X, area-w)), y
	}
	return l
}

// mergeRows are the window's rows in w cells, none left out.
func (d *mergeDialog) mergeRows(f mergeFacts, w int) []mergeRow {
	blank := mergeRow{drop: rowBlank}
	out := []mergeRow{blank}
	for i, t := range wrapWords(f.title, w, 2) {
		out = append(out, mergeRow{line: Line{{Text: t, Role: RoleText, Bold: true}}, drop: []int{rowTitle, rowTitle2}[i]})
	}
	sep, whose := " "+GlyphNone+" ", ""
	if f.task != "" {
		whose = f.task
		if f.author != "" {
			whose += sep + f.author
		}
		if room := w - Width(sep+f.commit); Width(whose) > room { // the commit is never cut
			whose = ""
			if room > 1 {
				whose = Truncate(f.task+sep+f.author, room)
			}
		}
	}
	if whose != "" {
		whose += sep
	}
	out = append(out, mergeRow{line: Line{{Text: whose + f.commit, Role: RoleMuted}}}, blank)
	if len(f.by) > 0 {
		by := f.by[len(f.by)-1]
		if i := slices.IndexFunc(f.by, func(s string) bool { return Width(s)+3 <= w }); i >= 0 {
			by = f.by[i]
		}
		mark := GlyphDone + "  "
		for _, t := range wrapWords(by, w-3, 2) {
			out = append(out, mergeRow{line: Line{{Text: mark, Role: RoleOK, Bold: true}, {Text: t, Role: RoleText}}})
			mark = "   "
		}
	}
	if f.size != "" {
		out = append(out, mergeRow{line: Line{{Text: "   " + f.size, Role: RoleText}}, drop: rowSize})
	}
	for _, s := range f.warns {
		mark := "!  "
		for _, t := range wrapWords(s, w-3, 2) {
			out = append(out, mergeRow{line: Line{{Text: mark, Role: RoleAttention, Bold: true}, {Text: t, Role: RoleAttention}}})
			mark = "   "
		}
	}
	if n := len(out); out[n-1].drop != rowBlank {
		out = append(out, blank)
	}
	if d.word {
		for _, t := range wrapWords("Type the word "+guardrailWord+" to merge.", w, 2) {
			out = append(out, mergeRow{line: Line{{Text: t, Role: RoleText}}})
		}
	}
	return append(append(out, d.buttonRows(w)...), blank)
}

// buttonRows are the buttons, on one row where they have the room.
func (d *mergeDialog) buttonRows(w int) []mergeRow {
	rows, x := []mergeRow{{}}, 0
	for _, b := range d.buttons() {
		seg := Line{dialogButton(mergeBtnWords[b], d.sel == b)}
		if b == btnMerge && d.word {
			seg = Line{{Text: "> ", Role: RoleMuted}, {Text: d.typed, Role: RoleText, Bold: true}}
			if d.sel == b {
				seg = append(seg, Seg{Text: "▏", Role: RoleAccent})
			}
			seg = append(seg, Seg{Text: strings.Repeat(" ", max(0, fieldW-seg.Width())), Role: RoleText})
		}
		r := &rows[len(rows)-1]
		if x > 0 {
			if x+2+seg.Width() > w {
				rows, x = append(rows, mergeRow{}), 0
				r = &rows[len(rows)-1]
			} else {
				r.line, x = append(r.line, Seg{Text: "  ", Role: RoleText}), x+2
			}
		}
		r.spots = append(r.spots, mergeSpot{b, x, seg.Width()})
		r.line, x = append(r.line, seg...), x+seg.Width()
	}
	return rows
}

// at is the button under (x, y).
func (l mergeLayout) at(x, y int) (mergeBtn, bool) {
	i := y - l.box.Y - 1
	if i < 0 || i >= len(l.rows) {
		return 0, false
	}
	for _, s := range l.rows[i].spots {
		if (Rect{l.box.X + mergePadX + s.x, y, s.w, 1}).contains(x, y) {
			return s.b, true
		}
	}
	return 0, false
}

// boardCardRect is where the Board draws the card keyed key, its frame included; false
// when it does not.
func (m *Model) boardCardRect(key string) (Rect, bool) {
	l := m.layout
	if key == "" || l.Tier == TierTooSmall || l.Active != PanelNow || m.rd.open() {
		return Rect{}, false
	}
	v, r := m.boardV, m.lists.now.BottomRect() // drawBoard's own
	r.Y, r.H = r.Y+v.y0(), r.H-v.y0()
	h := min(v.boardH, r.H) - boardColHead
	for _, cv := range v.cols {
		first, last := -1, -1
		for i := 0; i < min(cv.vis, h) && cv.top+i < len(cv.rows); i++ {
			if cv.rows[cv.top+i].key == key {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first >= 0 {
			return Rect{r.X + cv.x, r.Y + boardColHead + first - 1, cv.w, last - first + 2}, true
		}
	}
	return Rect{}, false
}

// drawMergeQuestion draws the window, all behind it greyed but the card it is about,
// and its keys on the last row.
func (m *Model) drawMergeQuestion(g *grid) {
	d, l := m.ui.merge, m.mergeLayoutOf()
	m.drawMergeBox(g, l)
	drawLine(g, 0, m.height-1, m.width, FitLine(d.mergeFooter(l.fits, m.width), m.width), false)
}

func (m *Model) drawMergeBox(g *grid, l mergeLayout) {
	fr := Frame{Title: Line{{Text: l.question, Role: RoleText, Bold: true}}, Focused: true, Hue: RoleAccent}
	if n := m.mergeWaiting(); n > 1 {
		if s := fmt.Sprintf("%d wait for you", n); Width(l.question)+Width(s)+9 <= l.box.W { // drawFrame: the corners, a cell around each and one between
			fr.Label = Line{{Text: s, Role: RoleMuted}}
		}
	}
	drawModalBox(g, l.box, fr, l.card)
	for i, r := range l.rows {
		drawLine(g, l.box.X+mergePadX, l.box.Y+1+i, l.box.W-2*mergePadX, r.line, false)
	}
	keepSurface(g, l.box)
}

// mergeFooter is the last row: what Enter does now, then the other keys; a note in
// their place.
func (d *mergeDialog) mergeFooter(fits bool, w int) Line {
	switch {
	case !fits:
		return Line{{Text: " make the terminal taller to answer", Role: RoleAttention}}
	case d.note != "":
		return Line{{Text: " " + d.note, Role: RoleError}}
	}
	field := d.word && d.sel == btnMerge
	var keys [][2]string
	if !field || d.wordWhole() {
		keys = append(keys, [2]string{"Enter", strings.ToLower(mergeBtnWords[d.sel])})
	}
	keys = append(keys, [2]string{GlyphArrowL + " " + GlyphArrowR, "choose"})
	if !field && !d.onPage {
		keys = append(keys, [2]string{"F", strings.ToLower(readButton)})
	}
	keys = append(keys, [2]string{"Esc", "cancel"})
	line := func() (l Line) {
		gap := " "
		for _, k := range keys {
			l = append(l, Seg{Text: gap, Role: RoleMuted}, Seg{Text: k[0], Role: RoleAccent, Bold: true}, Seg{Text: " " + k[1], Role: RoleMuted})
			gap = "   "
		}
		return l
	}
	for line().Width() > w && len(keys) > 2 { // the first and esc stay
		keys = slices.Delete(keys, len(keys)-2, len(keys)-1)
	}
	return line()
}
