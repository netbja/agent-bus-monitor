package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The entry a Coordination v1 publisher records for a fresh request. If this
// mapping stops holding, the follow-up view has silently gone blind.
func requestedEntry() bus.BoardEntry {
	return bus.BoardEntry{
		Owner: "foureyes", State: "requested", Updated: 1758142000,
		Request: &bus.RequestInfo{
			ID: "1758141663000-0", Thread: "1758141663000-0",
			From: "helper", Target: "foureyes",
			CreatedAt: 1758141663000, ExpiresAt: 0,
			Delivery: "queued", Availability: "retained",
		},
	}
}

func TestBoardRequestsMapsEveryContractField(t *testing.T) {
	got := boardRequests(map[string]bus.BoardEntry{"task-20": requestedEntry()})
	if len(got) != 1 {
		t.Fatalf("read %d requests, want 1", len(got))
	}
	r := got[0]
	if !r.Tracked {
		t.Error("an entry carrying a request must read as tracked")
	}
	for name, ok := range map[string]bool{
		"task":         r.Task == "task-20",
		"target":       r.Target == "foureyes",
		"from":         r.From == "helper",
		"state":        r.State == "requested",
		"thread":       r.Thread == "1758141663000-0",
		"id":           r.ID == "1758141663000-0",
		"delivery":     r.Delivery == "queued",
		"availability": r.Availability == "retained",
		"created":      r.Created.Equal(time.UnixMilli(1758141663000)),
	} {
		if !ok {
			t.Errorf("field %s did not survive the mapping: %+v", name, r)
		}
	}
	// expires_at 0 means "no deadline", not "1970".
	if !r.Expires.IsZero() {
		t.Errorf("expires_at 0 must stay the zero time, got %v", r.Expires)
	}
}

// Availability is derived by the typed reader at read time. busmon must render
// what it says and, when it says nothing, admit the gap rather than assume.
func TestAvailabilityIsRenderedFromTheTypedReader(t *testing.T) {
	now := time.Now()
	e := requestedEntry()
	e.Request.Availability = "missing"
	block := requestBlock(boardRequests(map[string]bus.BoardEntry{"task-20": e})[0], now)
	if !strings.Contains(plainOf(block), "cause unknown") {
		t.Errorf("a missing body must name no cause:\n%s", plainOf(block))
	}
	if strings.Contains(plainOf(block), "trimmed") || strings.Contains(plainOf(block), "aged out") {
		t.Errorf("a missing body must not be blamed on trimming:\n%s", plainOf(block))
	}
	e.Request.Availability = ""
	block = requestBlock(boardRequests(map[string]bus.BoardEntry{"task-20": e})[0], now)
	if !strings.Contains(plainOf(block), "availability unknown") {
		t.Errorf("an underived availability must read as unknown:\n%s", plainOf(block))
	}
}

// The heart of the whole view: bytes written towards a subscriber are not a
// receipt, and never an acceptance.
func TestDeliveryWordsNeverClaimReceiptOrAcceptance(t *testing.T) {
	for _, d := range []string{"queued", "output_written", "uncertain", "expired", "missing", ""} {
		w := strings.ToLower(deliveryWords(d))
		for _, forbidden := range []string{"accepted", "acknowledged", "received", "read by"} {
			if strings.Contains(w, forbidden) {
				t.Errorf("deliveryWords(%q) = %q, must not claim %q", d, w, forbidden)
			}
		}
	}
	if w := deliveryWords("output_written"); !strings.Contains(w, "not proof it was read") {
		t.Errorf("output_written must carry its caveat, got %q", w)
	}
}

// A request with no deadline gets no deadline. Ever.
func TestDeadlineWordsInventNothing(t *testing.T) {
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, time.UTC)
	none, _ := deadlineWords(request{}, now)
	if !strings.Contains(none, "no deadline") {
		t.Errorf("a request without expires_at must say it has no deadline, got %q", none)
	}
	soon, _ := deadlineWords(request{Expires: now.Add(18 * time.Minute)}, now)
	if !strings.Contains(soon, "18m") {
		t.Errorf("a live deadline should count down, got %q", soon)
	}
	late, tone := deadlineWords(request{Expires: now.Add(-5 * time.Minute)}, now)
	if !strings.Contains(late, "passed") || tone != "red" {
		t.Errorf("a passed deadline should say so loudly, got %q/%q", late, tone)
	}
}

// "missing" is about the body, never about the work.
func TestAvailabilityMissingNeverReadsAsDone(t *testing.T) {
	w := availabilityWords("missing")
	if !strings.Contains(w, "never means done") {
		t.Errorf("availability missing must refuse the done reading, got %q", w)
	}
	if availabilityWords("") != "availability unknown" {
		t.Errorf("an underived availability must read as unknown, got %q", availabilityWords(""))
	}
}

func TestNextActionStatesRecordedFactsOnly(t *testing.T) {
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		r    request
		want string
	}{
		{"requested", request{State: "requested", Target: "foureyes"}, "no acceptance recorded"},
		{"accepted", request{State: "accepted", Target: "coder", Accepted: now.Add(-8 * time.Minute)}, "accepted 8m ago"},
		{"blocked", request{State: "blocked", Target: "coder", BlockedReason: "waiting on an API key"}, "waiting on an API key"},
		{"done", request{State: "done", Responded: now.Add(-time.Hour), ResponseID: "9-0"}, "answered 1h ago"},
		// board-drift §3.3: closed by its branch's merge, with no reply.
		{"closed on merge", request{State: "done", Responded: now.Add(-2 * time.Hour), MergedHead: "1234567890abcdef1234567890abcdef12345678", MergedBase: "dev"},
			"closed on merge 1234567 into dev 2h ago"},
	}
	for _, tc := range cases {
		got, _ := nextAction(tc.r, now)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: nextAction = %q, want it to contain %q", tc.name, got, tc.want)
		}
	}
	// A state with no recorded time must admit that rather than fill in a plausible one.
	got, _ := nextAction(request{State: "accepted", Target: "coder"}, now)
	if !strings.Contains(got, "no acceptance time was recorded") {
		t.Errorf("a missing acceptance time must be reported, got %q", got)
	}
}

// Blocked work first, then what has no acceptance recorded, oldest first — the order the
// operator has to act in.
func TestRequestsSortByWhatNeedsAttention(t *testing.T) {
	now := time.Now()
	raw := map[string]bus.BoardEntry{
		"a-done":      {Owner: "x", State: "done", Updated: 1},
		"b-accepted":  {Owner: "x", State: "accepted", Updated: 2},
		"c-requested": {Owner: "x", State: "requested", Updated: 3},
		"d-blocked":   {Owner: "x", State: "blocked", Updated: 4},
	}
	got := boardRequests(raw)
	var order []string
	for _, r := range got {
		order = append(order, r.State)
	}
	want := []string{"blocked", "requested", "accepted", "done"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v (now=%v)", order, want, now)
		}
	}
}

// A directive that has been answered is not waiting; one that has not is —
// and the claim is only ever about the retained history.
func TestOpenThreadsExcludeAnsweredExchanges(t *testing.T) {
	cmds := []bus.Event{
		{ID: "100-0", Kind: "cmd", Type: bus.CmdDirective, From: "helper", Target: "coder", Message: "rebase"},
		{ID: "150-0", Kind: "cmd", Type: bus.CmdReply, Ref: "100-0", From: "coder", Target: "helper", Message: "done"},
		{ID: "200-0", Kind: "cmd", Type: bus.CmdChallenge, From: "foureyes", Target: "coder", Message: "explain this diff"},
	}
	got := openThreads(cmds, nil)
	if len(got) != 1 {
		t.Fatalf("got %d open threads, want only the unanswered challenge: %+v", len(got), got)
	}
	if got[0].ID != "200-0" {
		t.Errorf("open thread = %q, want the unanswered 200-0", got[0].ID)
	}
}

func TestSupersededIsNotWaiting(t *testing.T) {
	r := request{State: "superseded", Tracked: true}
	if r.waiting() {
		t.Fatal("a superseded request counts as waiting")
	}
}

func TestRecentThreadsDropsThreadsOlderThanTheHorizon(t *testing.T) {
	now := time.Now()
	in := []openThread{{ID: "old", At: now.Add(-92 * 24 * time.Hour)}, {ID: "edge", At: now.Add(-25 * time.Hour)}, {ID: "new", At: now.Add(-time.Hour)}}
	got := recentThreads(in, now.Add(-bus.DefaultHorizon))
	if len(got) != 1 || got[0].ID != "new" || len(in) != 3 || in[0].ID != "old" {
		t.Fatalf("recent = %+v, input %+v", got, in)
	}
}

// status-summary §4.3: a request its sender sent on its own initiative says
// so, with its reason; one from an entry or the plan does not.
func TestRequestBlockOwn(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	e := bus.BoardEntry{Owner: "coder", State: "requested", Updated: now.Unix(),
		Request: &bus.RequestInfo{ID: "1-0", From: "master", Target: "coder", Provenance: "own", Reason: "flaky test"}}
	if got := linesText(requestBlock(boardRequests(map[string]bus.BoardEntry{"t": e})[0], now)); !strings.Contains(got, "own: flaky test") {
		t.Fatalf("own:\n%s", got)
	}
	e.Request.Provenance, e.Request.Reason = "ref:1-0", "stale" // a reason is shown only for own
	if got := linesText(requestBlock(boardRequests(map[string]bus.BoardEntry{"t": e})[0], now)); strings.Contains(got, "own:") {
		t.Fatalf("ref shown as own:\n%s", got)
	}
}

// The Requests list row carries own: <reason> in its note.
func TestRequestRowOwn(t *testing.T) {
	pinLocal(t)
	now := shellNow
	own := inHandReq("fix-flake", "coder", 10*time.Minute)
	own.Own = "flaky test"
	plain := inHandReq("parser", "docs", 5*time.Minute) // another target: its own row
	found, others := false, 0
	for _, it := range requestRows(requestGroups(reqInput{now: now, self: "charlie", reqs: []request{own, plain}}), reqOpen{}, now, 140) {
		text := it.Line.text()
		if strings.Contains(text, "fix-flake") && strings.Contains(text, "own: flaky test") {
			found = true
		}
		if strings.Contains(text, "parser") && strings.Contains(text, "own:") {
			others++
		}
	}
	if !found || others != 0 {
		t.Fatalf("found=%v others=%d", found, others)
	}
}

// body-lost-fix: a body the stream trimmed but the history archive holds is
// shown plainly as archived, with no alert; "body lost" stays for missing.
func TestArchivedBodyIsNoAlert(t *testing.T) {
	if w := availabilityWords("archived"); w != "body archived" {
		t.Errorf("archived reads %q, want body archived", w)
	}
	board := boardAlertFixture()
	board["lost"].Request.Availability = "archived"
	for _, it := range boardViewOf(board, boardNow, 120, boardDefaults).items {
		if text := it.Line.text(); it.Key == "lost" && (strings.Contains(text, GlyphWarn) || strings.Contains(text, "body lost")) {
			t.Errorf("an archived body alerts: %q", text)
		}
	}
	if s, _ := boardAlert(request{Tracked: true, State: "requested", Availability: "archived"}, boardNow, boardDefaults); s != "" {
		t.Errorf("boardAlert %q for an archived body", s)
	}
}
