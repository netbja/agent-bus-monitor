package dispatch

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cleaning-up-agents §6.2 (step 4c-2): popStranded applies to any tier but
// a required one (self-repair's), and skips an agent whose holder build
// carries a holderlost:<K> mark (master was told in that notice).

const strandedKey = "v0.34.0.abcdef0123"

// newStrandedWorld is newPopWorld with the pane and the agent's name given.
func newStrandedWorld(t *testing.T, name, tier, pane string, required func(string) bool) *popWorld {
	t.Helper()
	b, r := dialRun(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "pop-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	who := bus.AgentIdent{Pane: pane, PID: testPID, PIDStart: testStart, Client: "codex", Provider: "openai", Tier: tier}
	if _, err := b.Status(ctx, name, "idle", "review sent", who); err != nil {
		t.Fatal(err)
	}
	w := &popWorld{t: t, b: b, r: r}
	w.rt = newFakeRT(func(string, int) Inspection { return readyIn() })
	w.l = &loop{b: b, rt: w.rt, token: "pop-holder", last: map[string]string{},
		cfg: Config{EscalateTo: "master", Log: io.Discard, PopRetire: PopRetireConfig{On: true, Required: required,
			Missions: func(context.Context, string) ([]string, error) { return nil, nil }}}}
	if _, err := b.Request(ctx, "t1", "master", name, "", "x", time.Hour); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := b.Status(ctx, name, "working", "on it", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	w.l.cfg.PopRetire.ProcStart = func(pid int) (uint64, error) {
		if pid == testPID {
			return 0, ErrNoProcess
		}
		return testStart, nil
	}
	w.rt.script = func(string, int) Inspection { return Inspection{Gone: true} }
	return w
}

func strandedOf(w *popWorld, name string) []string {
	var out []string
	for _, d := range w.directives() {
		if strings.Contains(d, name+" has no terminal and owns open requests") {
			out = append(out, d)
		}
	}
	return out
}

func TestPopStrandedAnyTierButRequired(t *testing.T) {
	none := func(string) bool { return false }
	for _, c := range []struct {
		name, agent, tier string
		required          func(string) bool
		want              int
	}{
		{"an optional boot role", "docs", "boot", none, 1},
		{"a pop", "docs", "pop", none, 1},
		{"a required boot role", "docs", "boot", func(a string) bool { return a == "docs" }, 0},
		{"no manifest read: every non-pop is taken as required", "docs", "boot", nil, 0},
		{"a pop, no manifest read", "docs", "pop", nil, 1},
		{"no tier (older than v0.20)", "docs", "", none, 0},
		{"the escalation target itself", "master", "boot", none, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newStrandedWorld(t, c.agent, c.tier, "w1:p3", c.required)
			w.pass()
			w.pass()
			if got := strandedOf(w, c.agent); len(got) != c.want {
				t.Fatalf("stranded %q, want %d", got, c.want)
			}
			// A boot role is never judged done or ended here (§9 is its own step).
			for _, d := range w.directives() {
				if c.tier != "pop" && (strings.Contains(d, "agentbus retire") || strings.Contains(d, "was ended")) {
					t.Fatalf("a %s role told to retire: %q", c.tier, d)
				}
			}
		})
	}
}

// A closed boot role that owns nothing is neither stranded nor judged done:
// no directive at all (its end by rule is §9's step).
func TestPopStrandedBootRoleOwningNothing(t *testing.T) {
	w := newStrandedWorld(t, "docs", "boot", "w1:p3", func(string) bool { return false })
	if err := w.r.HDel(context.Background(), bus.BoardKey(w.b.Project()), "t1").Err(); err != nil {
		t.Fatal(err)
	}
	w.pass()
	if got := w.directives(); len(got) != 0 {
		t.Fatalf("directives %q", got)
	}
}

func TestPopStrandedSkipsAHolderLostBuild(t *testing.T) {
	ctx := context.Background()
	w := newStrandedWorld(t, "docs", "boot", strandedKey+"/t1", func(string) bool { return false })
	snaps, _ := w.b.Agents(ctx)
	ident := snaps["docs"].IdentTS
	mark := func(field string) {
		t.Helper()
		if err := w.r.HSet(ctx, bus.QuotaKey(w.b.Project()), field, strandedKey+"@gone:1").Err(); err != nil {
			t.Fatal(err)
		}
	}
	// The build's mark alone, an older incarnation of docs, another agent,
	// another build: none is this agent in a told loss (foureyes' probe on
	// 4c-2: a build's mark once silenced every later stranded agent on it).
	mark(bus.HolderLostMark(strandedKey))
	mark(bus.HolderLostAgentMark(strandedKey, "docs", ident-1))
	mark(bus.HolderLostAgentMark(strandedKey, "coder", ident))
	mark(bus.HolderLostAgentMark("v0.33.0.abcdef0123", "docs", ident))
	w.pass()
	if got := strandedOf(w, "docs"); len(got) != 1 {
		t.Fatalf("not this agent's told loss, yet skipped: %q", got)
	}
	// Named in the told loss, as it is now: skipped (master was told there).
	w2 := newStrandedWorld(t, "docs", "boot", strandedKey+"/t1", func(string) bool { return false })
	snaps, _ = w2.b.Agents(ctx)
	if err := w2.r.HSet(ctx, bus.QuotaKey(w2.b.Project()), bus.HolderLostAgentMark(strandedKey, "docs", snaps["docs"].IdentTS), strandedKey+"@gone:1").Err(); err != nil {
		t.Fatal(err)
	}
	w2.pass()
	if got := strandedOf(w2, "docs"); len(got) != 0 {
		t.Fatalf("told twice: %q", got)
	}
}
