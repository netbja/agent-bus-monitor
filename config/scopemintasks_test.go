package config

import "testing"

// onboarding.scope_min_tasks (onboarding §8.3, the person's answer to Q2): an
// Int, 10 by default, read by the architect's skill through agentbus config
// at each draft; a file value under 1 is refused.
func TestScopeMinTasksKey(t *testing.T) {
	k, ok := Lookup("onboarding.scope_min_tasks")
	if !ok {
		t.Fatal("onboarding.scope_min_tasks not registered")
	}
	if k.Kind != Int || k.Default != 10 || k.Env != "" || !k.MachineOnly || !k.Project || k.Group() != GroupServices || k.Applies() != AppliesRun ||
		k.ReadBy != "the architect's agent-bus-onboard skill (agentbus config; the skill is onboarding step e, not built yet)" {
		t.Fatalf("%+v group %q applies %v", k, k.Group(), k.Applies())
	}
	for _, good := range []int{1, 10, 40} {
		if v, why := k.file(int64(good)); why != "" || v != good {
			t.Errorf("file %d: %v %q", good, v, why)
		}
	}
	for _, bad := range []int64{0, -1} {
		if _, why := k.file(bad); why == "" {
			t.Errorf("file %d accepted", bad)
		}
	}
}
