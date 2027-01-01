package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// wantSum is what acl-synced holds once the broker has in's rules.
func wantSum(t *testing.T, in *Installer) string {
	t.Helper()
	w, err := in.ACLWant()
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Out().JSON()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// acl-synced follows what the admin saw: a check that finds rules missing takes it
// back, one that finds none writes it, and so do both syncs.
func TestACLSyncedFollowsWhatWasSeen(t *testing.T) {
	ctx := context.Background()
	in, live, dial := syncAllWorld(t)
	before, sum := ReadACLSynced(in.Getenv), wantSum(t, in)
	if before == "" || before == sum {
		t.Fatalf("acl on, before the reviewer users were named, kept %q", before)
	}
	kept := func(when, want string) {
		t.Helper()
		if got := ReadACLSynced(in.Getenv); got != want || in.SyncedErr != nil {
			t.Fatalf("%s: acl-synced %q (%v), want %q", when, got, in.SyncedErr, want)
		}
	}
	r, err := in.ACLCheck(ctx, dial)
	if err != nil || r.State != CheckDrift {
		t.Fatalf("%+v %v, want the reviewer users missing", r, err)
	}
	kept("a check with a difference", before)
	if _, err := in.SyncAll(ctx, dial, r.Digest, ""); err != nil {
		t.Fatal(err)
	}
	kept("sync --all", sum)
	live.live["stranger"], live.set["stranger"] = "x", nil // no rule missing, and a sync leaves it
	if _, err := in.ACLCheck(ctx, dial); err != nil {
		t.Fatal(err)
	}
	kept("a user that nobody wants", sum)
	user := bus.ReviewerUser("demo", "reviewer-codex")
	delete(live.live, user)
	if _, err := in.ACLCheck(ctx, dial); err != nil {
		t.Fatal(err)
	}
	kept("a user gone", "")
	if _, applied, err := in.SyncAdds(ctx, dial); err != nil || len(applied) == 0 {
		t.Fatalf("%v %v", applied, err)
	}
	kept("sync --adds", sum)
}

// install's broker step asks the installed agentbus, and its failure is said.
func TestInstallChecksTheBrokersRules(t *testing.T) {
	for name, c := range map[string]struct {
		acl  string
		cmd  fakeCmd
		want string
	}{
		"off":        {"off", fakeCmd{err: errors.New("never run")}, ""},
		"in sync":    {"on", fakeCmd{out: `{"state":"in-sync","summary":"ACL in sync"}`}, "broker ACL: ACL in sync"},
		"drift":      {"on", fakeCmd{out: `{"state":"drift","summary":"1 to add"}`}, "1 to add; the project services stay on their build until agentbus acl check"},
		"unreadable": {"on", fakeCmd{err: errors.New("no admin")}, "could not be read (no admin); the project services stay"},
	} {
		in, out, f, _ := installWorld(t)
		env := in.Getenv
		in.Getenv = func(k string) string {
			if k == "AGENT_BUS_BROKER_ACL" {
				return c.acl
			}
			return env(k)
		}
		f.cmds[in.Opt.BinDir+"/agentbus acl check --json"] = c.cmd
		in.ACLSynced(context.Background())
		if got := out.String(); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
