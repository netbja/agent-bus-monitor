package bus

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// Without Redis every project is the native broker's: lists, a name that nobody
// created, its creation and its deletion ask Redis for nothing.
func TestWithoutRedis(t *testing.T) {
	paths := nativeHome(t)
	t.Setenv("AGENT_BUS_BROKER_REDIS", "off")
	t.Setenv("AGENT_BUS_BROKER_ACL", "on") // about Redis: says nothing here
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1")
	ctx := context.Background()
	c, err := Connect("")
	if err != nil || !c.Off() {
		t.Fatalf("off %v, %v", c.Off(), err)
	}
	defer c.Close()
	before, err := ProjectNames(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(c, "fresh")
	if err != nil || !b.Unmade() {
		t.Fatalf("unmade %v, %v", b.Unmade(), err)
	}
	if as, err := b.Agents(ctx); len(as) != 0 || err != nil {
		t.Errorf("its agents: %v, %v", as, err)
	}
	if _, err := b.Status(ctx, "coder", "idle", "", AgentIdent{}); err == nil {
		t.Error("a status made a project")
	}
	if n, err := DeleteProject(ctx, c, "fresh"); n != 0 || err != nil {
		t.Errorf("deleting none: %d, %v", n, err)
	}
	if n, left, err := DeleteProjectIfQuiet(ctx, c, "fresh"); n != 0 || len(left) != 0 || err != nil {
		t.Errorf("deleting none, if quiet: %d, %v, %v", n, left, err)
	}
	if _, err := os.Lstat(paths.BrokerFile("fresh")); !os.IsNotExist(err) {
		t.Fatalf("a file before its creation: %v", err)
	}
	for _, del := range []func() error{
		func() error { _, err := DeleteProject(ctx, c, "fresh"); return err },
		func() error {
			if err := ProjectQuiet(ctx, c, "fresh"); err != nil {
				return err
			}
			_, _, err := DeleteProjectIfQuiet(ctx, c, "fresh")
			return err
		},
	} {
		if b, err = Open(c, "fresh"); err != nil {
			t.Fatal(err)
		}
		if _, err := b.ClaimLife(ctx, NewProjectID()); err != nil {
			t.Fatal(err)
		}
		if ps, err := ProjectNames(ctx, c); b.Unmade() || !slices.Contains(ps, "fresh") || err != nil {
			t.Errorf("once made: unmade %v, in %v, %v", b.Unmade(), ps, err)
		}
		if err := del(); err != nil {
			t.Error(err)
		}
		if ps, err := ProjectNames(ctx, c); !slices.Equal(ps, before) || err != nil {
			t.Errorf("once deleted: %v, %v, want %v", ps, err, before)
		}
	}
	if _, err := c.RedisInfo(ctx); !errors.Is(err, ErrRedisOff) {
		t.Errorf("Redis's own facts: %v", err)
	}
	if err := c.Redis().Ping(ctx).Err(); !errors.Is(err, ErrRedisOff) {
		t.Errorf("a ping: %v", err)
	}
	if _, err := Connect("127.0.0.1:1"); err == nil { // a Redis that is named is dialed
		t.Error("--host is not read")
	}
}

// What turning Redis off would hide: its projects that have not moved.
func TestLeftOnRedis(t *testing.T) {
	testredis.Configure(t)
	nativeHome(t, "moved")
	ctx := context.Background()
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	native, err := c.native.projects()
	if err != nil || len(native) == 0 {
		t.Fatalf("%v, %v", native, err)
	}
	for _, p := range []string{native[0], "stayed-behind"} {
		key := p + ":agents"
		if err := c.r.HSet(ctx, key, "x", "{}").Err(); err != nil {
			t.Fatal(err)
		}
		defer c.r.Del(ctx, key)
	}
	t.Setenv("AGENT_BUS_BROKER_REDIS", "off") // asked all the same
	left, err := LeftOnRedis(ctx, os.Getenv)
	if err != nil || !slices.Contains(left, "stayed-behind") || slices.Contains(left, native[0]) {
		t.Errorf("%v, %v", left, err)
	}
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1")
	if _, err := LeftOnRedis(ctx, os.Getenv); err == nil {
		t.Error("a Redis that is down says nothing is left")
	}
}

// Off, a project made under the name of one left on Redis, then on again: both are there,
// it is told, and no deletion takes what Redis has until the two are the same project.
func TestMadeOverAProjectLeftOnRedis(t *testing.T) {
	c, left, moved := nativeAndRedis(t)
	ctx := context.Background()
	was, err := Open(c, left)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := was.ClaimLife(ctx, NewProjectID()); err != nil {
		t.Fatal(err)
	}
	onRedis := func() []string {
		t.Helper()
		keys, err := redisKeys(ctx, c, left)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	kept := onRedis()

	t.Setenv("AGENT_BUS_BROKER_REDIS", "off")
	off, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	made := func() *Bus {
		t.Helper()
		b, err := Open(off, left)
		if err == nil {
			_, err = b.ClaimLife(ctx, NewProjectID())
		}
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := made()
	if hidden, err := Hidden(ctx, off); len(hidden) != 0 || err != nil {
		t.Errorf("off: %v, %v", hidden, err)
	}

	if hidden, err := Hidden(ctx, c); !slices.Equal(hidden, []string{left}) || err != nil {
		t.Errorf("on again: %v, %v, want %s and not %s", hidden, err, left, moved)
	}
	var h *HiddenOnRedis
	for what, del := range map[string]func() error{
		"delete":           func() error { _, err := DeleteProject(ctx, c, left); return err },
		"delete, if quiet": func() error { _, _, err := DeleteProjectIfQuiet(ctx, c, left); return err },
		"the look":         func() error { return ProjectQuiet(ctx, c, left) },
	} {
		if err := del(); !errors.As(err, &h) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := onRedis(); !slices.Equal(got, kept) || b.Unmade() {
		t.Errorf("Redis has %v, not %v; the new one is gone: %v", got, kept, b.Unmade())
	}

	// The way out it names: off, the new one goes alone.
	if _, _, err := DeleteProjectIfQuiet(ctx, off, left); err != nil || !b.Unmade() || !slices.Equal(onRedis(), kept) {
		t.Errorf("%v, unmade %v, Redis has %v", err, b.Unmade(), onRedis())
	}

	// A project that moved has its id on both, and goes from both.
	id, err := was.ProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b, err = Open(off, left); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ClaimLife(ctx, id); err != nil {
		t.Fatal(err)
	}
	if hidden, err := Hidden(ctx, c); len(hidden) != 0 || err != nil {
		t.Errorf("moved: %v, %v", hidden, err)
	}
	if _, _, err := DeleteProjectIfQuiet(ctx, c, left); err != nil || len(onRedis()) != 0 || !b.Unmade() {
		t.Errorf("moved, deleted: %v, Redis has %v", err, onRedis())
	}
}
