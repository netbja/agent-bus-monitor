package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// checkWorld is an ACL-on broker whose fixed users are this build's: acl
// on's first switch-on, then a live fake holding every fixed role with its
// rules, dialled as admin only.
func checkWorld(t *testing.T) (*Installer, *revUsers, UsersDialer) {
	in, live, dial, _, _ := checkWorldOut(t)
	return in, live, dial
}

func checkWorldOut(t *testing.T) (*Installer, *revUsers, UsersDialer, *bytes.Buffer, *fakeRunner) {
	t.Helper()
	ctx := context.Background()
	in, out, f, b := aclWorld(t, map[string]string{})
	if code := in.ACL(ctx, &Prompter{Yes: true}, true, noRefusal, b.login, nil); code != 0 {
		t.Fatalf("first on: %s", out)
	}
	live := &revUsers{usersBroker{live: map[string]string{}, saved: map[string]string{}}, map[string][]string{}}
	for _, r := range bus.ACLRoles {
		live.SetUser(ctx, r, "x", bus.ACLRules(r))
	}
	dial := func(_ context.Context, user, pw string) (ACLUsers, func(), error) {
		if user != bus.ACLAdmin {
			t.Errorf("dialled as %q", user)
		}
		if b.login(ctx, user, pw) != nil {
			return nil, nil, errors.New("WRONGPASS")
		}
		return live, func() {}, nil
	}
	in.BuildID = "test-build"
	return in, live, dial, out, f
}

func TestACLCheckStates(t *testing.T) {
	ctx := context.Background()
	in, live, dial := checkWorld(t)
	r, err := in.ACLCheck(ctx, dial)
	if err != nil || r.State != CheckInSync || len(r.Lines) != 0 || r.Summary != "ACL in sync" {
		t.Fatalf("in sync: %+v %v", r, err)
	}
	// A reviewer named, a project here: two additions, automatic.
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	r, err = in.ACLCheck(ctx, dial)
	if err != nil || r.State != CheckDrift || r.Count(DriftAdd) != 2 || r.Digest == "" {
		t.Fatalf("drift: %+v %v", r, err)
	}
	// A live reviewer user of a project active on the broker with no
	// template here: its removal is blocked (the guard), the additions not.
	live.live["rev:other:reviewer-codex"] = "z"
	in.BrokerProjects = func(context.Context, string, string) ([]string, error) { return []string{"demo", "other"}, nil }
	r, err = in.ACLCheck(ctx, dial)
	if l, _ := lineOf(r.Drift, "rev:other:reviewer-codex"); err != nil || l.Kind != DriftRemove || !strings.Contains(l.Blocked, "no template here for other") {
		t.Errorf("guard: %+v %v", l, err)
	}
	if l, _ := lineOf(r.Drift, "rev:demo:-"); l.Blocked != "" {
		t.Errorf("an addition blocked: %+v", l)
	}
	delete(live.live, "rev:other:reviewer-codex")
	// Nothing was written by the check.
	if len(live.saves) != 0 || len(live.set) != len(bus.ACLRoles) {
		t.Errorf("the check wrote: saves %v set %d", live.saves, len(live.set))
	}
	// A failed read is an error, never in sync.
	live.rulesErr = errors.New("ERR io")
	if _, err := in.ACLCheck(ctx, dial); err == nil {
		t.Error("a failed GETUSER read as a result")
	}
	live.rulesErr, live.listErr = nil, errors.New("ERR io")
	if _, err := in.ACLCheck(ctx, dial); err == nil {
		t.Error("a failed listing read as a result")
	}
	live.listErr, live.probeErr = nil, errors.New("ERR selectors")
	if _, err := in.ACLCheck(ctx, dial); err == nil || !strings.Contains(err.Error(), "Redis 7") {
		t.Errorf("a refused probe: %v", err)
	}
	live.probeErr = nil
	// Admin's file gone: an error, nothing dialled.
	os.Remove(bus.UserPasswordFile(in.Getenv, bus.ACLAdmin))
	if _, err := in.ACLCheck(ctx, func(context.Context, string, string) (ACLUsers, func(), error) {
		t.Error("dialled without admin's password")
		return nil, nil, errors.New("no")
	}); err == nil {
		t.Error("no admin file: no error")
	}
}

// broker.acl off, and a broker another checkout owns: said, no broker read.
func TestACLCheckOffAndElsewhere(t *testing.T) {
	ctx := context.Background()
	in, _, _, _ := aclWorld(t, map[string]string{})
	never := func(context.Context, string, string) (ACLUsers, func(), error) {
		t.Error("dialled")
		return nil, nil, errors.New("no")
	}
	if r, err := in.ACLCheck(ctx, never); err != nil || r.State != CheckOff || r.Summary != "broker ACL off: nothing to sync" {
		t.Errorf("off: %+v %v", r, err)
	}
	in2, _, _ := checkWorld(t)
	in2.Repo = t.TempDir()
	if r, err := in2.ACLCheck(ctx, never); err != nil || r.State != CheckElsewhere || !strings.HasPrefix(r.Summary, "managed from ") {
		t.Errorf("elsewhere: %+v %v", r, err)
	}
}

// No broker container on this host (a busmon over an SSH tunnel, the
// person's Q4): checked on the broker's host only, never a Want from this
// host's templates, no broker read, nothing applied.
func TestACLCheckRemote(t *testing.T) {
	ctx := context.Background()
	in, _, _, _, f := checkWorldOut(t)
	never := func(context.Context, string, string) (ACLUsers, func(), error) {
		t.Error("dialled")
		return nil, nil, errors.New("no")
	}
	f.cmds[inspectOwner] = fakeCmd{err: errors.New("1"), out: "Error: No such object: agent-bus-redis\n"}
	if r, err := in.ACLCheck(ctx, never); err != nil || r.State != CheckRemote || r.Summary != "checked on the broker's host only" || len(r.Lines) != 0 {
		t.Errorf("check: %+v %v", r, err)
	}
	if r, err := in.SyncAll(ctx, never, "0123456789abcdef", "charlie"); err != nil || r.State != CheckRemote || len(r.Applied) != 0 {
		t.Errorf("sync --all: %+v %v", r, err)
	}
	if r, added, err := in.SyncAdds(ctx, never); err != nil || r.State != CheckRemote || len(added) != 0 {
		t.Errorf("sync --adds: %+v %v %v", r, added, err)
	}
	// An owner that cannot be read stays an error, never remote.
	f.cmds[inspectOwner] = fakeCmd{err: errors.New("1"), out: "Cannot connect to the Docker daemon\n"}
	if r, err := in.ACLCheck(ctx, never); err == nil || r.State == CheckRemote {
		t.Errorf("unreadable owner: %+v %v", r, err)
	}
}

// --adds: the reviewer users created, an existing password file kept,
// nothing else touched, one save; a global block or a missing fixed role
// is left alone.
func TestSyncAddsOnlyReviewerAdditions(t *testing.T) {
	ctx := context.Background()
	in, live, dial := checkWorld(t)
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	bus.WriteReviewerPassword(bus.ReviewerPasswordFile(in.Getenv, "demo", "reviewer-codex"), "kept-pw")
	delete(live.live, bus.ACLAgent) // a missing fixed role: the person's
	live.live["rev:old:reviewer-codex"] = "y"
	live.set[bus.ACLMaster] = nil // a ~: the person's
	r, applied, err := in.SyncAdds(ctx, dial)
	if err != nil || !slices.Equal(applied, []string{"rev:demo:-", "rev:demo:reviewer-codex"}) {
		t.Fatalf("applied %v %v (%+v)", applied, err, r)
	}
	if live.live["rev:demo:reviewer-codex"] != "kept-pw" || !slices.Equal(live.set["rev:demo:reviewer-codex"], bus.ReviewerACLRules("demo", "reviewer-codex")) {
		t.Errorf("reviewer-codex: %q %v", live.live["rev:demo:reviewer-codex"], live.set["rev:demo:reviewer-codex"])
	}
	if anon, err := bus.ReadReviewerPassword(bus.ReviewerPasswordFile(in.Getenv, "demo", "-")); err != nil || live.live["rev:demo:-"] != anon {
		t.Errorf("rev:demo:-: %v", err)
	}
	if _, ok := live.live[bus.ACLAgent]; ok || live.live["rev:old:reviewer-codex"] != "y" || live.set[bus.ACLMaster] != nil || len(live.deleted) != 0 {
		t.Errorf("touched beyond additions: deleted %v", live.deleted)
	}
	if len(live.saves) != 1 {
		t.Errorf("saves %v", live.saves)
	}
	// Run again: nothing to add, no save.
	if _, applied, err := in.SyncAdds(ctx, dial); err != nil || len(applied) != 0 || len(live.saves) != 1 {
		t.Errorf("again: %v %v %v", applied, err, live.saves)
	}
	// The default user on: nothing applied.
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "next")
	live.live["default"], live.set["default"] = "", nil
	if r, applied, err := in.SyncAdds(ctx, dial); err != nil || len(applied) != 0 || len(r.Blocked) == 0 {
		t.Errorf("default on: %v %v %+v", applied, err, r.Blocked)
	}
	// Another ACL change running: refused after the wait, nothing applied.
	unlock, err := lockACL(in.Getenv, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := aclLockWait
	aclLockWait = 10 * time.Millisecond
	if _, applied, err := in.SyncAdds(ctx, dial); !errors.Is(err, ErrACLBusy) || len(applied) != 0 {
		t.Errorf("locked: %v %v", applied, err)
	}
	aclLockWait = old
	unlock()
	// A failed SETUSER: an error naming it, no save.
	delete(live.live, "default")
	live.refuse = "rev:next:-"
	if _, _, err := in.SyncAdds(ctx, dial); err == nil || !strings.Contains(err.Error(), "rev:next:-") || len(live.saves) != 1 {
		t.Errorf("refused: %v %v", err, live.saves)
	}
}

// ./setup.sh status's drift line: the summary and its lines from the
// person's shell; under an agent, said and not read; a failed check said.
func TestStatusShowsTheDrift(t *testing.T) {
	ctx := context.Background()
	in, live, dial, out, f := checkWorldOut(t)
	f.cmds["docker exec agent-bus-redis sh -c if [ -f /data/users.acl ]; then echo yes; else echo no; fi"] = fakeCmd{out: "yes\n"}
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	in.Users, in.Refuse = dial, noRefusal
	out.Reset()
	in.aclLine(ctx, true)
	if s := out.String(); !strings.Contains(s, "broker ACL drift: ACL out of sync: +2 to add, -0 to remove, ~0 rules to update (digest ") ||
		!strings.Contains(s, "•   + rev:demo:reviewer-codex\n") || !strings.Contains(s, "•   + rev:demo:-\n") {
		t.Errorf("drift:\n%s", s)
	}
	in.Refuse = func(context.Context) string { return "under an agent" }
	in.Users = func(context.Context, string, string) (ACLUsers, func(), error) {
		t.Error("dialled under an agent")
		return nil, nil, errors.New("no")
	}
	out.Reset()
	in.aclLine(ctx, true)
	if !strings.Contains(out.String(), "checked from the person's shell only") {
		t.Errorf("agent:\n%s", out)
	}
	in.Refuse, in.Users = noRefusal, dial
	live.listErr = errors.New("ERR io")
	out.Reset()
	in.aclLine(ctx, true)
	if !strings.Contains(out.String(), "broker ACL drift: cannot be checked (the broker's users cannot be listed (ERR io))") {
		t.Errorf("failed:\n%s", out)
	}
}
