package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// acl-sync spec §10: Plan, pure, table-driven.

// fixedWant is every fixed role, canonical form = its rules (the fake's).
func fixedWant(extra ...WantUser) ACLWant {
	var w ACLWant
	for _, r := range bus.ACLRoles {
		w.Users = append(w.Users, WantUser{Name: r, Rules: bus.ACLRules(r), Canon: bus.ACLRules(r), Fixed: true})
	}
	return ACLWant{Users: append(w.Users, extra...)}
}

func revWant(p, role string) WantUser {
	r := bus.ReviewerACLRules(p, role)
	return WantUser{Name: bus.ReviewerUser(p, role), Rules: r, Canon: r}
}

// liveOf is want as the broker holds it, on.
func liveOf(w ACLWant) []LiveUser {
	var out []LiveUser
	for _, u := range w.Users {
		out = append(out, LiveUser{Name: u.Name, Canon: Canon{Rules: u.Canon, On: true, Hashes: []string{"h"}}})
	}
	return out
}

func lineOf(d Drift, user string) (DriftLine, bool) {
	for _, l := range d.Lines {
		if l.User == user {
			return l, true
		}
	}
	return DriftLine{}, false
}

func TestPlanKinds(t *testing.T) {
	want := fixedWant(revWant("demo", "reviewer-codex"), revWant("demo", bus.ReviewerAnonymous))
	live := liveOf(want)
	// agent's rules drift; rev:demo:- and master are missing; a stale
	// reviewer user, default (off), an unknown user and a leftover probe.
	for i := range live {
		if live[i].Name == bus.ACLAgent {
			live[i].Rules = append(slices.Clone(live[i].Rules[:len(live[i].Rules)-1]), "~*:extra")
		}
	}
	live = slices.DeleteFunc(live, func(l LiveUser) bool { return l.Name == "rev:demo:-" || l.Name == bus.ACLMaster })
	live = append(live,
		LiveUser{Name: "rev:old:reviewer-codex", Canon: Canon{On: true}},
		LiveUser{Name: "default", Canon: Canon{On: false, NoPass: true}},
		LiveUser{Name: "a\nb", Canon: Canon{On: true}},
		LiveUser{Name: "aclsync-probe-0123456789abcdef"},
	)
	d := Plan(want, live, ActiveProjects{}, "b1")
	got := map[string]string{}
	for _, l := range d.Lines {
		got[l.User] = l.Kind
	}
	wantKinds := map[string]string{
		bus.ACLAgent: DriftRules, "rev:demo:-": DriftAdd, bus.ACLMaster: DriftAdd,
		"rev:old:reviewer-codex": DriftRemove, "a\nb": DriftUnknown, "aclsync-probe-0123456789abcdef": DriftUnknown,
	}
	if len(got) != len(wantKinds) {
		t.Errorf("lines %v", got)
	}
	for u, k := range wantKinds {
		if got[u] != k {
			t.Errorf("%q: %q, want %q", u, got[u], k)
		}
	}
	if l, _ := lineOf(d, "rev:demo:-"); !l.Auto {
		t.Error("a reviewer addition is not automatic")
	}
	if l, _ := lineOf(d, bus.ACLMaster); l.Auto {
		t.Error("a missing fixed role is automatic")
	}
	if l, _ := lineOf(d, bus.ACLAgent); !strings.Contains(l.Detail, "+"+bus.ACLRules(bus.ACLAgent)[len(bus.ACLRules(bus.ACLAgent))-1]) || !strings.Contains(l.Detail, "-~*:extra") {
		t.Errorf("agent's detail %q", l.Detail)
	}
	if len(d.Blocked) != 0 {
		t.Errorf("blocked %v", d.Blocked)
	}
	if s := d.Summary(); s != "ACL out of sync: +2 to add, -1 to remove, ~1 rules to update, ?2 unknown" {
		t.Errorf("summary %q", s)
	}
	// Names (S5): an arbitrary live name is escaped, never two lines.
	txt := strings.Join(d.Text(), "\n")
	if !strings.Contains(txt, `? "a\nb" ? (unknown)`) || strings.Count(txt, "\n") != len(d.Text())-1 {
		t.Errorf("text:\n%s", txt)
	}
	// In sync: nothing.
	if d := Plan(want, liveOf(want), ActiveProjects{}, "b1"); len(d.Lines) != 0 || len(d.Blocked) != 0 || d.Summary() != "ACL in sync" {
		t.Errorf("in sync: %+v", d)
	}
}

// default and a fixed role are never removed; default on is a global block.
func TestPlanNeverRemovesFixedOrDefault(t *testing.T) {
	want := ACLWant{Users: []WantUser{{Name: bus.ACLAdmin, Fixed: true}}}
	live := []LiveUser{{Name: bus.ACLAdmin, Canon: Canon{On: true}}, {Name: bus.ACLAgent, Canon: Canon{On: true}}, {Name: "default", Canon: Canon{On: true}}}
	d := Plan(want, live, ActiveProjects{}, "b")
	for _, l := range d.Lines {
		if l.Kind == DriftRemove {
			t.Errorf("removed %s", l.User)
		}
	}
	if l, ok := lineOf(d, bus.ACLAgent); !ok || l.Kind != DriftUnknown {
		t.Errorf("an unwanted fixed role: %+v", l)
	}
	if len(d.Blocked) != 1 || !strings.Contains(d.Blocked[0], "default user is on") {
		t.Errorf("blocked %v", d.Blocked)
	}
}

// The guard blocks removals only; an unread guard blocks them too.
func TestPlanGuardBlocksRemovalsOnly(t *testing.T) {
	want := fixedWant(revWant("demo", "reviewer-codex"))
	live := liveOf(fixedWant())
	live[1].Rules = nil // a ~
	live = append(live, LiveUser{Name: "rev:gone:reviewer-codex", Canon: Canon{On: true}})
	for _, a := range []ActiveProjects{{Untemplated: []string{"gone"}}, {Err: errors.New("io")}} {
		d := Plan(want, live, a, "b")
		for _, l := range d.Lines {
			if (l.Kind == DriftRemove) != (l.Blocked != "") {
				t.Errorf("%+v: %+v", a, l)
			}
		}
	}
	d := Plan(want, live, ActiveProjects{}, "b")
	if l, _ := lineOf(d, "rev:gone:reviewer-codex"); l.Kind != DriftRemove || l.Blocked != "" {
		t.Errorf("unguarded removal %+v", l)
	}
}

// The digest is stable over the live order and changes with any line, any
// wanted rule of a line, and the build (S1).
func TestPlanDigest(t *testing.T) {
	want := fixedWant(revWant("demo", "reviewer-codex"))
	live := liveOf(fixedWant())
	base := Plan(want, live, ActiveProjects{}, "b1").Digest
	rev := slices.Clone(live)
	slices.Reverse(rev)
	if Plan(want, rev, ActiveProjects{}, "b1").Digest != base {
		t.Error("the live order changes the digest")
	}
	if Plan(want, live, ActiveProjects{}, "b2").Digest == base {
		t.Error("the build does not change it")
	}
	if Plan(want, append(slices.Clone(live), LiveUser{Name: "rev:x:-", Canon: Canon{On: true}}), ActiveProjects{}, "b1").Digest == base {
		t.Error("a line does not change it")
	}
	w2 := fixedWant(revWant("demo", "reviewer-codex"))
	last := &w2.Users[len(w2.Users)-1]
	last.Canon = append(slices.Clone(last.Canon), "+get")
	if Plan(w2, live, ActiveProjects{}, "b1").Digest == base {
		t.Error("a wanted rule does not change it")
	}
	if len(base) != 16 {
		t.Errorf("digest %q", base)
	}
	// Two drifts alike but for what the live user holds (its detail): the
	// person confirmed one, not the other (security r1 F1).
	l1, l2 := slices.Clone(live), slices.Clone(live)
	l1[0].Flags, l2[0].Flags = []string{"a"}, []string{"b"}
	if Plan(want, l1, ActiveProjects{}, "b1").Digest == Plan(want, l2, ActiveProjects{}, "b1").Digest {
		t.Error("the detail does not change it")
	}
}

// The automatic-addition invariant (S4, reviewer-codex r2): Want from a
// hostile config and template folder holds only rev:<ValidName>:<ValidName
// or -> users with the binary's rules; a missing admin is blocked, a
// missing agent a + that is not automatic.
func TestPlanAutoInvariant(t *testing.T) {
	in, _, _, _ := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex", "master", "concierge", "watcher", "admin", "agent"]`, "demo")
	dir := rolecfg.ProjectsDir(in.Getenv)
	for _, n := range []string{"evil..", "Up", "a:b"} {
		os.WriteFile(filepath.Join(dir, n+".toml"), nil, 0o600)
	}
	m, err := rolecfg.Load(filepath.Join(in.Repo, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := Want(in.Getenv, m)
	if err != nil {
		t.Fatal(err)
	}
	for i := range w.Users {
		w.Users[i].Canon = w.Users[i].Rules
	}
	d := Plan(w, nil, ActiveProjects{}, "b")
	var auto []string
	for _, l := range d.Lines {
		if l.Kind == DriftAdd && l.Auto {
			auto = append(auto, l.User)
		}
	}
	// admin and agent as reviewer role names are rev: users like any other
	// (acl on makes them so too): weaker than any agent, never the role.
	if !slices.Equal(auto, []string{"rev:demo:-", "rev:demo:admin", "rev:demo:agent", "rev:demo:reviewer-codex"}) {
		t.Errorf("automatic additions %v", auto)
	}
	if _, ok := lineOf(d, bus.ACLAdmin); ok || len(d.Blocked) != 1 || !strings.Contains(d.Blocked[0], "admin missing") {
		t.Errorf("admin: %v", d.Blocked)
	}
	if l, ok := lineOf(d, bus.ACLAgent); !ok || l.Kind != DriftAdd || l.Auto {
		t.Errorf("agent: %+v", l)
	}
	// An invalid name: the setting is refused as a whole, no reviewer user.
	reviewerWorld(t, in, `["reviewer-codex", "Bad Name"]`, "demo")
	if w, err := Want(in.Getenv, m); err != nil || len(w.Users) != len(bus.ACLRoles) {
		t.Errorf("an invalid reviewer name: %v %v", w.Users, err)
	}
	// A wanted user whose rules are not the binary's is never automatic.
	odd := revWant("demo", "auditor")
	odd.Rules = []string{"+@all", "~*"}
	if autoAddition(odd) {
		t.Error("foreign rules automatic")
	}
	for _, role := range []string{bus.ACLMaster, bus.ConciergeAgent} {
		if autoAddition(revWant("demo", role)) {
			t.Errorf("rev:demo:%s automatic", role)
		}
	}
}

// The flag compared is the Want's; a nopass user's ~ is blocked.
func TestPlanFlagAndNoPass(t *testing.T) {
	want := fixedWant()
	live := liveOf(want)
	if d := Plan(want, live, ActiveProjects{}, "b"); len(d.Lines) != 0 {
		t.Errorf("on, same rules: %+v", d.Lines)
	}
	live[2].On = false
	d := Plan(want, live, ActiveProjects{}, "b")
	if l, _ := lineOf(d, live[2].Name); l.Kind != DriftRules || l.Detail != "+on" {
		t.Errorf("off: %+v", l)
	}
	live[2].On, live[2].NoPass, live[2].Rules = true, true, nil
	d = Plan(want, live, ActiveProjects{}, "b")
	if l, _ := lineOf(d, live[2].Name); l.Kind != DriftRules || !strings.Contains(l.Blocked, "nopass") {
		t.Errorf("nopass: %+v", l)
	}
}

// GETUSER's reply, RESP2 and RESP3 alike.
func TestCanonOfBothProtocols(t *testing.T) {
	sel := []any{"commands", "-@all +xadd", "keys", "%W~demo:outbox:r", "channels", ""}
	resp2 := []any{"flags", []any{"on", "sanitize-payload"}, "passwords", []any{"h1"}, "commands", "-@all +ping",
		"keys", "~a:* ~b", "channels", "", "databases", "alldbs", "selectors", []any{sel}}
	resp3 := map[any]any{"flags": []any{"on", "sanitize-payload"}, "passwords": []any{"h1"}, "commands": "-@all +ping",
		"keys": "~a:* ~b", "channels": "", "databases": "alldbs", "selectors": []any{map[any]any{"commands": "-@all +xadd", "keys": "%W~demo:outbox:r", "channels": ""}}}
	a, err := canonOf(resp2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonOf(resp3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-@all", "+ping", "~a:*", "~b", "databases=alldbs", "(-@all +xadd %W~demo:outbox:r)"}
	if !slices.Equal(a.Rules, want) || !slices.Equal(b.Rules, want) || !a.On || a.NoPass || !slices.Equal(a.Hashes, []string{"h1"}) {
		t.Errorf("%+v\n%+v", a, b)
	}
	if !slices.Equal(a.Flags, []string{"sanitize-payload"}) || !slices.Equal(b.Flags, a.Flags) {
		t.Errorf("other flags: %v %v", a.Flags, b.Flags)
	}
	if c, _ := canonOf([]any{"flags", []any{"off", "nopass"}}); c.On || !c.NoPass || c.Flags != nil {
		t.Errorf("flags %+v", c)
	}
	for _, bad := range []any{"x", []any{"flags"}, []any{1, "x"}, map[any]any{"commands": 3}, []any{"selectors", "x"}} {
		if _, err := canonOf(bad); err == nil {
			t.Errorf("%v read", bad)
		}
	}
}

// Two ACL writers at once: the second waits, then refuses; once the first
// ends, it goes.
func TestACLLockSecondWaitsThenRefuses(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	unlock, err := lockACL(getenv, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := lockACL(getenv, 150*time.Millisecond); !errors.Is(err, ErrACLBusy) || time.Since(start) < 150*time.Millisecond {
		t.Errorf("second: %v after %v", err, time.Since(start))
	}
	unlock()
	u2, err := lockACL(getenv, 0)
	if err != nil {
		t.Fatalf("after the first: %v", err)
	}
	u2()
	if _, err := lockACL(func(string) string { return "" }, 0); err == nil {
		t.Error("no state folder: locked anyway")
	}
}

// acl on run again while another ACL change runs: refused, nothing changed.
func TestACLOnRefusesWhileLocked(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	unlock, err := lockACL(in.Getenv, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	old := aclLockWait
	aclLockWait = 10 * time.Millisecond
	defer func() { aclLockWait = old }()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 || !strings.Contains(out.String(), "acl.lock") {
		t.Errorf("exit %d: %s", code, out)
	}
	if aclSetting(t, in) == "on" || b.volume["users.acl"] != nil {
		t.Error("something changed")
	}
}

// The probe is never a login (spec §3): reset, off, no password, then the
// rules; its name a fresh probe name.
func TestProbeIsNeverALogin(t *testing.T) {
	name, err := newProbeName()
	if err != nil || !probeName.MatchString(name) {
		t.Fatalf("%q %v", name, err)
	}
	if other, _ := newProbeName(); other == name {
		t.Error("the same probe name twice")
	}
	got := probeArgs(name, []string{"+get", "~a"})
	want := []any{"ACL", "SETUSER", name, "reset", "off", "resetpass", "+get", "~a"}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

// Lines are grouped by kind, then by user: the person reads them in one
// order everywhere.
func TestPlanLineOrder(t *testing.T) {
	want := fixedWant(revWant("b", "-"), revWant("a", "-"))
	live := liveOf(fixedWant())
	live = append(live, LiveUser{Name: "rev:z:-", Canon: Canon{On: true}}, LiveUser{Name: "rev:c:-", Canon: Canon{On: true}})
	live[0].Rules = nil
	var got []string
	for _, l := range Plan(want, live, ActiveProjects{}, "b").Lines {
		got = append(got, l.Kind+l.User)
	}
	if !slices.Equal(got, []string{"+rev:a:-", "+rev:b:-", "-rev:c:-", "-rev:z:-", "~" + live[0].Name}) {
		t.Errorf("%v", got)
	}
}

// The login is part of the drift (security r1 F1): nopass, no password or
// several, or another flag, with the right rules, is a ~; the first three
// are blocked (never re-ruled in place), a flag is not.
func TestPlanSeesTheLogin(t *testing.T) {
	want := fixedWant()
	for i := range want.Users {
		want.Users[i].Flags = []string{"sanitize-payload"}
	}
	base := func() []LiveUser {
		l := liveOf(want)
		for i := range l {
			l[i].Flags = []string{"sanitize-payload"}
		}
		return l
	}
	if d := Plan(want, base(), ActiveProjects{}, "b"); len(d.Lines) != 0 {
		t.Fatalf("in sync: %v", d.Text())
	}
	for _, c := range []struct {
		name    string
		edit    func(*LiveUser)
		blocked string
		detail  string
	}{
		{"nopass", func(l *LiveUser) { l.NoPass, l.Hashes = true, nil }, BlockNoPass, "-nopass"},
		{"nopass with a password", func(l *LiveUser) { l.NoPass = true }, BlockNoPass, "-nopass"},
		{"two passwords", func(l *LiveUser) { l.Hashes = []string{"a", "b"} }, BlockPasswords, "2 passwords"},
		{"no password", func(l *LiveUser) { l.Hashes = nil }, BlockPasswords, "0 passwords"},
		{"another flag", func(l *LiveUser) { l.Flags = []string{"skip-sanitize-payload"} }, "", "+sanitize-payload -skip-sanitize-payload"},
	} {
		live := base()
		c.edit(&live[0])
		d := Plan(want, live, ActiveProjects{}, "b")
		l, _ := lineOf(d, live[0].Name)
		if len(d.Lines) != 1 || l.Kind != DriftRules || l.Blocked != c.blocked || !strings.Contains(l.Detail, c.detail) {
			t.Errorf("%s: %+v", c.name, d.Lines)
		}
	}
}
