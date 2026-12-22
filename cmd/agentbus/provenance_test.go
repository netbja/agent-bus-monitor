package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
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
	requestArchive = func(*bus.Bus) bus.EntryArchive {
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
