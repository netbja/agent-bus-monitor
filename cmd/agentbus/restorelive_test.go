package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/service"
)

// A restore in a test makes no folder beside the live broker's.
func TestRestoreKeepsOffTheLiveBroker(t *testing.T) {
	p := service.Paths{DataHome: t.TempDir()}
	t.Setenv(livebroker.Env, p.BrokerDir())
	if d, err := (nativeRestore{paths: p}).Dir(); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("%q %v", d, err)
	}
	if _, err := os.Lstat(filepath.Dir(p.BrokerDir())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a folder was made: %v", err)
	}
}
