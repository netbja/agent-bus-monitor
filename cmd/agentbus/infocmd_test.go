package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// infoLife is an id as the broker holds one.
var infoLife = bus.NewProjectID()

func infoRig(t *testing.T, f ...projectFixture) (infoDeps, string) {
	d, _, home := projectsHost(t, f...)
	env := d.Env
	d.Env = func(k string) string {
		if k == "XDG_STATE_HOME" {
			return filepath.Join(home, "state")
		}
		return env(k)
	}
	return infoDeps{d, func(context.Context, string) (bus.Life, error) { return bus.Life{}, nil }}, home
}

func infoJSON(t *testing.T, d infoDeps, project string) (projectInfo, string) {
	t.Helper()
	var out, errw bytes.Buffer
	if code := runInfo(context.Background(), project, []string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("info %s: exit %d: %s", project, code, errw.String())
	}
	var i projectInfo
	if err := json.Unmarshal(out.Bytes(), &i); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	return i, errw.String()
}

// The hosts: this one with what runs here, another with what it refreshes, and
// one that only ran it.
func TestInfoHosts(t *testing.T) {
	d, _ := infoRig(t, projectFixture{name: "home", dir: "~/h", services: "+-", recHost: "here", recs: "+-"},
		projectFixture{name: "away", recHost: "vdr", recs: "++"}, projectFixture{name: "seen", recHost: "vdr", recs: "-."}, projectFixture{name: "never"})
	for p, want := range map[string][]projectHost{
		"home": {{"here", []string{"dispatch"}}}, "away": {{"vdr", []string{"dispatch", "missions"}}},
		"seen": {{"vdr", []string{}}}, "never": {},
	} {
		if i, _ := infoJSON(t, d, p); !reflect.DeepEqual(i.Hosts, want) || !i.HostsKnown {
			t.Errorf("%s: %+v (known %v), want %+v", p, i.Hosts, i.HostsKnown, want)
		}
	}
}

// Each read that fails is unknown, never none: the id, the hosts, the keys and
// the current life; the files here are still told.
func TestInfoWhatCannotBeRead(t *testing.T) {
	boom := errors.New("connection refused")
	rig := func() infoDeps {
		d, home := infoRig(t, projectFixture{name: "demo", dir: "~/demo", services: "--", recHost: "here", recs: "--"})
		d.ID = func(string) (string, error) { return "the-id", nil }
		writeAt(t, home, "state/agentbus/demo/run.json", "12345")
		d.Life = func(context.Context, string) (bus.Life, error) { return bus.Life{ID: infoLife}, nil }
		writeAt(t, home, filepath.Join("state/agentbus/demo/history", infoLife, "day.jsonl"), "")
		return d
	}
	good, errs := infoJSON(t, rig(), "demo")
	if good.ID == nil || *good.ID != "the-id" || !good.HostsKnown || good.Sizes.Keys == nil || *good.Sizes.Keys != 1 || good.Sizes.Files != 5 || !good.PastKnown || len(good.Past) != 0 || errs != "" {
		t.Fatalf("all read: %+v, stderr %q", good, errs)
	}
	for name, c := range map[string]struct {
		set func(*infoDeps)
		ok  func(projectInfo) bool
		say string // in the text
	}{
		"the id":    {func(d *infoDeps) { d.ID = func(string) (string, error) { return "", boom } }, func(i projectInfo) bool { return i.ID == nil }, "id         not read"},
		"the hosts": {func(d *infoDeps) { d.Records = func(string) (projectRecords, error) { return projectRecords{}, boom } }, func(i projectInfo) bool { return !i.HostsKnown }, "others not read"},
		"the life": {func(d *infoDeps) {
			d.Life = func(context.Context, string) (bus.Life, error) { return bus.Life{}, boom }
		}, func(i projectInfo) bool { return !i.PastKnown }, "the current one may be among them"},
		"the broker": {func(d *infoDeps) {
			d.Keys = func(context.Context, string) ([]string, error) { return nil, boom }
			d.Life = func(context.Context, string) (bus.Life, error) { return bus.Life{}, boom }
		}, func(i projectInfo) bool {
			return i.ID == nil && !i.HostsKnown && i.Sizes.Keys == nil && !i.PastKnown && i.Broker == "?" && i.State == projectUnknown
		}, "not read keys on the broker"},
	} {
		d := rig()
		c.set(&d)
		if i, errs := infoJSON(t, d, "demo"); !c.ok(i) || i.Sizes.Files != 5 || !strings.Contains(errs, "connection refused") {
			t.Errorf("%s: %+v, stderr %q", name, i, errs)
		}
		var out, errw bytes.Buffer
		if code := runInfo(context.Background(), "demo", nil, d, &out, &errw); code != 0 || !strings.Contains(out.String(), c.say) || !strings.Contains(errw.String(), "connection refused") {
			t.Errorf("%s, in text: exit %d\n%s%s", name, code, out.String(), errw.String())
		}
	}
}

// A name that nothing knows has no id, which is not an id that was not read; a
// folder that cannot be read is an error, not a project with no past.
func TestInfoOfNothing(t *testing.T) {
	d, home := infoRig(t)
	i, _ := infoJSON(t, d, "ghost")
	if i.ID == nil || *i.ID != "" || len(i.Past) != 0 || i.Broker != "absent" {
		t.Errorf("%+v", i)
	}
	for _, args := range [][]string{{"ghost"}, {"--all"}} {
		if code := runInfo(context.Background(), "ghost", args, d, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
			t.Errorf("info %q: exit %d, want 2", args, code)
		}
	}
	writeAt(t, home, "state/agentbus/ghost/history", "a file where the folder should be")
	var out, errw bytes.Buffer
	if code := runInfo(context.Background(), "ghost", []string{"--json"}, d, &out, &errw); code != 1 || out.Len() != 0 || errw.Len() == 0 {
		t.Errorf("an archive that cannot be read: exit %d\n%s%s", code, out.String(), errw.String())
	}
}
