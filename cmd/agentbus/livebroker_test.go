package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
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
