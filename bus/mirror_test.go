package bus

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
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
		// As the default user, whatever broker.acl says here: a disposable broker has
		// none of this host's (testredis.Configure).
		c, err := connectAs(context.Background(), os.Getenv, os.Getenv("AGENTBUS_TEST_REDIS_URL"), "")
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

// The mirror runs, and compares, where broker.acl is on: no login of this host's goes
// to the disposable broker, which would refuse it.
func TestMirrorWithTheACLOn(t *testing.T) {
	testredis.Configure(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, u := range []string{ACLBusmon, ACLAgent, ACLMaster} {
		if err := os.WriteFile(UserPasswordFile(os.Getenv, u), []byte("REDIS_PASSWORD=this-hosts\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(brokerACLEnv(t), "on")
	t.Setenv("AGENTBUS_TEST_MIRROR", "1")
	out, err := exec.Command(os.Args[0], "-test.run", "^TestCheckback$").CombinedOutput()
	if err != nil || !regexp.MustCompile(`mirror: 0 differences; [1-9][0-9]* operations on both`).Match(out) {
		t.Fatalf("%v\n%s", err, out)
	}
}
