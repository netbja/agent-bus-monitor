package holder

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// counterMono is a monotonic clock that counts its reads: 1, 2, 3...
type counterMono struct {
	mu sync.Mutex
	n  int64
}

func (c *counterMono) now() (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n, nil
}

func (c *counterMono) reads() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func inputOf(t *testing.T, cl *Client, id string) (int64, int64) {
	t.Helper()
	a := activityOf(t, cl, id)
	if a.InputMono == nil {
		t.Fatalf("the holder reports no input_mono: %+v", a)
	}
	return *a.InputMono, a.InputAt
}

// holder-drain-auto §3.1 C: the holder's InputAt is the last time it wrote
// input to the program, at a viewer's bytes' arrival; a viewer's focus
// reports are no input. A new terminal has none: never persisted, so a
// holder restart starts every terminal at zero.
func TestHolderInputAtViewerBytes(t *testing.T) {
	c := &counterMono{}
	_, sock := newTestHolderWith(t, func(cfg *Config) { cfg.monoNow = c.now })
	cl := dial(t, sock)
	x := startRole(t, cl, "talker")
	waitScreen(t, cl, x.ID, "ready")
	if m, at := inputOf(t, cl, x.ID); m != 0 || at != 0 {
		t.Fatalf("a new terminal has input: mono %d at %d", m, at)
	}
	v := attached(t, sock, Attach{Term: x.ID, Cols: 100, Rows: 30})
	readUntil(t, v, "ready")
	send(t, v, FrameData, []byte("\x1b[I\x1b[O\x1b[I")) // focus reports only
	time.Sleep(100 * time.Millisecond)
	if m, _ := inputOf(t, cl, x.ID); m != 0 {
		t.Fatalf("a focus report set the input: mono %d", m)
	}
	before := time.Now().UnixMilli()
	send(t, v, FrameData, []byte("a"))
	readUntil(t, v, "a")
	m, at := inputOf(t, cl, x.ID)
	if m != 1 || at < before {
		t.Fatalf("a viewer's byte: mono %d at %d (before %d)", m, at, before)
	}
	send(t, v, FrameData, []byte("\x1b[Ib")) // a focus report with a key: input
	readUntil(t, v, "b")
	if m, _ := inputOf(t, cl, x.ID); m != 2 {
		t.Fatalf("a key after a focus report: mono %d", m)
	}
	send(t, v, FrameData, []byte("\x1b[<0;5;5M")) // a mouse report reaches the program: input (fail closed)
	eventually(t, "a mouse report is input", func() bool { m, _ := inputOf(t, cl, x.ID); return m == 3 })
}

// The emulator's answers to the program's own queries are no input.
func TestHolderInputAtNotTheEmulatorsAnswers(t *testing.T) {
	c := &counterMono{}
	_, sock := newTestHolderWith(t, func(cfg *Config) { cfg.monoNow = c.now })
	cl := dial(t, sock)
	x := startRole(t, cl, "asker")
	waitScreen(t, cl, x.ID, "asked")
	if m, _ := inputOf(t, cl, x.ID); m != 0 || c.reads() != 0 {
		t.Fatalf("the emulator's DA answer set the input: mono %d, %d reads", m, c.reads())
	}
}

// Both writes of a submit set it: the paste, then the CR. A landed line
// reads the CR's (the clock's second read); one that never lands, the
// paste's.
func TestHolderInputAtSubmit(t *testing.T) {
	c := &counterMono{}
	sock := submitHolder(t, func(cfg *Config) { cfg.monoNow = c.now })
	cl := dial(t, sock)
	startFake(t, cl, "fake")
	if _, err := cl.Call(wake("a1b2c3")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, cl, "t1", "SUBMITTED: "+wakeText)
	if m, _ := inputOf(t, cl, "t1"); m != 2 {
		t.Fatalf("a landed submit: mono %d, want the CR's (2)", m)
	}

	c2 := &counterMono{}
	sock2 := submitHolder(t, func(cfg *Config) { cfg.monoNow = c2.now })
	cl2 := dial(t, sock2)
	startFake(t, cl2, "fake-dialog") // the paste opens a menu: never seen, no CR
	if _, err := cl2.Call(Submit{Kind: "clear", Term: "t1"}); codeOf(err) != CodeNotLanded {
		t.Fatalf("not landed: %v", err)
	}
	if m, _ := inputOf(t, cl2, "t1"); m != 1 {
		t.Fatalf("a paste with no CR: mono %d, want the paste's (1)", m)
	}
}

// Held bytes set it at their arrival and again at their release: the
// program reads them then.
func TestHolderInputAtHeldRelease(t *testing.T) {
	c := &counterMono{}
	sock := submitHolder(t, func(cfg *Config) { cfg.monoNow = c.now })
	cl := dial(t, sock)
	startFake(t, cl, "fake-dialog")
	v := attached(t, sock, Attach{Term: "t1", Cols: 200, Rows: 30})
	control(t, v, Focus{In: false})
	time.Sleep(300 * time.Millisecond)
	if _, err := cl.Call(wake("a1b2c3")); codeOf(err) != CodeNotLanded {
		t.Fatalf("not seen: %v", err)
	}
	// the paste: 1
	send(t, v, FrameData, []byte("\rab"))
	readNotice(t, v, func(n HoldNotice) bool { return n.Held == 3 })
	if m, _ := inputOf(t, cl, "t1"); m != 2 {
		t.Fatalf("held bytes at arrival: mono %d, want 2", m)
	}
	control(t, v, Release{})
	waitScreen(t, cl, "t1", "> ab")
	if m, _ := inputOf(t, cl, "t1"); m != 3 {
		t.Fatalf("the release: mono %d, want 3", m)
	}
}

// A failed clock read is unknown, never "nothing typed": the reading is
// after any hook's, so no idle proof rests on it.
func TestHolderInputAtClockFails(t *testing.T) {
	_, sock := newTestHolderWith(t, func(cfg *Config) {
		cfg.monoNow = func() (int64, error) { return 0, errors.New("no clock") }
	})
	cl := dial(t, sock)
	x := startRole(t, cl, "talker")
	waitScreen(t, cl, x.ID, "ready")
	v := attached(t, sock, Attach{Term: x.ID, Cols: 100, Rows: 30})
	readUntil(t, v, "ready")
	send(t, v, FrameData, []byte("a"))
	readUntil(t, v, "a")
	if m, at := inputOf(t, cl, x.ID); m != math.MaxInt64 || at == 0 {
		t.Fatalf("a failed clock read: mono %d at %d, want MaxInt64", m, at)
	}
}

// The wire (holder-drain-auto §3.1 C): this holder always sends input_mono,
// 0 included, so the host reads it; an older holder's reply has none and
// reads unknown (InputRead false), never "nothing typed".
func TestActivityFromInput(t *testing.T) {
	var old ActivityInfo
	if err := json.Unmarshal([]byte(`{"output_at":1700000000000,"viewers":1}`), &old); err != nil {
		t.Fatal(err)
	}
	if a := activityFrom(&old); a.InputRead || a.InputMono != 0 {
		t.Fatalf("an older holder's reply read as input known: %+v", a)
	}
	zero := int64(0)
	b, err := json.Marshal(ActivityInfo{InputMono: &zero})
	if err != nil {
		t.Fatal(err)
	}
	var none ActivityInfo
	if err := json.Unmarshal(b, &none); err != nil {
		t.Fatal(err)
	}
	if a := activityFrom(&none); !a.InputRead || a.InputMono != 0 || !a.InputAt.IsZero() {
		t.Fatalf("no input since the start (%s): %+v", b, a)
	}
	m := termhost.InputMonoUnknown
	b, _ = json.Marshal(ActivityInfo{InputMono: &m, InputAt: 1700000000123})
	var unk ActivityInfo
	if err := json.Unmarshal(b, &unk); err != nil {
		t.Fatal(err)
	}
	if a := activityFrom(&unk); !a.InputRead || a.InputMono != termhost.InputMonoUnknown || a.InputAt.UnixMilli() != 1700000000123 {
		t.Fatalf("an unknown reading crossed the wire as %+v", a)
	}
}

// The adapter carries it: a live holder's terminal reads input known, none yet.
func TestHostActivityCarriesTheInput(t *testing.T) {
	ctx := context.Background()
	rundir, getenv := shortRundir(t)
	serveIn(t, rundir, "new", testRoles(t))
	h, _ := NewHost("demo", "new", getenv)
	x, err := h.Start(ctx, termhost.Spec{Project: "demo", Name: "hupper", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	a, err := h.Activity(ctx, x.ID)
	if err != nil || !a.InputRead || a.InputMono != 0 {
		t.Fatalf("%+v %v", a, err)
	}
}
