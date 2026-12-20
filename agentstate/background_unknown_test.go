package agentstate

import (
	"testing"
	"time"
)

// holder-drain-ux, the person: "background work: unknown" must name what was
// checked, or say "cannot inspect". An unknown judgement says which
// authoritative source was not read, or that its client gives none.
func TestUnknownSaysWhatWasChecked(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name string
		bg   Background
		f    Facts
		want string
	}{
		{"no authoritative source", Background{}, Facts{Process: &ProcessFacts{}}, "cannot inspect: its client reports none"},
		{"the process list not read", Background{Authoritative: []string{SourceProcess}}, Facts{}, "unknown: its process list could not be read"},
		{"hooks read, screen not", Background{Authoritative: []string{SourceHooks, SourceScreen}}, Facts{Hooks: &HookFacts{}}, "unknown: its screen could not be read (its hooks were read: none)"},
		{"two not read", Background{Authoritative: []string{SourceHooks, SourceProcess}}, Facts{}, "unknown: its hooks and its process list could not be read"},
	} {
		j := c.bg.Judge(c.f, now)
		if j.State != BackgroundUnknown || j.UnknownWhy() != c.want {
			t.Errorf("%s: state %v, %q, want %q", c.name, j.State, j.UnknownWhy(), c.want)
		}
	}
	if j := (Background{Authoritative: []string{SourceProcess}}).Judge(Facts{Process: &ProcessFacts{}}, now); j.UnknownWhy() != "" {
		t.Errorf("a judgement that is not unknown: %q", j.UnknownWhy())
	}
}

// holder-drain-ux (master's reading of the person's bug): a broker in an
// agent's tree still counts, named by its address as a test broker it can
// stop; without an address it stays a plain process.
func TestBrokerInTreeIsNamed(t *testing.T) {
	now := time.Now()
	bg := Background{Authoritative: []string{SourceProcess}}
	j := bg.Judge(Facts{Process: &ProcessFacts{Procs: []Proc{{Name: "redis-server", Listen: "/tmp/review-x/r.sock", Start: now.Add(-2 * time.Hour)}}}}, now)
	if j.State != BackgroundRunning || j.What() != "redis-server on /tmp/review-x/r.sock 2h, a test broker you can stop" {
		t.Fatalf("state %v what %q", j.State, j.What())
	}
	j = bg.Judge(Facts{Process: &ProcessFacts{Procs: []Proc{{Name: "redis-server"}}}}, now)
	if j.What() != "process 'redis-server'" {
		t.Fatalf("no address: %q", j.What())
	}
}
