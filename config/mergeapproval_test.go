package config

import (
	"testing"
	"time"
)

// merge.approval_max (merge-ready §6): the person's alone, 30 minutes by
// default, above 0 and at most a day (a used yes is remembered a day).
func TestMergeApprovalMax(t *testing.T) {
	k := mustKey(t, "merge.approval_max")
	if k.Kind != Duration || k.Default != 30*time.Minute || !k.PersonOnly || !k.MachineOnly || k.Env != "" {
		t.Fatalf("the key: %+v", k)
	}
	for raw, ok := range map[any]bool{"30m": true, "24h": true, "1s": true, "24h1s": false, "0s": false, "-5m": false, "soon": false, 30: false} {
		if _, why := k.file(raw); (why == "") != ok {
			t.Errorf("%v: why %q, want ok=%v", raw, why, ok)
		}
	}
}
