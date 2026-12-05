package setup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/redis/go-redis/v9"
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

func (r *revUsers) ReRule(ctx context.Context, user, hash string, rules []string) error {
	if err := r.usersBroker.ReRule(ctx, user, hash, rules); err != nil {
		return err
	}
	r.set[user] = rules
	return nil
}

func (r *revUsers) Rules(_ context.Context, user string) (Canon, bool, error) {
	if r.rulesErr != nil {
		return Canon{}, false, r.rulesErr
	}
	if _, ok := r.live[user]; !ok {
		return Canon{}, false, nil
	}
	return Canon{Rules: r.set[user], On: !r.off[user], NoPass: r.nopass[user], Hashes: r.hashesOf(user)}, true, nil
}

// hashesOf is a fake user's hashes, named after it: a re-rule must keep
// the user's own (acl-sync §6, S3).
func (r *revUsers) hashesOf(user string) []string {
	h := r.usersBroker.hashesOf(user)
	for i := range h {
		h[i] = "h-" + user
	}
	return h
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
	// The fixed users this fake lacks are said, never set here.
	if !strings.Contains(out.String(), "the fixed users differ from this build's (+ agent,") || live.set[bus.ACLAgent] != nil {
		t.Errorf("fixed users:\n%s", out)
	}
	// A reviewer user on nopass, or with two passwords, its rules in sync
	// (security r1 F1): set again from its file, one password, the file's.
	file := bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex")
	for _, c := range []struct {
		nopass bool
		n      int
	}{{true, 0}, {false, 2}} {
		live.nopass = map[string]bool{"rev:demo:reviewer-codex": c.nopass}
		live.passwords = map[string]int{"rev:demo:reviewer-codex": c.n}
		live.live["rev:demo:reviewer-codex"] = "other"
		out.Reset()
		if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
			t.Errorf("%+v: exit %d %s", c, code, out)
		}
		if pw, err := bus.ReadReviewerPassword(file); err != nil || live.live["rev:demo:reviewer-codex"] != pw {
			t.Errorf("%+v: not set from its file (%v)", c, err)
		}
	}
	live.nopass, live.passwords = nil, nil
	// Its password file lost, the rules in sync (foureyes r1): set again,
	// the file written, the live password the file's.
	os.Remove(file)
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 || !strings.Contains(out.String(), "(rev:demo:reviewer-codex)") {
		t.Errorf("lost file: exit %d %s", code, out)
	}
	if pw, err := bus.ReadReviewerPassword(file); err != nil || live.live["rev:demo:reviewer-codex"] != pw {
		t.Errorf("lost file: not rewritten (%v)", err)
	}
	// In sync with its file: nothing to do, the old refusal.
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "already on") {
		t.Errorf("in sync: exit %d %s", code, out)
	}
	// Dry run names the user it would set.
	os.Remove(file)
	in.Opt.DryRun = true
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 || !strings.Contains(out.String(), "set 1 (rev:demo:reviewer-codex)") {
		t.Errorf("dry run: exit %d %s", code, out)
	}
	if _, err := os.Lstat(file); err == nil {
		t.Error("the dry run wrote the file")
	}
	in.Opt.DryRun = false
	// A refused SETUSER (a broker older than 7): said, exit 1. The user is
	// missing again, or the rerun has nothing to set (acl-sync: a user in
	// sync is left alone).
	delete(live.live, "rev:demo:-")
	live.refuse = "rev:demo:-"
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "Redis 7") {
		t.Errorf("refused: exit %d %s", code, out)
	}
}

// reviewer-codex r3: a reviewer user the current list no longer makes (its
// role became an observer, or left broker.reviewers) is deleted from the
// live broker with its file when acl on runs again, the others kept; a
// failed listing refuses.
func TestACLOnAgainRevokesStaleReviewerUsers(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	for _, r := range bus.ACLRoles {
		live.live[r] = "x"
	}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	reviewerWorld(t, in, `["reviewer-codex", "auditor"]`, "demo")
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("add: exit %d: %s", code, out)
	}
	codexPW := live.live["rev:demo:reviewer-codex"]
	if live.live["rev:demo:auditor"] == "" || codexPW == "" {
		t.Fatalf("not added: %v", live.live)
	}
	// auditor becomes an observer: its user and file go, reviewer-codex stays.
	roles, _ := os.ReadFile(filepath.Join(in.Repo, "roles.toml"))
	os.WriteFile(filepath.Join(in.Repo, "roles.toml"), append(roles, "\n[roles.auditor]\nkind = \"observer\"\n"...), 0o600)
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("reconcile: exit %d: %s", code, out)
	}
	if _, ok := live.live["rev:demo:auditor"]; ok || !slices.Contains(live.deleted, "rev:demo:auditor") {
		t.Errorf("rev:demo:auditor kept: %v", live.deleted)
	}
	if _, err := os.Lstat(bus.ReviewerPasswordFile(in.Getenv, "demo", "auditor")); err == nil {
		t.Error("auditor's file kept")
	}
	if live.live["rev:demo:reviewer-codex"] != codexPW {
		t.Error("reviewer-codex's password changed")
	}
	if !strings.Contains(out.String(), "rev:demo:auditor") {
		t.Errorf("the removal is not said:\n%s", out)
	}
	for _, r := range bus.ACLRoles {
		if _, ok := live.live[r]; !ok {
			t.Errorf("role user %s deleted", r)
		}
	}
	// No reviewer named any more: every rev user goes, nothing else.
	reviewerWorld(t, in, `[]`, "demo")
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("empty list: exit %d: %s", code, out)
	}
	for u := range live.live {
		if strings.HasPrefix(u, "rev:") {
			t.Errorf("%s kept with no reviewer named", u)
		}
	}
	// Nothing to do: the old refusal.
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 || !strings.Contains(out.String(), "already on") {
		t.Errorf("nothing to do: exit %d %s", code, out)
	}
	// A failed listing refuses.
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	live.listErr = errors.New("ERR io")
	out.Reset()
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 1 {
		t.Errorf("failed listing: exit %d %s", code, out)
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

// On a real server (its own, started here): users.acl with reviewer users
// loads (the selectors' syntax), each logs in; RedisUsers lists, sets with
// rules, and deletes one, and ACL SAVE drops it from the file.
func TestReviewerUsersOnADisposableRedis(t *testing.T) {
	if os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" {
		t.Skip("Redis integration test: set AGENTBUS_TEST_REDIS_URL (this one starts its own disposable redis-server)")
	}
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("no redis-server on PATH")
	}
	pw := map[string]string{}
	for _, u := range bus.ACLRoles {
		pw[u] = "p-" + u
	}
	codex := bus.ReviewerUser("demo", "reviewer-codex")
	pw[codex], pw[bus.ReviewerUser("demo", "-")] = "rc", "anon"
	data, err := bus.ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aclfile, sock := filepath.Join(dir, "users.acl"), filepath.Join(dir, "r.sock")
	_ = os.WriteFile(aclfile, data, 0o600)
	cmd := exec.Command(server, "--port", "0", "--unixsocket", sock, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--aclfile", aclfile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for range 100 {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	ctx := context.Background()
	login := func(user, pw string) error {
		c := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: user, Password: pw})
		defer c.Close()
		return c.Ping(ctx).Err()
	}
	if err := login(codex, "rc"); err != nil {
		t.Fatalf("users.acl's reviewer user does not log in (did the file load?): %v", err)
	}
	admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAdmin, Password: pw[bus.ACLAdmin]})
	defer admin.Close()
	u := RedisUsers{C: admin}
	all, err := u.Users(ctx)
	if err != nil || !slices.Contains(all, codex) || !slices.Contains(all, bus.ACLAgent) {
		t.Fatalf("Users: %v %v", all, err)
	}
	aud := bus.ReviewerUser("demo", "auditor")
	if err := u.SetUser(ctx, aud, "au", bus.ReviewerACLRules("demo", "auditor")); err != nil {
		t.Fatal(err)
	}
	c := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: aud, Password: "au"})
	defer c.Close()
	if err := c.XAdd(ctx, &redis.XAddArgs{Stream: "demo:outbox:auditor", Values: map[string]any{"a": "b"}}).Err(); err != nil {
		t.Errorf("its outbox: %v", err)
	}
	if err := c.XAdd(ctx, &redis.XAddArgs{Stream: "demo:cmd", Values: map[string]any{"a": "b"}}).Err(); err == nil {
		t.Error("cmd written")
	}
	if err := u.DelUser(ctx, aud); err != nil {
		t.Fatal(err)
	}
	if login(aud, "au") == nil {
		t.Error("a deleted reviewer user logs in")
	}
	if err := u.SaveACL(ctx); err != nil {
		t.Fatal(err)
	}
	if saved, _ := os.ReadFile(aclfile); strings.Contains(string(saved), aud) || !strings.Contains(string(saved), codex) {
		t.Errorf("users.acl after save:\n%s", saved)
	}
}

// foureyes r3 nit: the rotation names the reviewer users without a file
// that acl on would make, never a dropped role's.
func TestRotateNamesOnlyMadeReviewerUsers(t *testing.T) {
	in, out, _, b, _ := rotateACLWorld(t, map[string]string{})
	reviewerWorld(t, in, `["reviewer-codex", "docs"]`, "demo")
	if code := in.RotateRedisPassword(context.Background(), &Prompter{Yes: true}, noDefault(t), b.dial); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out.String(), "(./setup.sh acl on adds them): rev:demo:-, rev:demo:reviewer-codex\n") {
		t.Errorf("missing users not named:\n%s", out)
	}
	if strings.Contains(out.String(), "rev:demo:docs") {
		t.Errorf("a dropped role named:\n%s", out)
	}
}

// reviewer-codex r4: revoking a stale user whose role directory is a link
// to another directory removes nothing there; the user is still deleted.
func TestACLOnRevokeNeverFollowsALink(t *testing.T) {
	ctx := context.Background()
	in, out, _, b := aclWorld(t, map[string]string{})
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{"rev:demo:auditor": "x"}, saved: map[string]string{}}, map[string][]string{}}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) { return live, func() {}, nil }
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	path := bus.ReviewerPasswordFile(in.Getenv, "demo", "auditor")
	os.MkdirAll(filepath.Dir(filepath.Dir(path)), 0o700)
	other := t.TempDir()
	keep := filepath.Join(other, "redis.env")
	os.WriteFile(keep, []byte("keep"), 0o600)
	os.Symlink(other, filepath.Dir(path))
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, dial); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "keep" {
		t.Errorf("a file behind the link removed: %q %v", got, err)
	}
	if _, ok := live.live["rev:demo:auditor"]; ok {
		t.Error("the stale user kept")
	}
	if !strings.Contains(out.String(), "is a link") {
		t.Errorf("the left file not said:\n%s", out)
	}
}
