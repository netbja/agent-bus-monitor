package setup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// acl-sync §10 on a real server (its own, started here, as
// TestReviewerUsersOnADisposableRedis): the broker's canonical form is what
// is compared, so a fresh users.acl (acl on's) plans no line; a probe leaves
// no user; a re-rule and a nopass user are seen; RESP2 and RESP3 alike.
func TestACLSyncOnADisposableRedis(t *testing.T) {
	pw, sock, aclfile, data := aclRedis(t)
	codex, anon := bus.ReviewerUser("demo", "reviewer-codex"), bus.ReviewerUser("demo", "-")
	ctx := context.Background()
	want := fixedWant(revWant("demo", "reviewer-codex"), revWant("demo", bus.ReviewerAnonymous))
	for _, proto := range []int{2, 3} {
		admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAdmin, Password: pw[bus.ACLAdmin], Protocol: proto})
		defer admin.Close()
		rec := &cmdRecorder{}
		admin.AddHook(rec)
		u := RedisUsers{C: admin}
		before, _ := admin.Do(ctx, "ACL", "LIST").StringSlice()
		w := want
		w.Users = slices.Clone(want.Users)
		if err := Canonicalize(ctx, u, &w); err != nil {
			t.Fatalf("RESP%d: %v", proto, err)
		}
		live, err := ReadLive(ctx, u)
		if err != nil {
			t.Fatalf("RESP%d: %v", proto, err)
		}
		if d := Plan(w, live, ActiveProjects{}, "b"); len(d.Lines) != 0 || len(d.Blocked) != 0 {
			t.Errorf("RESP%d: a fresh users.acl drifts (a literal compare?):\n%s", proto, strings.Join(d.Text(), "\n"))
		}
		// Each probe is one MULTI ... EXEC: its user is never seen by
		// another client (foureyes r1).
		if len(rec.tx) != len(w.Users) {
			t.Errorf("RESP%d: %d transactions for %d probes", proto, len(rec.tx), len(w.Users))
		}
		for _, tx := range rec.tx {
			if len(tx) != 5 || tx[0] != "multi" || tx[4] != "exec" || !strings.HasPrefix(tx[1], "acl setuser aclsync-probe-") || !strings.HasPrefix(tx[3], "acl deluser aclsync-probe-") {
				t.Errorf("RESP%d: a probe outside one transaction: %q", proto, tx)
			}
		}
		// A probe leaves nothing: the same users, the file untouched.
		if after, _ := admin.Do(ctx, "ACL", "LIST").StringSlice(); !slices.Equal(before, after) {
			t.Errorf("RESP%d: the users changed:\n%v\n%v", proto, before, after)
		}
		if saved, _ := os.ReadFile(aclfile); string(saved) != string(data) {
			t.Errorf("RESP%d: users.acl changed", proto)
		}
	}
	admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAdmin, Password: pw[bus.ACLAdmin]})
	defer admin.Close()
	u := RedisUsers{C: admin}
	w := want
	w.Users = slices.Clone(want.Users)
	if err := Canonicalize(ctx, u, &w); err != nil {
		t.Fatal(err)
	}
	// A re-rule (agent loses a kind), a nopass user with other rules
	// (observer), a missing reviewer user, an unknown user.
	admin.Do(ctx, "ACL", "SETUSER", bus.ACLAgent, "~*:extra")
	admin.Do(ctx, "ACL", "SETUSER", bus.ACLObserver, "nopass", "+get")
	admin.Do(ctx, "ACL", "DELUSER", anon)
	admin.Do(ctx, "ACL", "SETUSER", "someone", "on", ">x", "+ping")
	// The login (security r1 F1): master on nopass, reviewer-codex with a
	// second password, each with its rules unchanged. (Valkey shows no
	// sanitize-payload flag; Redis does: TestPlanSeesTheLogin covers it.)
	admin.Do(ctx, "ACL", "SETUSER", bus.ACLMaster, "nopass")
	admin.Do(ctx, "ACL", "SETUSER", codex, ">second")
	live, err := ReadLive(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	d := Plan(w, live, ActiveProjects{}, "b")
	if l, _ := lineOf(d, bus.ACLAgent); l.Kind != DriftRules || !strings.Contains(l.Detail, "-~*:extra") || l.Blocked != "" {
		t.Errorf("agent: %+v", l)
	}
	if l, _ := lineOf(d, bus.ACLObserver); l.Kind != DriftRules || !strings.Contains(l.Blocked, "nopass") {
		t.Errorf("observer: %+v", l)
	}
	if l, _ := lineOf(d, anon); l.Kind != DriftAdd || !l.Auto {
		t.Errorf("anon: %+v", l)
	}
	if l, _ := lineOf(d, "someone"); l.Kind != DriftUnknown {
		t.Errorf("someone: %+v", l)
	}
	if l, _ := lineOf(d, bus.ACLMaster); l.Kind != DriftRules || l.Blocked != BlockNoPass {
		t.Errorf("master: %+v", l)
	}
	if l, _ := lineOf(d, codex); l.Kind != DriftRules || l.Blocked != BlockPasswords || !strings.Contains(l.Detail, "2 passwords") {
		t.Errorf("codex: %+v", l)
	}
	if len(d.Lines) != 6 {
		t.Errorf("lines:\n%s", strings.Join(d.Text(), "\n"))
	}
	// A hash is read for a live user with a password, never for nopass.
	for _, l := range live {
		if l.Name == codex && len(l.Hashes) != 2 || l.Name == bus.ACLObserver && !l.NoPass {
			t.Errorf("%s: %+v", l.Name, l.Canon)
		}
	}
}

// aclRedis starts a disposable redis-server of its own on a users.acl of
// every fixed role (password p-<role>) and demo's two reviewer users;
// skipped without the Redis tests' opt-in or a redis-server.
func aclRedis(t *testing.T) (pw map[string]string, sock, aclfile string, data []byte) {
	t.Helper()
	if os.Getenv("AGENTBUS_TEST_REDIS_URL") == "" {
		t.Skip("Redis integration test: set AGENTBUS_TEST_REDIS_URL (this one starts its own disposable redis-server)")
	}
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("no redis-server on PATH")
	}
	pw = map[string]string{}
	for _, u := range bus.ACLRoles {
		pw[u] = "p-" + u
	}
	pw[bus.ReviewerUser("demo", "reviewer-codex")], pw[bus.ReviewerUser("demo", "-")] = "rc", "anon"
	data, err = bus.ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aclfile, sock = filepath.Join(dir, "users.acl"), filepath.Join(dir, "r.sock")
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
	return pw, sock, aclfile, data
}

// acl-sync §10 ~: a re-rule by the hash GETUSER shows keeps the password
// (the old one logs in after it) and an open connection (it answers PING),
// and narrows that connection at once (a write the new rules drop is
// NOPERM on it); no hash refuses. The audit is written as admin.
func TestReRuleKeepsThePasswordOnADisposableRedis(t *testing.T) {
	pw, sock, _, _ := aclRedis(t)
	ctx := context.Background()
	admin := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAdmin, Password: pw[bus.ACLAdmin]})
	defer admin.Close()
	u := RedisUsers{C: admin}
	if err := admin.Do(ctx, "ACL", "SETUSER", bus.ACLAgent, "~zz-extra", "+set").Err(); err != nil {
		t.Fatal(err)
	}
	agent := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAgent, Password: pw[bus.ACLAgent], PoolSize: 1})
	defer agent.Close()
	if err := agent.Set(ctx, "zz-extra", "1", 0).Err(); err != nil {
		t.Fatalf("the extra rule before the re-rule: %v", err)
	}
	c, ok, err := u.Rules(ctx, bus.ACLAgent)
	if err != nil || !ok || len(c.Hashes) != 1 {
		t.Fatalf("GETUSER: %+v %v %v", c, ok, err)
	}
	if err := u.ReRule(ctx, bus.ACLAgent, "", bus.ACLRules(bus.ACLAgent)); err == nil {
		t.Error("a re-rule with no hash went through")
	}
	if err := u.ReRule(ctx, bus.ACLAgent, c.Hashes[0], bus.ACLRules(bus.ACLAgent)); err != nil {
		t.Fatal(err)
	}
	if err := agent.Ping(ctx).Err(); err != nil {
		t.Errorf("the open connection after the re-rule: %v", err)
	}
	if err := agent.Set(ctx, "zz-extra", "2", 0).Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Errorf("the dropped rule on the open connection: %v", err)
	}
	fresh := redis.NewClient(&redis.Options{Network: "unix", Addr: sock, Username: bus.ACLAgent, Password: pw[bus.ACLAgent]})
	defer fresh.Close()
	if err := fresh.Ping(ctx).Err(); err != nil {
		t.Errorf("the old password after the re-rule: %v", err)
	}
	after, _, _ := u.Rules(ctx, bus.ACLAgent)
	if !after.On || !slices.Equal(after.Hashes, c.Hashes) {
		t.Errorf("after: %+v", after)
	}
	w := fixedWant()
	if err := Canonicalize(ctx, u, &w); err != nil {
		t.Fatal(err)
	}
	live, _ := ReadLive(ctx, u)
	if d := Plan(w, live, ActiveProjects{}, "b"); slices.ContainsFunc(d.Lines, func(l DriftLine) bool { return l.User == bus.ACLAgent }) {
		t.Errorf("agent still drifts: %v", d.Text())
	}
	e := bus.AuditEntry{Action: "acl-sync", Actor: "charlie", Typed: "yes", Target: bus.ACLAgent, Ref: "0123456789abcdef", Outcome: bus.AuditOK, Detail: "rules"}
	if err := u.Audit(ctx, "demo", e); err != nil {
		t.Fatal(err)
	}
	if n, err := admin.XLen(ctx, bus.AuditKey("demo")).Result(); err != nil || n != 1 {
		t.Errorf("demo's audit: %d %v", n, err)
	}
}

// cmdRecorder records each transaction's commands, lower case.
type cmdRecorder struct{ tx [][]string }

func (r *cmdRecorder) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (r *cmdRecorder) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (r *cmdRecorder) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		var tx []string
		probe := false
		for _, c := range cmds {
			var w []string
			for i, a := range c.Args() {
				if i > 2 {
					break
				}
				w = append(w, strings.ToLower(fmt.Sprint(a)))
			}
			tx = append(tx, strings.Join(w, " "))
			probe = probe || strings.Contains(tx[len(tx)-1], "aclsync-probe-")
		}
		if probe { // the connection's own setup pipeline is not a probe
			r.tx = append(r.tx, tx)
		}
		return next(ctx, cmds)
	}
}
