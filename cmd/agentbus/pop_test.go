package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// memIntents is a broker's swap intents and ledger in memory: TestPop needs
// no Redis; the refusals run on a real one.
type memIntents struct {
	held map[string]bus.SwapIntent
	log  []bus.SwapEvent
}

func (m *memIntents) BeginSwap(_ context.Context, role string, in bus.SwapIntent, ev ...bus.SwapEvent) error {
	if _, ok := m.held[role]; ok {
		return bus.ErrSwapInProgress
	}
	if m.held == nil {
		m.held = map[string]bus.SwapIntent{}
	}
	m.held[role] = in
	m.log = append(m.log, ev...)
	return nil
}

func (m *memIntents) SwapIntentOf(_ context.Context, role string) (bus.SwapIntent, bool, error) {
	in, ok := m.held[role]
	return in, ok, nil
}

func (m *memIntents) LogSwap(_ context.Context, e bus.SwapEvent) error {
	m.log = append(m.log, e)
	return nil
}

func (m *memIntents) EndOwnSwap(_ context.Context, role string, in bus.SwapIntent) error {
	if m.held[role] == in {
		delete(m.held, role)
	}
	return nil
}

func popOf(b popIntents, h termhost.SoleStarter, project string, args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	code := runPop(context.Background(), popDeps{Bus: b, Host: h, Project: project, Self: "master",
		WayOut: func(error) string { return "the way out\n" }}, args, &out, &errw)
	return code, out.String(), errw.String()
}

// herdr exit §4.2: agentbus pop <role> starts the role as a new terminal of
// the project's holder (agent-spawn's successor): on its own profile or one
// named, resuming a session when asked; a bad name or argument is refused
// before any Start.
func TestPop(t *testing.T) {
	h, b := &recHost{Host: fake.New()}, &memIntents{}
	run := func(args ...string) (int, string) {
		code, out, errw := popOf(b, h, "demo", args...)
		return code, out + errw
	}
	if code, msg := run("docs"); code != 0 || !strings.Contains(msg, "docs: started") {
		t.Fatalf("pop docs: %d %q", code, msg)
	}
	if code, _ := run("reviewer-codex", "--profile", "codex-review", "--resume", "5f2b1c3d-aa"); code != 0 {
		t.Fatalf("pop with a profile and a session: %d", code)
	}
	s := h.specs[1]
	if s.Project != "demo" || s.Name != "reviewer-codex" || s.Profile != "codex-review" || s.ResumeSession != "5f2b1c3d-aa" {
		t.Fatalf("spec %+v", s)
	}
	began := len(b.log)
	for _, bad := range [][]string{{}, {"Bad Role"}, {"docs", "--profile", "a b"}, {"docs", "--resume", "x;rm"}, {"docs", "extra"}} {
		if code, _ := run(bad...); code != 2 {
			t.Errorf("%q accepted (%d)", bad, code)
		}
	}
	if len(h.specs) != 2 || len(b.log) != began {
		t.Fatalf("started %v, ledger %+v", h.started(), b.log[began:])
	}
}

// popLedger is role's ledger, newest first, as "event kind error" lines.
func popLedger(t *testing.T, b *bus.Bus, role string) []string {
	t.Helper()
	log, err := b.SwapLog(context.Background(), role, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range log {
		out = append(out, strings.TrimSpace(e.Event+" "+e.Kind+" "+e.Error))
	}
	return out
}

// dev-review D.6: a pop holds the role's intent from before the strict look
// until the holder answered, then gives back its own, whatever the answer.
func TestPopHoldsTheIntentRedis(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	h := &recHost{Host: fake.New()}
	h.before = func(s termhost.Spec) {
		in, held, err := b.SwapIntentOf(ctx, s.Name)
		if err != nil || !held || in.Kind != bus.SwapKindPop || in.Nonce == "" || in.By != "master" {
			t.Errorf("starting %s: intent %+v %v %v", s.Name, in, held, err)
		}
		if !s.Sole {
			t.Errorf("starting %s without sole", s.Name)
		}
	}
	if code, out, errw := popOf(b, h, b.Project(), "docs"); code != 0 || !strings.Contains(out, "docs: started") {
		t.Fatalf("pop: %d %q %q", code, out, errw)
	}
	if held, _ := b.Swapping(ctx, "docs"); held {
		t.Fatal("the intent outlived the pop")
	}
	if got := popLedger(t, b, "docs"); len(got) != 2 || got[0] != "relaunched pop" || got[1] != "begin pop" {
		t.Fatalf("ledger %q", got)
	}
	// The holder refuses: said, and the role is free again.
	h.err = errors.New("no command for role coder")
	if code, _, errw := popOf(b, h, b.Project(), "coder"); code != 1 || !strings.Contains(errw, "pop coder: no command for role coder") {
		t.Fatalf("refused: %d %q", code, errw)
	}
	if held, _ := b.Swapping(ctx, "coder"); held {
		t.Fatal("a refused start kept the intent")
	}
	if got := popLedger(t, b, "coder"); len(got) != 2 || got[0] != "failed pop no command for role coder" {
		t.Fatalf("ledger %q", got)
	}
}

// A pop whose caller gave up while the holder answered still writes its end
// and gives its intent back.
func TestPopInterruptedEndsItsIntentRedis(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx, stop := context.WithCancel(context.Background())
	h := &recHost{Host: fake.New(), before: func(termhost.Spec) { stop() }} // ^C while the holder starts it
	var out, errw bytes.Buffer
	if code := runPop(ctx, popDeps{Bus: b, Host: h, Project: b.Project(), Self: "master"}, []string{"docs"}, &out, &errw); code != 0 {
		t.Fatalf("pop: %d %q", code, errw.String())
	}
	if held, _ := b.Swapping(context.Background(), "docs"); held {
		t.Fatal("the intent outlived the pop")
	}
	if got := popLedger(t, b, "docs"); len(got) != 2 || got[0] != "relaunched pop" {
		t.Fatalf("ledger %q", got)
	}
}

// A pop whose own intent expired and was taken by another operation while
// the holder answered leaves the other's.
func TestPopEndsOnlyItsOwnIntentRedis(t *testing.T) {
	b, r := bustest.Open(t)
	ctx := context.Background()
	h := &recHost{Host: fake.New()}
	other := bus.SwapIntent{Kind: bus.SwapKindReload, By: "holder-drain", Nonce: bus.NewIntentNonce()}
	h.before = func(s termhost.Spec) { r.Set(ctx, bus.SwapKey(b.Project(), s.Name), other.Encode(), time.Minute) }
	if code, _, errw := popOf(b, h, b.Project(), "docs"); code != 0 {
		t.Fatalf("pop: %d %q", code, errw)
	}
	if in, held, _ := b.SwapIntentOf(ctx, "docs"); !held || in != other {
		t.Fatalf("the other's intent: %+v %v", in, held)
	}
}

// So do swap, retire and reload (security, drain-d1): past its TTL a slow one
// finds another operation's intent in the place of its own.
func TestSwapRetireReloadEndOnlyTheirOwnIntentRedis(t *testing.T) {
	ctx := context.Background()
	other := bus.SwapIntent{Kind: bus.SwapKindPop, By: "dispatch", Nonce: bus.NewIntentNonce()}
	take := func(b *bus.Bus, role string) { // the first one expired, the other began
		if err := b.EndSwap(ctx, role); err != nil {
			t.Error(err)
		}
		if err := b.BeginSwap(ctx, role, other); err != nil {
			t.Error(err)
		}
	}
	kept := func(t *testing.T, b *bus.Bus, role string, code int, out string) {
		t.Helper()
		if code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if in, held, err := b.SwapIntentOf(ctx, role); err != nil || !held || in != other {
			t.Errorf("the other's intent: %+v %v %v", in, held, err)
		}
	}
	atClose := func(w *swapWorld, d *swapDeps) {
		closePane := d.ClosePane
		d.ClosePane = func(ctx context.Context, pane string) error { take(w.b, "foureyes"); return closePane(ctx, pane) }
	}
	t.Run("swap", func(t *testing.T) {
		w, d := newSwapWorld(t)
		atClose(w, &d)
		code, out := w.swap(d, "foureyes", "--profile", "opus")
		kept(t, w.b, "foureyes", code, out)
	})
	t.Run("retire", func(t *testing.T) {
		w, d := newSwapWorld(t)
		atClose(w, &d)
		var out bytes.Buffer
		code := runRetire(ctx, w.b, d, "master", []string{"foureyes"}, &out, &out)
		kept(t, w.b, "foureyes", code, out.String())
	})
	t.Run("reload", func(t *testing.T) {
		w, d := newReloadWorld(t)
		d.AfterIntent = func() { take(w.b, "coder") }
		code, out := w.run(d, "sentinel", "coder")
		kept(t, w.b, "coder", code, out)
	})
}

// pop starts nothing while another operation holds the role, while it is
// live on any holder, while a holder gives no answer (a keyless socket too,
// security N1), or while either cannot be read; it says which, and the
// command that shows the running one. No flag overrides it.
func TestPopRefusesRedis(t *testing.T) {
	ctx := context.Background()
	hold := func(b *bus.Bus, in bus.SwapIntent) {
		if err := b.BeginSwap(ctx, "docs", in); err != nil {
			t.Fatal(err)
		}
	}
	silent := termhost.SilentHolder{Socket: "/run/agentbus/demo/h-0123.sock", Why: "something listens there, and no valid key file names its build"}
	for _, c := range []struct {
		name  string
		set   func(b *bus.Bus, h *recHost)
		wants []string
		begun bool // its begin and its failed end are in the ledger
	}{
		{"another holds the intent", func(b *bus.Bus, _ *recHost) {
			hold(b, bus.SwapIntent{Kind: bus.SwapKindRetire, By: "holder-drain", Nonce: "n"})
		}, []string{"a retire of docs is in progress", "holder-drain"}, false},
		{"another pop", func(b *bus.Bus, _ *recHost) {
			hold(b, bus.SwapIntent{Kind: bus.SwapKindPop, By: "dispatch", Nonce: "n"})
		}, []string{"a pop of docs is in progress"}, false},
		{"another, its name no name", func(b *bus.Bus, _ *recHost) { // any client may write it: it never reaches the terminal (security)
			hold(b, bus.SwapIntent{Kind: "\x1b[2J", By: "x\x1b]0;owned\x07", Nonce: "n"})
		}, []string{"a swap of docs is in progress; nothing started"}, false},
		{"live", func(b *bus.Bus, h *recHost) {
			_, _ = h.Host.Start(ctx, termhost.Spec{Project: b.Project(), Name: "docs"})
		}, []string{"docs already runs in terminal fake-1", "agentbus --project ", " attach docs"}, true},
		{"live beside a silent holder", func(b *bus.Bus, h *recHost) {
			_, _ = h.Host.Start(ctx, termhost.Spec{Project: b.Project(), Name: "docs"})
			h.SetSilent(silent)
		}, []string{"docs already runs in terminal fake-1"}, true},
		{"a silent holder", func(_ *bus.Bus, h *recHost) { h.SetSilent(silent) },
			[]string{"a holder gives no answer", silent.Socket, "the way out"}, true},
		{"live by the holder's own word", func(_ *bus.Bus, h *recHost) { h.err = &termhost.RoleLiveError{Role: "docs", ID: "k/t4"} },
			[]string{"docs already runs in terminal k/t4", "attach docs"}, true},
		{"a look that fails", func(_ *bus.Bus, h *recHost) { h.lookErr = errors.New("permission denied") },
			[]string{"permission denied"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _ := bustest.Open(t)
			h := &recHost{Host: fake.New()}
			c.set(b, h)
			for _, args := range [][]string{{"docs"}, {"docs", "--profile", "claude-opus"}, {"docs", "--resume", "5f2b1c3d-aa"}} {
				code, out, errw := popOf(b, h, b.Project(), args...)
				if code != 1 || out != "" {
					t.Fatalf("%v: %d %q %q", args, code, out, errw)
				}
				for _, w := range c.wants {
					if !strings.Contains(errw, w) {
						t.Errorf("%v: %q lacks %q", args, errw, w)
					}
				}
			}
			if l, _ := h.Host.Look(ctx); len(l.Terms) > 1 || h.err == nil && len(h.specs) != 0 {
				t.Fatalf("started %+v, terminals %+v", h.specs, l.Terms)
			}
			got := popLedger(t, b, "docs")
			if c.begun && (len(got) != 6 || !strings.HasPrefix(got[0], "failed pop ")) || !c.begun && len(got) != 1 {
				t.Errorf("ledger %q", got)
			}
			if held, _ := b.Swapping(ctx, "docs"); held == c.begun {
				t.Errorf("held %v after", held)
			}
		})
	}
}

// A broker that cannot say whether the role is free starts nothing.
func TestPopRefusesWithNoBroker(t *testing.T) {
	h := &recHost{Host: fake.New()}
	code, _, errw := popOf(&deadIntents{}, h, "demo", "docs")
	if code != 1 || !strings.Contains(errw, "connection refused") || len(h.specs) != 0 {
		t.Fatalf("%d %q, started %v", code, errw, h.started())
	}
}

type deadIntents struct{ memIntents }

func (deadIntents) BeginSwap(context.Context, string, bus.SwapIntent, ...bus.SwapEvent) error {
	return errors.New("connection refused")
}

// Pops of one role at the same moment give it one client.
func TestPopAtOnceRedis(t *testing.T) {
	b, _ := bustest.Open(t)
	h := fake.New()
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() { codes[i], _, _ = popOf(b, h, b.Project(), "docs") })
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 0 {
			ok++
		}
	}
	if l, _ := h.Look(context.Background()); ok != 1 || len(l.Terms) != 1 {
		t.Fatalf("exits %v, terminals %+v", codes, l.Terms)
	}
}
