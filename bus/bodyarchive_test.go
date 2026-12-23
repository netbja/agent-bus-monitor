package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

// body-lost-fix (coder2's report 1796333725836-0): {p}:cmd keeps about a
// day, so a request's body leaves the stream while the history archive still
// holds it. With an archive set, a request the stream lost reads "archived"
// when the archive holds it, "missing" only when neither does, and unknown
// ("") when the archive could not be read, never missing. A body still in
// the stream never asks the archive. Without an archive, missing as before.
func TestRequestAvailabilityAsksTheArchive(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	ids := map[string]string{}
	for _, task := range []string{"kept-in-archive", "gone", "unreadable", "closed"} {
		id, err := b.Request(ctx, task, "master", "coder", "", "body of "+task, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids[task] = id
	}
	if err := b.AcceptRequest(ctx, "closed", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequestAt(ctx, "closed", "coder", "done", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.r.XTrimMaxLen(ctx, StreamKey(b.project, "cmd"), 0).Result(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "retained", "master", "coder", "", "still here", 0); err != nil {
		t.Fatal(err)
	}

	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{"kept-in-archive", "gone", "unreadable"} {
		if a := board[task].Request.Availability; a != "missing" {
			t.Fatalf("%s without an archive: %q, want missing", task, a)
		}
	}

	asked := map[string]int{}
	b.SetEntryArchive(func(_ context.Context, id string) (Event, bool, error) {
		asked[id]++
		switch id {
		case ids["kept-in-archive"], ids["closed"]:
			return Event{ID: id, Kind: "cmd", Message: "body of kept-in-archive"}, true, nil
		case ids["unreadable"]:
			return Event{}, false, errors.New("the archive is larger than one read")
		}
		return Event{}, false, nil
	})
	board, err = b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// a closed request is never asked: the board holds hundreds, and no alert
	// or drift reads a closed request's body
	for task, want := range map[string]string{"kept-in-archive": "archived", "gone": "missing", "unreadable": "", "retained": "retained", "closed": "missing"} {
		if a := board[task].Request.Availability; a != want {
			t.Errorf("%s: %q, want %q", task, a, want)
		}
	}
	if len(asked) != 3 {
		t.Errorf("the archive was asked %v: want the three trimmed ids only", asked)
	}
	// accept reads an archived body, so next offers it (the older first)
	if task, _ := NextRequest(board, "coder"); task != "kept-in-archive" {
		t.Errorf("next = %q: an archived body is ready", task)
	}
}

// archiveOf is an archive holding what the cmd stream holds now.
func archiveOf(t *testing.T, b *Bus) map[string]Event {
	t.Helper()
	msgs, err := b.r.XRange(context.Background(), StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]Event{}
	for _, m := range msgs {
		held[m.ID] = ParseEntry(StreamKey(b.project, "cmd"), m.ID, toStringMap(m.Values))
	}
	b.SetEntryArchive(func(_ context.Context, id string) (Event, bool, error) { e, ok := held[id]; return e, ok, nil })
	return held
}

func trimCmd(t *testing.T, b *Bus) {
	t.Helper()
	if err := b.r.XTrimMaxLen(context.Background(), StreamKey(b.project, "cmd"), 0).Err(); err != nil {
		t.Fatal(err)
	}
}

// body-lost-accept: a request whose body left the stream is accepted from
// the archive, and only from it: not found, redacted or unreadable refuses,
// an unreadable archive as an error to retry, never as the request's state.
func TestAcceptReadsTheArchive(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	for _, task := range []string{"kept", "gone", "secret", "unread", "late"} {
		ttl := time.Duration(0)
		if task == "late" {
			ttl = 20 * time.Millisecond
		}
		if _, err := b.Request(ctx, task, "master", "coder", "", "body of "+task, ttl); err != nil {
			t.Fatal(err)
		}
	}
	held := archiveOf(t, b)
	trimCmd(t, b)
	time.Sleep(30 * time.Millisecond)
	id := func(task string) string { return boardReq(t, b, task).Request.ID }
	delete(held, id("gone"))
	e := held[id("secret")]
	e.Message = health.Redacted
	held[id("secret")] = e
	unread := id("unread")
	b.SetEntryArchive(func(_ context.Context, got string) (Event, bool, error) {
		if got == unread {
			return Event{}, false, errors.New("disk")
		}
		e, ok := held[got]
		return e, ok, nil
	})

	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for task, want := range map[string]string{"kept": "archived", "gone": "missing", "secret": "missing", "unread": "", "late": "expired"} {
		if a := board[task].Request.Availability; a != want {
			t.Errorf("%s: availability %q, want %q", task, a, want)
		}
	}
	for _, task := range []string{"gone", "secret"} {
		if err := b.AcceptRequest(ctx, task, "coder"); !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "request body missing") {
			t.Errorf("%s: %v", task, err)
		}
	}
	if err := b.AcceptRequest(ctx, "late", "coder"); !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "request expired") {
		t.Errorf("late: %v", err)
	}
	if err := b.AcceptRequest(ctx, "unread", "coder"); err == nil || errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "disk") {
		t.Errorf("unread: %v", err)
	}
	if err := b.AcceptRequest(ctx, "kept", "peer"); err == nil || !strings.Contains(err.Error(), "only the target agent") {
		t.Errorf("another agent: %v", err)
	}
	if err := b.AcceptRequest(ctx, "kept", "coder"); err != nil {
		t.Fatalf("kept: %v", err)
	}
	if e := boardReq(t, b, "kept"); e.State != "accepted" || e.Request.AcceptedAt == 0 {
		t.Fatalf("kept: %+v", e)
	}
	for _, task := range []string{"gone", "secret", "unread", "late"} {
		if e := boardReq(t, b, task); e.State != "requested" {
			t.Errorf("%s: refused, yet %s", task, e.State)
		}
	}
}

// The archived id is checked by the script itself: one of another entry
// (the task dropped and sent again in between) accepts nothing.
func TestAcceptComparesTheArchivedID(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.Request(ctx, "t1", "master", "coder", "", "x", 0); err != nil {
		t.Fatal(err)
	}
	trimCmd(t, b)
	err := requestTransition.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), AgentsKey(b.project)},
		"t1", "coder", "accept", "", streamMaxLen, "", "", "0", "", "", "", "", "", "0", "[]", "1-0").Err()
	if err == nil || !strings.Contains(err.Error(), "request body missing") {
		t.Fatalf("another entry's id: %v", err)
	}
}

// request reopen takes an archived body as accept does.
func TestReopenReadsTheArchive(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	l := DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}
	delivered(t, b, "t1", l)
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", "accepted", "coder", OwnerRead{Absent: true}, l); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	archiveOf(t, b)
	trimCmd(t, b)
	if state, err := b.ReopenRequest(ctx, "t1", "master", "step 2 still runs", false); err != nil || state != "accepted" {
		t.Fatalf("reopen: %q %v", state, err)
	}
}

// A pending entry the stream trimmed is delivered whole from the archive,
// drained or subscribed to, then acknowledged; another agent's is skipped;
// one the archive cannot give stays a gap and never blocks the queue.
func TestDeliveryReadsTheArchive(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	stream := StreamKey(b.project, "cmd")
	send := func(to, text string) string {
		id, err := b.Cmd(ctx, "master", to, CmdDirective, "", text)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	b.r.XGroupCreateMkStream(ctx, stream, "dev", "0")
	first, other, gap, last := send("dev", "first"), send("peer", "not yours"), send("dev", "gone"), send("dev", "last")
	req, err := b.Request(ctx, "work", "master", "dev", "", "the work", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "dev", Consumer: "dead", Streams: []string{stream, ">"}, Count: 10}).Err(); err != nil {
		t.Fatal(err)
	}
	held := archiveOf(t, b)
	trimCmd(t, b)
	b.SetEntryArchive(func(_ context.Context, id string) (Event, bool, error) {
		if id == gap {
			return Event{}, false, errors.New("disk")
		}
		e, ok := held[id]
		return e, ok, nil
	})

	if err := b.WatchCmdDelivery(ctx, "dev", "new", "0", func(e Event) (bool, error) {
		if e.ID != first || e.Message != "first" || e.From != "master" || e.Delivery != "uncertain" || !e.Recovered || e.Attempt != 2 {
			t.Errorf("subscribe: %+v", e)
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	var got []string
	n, err := b.DrainCmd(ctx, "dev", "new", DefaultHorizon, func(e Event) error {
		got = append(got, e.ID+" "+e.Delivery+" "+e.Message+" "+e.Task)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{gap + " missing  ", last + " uncertain last ", req + " uncertain the work work"}
	if n != 3 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("drain (%s is peer's): %d %q, want %q", other, n, got, want)
	}
	if p, err := b.r.XPending(ctx, stream, "dev").Result(); err != nil || p.Count != 0 {
		t.Fatalf("pending %+v %v", p, err)
	}
	if r := boardReq(t, b, "work").Request; r.Delivery != "output_written" {
		t.Errorf("the request's delivery: %q", r.Delivery)
	}
}
