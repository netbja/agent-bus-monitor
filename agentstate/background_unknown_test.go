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
		{"no authoritative source", Background{}, Facts{Process: &ProcessFacts{}}, "cannot inspect: its client gives no source of background work to read"},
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
