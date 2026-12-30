package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

const demo = "migdemo"

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// world is a project on Redis with a record of each type, written as agentbus does.
func world(t *testing.T) (*redis.Client, *redisbroker.Broker) {
	t.Helper()
	testredis.Configure(t)
	c, err := bus.Connect("")
	must(t, err)
	r := c.Redis()
	clean := func() { bus.DeleteProject(ctx, c, demo) }
	clean()
	t.Cleanup(func() { clean(); c.Close() })
	b := redisbroker.New(r, demo)
	keep := broker.AppendOptions{Keep: broker.KeepAll}
	ws := []broker.Write{
		broker.Set("project-id", broker.T(strings.Repeat("a", 32)), 0), broker.Set("pause", broker.T(""), time.Hour),
		broker.Put("board", broker.T("t1"), broker.T("é\n\"x\"\x00")), broker.Put("board", broker.T("t2"), broker.T("")),
		broker.AddMember("set", "one"), broker.AddMember("set", "two"), broker.AddDated("dated", "m"),
		broker.Push("list", broker.T("b")), broker.Push("list", broker.T("a")), broker.Push("list", broker.T("b")),
	}
	for range 1005 {
		ws = append(ws, broker.Append("cmd", keep, broker.F("a", "1")))
	}
	_, err = b.Apply(ctx, broker.Change{Writes: ws})
	must(t, err)
	return r, b
}

// The command leaves Redis and its folder as they were.
func TestRehearsal(t *testing.T) {
	r, _ := world(t)
	before, err := bothbrokers.ReadRedis(ctx, r, demo)
	must(t, err)
	dir := t.TempDir()
	call := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := run(ctx, append([]string{"--dir", dir}, args...), &out, &out)
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Errorf("%v: left %v", args, left)
		}
		return code, out.String()
	}
	if code, out := call(demo); code != 0 || !strings.Contains(out, demo+": OK, 7 records, 1005 journal entries, 0 not confirmed") {
		t.Errorf("%d %s", code, out)
	}
	after, err := bothbrokers.ReadRedis(ctx, r, demo)
	must(t, err)
	if d := bothbrokers.Differences(before, after); len(d) > 0 {
		t.Errorf("Redis changed: %v", d)
	}
	if code, out := call("absent"); code != 1 || !strings.Contains(out, "it is not on this Redis") {
		t.Errorf("%d %s", code, out)
	}
	for _, args := range [][]string{{}, {"--all", demo}, {"Bad*"}} {
		if code, _ := call(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	for what, hurt := range map[string]func(){
		"not UTF-8": func() { r.HSet(ctx, demo+":bad", "f", "\xff") },
		"twice":     func() { r.XAdd(ctx, &redis.XAddArgs{Stream: demo + ":bad", Values: []string{"a", "1", "a", "2"}}) },
		"no time":   func() { r.ZAdd(ctx, demo+":bad", redis.Z{Score: 1.5, Member: "m"}) },
	} {
		r.Del(ctx, demo+":bad")
		hurt()
		if code, out := call(demo); code != 1 || !strings.Contains(out, demo+":bad: ") || !strings.Contains(out, what) {
			t.Errorf("%s: %d %s", what, code, out)
		}
	}
	// A copy that stays is named, and the last line does not deny it.
	r.Del(ctx, demo+":bad")
	defer func() { removeAll = os.RemoveAll }()
	removeAll = func(p string) error { return errors.Join(os.RemoveAll(p), errors.New("held")) }
	if code, out := call(demo); code != 1 || !strings.Contains(out, "is left: "+dir) || strings.Contains(out, "are deleted") {
		t.Errorf("a copy left: %d %s", code, out)
	}
}
