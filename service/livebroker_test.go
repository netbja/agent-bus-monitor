package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

func TestATestNeverListsTheLiveBrokersProjects(t *testing.T) {
	p := Paths{DataHome: t.TempDir()}
	t.Setenv(livebroker.Env, livebroker.Value(p.BrokerDir()))
	if got, err := p.BrokerProjects(); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("%v %v", got, err)
	}
}

// Nor does it start, stop or remove the service that serves them: neither with the unit's
// own folder live, nor for a live folder.
func TestATestNeverTouchesTheLiveBrokersService(t *testing.T) {
	home := t.TempDir()
	p := Paths{Home: home, ConfigHome: home + "/c", StateHome: home + "/s", DataHome: home + "/d"}
	calls := 0
	run := func(...string) ([]byte, error) { calls++; return nil, nil }
	sd, ld := Systemd{Run: run, Paths: p}, Launchd{Run: run, Paths: p}
	for name, c := range map[string]struct {
		m    BrokerManager
		unit string
	}{"systemd": {sd, sd.brokerPath()}, "launchd": {ld, ld.brokerPath()}} {
		if err := os.MkdirAll(filepath.Dir(c.unit), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c.unit, []byte("as it was"), 0o600); err != nil {
			t.Fatal(err)
		}
		start := func() error { return c.m.StartBroker(BrokerSpec{Exe: "/x", Paths: p}) }
		t.Setenv(livebroker.Env, livebroker.Value(c.unit))
		for verb, do := range map[string]func() error{"start": start, "stop": c.m.StopBroker, "remove": c.m.RemoveBroker} {
			if err := do(); !errors.Is(err, livebroker.ErrLive) {
				t.Errorf("%s %s: %v", name, verb, err)
			}
		}
		t.Setenv(livebroker.Env, livebroker.Value(p.BrokerDir()))
		if err := start(); !errors.Is(err, livebroker.ErrLive) {
			t.Errorf("%s, for the live folder: %v", name, err)
		}
		if b, err := os.ReadFile(c.unit); string(b) != "as it was" {
			t.Errorf("%s: the unit is %q %v", name, b, err)
		}
	}
	if calls != 0 {
		t.Errorf("the manager was called %d times", calls)
	}
}

// livebroker holds the names of what is here, as it cannot import this package.
func TestTheLiveBrokersNames(t *testing.T) {
	home := t.TempDir()
	p := Paths{Home: home, ConfigHome: home + "/.config", StateHome: home + "/.local/state", DataHome: home + "/.local/share"}
	v := livebroker.Paths(func(k string) string { return map[string]string{"HOME": home}[k] }, false)
	for _, path := range []string{p.BrokerDir(), Systemd{Paths: p}.brokerPath(), Launchd{Paths: p}.brokerPath()} {
		if !strings.Contains(v, `"`+path+`"`) {
			t.Errorf("no %s in %s", path, v)
		}
	}
}

// The real manager knows the broker's service by its name: with a home of its own a test
// has the same one. It is asked nothing that would change it.
func TestARealManagerLeavesTheLiveBrokersServiceAlone(t *testing.T) {
	home := t.TempDir()
	p := Paths{Home: home, ConfigHome: home + "/c", StateHome: home + "/s", DataHome: home + "/d"}
	log, bin := home+"/log", home+"/ctl" // it stands in for systemctl and launchctl
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >>"+log+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]Runner{"command": CommandRunner(bin), "group": GroupRunner(bin)} {
		sd, ld := Systemd{Run: run, Paths: p}, Launchd{Run: run, Paths: p, UID: 1}
		for kind, c := range map[string]struct {
			m    BrokerManager
			unit string
		}{"systemd": {sd, sd.brokerPath()}, "launchd": {ld, ld.brokerPath()}} {
			if err := errors.Join(os.MkdirAll(filepath.Dir(c.unit), 0o700), os.WriteFile(c.unit, []byte("<!-- "+launchdMark+" -->"), 0o600)); err != nil {
				t.Fatal(err)
			}
			for verb, do := range map[string]func() error{"stop": c.m.StopBroker, "remove": c.m.RemoveBroker,
				"start": func() error { return c.m.StartBroker(BrokerSpec{Exe: "/x", Paths: p}) }} {
				_ = do() // a manager may take a refusal for "not there"
				b, _ := os.ReadFile(log)
				for _, call := range strings.Split(string(b), "\n") {
					if (strings.Contains(call, BrokerUnitName) || strings.Contains(call, BrokerLabel)) && !strings.Contains(call, "show") && !strings.Contains(call, "print") {
						t.Errorf("%s, %s %s: %q", name, kind, verb, call)
					}
				}
			}
		}
		if _, err := run("stop", BrokerUnitName); !errors.Is(err, livebroker.ErrLive) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := run("stop", "another.service"); err != nil {
			t.Errorf("%s, another service: %v", name, err)
		}
	}
	if b, err := os.ReadFile(log); !strings.Contains(string(b), "stop another.service") {
		t.Errorf("the stand-in recorded %q %v", b, err)
	}
}
