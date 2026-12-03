package bus

import (
	"context"
	"errors"
	"testing"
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
	if task, _ := NextRequest(board, "coder"); task != "retained" {
		t.Errorf("next = %q: an archived body is not offered as next", task)
	}
}
