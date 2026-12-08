package update

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The manual update and the broker ACL (acl-sync §7): with broker.acl on,
// agentbus update stages the new build first, shows that build's acl check
// lines and digest in the plan before the person's yes, and runs its acl
// sync --all --expect <digest> after the swap and before the services
// restart. A sync that fails rolls back, and the rollback re-syncs with the
// previous build, unless the digest had changed (nothing was applied).

const driftNew = `{"state": "drift", "summary": "ACL out of sync: +1 to add, -0 to remove, ~1 rules to update",
 "lines": [{"kind": "+", "user": "rev:demo:reviewer-codex", "auto": true}, {"kind": "~", "user": "agent", "detail": "-keys"}],
 "digest": "D1"}`

const driftOld = `{"state": "drift", "summary": "ACL out of sync: +0 to add, -1 to remove, ~0 rules to update",
 "lines": [{"kind": "-", "user": "rev:demo:reviewer-codex"}], "digest": "D0"}`

const inSync = `{"state": "in-sync", "summary": "ACL in sync", "lines": [], "digest": "D9"}`

// aclOn is f's deps with broker.acl on.
func (f *flow) aclOn() Deps {
	d := f.deps(false)
	d.BrokerACL = func() bool { return true }
	return d
}

// index is the first command run containing s, -1 when none.
func (f *flow) index(s string) int {
	return slices.IndexFunc(f.r.ran, func(r string) bool { return strings.Contains(r, s) })
}

func TestManualUpdateShowsAndSyncsTheACL(t *testing.T) {
	f := newFlow(t)
	f.r.aclCheck = driftNew
	if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, f.out.String(), f.errw.String())
	}
	out := f.out.String()
	for _, want := range []string{
		"  broker ACL   ACL out of sync: +1 to add, -0 to remove, ~1 rules to update (digest D1)",
		"    + rev:demo:reviewer-codex",
		"    ~ agent (-keys)",
		"  broker ACL   v0.2.0 runs acl sync --all --expect D1 after the swap, before any restart",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	// The plan is printed before the install: the lines come before it.
	if strings.Index(out, "broker ACL   ACL out of sync") > strings.Index(out, "installed") {
		t.Errorf("the ACL lines after the install:\n%s", out)
	}
	if !slices.Equal(f.r.synced, []string{"new agentbus: acl sync --all --expect D1"}) {
		t.Fatalf("synced %v", f.r.synced)
	}
	// After the swap (the bin dir holds the new build), before any restart.
	if s, r := f.index("acl sync"), f.index("service restart"); s < 0 || r < 0 || s > r {
		t.Fatalf("sync at %d, first restart at %d: %v", s, r, f.r.ran)
	}
	if h := History(Dir(f.env["XDG_STATE_HOME"])); len(h) != 1 || !h[0].OK {
		t.Fatalf("history %+v", h)
	}
	m, err := ReadManifest(filepath.Join(Dir(f.env["XDG_STATE_HOME"]), Snapshots(Dir(f.env["XDG_STATE_HOME"]))[0]))
	if err != nil || !m.ACLSync {
		t.Fatalf("manifest acl_sync %v %v", m.ACLSync, err)
	}
}

// In sync: said, and no sync runs.
func TestManualUpdateACLInSync(t *testing.T) {
	f := newFlow(t)
	f.r.aclCheck = inSync
	if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 0 {
		t.Fatalf("exit %d\n%s", code, f.errw.String())
	}
	if !strings.Contains(f.out.String(), "  broker ACL   ACL in sync") || len(f.r.synced) != 0 {
		t.Fatalf("synced %v\n%s", f.r.synced, f.out.String())
	}
}

// broker.acl off: the new build is never asked, nothing is staged before the
// yes; --check stages nothing and says when the lines come.
func TestManualUpdateACLOffAndCheck(t *testing.T) {
	f := newFlow(t)
	if code := Run(context.Background(), f.deps(false), Options{Project: "a", Yes: true}); code != 0 || f.index("acl ") >= 0 {
		t.Fatalf("acl off: exit %d, ran %v", code, f.r.ran)
	}
	g := newFlow(t)
	g.r.aclCheck = driftNew
	if code := Run(context.Background(), g.aclOn(), Options{Project: "a", Check: true}); code != 0 {
		t.Fatalf("check: exit %d\n%s", code, g.errw.String())
	}
	if g.index("go build") >= 0 || g.index("acl ") >= 0 {
		t.Fatalf("--check built or asked: %v", g.r.ran)
	}
	if !strings.Contains(g.out.String(), "  broker ACL   broker.acl is on: agentbus update builds v0.2.0 and shows its ACL lines before your yes") {
		t.Fatalf("check:\n%s", g.out.String())
	}
}

// Fail closed: the new build's check that fails, prints no state, or has a
// global block refuses the update before the yes: nothing installed,
// nothing synced, no snapshot. A release carrying its .acl file (a remake)
// is refused too, before anything is built.
func TestManualUpdateACLRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		check string
		fail  bool
		want  string
	}{
		"the check fails":   {fail: true, want: "the broker ACL cannot be checked by v0.2.0"},
		"not JSON":          {check: "ACL in sync\n", want: "the broker ACL cannot be checked by v0.2.0"},
		"no state":          {check: `{"lines": []}`, want: "the broker ACL cannot be checked by v0.2.0"},
		"a drift no digest": {check: `{"state": "drift", "lines": [{"kind": "+", "user": "x"}]}`, want: "the broker ACL cannot be checked by v0.2.0"},
		"blocked":           {check: `{"state": "drift", "summary": "ACL blocked", "lines": [], "blocked": ["admin is missing"], "digest": "D2"}`, want: "v0.2.0's broker ACL sync is blocked: admin is missing"},
	} {
		f := newFlow(t)
		f.r.aclCheck, f.r.aclCheckFail = c.check, c.fail
		code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true})
		if code != 1 || !strings.Contains(f.errw.String(), c.want) || !strings.Contains(f.errw.String(), "nothing installed") {
			t.Errorf("%s: exit %d\n%s", name, code, f.errw.String())
		}
		f.untouched(t, name)
		if len(f.r.synced) != 0 {
			t.Errorf("%s: synced %v", name, f.r.synced)
		}
	}
	f := aclFlow(t)
	f.r.aclCheck = inSync
	code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true})
	if code != 1 || !strings.Contains(f.errw.String(), "v0.3.0 carries docs/releases/v0.3.0.acl") || f.index("go build") >= 0 {
		t.Fatalf(".acl: exit %d, ran %v\n%s", code, f.r.ran, f.errw.String())
	}
	f.untouched(t, ".acl")
}

// The digest changed between the plan and the sync: the sync applied
// nothing, the update rolls back, and the old build syncs nothing.
func TestManualUpdateACLDigestChangedRollsBack(t *testing.T) {
	f := newFlow(t)
	f.r.aclCheck, f.r.oldACLCheck, f.r.aclSyncExit = driftNew, driftOld, 3
	if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(f.errw.String(), "the broker ACL changed since the plan (digest D1): nothing synced") || !strings.Contains(f.out.String(), "rolled back to v0.1.0") {
		t.Fatalf("out:\n%s\n%s", f.out.String(), f.errw.String())
	}
	if read(t, filepath.Join(f.bin, "agentbus")) != "old agentbus" || len(f.r.restarted) != 0 {
		t.Fatalf("not rolled back: restarted %v", f.r.restarted)
	}
	if !slices.Equal(f.r.synced, []string{"new agentbus: acl sync --all --expect D1"}) {
		t.Fatalf("synced %v", f.r.synced)
	}
}

// A sync that fails otherwise, or a restart after a sync that worked: the
// rollback runs the old build's check and syncs its drift, before the
// services restart on it.
func TestManualUpdateACLRollbackResyncs(t *testing.T) {
	for name, set := range map[string]func(f *flow){
		"the sync fails":  func(f *flow) { f.r.aclSyncExit = 1 },
		"a restart fails": func(f *flow) { f.r.neverOK = "a dispatch" },
		"the old in sync": func(f *flow) { f.r.aclSyncExit, f.r.oldACLCheck = 1, inSync },
	} {
		f := newFlow(t)
		f.r.aclCheck, f.r.oldACLCheck = driftNew, driftOld
		set(f)
		if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 1 || !strings.Contains(f.out.String(), "rolled back to v0.1.0") {
			t.Fatalf("%s: exit %d\n%s\n%s", name, code, f.out.String(), f.errw.String())
		}
		want := []string{"new agentbus: acl sync --all --expect D1", "old agentbus: acl sync --all --expect D0"}
		if f.r.oldACLCheck == inSync {
			want = want[:1]
		}
		if !slices.Equal(f.r.synced, want) {
			t.Fatalf("%s: synced %v", name, f.r.synced)
		}
	}
	// The old build's drift is blocked: no sync is tried, the rollback failed.
	g := newFlow(t)
	g.r.aclCheck, g.r.aclSyncExit = driftNew, 1
	g.r.oldACLCheck = `{"state": "drift", "summary": "ACL blocked", "lines": [], "blocked": ["admin is missing"], "digest": "D3"}`
	if code := Run(context.Background(), g.aclOn(), Options{Project: "a", Yes: true}); code != 1 || !strings.Contains(g.errw.String(), "the broker ACL: the sync is blocked: admin is missing") {
		t.Fatalf("old blocked: exit %d\n%s", code, g.errw.String())
	}
	if len(g.r.synced) != 1 {
		t.Fatalf("old blocked: synced %v", g.r.synced)
	}
	// The old build's sync fails: the rollback failed, its commands say how.
	f := newFlow(t)
	f.r.aclCheck, f.r.oldACLCheck, f.r.aclSyncExit, f.r.oldSyncFail = driftNew, driftOld, 1, true
	if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 1 {
		t.Fatalf("old sync fails: exit %d", code)
	}
	if e := f.errw.String(); !strings.Contains(e, "the rollback failed too") || !strings.Contains(e, "agentbus acl check, then agentbus acl sync --all --expect <its digest>") {
		t.Fatalf("old sync fails:\n%s", e)
	}
}

// agentbus update --rollback of an update that synced re-syncs with the
// restored build (Restore, run by the snapshot's own binary).
func TestRestoreResyncsTheACL(t *testing.T) {
	f := newFlow(t)
	f.r.aclCheck, f.r.oldACLCheck = driftNew, driftOld
	if code := Run(context.Background(), f.aclOn(), Options{Project: "a", Yes: true}); code != 0 {
		t.Fatalf("install: %d\n%s", code, f.errw.String())
	}
	id := Snapshots(Dir(f.env["XDG_STATE_HOME"]))[0]
	install := len(f.r.ran) // what Restore runs starts here
	if code := Restore(context.Background(), f.aclOn(), id); code != 0 {
		t.Fatalf("restore: %d\n%s", code, f.errw.String())
	}
	if !slices.Equal(f.r.synced, []string{"new agentbus: acl sync --all --expect D1", "old agentbus: acl sync --all --expect D0"}) {
		t.Fatalf("synced %v", f.r.synced)
	}
	if _, err := os.Stat(filepath.Join(f.bin, "agentbus")); err != nil {
		t.Fatal(err)
	}
	// The restored build's rules first, then its services (foureyes): a rule
	// the new build added must not lock out a service restarted on the old.
	ran := f.r.ran[install:]
	sync := slices.IndexFunc(ran, func(r string) bool { return strings.Contains(r, "--expect D0") })
	var restarts []int
	for i, r := range ran {
		if strings.Contains(r, "service restart") {
			restarts = append(restarts, i)
		}
	}
	if sync < 0 || len(restarts) < 2 || sync > restarts[0] {
		t.Fatalf("the rollback's sync at %d, its restarts at %v: %v", sync, restarts, ran)
	}
}
