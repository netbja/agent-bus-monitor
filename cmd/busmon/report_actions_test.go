package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// status-summary §5.4, step 5b: a report's suggested actions as a bar under
// it, on its page and in For you; only the number keys run them, never
// Enter; open opens, reply shows its text, sender and target and sends on y
// alone, as human=yes and draft_by, never typed; reply only on master's
// reports; each press audited.

// rawActions is a report's actions field as the bus writes it.
func rawActions(t testing.TB, specs ...string) string {
	t.Helper()
	var as []bus.ReportAction
	for _, s := range specs {
		a, err := bus.ParseReportAction(s)
		if err != nil {
			t.Fatal(err)
		}
		as = append(as, a)
	}
	raw, err := json.Marshal(as)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// actionShell is linkShell's report from from, with three actions, its page
// open, and w as the writer.
func actionShell(t *testing.T, w, h int, from string) (Model, bus.Event, *fakeWriter) {
	t.Helper()
	m, _ := linkShell(t, w, h)
	m.closeReader()
	fw := &fakeWriter{}
	m.cfg.w = fw
	at := shellNow.Add(-20 * time.Second)
	rep := bus.Event{Kind: "report", ID: fmt.Sprintf("%d-0", at.UnixMilli()), Agent: from, RKind: bus.ReportNote,
		Message:    "#841 is approved by both",
		Full:       "#841 is approved by both: merge it?\n↳ status 22:31, board, #841",
		RawActions: rawActions(t, "open:#841", "reply:yes, merge #841", "open:busmon-charm-b")}
	m = step(t, m, tailMsg{events: []bus.Event{rep}})
	m.pushMessage(rep, at)
	return m, rep, fw
}

// kr is a rune's key press.
func kr(r rune) tea.Key { return tea.Key{Code: r, Text: string(r)} }

func TestShownActions(t *testing.T) {
	ev := bus.Event{Kind: "report", Agent: "master", RawActions: rawActions(t, "open:#841", "reply:yes", "open:busmon-charm-b")}
	if got := shownActions(ev); len(got) != 3 {
		t.Fatalf("master's: %+v", got)
	}
	// Another agent's report offers open only (foureyes r1): its sender is the
	// entry's own field, and any agent can write one.
	ev.Agent = "coder"
	if got := shownActions(ev); len(got) != 2 || got[0].Arg != "#841" || got[1].Arg != "busmon-charm-b" {
		t.Fatalf("coder's: %+v", got)
	}
	if got := shownActions(bus.Event{Kind: "cmd", RawActions: ev.RawActions}); got != nil {
		t.Fatalf("a cmd: %+v", got)
	}
	if bar := actionBarText(shownActions(bus.Event{Kind: "report", Agent: "master", RawActions: rawActions(t, "open:#841", "reply:yes, merge #841")})); bar != `[1] open #841  [2] reply "yes, merge #841"` {
		t.Fatalf("bar %q", bar)
	}
}

func TestActionBarOnReportPage(t *testing.T) {
	m, _, _ := actionShell(t, 140, 40, "master")
	plain := m.grid().plain()
	for _, want := range []string{`[1] open #841`, `[2] reply "yes, merge #841"`, `[3] open busmon-charm-b`} {
		if !strings.Contains(plain, want) {
			t.Errorf("the page lacks %q:\n%s", want, plain)
		}
	}
	if !m.pageOffers(ActRunAction) {
		t.Error("the digits are not the actions'")
	}
}

// Enter, on the page or on a chosen link, never runs an action.
func TestEnterRunsNoAction(t *testing.T) {
	m, _, fw := actionShell(t, 140, 40, "master")
	m = pressRun(t, m, kEnter)
	if m.ui.dialog != nil || len(fw.sent) != 0 {
		t.Fatalf("enter: dialog %+v, sent %q", m.ui.dialog, fw.sent)
	}
}

// reply: the text, its sender and target shown once more; n or esc sends
// nothing; y sends the drafted directive and audits it.
func TestReplyPress(t *testing.T) {
	m, rep, fw := actionShell(t, 140, 40, "master")
	m = pressRun(t, m, kr('2'))
	d := m.ui.dialog
	if d == nil || len(fw.sent) != 0 {
		t.Fatalf("2: dialog %+v, sent %q", d, fw.sent)
	}
	body := d.Title + "\n" + strings.Join(d.Body, "\n")
	for _, want := range []string{`"yes, merge #841"`, "draft by master " + GlyphArrowR + " master", "never as typed"} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, body)
		}
	}
	for _, no := range []tea.Key{kr('n'), kEsc, kEnter} { // Enter: the safe button is focused
		m = pressRun(t, m, kr('2'))
		m = pressRun(t, m, no)
		if len(fw.sent) != 0 || m.ui.dialog != nil {
			t.Fatalf("%v: sent %q", no, fw.sent)
		}
	}
	m = pressRun(t, m, kr('2'))
	m = pressRun(t, m, kr('y'))
	want := "draft charlie master yes, merge #841 by=master ref=" + rep.ID
	if !slices.Equal(fw.sent, []string{want}) || !strings.Contains(m.ui.flash, "sent to master") {
		t.Fatalf("sent %q, flash %q", fw.sent, m.ui.flash)
	}
}

// open: the page opens at once; the press is audited.
func TestOpenPress(t *testing.T) {
	m, rep, fw := actionShell(t, 140, 40, "master")
	m = pressRun(t, m, kr('1'))
	if p := m.rd.top(); p.kind != ovMerge || p.key != "abc1234" {
		t.Fatalf("1: page %v %q", p.kind, p.key)
	}
	if !slices.Equal(fw.sent, []string{"audit open charlie " + rep.ID + " #841"}) {
		t.Fatalf("sent %q", fw.sent)
	}
	m = pressRun(t, m, kEsc)
	m = pressRun(t, m, kr('3'))
	if p := m.rd.top(); p.kind != ovTask || p.key != "busmon-charm-b" {
		t.Fatalf("3: page %v %q", p.kind, p.key)
	}
}

// Another agent's reply action is never offered: its number is not drawn,
// and the digit after the last open does nothing.
func TestReplyOnlyFromMaster(t *testing.T) {
	m, _, fw := actionShell(t, 140, 40, "coder")
	plain := m.grid().plain()
	if strings.Contains(plain, "reply \"yes") || !strings.Contains(plain, "[2] open busmon-charm-b") {
		t.Fatalf("coder's bar:\n%s", plain)
	}
	m = pressRun(t, m, kr('3'))
	if m.ui.dialog != nil || len(fw.sent) != 0 || m.rd.top().kind != ovMessage {
		t.Fatalf("3 on two actions: dialog %+v sent %q", m.ui.dialog, fw.sent)
	}
}

// For you's row of a --needs report carries its bar after the text.
func TestForYouActionBar(t *testing.T) {
	it := attentionItem{Rank: rankReport, Agent: "master", Text: "#841 is approved", Needs: bus.NeedsAnswer,
		Bar: actionBarText(shownActions(bus.Event{Kind: "report", Agent: "master", RawActions: rawActions(t, "open:#841", "reply:yes")}))}
	row := forYouRow(it, 120, shellNow).text()
	if !strings.Contains(row, `#841 is approved  [1] open #841  [2] reply "yes"`) {
		t.Fatalf("row %q", row)
	}
}

func TestReportActionsGoldens(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {140, 40}} {
		withPalette(t, "dark", false, 1<<24)
		m, _, _ := actionShell(t, size[0], size[1], "master")
		m.paint = newPainter(th)
		checkGolden(t, fmt.Sprintf("report-actions-%dx%d-dark.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

func TestActionRef(t *testing.T) {
	for arg, want := range map[string]string{"#841": "pr:841", "1795939255623-0": "id:1795939255623-0", "busmon-charm-b": "task:busmon-charm-b", "x-1": "task:x-1"} {
		if got := actionRef(arg); got != want {
			t.Errorf("%s: %s, want %s", arg, got, want)
		}
	}
}

// A --needs report to the person with actions: its For you row carries the
// bar, from the report itself.
func TestForYouRowFromReport(t *testing.T) {
	m, _, _ := actionShell(t, 140, 40, "master")
	m.closeReader()
	at := shellNow.Add(-10 * time.Second)
	rep := bus.Event{Kind: "report", ID: fmt.Sprintf("%d-0", at.UnixMilli()), Agent: "master", RKind: bus.ReportNote,
		Message: "merge #841?", Needs: bus.NeedsAnswer, To: "charlie", RawActions: rawActions(t, "open:#841", "reply:yes, merge #841")}
	m = step(t, m, tailMsg{events: []bus.Event{rep}})
	for _, it := range m.forYou {
		if it.Rank == rankReport && strings.Contains(it.Text, "merge #841?") {
			if it.Bar != `[1] open #841  [2] reply "yes, merge #841"` {
				t.Fatalf("bar %q", it.Bar)
			}
			return
		}
	}
	t.Fatalf("no For you row for the report: %+v", m.forYou)
}

// runAction checks the sender again at the press (foureyes): a reply on
// another agent's report opens nothing, even when called directly.
func TestRunActionReplyNotMaster(t *testing.T) {
	m, _, fw := actionShell(t, 140, 40, "master")
	a, _ := bus.ParseReportAction("reply:yes")
	if cmd := m.runAction(bus.Event{Kind: "report", ID: "1-0", Agent: "coder"}, a); cmd != nil || m.ui.dialog != nil || len(fw.sent) != 0 {
		t.Fatalf("a reply on coder's report: dialog %+v sent %q", m.ui.dialog, fw.sent)
	}
	if m.runAction(bus.Event{Kind: "report", ID: "1-0", Agent: "master"}, a); m.ui.dialog == nil {
		t.Fatal("master's reply asked nothing")
	}
}
