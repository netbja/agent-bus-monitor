package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestPersonEntry(t *testing.T) {
	cases := []struct {
		name   string
		e      bus.Event
		person string
		want   bool
	}{
		{"an ask", bus.Event{Kind: "cmd", Type: bus.CmdAsk, From: "master", Target: bus.PeopleTarget}, "charlie", true},
		{"a cmd to the person", bus.Event{Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "charlie"}, "charlie", true},
		{"a cmd to the default identity", bus.Event{Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "pilot"}, "pilot", false},
		{"agent to agent", bus.Event{Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "coder"}, "charlie", false},
		{"the person's own message", bus.Event{Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "charlie", Human: true}, "charlie", false},
		{"a notice for the person", bus.Event{Kind: "notify", From: "dispatch", For: bus.ForPerson}, "charlie", true},
		{"the trim-gap notice", bus.Event{Kind: "notify", From: "dispatch"}, "charlie", false},
		{"a notify from an agent", bus.Event{Kind: "notify", From: "coder"}, "charlie", false},
		{"a report", bus.Event{Kind: "report", Agent: "master"}, "charlie", false},
	}
	for _, c := range cases {
		if got := personEntry(c.e, c.person); got != c.want {
			t.Errorf("%s: personEntry = %v, want %v", c.name, got, c.want)
		}
	}
}

// line is a feed line whose stream id is its time, as on the bus
// (waitingAnswerAt orders by id); name is only the test's label.
func line(name, kind, from, target, typ string, at time.Time) feedLine {
	id := fmt.Sprintf("%d-0", at.UnixMilli())
	e := bus.Event{ID: id, Kind: kind, From: from, Agent: from, Target: target, Type: typ}
	return feedLine{id: name, ev: e, at: at}
}

func TestActivityRowCarriesTheMark(t *testing.T) {
	fl := line("9", "cmd", "master", "charlie", bus.CmdDirective, time.Now())
	for _, c := range []struct {
		m     mark
		glyph string
		role  Role
	}{{markUnread, GlyphDotFull, RoleAttention}, {markSuperseded, GlyphDotEmpty, RoleMuted}, {markNone, " ", RoleMuted}} {
		fl.mark = c.m
		for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
			row := activityRow(fl, tier, 80)
			if row.Width() != 80 || !strings.HasPrefix(row.text(), c.glyph+" ") || row[0].Role != c.role {
				t.Fatalf("mark %v tier %v: %q role %v", c.m, tier, row.text(), row[0].Role)
			}
		}
	}
}

func TestHeaderCountsUnread(t *testing.T) {
	d := headerData{project: "demo", unread: 2, now: time.Now(), health: health{ok: true}}
	if !strings.Contains(headerText(d), GlyphDotFull+" 2") {
		t.Fatalf("header %q", headerText(d))
	}
	d.unread = 0
	if strings.Contains(headerText(d), "unread") {
		t.Fatal("header counts zero")
	}
}

func headerText(d headerData) string {
	var sb strings.Builder
	for _, l := range headerLines(d, 160, TierWide) {
		sb.WriteString(l.text() + "\n")
	}
	return sb.String()
}

// The recap lists unread entries first, under "For you".
func TestRecapListsUnreadFirst(t *testing.T) {
	now := time.Now()
	m := buildRecap(recapInput{Now: now, Human: "charlie", Agents: map[string]*agentState{},
		Unread: []bus.Event{{ID: fmt.Sprintf("%d-0", now.Add(-time.Minute).UnixMilli()), Kind: "cmd", From: "master", Target: "charlie", Message: "lot 1 is yours"}},
		Asks:   []bus.Ask{{ID: "a1", From: "coder", State: "open", Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q", Header: "Go?"}}}}}})
	if len(m.Rows) < 3 || m.Rows[0].Title != "For you" || !strings.Contains(m.Rows[1].Title, "unread") || !strings.Contains(m.Rows[1].Detail, "lot 1 is yours") {
		var got []string
		for _, r := range m.Rows {
			got = append(got, r.Title)
		}
		t.Fatalf("rows %q", got)
	}
}

func TestMarks(t *testing.T) {
	now := time.Now()
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	feed := []feedLine{
		line("1-0", "cmd", "master", "charlie", bus.CmdDirective, at(-50)), // older than the floor
		line("2-0", "cmd", "master", "charlie", bus.CmdDirective, at(-30)), // superseded by 3-0
		line("3-0", "cmd", "master", "charlie", bus.CmdDirective, at(-20)), // unread
		line("4-0", "notify", "dispatch", "", "", at(-15)),                 // read
		line("5-0", "cmd", "coder", "charlie", bus.CmdDirective, at(-10)),  // answered by the person below
		line("6-0", "cmd", "charlie", "coder", bus.CmdDirective, at(-5)),   // the answer
		line("7-0", "cmd", "sentinel", "people", bus.CmdAsk, at(-4)),       // a closed ask
		line("8-0", "cmd", "foureyes", "coder", bus.CmdDirective, at(-3)),  // not for the person
	}
	feed[5].ev.Human = true
	ids := map[string]string{} // test label → stream id
	for _, fl := range feed {
		ids[fl.id] = fl.ev.ID
	}
	u := unreadState{forPerson: map[string]bool{}, read: map[string]bool{ids["4-0"]: true}, floor: at(-40).UnixMilli()}
	for _, n := range []string{"1-0", "2-0", "3-0", "4-0", "5-0", "7-0"} {
		u.forPerson[ids[n]] = true
	}
	asks := map[string]bus.Ask{ids["7-0"]: {ID: ids["7-0"], State: "closed"}}
	got := u.marks(feed, asks)
	want := map[string]mark{"2-0": markSuperseded, "3-0": markUnread, "5-0": markSuperseded, "7-0": markSuperseded}
	for _, fl := range feed {
		if got[fl.ev.ID] != want[fl.id] {
			t.Errorf("%s: mark %v, want %v", fl.id, got[fl.ev.ID], want[fl.id])
		}
	}
	if n := unreadCount(got); n != 1 {
		t.Fatalf("unread count %d", n)
	}
}

// A report notice (report --to the person) is content of its own: neither a
// newer entry from its sender nor the person's later message to that sender
// makes it moot; only opening it reads it (report-notice-unread).
func TestReportNoticeStaysUnread(t *testing.T) {
	now := time.Now()
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	notice := line("notice", "cmd", "master", "charlie", bus.CmdDirective, at(-10))
	notice.ev.Message = reportPrefix("1793628016492-0") + "Activity investigation: found"
	other := line("other", "cmd", "master", "charlie", bus.CmdDirective, at(-8))
	other.ev.Message = reportPrefix("1793628155022-0") + "an unrelated report"
	answer := line("answer", "cmd", "charlie", "master", bus.CmdDirective, at(-9))
	answer.ev.Human = true
	for name, feed := range map[string][]feedLine{
		"alone":              {notice},
		"a newer report":     {notice, other},
		"the person replies": {notice, answer},
	} {
		u := unreadState{forPerson: map[string]bool{}, read: map[string]bool{}, floor: at(-60).UnixMilli()}
		for _, fl := range feed {
			if fl.ev.Kind == "cmd" && !fl.ev.Human {
				u.forPerson[fl.ev.ID] = true
			}
		}
		if got := u.marks(feed, nil)[notice.ev.ID]; got != markUnread {
			t.Errorf("%s: mark %v, want unread", name, got)
		}
		u.read[notice.ev.ID] = true
		if got := u.marks(feed, nil)[notice.ev.ID]; got != markNone {
			t.Errorf("%s, opened: mark %v, want none", name, got)
		}
	}
}

// Activity and For you show a report notice as its report's own first line,
// never the envelope, as the recap does.
func TestReportNoticeRowShowsTheReport(t *testing.T) {
	fl := line("notice", "cmd", "master", "charlie", bus.CmdDirective, time.Now())
	fl.ev.Message = reportPrefix("1793628016492-0") + "Activity investigation: found"
	fl.mark = markUnread
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		row := activityRow(fl, tier, 160).text()
		if !strings.Contains(row, "Activity investigation: found") || strings.Contains(row, "full text") {
			t.Errorf("tier %v: %q", tier, row)
		}
	}
	if items := forYou(snapshot{}, []feedLine{fl}); len(items) != 0 { // no --needs: Activity only (triage-dedupe §3)
		t.Fatalf("For you, a plain report: %+v", items)
	}
	fl.ev.Needs = bus.NeedsRead
	fl.personNotices = []string{fl.ev.ID} // a notice to the person, as the feed marks it (foryou-needs-master)
	items := forYou(snapshot{}, []feedLine{fl})
	if len(items) != 1 || items[0].Rank != rankReport || items[0].Text != "Activity investigation: found" {
		t.Fatalf("For you: %+v", items)
	}
}
