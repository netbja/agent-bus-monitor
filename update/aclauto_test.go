package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The unattended updater and the broker ACL (acl-sync §7, last bullet): it
// never holds admin, so a release whose wanted ACL users differ from the
// running build's, raw, or that carries docs/releases/<tag>.acl, while
// broker.acl is on, is not installed and told once as "needs you".

const wantNow = `{"users": [{"name": "agent", "rules": ["+@all", "%R~*"], "fixed": true}]}`

// aclDeps are noticeDeps with broker.acl on and the running build's want.
func (f *flow) aclDeps(current string, currentErr error) (Deps, *[]Notice) {
	d, ns := f.noticeDeps(quiet, nil)
	d.BrokerACL = func() bool { return true }
	d.ACLWant = func(context.Context) ([]byte, error) { return []byte(current), currentErr }
	return d, ns
}

// untouched: nothing installed, restarted or recorded.
func (f *flow) untouched(t *testing.T, name string) {
	t.Helper()
	if read(t, filepath.Join(f.bin, "agentbus")) != "old agentbus" || len(f.r.restarted) != 0 {
		t.Errorf("%s: installed (restarted %v)", name, f.r.restarted)
	}
	if h := History(Dir(f.env["XDG_STATE_HOME"])); len(h) != 0 {
		t.Errorf("%s: history %+v", name, h)
	}
	if s := Snapshots(Dir(f.env["XDG_STATE_HOME"])); len(s) != 0 {
		t.Errorf("%s: snapshots %v", name, s)
	}
}

func (f *flow) asked(cmd string) bool {
	for _, r := range f.r.ran {
		if strings.Contains(r, cmd) {
			return true
		}
	}
	return false
}

// The new build's want differs: not installed, told once without a wake;
// the new build was asked its want, never an admin verb.
func TestInstallPassRefusesAnACLChange(t *testing.T) {
	f := newFlow(t)
	f.r.aclWant = `{"users": [{"name": "agent", "rules": ["+@all", "%R~*", "-keys"], "fixed": true}]}`
	d, ns := f.aclDeps(wantNow, nil)
	if code := InstallPass(context.Background(), d); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, f.out.String(), f.errw.String())
	}
	f.untouched(t, "a changed want")
	if !strings.Contains(f.out.String(), "not installed automatically: v0.2.0 needs you (broker ACL rules change)") {
		t.Fatalf("out:\n%s", f.out.String())
	}
	if got := f.lastPass(t); got != "skipped" {
		t.Fatalf("last_pass %q", got)
	}
	if !f.asked("agentbus acl want --json") || f.asked("acl check") || f.asked("acl sync") {
		t.Fatalf("ran %v", f.r.ran)
	}
	InstallPass(context.Background(), d)
	if len(*ns) != 1 {
		t.Fatalf("notices %+v", *ns)
	}
	if n := (*ns)[0]; n.Kind != NoticeACL || n.Wake || n.Key != "v0.2.0" || !strings.Contains(n.Text, "v0.2.0 needs you (broker ACL rules change)") || !strings.Contains(n.Text, "agentbus update installs it by hand") {
		t.Fatalf("notice %+v", n)
	}
}

// The same want, however printed, installs; with broker.acl off the new
// build is never asked.
func TestInstallPassSameACLInstalls(t *testing.T) {
	f := newFlow(t)
	f.r.aclWant = `{"users":[{"fixed":true,"rules":["+@all","%R~*"],"name":"agent"}]}` + "\n"
	d, _ := f.aclDeps(wantNow, nil)
	if code := InstallPass(context.Background(), d); code != 0 || read(t, filepath.Join(f.bin, "agentbus")) != "new agentbus" {
		t.Fatalf("same want: exit %d\n%s\n%s", code, f.out.String(), f.errw.String())
	}

	g := newFlow(t)
	g.r.aclWant = "never asked"
	d, _ = g.aclDeps(wantNow, nil)
	d.BrokerACL = func() bool { return false }
	if code := InstallPass(context.Background(), d); code != 0 || read(t, filepath.Join(g.bin, "agentbus")) != "new agentbus" {
		t.Fatalf("acl off: exit %d\n%s", code, g.errw.String())
	}
	if g.asked("acl want") {
		t.Fatalf("acl off asked the want: %v", g.r.ran)
	}
	h := newFlow(t)
	d, _ = h.aclDeps(wantNow, nil)
	d.BrokerACL = nil
	if code := InstallPass(context.Background(), d); code != 0 || h.asked("acl want") {
		t.Fatalf("no BrokerACL: exit %d, ran %v", code, h.r.ran)
	}
}

// Fail closed: a want that cannot be read, on either side, defers the pass:
// nothing installed, nobody told.
func TestInstallPassUnreadableACLDefers(t *testing.T) {
	for name, c := range map[string]struct {
		target, current string
		targetFails     bool
		currentErr      error
		noCurrent       bool
	}{
		"the new build fails":                 {target: wantNow, targetFails: true, current: wantNow},
		"the new build prints text":           {target: "agent +@all\n", current: wantNow},
		"the new build prints null":           {target: "null", current: wantNow},
		"no users":                            {target: `{"version": 1}`, current: `{"version": 1}`},
		"the new build's users are empty":     {target: `{"users": []}`, current: wantNow},
		"the running build's users are empty": {target: wantNow, current: `{"users": []}`},
		"both users lists are empty":          {target: `{"users": []}`, current: `{"users": []}`},
		"the running build fails":             {target: wantNow, currentErr: errors.New("no owner checkout")},
		"no running want":                     {target: wantNow, noCurrent: true},
	} {
		f := newFlow(t)
		f.r.aclWant, f.r.aclWantFail = c.target, c.targetFails
		d, ns := f.aclDeps(c.current, c.currentErr)
		if c.noCurrent {
			d.ACLWant = nil
		}
		code := InstallPass(context.Background(), d)
		if code != 1 || !strings.Contains(f.errw.String(), "whether v0.2.0 changes the broker ACL cannot be read") || !strings.Contains(f.errw.String(), "deferred") {
			t.Errorf("%s: exit %d\n%s\n%s", name, code, f.out.String(), f.errw.String())
		}
		f.untouched(t, name)
		if got := f.lastPass(t); got != "deferred" {
			t.Errorf("%s: last_pass %q", name, got)
		}
		if len(*ns) != 0 {
			t.Errorf("%s: told %+v", name, *ns)
		}
	}
}

// aclFlow tags v0.3.0 carrying docs/releases/v0.3.0.acl (a remake).
func aclFlow(t *testing.T) *flow {
	f := newFlow(t)
	writeFile(t, filepath.Join(f.up, "docs", "releases", "v0.3.0.acl"), "remake\n", 0o644)
	sh(t, f.up, "add", ".")
	sh(t, f.up, "commit", "-qm", "three")
	sh(t, f.up, "tag", "v0.3.0")
	return f
}

// A release carrying its .acl file is not installed while broker.acl is on,
// before anything is built; with it off, it installs. The check pass says
// so.
func TestInstallPassRefusesAnACLRelease(t *testing.T) {
	f := aclFlow(t)
	f.r.aclWant = wantNow
	d, ns := f.aclDeps(wantNow, nil)
	if code := InstallPass(context.Background(), d); code != 0 {
		t.Fatalf("exit %d\n%s", code, f.errw.String())
	}
	f.untouched(t, ".acl")
	if f.asked("go build") || f.asked("acl want") {
		t.Fatalf("built or asked: %v", f.r.ran)
	}
	if len(*ns) != 1 || (*ns)[0].Kind != NoticeACL || !strings.Contains((*ns)[0].Text, "v0.3.0 needs you (broker ACL rules change: it carries docs/releases/v0.3.0.acl)") {
		t.Fatalf("notices %+v", *ns)
	}
	if _, err := os.Stat(d.treeFor("v0.3.0")); err == nil {
		t.Error("a tree was staged")
	}

	g := aclFlow(t)
	d, _ = g.aclDeps(wantNow, nil)
	d.BrokerACL = func() bool { return false }
	if code := InstallPass(context.Background(), d); code != 0 || read(t, filepath.Join(g.bin, "agentbus")) != "new agentbus" {
		t.Fatalf("acl off: exit %d\n%s", code, g.errw.String())
	}

	h := aclFlow(t)
	d, ns = h.aclDeps(wantNow, nil)
	if code := CheckPass(context.Background(), d); code != 0 || !strings.Contains(h.out.String(), "not installed automatically: v0.3.0 needs you (broker ACL rules change") {
		t.Fatalf("check pass: %d\n%s", code, h.out.String())
	}
	if len(*ns) != 1 || (*ns)[0].Kind != NoticeACL {
		t.Fatalf("check pass notices %+v", *ns)
	}
}

// The check pass builds nothing: it says the pass compares the new build's
// ACL rules before it installs.
func TestCheckPassSaysTheACLComparison(t *testing.T) {
	f := newFlow(t)
	d, _ := f.aclDeps(wantNow, nil)
	if code := CheckPass(context.Background(), d); code != 0 {
		t.Fatalf("exit %d\n%s", code, f.errw.String())
	}
	if !strings.Contains(f.out.String(), "broker.acl is on: a pass builds v0.2.0 and installs it only if its broker ACL rules are this build's") {
		t.Fatalf("out:\n%s", f.out.String())
	}
	if f.asked("go build") || f.asked("acl want") {
		t.Fatalf("ran %v", f.r.ran)
	}
}
