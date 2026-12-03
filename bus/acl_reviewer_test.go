package bus

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// reviewer-acl-user step 1 (spec 2026-11-30-reviewer-acl-user-design §2,
// §5, §8): the broker's reviewer users, rev:<p>:<role> and rev:<p>:-, read
// their project only and write their own outbox, inbox and receiver keys,
// nothing else.

// revClientAs is a client logged in as a test user with ReviewerACLRules
// (project, role), set the way users.acl sets it: the rules split on spaces,
// as ACL LOAD reads a line.
func revClientAs(t *testing.T, admin *redis.Client, project, role string) *redis.Client {
	t.Helper()
	ctx := context.Background()
	name := "acltest-rev-" + role + "-" + strings.ToLower(t.Name())
	args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
	for _, r := range strings.Fields(strings.Join(ReviewerACLRules(project, role), " ")) {
		args = append(args, r)
	}
	if err := admin.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Do(context.Background(), "ACL", "DELUSER", name) })
	return aclClientAsUser(t, name)
}

// The person's test (§8): every direct write a reviewer could forge with is
// NOPERM, another project unread, no SCAN or KEYS.
func TestACLReviewerDirectWritesAreRefused(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	other := "acltest-other"
	t.Cleanup(func() {
		b.r.Del(context.Background(), p+":outbox:reviewer-codex", p+":inbox:reviewer-codex", p+":receiver:reviewer-codex",
			p+":armed:reviewer-codex", other+":board")
	})
	b.r.HSet(ctx, other+":board", "t", "{}")
	if _, err := b.Cmd(ctx, "master", "reviewer-codex", CmdDirective, "", "review x"); err != nil {
		t.Fatal(err)
	}
	c := revClientAs(t, b.r, p, "reviewer-codex")
	x := func(stream string) error {
		return c.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"from": "foureyes"}}).Err()
	}
	refused := map[string]error{
		"HSET agents master":         c.HSet(ctx, AgentsKey(p), "master", "{}").Err(),
		"HSET agents reviewer-codex": c.HSet(ctx, AgentsKey(p), "reviewer-codex", "{}").Err(),
		"XADD verdicts":              x(VerdictsKey(p)),
		"XADD cmd":                   x(StreamKey(p, "cmd")),
		"XADD status":                x(StreamKey(p, "status")),
		"XADD report":                x(StreamKey(p, "report")),
		"HSET gate:foureyes":         c.HSet(ctx, p+":gate:foureyes", "x", "y").Err(),
		"HSET board":                 c.HSet(ctx, BoardKey(p), "t", "{}").Err(),
		"XADD outbox:foureyes":       x(p + ":outbox:foureyes"),
		"XADD outbox result":         c.HSet(ctx, p+":outbox:reviewer-codex:result", "1-0", "ok").Err(),
		"XREADGROUP master on cmd": c.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "master", Consumer: "x",
			Streams: []string{StreamKey(p, "cmd"), ">"}, Count: 1, Block: -1}).Err(),
		"XACK cmd master":         c.XAck(ctx, StreamKey(p, "cmd"), "master", "1-0").Err(),
		"EVAL":                    c.Eval(ctx, "return 1", nil).Err(),
		"CONFIG SET":              c.ConfigSet(ctx, "maxmemory", "0").Err(),
		"FLUSHALL":                c.FlushAll(ctx).Err(),
		"ACL LIST":                c.Do(ctx, "ACL", "LIST").Err(),
		"DEL board":               c.Del(ctx, BoardKey(p)).Err(),
		"GET other":               c.HGetAll(ctx, other+":board").Err(),
		"SCAN 0":                  c.Scan(ctx, 0, "*", 10).Err(),
		"KEYS *":                  c.Keys(ctx, "*").Err(),
		"RANDOMKEY":               c.RandomKey(ctx).Err(), // security F1: another project's key names
		"SET pilot":               c.Set(ctx, p+":pilot", "x", 0).Err(),
		"SET receiver of another": c.Set(ctx, p+":receiver:foureyes", "x", 0).Err(),
	}
	for what, err := range refused {
		if !noperm(err) {
			t.Errorf("%s: %v, want NOPERM", what, err)
		}
	}
	// What it may do (§8): its outbox, its inbox's group, its receiver and
	// armed keys; its project's reads.
	inbox := p + ":inbox:reviewer-codex"
	allowed := map[string]error{
		"XADD own outbox":     x(p + ":outbox:reviewer-codex"),
		"XGROUP CREATE inbox": c.XGroupCreateMkStream(ctx, inbox, "reviewer-codex", "0").Err(),
		"SET receiver":        c.Set(ctx, p+":receiver:reviewer-codex", "x", 0).Err(),
		"EXPIRE receiver":     c.Expire(ctx, p+":receiver:reviewer-codex", 60e9).Err(),
		"SET armed":           c.Set(ctx, p+":armed:reviewer-codex", "x", 0).Err(),
		"DEL armed":           c.Del(ctx, p+":armed:reviewer-codex").Err(),
		"HGETALL agents":      c.HGetAll(ctx, AgentsKey(p)).Err(),
		"XRANGE cmd":          c.XRange(ctx, StreamKey(p, "cmd"), "-", "+").Err(),
		"TIME":                c.Time(ctx).Err(),
	}
	for what, err := range allowed {
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: inbox, Values: map[string]any{"type": "directive"}})
	got, err := c.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "reviewer-codex", Consumer: "reviewer-codex", Streams: []string{inbox, ">"}, Count: 1, Block: -1}).Result()
	if err != nil || len(got) != 1 || len(got[0].Messages) != 1 {
		t.Fatalf("XREADGROUP its inbox: %v %v", got, err)
	}
	if err := c.XAck(ctx, inbox, "reviewer-codex", got[0].Messages[0].ID).Err(); err != nil {
		t.Errorf("XACK its inbox: %v", err)
	}
}

// Every write deliver makes, as TestACLInventory recorded it for deliver's
// own user, is refused to a reviewer (§8): its key kinds lie outside the
// reviewer's own keys.
func TestACLReviewerOwnsOnlyItsKeys(t *testing.T) {
	rules := strings.Join(ReviewerACLRules("demo", "reviewer-codex"), " ")
	for _, k := range []string{"%W~demo:outbox:reviewer-codex", "%RW~demo:inbox:reviewer-codex", "%RW~demo:receiver:reviewer-codex",
		"%RW~demo:armed:reviewer-codex", "%R~demo:*", "-scan", "-keys", "-@all"} {
		if !strings.Contains(rules, k) {
			t.Errorf("rules lack %q: %s", k, rules)
		}
	}
	if !strings.Contains(rules, "-randomkey") {
		t.Errorf("rules lack -randomkey: %s", rules)
	}
	for _, bad := range []string{"~*", "%W~demo:*", "%RW~demo:*", "+@all", "allkeys", "+eval", "+@scripting"} {
		for _, f := range strings.Fields(strings.Trim(rules, "()")) {
			if strings.Trim(f, "()") == bad {
				t.Errorf("rules hold %q: %s", bad, rules)
			}
		}
	}
	anon := strings.Join(ReviewerACLRules("demo", ReviewerAnonymous), " ")
	if strings.Contains(anon, "(") || strings.Contains(anon, "outbox") || !strings.Contains(anon, "%R~demo:*") {
		t.Errorf("rev:demo:- writes or does not read its project: %s", anon)
	}
	if ReviewerACLRules("demo", "a/b") != nil || ReviewerACLRules("", "x") != nil || ReviewerACLRules("demo", "") != nil {
		t.Error("rules for an invalid project or role")
	}
}

// rev:<p>:- reads its project and writes nothing, not even an outbox.
func TestACLReviewerAnonymousWritesNothing(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	c := revClientAs(t, b.r, p, ReviewerAnonymous)
	for what, err := range map[string]error{
		"XADD outbox:-":  c.XAdd(ctx, &redis.XAddArgs{Stream: p + ":outbox:-", Values: map[string]any{"a": "b"}}).Err(),
		"SET receiver:-": c.Set(ctx, p+":receiver:-", "x", 0).Err(),
		"HSET agents":    c.HSet(ctx, AgentsKey(p), "x", "{}").Err(),
		"XADD cmd":       c.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(p, "cmd"), Values: map[string]any{"a": "b"}}).Err(),
	} {
		if !noperm(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := c.HGetAll(ctx, AgentsKey(p)).Err(); err != nil {
		t.Errorf("reading its project: %v", err)
	}
}

// The new keys (§2): agent and master never write a reviewer's outbox, its
// inbox or its results; the dispatcher does (it acks the outbox, fills the
// inbox, answers in the result hash).
func TestACLReviewerKeysAreNotAgents(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	keys := []string{p + ":outbox:reviewer-codex", p + ":inbox:reviewer-codex", p + ":outbox:reviewer-codex:result"}
	t.Cleanup(func() { b.r.Del(context.Background(), keys...) })
	write := func(c *redis.Client, k string) error {
		if strings.HasSuffix(k, ":result") {
			return c.HSet(ctx, k, "1-0", "ok").Err()
		}
		return c.XAdd(ctx, &redis.XAddArgs{Stream: k, Values: map[string]any{"from": "reviewer-codex"}}).Err()
	}
	for _, role := range []string{ACLAgent, ACLMaster, ACLConcierge} {
		c := aclClientAs(t, b.r, role)
		for _, k := range keys {
			if err := write(c, k); !noperm(err) {
				t.Errorf("%s writes %s: %v", role, k, err)
			}
		}
	}
	d := aclClientAs(t, b.r, ACLDispatcher)
	for _, k := range keys {
		if err := write(d, k); err != nil {
			t.Errorf("dispatcher writes %s: %v", k, err)
		}
	}
}

// One path for a reviewer's password (§5, reviewer-codex r4).
func TestReviewerPasswordFilePath(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	for name, c := range map[string]struct {
		getenv        func(string) string
		project, role string
		want          string
	}{
		"state home":          {env("XDG_STATE_HOME", "/s", "HOME", "/h"), "demo", "reviewer-codex", "/s/agentbus/reviewer-auth/demo/reviewer-codex/redis.env"},
		"home":                {env("HOME", "/h"), "demo", "reviewer-codex", "/h/.local/state/agentbus/reviewer-auth/demo/reviewer-codex/redis.env"},
		"relative state home": {env("XDG_STATE_HOME", "s", "HOME", "/h"), "demo", "r", "/h/.local/state/agentbus/reviewer-auth/demo/r/redis.env"},
		"anonymous":           {env("HOME", "/h"), "demo", "-", "/h/.local/state/agentbus/reviewer-auth/demo/-/redis.env"},
		"no home":             {env("HOME", "h"), "demo", "r", ""},
		"dot-dot project":     {env("HOME", "/h"), "..", "r", ""},
		"slash role":          {env("HOME", "/h"), "demo", "a/b", ""},
		"empty role":          {env("HOME", "/h"), "demo", "", ""},
		"empty project":       {env("HOME", "/h"), "", "r", ""},
	} {
		if got := ReviewerPasswordFile(c.getenv, c.project, c.role); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := UserPasswordFile(env("HOME", "/h"), ReviewerUser("demo", "r")); got != "" {
		t.Errorf("UserPasswordFile names a reviewer's file: %q", got)
	}
	for user, ok := range map[string]bool{"rev:demo:r": true, "rev:demo:-": true, "rev:demo": false, "rev::r": false, "rev:demo:a:b": false, "agent": false, "rev:Demo:r": false} {
		if _, _, got := ParseReviewerUser(user); got != ok {
			t.Errorf("ParseReviewerUser(%q) = %v", user, got)
		}
	}
}

// The file and its directory are the person's, 0600 in 0700, never a link:
// the writer and the reader both refuse anything else (§5).
func TestReviewerPasswordFileModes(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	path := ReviewerPasswordFile(getenv, "demo", "reviewer-codex")
	if err := WriteReviewerPassword(path, "pw1"); err != nil {
		t.Fatal(err)
	}
	if pw, err := ReadReviewerPassword(path); err != nil || pw != "pw1" {
		t.Fatalf("read back %q %v", pw, err)
	}
	dir := filepath.Dir(path)
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("dir %v", st.Mode())
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("file %v", st.Mode())
	}
	bad := func(name string, break_, mend func()) {
		t.Helper()
		break_()
		defer mend()
		if _, err := ReadReviewerPassword(path); err == nil {
			t.Errorf("%s: read", name)
		}
		if err := WriteReviewerPassword(path, "pw2"); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	bad("dir 0755", func() { os.Chmod(dir, 0o755) }, func() { os.Chmod(dir, 0o700) })
	bad("file 0644", func() { os.Chmod(path, 0o644) }, func() { os.Chmod(path, 0o600) })
	elsewhere := filepath.Join(t.TempDir(), "redis.env")
	WritePassword(elsewhere, "theirs")
	bad("file a link", func() { os.Rename(path, path+".bak"); os.Symlink(elsewhere, path) }, func() { os.Remove(path); os.Rename(path+".bak", path) })
	realDir := dir + ".real"
	bad("dir a link", func() { os.Rename(dir, realDir); os.Symlink(realDir, dir) }, func() { os.Remove(dir); os.Rename(realDir, dir) })
	if pw, err := ReadReviewerPassword(path); err != nil || pw != "pw1" {
		t.Fatalf("after the refusals: %q %v", pw, err)
	}
	if _, err := ReadReviewerPassword(""); err == nil {
		t.Error("an empty path read")
	}
}

// users.acl holds each reviewer user with its rules, after the roles and
// before the default user's off line.
func TestACLFileReviewerUsers(t *testing.T) {
	pw := map[string]string{}
	for _, r := range ACLRoles {
		pw[r] = "p-" + r
	}
	pw[ReviewerUser("demo", "reviewer-codex")] = "rc"
	pw[ReviewerUser("demo", ReviewerAnonymous)] = "anon"
	data, err := ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if last := lines[len(lines)-1]; last != "user default off" {
		t.Errorf("last line %q", last)
	}
	var rev []string
	for _, l := range lines {
		if strings.HasPrefix(l, "user rev:") {
			rev = append(rev, l)
		}
	}
	if len(rev) != 2 || !strings.HasPrefix(rev[0], "user rev:demo:- reset on #") || !strings.HasPrefix(rev[1], "user rev:demo:reviewer-codex reset on #") ||
		!strings.HasSuffix(rev[1], strings.Join(ReviewerACLRules("demo", "reviewer-codex"), " ")) {
		t.Errorf("reviewer lines: %q", rev)
	}
	pw["rev:bad"] = "x"
	if _, err := ACLFile(pw); err == nil {
		t.Error("a malformed reviewer user accepted")
	}
}

// reviewer-codex r4: every directory from reviewer-auth down is the
// person's and no link; a link above the role's directory (reviewer-auth
// or the project's) is refused too, and removing a stale file never
// follows one into another directory.
func TestReviewerPasswordFileAncestorsAndRemove(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	path := ReviewerPasswordFile(getenv, "demo", "auditor")
	if err := WriteReviewerPassword(path, "pw"); err != nil {
		t.Fatal(err)
	}
	role := filepath.Dir(path)
	proj := filepath.Dir(role)
	auth := filepath.Dir(proj)
	// A directory elsewhere holding a redis.env (and .prev) that must survive.
	other := filepath.Join(t.TempDir(), "ssh")
	os.MkdirAll(filepath.Join(other, "auditor"), 0o700)
	for _, f := range []string{filepath.Join(other, "redis.env"), filepath.Join(other, "redis.env.prev"), filepath.Join(other, "auditor", "redis.env")} {
		os.WriteFile(f, []byte("keep"), 0o600)
	}
	linked := func(name, dir string) {
		t.Helper()
		os.Rename(dir, dir+".real")
		os.Symlink(other, dir)
		defer func() { os.Remove(dir); os.Rename(dir+".real", dir) }()
		if _, err := ReadReviewerPassword(path); err == nil {
			t.Errorf("%s a link: read", name)
		}
		if err := WriteReviewerPassword(path, "x"); err == nil {
			t.Errorf("%s a link: written", name)
		}
		if err := RemoveReviewerPassword(path); err == nil {
			t.Errorf("%s a link: removed", name)
		}
	}
	linked("role dir", role)
	linked("project dir", proj)
	linked("reviewer-auth", auth)
	for _, f := range []string{filepath.Join(other, "redis.env"), filepath.Join(other, "redis.env.prev"), filepath.Join(other, "auditor", "redis.env")} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "keep" {
			t.Errorf("%s touched: %q %v", f, b, err)
		}
	}
	// A project directory another may write: refused.
	os.Chmod(proj, 0o777)
	if _, err := ReadReviewerPassword(path); err == nil {
		t.Error("a world-writable project dir read")
	}
	os.Chmod(proj, 0o700)
	// The real removal: file and .prev gone; a missing one is no error.
	os.WriteFile(path+".prev", []byte("old"), 0o600)
	if err := RemoveReviewerPassword(path); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + ".prev"} {
		if _, err := os.Lstat(f); err == nil {
			t.Errorf("%s kept", f)
		}
	}
	if err := RemoveReviewerPassword(path); err != nil {
		t.Errorf("removing it again: %v", err)
	}
	if err := RemoveReviewerPassword(""); err == nil {
		t.Error("an empty path removed")
	}
}
