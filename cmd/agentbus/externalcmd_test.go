package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

func externalRun(t *testing.T, projects string, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	d := externalDeps{Getenv: os.Getenv, Roles: func() ([]string, error) { return []string{"coder", "watcher"}, nil }}
	code := runExternal(context.Background(), projects, args, d, &out, &errw)
	return code, out.String(), errw.String()
}

// An agent let in works from a home that has no broker: nothing but the pass leads there.
func TestExternalAddThenWorkThenRemove(t *testing.T) {
	paths := bustest.NativeHome(t, "demo")
	t.Setenv("AGENT_BUS_AGENT", "")
	t.Setenv("AGENT_BUS_PASS", "")
	ctx := context.Background()
	code, out, errw := externalRun(t, "demo", "add", "timon")
	if code != 0 || errw != "" || !strings.Contains(out, "timon may take part in demo") || !strings.Contains(out, external.PassPath(paths.ConfigHome, "timon")) {
		t.Fatalf("add: %d %q %q", code, out, errw)
	}
	if _, out, _ := externalRun(t, "", "list"); !strings.Contains(out, "timon") || !strings.Contains(out, "take part") {
		t.Errorf("list: %q", out)
	}
	if who, err := bus.External(os.Getenv); who != "" || err != nil {
		t.Errorf("the person's own terminal: %q, %v", who, err)
	}

	t.Run("as the agent", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", paths.ConfigHome)
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		t.Setenv("AGENT_BUS_AGENT", "timon")
		if who, err := agentcaller.Ancestor(ctx); who != "external/timon" || err != nil {
			t.Errorf("who calls: %q, %v", who, err)
		}
		c, err := bus.Connect("")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if ps, err := bus.ProjectNames(ctx, c); err != nil || len(ps) != 1 || ps[0] != "demo" {
			t.Errorf("projects: %v, %v", ps, err)
		}
		b, err := bus.Open(c, "demo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Status(ctx, "timon", "working", "hello", bus.AgentIdent{}); err != nil {
			t.Error(err)
		}
		if _, err := b.Status(ctx, "coder", "working", "hello", bus.AgentIdent{}); !errors.Is(err, broker.ErrDenied) {
			t.Errorf("in another's name: %v", err)
		}
		if other, err := bus.Open(c, "other"); err == nil {
			if _, err = other.Agents(ctx); !errors.Is(err, broker.ErrDenied) {
				t.Errorf("another project: %v", err)
			}
		}
		if _, err := bus.OpenNew(c, "fresh"); err == nil {
			t.Error("it made a project")
		}
		if code, _, errw := externalRun(t, "demo", "add", "friend"); code == 0 || !strings.Contains(errw, "person's act") {
			t.Errorf("it let another in: %d %q", code, errw)
		}
		if code, _, errw := externalRun(t, "", "list"); code == 0 || !strings.Contains(errw, "timon is an external agent") {
			t.Errorf("its list: %d %q", code, errw)
		}

		// A pass kept elsewhere, and one that is not this agent's.
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("AGENT_BUS_PASS", external.PassPath(paths.ConfigHome, "timon"))
		if who, err := bus.External(os.Getenv); who != "timon" || err != nil {
			t.Errorf("AGENT_BUS_PASS: %q, %v", who, err)
		}
		t.Setenv("AGENT_BUS_AGENT", "coder")
		if _, err := bus.External(os.Getenv); err == nil {
			t.Error("coder took timon's pass")
		}
		t.Setenv("AGENT_BUS_AGENT", "timon")
		t.Setenv("AGENT_BUS_PASS", "/nowhere")
		if _, err := bus.External(os.Getenv); err == nil {
			t.Error("a pass that is not there is no pass at all")
		}
	})

	if code, out, errw := externalRun(t, "", "remove", "timon"); code != 0 || errw != "" {
		t.Fatalf("remove: %d %q %q", code, out, errw)
	}
	if _, err := os.Stat(external.PassPath(paths.ConfigHome, "timon")); err == nil {
		t.Error("the pass is still there")
	}
	if code, _, _ := externalRun(t, "", "remove", "timon"); code == 0 {
		t.Error("removed twice")
	}
	c, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b, err := bus.Open(c, "demo")
	if err != nil {
		t.Fatal(err)
	}
	es, err := b.AuditLast(ctx, 10)
	if err != nil || len(es) != 2 || es[0].Action != "external" || es[0].Target != "timon" {
		t.Errorf("audit: %+v, %v", es, err)
	}
}

func TestExternalRefusals(t *testing.T) {
	paths := bustest.NativeHome(t, "demo")
	t.Setenv("AGENT_BUS_AGENT", "")
	t.Setenv("AGENT_BUS_PASS", "")
	for _, c := range []struct {
		projects string
		args     []string
		code     int
		says     string
	}{
		{"demo", []string{"add", "coder"}, 1, "a role"},
		{"demo", []string{"add", "agentbus"}, 1, "agentbus's own"},
		{"demo", []string{"add", "conductor"}, 1, "agentbus's own"},
		{"demo", []string{"add", "person"}, 1, "the person's name"},
		{"demo", []string{"add", "Ti/mon"}, 1, "invalid agent name"},
		{"", []string{"add", "timon"}, 1, "which project?"},
		{"demo,absent", []string{"add", "timon"}, 1, "needs the native broker"},
		{"demo", []string{"remove", "timon"}, 1, "no external agent"},
		{"demo", []string{"list", "--read"}, 2, "usage"},
		{"demo", []string{"add"}, 2, "usage"},
		{"demo", nil, 2, "usage"},
	} {
		if code, out, errw := externalRun(t, c.projects, c.args...); code != c.code || !strings.Contains(errw, c.says) || out != "" {
			t.Errorf("%v: %d %q %q", c.args, code, out, errw)
		}
	}
	if _, err := os.Stat(external.BookPath(paths.BrokerDir())); err == nil {
		t.Error("a refusal let somebody in")
	}
	if code, out, _ := externalRun(t, "", "list"); code != 0 || !strings.Contains(out, "No external agent") {
		t.Errorf("an empty list: %d %q", code, out)
	}
	if code, out, errw := externalRun(t, "demo", "add", "--read", "timon"); code != 0 || !strings.Contains(out, "may read demo") {
		t.Errorf("--read: %d %q %q", code, out, errw)
	}
}
