package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Board's words and drawer over nowOf's rows (busmon-kanban §4): the
// filter, the detail a state does not say, the drawer under a card. The
// columns are board_view.go's.

// nowUI is the Board's state (tab 1): none of it is a setting.
type nowUI struct {
	selKey string              // the selected card's key: after each build its column is the active one (§4.1)
	moved  bool                // a movement key (j k h l, a click) since the last build: the detail pane follows the selection
	done   bool                // d: the Done column shown
	filter string              // f: the Board's filter
	col    boardCol            // the selected column
	first  int                 // the first column shown, below five (§4.2)
	sel    map[boardCol]string // each column's selection, kept for the return
	top    map[boardCol]int    // each column's scroll
	open   map[string]bool     // groups unfolded (enter, space)
	titles map[string]string   // each request's first line, by its id (noteTitles)
	youAt  string              // the entry T or a click last went to (youKey), and its place on the For you line
	youIdx int
	// The card the person last selected and its column (board-redesign
	// §3.2): when a build loses it, gone is its key and the selection stays
	// on its empty slot (Q6, "Stay on slot") until the person moves.
	lastKey string
	lastCol boardCol
	gone    string
	detail  bool // the narrow tier: the detail over the list, full width (enter; esc returns)
	// The Queue drawer (board-v3-plan §4): its mode, whether it has the
	// focus (the list then holds its rows), its filter, its selection by
	// key and its scroll. Memory only.
	queue   queueMode
	qFocus  bool
	qFilter queueFilter
	qSel    string
	qTop    int
}

// setFilter is f's filter.
func (u *nowUI) setFilter(f string) { u.filter = f }

// nowGroupKey prefixes a group card's key on the Board.
const nowGroupKey = "grp:"

// nowInput is the snapshot's facts for nowOf: no read of its own (§8.4).
// It is nowInputOf's, with this busmon's For you (its feed's reports) on
// top (busmon-kanban §3.4).
func (m *Model) nowInput() nowInput {
	in := nowInputOf(m.snap, m.cfg.self, m.now, nowSettings{noAccept: m.cfg.settings.NoAcceptAfter,
		noReply: m.cfg.settings.NoReplyAfter, project: m.cfg.project})
	in.workInput = m.workInput()
	in.chats = m.chatReplies()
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

// nowRowByKey is the model's row keyed key.
func (m *Model) nowRowByKey(key string) (nowRow, bool) {
	for _, r := range m.nowM.Rows {
		if r.Key == key {
			return r, true
		}
	}
	return nowRow{}, false
}

// drawerMax is the most lines a card's drawer takes, its rule included
// (busmon-kanban PR2: enough that v is not needed, about ten lines).
const drawerMax = 10

// nowDrawer is the open row's drawer (busmon-kanban PR2), indented under
// the inspector's fields (board-v3-plan §3.3): what the card needs from the person, its last
// message in full (a dim header "from → to · age", the person "you"), its
// linked PRs, its plan's done and remaining, what the row knows besides (its
// own idea, its progress, its review), then the row's keys and a blank line.
// The message gives way first: past most lines (drawerMax at least, the
// detail pane's rows, board-redesign §3.2) its rest is said, v reads it. A
// PR's, the plan's and the review's line wrap to two in the pane's width.
func (m *Model) nowDrawer(r nowRow, width, most int) []Line {
	most = max(most, drawerMax)
	const indent = "    "
	in := max(10, width-listGutter-Width(indent))
	plain := func(role Role, s string) Line {
		return Line{{Text: indent}, {Text: Fit(Preview(nowScrub(s)), in), Role: role}}
	}
	wrapped := func(s string, role Role, most int) []Line {
		var out []Line
		text := wrapPlain(nowScrub(s), in, role, false)
		if len(text) > most {
			text = text[:most]
			text[most-1] = FitLine(append(text[most-1], Seg{Text: " " + GlyphEllipsis, Role: RoleDim}), in)
		}
		for _, tl := range text {
			out = append(out, append(Line{{Text: indent}}, tl...))
		}
		return out
	}
	var out []Line
	q := r.request
	if r.Key == aclNowKey { // the drift's lines, escaped (acl-sync S5): two, else one and how many more
		t := aclText(m.snap.acl.Rep)
		if len(t) > 2 {
			t = []string{t[0], fmt.Sprintf("%s %d more lines: v opens its box", GlyphEllipsis, len(t)-1)}
		}
		for _, l := range t { // each on two lines at most: the pane is a quarter (board-v3-plan §3.1)
			out = append(out, wrapped(Preview(l), RoleText, 2)...)
		}
		return append(out, m.nowKeysLine(r, indent), nil)
	}
	var needs []Line
	if s := m.drawerNeeds(r); s != "" {
		needs = wrapped("needs you: "+s, RoleAccent, 3)
	}
	var tail []Line
	for _, s := range m.drawerPRs(r) {
		tail = append(tail, wrapped(s, RoleText, 2)...)
	}
	if s := m.drawerPlan(r); s != "" {
		tail = append(tail, wrapped(s, RoleText, 2)...)
	}
	last, has := m.drawerLast(r)
	switch {
	case q != nil && q.Own != "": // status-summary §4.3: the sender's own idea (§9)
		tail = append(tail, plain(RoleMuted, "own: "+q.Own))
	case !has && q != nil && q.Tracked && q.Availability == "missing":
		tail = append(tail, plain(RoleMuted, "body not retained"))
	case !has && len(r.Records) > 0 && r.Records[0].Note != "" && r.Records[0].Note != r.Phrase:
		tail = append(tail, plain(RoleMuted, r.Records[0].Note))
	}
	switch {
	case q != nil && q.Tracked && q.State == "accepted": // progress-line §3 (§9)
		if l, ok := progressLine(*q, m.lists.reqView.paces[reqOwner(*q)], m.now); ok {
			tail = append(tail, append(Line{{Text: indent}}, l...))
		}
	case r.ReviewLine != "": // the model's words: the view never reads the count (§4.3, Q6)
		tail = append(tail, wrapped(r.ReviewLine, RoleText, 2)...)
	}
	var ex []Line // the card's last exchange (board-plan-refinements §7), a line each
	for _, e := range m.drawerExchange(r) {
		ex = append(ex, append(Line{{Text: indent}}, m.exchangeLine(e, in)...))
	}
	if most := most - 2 - len(needs) - len(ex); len(tail) > most { // the rule and the keys line: the rest said, v reads it
		cut := len(tail) - (most - 1)
		tail = append(tail[:most-1], plain(RoleDim, fmt.Sprintf("%s %d more lines: v reads them", GlyphEllipsis, cut)))
	}
	room := most - 2 - len(needs) - len(ex) - len(tail)
	var msg []Line
	if has && room >= 2 {
		head := drawerFrom(cmp.Or(last.From, last.Agent), m.cfg.self) // a report's sender is its Agent
		if last.Target != "" {
			head += " " + GlyphArrowR + " " + drawerFrom(last.Target, m.cfg.self)
		}
		head += " " + GlyphNone + " " + humanAge(m.now.Sub(bus.IDTime(last.ID)))
		msg = append(msg, plain(RoleDim, head))
		text := wrapPlain(nowScrub(cmp.Or(last.Full, last.Message)), in, RoleText, false) // a report's Message may be its headline
		if 1+len(text) > room {
			cut := len(text) - (room - 2)
			text = append(text[:room-2], Line{{Text: fmt.Sprintf("%s %d more lines: v reads it", GlyphEllipsis, cut), Role: RoleDim}})
		}
		for _, tl := range text {
			msg = append(msg, append(Line{{Text: indent}}, tl...))
		}
	}
	out = append(append(append(append(out, needs...), ex...), msg...), tail...)
	return append(out, m.nowKeysLine(r, indent), nil)
}

// drawerExchange is the card's last exchange (board-plan-refinements §7):
// the person's messages sent from it (its chip's context) and the replies
// to them, the last two, oldest first; none for a card no chip names.
func (m *Model) drawerExchange(r nowRow) []bus.Event {
	ch, ok := chipOf(PanelNow, r.Key)
	if !ok || cardKeyOfContext(ch.ctx) != r.Key {
		return nil
	}
	var evs []bus.Event
	for _, fl := range m.feed.feed {
		if e := fl.ev; !fl.sep && e.Kind == "cmd" && (e.Type == bus.CmdDirective || e.Type == bus.CmdReply) {
			evs = append(evs, e)
		}
	}
	slices.SortStableFunc(evs, func(a, b bus.Event) int { // a reply after the message it answers
		switch {
		case bus.IDLess(a.ID, b.ID):
			return -1
		case bus.IDLess(b.ID, a.ID):
			return 1
		}
		return 0
	})
	self := m.cfg.self
	mine := map[string]bool{}
	var ex []bus.Event
	for _, e := range evs {
		switch {
		case e.From == self && e.Context == ch.ctx:
			mine[e.ID] = true
			ex = append(ex, e)
		case e.Target == self && e.Ref != "" && mine[e.Ref]:
			ex = append(ex, e)
		}
	}
	return ex[max(0, len(ex)-2):]
}

// exchangeLine is one message of the exchange in w cells: its time, who
// wrote it as the chat says it (you only for an id busmon sent, an agent
// unverified), its text on one line.
func (m *Model) exchangeLine(e bus.Event, w int) Line {
	l := Line{{Text: bus.IDTime(e.ID).Local().Format("15:04") + " ", Role: RoleMuted}}
	switch {
	case e.From == m.cfg.self && slices.Contains(m.cache_().Sent, e.ID):
		l = append(l, Seg{Text: "you", Role: RoleAccent, Bold: true})
	case e.From == m.cfg.self:
		l = append(l, Seg{Text: "you? (unverified)", Role: RoleAttention})
	default:
		l = append(l, Seg{Text: Preview(e.From), Role: RoleText, Bold: true}, Seg{Text: " (unverified)", Role: RoleDim})
	}
	l = append(l, Seg{Text: ": ", Role: RoleDim}, Seg{Text: Preview(nowScrub(e.Message)), Role: RoleText})
	return FitLine(l, w)
}

// drawerNeeds is what the card asks of the person, in full: an ask's first
// open question (and how many more), else the words of the For you item it
// stands for; "" none.
func (m *Model) drawerNeeds(r nowRow) string {
	if id := nowAsk(r); id != "" {
		for _, a := range m.snap.asks {
			if a.ID != id {
				continue
			}
			var open []string
			for _, q := range a.Questions {
				if q.Answer == nil && strings.TrimSpace(q.Question) != "" {
					open = append(open, strings.TrimSpace(q.Question))
				}
			}
			if len(open) > 1 {
				return fmt.Sprintf("%s (%d more questions)", open[0], len(open)-1)
			}
			if len(open) == 1 {
				return open[0]
			}
		}
	}
	for _, it := range m.forYou {
		if it.Rank != rankUnread && (it.Key == r.Key || nowJoins(r, it.Key)) {
			return strings.TrimSpace(cmp.Or(it.Question, it.Text))
		}
	}
	return ""
}

// drawerLast is the card's last message: its thread's newest entry; with
// no thread, the newest Activity line its For you item holds (a waiting
// agent's report, the report stream's: never in the cmd history).
func (m *Model) drawerLast(r nowRow) (bus.Event, bool) {
	if th := m.nowThread(r); len(th) > 0 {
		return th[len(th)-1], true
	}
	held := map[string]bool{}
	for _, it := range m.forYou {
		if it.Key == r.Key || nowJoins(r, it.Key) {
			for _, id := range append(append(slices.Clone(it.IDs), it.Held...), it.EventID) {
				held[id] = id != ""
			}
		}
	}
	var last bus.Event
	for _, fl := range m.feed.feed {
		if !fl.sep && held[fl.ev.ID] && (last.ID == "" || !bus.IDTime(fl.ev.ID).Before(bus.IDTime(last.ID))) {
			last = fl.ev
		}
	}
	return last, last.ID != ""
}

// drawerPRs are the card's linked PRs, a line each: its merge items (the
// number, the title, CI, the approvals), then its plan task's PR when no
// merge item is that one.
func (m *Model) drawerPRs(r nowRow) []string {
	var out []string
	seen := map[int]bool{}
	for _, rec := range r.Records {
		if rec.Kind != "merge" {
			continue
		}
		for _, it := range m.snap.mergeQ.Items {
			if it.Head != rec.ID {
				continue
			}
			s := "branch " + it.Branch
			if it.Number > 0 {
				s, seen[it.Number] = "PR #"+strconv.Itoa(it.Number), true
			}
			if it.Title != "" {
				s += " " + it.Title
			}
			if it.CI != "" {
				s += " " + GlyphNone + " CI " + it.CI
			}
			if it.Conflict == "conflict" {
				s += " " + GlyphNone + " conflict"
			}
			if n := len(it.Approvers); n > 0 {
				s += " " + GlyphNone + " " + textfmt.Count(n, "approval")
			}
			out = append(out, s)
		}
	}
	if pr, ok := m.drawerPlanRow(r); ok && pr.PR > 0 && !seen[pr.PR] {
		out = append(out, "PR #"+strconv.Itoa(pr.PR))
	}
	return out
}

// drawerPlanRow is the card's plan row.
func (m *Model) drawerPlanRow(r nowRow) (plan.Row, bool) {
	rows := m.snap.planState.rows
	if !m.snap.planState.loaded || r.planIdx < 0 || r.planIdx >= len(rows) {
		return plan.Row{}, false
	}
	return rows[r.planIdx], true
}

// drawerPlan is the card's plan progress (busmon-kanban PR2's Done and
// Remaining): over its plan task's group (the whole plan when the task has
// none), how many tasks are done, how many remain, and the next to start;
// "" when no plan task is the card's.
func (m *Model) drawerPlan(r nowRow) string {
	pr, ok := m.drawerPlanRow(r)
	if !ok {
		return ""
	}
	st := m.snap.planState
	name := cmp.Or(st.file.Plan, "plan")
	for _, g := range st.file.Groups {
		if pr.Task.Group != "" && g.ID == pr.Task.Group {
			name = cmp.Or(g.Title, g.ID)
		}
	}
	done, left, next := 0, 0, ""
	for _, row := range st.rows {
		if pr.Task.Group != "" && row.Task.Group != pr.Task.Group {
			continue
		}
		switch {
		case row.State == plan.Done:
			done++
		default:
			left++
			if next == "" && row.State == plan.Upcoming && row.Task.ID != pr.Task.ID {
				next = row.Task.ID
			}
		}
	}
	s := fmt.Sprintf("%s: %d done %s %d remaining", name, done, GlyphNone, left)
	if next != "" {
		s += " " + GlyphNone + " next " + next
	}
	return s
}

// drawerFrom is a party's name in a drawer header: the person is "you".
func drawerFrom(name, self string) string {
	if name != "" && name == self {
		return "you"
	}
	return name
}

// nowKeysLine is the drawer's last line: the keys that act on the row, the
// key letters in the accent, the words dim; while the
// person types a reply (i), the box.
func (m *Model) nowKeysLine(r nowRow, indent string) Line {
	if m.ui.line == lineNowReply && m.ui.now.selKey == r.Key {
		s, cur := m.ui.edit, m.lineCur()
		return Line{{Text: indent + GlyphPrompt + " ", Role: RoleAccent}, {Text: s[:cur] + "▏" + s[cur:], Role: RoleText}}
	}
	var ks [][2]string
	switch {
	case nowAsk(r) != "":
		ks = append(ks, [2]string{"!", "answer"})
	case nowMergeAsks(r):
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
		ks = append(ks, [2]string{"c", "reply"}, [2]string{"r", "reply here"})
	}
	if r.Key != aclNowKey && !nowPromote(r) && m.nowHasPage(r) {
		ks = append(ks, [2]string{"v", "page"})
	}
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

// nowMergeAsks: m may do something on r: a merge of it is not with master.
func nowMergeAsks(r nowRow) bool {
	return slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" && rec.yes != yesWith })
}

func nowMerge(r nowRow) bool {
	return slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" })
}
