package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// unplannedFixture is v6Plan's unplanned work (plan-lifecycle §A3, 6c): an
// off-bus PR 2h ago, a request merged with no task 1h ago (coder's, on its
// branch), and master's earlier sort of a third, 5h ago, to the next plan.
func unplannedFixture() bus.Unplanned {
	at := func(h float64) int64 { return shellNow.Add(-time.Duration(h * float64(time.Hour))).UnixMilli() }
	return bus.Unplanned{Items: []bus.UnplannedItem{
		{Key: "pr:812", Source: bus.UnplannedOffBus, PR: 812, Title: "notes: the v0.35 recap", Head: "0123456789ab", MergedAt: at(5),
			Sort: &bus.UnplannedSort{Action: bus.SortNext, By: "master", At: at(3), Reason: "a release note"}},
		{Key: "pr:835", Source: bus.UnplannedOffBus, PR: 835, Title: "busmon: the Kanban's column rules", Head: "abcdef123456", MergedAt: at(2)},
		{Key: "req:wip-limit", Source: bus.UnplannedRequest, Task: "wip-limit", PR: 840, Head: "fedcba987654", MergedAt: at(1)},
	}}
}

// unplannedShell is v6Plan with its unplanned work at w x h, the Plan tab
// focused, a writer recording, and no agent around (the person's busmon).
func unplannedShell(t *testing.T, w, h int, u bus.Unplanned) (Model, *fakeWriter) {
	t.Helper()
	p := v6Plan()
	p.unplanned = u // v6Plan holds wip-limit's board entry
	m := keys(t, planShellWith(t, p, w, h, releasesFixture), '2')
	if fold := planTabUnplanned + planUnplannedFoldKey; slices.ContainsFunc(m.lists.plan.items, func(it ListItem) bool { return it.Key == fold }) {
		sel := m.lists.plan.Selected() // the section opened as the person opens it (board-v3-plan §5.2: collapsed by default), the selection back
		m.lists.plan.Select(fold)
		m = keys(t, m, kEnter)
		m.lists.plan.Select(sel)
	}
	fw := &fakeWriter{}
	m.cfg.w = fw
	m.cfg.getenv = func(string) string { return "" }
	return m, fw
}

// unplannedPress presses ks, running each command (the writer's call is one).
func unplannedPress(t *testing.T, m Model, ks ...any) Model {
	t.Helper()
	for _, k := range ks {
		next, cmd := m.Update(keyMsg(k))
		m = run(t, next.(Model), cmd)
	}
	return m
}

// §A3, §B8: the UNPLANNED section under the plan, newest first, the
// request's owner and the off-bus tag; master's sorted item folded until d
// shows it, with its sort.
func TestPlanUnplannedSection(t *testing.T) {
	pinLocal(t)
	m, _ := unplannedShell(t, 120, 60, unplannedFixture())
	lines := planListText(m)
	at := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}
	head, req, off := at("Unplanned"), at("#840"), at("#835")
	if head < 0 || !strings.Contains(lines[head], "Unplanned "+GlyphNone+" 3 merged outside plan "+GlyphNone+" 2 to sort") || !strings.Contains(lines[head], "1 sorted") {
		t.Fatalf("the header: %q\n%s", lines[max(head, 0)], strings.Join(lines, "\n"))
	}
	if !(head < req && req < off) {
		t.Fatalf("newest first under the header: %d %d %d\n%s", head, req, off, strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[req], "wip-limit") || !strings.Contains(lines[req], "(coder)") {
		t.Errorf("a request's item: its task and owner: %q", lines[req])
	}
	if !strings.Contains(lines[off], "busmon: the Kanban's column rules") || !strings.Contains(lines[off], "off-bus") {
		t.Errorf("an off-bus item: its title and tag: %q", lines[off])
	}
	if at("#812") >= 0 {
		t.Errorf("a sorted item shows only after d")
	}
	if g := at("Resource limits"); g > head {
		t.Errorf("the section is under the plan's groups")
	}
	m = unplannedPress(t, m, 'd')
	lines = planListText(m)
	if i := at("#812"); i < 0 || !strings.Contains(lines[i], "next plan") || !strings.Contains(lines[i], "master") {
		t.Fatalf("d shows the sorted item with its sort: %q", strings.Join(lines, "\n"))
	}

	// The pass's notice, and no section at all with no item and no notice.
	m, _ = unplannedShell(t, 120, 60, bus.Unplanned{Notice: "off-bus PRs not read: no forge reader for gitlab"})
	if txt := strings.Join(planListText(m), "\n"); !strings.Contains(txt, "Unplanned") || !strings.Contains(txt, "off-bus PRs not read: no forge reader for gitlab") {
		t.Fatalf("the notice line:\n%s", txt)
	}
	m, _ = unplannedShell(t, 120, 60, bus.Unplanned{})
	if txt := strings.Join(planListText(m), "\n"); strings.Contains(txt, "Unplanned") {
		t.Fatalf("no item, no notice: no section\n%s", txt)
	}
}

// Agent-written and forge text is escaped and bounded: a title with a
// terminal escape and a newline draws neither.
func TestPlanUnplannedTitleIsEscaped(t *testing.T) {
	pinLocal(t)
	u := bus.Unplanned{Items: []bus.UnplannedItem{{Key: "pr:9", Source: bus.UnplannedOffBus, PR: 9,
		Title: "evil\x1b[2J\nsecond line " + strings.Repeat("x", 400), MergedAt: shellNow.UnixMilli()}},
		Notice: "bad\x1b]0;t\x07"}
	m, _ := unplannedShell(t, 120, 60, u)
	for _, it := range m.lists.plan.items {
		for _, s := range it.Line {
			if strings.ContainsAny(s.Text, "\x1b\x07\n") {
				t.Fatalf("raw control text drawn: %q", s.Text)
			}
		}
		if it.Line.Width() > 200 {
			t.Fatalf("unbounded line: %d cells", it.Line.Width())
		}
	}
}

// §B7: a selected item's strip line: its PR, the request's branch or the
// head, when it merged, and its sort record; the footer offers a n x z
// (busmon-agy-p2-8: the strip has no keys line).
func TestPlanUnplannedStrip(t *testing.T) {
	pinLocal(t)
	m, _ := unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "req:wip-limit")
	strip := m.planTabDetail(120)
	if len(strip) < 2 { // its rule and facts; the keys are in the footer
		t.Fatalf("strip %v", strip)
	}
	facts, keysLine := strip[1].text(), footerText(m)
	for _, want := range []string{"#840", "coder/wip-limit", "merged 1h ago"} {
		if !strings.Contains(facts, want) {
			t.Errorf("facts %q lack %q", facts, want)
		}
	}
	for _, want := range []string{"a attach", "n next plan", "x not plan work", "d sorted"} {
		if !strings.Contains(keysLine, want) {
			t.Errorf("keys %q lack %q", keysLine, want)
		}
	}
	if strings.Contains(keysLine, "z undo") {
		t.Errorf("z offered on an item not sorted: %q", keysLine)
	}
	// No board branch: the request's own.
	e := m.snap.planState.in.Board["wip-limit"]
	r := *e.Request
	e.Branch, r.Branch, e.Request = "", "coder/wip-limit-2", &r
	m.snap.planState.in.Board["wip-limit"] = e
	if facts := m.planTabDetail(120)[1].text(); !strings.Contains(facts, "coder/wip-limit-2") {
		t.Errorf("the request's branch: %q", facts)
	}
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if facts := m.planTabDetail(120)[1].text(); !strings.Contains(facts, "#835") || !strings.Contains(facts, "abcdef1") || !strings.Contains(facts, "off-bus") {
		t.Errorf("an off-bus item's facts: %q", facts)
	}
	m = unplannedPress(t, m, 'd')
	m.lists.plan.Select(planTabUnplanned + "pr:812")
	strip = m.planTabDetail(120)
	if facts := strip[1].text(); !strings.Contains(facts, "in the next plan by master 3h ago: a release note") {
		t.Errorf("a sorted item's record: %q", facts)
	}
	if k := footerText(m); !strings.Contains(k, "z undo") {
		t.Errorf("z offered on a sorted item: %q", k)
	}
}

// §A3, §B9: n, x and z write the person's sort; a picks the task among the
// plan's rows, enter attaches, esc cancels; a n x z on a task row write
// nothing.
func TestPlanUnplannedKeys(t *testing.T) {
	pinLocal(t)
	sent := func(fw *fakeWriter) string {
		fw.mu.Lock()
		defer fw.mu.Unlock()
		return strings.Join(fw.sent, "|")
	}
	for _, c := range []struct {
		key  rune
		item string
		want string
	}{
		{'n', "pr:835", "sort next pr:835  charlie person"},
		{'x', "pr:835", "sort ignore pr:835  charlie person"},
		{'x', "req:wip-limit", "sort ignore req:wip-limit  charlie person"},
	} {
		m, fw := unplannedShell(t, 120, 60, unplannedFixture())
		m.lists.plan.Select(planTabUnplanned + c.item)
		m = unplannedPress(t, m, c.key)
		if got := sent(fw); got != c.want {
			t.Errorf("%c on %s: %q (flash %q), want %q", c.key, c.item, got, m.ui.flash, c.want)
		}
	}
	// z reverses the item's sort; on an item never sorted it writes nothing.
	m, fw := unplannedShell(t, 120, 60, unplannedFixture())
	m = unplannedPress(t, m, 'd')
	m.lists.plan.Select(planTabUnplanned + "pr:812")
	if m = unplannedPress(t, m, 'z'); sent(fw) != "sort unnext pr:812  charlie person" {
		t.Fatalf("z on the next plan's item: %q %q", sent(fw), m.ui.flash)
	}
	m, fw = unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if m = unplannedPress(t, m, 'z'); sent(fw) != "" || !strings.Contains(m.ui.flash, "nothing to undo") {
		t.Fatalf("z on an item not sorted: %q %q", sent(fw), m.ui.flash)
	}
	// z on an attach undoes it with its task; on an undo, nothing.
	for action, want := range map[string]string{bus.SortAttach: "sort unattach pr:835 mr-2 charlie person", bus.SortIgnore: "sort unignore pr:835  charlie person",
		bus.SortUnnext: ""} {
		u := unplannedFixture()
		u.Items[1].Sort = &bus.UnplannedSort{Action: action, Task: "mr-2", By: "charlie", Person: true, At: shellNow.UnixMilli()}
		m, fw := unplannedShell(t, 120, 60, u)
		m = unplannedPress(t, m, 'd')
		m.lists.plan.Select(planTabUnplanned + "pr:835")
		if m = unplannedPress(t, m, 'z'); sent(fw) != want {
			t.Errorf("z on %s: %q, want %q (flash %q)", action, sent(fw), want, m.ui.flash)
		}
	}

	// a: the picker is the plan's own rows; enter on a task attaches.
	m, fw = unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	m = unplannedPress(t, m, 'a')
	if sent(fw) != "" || m.ui.plan.attach != "pr:835" || !strings.HasPrefix(m.lists.plan.Selected(), planTabTask) {
		t.Fatalf("a opens the picker on a task: %q attach %q sel %q", sent(fw), m.ui.plan.attach, m.lists.plan.Selected())
	}
	if txt := linesText(m.planTabDetail(120)); !strings.Contains(txt, "attach #835 to") || !strings.Contains(txt, "enter attaches") {
		t.Fatalf("the picker says what enter does:\n%s", txt)
	}
	m = planSelectByKeys(t, m, "mr-2") // j and k reach it across groups (r7 §B10.2)
	m = unplannedPress(t, m, tea.Key{Code: tea.KeyEnter})
	if sent(fw) != "sort attach pr:835 mr-2 charlie person" || m.ui.plan.attach != "" || m.rd.top() != nil {
		t.Fatalf("enter attaches, no page: %q attach %q page %v", sent(fw), m.ui.plan.attach, m.rd.top())
	}
	// esc cancels the picker, writing nothing; enter then opens the page again.
	m, fw = unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	m = unplannedPress(t, m, 'a', tea.Key{Code: tea.KeyEscape})
	if m.ui.plan.attach != "" || sent(fw) != "" {
		t.Fatalf("esc cancels: %q %q", m.ui.plan.attach, sent(fw))
	}
	m.lists.plan.Select(planTabTask + "mr-2")
	if m = unplannedPress(t, m, tea.Key{Code: tea.KeyEnter}); m.rd.top() == nil || sent(fw) != "" {
		t.Fatalf("enter after esc opens the task's page: %q", sent(fw))
	}
	// On a task row, a n x z write nothing.
	for _, k := range []rune{'a', 'n', 'x', 'z'} {
		m, fw := unplannedShell(t, 120, 60, unplannedFixture())
		m.lists.plan.Select(planTabTask + "mr-2")
		if m = unplannedPress(t, m, k); sent(fw) != "" || m.ui.plan.attach != "" {
			t.Errorf("%c on a task row: %q", k, sent(fw))
		}
	}
}

// The person's mark: a busmon an agent runs, or a stopped project, writes no
// sort; a refusal from the bus is said.
func TestPlanUnplannedRefusals(t *testing.T) {
	pinLocal(t)
	m, fw := unplannedShell(t, 120, 60, unplannedFixture())
	m.cfg.getenv = func(k string) string {
		if k == "AGENT_BUS_AGENT" {
			return "coder"
		}
		return ""
	}
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if m = unplannedPress(t, m, 'n'); len(fw.sent) != 0 || !strings.Contains(m.ui.flash, "the person's act") {
		t.Fatalf("an agent's busmon: %v %q", fw.sent, m.ui.flash)
	}
	m, fw = unplannedShell(t, 120, 60, unplannedFixture())
	m.cfg.ancestor = func(context.Context) (string, error) { return "coder2", nil }
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if m = unplannedPress(t, m, 'x'); len(fw.sent) != 0 || !strings.Contains(m.ui.flash, "coder2") {
		t.Fatalf("under an agent: %v %q", fw.sent, m.ui.flash)
	}
	// A stopped project reached by a switch is read-only: no sort, not even a's picker.
	for _, k := range []rune{'n', 'a'} {
		m, fw = unplannedShell(t, 120, 60, unplannedFixture())
		m.cfg.from, m.snap.dispatch = "trading", "down"
		m.lists.plan.Select(planTabUnplanned + "pr:835")
		if m = unplannedPress(t, m, k); len(fw.sent) != 0 || m.ui.plan.attach != "" || m.ui.flash != readOnlyLine {
			t.Fatalf("%c read-only: %v %q %q", k, fw.sent, m.ui.plan.attach, m.ui.flash)
		}
	}
	m, fw = unplannedShell(t, 120, 60, unplannedFixture())
	fw.fail = errors.New("only busmon changes it")
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if m = unplannedPress(t, m, 'n'); !m.ui.flashErr || !strings.Contains(m.ui.flash, "only busmon changes it") {
		t.Fatalf("the bus's refusal: %q", m.ui.flash)
	}
}

// §B9: a n x z are the Plan panel's; z keeps its meaning on Activity.
func TestPlanUnplannedKeyTable(t *testing.T) {
	r := func(c rune) Key { return Key{Code: keyRune, Rune: c} }
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		for k, want := range map[Key]Action{r('a'): ActPlanAttach, r('n'): ActPlanNext, r('x'): ActPlanIgnore, r('z'): ActPlanUndo} {
			if a := lookup(ModeShell, PanelPlan, tier, k); a != want {
				t.Errorf("%v %c on Plan: %v, want %v", tier, k.Rune, a, want)
			}
		}
		if a := lookup(ModeShell, PanelActivity, tier, r('z')); a != ActMarkUndo {
			t.Errorf("%v: z on Activity is %v", tier, a)
		}
	}
}

// The tick reads the unplanned work beside the plan; a failed read keeps
// the last good items.
func TestPlanUnplannedRead(t *testing.T) {
	f := &unplannedFake{planFake: newPlanFake(true), u: unplannedFixture()}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	if len(st.plan.unplanned.Items) != 3 || f.calls["PlanUnplanned"] != 1 {
		t.Fatalf("read: %+v %v", st.plan.unplanned, f.calls)
	}
	f.fail = true
	pollOnce(context.Background(), f, st, 6)
	if len(st.plan.unplanned.Items) != 3 || !st.plan.failed["unplanned"] {
		t.Fatalf("a failed read keeps the items, marked: %+v %v", st.plan.unplanned, st.plan.failed)
	}
	snap := takeSnapshot(st, shellNow)
	if len(snap.planState.unplanned.Items) != 3 || !snap.planState.unplannedKept {
		t.Fatalf("the snapshot carries them: %+v", snap.planState.unplanned)
	}
}

type unplannedFake struct {
	*planFake
	u    bus.Unplanned
	fail bool
}

func (f *unplannedFake) PlanUnplanned(context.Context) (bus.Unplanned, error) {
	f.n("PlanUnplanned")
	if f.fail {
		return bus.Unplanned{}, errors.New("timeout")
	}
	return f.u, nil
}

// One sort at a time: a second press before the first is said writes
// nothing. The picker's line takes the narrow tier's border; it ends when
// the plan goes.
func TestPlanUnplannedBusyNarrowAndGone(t *testing.T) {
	pinLocal(t)
	m, _ := unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	next, cmd := m.Update(keyMsg('n'))
	if cmd == nil {
		t.Fatal("n wrote nothing")
	}
	m = next.(Model)
	if next, cmd := m.Update(keyMsg('x')); cmd != nil || !strings.Contains(next.(Model).ui.flash, "on its way") {
		t.Fatalf("a second sort while the first is on its way: %q", next.(Model).ui.flash)
	}

	m, _ = unplannedShell(t, 60, 40, unplannedFixture())
	if m.layout.Tier != TierNarrow {
		t.Fatalf("60 columns: tier %v", m.layout.Tier)
	}
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	m = unplannedPress(t, m, 'a')
	if f := m.lists.plan.footer.text(); !strings.Contains(f, "attach #835") {
		t.Fatalf("the narrow border while a picks: %q", f)
	}

	m, _ = unplannedShell(t, 120, 60, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	m = unplannedPress(t, m, 'a')
	m.snap.planState.loaded = false
	m.refresh()
	if m.ui.plan.attach != "" {
		t.Fatalf("no plan: the picker ends, %q", m.ui.plan.attach)
	}
}

// foureyes on 140a0a21: a sort's answer ends the wait, a success or a
// refusal; the next sort writes.
func TestPlanUnplannedSortAnswerClearsBusy(t *testing.T) {
	pinLocal(t)
	for _, fail := range []error{nil, errors.New("only busmon changes it")} {
		m, fw := unplannedShell(t, 120, 60, unplannedFixture())
		fw.fail = fail
		m.lists.plan.Select(planTabUnplanned + "pr:835")
		m = unplannedPress(t, m, 'n', 'x')
		if len(fw.sent) != 2 || m.ui.plan.sortBusy {
			t.Errorf("fail %v: a second sort after the first's answer: %v busy %v", fail, fw.sent, m.ui.plan.sortBusy)
		}
	}
}

// A failed read of the unplanned work is no row's input: the ledger's
// catch-up still reads as catching up (no '?' row comes from it).
func TestPlanUnplannedFailureKeepsCatchingUp(t *testing.T) {
	p := planState{loaded: true, in: plan.Inputs{FactsOK: true, BoardOK: true, AsksOK: true}, failed: map[string]bool{"unplanned": true}}
	if !p.catchingUp() {
		t.Fatal("a failed unplanned read stopped the catch-up")
	}
	p.failed["board"] = true
	if p.catchingUp() {
		t.Fatal("a failed board read still catching up")
	}
}
