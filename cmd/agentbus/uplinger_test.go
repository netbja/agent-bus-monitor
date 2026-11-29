package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/service"
)

// systemdNamed is the fake manager under systemd's name: linger concerns the
// systemd user manager only.
type systemdNamed struct{ *fakeManager }

func (systemdNamed) Name() string { return "systemd" }

// Linger (resource-limits §12.1 item 5, the person's option 1): up says
// whether it is on; off, --yes enables it and says so, without --yes up
// changes nothing and names the two ways; a refused enable is said and up
// goes on. It never disables linger.
func TestUpLinger(t *testing.T) {
	for _, c := range []struct {
		name, state string
		yes         bool
		enableErr   error
		want        string
		enabled     bool
	}{
		{"on", "yes", false, nil, "linger: enabled\n", false},
		{"on, --yes", "yes", true, nil, "linger: enabled\n", false},
		{"off", "no", false, nil, "linger: disabled; run: agentbus up --yes (or loginctl enable-linger $USER)\n", false},
		{"off, --yes", "no", true, nil, "linger: enabled (by --yes)\n", true},
		{"off, --yes, refused", "no", true, errors.New("Access denied (polkit)"), "linger: disabled: loginctl enable-linger failed: Access denied (polkit); run it yourself: loginctl enable-linger $USER\n", true},
		{"unknown", "", true, nil, "linger: unknown (loginctl did not say)\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			enabled := false
			d := upDeps{Linger: func() string { return c.state }, EnableLinger: func() error { enabled = true; return c.enableErr }}
			var out bytes.Buffer
			upLinger(d, systemdNamed{newFakeManager()}, c.yes, &out)
			if out.String() != c.want || enabled != c.enabled {
				t.Fatalf("out %q (want %q), enable called %v", out.String(), c.want, enabled)
			}
		})
	}
	// Not the systemd user manager (launchd, none), or no reader: nothing said.
	var out bytes.Buffer
	upLinger(upDeps{Linger: func() string { return "no" }, EnableLinger: func() error { t.Fatal("enabled"); return nil }}, newFakeManager(), true, &out)
	upLinger(upDeps{}, systemdNamed{newFakeManager()}, true, &out)
	if out.Len() != 0 {
		t.Fatalf("out %q", out.String())
	}
}

// up runs it after the services, --yes or -y read from its own arguments,
// and a refused enable fails nothing.
func TestUpRunsLinger(t *testing.T) {
	for _, yes := range []string{"--yes", "-y"} {
		work, _, _, _, deps := upFixture(t)
		u := withServices(t, &deps)
		deps.Services = func() (service.Manager, string) { return systemdNamed{u.m}, "" }
		enabled := 0
		deps.Linger = func() string { return "no" }
		deps.EnableLinger = func() error { enabled++; return errors.New("Access denied") }
		var out, errw bytes.Buffer
		if code := runUp([]string{"demo", work, yes}, deps, &out, &errw); code != 0 {
			t.Fatalf("%s: up = %d: %s", yes, code, errw.String())
		}
		if enabled != 1 || !strings.Contains(out.String(), "linger: disabled: loginctl enable-linger failed: Access denied") {
			t.Fatalf("%s: enabled %d, out %q", yes, enabled, out.String())
		}
	}
}

// loginctl never asks for a password: polkit's refusal is said instead.
func TestLingerArgv(t *testing.T) {
	if got := strings.Join(lingerArgv("ada"), " "); got != "--no-ask-password enable-linger ada" {
		t.Fatalf("%q", got)
	}
}
