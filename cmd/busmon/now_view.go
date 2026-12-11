package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The Board's words and drawer over nowOf's rows (busmon-kanban §4): the
// filter, the detail a state does not say, the drawer under a card. The
// columns are board_view.go's.

// nowUI is the Board's state (tab 1): none of it is a setting.
type nowUI struct {
	drawer string              // the row whose drawer is open, "" none
	done   bool                // d: the Done column shown
	filter string              // f: the Board's filter
	col    boardCol            // the selected column
	first  int                 // the first column shown, below five (§4.2)
	sel    map[boardCol]string // each column's selection, kept for the return
	top    map[boardCol]int    // each column's scroll
	open   map[string]bool     // groups and fold lines unfolded (enter, space)
}

// setFilter is f's (and r's) filter.
func (u *nowUI) setFilter(f string) { u.filter = f }

// nowGroupKey prefixes a group card's key on the Board.
const nowGroupKey = "grp:"

// nowInput is the snapshot's facts for nowOf: no read of its own (§8.4).
// It is nowInputOf's, with this busmon's For you (its feed's reports) and
// Requests view on top (busmon-kanban §3.4).
func (m *Model) nowInput() nowInput {
	in := nowInputOf(m.snap, m.cfg.self, m.now, nowSettings{noAccept: m.cfg.settings.NoAcceptAfter,
		noReply: m.cfg.settings.NoReplyAfter, project: m.cfg.project})
	in.workInput = m.workInput()
	return in
}

// nowFilter is §4.6's filter, parsed: its words and the rest of Activity's
// syntax (@agent, words, ANDed).
type nowFilter struct {
	all, between, done, notices bool
	agents, words               []string
}

func parseNowFilter(s string) nowFilter {
	var f nowFilter
	for _, w := range strings.Fields(strings.ToLower(s)) {
		switch {
		case w == "all":
			f.all = true
		case w == "between":
			f.between = true
		case w == "done":
			f.done = true
		case w == "notices":
			f.notices = true
		case strings.HasPrefix(w, "@") && len(w) > 1:
			f.agents = append(f.agents, w[1:])
		default:
			f.words = append(f.words, w)
		}
	}
	return f
}

// shows says whether the filter shows r.
func (f nowFilter) shows(r nowRow) bool {
	switch {
	case r.Notice && !f.notices:
		return false
	case r.Hidden && !f.all && !f.between && !f.notices:
		return false
	case f.between && !r.Between:
		return false
	case f.done && r.Section != nowDone:
		return false
	}
	for _, a := range f.agents {
		hit := strings.EqualFold(r.Owner, a)
		for _, rec := range r.Records {
			hit = hit || strings.EqualFold(rec.From, a) || strings.EqualFold(rec.To, a)
		}
		if !hit {
			return false
		}
	}
	text := strings.ToLower(strings.Join([]string{r.Key, r.Subject, r.Owner, r.State, r.Note}, " "))
	for _, w := range f.words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// nowPrio is a priority word, a glyph when narrow (the Plan's rows).
func nowPrio(p string, narrow bool) string {
	switch {
	case p == "high" && narrow:
		return GlyphUp
	case p == "low" && narrow:
		return GlyphDownArrow
	}
	return p
}

// nowRestate is the words a state already says: a phrase equal to one is
// empty, one starting with one keeps the rest.
var nowRestate = []struct{ state, words string }{
	{"review", "in review"}, {"accepted", "working"}, {"blocked", "blocked"}, {"ask", "asks you"},
	{"wait", "waits on you"}, {"merge", "ready to merge"}, {"queued", "queued"}, {nowUnclosed, "unclosed review"},
	{"failed", "dispatch failing"}, // busmon-agy-p1 item 4: the state says failed
}

// nowDetail is the detail column: the phrase, less what the state says.
// A merge row's bare "ready to merge" is "ready", the word the person reads
// in green.
func nowDetail(state, phrase string) string {
	word, _, _ := strings.Cut(state, " ") // "review 1/2" is review
	for _, r := range nowRestate {
		if r.state != word {
			continue
		}
		switch {
		case word == "merge" && phrase == r.words:
			return "ready"
		case phrase == r.words:
			return ""
		case strings.HasPrefix(phrase, r.words+", "):
			return strings.TrimPrefix(phrase, r.words+", ")
		case strings.HasPrefix(phrase, r.words+": "):
			return strings.TrimPrefix(phrase, r.words+": ")
		case strings.HasPrefix(phrase, r.words+" ") && word == "queued":
			return strings.TrimPrefix(phrase, r.words+" ")
		}
	}
	return phrase
}

// attentionGroup is a Needs attention group's key (step 1b §5): its owner
// and its cause, the phrase up to its first ":".
func attentionGroup(owner, cause string) string { return "att:" + owner + "|" + cause }

// nowCause is a row's cause: its phrase up to the first ":".
func nowCause(r nowRow) string {
	cause, _, _ := strings.Cut(r.Phrase, ":")
	return strings.TrimSpace(cause)
}

// nowRowByKey is the model's row keyed key.
func (m *Model) nowRowByKey(key string) (nowRow, bool) {
	for _, r := range m.nowM.Rows {
		if r.Key == key {
			return r, true
		}
	}
	return nowRow{}, false
}

// nowDrawer is the open row's drawer (step 1b §4), indented under the task
// column: at most 3 entries of its thread, each a dim header "from → to ·
// age" (the person is "you") and its text wrapped to 2 lines; with no
// thread, what the row knows (its own idea, a note, its progress, its
// review); then the row's keys, then a blank line.
func (m *Model) nowDrawer(r nowRow, width int) []Line {
	const indent = "    "
	in := max(10, width-listGutter-Width(indent))
	plain := func(role Role, s string) Line {
		return Line{{Text: indent}, {Text: Fit(Preview(nowScrub(s)), in), Role: role}}
	}
	var out []Line
	q := r.request
	if r.Key == aclNowKey { // the drift's lines, escaped (acl-sync S5): two, else one and how many more
		t := aclText(m.snap.acl.Rep)
		if len(t) > 2 {
			t = []string{t[0], fmt.Sprintf("%s %d more lines: v opens its box", GlyphEllipsis, len(t)-1)}
		}
		for _, l := range t {
			out = append(out, Line{{Text: indent}, {Text: Fit(Preview(l), in), Role: RoleText}})
		}
		return append(out, m.nowKeysLine(r, indent), nil)
	}
	thread := m.nowThread(r)
	// The last directive (a challenge only when the thread has none) first,
	// then the newest entries after it, three in all, oldest first.
	var picked []bus.Event
	dir := -1
	for _, typ := range []string{"directive", bus.CmdChallenge} {
		for i := len(thread) - 1; i >= 0 && dir < 0; i-- {
			if thread[i].Type == typ {
				dir = i
			}
		}
	}
	if dir >= 0 {
		picked = append(picked, thread[dir])
	}
	var rest []bus.Event
	for i := len(thread) - 1; i >= 0 && len(rest) < 3-len(picked); i-- {
		if i != dir && (dir < 0 || i > dir) {
			rest = append([]bus.Event{thread[i]}, rest...)
		}
	}
	picked = append(picked, rest...)
	for _, e := range picked {
		head := drawerFrom(e.From, m.cfg.self) + " " + GlyphArrowR + " " + drawerFrom(e.Target, m.cfg.self) + " " + GlyphNone + " " + humanAge(m.now.Sub(bus.IDTime(e.ID)))
		out = append(out, Line{{Text: indent}, {Text: Fit(Preview(head), in), Role: RoleDim}})
		text := wrapPlain(nowScrub(e.Message), in, RoleText, false)
		if len(text) > 2 {
			text = text[:2]
			text[1] = FitLine(append(text[1], Seg{Text: " " + GlyphEllipsis, Role: RoleDim}), in)
		}
		for _, tl := range text {
			out = append(out, append(Line{{Text: indent}}, tl...))
		}
	}
	if len(picked) == 0 {
		switch {
		case q != nil && q.Own != "": // status-summary §4.3: the sender's own idea (§9)
			out = append(out, plain(RoleMuted, "own: "+q.Own))
		case q != nil && q.Tracked && q.Availability == "missing":
			out = append(out, plain(RoleMuted, "body not retained"))
		case len(r.Records) > 0 && r.Records[0].Note != "" && r.Records[0].Note != r.Phrase:
			out = append(out, plain(RoleMuted, r.Records[0].Note))
		}
		switch {
		case q != nil && q.Tracked && q.State == "accepted": // progress-line §3 (§9)
			if l, ok := progressLine(*q, m.lists.reqView.paces[reqOwner(*q)], m.now); ok {
				out = append(out, append(Line{{Text: indent}}, l...))
			}
		case r.ReviewLine != "": // the model's words: the view never reads the count (§4.3, Q6)
			out = append(out, plain(RoleText, r.ReviewLine))
		}
	}
	return append(out, m.nowKeysLine(r, indent), nil)
}

// drawerFrom is a party's name in a drawer header: the person is "you".
func drawerFrom(name, self string) string {
	if name != "" && name == self {
		return "you"
	}
	return name
}

// nowKeysLine is the drawer's last line: the keys that act on the row, the
// key letters in the accent, the words dim, enter close last; while the
// person types a reply (i), the box.
func (m *Model) nowKeysLine(r nowRow, indent string) Line {
	if m.ui.line == lineNowReply && m.ui.now.drawer == r.Key {
		s, cur := m.ui.edit, m.lineCur()
		return Line{{Text: indent + GlyphPrompt + " ", Role: RoleAccent}, {Text: s[:cur] + "▏" + s[cur:], Role: RoleText}}
	}
	var ks [][2]string
	switch {
	case nowAsk(r) != "":
		ks = append(ks, [2]string{"!", "answer"})
	case nowMerge(r):
		ks = append(ks, [2]string{"m", "merge"})
	case r.Key == aclNowKey:
		ks = append(ks, [2]string{"v", "open its box"})
	case nowPromote(r):
		ks = append(ks, [2]string{"v", "type yes to promote"})
	}
	if nowWithAgent(r) {
		if r.Section == nowAttention {
			ks = append(ks, [2]string{"w", "nudge"})
		}
		ks = append(ks, [2]string{"c", "reply"}, [2]string{"i", "reply here"})
	}
	if r.Key != aclNowKey && !nowPromote(r) && m.nowHasPage(r) {
		ks = append(ks, [2]string{"v", "page"})
	}
	ks = append(ks, [2]string{"enter", "close"})
	l := Line{{Text: indent}}
	for i, k := range ks {
		if i > 0 {
			l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleDim})
		}
		l = append(l, Seg{Text: k[0], Role: RoleAccent}, Seg{Text: " " + k[1], Role: RoleDim})
	}
	return l
}

// requestFacts are a tracked request's diagnostics, as its page says them
// (tracking.go): what it waits on, its delivery, its attempts, its body.
func requestFacts(r request, now time.Time) []string {
	next, _ := nextAction(r, now)
	facts := []string{next}
	if r.Own != "" { // status-summary §4.3: the sender's own idea, in plain sight (§9: the Requests row's)
		facts = append(facts, "own: "+Preview(r.Own))
	}
	facts = append(facts, deliveryWords(r.Delivery))
	if r.Attempts > 1 {
		facts = append(facts, fmt.Sprintf("%d delivery attempts", r.Attempts))
	}
	if av := availabilityWords(r.Availability); av != "" {
		facts = append(facts, av)
	}
	return facts
}

func cmpList(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}

// nowThread is the cmd entries of r's thread, oldest first: its request's
// thread, its threads' ids (busmon's retained cmd stream, §4.4).
func (m *Model) nowThread(r nowRow) []bus.Event {
	ids := map[string]bool{}
	if r.request != nil && r.request.Thread != "" {
		ids[r.request.Thread] = true
	}
	for _, rec := range r.Records {
		if rec.Kind == "thread" || rec.Kind == "gate" {
			ids[rec.ID] = true
		}
	}
	var out []bus.Event
	for _, e := range m.snap.cmdHistory {
		if e.Kind == "cmd" && (ids[e.ID] || ids[e.Ref]) {
			out = append(out, e)
		}
	}
	return out
}

// nowAsk is r's open ask, "" none.
func nowAsk(r nowRow) string {
	for _, rec := range r.Records {
		if rec.Kind == "ask" {
			return rec.ID
		}
	}
	return ""
}

func nowMerge(r nowRow) bool {
	return slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" })
}
