package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
)

// syncAllWorld is checkWorld with a reviewer named for demo, the broker
// holding demo only (no project without its template: removals not blocked).
func syncAllWorld(t *testing.T) (*Installer, *revUsers, UsersDialer) {
	t.Helper()
	in, live, dial := checkWorld(t)
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo")
	in.BrokerProjects = func(context.Context, string, string) ([]string, error) { return []string{"demo"}, nil }
	return in, live, dial
}

func auditsOf(live *revUsers, project string) []string {
	var out []string
	for _, e := range live.audits[project] {
		out = append(out, e.Outcome+" "+e.Target+" "+strings.TrimSuffix(strings.Fields(e.Detail)[0], ":"))
	}
	slices.Sort(out)
	return out
}

// acl sync --all (acl-sync §6): with the digest the person confirmed, under
// the lock, a fresh plan's every line applied: a removal deleted with its
// password file, a re-rule keeping the user's own hash, a fixed role added
// from its password file, the reviewer additions; one save; one audit entry
// per line, a reviewer user's in its project, a fixed role's in every
// project of the broker.
func TestSyncAllAppliesTheConfirmedDrift(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.live["rev:old:reviewer-codex"], live.set["rev:old:reviewer-codex"] = "y", nil
	oldFile := bus.ReviewerPasswordFile(in.Getenv, "old", "reviewer-codex")
	if err := bus.WriteReviewerPassword(oldFile, "y"); err != nil {
		t.Fatal(err)
	}
	live.set[bus.ACLMaster] = nil   // a ~
	delete(live.live, bus.ACLAgent) // a missing fixed role
	agentPW, err := bus.ReadPassword(bus.UserPasswordFile(in.Getenv, bus.ACLAgent))
	if err != nil {
		t.Fatal(err)
	}
	before, err := in.ACLCheck(ctx, dial)
	if err != nil || before.Count(DriftAdd) != 3 || before.Count(DriftRemove) != 1 || before.Count(DriftRules) != 1 {
		t.Fatalf("drift: %+v %v", before, err)
	}
	res, err := in.SyncAll(ctx, dial, before.Digest, "charlie")
	if err != nil {
		t.Fatalf("sync: %v (%+v)", err, res)
	}
	if len(res.Applied) != 5 {
		t.Errorf("applied %+v", res.Applied)
	}
	if !slices.Equal(live.deleted, []string{"rev:old:reviewer-codex"}) {
		t.Errorf("deleted %v", live.deleted)
	}
	if _, err := os.Lstat(oldFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the removed user's password file: %v", err)
	}
	if !slices.Equal(live.rerules, []string{bus.ACLMaster + " #h-" + bus.ACLMaster}) || !slices.Equal(live.set[bus.ACLMaster], bus.ACLRules(bus.ACLMaster)) {
		t.Errorf("re-rule: %v %v", live.rerules, live.set[bus.ACLMaster])
	}
	if live.live[bus.ACLAgent] != agentPW || !slices.Equal(live.set[bus.ACLAgent], bus.ACLRules(bus.ACLAgent)) {
		t.Errorf("agent added %q %v", live.live[bus.ACLAgent], live.set[bus.ACLAgent])
	}
	if _, ok := live.live["rev:demo:reviewer-codex"]; !ok {
		t.Error("the reviewer addition is not applied")
	}
	if len(live.saves) != 1 {
		t.Errorf("saves %v", live.saves)
	}
	if after, err := in.ACLCheck(ctx, dial); err != nil || after.State != CheckInSync {
		t.Errorf("after: %+v %v", after, err)
	}
	if got, want := auditsOf(live, "demo"), []string{"ok agent add", "ok master rules", "ok rev:demo:- add", "ok rev:demo:reviewer-codex add"}; !slices.Equal(got, want) {
		t.Errorf("demo's audit %v, want %v", got, want)
	}
	if got := auditsOf(live, "old"); !slices.Equal(got, []string{"ok rev:old:reviewer-codex remove"}) {
		t.Errorf("old's audit %v", got)
	}
	for _, e := range live.audits["demo"] {
		if e.Action != "acl-sync" || e.Actor != "charlie" || e.Typed != "yes" || e.Ref != before.Digest {
			t.Errorf("entry %+v", e)
		}
	}
}

// A digest other than the fresh plan's: nothing changed, the fresh drift
// returned to be shown again, the refusal audited.
func TestSyncAllRefusesAStaleDigest(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.set[bus.ACLMaster] = nil
	before, _ := in.ACLCheck(ctx, dial)
	res, err := in.SyncAll(ctx, dial, "0123456789abcdef", "charlie")
	if !errors.Is(err, ErrDriftChanged) || res.Digest != before.Digest || len(res.Applied) != 0 {
		t.Fatalf("stale: %v %+v", err, res)
	}
	if len(live.saves) != 0 || len(live.rerules) != 0 || len(live.deleted) != 0 {
		t.Errorf("changed: saves %v rerules %v deleted %v", live.saves, live.rerules, live.deleted)
	}
	if _, ok := live.live["rev:demo:-"]; ok {
		t.Error("an addition applied under a stale digest")
	}
	if got := auditsOf(live, "demo"); len(got) != 1 || !strings.HasPrefix(got[0], "refused") {
		t.Errorf("audit %v", got)
	}
	// An empty digest is never a confirmation.
	if _, err := in.SyncAll(ctx, dial, "", "charlie"); !errors.Is(err, ErrDriftChanged) || len(live.saves) != 0 {
		t.Errorf("empty digest: %v", err)
	}
}

// A blocked line is left as it is (nopass, the guard), an unknown user
// too; the rest applies.
func TestSyncAllLeavesBlockedLines(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.nopass = map[string]bool{bus.ACLMaster: true} // ~ blocked: nopass
	live.set[bus.ACLMaster] = nil
	live.live["rev:other:reviewer-codex"] = "z" // - blocked: other active, no template
	live.live["eve"] = "e"                      // ? left alone
	in.BrokerProjects = func(context.Context, string, string) ([]string, error) { return []string{"demo", "other"}, nil }
	before, _ := in.ACLCheck(ctx, dial)
	res, err := in.SyncAll(ctx, dial, before.Digest, "charlie")
	if err != nil {
		t.Fatalf("%v %+v", err, res)
	}
	if len(live.rerules) != 0 || len(live.deleted) != 0 || live.live["eve"] != "e" || live.live["rev:other:reviewer-codex"] != "z" {
		t.Errorf("a blocked or unknown line acted on: rerules %v deleted %v", live.rerules, live.deleted)
	}
	if _, ok := live.live["rev:demo:-"]; !ok || len(live.saves) != 1 {
		t.Errorf("the unblocked additions: saves %v", live.saves)
	}
}

// A global block refuses the whole sync, the digest right or not.
func TestSyncAllRefusesWhileBlocked(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.live["default"], live.set["default"] = "", nil // the default user on
	before, _ := in.ACLCheck(ctx, dial)
	if _, err := in.SyncAll(ctx, dial, before.Digest, "charlie"); !errors.Is(err, ErrSyncBlocked) || len(live.saves) != 0 {
		t.Fatalf("blocked: %v saves %v", err, live.saves)
	}
	if _, ok := live.live["rev:demo:-"]; ok {
		t.Error("applied while blocked")
	}
}

// A missing fixed role whose password file is missing: refused before any
// write, the broker's and the reviewer password files' alike.
func TestSyncAllFixedRoleNeedsItsFile(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	delete(live.live, bus.ACLAgent)
	if err := os.Remove(bus.UserPasswordFile(in.Getenv, bus.ACLAgent)); err != nil {
		t.Fatal(err)
	}
	before, _ := in.ACLCheck(ctx, dial)
	set := len(live.set)
	_, err := in.SyncAll(ctx, dial, before.Digest, "charlie")
	if err == nil || !strings.Contains(err.Error(), bus.ACLAgent) {
		t.Fatalf("missing file: %v", err)
	}
	if len(live.saves) != 0 || len(live.set) != set || len(live.rerules) != 0 || len(live.deleted) != 0 {
		t.Errorf("wrote: saves %v set %d→%d", live.saves, set, len(live.set))
	}
	if _, ok := live.live["rev:demo:-"]; ok {
		t.Error("an addition applied before the refusal")
	}
	if _, err := os.Lstat(bus.ReviewerPasswordFile(in.Getenv, "demo", "-")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a reviewer password file written before the refusal: %v", err)
	}
}

// The lock, a failed write and a failed save: each said, the save never
// claimed; a failure is audited as failed.
func TestSyncAllFailures(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.set[bus.ACLMaster] = nil
	before, _ := in.ACLCheck(ctx, dial)

	unlock, err := lockACL(in.Getenv, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := aclLockWait
	aclLockWait = 10 * time.Millisecond
	if _, err := in.SyncAll(ctx, dial, before.Digest, "charlie"); !errors.Is(err, ErrACLBusy) {
		t.Errorf("locked: %v", err)
	}
	aclLockWait = old
	unlock()

	live.reruleErr = errors.New("ERR rules")
	if _, err := in.SyncAll(ctx, dial, before.Digest, "charlie"); err == nil || !strings.Contains(err.Error(), bus.ACLMaster) || len(live.saves) != 0 {
		t.Errorf("re-rule refused: %v saves %v", err, live.saves)
	}
	if got := auditsOf(live, "demo"); !slices.Contains(got, "failed master rules") {
		t.Errorf("failure not audited: %v", got)
	}
	live.reruleErr = nil
	live.audits = nil

	live.live["rev:old:reviewer-codex"], live.set["rev:old:reviewer-codex"] = "y", nil
	oldFile := bus.ReviewerPasswordFile(in.Getenv, "old", "reviewer-codex")
	if err := bus.WriteReviewerPassword(oldFile, "y"); err != nil {
		t.Fatal(err)
	}
	now, _ := in.ACLCheck(ctx, dial)
	live.saveErr = errors.New("ERR disk")
	res, err := in.SyncAll(ctx, dial, now.Digest, "charlie")
	if err == nil || !strings.Contains(err.Error(), "ACL SAVE") || len(res.Applied) != 4 {
		t.Errorf("save failed: %v %+v", err, res.Applied)
	}
	// Every line applied live is audited as failed, each in its project.
	if got, want := auditsOf(live, "demo"), []string{"failed master rules", "failed rev:demo:- add", "failed rev:demo:reviewer-codex add"}; !slices.Equal(got, want) {
		t.Errorf("demo's audit %v, want %v", got, want)
	}
	if got := auditsOf(live, "old"); !slices.Equal(got, []string{"failed rev:old:reviewer-codex remove"}) {
		t.Errorf("old's audit %v", got)
	}
	// Not saved: a restart reloads the removed user, so its file stays.
	if _, err := os.Lstat(oldFile); err != nil {
		t.Errorf("a removal's password file gone before the save: %v", err)
	}
	live.saveErr = nil
	live.audits = nil

	// Saved, but the audit cannot be written: said, the change kept.
	live.set[bus.ACLMaster] = nil
	now, _ = in.ACLCheck(ctx, dial)
	live.auditErr = errors.New("NOPERM")
	if _, err := in.SyncAll(ctx, dial, now.Digest, "charlie"); err == nil || !strings.Contains(err.Error(), "audit") {
		t.Errorf("audit failed: %v", err)
	}
}

// SyncAdds audits each reviewer user it adds, as auto, in its project.
func TestSyncAddsAudits(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	if _, applied, err := in.SyncAdds(ctx, dial); err != nil || len(applied) != 2 {
		t.Fatalf("%v %v", applied, err)
	}
	if got := auditsOf(live, "demo"); !slices.Equal(got, []string{"ok rev:demo:- add", "ok rev:demo:reviewer-codex add"}) {
		t.Errorf("audit %v", got)
	}
	for _, e := range live.audits["demo"] {
		if e.Actor != "auto" || e.Typed != "" || e.Action != "acl-sync" {
			t.Errorf("entry %+v", e)
		}
	}
}

// Who confirmed is a name in the audit: none, or one that is not a name,
// is recorded as person (bus.AuditEntry refuses an actor not a name).
func TestSyncAllActorIsAName(t *testing.T) {
	ctx := context.Background()
	for _, by := range []string{"", "Not A Name"} {
		in, live, dial := syncAllWorld(t)
		before, _ := in.ACLCheck(ctx, dial)
		if _, err := in.SyncAll(ctx, dial, before.Digest, by); err != nil {
			t.Fatal(err)
		}
		for _, e := range live.audits["demo"] {
			if e.Actor != "person" {
				t.Errorf("by %q: actor %q", by, e.Actor)
			}
		}
	}
}

// SyncAdds' failures are audited as failed, as auto: a refused SETUSER
// with the users before it, a failed save with every user added.
func TestSyncAddsFailuresAudited(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.refuse = "rev:demo:reviewer-codex"
	if _, _, err := in.SyncAdds(ctx, dial); err == nil {
		t.Fatal("a refused SETUSER passed")
	}
	if got := auditsOf(live, "demo"); !slices.Equal(got, []string{"failed rev:demo:- add", "failed rev:demo:reviewer-codex add"}) {
		t.Errorf("refused: %v", got)
	}
	live.refuse, live.audits = "", nil
	delete(live.live, "rev:demo:-")
	live.saveErr = errors.New("ERR disk")
	if _, _, err := in.SyncAdds(ctx, dial); err == nil || !strings.Contains(err.Error(), "ACL SAVE") {
		t.Fatalf("save: %v", err)
	}
	if got := auditsOf(live, "demo"); !slices.Equal(got, []string{"failed rev:demo:- add", "failed rev:demo:reviewer-codex add"}) {
		t.Errorf("save failed: %v", got)
	}
	for _, e := range live.audits["demo"] {
		if e.Actor != "auto" || !strings.Contains(e.Detail, "ACL SAVE") {
			t.Errorf("entry %+v", e)
		}
	}
}

// The audit's routing with two projects on the broker: a fixed role's line
// and a refusal in each, a reviewer user's only in its own.
func TestSyncAllAuditRouting(t *testing.T) {
	ctx := context.Background()
	in, live, dial := checkWorld(t)
	reviewerWorld(t, in, `["reviewer-codex"]`, "demo", "beta")
	in.BrokerProjects = func(context.Context, string, string) ([]string, error) { return []string{"beta", "demo"}, nil }
	live.set[bus.ACLMaster] = nil
	if _, err := in.SyncAll(ctx, dial, "0123456789abcdef", "charlie"); !errors.Is(err, ErrDriftChanged) {
		t.Fatal(err)
	}
	for _, p := range []string{"beta", "demo"} {
		if got := auditsOf(live, p); len(got) != 1 || !strings.HasPrefix(got[0], "refused") {
			t.Errorf("%s: refusal %v", p, got)
		}
	}
	live.audits = nil
	now, _ := in.ACLCheck(ctx, dial)
	if _, err := in.SyncAll(ctx, dial, now.Digest, "charlie"); err != nil {
		t.Fatal(err)
	}
	if got := auditsOf(live, "demo"); !slices.Equal(got, []string{"ok master rules", "ok rev:demo:- add", "ok rev:demo:reviewer-codex add"}) {
		t.Errorf("demo %v", got)
	}
	if got := auditsOf(live, "beta"); !slices.Equal(got, []string{"ok master rules", "ok rev:beta:- add", "ok rev:beta:reviewer-codex add"}) {
		t.Errorf("beta %v", got)
	}
}

// The audit's text: a live rule's control character never reaches it, a
// long detail is cut to the audit's bound, and an --expect that is not a
// digest is recorded as such, never as given.
func TestSyncAllAuditText(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.set[bus.ACLMaster] = append(slices.Clone(bus.ACLRules(bus.ACLMaster)), "+get\x07bell")
	long := slices.Clone(bus.ACLRules(bus.ACLAgent))
	for i := 0; i < 80; i++ {
		long = append(long, fmt.Sprintf("~key-%02d:*", i))
	}
	live.set[bus.ACLAgent] = long
	if _, err := in.SyncAll(ctx, dial, "not\na digest at all", "charlie"); !errors.Is(err, ErrDriftChanged) {
		t.Fatal(err)
	}
	if e := live.audits["demo"][0]; e.Ref != "not a digest" {
		t.Errorf("ref %q", e.Ref)
	}
	live.audits = nil
	now, _ := in.ACLCheck(ctx, dial)
	if _, err := in.SyncAll(ctx, dial, now.Digest, "charlie"); err != nil {
		t.Fatal(err)
	}
	of := map[string]bus.AuditEntry{}
	for _, e := range live.audits["demo"] {
		of[e.Target] = e
	}
	if d := of[bus.ACLMaster].Detail; strings.ContainsRune(d, 0x07) || d != "rules (-+get bell)" {
		t.Errorf("control character: %q", d)
	}
	if d := of[bus.ACLAgent].Detail; utf8.RuneCountInString(d) != bus.AuditDetailMax || !strings.HasSuffix(d, "…") {
		t.Errorf("detail of %d runes: %q", utf8.RuneCountInString(d), d)
	}
}

// A removal whose password file cannot be removed: the user is deleted and
// saved, the file said as left, never claimed gone.
func TestSyncAllWarnsOfAFileLeft(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	live.live["rev:old:reviewer-codex"], live.set["rev:old:reviewer-codex"] = "y", nil
	stuckFile(t, in.Getenv, "old")
	now, _ := in.ACLCheck(ctx, dial)
	res, err := in.SyncAll(ctx, dial, now.Digest, "charlie")
	if err != nil || len(live.saves) != 1 {
		t.Fatalf("%v saves %v", err, live.saves)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "rev:old:reviewer-codex is deleted from the broker, but its password file is left") {
		t.Errorf("warnings %v", res.Warnings)
	}
}

// stuckFile makes p's reviewer-codex password file path a directory that
// cannot be removed (it holds a file).
func stuckFile(t *testing.T, getenv func(string) string, p string) {
	t.Helper()
	path := bus.ReviewerPasswordFile(getenv, p, "reviewer-codex")
	if err := bus.WriteReviewerPassword(path, "y"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}
