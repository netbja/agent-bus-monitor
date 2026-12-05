package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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
func (f fakeUsers) ReRule(context.Context, string, string, []string) error {
	return errors.New("read only")
}
func (f fakeUsers) Audit(context.Context, string, bus.AuditEntry) error {
	return errors.New("read only")
}

// syncUsers is fakeUsers that takes writes: the users set, re-ruled,
// deleted, saved and audited.
type syncUsers struct {
	fakeUsers
	saves  *int
	audits *[]bus.AuditEntry
}

func (f syncUsers) SetUser(_ context.Context, u, _ string, rules []string) error {
	f.rules[u] = rules
	return nil
}
func (f syncUsers) ReRule(_ context.Context, u, _ string, rules []string) error {
	f.rules[u] = rules
	return nil
}
func (f syncUsers) DelUser(_ context.Context, u string) error {
	delete(f.rules, u)
	return nil
}
func (f syncUsers) SaveACL(context.Context) error {
	*f.saves++
	return nil
}
func (f syncUsers) Audit(_ context.Context, _ string, e bus.AuditEntry) error {
	*f.audits = append(*f.audits, e)
	return nil
}

// syncDeps is an ACL-on host owning a broker whose agent user is missing
// and whose master's rules are stale, with rev:old:reviewer-codex live.
func syncDeps(t *testing.T) (aclDeps, syncUsers) {
	t.Helper()
	getenv := aclEnv(t, "on", nil)
	for _, r := range bus.ACLRoles {
		if err := bus.WritePassword(bus.UserPasswordFile(getenv, r), "p-"+r); err != nil {
			t.Fatal(err)
		}
	}
	live := syncUsers{fakeUsers{rules: map[string][]string{}}, new(int), &[]bus.AuditEntry{}}
	for _, r := range bus.ACLRoles {
		if r != bus.ACLAgent {
			live.rules[r] = bus.ACLRules(r)
		}
	}
	live.rules[bus.ACLMaster] = nil
	live.rules["rev:old:reviewer-codex"] = nil
	d := aclDeps{Getenv: getenv, Runner: brokerRunner{dir: t.TempDir()}, Refuse: func(context.Context) string { return "" }, Build: "b1",
		Users:    func(context.Context, string, string) (setup.ACLUsers, func(), error) { return live, func() {}, nil },
		Projects: func(context.Context, string, string) ([]string, error) { return []string{"demo"}, nil }}
	return d, live
}

// acl sync --all (acl-sync §6): a stale digest exits 3 with the fresh drift
// and its digest, nothing written; the confirmed one applies every line,
// saves once, audits each as the person named by --by.
func TestACLSyncAll(t *testing.T) {
	ctx := context.Background()
	d, live := syncDeps(t)
	var out, errw bytes.Buffer
	if code := runACLCmd(ctx, []string{"check", "--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("check: %d %s", code, errw.String())
	}
	var r setup.CheckResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || len(r.Lines) != 3 {
		t.Fatalf("%s %v", out.String(), err)
	}
	out.Reset()
	errw.Reset()
	if code := runACLCmd(ctx, []string{"sync", "--all", "--expect", "0123456789abcdef", "--by", "charlie"}, d, &out, &errw); code != exitDriftChanged ||
		!strings.Contains(errw.String(), "the drift changed since you confirmed") || !strings.Contains(out.String(), "digest "+r.Digest) || *live.saves != 0 {
		t.Fatalf("stale: %d %q %q saves %d", code, out.String(), errw.String(), *live.saves)
	}
	out.Reset()
	errw.Reset()
	if code := runACLCmd(ctx, []string{"sync", "--all", "--expect", r.Digest, "--by", "charlie", "--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("sync: %d %s", code, errw.String())
	}
	var res struct {
		setup.SyncResult
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || len(res.Applied) != 3 || res.Error != "" {
		t.Fatalf("%s %v", out.String(), err)
	}
	if *live.saves != 1 || live.rules[bus.ACLAgent] == nil || live.rules[bus.ACLMaster] == nil {
		t.Errorf("saves %d agent %v master %v", *live.saves, live.rules[bus.ACLAgent], live.rules[bus.ACLMaster])
	}
	if _, ok := live.rules["rev:old:reviewer-codex"]; ok {
		t.Error("the removal not applied")
	}
	refused := 0
	for _, e := range *live.audits {
		switch {
		case e.Outcome == bus.AuditRefused && e.Ref == "0123456789abcdef":
			refused++
		case e.Outcome != bus.AuditOK || e.Actor != "charlie" || e.Typed != "yes" || e.Ref != r.Digest:
			t.Errorf("audit %+v", e)
		}
	}
	if refused != 1 {
		t.Errorf("the stale attempt audited %d times", refused)
	}
	// The text form: each applied line said.
	live.rules[bus.ACLMaster] = nil
	out.Reset()
	runACLCmd(ctx, []string{"check", "--json"}, d, &out, &errw)
	json.Unmarshal(out.Bytes(), &r)
	out.Reset()
	if code := runACLCmd(ctx, []string{"sync", "--all", "--expect", r.Digest}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), "applied: ~ master") {
		t.Errorf("text: %d %q", code, out.String())
	}
}

// acl sync --adds: the automatic reviewer additions only; a missing fixed
// role is left (it waits for the person).
func TestACLSyncAdds(t *testing.T) {
	ctx := context.Background()
	d, live := syncDeps(t)
	var out, errw bytes.Buffer
	if code := runACLCmd(ctx, []string{"sync", "--adds"}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), "nothing to add") {
		t.Errorf("adds: %d %q %q", code, out.String(), errw.String())
	}
	if _, ok := live.rules[bus.ACLAgent]; ok || *live.saves != 0 {
		t.Errorf("--adds added a fixed role: saves %d", *live.saves)
	}
}

// acl sync is the person's too: under an agent, refused before any file is
// read or the broker dialled; a bad call is the usage.
func TestACLSyncRefusesAnAgentAndBadCalls(t *testing.T) {
	ctx := context.Background()
	getenv := aclEnv(t, "on", map[string]string{"AGENT_BUS_AGENT": "coder"})
	d := liveACLDeps(getenv)
	d.Runner, d.Users = noRunner{t}, noDial(t)
	var out, errw bytes.Buffer
	for _, args := range [][]string{{"sync", "--adds"}, {"sync", "--all", "--expect", "0123456789abcdef"}} {
		errw.Reset()
		if code := runACLCmd(ctx, args, d, &out, &errw); code != 1 || !strings.Contains(errw.String(), "the person's act, not coder's") {
			t.Errorf("%v: %d %q", args, code, errw.String())
		}
	}
	d.Refuse = func(context.Context) string { return "" }
	for _, args := range [][]string{{"sync"}, {"sync", "--adds", "--all"}, {"sync", "--all"}, {"sync", "--all", "--expect"}, {"sync", "--adds", "--expect", "x"}, {"sync", "--adds", "--by", "x"}, {"sync", "--all", "--expect", "d", "x"}} {
		if code := runACLCmd(ctx, args, d, &out, &errw); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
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

// The --json and exit contract busmon (2b) reads: a stale digest is exit 3
// with the error and applied [] in JSON; a global block is exit 1 with its
// error; a file left is a warning line in text.
func TestACLSyncContract(t *testing.T) {
	ctx := context.Background()
	d, live := syncDeps(t)
	var out, errw bytes.Buffer
	sync := func(args ...string) (int, syncOut) {
		t.Helper()
		out.Reset()
		errw.Reset()
		code := runACLCmd(ctx, append([]string{"sync"}, args...), d, &out, &errw)
		var o syncOut
		if slices.Contains(args, "--json") {
			if err := json.Unmarshal(out.Bytes(), &o); err != nil {
				t.Fatalf("%v: %s %v", args, out.String(), err)
			}
		}
		return code, o
	}
	code, o := sync("--all", "--expect", "0123456789abcdef", "--json")
	if code != exitDriftChanged || o.Error != setup.ErrDriftChanged.Error() || o.Applied == nil || len(o.Applied) != 0 || !strings.Contains(out.String(), `"applied": []`) || o.Digest == "" {
		t.Errorf("stale: %d %s", code, out.String())
	}
	digest := o.Digest
	live.rules["default"] = nil // the default user on: a global block
	_, o = sync("--all", "--expect", "0123456789abcdef", "--json")
	code, o = sync("--all", "--expect", o.Digest, "--json")
	if code != 1 || !strings.Contains(o.Error, "blocked") || len(o.Applied) != 0 {
		t.Errorf("blocked: %d %s", code, out.String())
	}
	delete(live.rules, "default")
	// A removal whose password file cannot go: applied, saved, said.
	path := bus.ReviewerPasswordFile(d.Getenv, "old", "reviewer-codex")
	if err := bus.WriteReviewerPassword(path, "y"); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	os.Mkdir(path, 0o700)
	os.WriteFile(filepath.Join(path, "x"), nil, 0o600)
	if code, _ := sync("--all", "--expect", digest); code != 0 || !strings.Contains(out.String(), "warning: rev:old:reviewer-codex is deleted from the broker, but its password file is left") {
		t.Errorf("warning: %d %q %q", code, out.String(), errw.String())
	}
}
