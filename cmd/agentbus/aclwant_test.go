package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/setup"
)

// wantHome is an ACL-on home naming reviewer-codex, with project demo's
// template, the broker owned by a checkout holding a roles manifest, and no
// password file at all.
func wantHome(t *testing.T) (aclDeps, string) {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	getenv := func(k string) string { return env[k] }
	cfg := filepath.Join(home, ".config", "agentbus", "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o700)
	os.WriteFile(cfg, []byte("[broker]\nacl = \"on\"\nreviewers = [\"reviewer-codex\"]\n"), 0o600)
	tpl := filepath.Join(rolecfg.ProjectsDir(getenv), "demo.toml")
	os.MkdirAll(filepath.Dir(tpl), 0o700)
	os.WriteFile(tpl, []byte(""), 0o600)
	owner := t.TempDir()
	os.WriteFile(filepath.Join(owner, "roles.toml"), []byte("schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"test\"\n[roles.coder]\ntier = \"boot\"\n"), 0o644)
	d := aclDeps{Getenv: getenv, Runner: brokerRunner{dir: owner}, Users: noDial(t),
		Refuse: func(context.Context) string { return "refused: the person's act, not coder's" }}
	return d, owner
}

// acl want (acl-sync §7): every fixed role with the binary's rules, and the
// reviewer users with theirs, raw; no broker dialled, no password file read,
// so an agent (or the unattended updater) may ask it.
func TestACLWant(t *testing.T) {
	d, _ := wantHome(t)
	var out, errw bytes.Buffer
	if code := runACLCmd(context.Background(), []string{"want", "--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var got setup.ACLWantOut
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	byName := map[string]setup.ACLWantUser{}
	var names []string
	for _, u := range got.Users {
		byName[u.Name] = u
		names = append(names, u.Name)
	}
	for _, r := range bus.ACLRoles {
		if u, ok := byName[r]; !ok || !u.Fixed || !slices.Equal(u.Rules, bus.ACLRules(r)) {
			t.Errorf("%s: %+v", r, u)
		}
	}
	for _, role := range []string{"reviewer-codex", bus.ReviewerAnonymous} {
		name := bus.ReviewerUser("demo", role)
		if u, ok := byName[name]; !ok || u.Fixed || !slices.Equal(u.Rules, bus.ReviewerACLRules("demo", role)) {
			t.Errorf("%s: %+v", name, u)
		}
	}
	if len(names) != len(bus.ACLRoles)+2 || !slices.IsSorted(names) {
		t.Errorf("users %v", names)
	}
	// The text form: one line per user, its rules after its name.
	out.Reset()
	if code := runACLCmd(context.Background(), []string{"want"}, d, &out, &errw); code != 0 {
		t.Fatalf("text: exit %d: %s", code, errw.String())
	}
	if !strings.Contains(out.String(), "ping -@all +ping\n") || strings.Count(out.String(), "\n") != len(names) {
		t.Errorf("text:\n%s", out.String())
	}
	// Bad calls: the usage.
	for _, args := range [][]string{{"want", "--adds"}, {"want", "--expect", "x"}, {"want", "--repo"}} {
		if code := runACLCmd(context.Background(), args, d, io.Discard, io.Discard); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

// Fail closed: reviewers named and no owner checkout known (no compose
// label) is an error, never the working directory's manifest nor a want
// without the reviewer users; --repo names the manifest.
func TestACLWantNeedsTheManifest(t *testing.T) {
	d, owner := wantHome(t)
	d.Runner = brokerRunner{dir: ""}
	var out, errw bytes.Buffer
	if code := runACLCmd(context.Background(), []string{"want", "--json"}, d, &out, &errw); code != 1 || out.Len() != 0 || !strings.Contains(errw.String(), "owner checkout is unknown") {
		t.Fatalf("exit %d: %q %q", code, out.String(), errw.String())
	}
	if _, err := aclWantJSON(context.Background(), d, ""); err == nil {
		t.Fatal("aclWantJSON: no error")
	}
	if b, err := aclWantJSON(context.Background(), d, owner); err != nil || !strings.Contains(string(b), "rev:demo:reviewer-codex") {
		t.Fatalf("--repo: %v %s", err, b)
	}
	// A manifest that cannot be read: an error too.
	os.Remove(filepath.Join(owner, "roles.toml"))
	if code := runACLCmd(context.Background(), []string{"want", "--repo", owner}, d, &out, &errw); code != 1 || out.Len() != 0 {
		t.Fatalf("no manifest: exit %d: %q", code, out.String())
	}
}

// agentbus update's real deps read broker.acl and carry this build's want:
// without them the unattended updater would install an ACL change unseen.
func TestRealUpdateDepsACL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfg := filepath.Join(home, ".config", "agentbus", "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o700)
	d := realUpdateDeps("", io.Discard, io.Discard)
	if d.BrokerACL == nil || d.ACLWant == nil {
		t.Fatalf("BrokerACL %v, ACLWant %v", d.BrokerACL != nil, d.ACLWant != nil)
	}
	for acl, want := range map[string]bool{"on": true, "off": false} {
		os.WriteFile(cfg, []byte("[broker]\nacl = \""+acl+"\"\n"), 0o600)
		if got := d.BrokerACL(); got != want {
			t.Errorf("broker.acl %s: BrokerACL %v", acl, got)
		}
	}
}
