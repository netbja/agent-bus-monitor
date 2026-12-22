package busarchive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

func idAt(at time.Time, seq int) string {
	return strconv.FormatInt(at.UnixMilli(), 10) + "-" + strconv.Itoa(seq)
}

// writeDay writes es as the archive's day file of at.
func writeDay(t *testing.T, dir string, at time.Time, es []history.Entry) {
	t.Helper()
	var day bytes.Buffer
	for _, e := range es {
		line, _ := json.Marshal(e)
		day.Write(append(line, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, at.UTC().Format("2006-01-02")+".jsonl"), day.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

const projectID = "0123456789abcdef0123456789abcdef"

// opened opens the archive id names under root.
func opened(root, id string) Opener {
	return func(ctx context.Context) (history.Archive, error) {
		return history.Open(ctx, root, func(context.Context) (string, error) { return id, nil })
	}
}

var none = opened("", projectID)

// project-lifecycle §2.4: an archive that is not ready is an error, never
// "not found", so Memo asks again once it is.
func TestAnArchiveNotReadyIsNotRemembered(t *testing.T) {
	root := t.TempDir()
	at := time.Now().Add(-48 * time.Hour)
	id := idAt(at, 0)
	named := ""
	m := Memo(func(context.Context) (string, error) { return named, nil },
		Entry("demo", func(ctx context.Context) (history.Archive, error) { return opened(root, named)(ctx) }))
	if _, ok, err := m(context.Background(), id); ok || !errors.Is(err, history.ErrNotReady) {
		t.Fatalf("not ready: %v %v", ok, err)
	}
	if _, err := Thread(context.Background(), "demo", opened(root, ""), id, time.Now()); !errors.Is(err, history.ErrNotReady) {
		t.Fatalf("a thread, not ready: %v", err)
	}
	named = projectID
	os.Mkdir(filepath.Join(root, projectID), 0o700)
	writeDay(t, filepath.Join(root, projectID), at, []history.Entry{{Stream: "cmd", ID: id, F: map[string]string{"command": "x"}}})
	if e, ok, err := m(context.Background(), id); !ok || err != nil || e.ID != id {
		t.Fatalf("once ready: %+v %v %v", e, ok, err)
	}
}

// Entry finds an entry in a history archive by its id, and only a cmd one;
// no archive reads nothing.
func TestEntry(t *testing.T) {
	archives := t.TempDir()
	dir := filepath.Join(archives, projectID)
	os.Mkdir(dir, 0o700)
	at := time.Now().Add(-48 * time.Hour)
	id := idAt(at, 0)
	writeDay(t, dir, at, []history.Entry{
		{Stream: "report", ID: id, F: map[string]string{"agent": "coder", "message": "x"}},
		{Stream: "cmd", ID: id, F: map[string]string{"from": "charlie", "target": "master", "type": "directive", "command": "q?", "typed": "yes", "intent": "question"}},
	})
	e, ok, err := Entry("demo", opened(archives, projectID))(context.Background(), id)
	if err != nil || !ok || e.Intent != bus.IntentQuestion || e.Kind != "cmd" {
		t.Fatalf("%+v %v %v", e, ok, err)
	}
	if _, ok, err := Entry("demo", opened(archives, projectID))(context.Background(), "1-0"); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	if _, ok, err := Entry("demo", none)(context.Background(), id); ok || err != nil {
		t.Fatalf("no archive: %v %v", ok, err)
	}
}

// one is a project that stays the same.
func one(context.Context) (string, error) { return projectID, nil }

// SEC-01: what Memo remembers is one project's. busmon left open while its
// project is deleted and made again asks the new one's archive, and one whose
// project it cannot name answers nothing.
func TestMemoForgetsAnotherProject(t *testing.T) {
	now, asked := projectID, 0
	var idErr error
	m := Memo(func(context.Context) (string, error) { return now, idErr }, func(_ context.Context, id string) (bus.Event, bool, error) {
		asked++
		return bus.Event{ID: id, Message: now}, now == projectID, nil
	})
	ctx := context.Background()
	for range 2 {
		if e, ok, err := m(ctx, "1-0"); !ok || err != nil || e.Message != projectID {
			t.Fatalf("its own: %+v %v %v", e, ok, err)
		}
	}
	idErr = errors.New("the broker is down")
	if e, ok, err := m(ctx, "1-0"); ok || !errors.Is(err, idErr) || e.Message != "" {
		t.Fatalf("no project named: %+v %v %v", e, ok, err)
	}
	now, idErr = "fedcba9876543210fedcba9876543210", nil
	for range 2 {
		if e, ok, err := m(ctx, "1-0"); ok || err != nil || e.Message == projectID {
			t.Fatalf("the new project was given the deleted one's: %+v %v %v", e, ok, err)
		}
	}
	if asked != 2 {
		t.Fatalf("the archive was asked %d times, want once a project", asked)
	}
}

// A project replaced while the archive was read: the answer is not kept for
// the new one.
func TestMemoKeepsNoAnswerReadAcrossAReplacement(t *testing.T) {
	now := projectID
	var during func()
	m := Memo(func(context.Context) (string, error) { return now, nil }, func(_ context.Context, id string) (bus.Event, bool, error) {
		e := bus.Event{ID: id, Message: now}
		if during != nil {
			during()
		}
		return e, true, nil
	})
	ctx := context.Background()
	during = func() { // meanwhile the project is another one, and busmon asked of it
		during, now = nil, "fedcba9876543210fedcba9876543210"
		if _, _, err := m(ctx, "2-0"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := m(ctx, "1-0"); err != nil {
		t.Fatal(err)
	}
	if e, _, err := m(ctx, "1-0"); err != nil || e.Message != now {
		t.Fatalf("the new project was given %+v %v", e, err)
	}
}

// Memo asks the archive once per id for a definite answer, found or not, and
// asks again after an error: a failed read is never remembered.
func TestMemo(t *testing.T) {
	calls := map[string]int{}
	fail := true
	m := Memo(one, func(_ context.Context, id string) (bus.Event, bool, error) {
		calls[id]++
		switch id {
		case "1-0":
			return bus.Event{ID: id}, true, nil
		case "3-0":
			if fail {
				return bus.Event{}, false, errors.New("unreadable")
			}
			return bus.Event{ID: id}, true, nil
		}
		return bus.Event{}, false, nil
	})
	ctx := context.Background()
	for range 3 {
		if e, ok, err := m(ctx, "1-0"); !ok || err != nil || e.ID != "1-0" {
			t.Fatalf("found: %+v %v %v", e, ok, err)
		}
		if _, ok, err := m(ctx, "2-0"); ok || err != nil {
			t.Fatalf("absent: %v %v", ok, err)
		}
	}
	if _, _, err := m(ctx, "3-0"); err == nil {
		t.Fatal("the error was not returned")
	}
	fail = false
	if _, ok, err := m(ctx, "3-0"); !ok || err != nil {
		t.Fatalf("after the error: %v %v", ok, err)
	}
	if calls["1-0"] != 1 || calls["2-0"] != 1 || calls["3-0"] != 2 {
		t.Fatalf("calls %v, want 1, 1 and 2", calls)
	}
}

// Thread reads a thread's cmd entries from the archive: its root, by id,
// and every entry whose ref is the thread, across days, oldest first; not
// another thread's, nor another stream's.
func TestThread(t *testing.T) {
	archives := t.TempDir()
	dir := filepath.Join(archives, projectID)
	os.Mkdir(dir, 0o700)
	day1 := time.Now().Add(-50 * time.Hour)
	day2 := time.Now().Add(-26 * time.Hour)
	root, reply, other := idAt(day1, 0), idAt(day2, 0), idAt(day2, 1)
	writeDay(t, dir, day1, []history.Entry{
		{Stream: "cmd", ID: root, F: map[string]string{"from": "master", "target": "coder", "type": "request", "command": "build it"}},
		{Stream: "report", ID: idAt(day1, 1), F: map[string]string{"agent": "coder", "message": "x", "ref": root}},
	})
	writeDay(t, dir, day2, []history.Entry{
		{Stream: "cmd", ID: other, F: map[string]string{"from": "master", "target": "coder", "type": "directive", "command": "other", "ref": "chal-x"}},
		{Stream: "cmd", ID: reply, F: map[string]string{"from": "coder", "target": "master", "type": "reply", "command": "done", "ref": root}},
	})
	evs, err := Thread(context.Background(), "demo", opened(archives, projectID), root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].ID != root || evs[0].Message != "build it" || evs[1].ID != reply || evs[1].Ref != root {
		t.Fatalf("thread %+v", evs)
	}
	// a custom ref (not a stream id, a challenge's): its entries, read back from now
	evs, err = Thread(context.Background(), "demo", opened(archives, projectID), "chal-x", time.Now())
	if err != nil || len(evs) != 1 || evs[0].ID != other {
		t.Fatalf("custom ref: %+v %v", evs, err)
	}
	if evs, err := Thread(context.Background(), "demo", opened(archives, projectID), "nobody", time.Now()); err != nil || len(evs) != 0 {
		t.Fatalf("unknown ref: %+v %v", evs, err)
	}
	if evs, err := Thread(context.Background(), "demo", none, root, time.Now()); err != nil || evs != nil {
		t.Fatalf("no archive: %+v %v", evs, err)
	}
}
