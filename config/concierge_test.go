package config

import (
	"strings"
	"testing"
	"time"
)

// concierge step 1 (concierge §5.2, §5.3): its context bounds and the
// person stream's retention, with the defaults the spec names; their
// readers come with step 2, which ReadBy says.
func TestConciergeKeys(t *testing.T) {
	for _, c := range []struct {
		name    string
		kind    Kind
		def     any
		applies Applies
	}{
		{"concierge.context_recent", Int, 30, AppliesRun},
		{"concierge.context_read_max", Int, 20, AppliesRun},
		{"concierge.person_maxlen", Int, 2000, AppliesLive},
		{"concierge.person_max_age", Duration, 30 * 24 * time.Hour, AppliesLive},
	} {
		k, ok := Lookup(c.name)
		if !ok {
			t.Errorf("%s: not in the registry", c.name)
			continue
		}
		if k.Kind != c.kind || k.Default != c.def || k.Group() != GroupServices || k.Applies() != c.applies || !strings.Contains(k.ReadBy, "concierge step 2") || !k.MachineOnly {
			t.Errorf("%s: %+v (group %q, applies %v)", c.name, k, k.Group(), k.Applies())
		}
	}
	for _, bad := range []struct {
		key string
		val any
	}{{"concierge.context_recent", int64(0)}, {"concierge.context_read_max", int64(-1)}, {"concierge.person_maxlen", int64(0)}, {"concierge.person_max_age", "0"}} {
		k, _ := Lookup(bad.key)
		if _, why := k.file(bad.val); why == "" {
			t.Errorf("%s = %v accepted", bad.key, bad.val)
		}
	}
}
