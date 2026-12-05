package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/setup"
)

// aclEnv is a person's home with broker.acl set to acl.
func aclEnv(t *testing.T, acl string, extra map[string]string) func(string) string {
	t.Helper()
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "agentbus", "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o700)
	os.WriteFile(cfg, []byte("[broker]\nacl = \""+acl+"\"\n"), 0o600)
	env := map[string]string{"HOME": home}
	for k, v := range extra {
		env[k] = v
	}
	return func(k string) string { return env[k] }
}

func noDial(t *testing.T) setup.UsersDialer {
	return func(context.Context, string, string) (setup.ACLUsers, func(), error) {
		t.Error("dialled the broker")
		return nil, nil, errors.New("no")
	}
}

// acl check is the person's (acl-sync §4): under an agent, refused before
// any command runs, any file is read or the broker is dialled; init's end
// says it was not checked.
func TestACLCheckRefusesAnAgent(t *testing.T) {
	getenv := aclEnv(t, "on", map[string]string{"AGENT_BUS_AGENT": "coder"})
	d := liveACLDeps(getenv)
	d.Runner, d.Users = noRunner{t}, noDial(t)
	var out, errw bytes.Buffer
	if code := runACLCmd(context.Background(), []string{"check", "--json"}, d, &out, &errw); code != 1 || !strings.Contains(errw.String(), "the person's act, not coder's") || out.Len() != 0 {
		t.Errorf("exit %d: %q %q", code, out.String(), errw.String())
	}
	if l := initACL(context.Background(), d); len(l) != 1 || !strings.HasPrefix(l[0], "broker ACL: not checked (") {
		t.Errorf("init: %v", l)
	}
}

// broker.acl off: nothing to sync, said, no command run; init says
// nothing. A bad call is the usage.
func TestACLCheckOff(t *testing.T) {
	d := aclDeps{Getenv: aclEnv(t, "off", nil), Runner: noRunner{t}, Users: noDial(t), Refuse: func(context.Context) string { return "" }}
	var out, errw bytes.Buffer
	if code := runACLCmd(context.Background(), []string{"check", "--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var r setup.CheckResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.State != setup.CheckOff || r.Lines == nil {
		t.Errorf("%s: %+v %v", out.String(), r, err)
	}
	out.Reset()
	if code := runACLCmd(context.Background(), []string{"check"}, d, &out, &errw); code != 0 || out.String() != "broker ACL off: nothing to sync\n" {
		t.Errorf("text: %d %q", code, out.String())
	}
	if l := initACL(context.Background(), d); len(l) != 0 {
		t.Errorf("init: %v", l)
	}
	for _, args := range [][]string{nil, {"sync"}, {"check", "--x"}, {"check", "--repo"}} {
		if code := runACLCmd(context.Background(), args, d, &out, &errw); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

// The connection entry: acl is admin's, as setup, backup and restore.
func TestACLIsTheAdminEntry(t *testing.T) {
	if connectEntryOf([]string{"acl", "check"}) != connectEntryOf([]string{"setup"}) {
		t.Error("acl is not the admin entry")
	}
}

// brokerRunner answers setup's two reads: who owns the broker (dir) and
// that it runs.
type brokerRunner struct{ dir string }

func (r brokerRunner) Run(_ context.Context, c setup.Cmd) ([]byte, error) {
	switch {
	case len(c.Args) > 0 && c.Args[0] == "inspect":
		return []byte(r.dir + "\n"), nil
	case len(c.Args) > 0 && c.Args[0] == "ps":
		return []byte("running\n"), nil
	}
	return nil, errors.New("unexpected " + c.Name + " " + strings.Join(c.Args, " "))
}
func (brokerRunner) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }

// fakeUsers is a broker holding users with rules (canonical = as set).
type fakeUsers struct{ rules map[string][]string }

func (f fakeUsers) SetUserPassword(context.Context, string, string) error {
	return errors.New("read only")
}
func (f fakeUsers) SetUser(context.Context, string, string, []string) error {
	return errors.New("read only")
}
func (f fakeUsers) DelUser(context.Context, string) error { return errors.New("read only") }
func (f fakeUsers) SaveACL(context.Context) error         { return errors.New("read only") }
func (f fakeUsers) Probe(_ context.Context, rules []string) (setup.Canon, error) {
	return setup.Canon{Rules: rules}, nil
}
func (f fakeUsers) Users(context.Context) ([]string, error) {
	var out []string
	for u := range f.rules {
		out = append(out, u)
	}
	return out, nil
}
func (f fakeUsers) Rules(_ context.Context, u string) (setup.Canon, bool, error) {
	r, ok := f.rules[u]
	return setup.Canon{Rules: r, On: true, Hashes: []string{"h"}}, ok, nil
}

// The drift, as busmon will read it: the owner checkout found from the
// broker's compose label, the lines in JSON with their digest.
func TestACLCheckJSONDrift(t *testing.T) {
	getenv := aclEnv(t, "on", nil)
	if err := bus.WritePassword(bus.UserPasswordFile(getenv, bus.ACLAdmin), "adm"); err != nil {
		t.Fatal(err)
	}
	owner := t.TempDir()
	live := fakeUsers{rules: map[string][]string{}}
	for _, r := range bus.ACLRoles {
		if r != bus.ACLAgent {
			live.rules[r] = bus.ACLRules(r)
		}
	}
	live.rules["rev:old:reviewer-codex"] = nil
	d := aclDeps{Getenv: getenv, Runner: brokerRunner{dir: owner}, Refuse: func(context.Context) string { return "" }, Build: "b1",
		Users: func(_ context.Context, user, pw string) (setup.ACLUsers, func(), error) {
			if user != bus.ACLAdmin || pw != "adm" {
				t.Errorf("dialled %s/%s", user, pw)
			}
			return live, func() {}, nil
		},
		Projects: func(context.Context, string, string) ([]string, error) { return nil, nil }}
	var out, errw bytes.Buffer
	if code := runACLCmd(context.Background(), []string{"check", "--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var r setup.CheckResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.State != setup.CheckDrift || len(r.Lines) != 2 || r.Lines[0].Kind != "+" || r.Lines[0].User != bus.ACLAgent || r.Lines[0].Auto ||
		r.Lines[1].Kind != "-" || r.Lines[1].User != "rev:old:reviewer-codex" || len(r.Digest) != 16 {
		t.Errorf("%s", out.String())
	}
	if strings.Contains(out.String(), "adm") {
		t.Error("a password printed")
	}
	// Another checkout named: managed from the owner, nothing read.
	out.Reset()
	d.Users = noDial(t)
	if code := runACLCmd(context.Background(), []string{"check", "--repo", t.TempDir()}, d, &out, &errw); code != 0 || out.String() != "managed from "+owner+"\n" {
		t.Errorf("elsewhere: %d %q", code, out.String())
	}
}
