package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

// A test neither serves the live broker's folder nor makes anything in it.
func TestATestNeverServesTheLiveBroker(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "broker")
	t.Setenv(livebroker.Env, livebroker.Value(dir))
	if s, err := Listen(Config{Dir: dir, Build: "test"}); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("%v %v", s, err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was made: %v", err)
	}
}

// A test never talks to the live broker, and is told at once.
func TestATestNeverCallsTheLiveBroker(t *testing.T) {
	cfg := config(shortDir(t))
	start(t, cfg)
	socket := wire.Socket(cfg.Dir)
	t.Setenv(livebroker.Env, livebroker.Value(cfg.Dir))
	began := time.Now()
	k := client.Open(socket, "demo", "test")
	defer k.Close()
	_, hello := k.Hello(ctx)
	_, ping := client.Ping(ctx, socket, "test")
	a := client.OpenAdmin(socket, "test")
	defer a.Close()
	for name, err := range map[string]error{"a project": hello, "a ping": ping, "the admin": a.Create(ctx, "demo")} {
		if err == nil || !strings.Contains(err.Error(), livebroker.ErrLive.Error()) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d := time.Since(began); d > 2*time.Second {
		t.Errorf("told after %s", d)
	}
}
