package main

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// pageKeys are §8.2's four paging keys, pressed in this order: each must
// move a view more than a page taller than its frame, the selection or the
// top (end from the first row, a page up from the last, home, a page down).
var pageKeys = []struct {
	name string
	key  tea.Key
}{
	{"end", tea.Key{Code: tea.KeyEnd}},
	{"pgup", tea.Key{Code: tea.KeyPgUp}},
	{"home", tea.Key{Code: tea.KeyHome}},
	{"pgdn", tea.Key{Code: tea.KeyPgDown}},
}

// tallLines is a body of n lines, each its number.
func tallLines(n int) []Line {
	out := make([]Line, n)
	for i := range out {
		out[i] = Line{{Text: fmt.Sprintf("line %d", i), Role: RoleText}}
	}
	return out
}

// tallShell is the fixture at 100x30 with every panel's list taller than its
// frame: 60 agents, 60 asks for you, 60 board tasks (Now), a 60-task plan,
// 200 Activity lines.
func tallShell(t *testing.T) Model {
	t.Helper()
	m := fixtureShell(t, 100, 30)
	snap := m.snap
	snap.agents = map[string]*agentState{}
	snap.board = map[string]bus.BoardEntry{}
	snap.asks = nil
	rows := []plan.Row{}
	for i := range 60 {
		name := fmt.Sprintf("a%02d", i)
		snap.agents[name] = &agentState{state: "working", lastSeen: shellNow, stateAt: shellNow, registered: true}
		snap.board[fmt.Sprintf("task-%02d", i)] = bus.BoardEntry{Owner: name, State: "working", Updated: shellNow.Add(-time.Duration(i) * time.Minute).Unix()}
		snap.asks = append(snap.asks, bus.Ask{ID: fmt.Sprintf("17930268%05d-0", i), From: name, State: "open", CreatedAt: shellNow.Add(-time.Duration(i) * time.Minute).UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: fmt.Sprintf("go %d?", i), Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}})
		rows = append(rows, plan.Row{Task: plan.Task{ID: fmt.Sprintf("t%02d", i), Title: fmt.Sprintf("title %d", i), Owner: "coder"}, State: plan.Upcoming})
	}
	snap.requests = boardRequests(snap.board)
	snap.planState = planState{loaded: true, rows: rows}
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	var evs []bus.Event
	for i := range 200 {
		evs = append(evs, bus.Event{ID: fmt.Sprintf("%d-%d", shellNow.UnixMilli(), i+1), Kind: "status", Agent: "a00", State: "working", Message: fmt.Sprintf("event %d", i)})
	}
	return step(t, m, tailMsg{events: evs})
}

// §8.2: PgUp, PgDn, Home and End work in every scrolling view. Every panel
// and every overlay kind (types.go) is listed, its view taller than its
// frame; each key moves its selection or its top. A new overlay kind
// without a row here fails the test.
func TestEveryViewPages(t *testing.T) {
	pinLocal(t)
	type view struct{ sel, top string }
	panel := func(p PanelID) func(t *testing.T) (Model, func(Model) view) {
		return func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			m.focusPanel(p)
			m.refresh()
			if p == PanelActivity { // live at its newest line: from the oldest, end has somewhere to go
				m = keys(t, m, tea.Key{Code: tea.KeyHome})
			}
			return m, func(m Model) view {
				l := m.lists.of(p)
				return view{l.Selected(), fmt.Sprint(l.top)}
			}
		}
	}
	for _, p := range shellPanels {
		if p == PanelReleases {
			continue // beside Plan, its own row below
		}
		t.Run(cmp.Or(panelNames[p], "For you"), func(t *testing.T) { checkPaging(t, panel(p)) })
	}
	t.Run("Releases", func(t *testing.T) {
		checkPaging(t, func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			d := releaseData{read: true}
			for i := range 60 {
				d.tags = append(d.tags, releaseTag{Name: fmt.Sprintf("v0.%d.0", 60-i), Date: fmt.Sprintf("%d-%02d-10", 2026-i/12, 12-i%12)}) // one a month: the older ones a line each (§B5)
			}
			m.snap.releases = d
			m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 30})
			m.focusTab(PanelPlan)
			m.focusPanel(PanelReleases)
			m.refresh()
			return m, func(m Model) view {
				return view{m.lists.releases.Selected(), fmt.Sprint(m.lists.releases.top)}
			}
		})
	})

	// A page: its kind's own state where its keys read one, else a body
	// given at open (fixed: never rebuilt) that the reader scrolls.
	pageOf := func(pg page, fill func(p *page)) func(t *testing.T) (Model, func(Model) view) {
		return func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			m.push(pg)
			p := m.rd.top()
			if p == nil {
				t.Fatalf("no page of kind %d", pg.kind)
			}
			if fill != nil {
				fill(p)
			}
			m.refresh()
			return m, func(m Model) view {
				p := m.rd.top()
				return view{fmt.Sprint(p.sel), fmt.Sprint(p.top)}
			}
		}
	}
	body := func(k overlayKind) func(t *testing.T) (Model, func(Model) view) {
		return pageOf(page{kind: k, key: "x", fixed: true, body: tallLines(200)}, nil)
	}
	rowsOf := func(n int, set func(p *page, i, line int)) func(p *page) {
		return func(p *page) {
			p.fixed, p.body = true, tallLines(n*2)
			for i := range n {
				set(p, i, 2*i)
			}
		}
	}
	kinds := map[overlayKind]func(t *testing.T) (Model, func(Model) view){
		ovMessage: body(ovMessage), ovAgent: body(ovAgent), ovTask: body(ovTask), ovRequest: body(ovRequest),
		ovServices: body(ovServices), ovHelp: body(ovHelp), ovPlanTask: body(ovPlanTask), ovNotices: body(ovNotices),
		ovServiceLog: body(ovServiceLog), ovRedis: body(ovRedis), ovTokens: body(ovTokens), ovAbout: body(ovAbout),
		ovMerge: body(ovMerge), ovProjectDetail: body(ovProjectDetail), ovIdea: body(ovIdea), ovRelease: body(ovRelease),
		ovHealth: pageOf(page{kind: ovHealth}, rowsOf(80, func(p *page, i, line int) {
			p.hitems = append(p.hitems, healthItem{id: fmt.Sprint(i), line: line})
		})),
		ovIdeas: pageOf(page{kind: ovIdeas}, rowsOf(80, func(p *page, i, line int) { p.iitems = append(p.iitems, ideaItem{id: fmt.Sprint(i), line: line}) })),
		ovMemory: pageOf(page{kind: ovMemory}, rowsOf(80, func(p *page, i, line int) {
			p.mitems = append(p.mitems, memoryItem{topic: fmt.Sprint(i), line: line})
		})),
		ovMemoryTopic: pageOf(page{kind: ovMemoryTopic, key: "t"}, rowsOf(80, func(p *page, i, line int) {
			p.oitems = append(p.oitems, memoryItem{topic: "t", id: fmt.Sprint(i), line: line})
		})),
		ovTriageSummary: func(t *testing.T) (Model, func(Model) view) {
			m, v := pageOf(page{kind: ovTriageSummary}, rowsOf(80, func(p *page, i, line int) {
				p.titems = append(p.titems, triageRow{key: fmt.Sprint(i), line: line})
			}))(t)
			m.ui.walk = &walk{outcome: map[string]string{}, summary: m.rd.top().serial, end: true}
			return m, v
		},
		ovHistory: pageOf(page{kind: ovHistory}, rowsOf(80, func(p *page, i, line int) { p.hrows = append(p.hrows, histItem{line: line}) })),
		ovAudit:   pageOf(page{kind: ovAudit}, rowsOf(80, func(p *page, i, line int) { p.aitems = append(p.aitems, auditItem{id: fmt.Sprint(i), line: line}) })),
		ovProjects: pageOf(page{kind: ovProjects}, rowsOf(80, func(p *page, i, line int) {
			if p.proj == nil {
				p.proj = &adminView{}
			}
			p.plines = append(p.plines, line)
		})),
		ovPlan: pageOf(page{kind: ovPlan, drawer: true, expanded: true}, nil),
		ovRecap: func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			rows := []recapRow{{Section: "Agents", Title: "Agents"}}
			for i := range 80 {
				rows = append(rows, recapRow{Key: fmt.Sprintf("agent:a%02d", i), Section: "Agents", Title: fmt.Sprint(i), Selectable: true})
			}
			m.gotRecap(recapMsg{model: recapModel{Rows: rows}})
			m.maybeOpenRecap()
			return m, func(m Model) view { p := m.rd.top(); return view{fmt.Sprint(p.sel), fmt.Sprint(p.top)} }
		},
		ovSettings: func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			m.cfg.getenv = settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1"})
			m = step(t, m, tea.WindowSizeMsg{Width: 100, Height: 14}) // a group's keys more than a page
			m = run(t, m, m.openSettings())
			m = keys(t, m, kEnter) // into the first group's keys
			return m, func(m Model) view { p := m.rd.top(); return view{fmt.Sprint(p.sel, p.set.group), fmt.Sprint(p.top)} }
		},
		ovNotifySetup: nil, // a form of a few fields, never taller than its frame: nothing to page
		ovAsk: func(t *testing.T) (Model, func(Model) view) {
			m := tallShell(t)
			opts := make([]bus.AskOption, 60)
			for i := range opts {
				opts[i] = bus.AskOption{Label: fmt.Sprintf("option %d", i)}
			}
			a := bus.Ask{ID: "1793030000000-0", From: "master", State: "open", CreatedAt: shellNow.UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "which?", Options: opts}}}}
			m.snap.asks = append(m.snap.asks, a)
			m.pushAsk(a.ID)
			m.refresh()
			return m, func(m Model) view { p := m.rd.top(); return view{fmt.Sprint(p.ask.opt), fmt.Sprint(p.top)} }
		},
	}
	for k := overlayKind(0); k < ovKinds; k++ {
		build, ok := kinds[k]
		if !ok {
			t.Errorf("overlay kind %d has no row in TestEveryViewPages", k)
			continue
		}
		if build == nil {
			continue
		}
		t.Run(fmt.Sprintf("kind %d", k), func(t *testing.T) { checkPaging(t, build) })
	}
}

// checkPaging presses pageKeys on the view build gives, each from where the
// last left it, and wants each to move its selection or its top.
func checkPaging[V comparable](t *testing.T, build func(t *testing.T) (Model, func(Model) V)) {
	t.Helper()
	m, at := build(t)
	for _, k := range pageKeys {
		before := at(m)
		m = keys(t, m, k.key)
		if after := at(m); after == before {
			t.Errorf("%s moved nothing: %+v", k.name, before)
		}
	}
}

// §7: popping an overlay restores the tab, the selected row and the scroll.
// From each tab, a middle row selected and the list scrolled, each overlay
// of §7 (and help) opens and closes; the tab, the row and the list's top are
// the values before.
func TestOverlayReturns(t *testing.T) {
	pinLocal(t)
	type place struct {
		tab      PanelID
		sel, top string
	}
	at := func(m Model) place {
		l := m.lists.of(m.ui.tab)
		if m.ui.tab == PanelNow { // the Board: its column, its card and that column's scroll (busmon-kanban §4)
			return place{m.ui.tab, l.Selected(), fmt.Sprint(m.ui.now.col, " ", m.ui.now.top[m.ui.now.col])}
		}
		return place{m.ui.tab, l.Selected(), fmt.Sprint(l.top)}
	}
	overlays := []struct {
		name string
		open func(t *testing.T, m Model) Model
		tabs []PanelID // nil: every tab
	}{
		{"triage T", func(t *testing.T, m Model) Model { return keys(t, m, 'T') }, nil},
		{"health F5", func(t *testing.T, m Model) Model { return keys(t, m, tea.Key{Code: tea.KeyF5}) }, nil},
		{"help F1", func(t *testing.T, m Model) Model { return keys(t, m, tea.Key{Code: tea.KeyF1}) }, nil},
		{"recap R", func(t *testing.T, m Model) Model {
			m.gotRecap(recapMsg{model: recapModel{Rows: []recapRow{{Section: "Agents", Title: "Agents"}, {Key: "agent:a00", Section: "Agents", Title: "a00", Selectable: true}}}})
			m.maybeOpenRecap()
			return m
		}, nil},
		{"the card's page (Board v)", func(t *testing.T, m Model) Model { return keys(t, m, 'v') }, []PanelID{PanelNow}},
		{"the task's page (Plan enter)", func(t *testing.T, m Model) Model { return keys(t, m, kEnter) }, []PanelID{PanelPlan}},
	}
	for _, tab := range lowerTabs {
		for _, o := range overlays {
			if o.tabs != nil && !slices.Contains(o.tabs, tab) {
				continue
			}
			t.Run(panelNames[tab]+", "+o.name, func(t *testing.T) {
				m := tallShell(t)
				m = keys(t, m, rune('1'+slices.Index(lowerTabs, tab)))
				// Scrolled, and the selection up in the middle of the view: a
				// reset top would come back elsewhere, the selection kept in view.
				m = keys(t, m, tea.Key{Code: tea.KeyHome}, tea.Key{Code: tea.KeyPgDown}, tea.Key{Code: tea.KeyPgDown}, tea.Key{Code: tea.KeyPgDown}, kUp, kUp, kUp, kUp)
				if tab == PanelNow { // the Board's cards: down the column until it scrolls, then up two
					for range 20 {
						m = keys(t, m, kDown)
					}
					m = keys(t, m, kUp, kUp)
				}
				before := at(m)
				if tab == PanelNow && (before.sel == "" || m.ui.now.top[m.ui.now.col] == 0) {
					t.Fatalf("fixture: no card selected in a scrolled column: %+v", before)
				} else if l := m.lists.of(tab); tab != PanelNow && (before.sel == "" || l.top == 0 || l.index(l.sel)-l.top >= l.rows()-1) {
					t.Fatalf("fixture: no middle row selected and scrolled: %+v", before)
				}
				m = o.open(t, m)
				if !m.rd.open() {
					t.Fatalf("%s opened no page", o.name)
				}
				for i := 0; m.rd.open() && i < 5; i++ { // esc closes it (the triage walk's summary: esc ends it)
					m = keys(t, m, kEsc)
				}
				if m.rd.open() {
					t.Fatalf("esc did not close %s", o.name)
				}
				if after := at(m); after != before {
					t.Fatalf("after %s: %+v, before %+v", o.name, after, before)
				}
			})
		}
	}
}
