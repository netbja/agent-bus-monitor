package dispatchsvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// auto-pop step 2 (spec 2026-12-08-auto-pop-design.md §2, §4): the service's team is the
// installed manifest's pop roles, each with its auto_pop and the profile a
// start uses (its recorded one, else the manifest's); a boot role is never
// in it. The live list and the start are the holder's.

func TestAutoPopTeamOfTheShippedManifest(t *testing.T) {
	m, err := rolecfg.Load("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	team := autoPopTeam(m, map[string]bus.ResumeRecord{
		"docs":     {Session: "0123456789abcdef0123456789abcdef", Profile: "claude-sonnet-auto"},
		"security": {Session: "not a session", Profile: "claude-opus"},
	})
	for _, boot := range m.RolesByTier("boot") {
		if _, ok := team[boot]; ok {
			t.Errorf("boot role %s in the team", boot)
		}
	}
	for _, pop := range m.RolesByTier("pop") {
		r, ok := team[pop]
		if !ok {
			t.Errorf("pop role %s not in the team", pop)
			continue
		}
		own, _ := m.Resolve(pop)
		if r.AutoPop != m.RoleAutoPop(pop) || r.OnApprove != m.RoleAutoPopOnApprove(pop) || r.Profile != own.Profile || r.Provider != own.Provider {
			t.Errorf("%s = %+v, want auto_pop %s, its own profile %s/%s", pop, r, m.RoleAutoPop(pop), own.Profile, own.Provider)
		}
	}
	if team["docs"].Session != "0123456789abcdef0123456789abcdef" || !team["docs"].OnApprove {
		t.Errorf("docs = %+v, want its recorded session and approve on", team["docs"])
	}
	if team["security"].Session != "" {
		t.Errorf("an invalid session was kept: %+v", team["security"])
	}
	if team["deploy"].AutoPop != "off" || team["architect"].AutoPop != "any" {
		t.Errorf("deploy %+v, architect %+v", team["deploy"], team["architect"])
	}
}

// fakeTermHost answers Look and Start; nothing else is called.
type fakeTermHost struct {
	termhost.Host
	terms  []termhost.Term
	silent []termhost.SilentHolder
	starts []termhost.Spec
	order  []string // the looks, fences and starts, as they came
}

func (f *fakeTermHost) Look(context.Context) (termhost.Look, error) {
	f.order = append(f.order, "look")
	return termhost.Look{Terms: f.terms, Answered: 1, Silent: f.silent}, nil
}
func (f *fakeTermHost) Start(_ context.Context, s termhost.Spec) (termhost.Term, error) {
	f.starts, f.order = append(f.starts, s), append(f.order, "start")
	return termhost.Term{}, nil
}

func TestServiceAutoPopHolder(t *testing.T) {
	b := newHolderNoticeBus(t)
	h := &fakeTermHost{terms: []termhost.Term{{ID: "k1/t1", Name: "docs", Alive: true}, {ID: "k1/t2", Name: "architect", Alive: false}}}
	env := map[string]string{}
	c := serviceAutoPop(b, func(k string) string { return env[k] }, h)
	if c.LiveMax != 3 || c.Team == nil || c.Live == nil || c.Start == nil {
		t.Fatalf("config %+v", c)
	}
	live, err := c.Live(context.Background())
	if err != nil || len(live["docs"]) != 1 || live["docs"][0] != "k1/t1" || len(live["architect"]) != 0 {
		t.Fatalf("live %v %v", live, err)
	}
	stop := errors.New("fenced")
	if err := c.Start(context.Background(), "architect", "claude-opus", "", func() error { return stop }); !errors.Is(err, stop) || len(h.starts) != 0 {
		t.Fatalf("a failed fence started: %v %v", err, h.starts)
	}
	h.order = nil
	fence := func() error { h.order = append(h.order, "fence"); return nil }
	if err := c.Start(context.Background(), "architect", "claude-opus", "", fence); err != nil {
		t.Fatal(err)
	}
	if len(h.starts) != 1 || h.starts[0] != (termhost.Spec{Project: b.Project(), Name: "architect", Profile: "claude-opus", Sole: true}) {
		t.Fatalf("starts %+v", h.starts)
	}
	if got := strings.Join(h.order, " "); got != "look fence start" { // the fence is the last thing before the start
		t.Fatalf("order %q", got)
	}
	// Live on any holder, or a holder that gives no answer (a keyless socket
	// too, security N1): nothing started, and which one it was is said.
	if err := c.Start(context.Background(), "docs", "claude-sonnet", "", fence); !errors.Is(err, termhost.ErrRoleLive) || len(h.starts) != 1 {
		t.Fatalf("docs runs: %v, starts %+v", err, h.starts)
	}
	h.silent = []termhost.SilentHolder{{Socket: "/run/h-1.sock", Why: "no key"}}
	if err := c.Start(context.Background(), "architect", "claude-opus", "", fence); !errors.Is(err, termhost.ErrHoldersUnknown) || len(h.starts) != 1 {
		t.Fatalf("a silent holder: %v, starts %+v", err, h.starts)
	}
	if live, err := c.Live(context.Background()); !errors.Is(err, termhost.ErrHoldersUnknown) || live != nil {
		t.Fatalf("live beside a silent holder: %v %v", live, err)
	}
	if off := serviceAutoPop(b, func(k string) string { return env[k] }, nil); off.Start != nil {
		t.Fatal("on with no holder")
	}
}
