package agentcaller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// An agent of a native project is one: its command is not the person's.
func TestAncestorOfANativeProject(t *testing.T) {
	testredis.Configure(t)
	start, err := dispatch.ProcStart(os.Getppid())
	if err != nil {
		t.Skip(err)
	}
	bustest.NativeHome(t, "nat", broker.Put("agents", broker.T("coder"), broker.T(fmt.Sprintf(`{"pid":%d,"pid_start":%d}`, os.Getppid(), start))))
	if got, err := Ancestor(context.Background()); got != "nat/coder" || err != nil {
		t.Errorf("%q %v", got, err)
	}
	// Without Redis nobody can tell: another project's agent may be there.
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1?max_retries=-1")
	if got, err := Ancestor(context.Background()); err == nil || errors.Is(err, ErrNoAncestry) {
		t.Errorf("%q %v", got, err)
	}
}
