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

// Entry finds an entry in a history archive by its id, and only a cmd one;
// no archive reads nothing.
func TestEntry(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Add(-48 * time.Hour)
	id := idAt(at, 0)
	writeDay(t, dir, at, []history.Entry{
		{Stream: "report", ID: id, F: map[string]string{"agent": "coder", "message": "x"}},
		{Stream: "cmd", ID: id, F: map[string]string{"from": "charlie", "target": "master", "type": "directive", "command": "q?", "typed": "yes", "intent": "question"}},
	})
	e, ok, err := Entry("demo", dir)(context.Background(), id)
	if err != nil || !ok || e.Intent != bus.IntentQuestion || e.Kind != "cmd" {
		t.Fatalf("%+v %v %v", e, ok, err)
	}
	if _, ok, err := Entry("demo", dir)(context.Background(), "1-0"); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	if _, ok, err := Entry("demo", "")(context.Background(), id); ok || err != nil {
		t.Fatalf("no archive: %v %v", ok, err)
	}
}

// Memo asks the archive once per id for a definite answer, found or not, and
// asks again after an error: a failed read is never remembered.
func TestMemo(t *testing.T) {
	calls := map[string]int{}
	fail := true
	m := Memo(func(_ context.Context, id string) (bus.Event, bool, error) {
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
	dir := t.TempDir()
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
	evs, err := Thread("demo", dir, root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].ID != root || evs[0].Message != "build it" || evs[1].ID != reply || evs[1].Ref != root {
		t.Fatalf("thread %+v", evs)
	}
	// a custom ref (not a stream id, a challenge's): its entries, read back from now
	evs, err = Thread("demo", dir, "chal-x", time.Now())
	if err != nil || len(evs) != 1 || evs[0].ID != other {
		t.Fatalf("custom ref: %+v %v", evs, err)
	}
	if evs, err := Thread("demo", dir, "nobody", time.Now()); err != nil || len(evs) != 0 {
		t.Fatalf("unknown ref: %+v %v", evs, err)
	}
	if evs, err := Thread("demo", "", root, time.Now()); err != nil || evs != nil {
		t.Fatalf("no archive: %+v %v", evs, err)
	}
}
