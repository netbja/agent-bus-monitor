package dispatchsvc

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/redis/go-redis/v9"
)

// no-silent-wait S3 read from a live project (test Redis): coder idle 20m
// holding an accepted request, nothing of its own since.

// acceptedWorld: coder holds nsw-s3, accepted; the stall world's clock is 20
// minutes after the broker's.
func acceptedWorld(t *testing.T) (*stallWorld, *redis.Client) {
	t.Helper()
	w := newStallWorld(t)
	w.s.implementers = func() ([]string, error) { return []string{"coder"}, nil }
	ctx := context.Background()
	if _, err := w.b.Request(ctx, "nsw-s3", "master", "coder", "", "take S3", 0); err != nil {
		t.Fatal(err)
	}
	if err := w.b.AcceptRequest(ctx, "nsw-s3", "coder"); err != nil {
		t.Fatal(err)
	}
	r, err := bustest.Connect("") // the test broker the stall world opened
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return w, r
}

// pass is one health pass of idle-implementer, then its hook, as the loop
// runs them.
func (w *stallWorld) pass() health.Outcome {
	w.t.Helper()
	out := w.run(w.s.idleImplementer)
	if err := w.s.stallWake(context.Background(), "stall-holder", "idle-implementer"); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// The ladder end to end: rung 1 to coder, rung 2 to master, rung 3 to the
// person, each once, each at its destination; further passes add nothing.
// The clock is 20 minutes past each wake's broker time, so each pass climbs
// one rung.
func TestAcceptedIdleLadderLive(t *testing.T) {
	w, _ := acceptedWorld(t)
	if out := w.pass(); out.Status != health.Warn || out.Detail != "coder idle 20m; accepted, no word since: nsw-s3" {
		t.Fatalf("rung 1 pass: %+v", out)
	}
	coder, master, person := w.DispatchDirectives("coder"), w.DispatchDirectives("master"), w.PersonNotices()
	if len(coder) != 1 || !strings.HasPrefix(coder[0], "Stall guard: you hold nsw-s3, accepted ") ||
		!strings.Contains(coder[0], "agentbus request review nsw-s3, or agentbus request block nsw-s3 <reason>") || len(master) != 0 || len(person) != 0 {
		t.Fatalf("rung 1: coder %q master %q person %q", coder, master, person)
	}
	w.pass()
	master, person = w.DispatchDirectives("master"), w.PersonNotices()
	if got := w.DispatchDirectives("coder"); len(got) != 1 || len(master) != 1 || len(person) != 0 ||
		!strings.HasPrefix(master[0], "Stall guard: coder holds nsw-s3, accepted ") || !strings.Contains(master[0], "agentbus screen coder") {
		t.Fatalf("rung 2: coder %q master %q person %q", got, master, person)
	}
	w.pass()
	person = w.PersonNotices()
	if len(w.DispatchDirectives("coder")) != 1 || len(w.DispatchDirectives("master")) != 1 || len(person) != 1 ||
		!strings.Contains(person[0], "coder holds nsw-s3") || !strings.Contains(person[0], "it and master were woken") {
		t.Fatalf("rung 3: person %q", person)
	}
	for i := 0; i < 2; i++ {
		w.pass()
	}
	if c, m, p := len(w.DispatchDirectives("coder")), len(w.DispatchDirectives("master")), len(w.PersonNotices()); c != 1 || m != 1 || p != 1 {
		t.Fatalf("bounded: coder %d master %d person %d", c, m, p)
	}
}

// The plan's F1 case: accepted, then the turn hook's flips after the accept
// (Auto=turn, the declaration's time kept): no word of coder's, so rung 1
// goes to coder.
func TestAcceptedIdleTurnFlipIsNoWordLive(t *testing.T) {
	w, _ := acceptedWorld(t)
	time.Sleep(1100 * time.Millisecond) // past the accept's second
	ctx := context.Background()
	for _, st := range []string{"working", "idle"} {
		if err := w.b.TurnState(ctx, "coder", st, bus.AgentIdent{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
	}
	if out := w.pass(); out.Status != health.Warn || !strings.HasSuffix(out.Detail, "; accepted, no word since: nsw-s3") {
		t.Fatalf("%+v", out)
	}
	if got := w.DispatchDirectives("coder"); len(got) != 1 || !strings.HasPrefix(got[0], "Stall guard: you hold nsw-s3") {
		t.Fatalf("coder woken %q", got)
	}
}

// Others write after the accept's second (master's cmd and report, the
// dispatcher's own wakes), and the report stream begins with them: nothing
// was lost, so the history reaches the accept; coder, silent, is woken
// (foureyes r1 F1).
func TestAcceptedIdleOthersWritingLive(t *testing.T) {
	w, _ := acceptedWorld(t)
	time.Sleep(1100 * time.Millisecond) // past the accept's second
	ctx := context.Background()
	if _, err := w.b.Cmd(ctx, "master", "foureyes", bus.CmdDirective, "", "review something"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.Report(ctx, "master", "progress", "dispatching"); err != nil {
		t.Fatal(err)
	}
	if out := w.pass(); out.Status != health.Warn || out.Detail != "coder idle 20m; accepted, no word since: nsw-s3" {
		t.Fatalf("%+v", out)
	}
	if got := w.DispatchDirectives("coder"); len(got) != 1 || !strings.HasPrefix(got[0], "Stall guard: you hold nsw-s3") {
		t.Fatalf("coder woken %q", got)
	}
}

// The report stream trimmed past the accept's second: a word of coder's may
// be gone, so no rung, and the detail says why.
func TestAcceptedIdleTrimmedHistoryLive(t *testing.T) {
	w, r := acceptedWorld(t)
	time.Sleep(1100 * time.Millisecond) // past the accept's second
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := w.b.Report(ctx, "master", "progress", "dispatching"); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.XTrimMaxLen(ctx, bus.StreamKey(w.b.Project(), "report"), 1).Err(); err != nil {
		t.Fatal(err)
	}
	if out := w.pass(); out.Status != health.OK || out.Detail != "coder: history does not reach nsw-s3's accept" {
		t.Fatalf("%+v", out)
	}
	if n := len(w.DispatchDirectives("coder")); n != 0 {
		t.Fatalf("coder woken %d", n)
	}
}

// A word of coder's after the accept's second, each source the reader
// takes: a report, a cmd, a declared status. Nothing is sent.
func TestAcceptedIdleWordSinceLive(t *testing.T) {
	for name, speak := range map[string]func(context.Context, *bus.Bus) error{
		"report": func(ctx context.Context, b *bus.Bus) error {
			_, err := b.Report(ctx, "coder", "progress", "on it")
			return err
		},
		"cmd": func(ctx context.Context, b *bus.Bus) error {
			_, err := b.Cmd(ctx, "coder", "master", bus.CmdDirective, "", "a question")
			return err
		},
		"status": func(ctx context.Context, b *bus.Bus) error {
			_, err := b.Status(ctx, "coder", "idle", "between steps", bus.AgentIdent{PID: os.Getpid(), Provider: "anthropic"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := acceptedWorld(t)
			time.Sleep(1100 * time.Millisecond) // past the accept's second (the board keeps seconds)
			if err := speak(context.Background(), w.b); err != nil {
				t.Fatal(err)
			}
			if out := w.pass(); out.Status != health.OK || out.Detail != "coder spoke since accepting nsw-s3" {
				t.Fatalf("%+v", out)
			}
			if c, m := len(w.DispatchDirectives("coder")), len(w.DispatchDirectives("master")); c != 0 || m != 0 || len(w.PersonNotices()) != 0 {
				t.Fatalf("sent: coder %d master %d", c, m)
			}
		})
	}
}

// Out of the rule from the live records: review, blocked (the board's
// state), armed (its receiver lease), a hand-off declared, a park record.
func TestAcceptedIdleNothingLive(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		set  func(*stallWorld, *redis.Client) error
		want string
	}{
		"review": {func(w *stallWorld, _ *redis.Client) error { return w.b.ReviewRequest(ctx, "nsw-s3", "coder", "", "") }, "nothing requested for coder"},
		"blocked": {func(w *stallWorld, _ *redis.Client) error {
			return w.b.BlockRequest(ctx, "nsw-s3", "coder", "a person decides")
		}, "nothing requested for coder"},
		"armed": {func(w *stallWorld, r *redis.Client) error {
			return r.Set(ctx, bus.ReceiverKey(w.b.Project(), "coder"), "c1", time.Minute).Err()
		}, "coder armed"},
		"hand-off": {func(w *stallWorld, r *redis.Client) error {
			return r.HSet(ctx, bus.HandoffKey(w.b.Project()), "coder", `{"report":"1-0","at":1}`).Err()
		}, "coder hand-off declared"},
		"parked": {func(w *stallWorld, r *redis.Client) error {
			return r.HSet(ctx, bus.ParkKey(w.b.Project()), "coder", `{"session":"s","at":1}`).Err()
		}, "coder parked"},
	} {
		t.Run(name, func(t *testing.T) {
			w, r := acceptedWorld(t)
			if err := c.set(w, r); err != nil {
				t.Fatal(err)
			}
			if out := w.pass(); out.Status != health.OK || out.Detail != c.want {
				t.Fatalf("%+v, want OK %q", out, c.want)
			}
			if n := len(w.DispatchDirectives("coder")); n != 0 {
				t.Fatalf("coder woken %d", n)
			}
		})
	}
}

// Each read S3 adds, failed: an unknown pass naming it, and nothing sent;
// never "no word" or "not aside". Not reachable alone here: the cmd stream
// (the board's read of it fails first; the report row runs the same loop),
// the receiver lease (an EXISTS, which a key's type cannot fail), the marks
// (they share {p}:quota with the quota holds, whose read fails first).
func TestAcceptedIdleReadFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ key, want string }{
		{"cmd", "board unavailable"},
		{"report", "report history unavailable"},
		{"handoff", "hand-offs unavailable"},
		{"park", "park records unavailable"},
		{"quota", "quota holds unavailable"},
	} {
		t.Run(c.key, func(t *testing.T) {
			w, r := acceptedWorld(t)
			key := w.b.Project() + ":" + c.key
			if err := r.Del(ctx, key).Err(); err != nil {
				t.Fatal(err)
			}
			if err := r.Set(ctx, key, "x", 0).Err(); err != nil {
				t.Fatal(err)
			}
			if out := w.run(w.s.idleImplementer); out.Status != health.Unknown || out.Detail != c.want {
				t.Fatalf("%+v, want unknown %q", out, c.want)
			}
			if err := w.s.stallWake(ctx, "stall-holder", "idle-implementer"); err != nil {
				t.Fatal(err)
			}
			if n, err := r.XLen(ctx, w.b.Project()+":notify").Result(); err != nil || n != 0 {
				t.Fatalf("notices %d %v", n, err)
			}
		})
	}
}
