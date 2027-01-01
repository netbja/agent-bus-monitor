package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/service"
)

// A restore in a test makes no folder beside the live broker's.
func TestRestoreKeepsOffTheLiveBroker(t *testing.T) {
	p := service.Paths{DataHome: t.TempDir()}
	t.Setenv(livebroker.Env, livebroker.Value(p.BrokerDir()))
	if d, err := (nativeRestore{paths: p}).Dir(); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("%q %v", d, err)
	}
	if _, err := os.Lstat(filepath.Dir(p.BrokerDir())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a folder was made: %v", err)
	}
}

// No verb of the broker reaches a service manager in a test, and neither does an up.
func TestBrokerVerbsKeepOffTheLiveBroker(t *testing.T) {
	d, m := brokerWorld(t)
	nativeProject(t, d)
	t.Setenv(livebroker.Env, livebroker.Value(d.Paths.BrokerDir()))
	m.Calls = nil
	for _, verb := range []string{"start", "stop", "restart", "remove"} {
		var out bytes.Buffer
		if code := runBroker([]string{verb}, func() brokerDeps { return d }, &out, &out); code != 1 || !strings.Contains(out.String(), livebroker.ErrLive.Error()) {
			t.Errorf("%s = %d: %s", verb, code, &out)
		}
	}
	if err := ensureNativeBroker(d, "demo", io.Discard); err != nil && !errors.Is(err, livebroker.ErrLive) {
		t.Error(err)
	}
	if len(m.Calls) != 0 {
		t.Errorf("the manager was called: %v", m.Calls)
	}
}

// A supervisor in a test takes neither the live one's lock nor the live folder.
func TestSuperviseKeepsOffTheLiveBroker(t *testing.T) {
	p := service.Paths{StateHome: t.TempDir()}
	lock, mine, live := holder.BrokerSupervisorLock(p), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := pidlock.Take(lock) // held: one that is not refused ends there, and supervises nothing
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	was, err := os.ReadFile(lock)
	if err != nil || len(was) == 0 {
		t.Fatalf("%q %v", was, err)
	}
	for name, c := range map[string]struct{ live, dir string }{"the lock": {lock, mine}, "the folder": {live, live}} {
		t.Setenv(livebroker.Env, livebroker.Value(c.live))
		var out bytes.Buffer
		if code := superviseBroker(p, c.dir, &out); code != 1 || !strings.Contains(out.String(), livebroker.ErrLive.Error()) {
			t.Errorf("%s: %d %s", name, code, &out)
		}
		if b, err := os.ReadFile(lock); string(b) != string(was) {
			t.Errorf("%s: the lock has %q %v", name, b, err)
		}
	}
}
