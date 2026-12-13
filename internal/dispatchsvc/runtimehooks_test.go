package dispatchsvc

import (
	"context"
	"io"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/service"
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

// The dispatch service's runtime reads the hook records on its own bus
// (reviewer-codex on holder-drain-auto-1a): Config gives RuntimeOn its Bus, so
// a record written there is read by the runtime it returns.
func TestServiceDispatchConfigRuntimeReadsTheHooks(t *testing.T) {
	testredis.Configure(t)
	root := t.TempDir()
	for k, v := range map[string]string{"HOME": root, "XDG_CONFIG_HOME": root + "/cfg", "XDG_STATE_HOME": root + "/state",
		"XDG_DATA_HOME": root + "/data", "XDG_RUNTIME_DIR": root + "/run"} {
		t.Setenv(k, v)
	}
	if err := os.MkdirAll(root+"/run", 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(r, "rh"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r, b.Project()); _ = r.Close() })
	tasks := []bus.BgTask{{IDHash: bus.BgIDHash("s"), Type: "subagent", Status: "running"}}
	if err := b.WriteBgTasks(context.Background(), "coder", bus.ProcID{PID: 42, Start: 9}, bus.BgTasks{Event: "Stop", Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
	paths := service.Paths{Home: root, ConfigHome: root + "/cfg", StateHome: root + "/state", DataHome: root + "/data"}
	var cfg dispatch.Config
	d := Deps{Bus: b, Getenv: os.Getenv, Paths: paths, Log: io.Discard, Base: dispatch.DefaultConfig(), Manager: cmdtest.NewManager(),
		PopEnd: func(c dispatch.PopRetireConfig, _ dispatch.Runtime) dispatch.PopRetireConfig { return c }}
	h, err := Config(d, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if h.Hooks == nil {
		t.Fatal("the service's runtime reads no hook record")
	}
	if f, ok := h.Hooks("coder", bus.ProcID{PID: 42, Start: 9}); !ok || f.Subagents != 1 {
		t.Fatalf("the service's runtime did not read the record on its bus: %+v %v", f, ok)
	}
}
