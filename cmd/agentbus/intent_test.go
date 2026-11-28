package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// status-summary §4.3: a question and a note the person sends reach
// subscribe --drain --json with their intent (a note with wake=no, still
// delivered), typed, and the context; a plain directive has no intent.
func TestDrainCarriesIntent(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.ReceiverKey(b.Project(), "dev")) })
	q, err := b.TypedCmdIntent(ctx, "charlie", "dev", "is #841 done?", bus.IntentQuestion, "pr:841")
	if err != nil {
		t.Fatal(err)
	}
	n, err := b.TypedCmdIntent(ctx, "charlie", "dev", "back at 3", bus.IntentNote, "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := b.TypedCmd(ctx, "charlie", "dev", "merge it")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if code := runDrain(ctx, b, "dev", "host-1", &buf, false); code != 0 {
		t.Fatalf("drain exit %d: %s", code, buf.String())
	}
	got := map[string]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		got[m["id"].(string)] = m
	}
	if m := got[q]; m["intent"] != "question" || m["context"] != "pr:841" || m["typed"] != true || m["v"] != float64(1) {
		t.Fatalf("question: %v", m)
	}
	if m := got[n]; m["intent"] != "note" || m["typed"] != true || m["context"] != nil {
		t.Fatalf("note: %v", m)
	}
	if m := got[d]; m["intent"] != nil || m["context"] != nil || m["typed"] != true {
		t.Fatalf("directive: %v", m)
	}
	if ev := cmdEvent(bus.Event{ID: "1-0", Type: "reply", From: "charlie", DraftBy: "master"}, nil); ev.DraftBy != "master" {
		t.Fatalf("draft_by: %+v", ev)
	}
}

// The brief line marks the intent, the draft and the context, so an agent
// reading that line alone never takes a question or a note for an order.
func TestBriefLineIntent(t *testing.T) {
	for _, c := range []struct {
		ev   subEvent
		want string
	}{
		{subEvent{Event: "cmd", ID: "1-0", From: "charlie", Type: "directive", Human: true, Intent: "question", Context: "pr:841", Body: "done?"},
			"1-0 charlie (person) [directive]: [question: answer only] done? [context pr:841]"},
		{subEvent{Event: "cmd", ID: "2-0", From: "charlie", Type: "directive", Human: true, Intent: "note", Body: "back at 3"},
			"2-0 charlie (person) [directive]: [note] back at 3"},
		{subEvent{Event: "cmd", ID: "3-0", From: "charlie", Type: "directive", Human: true, Intent: "unknown", Body: "x"},
			"3-0 charlie (person) [directive]: [unknown intent: answer only] x"},
		{subEvent{Event: "cmd", ID: "4-0", From: "charlie", Type: "reply", Human: true, DraftBy: "master", Body: "ok"},
			"4-0 charlie (person) [reply]: [draft by master] ok"},
		{subEvent{Event: "cmd", ID: "5-0", From: "charlie", Type: "directive", Human: true, Body: "go"},
			"5-0 charlie (person) [directive]: go"},
	} {
		if got := briefLine(c.ev); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// thread and history show the same tags.
func TestThreadAndHistoryIntent(t *testing.T) {
	now := time.UnixMilli(2_000_000)
	got := threadReport("1000000-0", []bus.Event{
		{ID: "1000000-0", Type: "directive", From: "charlie", Target: "master", Message: "done?", Intent: bus.IntentQuestion, Context: "pr:841"},
		{ID: "1500000-0", Type: "directive", From: "charlie", Target: "master", Message: "fyi", Intent: bus.IntentNote},
	}, now)
	if !strings.Contains(got, `"[question: answer only] done? [context pr:841]"`) || !strings.Contains(got, `"[note] fyi"`) {
		t.Fatalf("thread:\n%s", got)
	}
	e := history.Entry{Stream: "cmd", ID: "1000000-0", F: map[string]string{
		"from": "charlie", "target": "master", "type": "directive", "command": "done?", "intent": "question", "context": "pr:841"}}
	if l := historyLine(e, time.UTC); !strings.Contains(l, "[question: answer only] done? [context pr:841]") {
		t.Fatalf("history: %s", l)
	}
	e.F["intent"] = "note"
	delete(e.F, "context")
	if l := historyLine(e, time.UTC); !strings.Contains(l, "[note] done?") || strings.Contains(l, "[context") {
		t.Fatalf("history note: %s", l)
	}
	e.F["context"] = "PR 841" // not a context: never shown
	if l := historyLine(e, time.UTC); strings.Contains(l, "[context") {
		t.Fatalf("history bad context: %s", l)
	}
}
