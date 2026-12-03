package setup

import (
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

// reviewer-acl-user §5: acl on writes a password file per reviewer user
// (broker.reviewers × the projects with a template, plus rev:<p>:-), each at
// bus.ReviewerPasswordFile, 0600 in 0700, keeping one that exists; the
// rotation walks them too.

func reviewerWorld(t *testing.T, in *Installer, reviewers string, projects ...string) {
	t.Helper()
	cfg := filepath.Join(in.Getenv("HOME"), ".config", "agentbus", "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o700)
	// The person's key: written by hand, as they would (config set refuses
	// it); broker.acl, the only other key acl on writes, kept.
	acl := config.Machine(in.Getenv).String("broker.acl")
	body := "[broker]\nreviewers = " + reviewers + "\nacl = \"" + acl + "\"\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// The manifest Connect drops roles by: the repository's, with an observer.
	roles, err := os.ReadFile("../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in.Repo, "roles.toml"), append(roles, "\n[roles.watcher]\nkind = \"observer\"\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := rolecfg.ProjectsDir(in.Getenv)
	os.MkdirAll(dir, 0o700)
	for _, p := range projects {
		os.WriteFile(filepath.Join(dir, p+".toml"), []byte("name = \""+p+"\"\n"), 0o600)
	}
}

func TestReviewerUsersOfTheHost(t *testing.T) {
	in, _, _, _ := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex", "master"]`, "demo", "other", "Bad")
	got, err := in.reviewerUsers()
	want := []string{"rev:demo:-", "rev:demo:reviewer-codex", "rev:other:-", "rev:other:reviewer-codex"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v, want %v", got, err, want)
	}
	reviewerWorld(t, in, `[]`, "demo")
	if got, _ := in.reviewerUsers(); len(got) != 0 {
		t.Errorf("none named: %v", got)
	}
}

// reviewer-codex r1: a role Connect drops (it delivers, or is an observer)
// gets no user and no file; an unreadable manifest refuses acl on.
func TestACLOnSkipsDroppedReviewers(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex", "docs", "watcher"]`, "demo")
	if got, err := in.reviewerUsers(); err != nil || !slices.Equal(got, []string{"rev:demo:-", "rev:demo:reviewer-codex"}) {
		t.Errorf("users %v %v", got, err)
	}
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("on: exit %d: %s", code, out)
	}
	for _, role := range []string{"docs", "watcher"} {
		if strings.Contains(string(b.volume["users.acl"]), "user rev:demo:"+role+" ") {
			t.Errorf("users.acl holds rev:demo:%s", role)
		}
		if _, err := os.Lstat(filepath.Dir(bus.ReviewerPasswordFile(in.Getenv, "demo", role))); err == nil {
			t.Errorf("a file for %s", role)
		}
	}
	// The manifest unreadable: refused, nothing changed.
	in2, out2, _, b2 := aclWorld(t, map[string]string{})
	reviewerWorld(t, in2, `["reviewer-codex"]`, "demo")
	os.Remove(filepath.Join(in2.Repo, "roles.toml"))
	if code := in2.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b2.login, nil); code != 1 || !strings.Contains(out2.String(), "roles.toml") {
		t.Errorf("no manifest: exit %d %s", code, out2)
	}
	if b2.volume["users.acl"] != nil {
		t.Error("users.acl written without the manifest")
	}
}

func TestACLOnWritesReviewerUsers(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "other")
	kept := bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex")
	if err := bus.WriteReviewerPassword(kept, "kept-pw"); err != nil {
		t.Fatal(err)
	}
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("on: exit %d: %s", code, out)
	}
	for _, u := range []string{"rev:demo:reviewer-codex", "rev:demo:-", "rev:other:reviewer-codex", "rev:other:-"} {
		p, role, _ := bus.ParseReviewerUser(u)
		pw, err := bus.ReadReviewerPassword(bus.ReviewerPasswordFile(in.Getenv, p, role))
		if err != nil || b.login(ctx, u, pw) != nil {
			t.Errorf("%s does not log in with its file (%v)", u, err)
		}
		if _, err := os.Stat(filepath.Join(in.Getenv("HOME"), ".config", "agentbus", "redis-"+u+".env")); err == nil {
			t.Errorf("%s has a file in ~/.config/agentbus", u)
		}
	}
	if b.login(ctx, "rev:demo:reviewer-codex", "kept-pw") != nil {
		t.Error("an existing reviewer password was replaced")
	}
	if !strings.Contains(out.String(), "4 reviewer users") {
		t.Errorf("output does not count them:\n%s", out)
	}
}

// A reviewer file another user could read refuses acl on before anything
// changes.
func TestACLOnRefusesAnOpenReviewerFile(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	path := bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex")
	bus.WriteReviewerPassword(path, "x")
	os.Chmod(path, 0o644)
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 1 || !strings.Contains(out.String(), "mode 0644") {
		t.Errorf("exit %d: %s", code, out)
	}
	if b.volume["users.acl"] != nil || aclSetting(t, in) == "on" {
		t.Error("something changed")
	}
}

// revUsers is a live ACL-on broker as acl on's rerun sees it.
type revUsers struct {
	usersBroker
	set map[string][]string
}

func (r *revUsers) SetUser(_ context.Context, user, pw string, rules []string) error {
	if user == r.refuse {
		return errors.New("ERR selectors")
	}
	r.set[user] = rules
	r.live[user] = pw
	return nil
}

// Run again on an ACL-on broker: the missing reviewer users added with
// their rules, the existing files' passwords kept, users.acl saved; without
// reviewers named, the old refusal stands.
func TestACLOnAgainAddsReviewerUsers(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	var dialed []string
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		dialed = append(dialed, user)
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "already on") {
		t.Errorf("no reviewers named: exit %d %s", code, out)
	}
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	kept := bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex")
	bus.WriteReviewerPassword(kept, "kept-pw")
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("rerun: exit %d: %s", code, out)
	}
	if live.live["rev:demo:reviewer-codex"] != "kept-pw" || !slices.Equal(live.set["rev:demo:reviewer-codex"], bus.ReviewerACLRules("demo", "reviewer-codex")) {
		t.Errorf("reviewer-codex: %q %v", live.live["rev:demo:reviewer-codex"], live.set["rev:demo:reviewer-codex"])
	}
	anon, err := bus.ReadReviewerPassword(bus.ReviewerPasswordFile(in.Getenv, "demo", "-"))
	if err != nil || live.live["rev:demo:-"] != anon {
		t.Errorf("rev:demo:- %v", err)
	}
	if len(live.saves) != 1 || dialed[0] != bus.ACLAdmin {
		t.Errorf("saves %v dialed %v", live.saves, dialed)
	}
	// A refused SETUSER (a broker older than 7): said, exit 1.
	live.refuse = "rev:demo:-"
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "Redis 7") {
		t.Errorf("refused: exit %d %s", code, out)
	}
}

// The rotation walks the reviewer users that have a file, admin still last;
// one without a file is skipped and named.
func TestRotateUsersWalksReviewers(t *testing.T) {
	getenv, b := usersWorld(t)
	cfg := filepath.Join(getenv("HOME"), ".config", "agentbus", "config.toml")
	os.WriteFile(cfg, []byte("[broker]\nreviewers = [\"reviewer-codex\"]\n"), 0o600)
	dir := rolecfg.ProjectsDir(getenv)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "demo.toml"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "other.toml"), nil, 0o600)
	for _, u := range []string{"rev:demo:reviewer-codex", "rev:demo:-"} {
		p, role, _ := bus.ParseReviewerUser(u)
		bus.WriteReviewerPassword(bus.ReviewerPasswordFile(getenv, p, role), "old-"+u)
		b.live[u], b.saved[u] = "old-"+u, "old-"+u
	}
	_, skipped, err := reviewersToRotate(getenv)
	if err != nil || !slices.Equal(skipped, []string{"rev:other:-", "rev:other:reviewer-codex"}) {
		t.Errorf("skipped %v %v", skipped, err)
	}
	if err := RotateUsers(context.Background(), b, getenv, b.login, func(_, _ string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if b.order[len(b.order)-1] != bus.ACLAdmin || !slices.Contains(b.order, "rev:demo:-") {
		t.Errorf("order %v", b.order)
	}
	for _, u := range []string{"rev:demo:reviewer-codex", "rev:demo:-"} {
		p, role, _ := bus.ParseReviewerUser(u)
		pw, err := bus.ReadReviewerPassword(bus.ReviewerPasswordFile(getenv, p, role))
		if err != nil || pw == "old-"+u || b.saved[u] != pw {
			t.Errorf("%s not rotated: %q %v", u, pw, err)
		}
	}
	// An open file stops it before anything changes.
	path := bus.ReviewerPasswordFile(getenv, "demo", "-")
	os.Chmod(path, 0o644)
	before := len(b.order)
	if err := RotateUsers(context.Background(), b, getenv, b.login, func(_, _ string) error { return nil }); err == nil || len(b.order) != before {
		t.Errorf("open file: %v, %d changes", err, len(b.order)-before)
	}
}
