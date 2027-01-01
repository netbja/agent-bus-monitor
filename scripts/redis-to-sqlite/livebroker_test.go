package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

// A move in a test asks the live broker's folder nothing, and never calls its broker.
func TestMoveKeepsOffTheLiveBroker(t *testing.T) {
	paths, d := stopped(t)
	must(t, os.MkdirAll(paths.BrokerDir(), 0o700))
	must(t, os.WriteFile(paths.BrokerFile(demo), nil, 0o600)) // past the refusal: "is there already"
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: wire.Socket(paths.BrokerDir()), Net: "unix"})
	must(t, err)
	defer l.Close()
	t.Setenv(livebroker.Env, livebroker.Value(paths.BrokerDir()))
	if err := move(ctx, nil, demo, t.TempDir(), false, d, &bytes.Buffer{}); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("a move: %v", err)
	}
	if err := withBroker(ctx, paths.BrokerDir(), d.ProcStart, func(*client.Admin) error { return nil }); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("its broker: %v", err)
	}
	must(t, l.SetDeadline(time.Now().Add(200*time.Millisecond)))
	if c, err := l.Accept(); err == nil {
		c.Close()
		t.Error("the live broker was called")
	}
}
