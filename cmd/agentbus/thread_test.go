package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

func TestThreadReport(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	root := "1700000000000-0"
	evs := []bus.Event{
		{ID: root, Kind: "cmd", Type: "directive", From: "helper", Target: "claude2", Message: "review the migration"},
		{ID: "1700000000005-0", Kind: "cmd", Type: "reply", From: "claude2", Target: "helper", Message: "on it", Ref: root},
	}
	out := threadReport(root, evs, now)
	if !strings.Contains(out, "(2 entries)") {
		t.Fatalf("header missing count: %q", out)
	}
	if !strings.Contains(out, "directive") || !strings.Contains(out, "helper→claude2") || !strings.Contains(out, `"review the migration"`) {
		t.Fatalf("root line wrong: %q", out)
	}
	if !strings.Contains(out, "(root)") {
		t.Fatalf("root not marked: %q", out)
	}
	if strings.Index(out, "review the migration") > strings.Index(out, "on it") {
		t.Fatalf("not chronological: %q", out)
	}
}

func TestThreadReportEmpty(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	if out := threadReport("x-0", nil, now); !strings.Contains(out, "(no entries)") {
		t.Fatalf("empty thread should say no entries: %q", out)
	}
	evs := []bus.Event{{ID: "1-0", Type: "directive", From: "a", Target: "b", Message: ""}}
	if out := threadReport("1-0", evs, now); strings.Contains(out, `""`) {
		t.Fatalf("empty message should not render quotes: %q", out)
	}
}

// body-lost-fix: agentbus thread falls back to the history archive for the
// entries {p}:cmd trimmed, each marked (archived). The archive is read only
// when the stream lost the thread's root (trimming takes the oldest first,
// so a root still in the stream means the whole thread is), or for a ref
// that names no entry; a failed read says so and shows what it found.
func TestThreadArchiveFallback(t *testing.T) {
	now := time.UnixMilli(1_700_000_100_000)
	root, reply, late := "1700000000000-0", "1700000000005-0", "1700000050000-0"
	archive := []bus.Event{
		{ID: root, Kind: "cmd", Type: "request", From: "master", Target: "coder", Message: "build it"},
		{ID: reply, Kind: "cmd", Type: "reply", From: "coder", Target: "master", Message: "on it", Ref: root},
	}
	reads := 0
	read := func(err error) func() ([]bus.Event, error) {
		return func() ([]bus.Event, error) { reads++; return archive, err }
	}

	// the root is in the stream: the archive is not read
	stream := []bus.Event{archive[0], archive[1]}
	evs, archived, note := threadWithArchive(root, stream, read(nil))
	if reads != 0 || len(evs) != 2 || len(archived) != 0 || note != "" {
		t.Fatalf("root retained: reads %d, %d entries, archived %v, note %q", reads, len(evs), archived, note)
	}

	// named by its bare milliseconds, as Bus.Thread accepts: the root is
	// still retained, the archive not read (reviewer-codex)
	if evs, archived, note := threadWithArchive("1700000000000", stream, read(nil)); reads != 0 || len(evs) != 2 || len(archived) != 0 || note != "" {
		t.Fatalf("bare ms, root retained: reads %d, %d entries, archived %v, note %q", reads, len(evs), archived, note)
	}

	// a custom ref (a challenge's) names no entry, so no root can be found
	// retained: the archive is read
	chal := []bus.Event{{ID: late, Kind: "cmd", Type: "challenge", From: "coder", Target: "foureyes", Ref: "dnbx"}}
	if _, _, _ = threadWithArchive("dnbx", chal, read(nil)); reads != 1 {
		t.Fatalf("custom ref: reads %d, want 1", reads)
	}
	reads = 0

	// the root and its reply trimmed, a later reply kept: merged, oldest first
	stream = []bus.Event{{ID: late, Kind: "cmd", Type: "reply", From: "master", Target: "coder", Message: "thanks", Ref: root}}
	evs, archived, note = threadWithArchive(root, stream, read(nil))
	if reads != 1 || len(evs) != 3 || evs[0].ID != root || evs[1].ID != reply || evs[2].ID != late || !archived[root] || !archived[reply] || archived[late] || note != "" {
		t.Fatalf("trimmed root: %+v %v %q", evs, archived, note)
	}
	out := threadReportWith(root, evs, archived, note, now)
	for _, want := range []string{"(3 entries, 2 from the archive)", `"build it"  (root)  (archived)`, `"on it"  (archived)`} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"thanks"  (archived)`) || strings.Contains(out, "retained window only") {
		t.Errorf("a retained entry marked archived, or the stream-only header:\n%s", out)
	}

	// an entry in both is shown once, from the stream
	stream = []bus.Event{archive[1]}
	if evs, archived, _ := threadWithArchive(root, stream, read(nil)); len(evs) != 2 || archived[reply] || !archived[root] {
		t.Fatalf("dedupe: %+v %v", evs, archived)
	}

	// a failed archive read: what it found, and why it may lack more
	evs, archived, note = threadWithArchive(root, nil, read(errors.New("the archive is larger than one read")))
	if len(evs) != 2 || !strings.Contains(note, "the archive is larger than one read") {
		t.Fatalf("failed read: %+v %q", evs, note)
	}
	if out := threadReportWith(root, evs, archived, note, now); !strings.Contains(out, "archive: the archive is larger than one read") {
		t.Errorf("the failure is not said:\n%s", out)
	}

	// nothing anywhere
	if out := threadReportWith("x-0", nil, nil, "", now); !strings.Contains(out, "(no entries)") {
		t.Errorf("empty: %q", out)
	}
}

// body-lost-fix: the board's readers that judge a request's body (request
// with no verb, board, board drift) ask the archive, so a body the stream
// trimmed reads archived, not missing.
func TestRequestListReadsTheArchive(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.BoardKey(b.Project())) })
	id, err := b.Request(ctx, "old", "master", "coder", "", "the body", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.XTrimMaxLen(ctx, bus.StreamKey(b.Project(), "cmd"), 0).Result(); err != nil {
		t.Fatal(err)
	}
	orig := requestArchive
	t.Cleanup(func() { requestArchive = orig })
	requestArchive = func(*bus.Bus) bus.EntryArchive {
		return func(_ context.Context, got string) (bus.Event, bool, error) {
			return bus.Event{ID: got}, got == id, nil
		}
	}
	var out bytes.Buffer
	if err := runRequest(ctx, b, "master", []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"availability":"archived"`) {
		t.Fatalf("request list:\n%s", out.String())
	}
}

// body-lost-accept: the commands that act on a body set the archive too:
// request next offers a trimmed request and says where its text is, accept
// takes it, and subscribe, drained or not, delivers a trimmed pending entry.
func TestActingCommandsReadTheArchive(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(context.Background(), bus.BoardKey(b.Project())) })
	stream := bus.StreamKey(b.Project(), "cmd")
	r.XGroupCreateMkStream(ctx, stream, "coder", "0")
	id, err := b.Request(ctx, "old", "master", "coder", "", "the body", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Cmd(ctx, "master", "coder", bus.CmdDirective, "", "the second")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "dead", Streams: []string{stream, ">"}, Count: 9}).Err(); err != nil {
		t.Fatal(err)
	}
	held := map[string]bus.Event{}
	for _, i := range []string{id, second} {
		e, ok, err := b.EntryByID(ctx, "cmd", i)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		held[i] = e
	}
	if err := r.XTrimMaxLen(ctx, stream, 0).Err(); err != nil {
		t.Fatal(err)
	}
	orig := requestArchive
	t.Cleanup(func() { requestArchive = orig })
	requestArchive = func(*bus.Bus) bus.EntryArchive {
		return func(_ context.Context, got string) (bus.Event, bool, error) { e, ok := held[got]; return e, ok, nil }
	}
	// Each command is its own process: a bus with no archive set yet.
	fresh := func() *bus.Bus {
		nb, err := bus.Open(bus.OnRedis(r), b.Project())
		if err != nil {
			t.Fatal(err)
		}
		return nb
	}
	var out bytes.Buffer
	if err := runRequest(ctx, fresh(), "coder", []string{"next"}, &out); err != nil || !strings.Contains(out.String(), "agentbus thread "+id) {
		t.Fatalf("next: %v %s", err, out.String())
	}
	if err := runRequest(ctx, fresh(), "coder", []string{"accept", "old"}, &out); err != nil {
		t.Fatalf("accept: %v", err)
	}
	out.Reset()
	if code := runSubscribe(ctx, fresh(), "coder", "new", time.Second, "0", false, false, &out); code != 0 || !strings.Contains(out.String(), "the body") {
		t.Fatalf("subscribe: %d %s", code, out.String())
	}
	out.Reset()
	if code := runDrain(ctx, fresh(), "coder", "new", &out, false); code != 0 || !strings.Contains(out.String(), "the second") {
		t.Fatalf("drain: %d %s", code, out.String())
	}
}
