package main

import (
	"cmp"
	"context"
	"fmt"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The reader (busmon Charm spec, "Reading"): every overlay that shows text is
// a page on a stack; the top page replaces the lower zone (the tabbed panel
// and the input), the header, For you and Agents stay. Esc returns to the
// page that opened it, then to the panels with their selection as it was.
// Bodies are built on the update path (refresh), at the zone's width, and
// rebuilt only when their data, width, palette or state changed.

// page is one reader page.
type page struct {
	kind        overlayKind
	serial      int    // its identity on the stack: a thread read finds its page by it
	key         string // its subject: an event id, an agent, a task, a request key, an ask id
	title       string
	body        []Line
	plain       string // y
	threadPlain string // Y
	top         int    // the first body line shown
	built       pageStamp
	dirty       bool   // its own state changed since the build (cursor, thread)
	fixed       bool   // its body was given at open (services, a verdict): never rebuilt
	drawer      bool   // ovPlan opened as the plan drawer (p, P): at the wide tier, under For you (views-redesign §4.1)
	detail      []Line // ovPlan: the selected task's detail (wide tier), drawn under the body, inside the frame (views-redesign §4.1)

	plainWhat, threadWhat string // what y and Y copy, as the frame and the footer name it ("" = text, thread)

	ev     bus.Event // ovMessage
	at     time.Time
	thread threadState

	ask   askPanel   // ovAsk: the question and option under the cursor
	spans []lineSpan // ovAsk: each option's lines, "Other" last; nil once answered

	projRow adminRow // ovProjectDetail: the row it shows, rebuilt when its memory is read

	term *termView // ovAgent: the last read of its terminal on a holder (termpreview.go); nil none yet
	// ovAgent with a terminal read: its screen frame (agent-detail-frames):
	// the lines (through Preview), the terminal's size (cols, rows; 0
	// unknown), the frame's label, how many lines up from the tail and
	// cells right it is moved, and whether it has the focus (else Info).
	screen      []string
	screenSize  [2]int
	screenLabel Line
	screenUp    int
	screenLeft  int
	focusScreen bool
	infoOpen    bool // z: Info opened in a short terminal (folded otherwise, Q3)
	infoLine    Line // folded Info's one line

	sel       int        // ovPlan: the selected item; ovRecap: the cursor's row
	expanded  bool       // ovPlan: the done group is open
	laterOpen bool       // ovPlan: LATER open below the wide tier (views-redesign §4)
	items     []planItem // ovPlan

	from     PanelID // the list the page was opened from (A5: n/p move in it)
	fromList bool
	fromKey  string   // the list item this page shows
	fromKeys []string // that list's selectable keys, in order, when the walk began

	health healthView   // ovHealth: its rows open in place and a (sel: the selected row)
	hitems []healthItem // ovHealth: its selectable rows

	ideas  ideasView    // ovIdeas: its filter and picker (sel: the selected row); ovIdea: its picker
	iitems []ideaItem   // ovIdeas: its selectable rows
	mem    *memoryView  // ovMemory, ovMemoryTopic: the store as read when the page opened
	mitems []memoryItem // ovMemory: its selectable rows
	ctx    []ctxRef     // an item's page: its Context lines, opened by 1-3 or a click (triage-dedupe §5)
	links  []pageLink   // the body's ids as links, as built (status-summary §5.2)
	link   int          // the link tab chose, 1-based; 0 none (Enter then opens no link)
	unfold bool         // ovMessage: the report's sources line unfolded (s, status-summary §5.3)
	titems []triageRow  // ovTriageSummary: its rows (sel: the selected one)
	oitems []memoryItem // ovMemoryTopic: its observations, selectable for x
	forget string       // ovMemoryTopic: the observation x asks about, until y or another key

	item *attentionItem // the For you item this page was opened as (openForYouItem): its Context outlives the item

	svc        *svcFacts   // ovServices: the facts the cards show (sel: the card selected)
	about      *aboutState // ovAbout: the versions and the packet's run
	svcBusy    bool        // ovServices, ovRedis: a refresh read is in flight
	lead       string      // ovMessage, ovRequest: a first muted line (the Requests section's sentence)
	recap      recapModel  // ovRecap: the recap as shown, re-filtered at each build for the tier
	recapAll   recapModel  // ovRecap: the recap as built, unfiltered
	recapLine  int         // ovRecap: the body line of the cursor's row
	recapOlder bool        // ovRecap: o shows the For you items older than a day

	proj       *adminView  // ovProjects: the page's read (projects_admin.go)
	plines     []int       // ovProjects: each row's first body line
	hist       *histView   // ovHistory: what the load read
	histFilter feedFilter  // ovHistory: / and t narrow it
	slog       *svcLogView // ovServiceLog: the lines read back; a and f redraw from them
	fromHist   bool        // ovMessage opened from History: n/p step through it
	hrows      []histItem  // ovHistory: its selectable rows (sel: the selected one)
	histKey    histKey     // ovHistory: what histRows were built for
	histRows   []Line      // ovHistory: the rows built, none marked (markHistRow)
	histTitle  string
	audit      *auditView  // ovAudit: the read and the filter (sel: the selected row)
	aitems     []auditItem // ovAudit: its selectable rows

	set *settingsPage // ovSettings: its rows and the change in progress (sel: the selected row)
	ns  *notifySetup  // ovNotifySetup: its step, fields and outcome
}

// pageStamp is what a body was built for.
type pageStamp struct {
	gen, width int
	rows       int // the reader's rows: the agent page's frames fit or not (agent-detail-frames)
	pal        Palette
}

// reader is the page stack, behind a pointer like the lists.
type reader struct {
	pages    []page
	serial   int                      // the last page's serial
	answered map[string]bus.AskAnswer // answers sent from here the poll has not brought yet (ask|question)
	sending  map[string]bool          // ask|question being sent: a second pick sends nothing
}

func newReader() *reader {
	return &reader{answered: map[string]bus.AskAnswer{}, sending: map[string]bool{}}
}

func (r *reader) open() bool { return len(r.pages) > 0 }

func (r *reader) top() *page {
	if len(r.pages) == 0 {
		return nil
	}
	return &r.pages[len(r.pages)-1]
}

// threadMsg is a message page's thread, read by threadCmd for the page of
// that serial.
type threadMsg struct {
	serial  int
	id      string
	entries []bus.Event
	err     error
}

// servicesMsg is the Services page's body, read by servicesCmd (it reads the
// local logs from disk).
type servicesMsg struct {
	facts  svcFacts
	serial int  // the page it refreshes; 0 opens one
	once   bool // a read out of the tick chain (after a restart): it schedules no tick
}

// svcRefreshEvery: while the Services or Redis page is open, its facts are
// read again this often (busmon-f3-live): a card judged once at the open
// would age into "down" while the header, read every second, says ready.
const svcRefreshEvery = 5 * time.Second

// svcTickMsg asks for the next read of the page with that serial.
type svcTickMsg struct{ serial int }

// svcTick schedules the page's next read. Each read schedules the next
// only once it is back, so reads never overlap; a page closed meanwhile
// ends the chain (svcRefresh finds no page).
func svcTick(serial int) tea.Cmd {
	return tea.Tick(svcRefreshEvery, func(time.Time) tea.Msg { return svcTickMsg{serial: serial} })
}

// svcPage is the open Services or Redis page with that serial.
func (m *Model) svcPage(serial int) *page {
	i := slices.IndexFunc(m.rd.pages, func(p page) bool {
		return p.serial == serial && (p.kind == ovServices || p.kind == ovRedis)
	})
	if i < 0 {
		return nil
	}
	return &m.rd.pages[i]
}

// svcRefresh reads the page again, unless it is gone or a read is in flight;
// a page under another one keeps its chain without reading.
func (m *Model) svcRefresh(serial int) tea.Cmd {
	p := m.svcPage(serial)
	if p == nil || p.svcBusy {
		return nil
	}
	if p != m.rd.top() {
		return svcTick(serial)
	}
	p.svcBusy = true
	if p.kind == ovRedis {
		return m.redisPageCmd(serial)
	}
	return m.servicesCmd(serial)
}

// gotServices opens the Services page, or refreshes it in place (the card
// selected stays), then schedules its next read.
func (m *Model) gotServices(msg servicesMsg) tea.Cmd {
	f := msg.facts
	if msg.serial == 0 {
		cmd := m.push(page{kind: ovServices, title: "Services", svc: &f})
		return tea.Batch(cmd, svcTick(m.rd.serial))
	}
	p := m.svcPage(msg.serial)
	if p == nil {
		return nil
	}
	p.svc, p.svcBusy, p.dirty = &f, false, true
	m.refresh()
	if msg.once {
		return nil
	}
	return svcTick(msg.serial)
}

// gotRedisPage is gotServices for the Redis page.
func (m *Model) gotRedisPage(msg redisPageMsg) tea.Cmd {
	if msg.serial == 0 {
		cmd := m.push(page{kind: ovRedis, title: "Redis", body: msg.body, fixed: true})
		return tea.Batch(cmd, svcTick(m.rd.serial))
	}
	p := m.svcPage(msg.serial)
	if p == nil {
		return nil
	}
	p.body, p.svcBusy = msg.body, false
	m.refresh()
	return svcTick(msg.serial)
}

// serviceLogMsg is a service's log tail, read by serviceLogCmd.
type serviceLogMsg struct {
	kind string
	view svcLogView
}

// answerMsg is the result of one answer sent by answerCmd.
type answerMsg struct {
	ask          bus.Ask
	qid, header  string
	choice, text string
	id           string // the ask the answer landed on (a replacement's id)
	left         int
	err          error
	key          string // ask|question as sent
}

// readerRect is the reader's zone: the tabbed panel and the input, or at the
// narrow tier the view, down to the footer.
//
// The plan drawer, at the wide tier, is under For you (whose rows are its
// own then: shellDrawer), the whole width, down to the footer; a page opened
// from it is drawn there too: the bottom page's flag decides for the whole
// stack (home-inbox-drawer §4.4, views-redesign §4.1 point 1).
func (m *Model) readerRect() Rect {
	l := m.layout
	if l.Tier == TierWide && len(m.rd.pages) > 0 && m.rd.pages[0].drawer {
		if l.Drawer.H > 0 { // sized to its content (fitDrawer, views-redesign §4.2)
			return l.Drawer
		}
		y := l.ForYou.Y + l.ForYou.H
		return Rect{0, y, m.width, l.Footer.Y - y}
	}
	switch l.Tier {
	case TierWide, TierMedium:
		return Rect{0, l.Lower.Y, m.width, l.Footer.Y - l.Lower.Y}
	case TierNarrow:
		r := l.rect(l.Active)
		return Rect{0, r.Y, m.width, l.Footer.Y - r.Y}
	}
	return Rect{}
}

func (r Rect) contains(x, y int) bool { return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H }

// readerWidth is the body's width: inside the frame, one space each side.
func (m *Model) readerWidth() int { return max(20, m.readerRect().W-4) }

func (m *Model) readerRows() int { return max(0, m.readerRect().H-2) }

// pageRows is the top page's body rows: the reader's, less the plan's
// detail drawn under the body (views-redesign §4.1).
func (m *Model) pageRows(p *page) int {
	if p == nil {
		return m.readerRows()
	}
	if _, info, ok := m.agentFrames(p); ok { // the agent page: Info's rows
		return max(0, info.H-2)
	}
	return max(0, m.readerRows()-len(p.detail))
}

// push opens a page over the current one; a message page also reads its thread.
func (m *Model) push(p page) tea.Cmd {
	if p.kind == ovMessage {
		m.markLineRead(p.ev.ID) // opening a line reads it, a report row's notices too
	}
	if p.kind == ovHealth {
		m.cfg.acl.Kick() // F5 checks the broker ACL again (acl-sync §5)
	}
	m.rd.serial++
	p.serial = m.rd.serial
	m.rd.pages = append(m.rd.pages, p)
	m.refresh()
	if p.kind == ovMessage && p.thread.ID != "" && !p.thread.Loaded {
		return m.threadCmd(p.serial, p.thread.ID)
	}
	if p.kind == ovAgent { // its terminal's preview, read while the page is open
		return m.termRead(p.serial)
	}
	return nil
}

// pop returns to the page below, or to the panels.
func (m *Model) pop() {
	if n := len(m.rd.pages); n > 0 {
		m.rd.pages = m.rd.pages[:n-1]
		if p := m.rd.top(); p != nil {
			p.dirty = true // built for another width or generation maybe: rebuild
		}
	}
	m.walkCheck()
	m.refresh()
}

// closeReader leaves every page.
func (m *Model) closeReader() {
	m.rd.pages = nil
	m.walkCheck()
	m.refresh()
}

func (m *Model) threadCmd(serial int, id string) tea.Cmd {
	w, ctx := m.cfg.w, m.cfg.ctx
	if w == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		entries, err := w.Thread(c, id)
		return threadMsg{serial: serial, id: id, entries: entries, err: err}
	}
}

// gotThread puts a thread read in its page, wherever it is on the stack
// (another page may have been pushed over it), unless the page has gone.
func (m *Model) gotThread(msg threadMsg) {
	i := slices.IndexFunc(m.rd.pages, func(p page) bool { return p.serial == msg.serial })
	if i < 0 || m.rd.pages[i].kind != ovMessage || m.rd.pages[i].thread.ID != msg.id {
		return
	}
	p := &m.rd.pages[i]
	p.thread = threadState{ID: msg.id, Entries: msg.entries, Loaded: true, Err: msg.err}
	p.dirty = true
	m.refresh()
}

// servicesCmd reads the Services page's facts for the page with serial (0:
// a new one), the records fresh from the bus; the last poll's stand in when
// that read fails.
func (m *Model) servicesCmd(serial int) tea.Cmd {
	inst, recs, r, ctx, project, docker, holders := m.snap.svcInst, m.snap.svcRecs, m.cfg.reader, m.cfg.ctx, m.cfg.project, m.cfg.docker, m.cfg.holders
	rt := brokerrt.Of(m.env) // broker.runtime, through busmon's environment (foureyes: a test can set it)
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if r != nil {
			c, cancel := context.WithTimeout(ctx, 2*time.Second)
			if i, rs, err := r.ServiceStates(c); err == nil {
				inst, recs = i, rs
			}
			cancel()
		}
		host, _ := os.Hostname()
		return servicesMsg{facts: gatherServices(ctx, r, project, inst, recs, host, docker, holders, rt), serial: serial}
	}
}

// serviceLogCmd reads the selected service's log tail (and its crash file).
func (m *Model) serviceLogCmd(kind string) tea.Cmd {
	rec, ok := m.snap.svcRecs[kind]
	if !ok {
		return nil
	}
	width := m.readerWidth()
	return func() tea.Msg {
		host, _ := os.Hostname()
		return serviceLogMsg{kind: kind, view: serviceLogView(rec, kind, host, width)}
	}
}

// The pages a key or a row opens.

func messagePage(e bus.Event, at time.Time) page {
	p := page{kind: ovMessage, key: e.ID, ev: e, at: at, thread: threadState{ID: threadID(e)}}
	if p.thread.ID == "" {
		p.thread.Loaded = true
	}
	return p
}

func (m *Model) pushMessage(e bus.Event, at time.Time) tea.Cmd { return m.push(messagePage(e, at)) }

// withLead is body under a muted first line and a blank one; body itself
// when there is no lead.
func withLead(lead string, body []Line) []Line {
	if lead == "" {
		return body
	}
	return append([]Line{{S(RoleMuted, lead)}, nil}, body...)
}

func (m *Model) pushAgent(name string) tea.Cmd {
	if m.snap.agents[name] == nil {
		return nil
	}
	return m.push(page{kind: ovAgent, key: name})
}

// pushAsk opens the ask in the reader's ask mode, on its first open question.
func (m *Model) pushAsk(id string) tea.Cmd {
	a, ok := findAsk(m.snap.asks, id)
	if !ok || len(a.Questions) == 0 {
		return nil
	}
	a = m.withLocalAnswers(a)
	q := max(firstOpenQuestion(a, 0), 0)
	return m.push(page{kind: ovAsk, key: id, ask: askPanel{id: id, q: q, opt: recommendedIndex(a.Questions[q].AskQuestion)}})
}

// pushAskOf opens the agent's open ask, or with "" the oldest one.
func (m *Model) pushAskOf(agent string) tea.Cmd {
	for _, a := range openAsks(m.snap.asks) {
		if agent == "" || a.From == agent {
			return m.pushAsk(a.ID)
		}
	}
	m.ui.flash, m.ui.flashErr = "no open question", false
	return nil
}

func (m *Model) pushPlan() tea.Cmd {
	if !m.snap.planState.loaded {
		m.ui.flash, m.ui.flashErr = "no plan loaded (master: agentbus plan draft, the person's yes, then plan load)", false
		return nil
	}
	return m.push(page{kind: ovPlan, drawer: true})
}

// planDrawerWidths is the plan page's list width and whether the selected
// task's detail goes under it (the wide tier, §4.1).
func (m *Model) planDrawerWidths() (list int, side bool) {
	return planTabWidths(m.readerWidth(), m.layout.Tier)
}

// buildPage (re)builds the top page's body when it is stale; it reports
// false when the page has nothing left to show (its ask closed).
func (m *Model) buildPage() bool {
	p := m.rd.top()
	if p == nil || m.width == 0 {
		return true
	}
	width := m.readerWidth()
	stamp := pageStamp{gen: m.gen, width: width, rows: m.readerRect().H, pal: th.Palette()}
	if p.fixed || (!p.dirty && p.built == stamp && p.body != nil) {
		m.clampPage(p)
		return true
	}
	m.cache.builds++
	// The bodies read the overlay width global (detail.go); the shell sets it
	// for the build, on the update path. Step c removes the global.
	old := mdWidth
	mdWidth = width
	defer func() { mdWidth = old }()
	s, now := m.snap, m.now
	p.plain, p.threadPlain = "", ""
	switch p.kind {
	case ovMessage:
		p.title = detailTitle(p.ev)
		p.body = withLead(p.lead, detailTextOf(p.ev, p.at, now, p.thread, boardTask(s.board), p.unfold))
		p.plain, p.threadPlain = detailPlain(p.ev), threadPlain(p.ev, p.thread)
	case ovAgent:
		a := s.agents[p.key]
		if a == nil {
			break // gone from the snapshot: the last body stays
		}
		title, detail := agentDetail(p.key, a, p.key == s.pilot, s.board, m.feed.feed, now)
		var b body
		var asks [][]Line // each open ask's summary leads, the newest first
		for _, ask := range openAsks(s.asks) {
			if ask.From == p.key {
				asks = append([][]Line{askSummary(ask)}, asks...)
			}
		}
		for _, l := range asks {
			b.join(l)
		}
		snap, has := s.budgets[a.provider]
		until, isHeld := held(s.holds, a.provider, now)
		p.screen, p.screenLabel = nil, nil
		p.infoLine = agentInfoLine(a, now)
		if p.term != nil {
			v := *p.term
			v.heading = attentionWords(a)                  // blocked or stuck: the words lead the screen (agent-screen-blocked §3)
			if v.found && v.err == nil && m.framesFit(p) { // its own frame above Info (agent-detail-frames)
				p.screen, p.screenLabel = termScreen(v)
				p.screenSize = [2]int{v.cols, v.rows}
			} else {
				b.join(termPreviewLines(v, width))
			}
		}
		b.join(detail).join(backgroundSection(a, p.term, now)).join(quotaDetail(a.provider, snap, has, until, isHeld, now))
		for _, l := range loginHoldLines(map[string]*agentState{p.key: a}) { // its own login hold (login-updates r9 §3.6)
			b.segs(l...).text("\n")
		}
		p.title, p.body, p.plain = title, b.Lines(), agentDetailPlain(a)
		p.plainWhat, p.threadWhat, p.threadPlain = "status", "report", ""
		if rep, _, ok := lastReport(p.key, m.feed.feed); ok { // the report the page shows, whole (the person)
			p.threadPlain = CopyText(rep)
		}
	case ovTask:
		if e, ok := s.board[p.key]; ok {
			p.title, p.body, p.plain = taskDetail(e, p.key, now)
		}
	case ovMerge:
		p.title, p.body, p.plain, p.threadPlain = mergePage(s.mergeQ, p.key, width)
		if slices.ContainsFunc(s.mergeQ.Items, func(it bus.MergeItem) bool { return it.Head == p.key }) {
			p.body = append(p.body, deliveryLines(s.delivery, p.key)...) // single-approval step 3b
		}
		p.plainWhat, p.threadWhat = "link", "checks"
	case ovRequest:
		task := strings.TrimPrefix(p.key, "req:")
		for _, r := range s.requests {
			if r.Task == task {
				p.title, p.body, p.plain = requestDetail(r, now)
				if l, ok := planLinkLine(planLinks(s.planState), r.Task); ok { // progress-line §2.2
					p.body = append(p.body, l)
				}
				p.body = withLead(p.lead, p.body)
			}
		}
	case ovServices:
		if p.svc != nil {
			p.title, p.body = "Services", servicesCards(*p.svc, p.sel, now, width)
		}
	case ovHealth:
		gnow := s.guardianNow
		if gnow.IsZero() {
			gnow = now
		}
		v := p.health
		v.sel = p.sel
		var acl *aclView // the host's ACL row, when this busmon checks it
		if m.cfg.acl != nil {
			a := s.acl
			acl = &a
		}
		p.title, p.body, p.hitems, p.plain = healthPageACL(s.guardianHealth, s.guardianNotes, gnow, m.cfg.project, v, width, acl)
		p.sel = clamp(p.sel, 0, max(0, len(p.hitems)-1))
		for i, it := range p.hitems {
			if it.id == v.selID {
				p.sel = i
			}
		}
		if p.sel != v.sel && v.selID == "" { // clamped: drawn again with the mark where it is
			v.sel = p.sel
			p.title, p.body, p.hitems, p.plain = healthPageACL(s.guardianHealth, s.guardianNotes, gnow, m.cfg.project, v, width, acl)
		}
		if p.sel < len(p.hitems) {
			p.health.selID = p.hitems[p.sel].id
		}
	case ovMemory, ovMemoryTopic:
		if p.mem == nil {
			local, host := m.memoryLocalOf()
			getenv := m.cfg.getenv
			if getenv == nil {
				getenv = os.Getenv
			}
			v := readMemory(getenv, local, host)
			p.mem = &v
		}
		if p.kind == ovMemoryTopic {
			p.title, p.body, p.oitems = memoryTopicPage(*p.mem, p.key, p.sel, width)
			if n := clamp(p.sel, 0, max(0, len(p.oitems)-1)); n != p.sel { // clamped: drawn again with the mark where it is
				p.sel = n
				p.title, p.body, p.oitems = memoryTopicPage(*p.mem, p.key, p.sel, width)
			}
			break
		}
		p.title, p.body, p.mitems = memoryPage(*p.mem, p.sel, width)
		p.sel = clamp(p.sel, 0, max(0, len(p.mitems)-1))
	case ovIdeas:
		v := p.ideas
		p.title, p.body, p.iitems, p.plain = ideasPage(s.ideas, s.ideasErr, m.cfg.self, v, p.sel, now, width)
		p.sel = clamp(p.sel, 0, max(0, len(p.iitems)-1))
		for i, it := range p.iitems {
			if it.id == v.selID {
				p.sel = i
			}
		}
		if p.sel < len(p.iitems) {
			p.ideas.selID = p.iitems[p.sel].id
		}
		if v.selID == "" && len(p.iitems) > 0 { // drawn again with the mark where it is
			p.title, p.body, p.iitems, p.plain = ideasPage(s.ideas, s.ideasErr, m.cfg.self, p.ideas, p.sel, now, width)
		}
		// y sets decided here (ideas-triage): Y copies the selected idea whole.
		p.plain, p.threadPlain, p.threadWhat = "", "", "idea"
		for _, it := range s.ideas {
			if it.ID == p.ideas.selID {
				p.threadPlain = ideaCopyText(it)
			}
		}
	case ovIdea:
		p.title, p.body, p.plain, p.threadPlain, p.threadWhat = GlyphIdea+" "+p.key+" (gone)", []Line{{S(RoleMuted, "this idea is no longer on the broker")}}, "", "", "idea"
		for _, it := range s.ideas {
			if it.ID == p.key { // y sets decided here (ideas-triage): Y copies the idea
				p.title, p.threadPlain = GlyphIdea+" "+it.ID+"  "+Preview(it.Title), ideaCopyText(it)
				p.body = ideaDetail(it, m.cfg.self, now, width)
				if p.ideas.pick != nil {
					p.body = append(p.body, ideaPicker(*p.ideas.pick, width)...)
				}
			}
		}
	case ovHelp:
		p.title, p.body = helpTitle(), helpText()
	case ovPlan:
		lw, wide := m.planDrawerWidths()
		v := planBoardOf(s.planState, p.sel, p.expanded, p.laterOpen, now, lw, m.layout.Tier, wide, s.requests)
		if p.sel >= len(v.items) {
			p.sel = max(0, len(v.items)-1)
			v = planBoardOf(s.planState, p.sel, p.expanded, p.laterOpen, now, lw, m.layout.Tier, wide, s.requests)
		}
		p.body, p.plain, p.items, p.detail = v.lines, v.plain, v.items, v.detail
		p.title = "Plan"
		if s.plan != nil {
			p.title += " " + GlyphNone + " " + strings.TrimPrefix(planSeg(*s.plan, now).text(), "plan ")
		}
	case ovHistory:
		// The rows are built once per load, filter and width; a move or a
		// poll re-marks the selected row (history-view-lag).
		key := histKey{v: p.hist, loaded: p.hist != nil && p.hist.loaded, filter: p.histFilter.raw, width: width}
		if p.histRows == nil || p.histKey != key {
			v := histView{days: histDaysStep}
			if p.hist != nil {
				v = *p.hist
			}
			v.entries, v.filter = historyFiltered(v.entries, p.histFilter), p.histFilter.raw
			p.histTitle, p.histRows, p.hrows = historyBody(v, -1, time.Local, width)
			p.histKey = key
		}
		p.sel = clamp(p.sel, 0, max(0, len(p.hrows)-1))
		p.title, p.body = p.histTitle, markHistRow(p.histRows, p.hrows, p.sel)
	case ovAudit:
		m.buildAudit(p, width)
	case ovSettings:
		p.set.running = ""
		if r := m.ui.sleepRun; r != nil && r.verb == "backup" {
			p.set.running = "running" + GlyphEllipsis + " its last line is the notice (" + r.log + ")"
		}
		p.set.deliveryWarning = s.delivery.Warning // single-approval step 3b
		p.set.drawn = renderingNote(m.cfg.settings)
		p.title, p.body = settingsTitle(p.set), settingsBody(p.set, p.sel, width)
	case ovProjects:
		if p.proj == nil {
			p.title, p.body = "Projects", []Line{{{Text: "reading every project of this host" + GlyphEllipsis, Role: RoleMuted}}}
			break
		}
		p.title = projectsTitle(*p.proj, now)
		p.body, p.plines = projectsBody(withLiveCounts(*p.proj, m.liveCounts()), p.sel, m.layout.Tier, width, now, m.runningProject())
	case ovNotifySetup:
		p.title, p.body = notifySetupTitle(p.ns), notifySetupBody(p.ns, width, m.readerRows(), m.layout.Tier, m.width, m.height)
	case ovAbout:
		p.title, p.body = "About", aboutBody(*p.about, p.about.step(now), !m.aboutMotion(), width)
		p.plain, p.plainWhat = strings.Join(p.about.versions.Lines, "\n"), "versions"
	case ovTokens:
		p.title = tokensTitle(s.budgets, s.holds, now)
		icons := m.cfg.settings.Icons
		if m.layout.Tier == TierNarrow { // the icon columns exist at 80 cells and wider (busmon-icons §4)
			icons = iconsOff
		}
		p.body = tokensPage(icons, drawCaps().SparkStyle(), s.tok, s.budgets, s.holds, s.agents, m.cfg.project, now, width, m.tokensSkeleton(), m.barView(), p.health.all)
	case ovPlanTask:
		p.title, p.body, p.plain = planTaskDetail(s.planState, p.key, now)
	case ovServiceLog: // read once by serviceLogCmd; a and f redraw (services-restart-buttons §4)
		if p.slog != nil {
			p.title, p.body = svcLogPage(*p.slog, width)
		}
	case ovRecap: // the panel is on screen beside the page in the wide and medium tiers; a resize can change that (reviewer-codex)
		rec := recapFold(recapForScreen(p.recapAll, m.layout.Tier != TierNarrow, forYouEmpty(s, m.lists.reqView.count(secOwed), m.nowM.decideCount())), p.recapOlder)
		p.sel = recapKeepCursor(p.recap.Rows, p.sel, rec.Rows)
		p.recap = rec
		p.body, p.recapLine = recapBody(p.recap.Rows, p.sel, width)
		p.threadPlain, p.threadWhat = "", "" // Y copies the selected item's report, its full text
		if p.sel >= 0 && p.sel < len(rec.Rows) && rec.Rows[p.sel].Report.ID != "" {
			p.threadPlain, p.threadWhat = cmp.Or(rec.Rows[p.sel].Report.Full, rec.Rows[p.sel].Report.Message), "report"
		}
	case ovAsk:
		a, ok := m.pageAsk(p)
		if !ok || (a.Open() == 0 && a.State != "open") {
			return false
		}
		if p.ask.q >= len(a.Questions) {
			p.ask.q = 0
		}
		p.title = askTitle(a)
		a = withInstallViews(m.cfg.project, a, m.cfg.codeIntelPins) // busmon's own text, never the agent's (code-intel 3b)
		p.body, p.spans = askPanelLayout(a, p.ask, width)
		p.plain = askPlain(a.Questions[p.ask.q])
	case ovTriageSummary:
		m.triageSummary(p, width)
	}
	p.ctx = nil
	if it, ok := m.pageItem(p); ok { // an item's page ends with its Context (triage-dedupe §5)
		if c := contextFor(m.forYou, it, m.feed.feed); len(c.Lines) > 0 {
			var lines []Line
			lines, p.ctx = contextSection(c, now, width, len(p.body))
			p.body = append(p.body, lines...)
		}
	}
	p.links = pageLinks(p.body) // the ids as links (status-summary §5.2); tab chooses one
	if p.link > len(p.links) {
		p.link = 0
	}
	p.body = markLink(p.body, p.links, p.link)
	p.built, p.dirty = stamp, false
	m.clampPage(p)
	return true
}

// clampPage keeps the page's scroll inside its body.
func (m *Model) clampPage(p *page) {
	p.top = clamp(p.top, 0, max(0, len(p.body)-m.pageRows(p)))
	m.clampScreen(p)
}

// askPlain is the question as y copies it.
func askPlain(q bus.AskQuestionState) string {
	plain := q.Question
	if q.Context != "" {
		plain += "\n\n" + q.Context
	}
	for i, o := range q.Options {
		plain += fmt.Sprintf("\n%d. %s", i+1, o.Label)
		if o.Description != "" {
			plain += " - " + o.Description
		}
	}
	return CopyText(plain)
}

// pageAsk is the page's ask, following replaced_by to the open version, with
// the answers sent from here the poll has not brought yet.
func (m *Model) pageAsk(p *page) (bus.Ask, bool) {
	id := p.ask.id
	for hops := 0; hops < 8; hops++ {
		a, ok := findAsk(m.snap.asks, id)
		if !ok {
			return bus.Ask{}, false
		}
		if a.State == "replaced" && a.ReplacedBy != "" {
			id = a.ReplacedBy
			continue
		}
		a = m.withLocalAnswers(a)
		if id != p.ask.id {
			p.ask.id, p.key = id, id
			p.ask.q = max(firstOpenQuestion(a, 0), 0)
			p.ask.opt = recommendedIndex(a.Questions[p.ask.q].AskQuestion)
		}
		return a, true
	}
	return bus.Ask{}, false
}

// withLocalAnswers is a with the answers sent from here, on a copy of its
// questions: the snapshot's asks are shared with the poller and never written.
func (m *Model) withLocalAnswers(a bus.Ask) bus.Ask {
	qs := make([]bus.AskQuestionState, len(a.Questions))
	copy(qs, a.Questions)
	for i, q := range qs {
		if ans, ok := m.rd.answered[a.ID+"|"+q.ID]; ok && q.Answer == nil {
			qs[i].Answer = &ans
		}
	}
	a.Questions = qs
	return a
}

// forgetAnswers drops the local answers the snapshot now holds, or whose ask
// is no longer open.
func (m *Model) forgetAnswers() {
	for k := range m.rd.answered {
		id, qid, _ := strings.Cut(k, "|")
		a, ok := findAsk(m.snap.asks, id)
		if !ok || a.State != "open" {
			delete(m.rd.answered, k)
			continue
		}
		for _, q := range a.Questions {
			if q.ID == qid && q.Answer != nil {
				delete(m.rd.answered, k)
			}
		}
	}
}

// answer answers the ask page's current question with option n; n equal to
// the number of options is "Other", a free answer in the compose window. An
// answered question, or one being sent, takes nothing.
func (m *Model) answer(n int) tea.Cmd {
	p := m.rd.top()
	if p == nil || p.kind != ovAsk {
		return nil
	}
	a, ok := m.pageAsk(p)
	if !ok || p.ask.q >= len(a.Questions) {
		return nil
	}
	q := a.Questions[p.ask.q]
	key := a.ID + "|" + q.ID
	if q.Answer != nil || m.rd.sending[key] || n < 0 || n > len(q.Options) {
		return nil
	}
	if bus.PromoteQuestion(q.ID) { // a promotion is never answered from the panel: its typed dialog, or refused (busmon-future §6.3)
		return m.promoteFromAsk(a, q.ID)
	}
	p.ask.opt, p.dirty = n, true
	if n == len(q.Options) {
		m.openAnswerCompose(a, q, "")
		m.refresh()
		return nil
	}
	if m.pauseGate("answer|"+a.ID+"|"+q.ID+"|"+q.Options[n].Label, pauseRetry{kind: retryAnswer, opt: n}) {
		return nil
	}
	if m.cfg.w == nil {
		return nil
	}
	m.rd.sending[key] = true
	m.refresh()
	return m.answerCmd(a, q, q.Options[n].Label, "")
}

func (m *Model) answerCmd(a bus.Ask, q bus.AskQuestionState, choice, text string) tea.Cmd {
	if bus.PromoteQuestion(q.ID) { // every answer's funnel: a promotion is never answered here (busmon-future §6.3, foureyes F1)
		delete(m.rd.sending, a.ID+"|"+q.ID)
		if c := m.ui.compose; c != nil && c.kind == composeAnswer && c.askID == a.ID && c.qid == q.ID {
			m.ui.compose = nil
		}
		return m.refusePromoteAnswer(a, q.ID, text)
	}
	w, ctx, self, project, pins := m.cfg.w, m.cfg.ctx, m.cfg.self, m.cfg.project, m.cfg.codeIntelPins
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		answer := w.Answer
		if a.From == bus.UpdaterSender && text == "" && (choice == bus.DrainYes || choice == bus.DrainYesUnknown) {
			// The drain's yes needs busmon's proof: an agent can write an
			// answer, never the proof (quiet-update-drain, security F1).
			answer = func(c context.Context, askID, qid, by, choice, _ string) (string, int, error) {
				return w.TypedDrainApproval(c, by, askID, qid, choice)
			}
		}
		if a.From == bus.RetroSender && text == "" && choice == "yes" {
			// A retro row's yes needs busmon's proof, bound to the question
			// this page shows: an agent can answer in the person's name,
			// never write the proof (retro-peer-approval §6.4).
			digest := bus.RetroQuestionDigest(q.AskQuestion)
			answer = func(c context.Context, askID, qid, by, choice, _ string) (string, int, error) {
				return w.TypedRetroApproval(c, by, askID, qid, choice, digest)
			}
		}
		if bus.InstallQuestion(q.ID) && text == "" && choice == bus.InstallYes {
			// The install's yes needs busmon's proof too: an agent asks, and
			// can answer its own ask, never write the proof (code-intel §10, 3b);
			// and only to the install busmon's own pins give (security F1).
			if _, err := installView(project, q.AskQuestion, pins); err != nil {
				return answerMsg{ask: a, qid: q.ID, header: q.Header, choice: choice, err: err, key: a.ID + "|" + q.ID}
			}
			answer = func(c context.Context, askID, qid, by, choice, _ string) (string, int, error) {
				return w.TypedInstallApproval(c, by, askID, qid, choice)
			}
		}
		id, left, err := answer(c, a.ID, q.ID, self, choice, text)
		return answerMsg{ask: a, qid: q.ID, header: q.Header, choice: choice, text: text, id: id, left: left, err: err,
			key: a.ID + "|" + q.ID}
	}
}

// gotAnswer records a sent answer and moves the page to the next open
// question; the last one closes it. A refusal says why and keeps the page.
func (m *Model) gotAnswer(msg answerMsg) tea.Cmd {
	delete(m.rd.sending, msg.key)
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "answer not sent: "+Preview(msg.err.Error()), true
		m.refresh()
		return nil
	}
	ans := bus.AskAnswer{Choice: msg.choice, Text: msg.text, By: m.cfg.self, At: m.now.UnixMilli()}
	m.rd.answered[msg.key] = ans
	if msg.id != "" && msg.id != msg.ask.ID {
		m.rd.answered[msg.id+"|"+msg.qid] = ans
	}
	value := msg.choice
	if value == "" {
		value = msg.text
	}
	m.ui.flash, m.ui.flashErr = fmt.Sprintf("%s %s: %s sent to %s", GlyphDone, Preview(msg.header), Preview(value), Preview(msg.ask.From)), false
	m.ui.pauseAck = "" // the acknowledgement was for this one answer
	if c := m.ui.compose; c != nil && c.kind == composeAnswer && c.qid == msg.qid && (c.askID == msg.ask.ID || c.askID == msg.id) {
		m.sentCompose()
	}
	p := m.rd.top()
	if p == nil || p.kind != ovAsk || (p.ask.id != msg.ask.ID && p.ask.id != msg.id) {
		m.refresh()
		return nil
	}
	if msg.left == 0 {
		if m.walkPage() { // the walk's terminal act on an ask (busmon-queue-triage §4.3)
			return m.walkDone("answered")
		}
		m.pop()
		return nil
	}
	// The answer landed on a replacement: follow it once the snapshot holds it
	// (until then pageAsk follows replaced_by, and the page stays open).
	if _, known := findAsk(m.snap.asks, msg.id); msg.id != "" && known {
		p.ask.id, p.key = msg.id, msg.id
	}
	if a, ok := m.pageAsk(p); ok {
		if n := firstOpenQuestion(a, p.ask.q+1); n >= 0 {
			p.ask.q, p.ask.opt = n, recommendedIndex(a.Questions[n].AskQuestion)
		}
	}
	p.dirty = true
	m.refresh()
	return nil
}

// readerKey is a key while the reader is open.
func (m *Model) readerKey(act Action, k Key) tea.Cmd {
	p := m.rd.top()
	switch p.kind {
	case ovAsk:
		return m.askKey(act, k)
	case ovRecap:
		if cmd, ok := m.recapKey(act, k); ok {
			return cmd
		}
		switch act { // §7.2: q closes it, F5 F6 F7 and / keep their global meaning; nothing else
		case ActClose, ActHealth, ActIdeas, ActMemory, ActPalette:
		default:
			return nil
		}
	case ovSettings:
		return m.settingsKey(act, k)
	case ovProjects:
		return m.projectsKey(act, k)
	case ovNotifySetup:
		if act == ActHelp && !p.ns.editing {
			break
		}
		return m.notifySetupKey(act, k)
	case ovAbout:
		if act == ActReplay {
			return m.aboutReplay(p)
		}
	case ovPlan:
		if act == ActShowDone { // d: show or fold DONE (home-inbox-drawer §4.4)
			p.expanded, p.dirty = !p.expanded, true
			m.refresh()
			return nil
		}
	}
	if act == ActInfoFold && p.kind == ovAgent && m.height < foldBelow && p.term != nil && p.term.found { // z: open or fold Info under its terminal (Q3)
		p.infoOpen, p.dirty = !p.infoOpen, true
		m.refresh()
		return nil
	}
	if _, _, ok := m.agentFrames(p); ok && act == ActFilter { // f: the focus to the other frame (agent-detail-frames Q2; w is the page's answer)
		p.focusScreen = !p.focusScreen
		return nil
	}
	if p.kind == ovServices && p.svc != nil { // the cards: arrows choose, enter or l opens the log
		// Side by side the cards are a row, so ←/→ move between them too;
		// stacked, ←/→ keep their reader meaning (busmon-f3-keys).
		row := cardsSideBySide(m.readerWidth()) && (k.Code == keyLeft || k.Code == keyRight)
		switch {
		case act == ActUp || act == ActDown || row:
			step := 1
			if act == ActUp || (row && k.Code == keyLeft) {
				step = -1
			}
			p.sel = clamp(p.sel+step, 0, len(svcCardKinds)) // the last card is Redis's
			p.dirty = true
			m.refresh()
			return nil
		case act == ActServiceRestart:
			return m.askServiceRestart(p)
		case (act == ActServiceLog || k.Code == keyEnter) && p.sel == len(svcCardKinds):
			if k.Code == keyEnter { // Redis has no service log: Enter opens its page
				return m.redisPageCmd(0)
			}
			return nil
		case act == ActServiceLog || k.Code == keyEnter:
			return m.serviceLogCmd(svcCardKinds[p.sel])
		}
	}
	if p.kind == ovServiceLog && p.slog != nil { // a: the routine lines; f: a word; esc clears it first
		switch {
		case act == ActShowAll:
			p.slog.all, p.dirty = !p.slog.all, true
			m.refresh()
			return nil
		case act == ActFilter:
			m.openLine(lineHistFilter, p.slog.word)
			return nil
		case act == ActClose && p.slog.word != "":
			p.slog.word, p.dirty = "", true
			m.refresh()
			return nil
		}
	}
	if p.kind == ovTokens && act == ActShowAll { // a lists the agents folded by their reason
		p.health.all, p.dirty = !p.health.all, true
		m.refresh()
		return nil
	}
	if p.kind == ovHistory {
		switch {
		case act == ActFilter:
			m.openLine(lineHistFilter, p.histFilter.raw)
			return nil
		case act == ActTour:
			m.historyThread(p)
			return nil
		case act == ActOlder:
			return m.historyOlder(p)
		case act == ActAudit:
			return m.openAudit()
		case k.Code == keyEnter:
			return m.openHistoryEntry(p)
		case act == ActUp || act == ActDown || act == ActPageUp || act == ActPageDown || act == ActFirst || act == ActLast:
			m.moveSel(p, act, m.readerRows(), histLines(p))
			return nil
		}
	}
	if p.kind == ovAudit {
		if cmd, done := m.auditKey(p, act, k); done {
			return cmd
		}
	}
	if cmd, done := m.memoryKey(p, act, k); done {
		return cmd
	}
	if p.kind == ovIdeas || p.kind == ovIdea {
		if cmd, done := m.ideasKey(p, act, k); done {
			return cmd
		}
	}
	if p.kind == ovHealth {
		switch {
		case act == ActShowAll:
			p.health.all, p.dirty = !p.health.all, true
			m.refresh()
			return nil
		case k.Code == keyEnter:
			m.toggleHealthRow(p)
			return nil
		case act == ActUp || act == ActDown || act == ActPageUp || act == ActPageDown || act == ActFirst || act == ActLast:
			p.health.selID = "" // the keys move by index; the rebuild records the new check
			m.moveSel(p, act, m.readerRows(), healthLines(p))
			return nil
		}
	}
	if p.kind == ovTriageSummary { // its rows: ↑↓ choose, Enter opens (triage-dedupe §4)
		switch {
		case k.Code == keyEnter:
			return m.summaryOpen(p)
		case act == ActNextUnread:
			m.summaryUnread()
			return nil
		case act == ActUp || act == ActDown || act == ActPageUp || act == ActPageDown || act == ActFirst || act == ActLast:
			m.moveSel(p, act, m.readerRows(), func() []int {
				lines := make([]int, len(p.titems))
				for i, r := range p.titems {
					lines[i] = r.line
				}
				return lines
			})
			p.dirty = true
			m.refresh()
			return nil
		}
	}
	rows := m.pageRows(p) // the plan drawer's detail rows are not the body's (views-redesign §4.1)
	switch act {
	case ActClose:
		m.pop()
		return nil
	case ActCopy:
		return m.copy(p.plain, cmp.Or(p.plainWhat, "text"))
	case ActRunAction: // 1-3 on a report with actions: the n-th (§5.4); Enter never runs one
		if acts := shownActions(p.ev); p.kind == ovMessage {
			if n := int(k.Rune - '1'); n >= 0 && n < len(acts) {
				return m.runAction(p.ev, acts[n])
			}
		}
		return nil
	case ActContext: // 1-3: the n-th Context line in full
		if n := int(k.Rune - '1'); n >= 0 && n < len(p.ctx) {
			return m.openFeedLine(p.ctx[n].id)
		}
		return nil
	case ActCopyThread:
		return m.copy(p.threadPlain, cmp.Or(p.threadWhat, "thread"))
	case ActNextItem, ActPrevItem:
		if _, _, ok := m.agentFrames(p); ok && (k.Code == keyLeft || k.Code == keyRight) { // ←/→ act on the focused frame (Q2): the screen pans, read-only (Q1); Info has nothing to pan (n/p still step)
			if !m.screenFocused(p) {
				return nil
			}
			step := screenPan
			if k.Code == keyLeft {
				step = -step
			}
			p.screenLeft += step
			m.clampScreen(p)
			return nil
		}
		if m.walkPage() {
			return m.walkStep(act == ActNextItem)
		}
		return m.readerStep(p, act == ActNextItem)
	case ActHealth:
		return m.push(page{kind: ovHealth})
	case ActPalette: // the page stays behind the line; a command closes it (§4.1)
		m.openPalette()
		return nil
	case ActIdeas:
		if p.kind == ovIdeas {
			return nil
		}
		return m.push(page{kind: ovIdeas})
	case ActMemory:
		if p.kind == ovMemory {
			return nil
		}
		return m.push(page{kind: ovMemory})
	case ActTour: // the help's: the tour from its first page; an agent's page: attach
		if p.kind == ovAgent {
			return m.attachCmd(p.key)
		}
		if p.kind == ovHelp {
			m.closeReader()
			m.openTour(true)
		}
		return nil
	case ActPlanStart:
		m.planStart(p)
		return nil
	case ActPriorityUp, ActPriorityDown:
		return m.setPriority(act == ActPriorityUp)
	case ActMarkAllRead: // an agent's page: its lines (triage-unread §4.4)
		if p.kind == ovAgent {
			m.askMarkAll(p.key)
		}
		return nil
	case ActMergeYes:
		if m.pageOffers(act) {
			return m.openMergeYes(p.key)
		}
		return nil
	case ActMergeProblem:
		if m.pageOffers(act) {
			return m.openMergeProblem(p.key)
		}
		return nil
	case ActComposeOpen: // an agent's page: write to that agent; a message page: reply to its sender
		if p.kind == ovMerge { // master, about this PR
			m.closeReader()
			m.openMessageCompose("", "master")
			return nil
		}
		if p.kind == ovMessage {
			m.replyFromPage(p)
			return nil
		}
		if p.kind == ovAgent {
			agent := p.key
			quote := m.needQuote(agent)
			// Only into a new window: any saved draft, a recipient alone included,
			// is the person's and is kept as it was (reviewer-codex).
			if d := m.ui.msgCompose; d.to != "" || d.body != "" {
				quote = ""
			}
			m.closeReader()
			m.openMessageCompose("", agent)
			if c := m.ui.compose; quote != "" && c != nil {
				c.area.set(quote)
				c.onTo = false
				m.layoutCompose()
			}
		}
		return nil
	case ActLinkNext, ActLinkPrev:
		m.linkStep(p, act == ActLinkNext)
		if _, _, ok := m.agentFrames(p); ok && p.link > 0 { // a link chosen: Info, which holds it, takes the focus (agent-detail-frames Q2)
			p.focusScreen = false
		}
		return nil
	case ActSources:
		if p.kind == ovMessage {
			p.unfold, p.dirty = !p.unfold, true
			m.refresh()
		}
		return nil
	case ActAsk:
		switch {
		case k.Code == keyEnter && p.link > 0 && p.link <= len(p.links): // the link tab chose (status-summary §5.2)
			return m.openLink(p.links[p.link-1].ref)
		case p.kind == ovPlan && k.Code == keyEnter:
			return m.openPlanItem(p)
		case p.kind == ovPlanTask && k.Code == keyEnter: // the plan task's own action (busmon-plan-start-ux)
			m.planStart(p)
		case p.kind == ovAgent && m.snap.agents[p.key] != nil && m.snap.agents[p.key].openAsk > 0:
			return m.pushAskOf(p.key)
		case k.Rune == 'w' && len(openAsks(m.snap.asks)) == 0: // busmon-keys: w writes to master
			m.closeReader()
			m.openMessageCompose("", "master")
		case k.Code != keyEnter:
			return m.pushAskOf("")
		}
		return nil
	case ActUp, ActDown, ActPageUp, ActPageDown, ActFirst, ActLast:
		if p.kind == ovPlan {
			m.movePlan(p, act, rows)
			return nil
		}
		if m.screenFocused(p) && m.screenRows(p) > 0 { // the screen frame: lines up from its tail
			sr := m.screenRows(p)
			switch act {
			case ActUp:
				p.screenUp++
			case ActDown:
				p.screenUp--
			case ActPageUp:
				p.screenUp += max(1, sr)
			case ActPageDown:
				p.screenUp -= max(1, sr)
			case ActFirst:
				p.screenUp = len(p.screen)
			case ActLast:
				p.screenUp = 0
			}
			m.clampScreen(p)
			return nil
		}
		switch act {
		case ActUp:
			p.top--
		case ActDown:
			p.top++
		case ActPageUp:
			p.top -= max(1, rows)
		case ActPageDown:
			p.top += max(1, rows)
		case ActFirst:
			p.top = 0
		case ActLast:
			p.top = len(p.body)
		}
		m.clampPage(p)
	}
	return nil
}

// askKey is a key on an ask page (ModeShellAsk).
func (m *Model) askKey(act Action, k Key) tea.Cmd {
	p := m.rd.top()
	a, ok := m.pageAsk(p)
	if !ok {
		m.pop()
		return nil
	}
	q := a.Questions[min(p.ask.q, len(a.Questions)-1)]
	switch act {
	case ActClose:
		m.pop()
		return nil
	case ActHelp:
		return m.push(page{kind: ovHelp})
	case ActCopy:
		return m.copy(p.plain, "question")
	case ActNextItem, ActPrevItem: // during triage only
		if m.walkPage() {
			return m.walkStep(act == ActNextItem)
		}
		return nil
	case ActUp:
		p.ask.opt = max(p.ask.opt-1, 0)
	case ActDown:
		p.ask.opt = min(p.ask.opt+1, len(q.Options))
	case ActPageUp: // §8.2: a page of options; Other is the last
		p.ask.opt = max(p.ask.opt-max(1, m.readerRows()), 0)
	case ActPageDown:
		p.ask.opt = min(p.ask.opt+max(1, m.readerRows()), len(q.Options))
	case ActFirst:
		p.ask.opt = 0
	case ActLast:
		p.ask.opt = len(q.Options)
	case ActAskNext, ActAskPrev:
		step := 1
		if act == ActAskPrev {
			step = len(a.Questions) - 1
		}
		p.ask.q = (p.ask.q + step) % len(a.Questions)
		p.ask.opt = recommendedIndex(a.Questions[p.ask.q].AskQuestion)
	case ActAskPick:
		return m.answer(int(k.Rune - '1'))
	case ActAskOther:
		return m.answer(len(q.Options))
	case ActSend:
		return m.answer(p.ask.opt)
	}
	p.dirty = true
	m.refresh()
	return nil
}

// movePlan moves the plan's selection and keeps it in view.
func (m *Model) movePlan(p *page, act Action, rows int) {
	m.moveSel(p, act, rows, func() []int {
		lines := make([]int, len(p.items))
		for i, it := range p.items {
			lines[i] = it.line
		}
		return lines
	})
}

// healthLines are the F5 rows' body lines, read from the page when called
// (after a rebuild).
func healthLines(p *page) func() []int {
	return func() []int {
		lines := make([]int, len(p.hitems))
		for i, it := range p.hitems {
			lines[i] = it.line
		}
		return lines
	}
}

// toggleHealthRow opens the selected F5 row in place, or closes it.
func (m *Model) toggleHealthRow(p *page) {
	if p.sel >= len(p.hitems) {
		return
	}
	id := p.hitems[p.sel].id
	open := map[string]bool{}
	for k, v := range p.health.open {
		open[k] = v
	}
	open[id] = !open[id]
	p.health.open, p.dirty = open, true
	m.refresh()
}

// moveSel moves a list page's selection among its rows and keeps the
// selected row in view; lines gives the rows' body lines once the page is
// rebuilt for the new selection.
func (m *Model) moveSel(p *page, act Action, rows int, lines func() []int) {
	n := len(lines())
	if n == 0 {
		return
	}
	switch act {
	case ActUp:
		p.sel--
	case ActDown:
		p.sel++
	case ActPageUp:
		p.sel -= 10
	case ActPageDown:
		p.sel += 10
	case ActFirst:
		p.sel = 0
	case ActLast:
		p.sel = n - 1
	}
	p.sel = clamp(p.sel, 0, n-1)
	p.dirty = true
	m.refresh()
	if ls := lines(); p.sel < len(ls) {
		if line := ls[p.sel]; line < p.top || line >= p.top+rows {
			p.top = max(0, line-3)
			m.clampPage(p)
		}
	}
}

// openPlanItem expands the done group or opens a task of the plan.
func (m *Model) openPlanItem(p *page) tea.Cmd {
	if p.sel >= len(p.items) {
		return nil
	}
	switch p.items[p.sel].fold { // a folded section's line opens it (views-redesign §4)
	case "later":
		p.laterOpen, p.dirty = true, true
		return nil
	case "done":
		p.expanded, p.dirty = true, true
		return nil
	}
	return m.push(page{kind: ovPlanTask, key: p.items[p.sel].task})
}

// copy puts s on the clipboard (OSC52: it reaches the local clipboard even
// over SSH) and says so.
func (m *Model) copy(s, what string) tea.Cmd {
	if s == "" {
		return nil
	}
	m.ui.flash, m.ui.flashErr = GlyphDone+" "+what+" copied", false
	m.refresh()
	return tea.SetClipboard(s)
}

// readerWheel scrolls the page three rows.
func (m *Model) readerWheel(up bool) {
	p := m.rd.top()
	if up {
		p.top -= 3
	} else {
		p.top += 3
	}
	m.clampPage(p)
}

// readerClick: on an ask page a click on an option answers with it, as its
// key does ("Other" opens the compose window); on the plan a click selects an
// item, and a click on the selected one opens it.
func (m *Model) readerClick(x, y int) tea.Cmd {
	p, r := m.rd.top(), m.readerRect()
	if _, info, ok := m.agentFrames(p); ok { // the agent page: the body is Info's
		r = info
	}
	line := p.top + y - (r.Y + 1)
	if y <= r.Y || y >= r.Y+1+m.pageRows(p) || x <= r.X || x >= r.X+r.W-1 || line >= len(p.body) { // the plan's detail rows are no body line
		return nil
	}
	for _, l := range p.links { // a link opens its page (status-summary §5.2)
		if col := x - (r.X + 2); l.line == line && col >= l.x && col < l.x+l.w {
			return m.openLink(l.ref)
		}
	}
	for _, c := range p.ctx { // a Context line opens in full (triage-dedupe §5)
		if c.line == line {
			return m.openFeedLine(c.id)
		}
	}
	switch p.kind {
	case ovAsk:
		for i, s := range p.spans {
			if line >= s.from && line < s.to {
				return m.answer(i)
			}
		}
	case ovPlan:
		for i, it := range p.items {
			if it.line == line {
				if i == p.sel {
					return m.openPlanItem(p)
				}
				p.sel, p.dirty = i, true
				m.refresh()
			}
		}
	case ovHealth:
		for i, it := range p.hitems {
			if it.line == line {
				if i == p.sel {
					m.toggleHealthRow(p)
					return nil
				}
				p.sel, p.dirty, p.health.selID = i, true, ""
				m.refresh()
			}
		}
	case ovAudit:
		m.auditClick(p, line)
	}
	return nil
}

// drawReader draws the top page in its zone: a frame titled with the page's
// name, its hints as the label, the body one space in from each side.
func (m Model) drawReader(g *grid) {
	p, r := m.rd.top(), m.readerRect()
	if p == nil || r.W < 6 || r.H < 3 {
		return
	}
	rows := m.pageRows(p)
	hints := "esc back"
	if p.plain != "" {
		y := "y copy"
		if p.plainWhat != "" {
			y += " " + p.plainWhat
		}
		hints = y + " " + GlyphNone + " " + hints
	}
	if p.threadPlain != "" {
		hints = "Y copy " + cmp.Or(p.threadWhat, "thread") + " " + GlyphNone + " " + hints
	}
	title := Line{{Text: Preview(p.title), Role: RoleText}}
	if m.walkPage() && !m.ui.walk.end { // the walk's place (busmon-queue-triage §4.1)
		title = append(Line{{Text: m.walkTitle() + " " + GlyphNone + " ", Role: RoleAccent}}, title...)
	}
	if scr, info, ok := m.agentFrames(p); ok {
		m.drawAgentFrames(g, p, scr, info, title, Line{{Text: hints, Role: RoleMuted}})
		return
	}
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: title,
		Label: Line{{Text: hints, Role: RoleMuted}}, Focused: true,
		Scroll: ScrollState{Total: len(p.body), Top: p.top, Visible: rows}, Hue: RoleAccent})
	bodyW := r.W - 4
	if p.detail != nil { // the selected task's detail under the body, inside the frame (§4.1)
		drawPlanDetail(g, r.X+2, r.Y+1+rows, bodyW, p.detail)
	}
	for i := 0; i < rows; i++ {
		var l Line
		if j := p.top + i; j < len(p.body) {
			l = p.body[j]
		}
		drawLine(g, r.X+2, r.Y+1+i, bodyW, l, false)
	}
}

// readerStep is n/p (and right/left) on a page opened from a list (A5): it
// shows the item after (or before) the page's own in that list's order, in
// place of the page, without going back; at either end it stays and says so.
// The order is the one taken when the walk began, not the live selection:
// opening an unread For you line reads it and its row leaves the list, which
// would shift the selection under the page (reviewer-codex).
func (m *Model) readerStep(p *page, next bool) tea.Cmd {
	if p.fromHist {
		return m.historyStep(next)
	}
	if !p.fromList {
		return nil
	}
	from, keys := p.from, p.fromKeys
	l := m.lists.of(from)
	present := map[string]bool{}
	for _, it := range l.items {
		if it.Selectable {
			present[it.Key] = true
		}
	}
	i := slices.Index(keys, p.fromKey)
	step := -1
	if next {
		step = 1
	}
	target := ""
	for j := i + step; i >= 0 && j >= 0 && j < len(keys); j += step {
		// A line read since stays walkable; one gone for another reason is skipped.
		if _, line := lineKeyID(keys[j]); present[keys[j]] || line {
			target = keys[j]
			break
		}
	}
	if target == "" {
		m.ui.flash, m.ui.flashErr = "no previous item", false
		if next {
			m.ui.flash = "no next item"
		}
		return nil
	}
	m.pop()
	depth := len(m.rd.pages)
	var cmd tea.Cmd
	if id, ok := lineKeyID(target); ok && !present[target] {
		cmd = m.openFeedLine(id) // read since: no row left to select
	} else {
		l.Select(target)
		cmd = m.openDirect(from)
	}
	// Only the page this step pushed is tagged (foureyes): an item that no
	// longer opens (an event trimmed from the feed) leaves the page below as
	// it was.
	if top := m.rd.top(); len(m.rd.pages) > depth && top != nil {
		top.from, top.fromList, top.fromKey, top.fromKeys = from, true, target, keys
	}
	return cmd
}

// openTracked opens list p's selected item and records on the page it
// pushed which list and item it came from, and that list's order. direct
// opens an Activity or unread line straight in the reader (n/p) instead of
// expanding it first.
func (m *Model) openTracked(p PanelID, direct bool) tea.Cmd {
	depth := len(m.rd.pages)
	l := m.lists.of(p)
	key := l.Selected()
	var keys []string
	for _, it := range l.items {
		if it.Selectable {
			keys = append(keys, it.Key)
		}
	}
	var cmd tea.Cmd
	if direct {
		cmd = m.openDirect(p)
	} else {
		cmd = m.open(p)
	}
	if top := m.rd.top(); len(m.rd.pages) > depth && top != nil && !top.fromList {
		top.from, top.fromList, top.fromKey, top.fromKeys = p, true, key, keys
	}
	return cmd
}

// openFeedLine opens the feed line of event id in the reader.
func (m *Model) openFeedLine(id string) tea.Cmd {
	if fl, ok := m.feed.lineOf(id); ok {
		return m.pushMessage(fl.ev, fl.at)
	}
	return nil
}

// openDirect is open without the in-place expansion step.
func (m *Model) openDirect(p PanelID) tea.Cmd {
	key := m.lists.of(p).Selected()
	switch p {
	case PanelActivity:
		if fl, ok := m.feedLine(key); ok {
			return m.pushMessage(fl.ev, fl.at)
		}
		return nil
	case PanelForYou:
		if id, ok := lineKeyID(key); ok {
			return m.openFeedLine(id)
		}
	}
	return m.open(p)
}

// planStart starts a plan task waiting for the person: the compose window to
// master, prefilled; nothing is sent until its own send key. Any other page
// or task: nothing.
func (m *Model) planStart(p *page) {
	r, ok := planStartable(m.snap.planState, p.key)
	if !ok || p.kind != ovPlanTask {
		return
	}
	m.closeReader()
	if !m.ui.msgCompose.empty() { // an unsent draft, a chip alone included, is never overwritten
		m.openMessageCompose("", "")
		m.ui.flash, m.ui.flashErr = "your unsent draft is open: the plan task's text was not put in", false
		return
	}
	m.openMessageCompose("@master "+planStartText(r), "")
}

// pageOffers reports whether the reader's top page offers act, for the
// footer's OnPage keys.
func (m Model) pageOffers(act Action) bool {
	if act == ActPriorityUp || act == ActPriorityDown { // a plan task (the drawer, its page), the Requests tab's row, or a request's page
		if _, _, why, ok := m.planPriorityTarget(); ok {
			return why == ""
		}
		_, why := m.priorityTarget()
		return why == ""
	}
	p := m.rd.top()
	if p == nil {
		return false
	}
	switch act {
	case ActComposeOpen:
		if p.kind == ovMerge { // i message master (merge-ready §5)
			return true
		}
		if p.kind == ovMessage {
			_, why := replyTarget(p.ev, m.snap.agents, m.cfg.self)
			return why == ""
		}
		return p.kind == ovAgent
	case ActInfoFold: // z info, only while Info is folded under a terminal (Q3)
		return m.infoFolded(p) && p.screen != nil
	case ActCopyThread: // a merge page gives its hint's room to m and p (Y still copies the checks)
		return p.threadPlain != "" && (p.kind != ovMerge || m.ui.walk != nil)
	case ActMarkAllRead:
		return p.kind == ovAgent
	case ActPlanStart:
		_, ok := planStartable(m.snap.planState, p.key)
		return ok && p.kind == ovPlanTask
	case ActServiceRestart: // on a service card only: not Redis's (services-restart-buttons §3)
		return p.kind == ovServices && p.svc != nil && p.sel < len(svcCardKinds)
	case ActShowAll:
		return p.kind == ovHealth || p.kind == ovTokens || p.kind == ovServiceLog
	case ActIdeaAdd, ActIdeaFilter:
		return p.kind == ovIdeas && p.ideas.pick == nil
	case ActMemoryAdd, ActMemoryEdit:
		return (p.kind == ovMemory || p.kind == ovMemoryTopic) && p.mem != nil && p.mem.local && p.forget == ""
	case ActMemoryForget:
		return p.kind == ovMemoryTopic && len(p.oitems) > 0 && p.forget == ""
	case ActIdeaState, ActIdeaSet:
		return (p.kind == ovIdeas && len(p.iitems) > 0 || p.kind == ovIdea && p.threadPlain != "") && p.ideas.pick == nil
	case ActNextUnread:
		return p.kind == ovTriageSummary
	case ActIdeaUndo:
		return (p.kind == ovIdeas || p.kind == ovIdea) && p.ideas.pick == nil
	case ActOlder:
		return p.kind == ovHistory || p.kind == ovRecap && recapHasOlder(p.recapAll)
	case ActAudit:
		return p.kind == ovHistory
	case ActFilter:
		if _, _, ok := m.agentFrames(p); ok && !m.infoFolded(p) { // f frame (agent-detail-frames); folded, the screen is the one frame
			return true
		}
		return p.kind == ovHistory || p.kind == ovServiceLog || p.kind == ovAudit && p.audit != nil && p.audit.loaded
	case ActRunAction:
		return p.kind == ovMessage && len(shownActions(p.ev)) > 0
	case ActContext:
		return len(p.ctx) > 0
	case ActLinkNext, ActLinkPrev:
		return len(p.links) > 0
	case ActSources:
		return p.kind == ovMessage && p.ev.Kind == "report" && hasSources(messageBody(p.ev))
	case ActReplay:
		return p.kind == ovAbout
	case ActShowDone:
		return p.kind == ovPlan
	case ActCopy: // y is decided on the Ideas pages (ideas-triage): Y copies the idea there
		return p.kind != ovIdeas && p.kind != ovIdea
	case ActServiceLog:
		return p.kind == ovServices
	case ActNextItem: // the walk's keys; a merge page alone gives their room to m and p (merge-ready §5)
		return p.kind != ovMerge || m.ui.walk != nil
	case ActMergeYes, ActMergeProblem:
		_, ok := m.mergeItemOf(p.key)
		// During a triage walk p stays the previous item: the walk's key.
		return p.kind == ovMerge && ok && (act == ActMergeYes || m.ui.walk == nil)
	}
	return false
}

// pageHint is the footer's word for act on the top page: what its y and Y
// copy ("" keeps the binding's own); with no page open, Enter's word on the
// selected row (shellHint, busmon-row-actions).
func (m Model) pageHint(act Action) string {
	if w := m.atHint(act); w != "" { // the compose window's @ popup, over any page
		return w
	}
	p := m.rd.top()
	if p == nil {
		return m.shellHint(act)
	}
	switch {
	case act == ActCopyThread && p.threadWhat != "":
		return "copy " + p.threadWhat
	case act == ActCopy && p.plainWhat != "":
		return "copy " + p.plainWhat
	case act == ActFilter && p.kind == ovAgent && p.screen != nil:
		return "frame"
	case act == ActComposeOpen && p.kind == ovMerge:
		return "message master"
	}
	return ""
}

// replyQuoteLines and replyQuoteMax keep a reply's quote short: the person
// recalls the question, the agent has the rest.
const (
	replyQuoteLines = 3
	replyQuoteMax   = 120 // runes a quoted line keeps
)

// needQuote is the start of what agent needs from the person, quoted, when
// its page shows that section (waiting, no open question): "" otherwise.
func (m *Model) needQuote(agent string) string {
	a := m.snap.agents[agent]
	if a == nil || a.state != "waiting" || a.openAsk > 0 {
		return ""
	}
	rep, _, ok := lastReport(agent, m.feed.feed)
	if !ok {
		return ""
	}
	return replyQuote(rep)
}

// replyQuote is text's first non-empty lines as "> " quote lines, at most
// replyQuoteLines of replyQuoteMax runes (a cut line ends in …), then a blank
// line for the answer; "" for an empty text. It is plain text in the window:
// the person edits or deletes it.
func replyQuote(text string) string {
	var b strings.Builder
	n := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > replyQuoteMax {
			line = strings.TrimSpace(string(r[:replyQuoteMax])) + GlyphEllipsis
		}
		b.WriteString("> " + line + "\n")
		if n++; n == replyQuoteLines {
			break
		}
	}
	if n == 0 {
		return ""
	}
	return b.String() + "\n"
}
