package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// reviewer-acl-template-guard (the person's typed directive): acl on makes
// reviewer users only for the projects with a template on this host. A
// project active on the broker (a key of its own there, as busmon --list
// finds it) with no template here would lose them: left out on a first on,
// revoked with their password files on a rerun. Both refuse, the dry run
// too, nothing changed, naming the projects and the ways on; the person
// goes on without one deliberately with --without-project <p>.

func TestACLOnRefusesAProjectWithoutTemplate(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	b.projects = []string{"demo", "other"}
	dir := rolecfg.ProjectsDir(in.Getenv)

	in.Opt.DryRun = true
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 {
		t.Fatalf("dry run: exit %d: %s", code, out)
	}
	in.Opt.DryRun = false
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 {
		t.Fatalf("on: exit %d: %s", code, out)
	}
	for _, want := range []string{"other", filepath.Join(dir, "other.toml"), "--without-project other", "busmon --delete other", "nothing changed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the refusal does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out.String(), "demo,") || strings.Contains(out.String(), ": demo") {
		t.Errorf("demo, which has its template, is named:\n%s", out)
	}
	if b.volume["users.acl"] != nil || aclSetting(t, in) == "on" {
		t.Error("the broker changed")
	}
	if _, err := os.Lstat(bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex")); err == nil {
		t.Error("a reviewer password file was written")
	}
	if !slices.Equal(b.projectsAs, []string{"", ""}) {
		t.Errorf("the projects read as %q, want the default user (its ACL is off)", b.projectsAs)
	}

	// Deliberately without it: on, and no reviewer user of other.
	in.Opt.Without = []string{"other"}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("--without-project other: exit %d: %s", code, out)
	}
	acl := string(b.volume["users.acl"])
	if !strings.Contains(acl, "user rev:demo:reviewer-codex ") || strings.Contains(acl, "rev:other:") {
		t.Errorf("users.acl:\n%s", acl)
	}
	if !strings.Contains(out.String(), "without other") {
		t.Errorf("the left-out project is not said:\n%s", out)
	}
}

// Its template here instead: no refusal, its users made.
func TestACLOnWithEveryTemplate(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "other")
	b.projects = []string{"demo", "other"}
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(string(b.volume["users.acl"]), "user rev:other:reviewer-codex ") {
		t.Error("other's user not made")
	}
}

// The broker's projects unread: refused, nothing changed (a missing project
// is never assumed). No reviewer named: nothing to leave out, no read.
func TestACLOnRefusesUnreadProjects(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		set  func(in *Installer, b *aclBroker)
	}{
		{"read fails", func(_ *Installer, b *aclBroker) { b.projectsErr = errors.New("ERR scan") }},
		{"no reader", func(in *Installer, _ *aclBroker) { in.BrokerProjects = nil }},
	} {
		in, out, _, b := aclWorld(t, map[string]string{})
		reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
		c.set(in, b)
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 || !strings.Contains(out.String(), "cannot tell which projects") {
			t.Errorf("%s: exit %d %s", c.name, code, out)
		}
		if b.volume["users.acl"] != nil {
			t.Errorf("%s: users.acl written", c.name)
		}
	}
	in, out, _, b := aclWorld(t, map[string]string{})
	b.projectsErr = errors.New("ERR scan")
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Errorf("no reviewer named: exit %d %s", code, out)
	}
}

// The rerun on an ACL-on broker: a project whose template is gone, still on
// the broker, keeps its users and files (refused, the dry run too); with
// --without-project they are revoked; once gone from the broker, too.
func TestACLOnAgainRefusesToRevokeAnActiveProject(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "other")
	b.projects = []string{"demo", "other"}
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("add: exit %d: %s", code, out)
	}
	if live.live["rev:other:reviewer-codex"] == "" {
		t.Fatalf("not added: %v", live.live)
	}
	os.Remove(filepath.Join(rolecfg.ProjectsDir(in.Getenv), "other.toml"))
	otherFile := bus.ReviewerPasswordFile(in.Getenv, "other", "reviewer-codex")
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		b.projectsAs = nil
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "--without-project other") {
			t.Errorf("dry %v: exit %d %s", dry, code, out)
		}
		if len(live.deleted) != 0 || live.live["rev:other:reviewer-codex"] == "" {
			t.Errorf("dry %v: revoked %v", dry, live.deleted)
		}
		if _, err := os.Lstat(otherFile); err != nil {
			t.Errorf("dry %v: other's file removed", dry)
		}
		if !slices.Equal(b.projectsAs, []string{bus.ACLAdmin}) {
			t.Errorf("dry %v: projects read as %q, want admin", dry, b.projectsAs)
		}
	}
	in.Opt.DryRun = false
	in.Opt.Without = []string{"other"}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("--without-project: exit %d: %s", code, out)
	}
	if !slices.Contains(live.deleted, "rev:other:reviewer-codex") || live.live["rev:demo:reviewer-codex"] == "" {
		t.Errorf("deleted %v", live.deleted)
	}
	// Gone from the broker (busmon --delete): revoked with no flag.
	in.Opt.Without = nil
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "gone")
	b.projects = []string{"demo", "gone"}
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("add gone: %s", out)
	}
	os.Remove(filepath.Join(rolecfg.ProjectsDir(in.Getenv), "gone.toml"))
	b.projects = []string{"demo"}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 || !slices.Contains(live.deleted, "rev:gone:reviewer-codex") {
		t.Errorf("gone: exit %d deleted %v %s", code, live.deleted, out)
	}
}

// rotate-redis-password with broker.acl on rotates the reviewer users acl
// on makes here; a reviewer user live on the broker that it would leave on
// its old password (its project without a template here, or no longer
// made) refuses it, the dry run too, nothing changed; --without-project
// leaves that project's users unrotated, said.
func rotateReviewerWorld(t *testing.T) (*Installer, *bytes.Buffer, *usersBroker) {
	t.Helper()
	in, out, _, b, _ := rotateACLWorld(t, map[string]string{})
	cfg := config.Path(in.Getenv)
	if err := os.WriteFile(cfg, []byte("[broker]\nacl = \"on\"\nreviewers = [\"reviewer-codex\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := rolecfg.ProjectsDir(in.Getenv)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "demo.toml"), nil, 0o600)
	for _, u := range []string{"rev:demo:reviewer-codex", "rev:demo:-", "rev:other:reviewer-codex", "rev:other:-"} {
		p, role, _ := bus.ParseReviewerUser(u)
		bus.WriteReviewerPassword(bus.ReviewerPasswordFile(in.Getenv, p, role), "old-"+u)
		b.live[u], b.saved[u] = "old-"+u, "old-"+u
	}
	return in, out, b
}

func TestRotateRefusesToLeaveAReviewerUserUnrotated(t *testing.T) {
	ctx := context.Background()
	in, out, b := rotateReviewerWorld(t)
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		if code := in.RotateRedisPassword(ctx, &Prompter{Yes: true}, noDefault(t), b.dial); code != 1 {
			t.Fatalf("dry %v: exit %d: %s", dry, code, out)
		}
		for _, want := range []string{"rev:other:reviewer-codex", "rev:other:-", "--without-project other", "nothing changed"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("dry %v: the refusal does not say %q:\n%s", dry, want, out)
			}
		}
		if len(b.order) != 0 {
			t.Errorf("dry %v: rotated %v", dry, b.order)
		}
	}
	in.Opt.DryRun = false
	in.Opt.Without = []string{"other"}
	out.Reset()
	if code := in.RotateRedisPassword(ctx, &Prompter{Yes: true}, noDefault(t), b.dial); code != 0 {
		t.Fatalf("--without-project: exit %d: %s", code, out)
	}
	if b.live["rev:other:reviewer-codex"] != "old-rev:other:reviewer-codex" || b.live["rev:demo:reviewer-codex"] == "old-rev:demo:reviewer-codex" {
		t.Errorf("live %v", b.live)
	}
	if !strings.Contains(out.String(), "not rotated (--without-project): rev:other:-, rev:other:reviewer-codex") {
		t.Errorf("the unrotated users are not said:\n%s", out)
	}
}

// A live reviewer user acl on no longer makes (its role not named) refuses
// too, pointing at acl on, which revokes it; a failed listing refuses.
func TestRotateRefusesAStaleReviewerUser(t *testing.T) {
	ctx := context.Background()
	in, out, b := rotateReviewerWorld(t)
	in.Opt.Without = []string{"other"}
	b.live["rev:demo:auditor"] = "old"
	if code := in.RotateRedisPassword(ctx, &Prompter{Yes: true}, noDefault(t), b.dial); code != 1 || !strings.Contains(out.String(), "rev:demo:auditor") || !strings.Contains(out.String(), "./setup.sh acl on") {
		t.Errorf("exit %d: %s", code, out)
	}
	if strings.Contains(out.String(), "--without-project demo") {
		t.Errorf("a templated project is offered --without-project:\n%s", out)
	}
	delete(b.live, "rev:demo:auditor")
	b.listErr = errors.New("ERR io")
	out.Reset()
	if code := in.RotateRedisPassword(ctx, &Prompter{Yes: true}, noDefault(t), b.dial); code != 1 || len(b.order) != 0 {
		t.Errorf("failed listing: exit %d order %v %s", code, b.order, out)
	}
}

func TestParseWithoutProject(t *testing.T) {
	var buf bytes.Buffer
	o := &Output{out: &buf, err: &buf}
	getenv := func(string) string { return "" }
	opt, code := ParseArgs([]string{"acl", "on", "--without-project", "a", "--without-project", "b-2"}, getenv, o)
	if code != -1 || !slices.Equal(opt.Without, []string{"a", "b-2"}) {
		t.Errorf("acl on: %v %d %s", opt.Without, code, buf.String())
	}
	if opt, code := ParseArgs([]string{"rotate-redis-password", "--without-project", "a"}, getenv, o); code != -1 || !slices.Equal(opt.Without, []string{"a"}) {
		t.Errorf("rotate: %v %d", opt.Without, code)
	}
	for _, args := range [][]string{
		{"acl", "on", "--without-project"},
		{"acl", "on", "--without-project", "Bad"},
		{"acl", "on", "--without-project", "--yes"},
		{"acl", "off", "--without-project", "a"},
		{"install", "--without-project", "a"},
	} {
		buf.Reset()
		if _, code := ParseArgs(args, getenv, o); code != 1 {
			t.Errorf("%q: exit %d %s", args, code, buf.String())
		}
	}
}

// reviewer-codex r1: the guard reads the reviewer users acl on would make
// (the effective set: observers and delivering roles dropped). Only a
// dropped role named makes none: no false refusal, the dry run neither.
// On a rerun the reconcile would still revoke a live reviewer user, so one
// of a project with no template here still refuses (master).
func TestACLOnGuardsTheEffectiveReviewers(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["watcher"]`, "demo")
	b.projects = []string{"demo", "other"}
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
			t.Fatalf("dry %v: only an observer named: exit %d: %s", dry, code, out)
		}
	}
	if acl := string(b.volume["users.acl"]); strings.Contains(acl, "rev:") {
		t.Errorf("a reviewer user made:\n%s", acl)
	}

	// A rerun: rev:other made while other had its template and a reviewer
	// was named, then the template gone and only the observer named.
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "other")
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 || live.live["rev:other:reviewer-codex"] == "" {
		t.Fatalf("add: exit %d %v: %s", code, live.live, out)
	}
	os.Remove(filepath.Join(rolecfg.ProjectsDir(in.Getenv), "other.toml"))
	reviewerWorld(t, in, `["watcher"]`, "demo")
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "--without-project other") {
			t.Errorf("dry %v: rev:other unprotected: exit %d: %s", dry, code, out)
		}
		if len(live.deleted) != 0 {
			t.Errorf("dry %v: revoked %v", dry, live.deleted)
		}
	}
	// The live users unreadable: refused, nothing revoked (never "none").
	in.Opt.DryRun = false
	live.listErr = errors.New("NOPERM")
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "never revoked unseen") || len(live.deleted) != 0 {
		t.Errorf("unlisted: exit %d deleted %v: %s", code, live.deleted, out)
	}
	live.listErr = nil
	// other gone from the broker: nothing left to protect, revoked as named.
	in.Opt.DryRun = false
	b.projects = []string{"demo"}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 || !slices.Contains(live.deleted, "rev:other:reviewer-codex") {
		t.Errorf("gone: exit %d deleted %v: %s", code, live.deleted, out)
	}
	// Only a templated project's user live: an active project with no
	// template and no live user is no reason to refuse.
	live.live["rev:demo:reviewer-codex"] = "x"
	b.projects = []string{"demo", "third"}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Errorf("third, no user of its own: exit %d: %s", code, out)
	}
}

// foureyes r2: a reviewer named and no template here at all makes no
// reviewer user either, but every active project is then left out: the
// guard decides on the effective roles, not on the users, and refuses
// (first on, its dry run, a rerun).
func TestACLOnRefusesWithNoTemplateAtAll(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`)
	b.projects = []string{"other"}
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 || !strings.Contains(out.String(), "--without-project other") {
			t.Errorf("dry %v: first on: exit %d: %s", dry, code, out)
		}
	}
	// A rerun: on without reviewers, then one named, still no template.
	in.Opt.DryRun = false
	reviewerWorld(t, in, `[]`)
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	reviewerWorld(t, in, `["reviewer-codex"]`)
	for _, dry := range []bool{true, false} {
		in.Opt.DryRun = dry
		out.Reset()
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "--without-project other") {
			t.Errorf("dry %v: rerun: exit %d: %s", dry, code, out)
		}
	}
}

// The roles manifest unreadable while a reviewer is named: which roles
// are made cannot be told, refused (never "none").
func TestACLOnRefusesAnUnreadManifest(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	b.projects = []string{"demo", "other"}
	os.Remove(filepath.Join(in.Repo, "roles.toml"))
	in.Opt.DryRun = true
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 || !strings.Contains(out.String(), "roles manifest") {
		t.Errorf("exit %d: %s", code, out)
	}
}
