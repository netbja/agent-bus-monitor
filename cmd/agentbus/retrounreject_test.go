package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// unrejectBus records RetroUnreject's call; the rest is the real bus.
type unrejectBus struct {
	*bus.Bus
	task string
	n    int
}

func (u *unrejectBus) RetroUnreject(_ context.Context, task string, n int) error {
	u.task, u.n = task, n
	return nil
}

// retro unreject <task> <n> is master's act alone, its arguments checked
// before any write; master's call reaches RetroUnreject with them.
func TestRetroUnrejectCLI(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	u := &unrejectBus{Bus: b}
	proven := errors.New("not proven master's: under coder's terminal")
	run := func(self string, args ...string) (string, error) {
		var out bytes.Buffer
		p := retroPlus(nil, nil, nil)
		p.ProveMaster = func(context.Context) error { return proven }
		err := runRetro(ctx, retroDeps{Bus: u, Self: self, Getenv: emptyEnv, Master: "master", Plus: p}, args, &out)
		return out.String(), err
	}
	for _, args := range [][]string{{"unreject", "t1"}, {"unreject", "t1", "x"}, {"unreject", "t1", "0"}, {"unreject", "T!", "1"}, {"unreject", "t1", "1", "2"}} {
		if _, err := run("master", args...); err == nil || !strings.Contains(err.Error(), "usage: retro unreject") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := run("coder", "unreject", "t1", "1"); err == nil || !strings.Contains(err.Error(), "master's act") {
		t.Fatalf("by coder: %v", err)
	}
	// AGENT_BUS_AGENT=master from coder's process: the holder does not prove it
	if _, err := run("master", "unreject", "cleaning-4", "1"); !errors.Is(err, proven) {
		t.Fatalf("a spoofed master: %v", err)
	}
	if u.task != "" {
		t.Fatal("a refused call reached the bus")
	}
	proven = nil
	out, err := run("master", "unreject", "cleaning-4", "1")
	if err != nil || u.task != "cleaning-4" || u.n != 1 || !strings.Contains(out, "to confirm") {
		t.Fatalf("master: %q %v (%s %d)", out, err, u.task, u.n)
	}
}

// Without a proof to run (ProveMaster nil), unreject refuses: never skipped.
func TestRetroUnrejectNeedsTheProof(t *testing.T) {
	b, _ := dialMain(t)
	u := &unrejectBus{Bus: b}
	var out bytes.Buffer
	err := runRetro(context.Background(), retroDeps{Bus: u, Self: "master", Getenv: emptyEnv, Master: "master", Plus: retroPlus(nil, nil, nil)}, []string{"unreject", "t1", "1"}, &out)
	if err == nil || u.task != "" {
		t.Fatalf("unproven: %v (%s)", err, u.task)
	}
}
