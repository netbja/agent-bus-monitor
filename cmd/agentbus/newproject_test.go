package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/service"
)

// newProjectHome is a machine with a Redis and a native broker that answers, and no
// service manager to ask.
func newProjectHome(t *testing.T) service.Paths {
	t.Helper()
	testredis.Configure(t)
	paths := bustest.NativeHome(t, "other")
	t.Setenv("AGENTBUS_SERVICE_MANAGER", "none")
	return paths
}

func openHere(t *testing.T, project string) (*bus.Conn, *bus.Bus) {
	t.Helper()
	c, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	b, err := bus.Open(c, project)
	if err != nil {
		t.Fatal(err)
	}
	return c, b
}

// up and start make a new project on the native broker, started first; again, it is
// that one.
func TestUpMakesANewProjectNative(t *testing.T) {
	paths := newProjectHome(t)
	var out bytes.Buffer
	started := 0
	running := func() error { started++; return nil }
	for range 2 {
		if err := lifeUp("fresh", nil, running, &out); err != nil {
			t.Fatal(err)
		}
	}
	if started != 1 || strings.Count(out.String(), "a new project, on the native broker") != 1 {
		t.Errorf("the broker asked for %d times, said: %s", started, out.String())
	}
	c, b := openHere(t, "fresh")
	id, err := b.ProjectID(context.Background())
	if !b.Native() || id == "" || err != nil {
		t.Errorf("native %v, id %q, %v", b.Native(), id, err)
	}
	if n, err := c.Redis().Keys(context.Background(), "fresh:*").Result(); len(n) != 0 || err != nil {
		t.Errorf("on Redis: %v %v", n, err)
	}
	if _, err := os.Stat(paths.StateDir("fresh") + "/life"); err != nil {
		t.Error(err)
	}
}

// Where a creation stays on Redis, and where it is refused with nothing made anywhere.
func TestNewProjectElsewhere(t *testing.T) {
	broken := func() error { return errors.New("no service manager") }
	never := func() error { panic("the native broker is started for a project of Redis's") }
	ctx := context.Background()
	for _, k := range []struct {
		name    string
		project string // each its own: Redis is shared
		set     func(t *testing.T, c *bus.Conn)
		running func() error
		err     string
	}{
		{"it is on Redis", "elsewherea", func(t *testing.T, c *bus.Conn) {
			if err := c.Redis().HSet(ctx, "elsewherea:agents", "x", "{}").Err(); err != nil {
				t.Fatal(err)
			}
		}, never, ""},
		{"with broker.acl", "elsewhereb", func(t *testing.T, _ *bus.Conn) { t.Setenv("AGENT_BUS_BROKER_ACL", "on") }, never, ""},
		{"kept there", "elsewhered", func(t *testing.T, _ *bus.Conn) { t.Setenv("AGENT_BUS_BROKER_NEW_PROJECTS", "redis") }, never, ""},
		{"no broker to make it", "elsewherec", nil, broken, "does not run: no service manager; nothing done"},
		{"a kept name", "logs", nil, never, "take another one"},
	} {
		t.Run(k.name, func(t *testing.T) {
			paths := newProjectHome(t)
			c, b := openHere(t, k.project)
			t.Cleanup(func() {
				keys, _ := b.Keys(ctx)
				for _, key := range keys {
					c.Redis().Del(ctx, key)
				}
			})
			if k.set != nil {
				k.set(t, c)
			}
			got, native, err := toCreate(ctx, c, b, os.Getenv, false, k.running)
			if k.err != "" {
				if err == nil || !strings.Contains(err.Error(), k.err) {
					t.Errorf("%v, want %q", err, k.err)
				}
			} else if err != nil || native || got != b {
				t.Errorf("native %v, another bus %v, %v", native, got != b, err)
			}
			if _, err := os.Lstat(paths.BrokerFile(k.project)); !os.IsNotExist(err) {
				t.Errorf("a file: %v", err)
			}
			if id, err := b.ProjectID(ctx); id != "" || err != nil {
				t.Errorf("an id on Redis: %q %v", id, err)
			}
		})
	}
}

// create makes it there too, starts nothing, and a dry run writes nothing.
func TestCreateMakesANewProjectNative(t *testing.T) {
	paths := newProjectHome(t)
	claim := realCreateDeps(&bytes.Buffer{}, &bytes.Buffer{}).Claim
	ctx := context.Background()
	if before, after, err := claim(ctx, "made", true); before != "" || after != "" || err != nil {
		t.Errorf("dry: %q %q %v", before, after, err)
	}
	if _, err := os.Lstat(paths.BrokerFile("made")); !os.IsNotExist(err) {
		t.Errorf("a dry run made it: %v", err)
	}
	before, after, err := claim(ctx, "made", false)
	if before != "" || after == "" || err != nil {
		t.Fatalf("%q %q %v", before, after, err)
	}
	if _, b := openHere(t, "made"); !b.Native() {
		t.Error("it is on Redis")
	}
	if b2, a2, err := claim(ctx, "made", false); b2 != after || a2 != after || err != nil {
		t.Errorf("again: %q %q %v, want %q", b2, a2, err, after)
	}

	t.Setenv("XDG_DATA_HOME", t.TempDir()) // no native broker runs there
	if _, _, err := claim(ctx, "made2", false); err == nil || !strings.Contains(err.Error(), "agentbus broker start") {
		t.Errorf("with no broker: %v", err)
	}
}
