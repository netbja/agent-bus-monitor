package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// views-redesign §3: two settings say when a tracked request is late,
// board.no_accept_after (30 minutes) and board.no_reply_after (2 hours), 0
// off; in Shift+C's Display group, applied at once.
func TestBoardAlertSettings(t *testing.T) {
	got := loadBusmonSettings(settingsDir(t, "", "", nil), settingsFlags{})
	if got.NoAcceptAfter != 30*time.Minute || got.NoReplyAfter != 2*time.Hour {
		t.Fatalf("defaults: %v %v", got.NoAcceptAfter, got.NoReplyAfter)
	}
	got = loadBusmonSettings(settingsDir(t, "[board]\nno_accept_after = \"0\"\nno_reply_after = \"45m\"\n", "", nil), settingsFlags{})
	if got.NoAcceptAfter != 0 || got.NoReplyAfter != 45*time.Minute {
		t.Fatalf("file: %v %v", got.NoAcceptAfter, got.NoReplyAfter)
	}
	for _, name := range []string{"board.no_accept_after", "board.no_reply_after"} {
		k, ok := config.Lookup(name)
		if !ok || k.Group() != config.GroupDisplay || k.Kind != config.Duration || !strings.Contains(k.ReadBy, "busmon") {
			t.Fatalf("%s: %+v", name, k)
		}
		if settingLabels[name] == "" || settingHelps[name] == "" {
			t.Fatalf("%s: no label or help on the page", name)
		}
	}
	m := &Model{cfg: shellConfig{getenv: settingsDir(t, "[board]\nno_accept_after = \"10m\"\nno_reply_after = \"1h\"\n", "", nil)}}
	if w := m.applySettings("board.no_accept_after"); w != "applied and saved" || m.cfg.settings.NoAcceptAfter != 10*time.Minute {
		t.Fatalf("no_accept_after: %q %v", w, m.cfg.settings.NoAcceptAfter)
	}
	if w := m.applySettings("board.no_reply_after"); w != "applied and saved" || m.cfg.settings.NoReplyAfter != time.Hour {
		t.Fatalf("no_reply_after: %q %v", w, m.cfg.settings.NoReplyAfter)
	}
}

// boardAlertFixture: one late acceptance (40m, sent before the reply's
// accept), one late reply (accepted 3h ago), one lost body, one on time, one
// plain board task, one done.
func boardAlertFixture() map[string]bus.BoardEntry {
	ms := func(d time.Duration) int64 { return boardNow.Add(-d).UnixMilli() }
	at := func(d time.Duration) int64 { return boardNow.Add(-d).Unix() }
	return map[string]bus.BoardEntry{
		"late-accept": {Owner: "coder", State: "requested", Updated: at(40 * time.Minute),
			Request: &bus.RequestInfo{ID: "1-0", From: "master", Target: "coder", CreatedAt: ms(40 * time.Minute)}},
		"late-reply": {Owner: "coder2", State: "accepted", Updated: at(time.Minute),
			Request: &bus.RequestInfo{ID: "2-0", From: "master", Target: "coder2", CreatedAt: ms(4 * time.Hour), AcceptedAt: ms(3 * time.Hour)}},
		"lost": {Owner: "docs", State: "requested", Updated: at(2 * time.Minute),
			Request: &bus.RequestInfo{ID: "3-0", From: "master", Target: "docs", CreatedAt: ms(2 * time.Minute), Availability: "missing"}},
		"on-time": {Owner: "coder", State: "accepted", Updated: at(5 * time.Minute),
			Request: &bus.RequestInfo{ID: "4-0", From: "master", Target: "coder", CreatedAt: ms(20 * time.Minute), AcceptedAt: ms(10 * time.Minute)}},
		"plain":    {Owner: "architect", State: "working", Updated: at(3 * time.Minute)},
		"finished": {Owner: "coder", State: "done", Updated: at(time.Minute)},
	}
}

var boardDefaults = boardOpts{noAccept: 30 * time.Minute, noReply: 2 * time.Hour}

// alertsOf is each tracked request's alert on board m, as Now's note column
// and state word read it (busmon-three-tabs §9: the Board's ALERT column).
func alertsOf(m map[string]bus.BoardEntry, o boardOpts) map[string]string {
	out := map[string]string{}
	for _, r := range boardRequests(m) {
		if a, _ := boardAlert(r, boardNow, o); a != "" {
			out[r.Task] = a
		}
	}
	return out
}

// views-redesign §3, board-drift §7: each alert names what it measures from;
// a setting at 0 is off, a lost body is said at once, always.
func TestBoardAlerts(t *testing.T) {
	got := alertsOf(boardAlertFixture(), boardDefaults)
	want := map[string]string{"late-reply": "no reply 3h since accept", "late-accept": "no acceptance 40m since request", "lost": "body lost (request 2m)"}
	if len(got) != len(want) {
		t.Fatalf("alerts %q, want %q", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %q, want %q", k, got[k], w)
		}
	}
	if got := alertsOf(boardAlertFixture(), boardOpts{}); len(got) != 1 || got["lost"] == "" {
		t.Fatalf("settings off: %q", got)
	}
}

// A closed request has no alert, its body lost or not.
func TestBoardClosedRequestNoAlert(t *testing.T) {
	ms := boardNow.Add(-time.Hour).UnixMilli()
	m := map[string]bus.BoardEntry{
		"lost-done":  {Owner: "coder", State: "done", Updated: boardNow.Unix(), Request: &bus.RequestInfo{ID: "1-0", Target: "coder", CreatedAt: ms, Availability: "missing", ClosedUnaccepted: "body missing"}},
		"superseded": {Owner: "coder", State: "superseded", Updated: boardNow.Unix(), Request: &bus.RequestInfo{ID: "2-0", Target: "coder", CreatedAt: ms, Availability: "missing"}},
	}
	if got := alertsOf(m, boardOpts{noAccept: time.Minute, noReply: time.Minute}); len(got) != 0 {
		t.Fatalf("a closed request alerts: %q", got)
	}
}

// No reply is measured only while accepted: in review a request waits on its
// reviewers, blocked on someone else.
func TestBoardNoReplyOnlyWhenAccepted(t *testing.T) {
	ms := func(d time.Duration) int64 { return boardNow.Add(-d).UnixMilli() }
	for _, state := range []string{"review", "blocked"} {
		m := map[string]bus.BoardEntry{"t": {Owner: "coder", State: state, Updated: boardNow.Add(-time.Minute).Unix(),
			Request: &bus.RequestInfo{ID: "2-0", From: "master", Target: "coder", CreatedAt: ms(4 * time.Hour), AcceptedAt: ms(3 * time.Hour)}}}
		if got := alertsOf(m, boardDefaults); len(got) != 0 {
			t.Errorf("%s: %q", state, got)
		}
	}
}

// board-drift §7: the task detail lists the request's times, each from its
// own field; the board's own time is Changed.
func TestTaskDetailRequestTimes(t *testing.T) {
	ms := func(d time.Duration) int64 { return boardNow.Add(-d).UnixMilli() }
	e := bus.BoardEntry{Owner: "coder", State: "review", Updated: boardNow.Add(-20 * time.Minute).Unix(),
		Request: &bus.RequestInfo{ID: "2-0", From: "master", Target: "coder", CreatedAt: ms(4 * time.Hour), AcceptedAt: ms(3 * time.Hour)}}
	_, lines, _ := taskDetail(e, "t", boardNow)
	got := plainLines(lines)
	for _, want := range []string{"Changed", "20m ago", "Requested", "4h ago", "Accepted", "3h ago", "In review", "since 20m ago"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Responded") || strings.Contains(got, "Updated") {
		t.Fatalf("a time the request has not, or the old word:\n%s", got)
	}
	e.State, e.Request.RespondedAt = "done", ms(5*time.Minute)
	if _, lines, _ = taskDetail(e, "t", boardNow); !strings.Contains(plainLines(lines), "Responded") || strings.Contains(plainLines(lines), "In review") {
		t.Fatalf("done:\n%s", plainLines(lines))
	}
}

// board-drift §7 with step 3: no reply counts from the newer of the accept
// and the last report on the request (report --task), and says which; an
// older report changes nothing. The task detail lists Reported.
func TestBoardNoReplySinceReport(t *testing.T) {
	ms := func(d time.Duration) int64 { return boardNow.Add(-d).UnixMilli() }
	entry := func(reported int64) map[string]bus.BoardEntry {
		return map[string]bus.BoardEntry{"t": {Owner: "coder", State: "accepted", Updated: boardNow.Add(-5 * time.Hour).Unix(),
			Request: &bus.RequestInfo{ID: "2-0", From: "master", Target: "coder", CreatedAt: ms(6 * time.Hour), AcceptedAt: ms(5 * time.Hour), ReportedAt: reported, ReportID: "9-0"}}}
	}
	for _, c := range []struct {
		name     string
		reported int64
		want     string // "" no alert
	}{
		{"a report 3h ago", ms(3 * time.Hour), "no reply 3h since report"},
		{"a report 20m ago", ms(20 * time.Minute), ""}, // under the 2h default
		{"no report", 0, "no reply 5h since accept"},
		{"a report before the accept", ms(5*time.Hour + time.Minute), "no reply 5h since accept"},
	} {
		if got := alertsOf(entry(c.reported), boardDefaults)["t"]; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	e := entry(ms(40 * time.Minute))["t"]
	if _, lines, _ := taskDetail(e, "t", boardNow); !strings.Contains(plainLines(lines), "Reported") || !strings.Contains(plainLines(lines), "40m ago") {
		t.Fatalf("no Reported time:\n%s", plainLines(lines))
	}
}
