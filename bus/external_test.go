package bus

import (
	"slices"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker/external"
)

// Every kind is open to external agents or closed to them by name: a new one is a
// question somebody answers, never a way in.
func TestEveryKindIsOpenOrClosedToExternalAgents(t *testing.T) {
	listed := append(slices.Clone(external.Open), external.Closed...)
	for kind := range keyKinds {
		if n := len(slices.DeleteFunc(slices.Clone(listed), func(k string) bool { return k != kind })); n != 1 {
			t.Errorf("%s is %d times in external.Open and external.Closed", kind, n)
		}
	}
	for _, kind := range listed {
		if _, known := keyKinds[kind]; !known {
			t.Errorf("%s is no kind that bus/ writes", kind)
		}
	}
	for _, kind := range external.Open {
		if aclMasterOnly[kind] || aclDispatcherOnly[kind] || aclPersonOnly[kind] || aclReviewerOnly[kind] {
			t.Errorf("%s has its own writer", kind)
		}
	}
}
