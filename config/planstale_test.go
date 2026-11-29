package config

import (
	"testing"
	"time"
)

// plan.stale_after (plan-lifecycle §A5): how long a plan with no open task,
// or a release tag that closed it, waits for a draft of the next plan before
// plan-stale warns; 24h, the person's, per host, read each pass.
func TestPlanStaleAfterKey(t *testing.T) {
	k, ok := Lookup("plan.stale_after")
	if !ok {
		t.Fatal("plan.stale_after not registered")
	}
	if k.Env != "" || !k.MachineOnly || k.Kind != Duration || k.Default != 24*time.Hour ||
		k.Group() != GroupHealth || k.Applies() != AppliesLive || k.ReadBy != "dispatch (health: plan-stale), each pass" {
		t.Errorf("row %+v (group %q, applies %v)", k, k.Group(), k.Applies())
	}
	for _, bad := range []any{"0", "-1h", "x", int64(6)} {
		if _, why := k.file(bad); why == "" {
			t.Errorf("%#v taken", bad)
		}
	}
	if v, why := k.file("72h"); why != "" || v != 72*time.Hour {
		t.Errorf("72h: %v %q", v, why)
	}
}
