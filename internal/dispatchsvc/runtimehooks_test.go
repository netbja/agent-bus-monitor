package dispatchsvc

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The dispatcher's runtime reads the hook records (foureyes G13, now in
// RuntimeOn's literal: holder-drain-auto §3.1 A); a runtime with no bus
// reads none, so the judgement takes its hooks for not read.
func TestRuntimeOnSetsTheHooks(t *testing.T) {
	env := func(k string) string {
		if k == "HOME" || k == "XDG_STATE_HOME" || k == "XDG_RUNTIME_DIR" {
			return t.TempDir()
		}
		return ""
	}
	rt, err := RuntimeOn("demo", &bus.Bus{}, env)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Hooks == nil {
		t.Fatal("the dispatcher's runtime reads no hook record")
	}
	rt, err = Runtime("demo", env)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Hooks != nil {
		t.Fatal("a runtime with no bus has a hooks reader")
	}
}
