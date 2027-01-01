package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/files"
)

// What the broker's rules are, for a reader without the admin's right
// (undelivered-role R3): <state>/agentbus/acl-synced holds the SHA-256 of the
// acl want --json of the build whose rules were last seen on the broker. Whoever
// saw it as admin writes it: a check that finds no difference, a sync that leaves
// none, acl on.

// ACLWantOut is acl want --json's answer: the users the broker should hold,
// sorted by name, each with its rules as ACL SETUSER takes them.
type ACLWantOut struct {
	Users []ACLWantUser `json:"users"`
}

type ACLWantUser struct {
	Name  string   `json:"name"`
	Rules []string `json:"rules"`
	Fixed bool     `json:"fixed,omitempty"` // one of bus.ACLRoles
}

// Out is w as acl want prints it.
func (w ACLWant) Out() ACLWantOut {
	o := ACLWantOut{Users: []ACLWantUser{}}
	for _, u := range w.Users {
		o.Users = append(o.Users, ACLWantUser{Name: u.Name, Rules: u.Rules, Fixed: u.Fixed})
	}
	return o
}

// JSON is acl want --json's whole output.
func (o ACLWantOut) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(o, "", "  ")
	return append(b, '\n'), err
}

func aclSyncedPath(getenv func(string) string) string {
	if p := aclLockPath(getenv); p != "" {
		return filepath.Join(filepath.Dir(p), "acl-synced")
	}
	return ""
}

// ReadACLSynced is what acl-synced holds, "" when there is none.
func ReadACLSynced(getenv func(string) string) string {
	b, err := os.ReadFile(aclSyncedPath(getenv))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// keepSynced writes, or takes back, that the broker holds want's rules: r is what
// was just read. A failure is kept in SyncedErr: the check itself has its answer.
func (in *Installer) keepSynced(r CheckResult, want ACLWant) {
	in.SyncedErr = func() error {
		p := aclSyncedPath(in.Getenv)
		if p == "" {
			return errors.New("no state folder for acl-synced (HOME or XDG_STATE_HOME)")
		}
		b, err := want.Out().JSON()
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		mine := hex.EncodeToString(sum[:])
		switch {
		case r.synced():
			return files.WriteAtomic(p, []byte(mine+"\n"))
		case ReadACLSynced(in.Getenv) == mine:
			return os.Remove(p)
		}
		return nil
	}()
}

// recheckSynced is keepSynced after a sync changed the broker.
func (in *Installer) recheckSynced(ctx context.Context, live ACLUsers, adm string) {
	r, want, _, err := in.planOn(ctx, live, adm)
	if err != nil {
		in.SyncedErr = err
		return
	}
	in.keepSynced(r, want)
}

// synced: the broker holds every wanted user with its rules. A user that nobody
// wants is no rule missing, and a sync leaves it.
func (d Drift) synced() bool {
	return len(d.Blocked) == 0 && d.Count(DriftUnknown) == len(d.Lines)
}

// ACLSynced is install's broker step with broker.acl on: the installed agentbus's
// acl check, which keeps whether the broker has its rules. The updater moves the
// project services to this build once it has.
func (in *Installer) ACLSynced(ctx context.Context) {
	if in.Opt.DryRun || config.Machine(in.Getenv).String("broker.acl") != "on" {
		return
	}
	const wait = "; the project services stay on their build until agentbus acl check finds none"
	out, err := in.R.Run(ctx, Cmd{Name: filepath.Join(in.Opt.BinDir, "agentbus"), Args: []string{"acl", "check", "--json"}, Stdout: true})
	var r CheckResult
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	switch {
	case err != nil:
		in.O.Warn("broker ACL: its difference with this build could not be read (" + err.Error() + ")" + wait)
	case r.State == CheckDrift:
		in.O.Warn("broker ACL: " + r.Summary + wait)
	default:
		in.O.OK("broker ACL: " + r.Summary)
	}
}
