package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// request send names exactly one source (status-summary §4.3): none, or
// two, is the usage line; --ref to a question is refused and to the
// person's directive passes; --own is recorded and shown.
func TestRequestSendProvenance(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.BoardKey(b.Project())) })
	for _, args := range [][]string{
		{"send", "t0", "coder", "body"},
		{"send", "t0", "coder", "--own", "x", "--plan", "p", "body"},
		{"send", "t0", "coder", "--own", "x"},
	} {
		if err := runRequest(ctx, b, "master", args, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "usage: request send <task> <target> (--ref <id> | --plan <task> | --own") {
			t.Errorf("%q: %v", args, err)
		}
	}
	q, err := b.TypedCmdIntent(ctx, "charlie", "master", "is it done?", bus.IntentQuestion, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := runRequest(ctx, b, "master", []string{"send", "t1", "coder", "--ref", q, "go"}, io.Discard); err == nil || !strings.Contains(err.Error(), "is a question from the person") {
		t.Fatalf("--ref to a question: %v", err)
	}
	d, err := b.TypedCmd(ctx, "charlie", "master", "build it")
	if err != nil {
		t.Fatal(err)
	}
	if err := runRequest(ctx, b, "master", []string{"send", "t1", "coder", "--ref", d, "go"}, io.Discard); err != nil {
		t.Fatalf("--ref to a directive: %v", err)
	}
	if err := runRequest(ctx, b, "master", []string{"send", "t2", "coder", "--own", "flaky test", "fix it"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p := board["t1"].Request.Provenance; p != "ref:"+d {
		t.Fatalf("t1: %q", p)
	}
	if q := board["t2"].Request; q.Provenance != "own" || q.Reason != "flaky test" {
		t.Fatalf("t2: %+v", q)
	}
}

// request send reads the archive for an entry the stream no longer holds:
// an archived question is refused, an archived directive passes.
func TestRequestSendRefArchive(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.BoardKey(b.Project())) })
	orig := requestArchive
	t.Cleanup(func() { requestArchive = orig })
	requestArchive = func(string) bus.EntryArchive {
		return func(_ context.Context, id string) (bus.Event, bool, error) {
			switch id {
			case "5-0":
				return bus.Event{ID: id, Kind: "cmd", Type: "directive", Typed: true, Intent: bus.IntentQuestion}, true, nil
			case "6-0":
				return bus.Event{ID: id, Kind: "cmd", Type: "directive", Typed: true}, true, nil
			}
			return bus.Event{}, false, nil
		}
	}
	if err := runRequest(ctx, b, "master", []string{"send", "a1", "coder", "--ref", "5-0", "go"}, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "5-0 is a question") {
		t.Fatalf("archived question: %v", err)
	}
	if err := runRequest(ctx, b, "master", []string{"send", "a2", "coder", "--ref", "6-0", "go"}, io.Discard); err != nil {
		t.Fatalf("archived directive: %v", err)
	}
}

// archivedEntry finds an entry in a history archive by its id, and only a
// cmd one; no archive reads nothing.
func TestArchivedEntry(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Add(-48 * time.Hour)
	id := strconv.FormatInt(at.UnixMilli(), 10) + "-0"
	var day bytes.Buffer
	for _, e := range []history.Entry{
		{Stream: "report", ID: id, F: map[string]string{"agent": "coder", "message": "x"}},
		{Stream: "cmd", ID: id, F: map[string]string{"from": "charlie", "target": "master", "type": "directive", "command": "q?", "typed": "yes", "intent": "question"}},
	} {
		line, _ := json.Marshal(e)
		day.Write(append(line, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, at.UTC().Format("2006-01-02")+".jsonl"), day.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, err := archivedEntry("demo", dir)(context.Background(), id)
	if err != nil || !ok || e.Intent != bus.IntentQuestion || e.Kind != "cmd" {
		t.Fatalf("%+v %v %v", e, ok, err)
	}
	if _, ok, err := archivedEntry("demo", dir)(context.Background(), "1-0"); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	if _, ok, err := archivedEntry("demo", "")(context.Background(), id); ok || err != nil {
		t.Fatalf("no archive: %v %v", ok, err)
	}
}
