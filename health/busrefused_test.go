package health

import (
	"strings"
	"testing"
)

// codex-sandbox-network part 2 (§4): a warn naming each agent whose fresh
// observation shows its bus calls refused by its sandbox, with how long; ok
// otherwise; unknown with no fresh observation.
func TestEvaluateBusRefused(t *testing.T) {
	now := int64(10_000_000_000)
	ev := []BusRefusedEvidence{
		{Agent: "reviewer-codex", Since: now - 4*60_000, Fresh: true},
		{Agent: "coder", Fresh: true},
		{Agent: "docs", Since: now - 60_000, Fresh: false}, // aged out: not judged
	}
	out := EvaluateBusRefused(ev, now)
	if out.Status != Warn || !strings.Contains(out.Detail, "reviewer-codex 4 min") || strings.Contains(out.Detail, "docs") || strings.Contains(out.Detail, "coder") {
		t.Fatalf("%+v", out)
	}
	if out := EvaluateBusRefused(ev[1:], now); out.Status != OK {
		t.Fatalf("no refusal: %+v", out)
	}
	if out := EvaluateBusRefused(ev[2:], now); out.Status != Unknown {
		t.Fatalf("nothing fresh: %+v", out)
	}
	if d, ok := ByID("bus-refused"); !ok || d.PlaceOf(Record{Status: Warn}, Warn) != PlaceForYou {
		t.Fatalf("catalogue: %+v %v", d, ok)
	}
}
