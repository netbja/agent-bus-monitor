package dispatchsvc

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A merge yes needs a queue at most two passes old (merge-ready §6 step 4):
// bus.MergeQueueFresh follows the pass's period.
func TestMergeQueueFreshIsTwoPasses(t *testing.T) {
	if bus.MergeQueueFresh != 2*mergeQueueEvery {
		t.Fatalf("bus.MergeQueueFresh %v, want 2 * mergeQueueEvery (%v)", bus.MergeQueueFresh, 2*mergeQueueEvery)
	}
}
