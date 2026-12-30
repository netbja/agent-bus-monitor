package bus

import (
	"flag"
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
)

const manyWriters = "AtOnce|OneIntent|TakeTurns|IdeasBeside|SelfRepairPastRedis|AcceptConcurrent|FirstSubscribeStarts|TestWaitOutboxes"

// With AGENTBUS_TEST_MIRROR=1 every rule that these tests run does each operation on
// the native engine too, and a difference fails the run (bothbrokers.Mirror).
//
// Not run so: the tests where several write at once past these brokers, with the
// scripts of an older agentbus or from a reader that waits. What they wrote between
// the two halves of an operation would pass for a difference.
func TestMain(m *testing.M) {
	os.Exit(func() int {
		if os.Getenv("AGENTBUS_TEST_MIRROR") == "" || os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" {
			return m.Run()
		}
		c, err := Connect(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "mirror:", err)
			return 1
		}
		defer c.Close()
		dir, err := os.MkdirTemp("", "mirror-")
		if err != nil {
			fmt.Fprintln(os.Stderr, "mirror:", err)
			return 1
		}
		var differ atomic.Int64
		mirror := bothbrokers.NewMirror(c.r, dir, func(what string) {
			if differ.Add(1) <= 200 {
				fmt.Fprintln(os.Stderr, "MIRROR", what)
			}
		})
		onRedis = mirror.Broker
		flag.Parse()
		if flag.Lookup("test.skip").Value.String() == "" {
			_ = flag.Set("test.skip", manyWriters)
		}
		code := m.Run()
		fmt.Fprintf(os.Stderr, "mirror: %d differences; %s\n", differ.Load(), mirror.Close())
		if differ.Load() > 0 {
			return 1
		}
		return code
	}())
}
