package setup

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
)

// acl sync --all (acl-sync §6; PR 2): the person's confirmed drift applied,
// bound by its digest. Under the host's ACL lock the drift is planned again;
// a digest other than the one confirmed, or a global block, refuses before
// any write. Every precondition is read before the first write (a fixed
// role's password file, each reviewer user's); then the removals, the
// re-rules (each user's own password hash kept, no password file read) and
// the additions, one ACL SAVE, and one audit entry per line.

var (
	// ErrDriftChanged: the fresh plan's digest is not the confirmed one.
	ErrDriftChanged = errors.New("the drift changed since you confirmed: look again")
	// ErrSyncBlocked: a global block stands (Drift.Blocked).
	ErrSyncBlocked = errors.New("the drift is blocked: nothing applied")
)

// SyncResult is acl sync's answer: the fresh check it acted on (shown again
// after a refusal), the lines applied, and what was left to see by hand.
type SyncResult struct {
	CheckResult
	Applied  []DriftLine `json:"applied"`
	Warnings []string    `json:"warnings,omitempty"`
}

// SyncAll is acl sync --all --expect <digest> (spec §6): by is the person who
// confirmed (a name, else "person"). Blocked lines and unknown users are
// left as they are; the rest of the drift is applied.
func (in *Installer) SyncAll(ctx context.Context, dial UsersDialer, expect, by string) (SyncResult, error) {
	unlock, err := lockACL(in.Getenv, aclLockWait)
	if err != nil {
		return SyncResult{}, err
	}
	defer unlock()
	r0, live, adm, done, err := in.openCheck(ctx, dial)
	if err != nil || live == nil {
		return SyncResult{CheckResult: r0}, err
	}
	defer done()
	r, want, users, err := in.planOn(ctx, live, adm)
	res := SyncResult{CheckResult: r}
	if err != nil {
		return res, err
	}
	if !bus.ValidName(by) {
		by = "person"
	}
	a := auditor{in: in, live: live, adm: adm, actor: by, typed: "yes", ref: r.Digest}
	refuse := func(why error) (SyncResult, error) {
		if aerr := a.refused(ctx, expect, why); aerr != nil {
			return res, fmt.Errorf("%w (the refusal is not audited: %v)", why, aerr)
		}
		return res, why
	}
	if expect == "" || expect != r.Digest {
		return refuse(ErrDriftChanged)
	}
	if len(r.Blocked) > 0 {
		return refuse(ErrSyncBlocked)
	}
	rules := map[string][]string{}
	for _, w := range want.Users {
		rules[w.Name] = w.Rules
	}
	hash := map[string]string{}
	for _, u := range users {
		if len(u.Hashes) == 1 {
			hash[u.Name] = u.Hashes[0]
		}
	}

	// Every precondition before the first write.
	var removes, rerules, adds []DriftLine
	fixedPW := map[string]string{}
	var revAdds []string
	for _, l := range r.Lines {
		if l.Blocked != "" || l.Kind == DriftUnknown {
			continue
		}
		_, _, rev := bus.ParseReviewerUser(l.User)
		switch l.Kind {
		case DriftRemove:
			if !rev {
				return refuse(fmt.Errorf("%s is not a reviewer user: never removed by the sync", ShownUser(l.User)))
			}
			removes = append(removes, l)
		case DriftRules:
			if hash[l.User] == "" || rules[l.User] == nil {
				return refuse(fmt.Errorf("%s has no one password hash to keep: nothing applied", ShownUser(l.User)))
			}
			rerules = append(rerules, l)
		case DriftAdd:
			if rules[l.User] == nil {
				return refuse(fmt.Errorf("%s has no wanted rules: nothing applied", ShownUser(l.User)))
			}
			if rev {
				revAdds = append(revAdds, l.User)
			} else {
				pw, err := bus.ReadPassword(bus.UserPasswordFile(in.Getenv, l.User))
				if err != nil {
					return refuse(fmt.Errorf("%s's password file cannot be read (%v): a fixed role is added only with its own password; nothing applied", l.User, err))
				}
				fixedPW[l.User] = pw
			}
			adds = append(adds, l)
		}
	}
	in.keepSynced(r, want)
	if len(removes)+len(rerules)+len(adds) == 0 {
		return res, nil
	}
	revPW, err := reviewerPasswords(in.Getenv, revAdds)
	if err != nil {
		return refuse(fmt.Errorf("%v: nothing applied", err))
	}

	// The writes: removals, re-rules, additions; one save.
	fail := func(l DriftLine, err error) (SyncResult, error) {
		err = fmt.Errorf("%s %s refused (%v): the lines before it are applied live, not saved", l.Kind, ShownUser(l.User), err)
		return res, a.failed(ctx, append(res.Applied, l), err)
	}
	for _, l := range removes {
		if err := live.DelUser(ctx, l.User); err != nil {
			return fail(l, err)
		}
		res.Applied = append(res.Applied, l)
	}
	for _, l := range rerules {
		if err := live.ReRule(ctx, l.User, hash[l.User], rules[l.User]); err != nil {
			return fail(l, err)
		}
		res.Applied = append(res.Applied, l)
	}
	for _, l := range adds {
		pw, ok := fixedPW[l.User]
		if !ok {
			pw = revPW[l.User]
		}
		if err := live.SetUser(ctx, l.User, pw, rules[l.User]); err != nil {
			return fail(l, err)
		}
		res.Applied = append(res.Applied, l)
	}
	if err := live.SaveACL(ctx); err != nil {
		err = fmt.Errorf("the lines are applied live but ACL SAVE failed (%v): a restart would undo them", err)
		return res, a.failed(ctx, res.Applied, err)
	}
	in.recheckSynced(ctx, live, adm)
	// A removal's password file goes once users.acl no longer holds the user
	// (foureyes r1): before the save, a restart would reload it without one.
	for _, l := range removes {
		if err := bus.RemoveReviewerPassword(reviewerFile(in.Getenv, l.User)); err != nil {
			res.Warnings = append(res.Warnings, l.User+" is deleted from the broker, but its password file is left ("+err.Error()+"): check it by hand")
		}
	}
	if err := a.lines(ctx, res.Applied, bus.AuditOK, ""); err != nil {
		return res, fmt.Errorf("the lines are applied and saved, but the audit cannot be written (%v)", err)
	}
	return res, nil
}

// auditor writes a sync's audit entries (spec §6): a reviewer user's line
// in its project, a fixed role's and a refusal in every project of the
// broker (read once, as admin).
type auditor struct {
	in                *Installer
	live              ACLUsers
	adm               string
	actor, typed, ref string
	projects          []string
	read              bool
}

func (a *auditor) all(ctx context.Context) ([]string, error) {
	if !a.read {
		if a.in.BrokerProjects == nil {
			return nil, errors.New("no reader of the broker's projects")
		}
		ps, err := a.in.BrokerProjects(ctx, bus.ACLAdmin, a.adm)
		if err != nil {
			return nil, fmt.Errorf("the broker's projects cannot be read (%v)", err)
		}
		a.projects, a.read = ps, true
	}
	return a.projects, nil
}

// digestShape is a digest as Plan makes it: what a refusal's ref records.
var digestShape = regexp.MustCompile(`^[0-9a-f]{16}$`)

// kindWord is a line's kind as the audit names it.
func kindWord(kind string) string {
	switch kind {
	case DriftAdd:
		return "add"
	case DriftRemove:
		return "remove"
	case DriftRules:
		return "rules"
	}
	return "unknown"
}

// auditDetail is at most bus.AuditDetailMax runes, no control character.
func auditDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > bus.AuditDetailMax {
		s = string([]rune(s)[:bus.AuditDetailMax-1]) + "…"
	}
	return s
}

// lines audits each line with outcome; why is a failure's reason.
func (a *auditor) lines(ctx context.Context, lines []DriftLine, outcome, why string) error {
	for _, l := range lines {
		projects := []string{}
		if p, _, ok := bus.ParseReviewerUser(l.User); ok {
			projects = append(projects, p)
		} else {
			ps, err := a.all(ctx)
			if err != nil {
				return err
			}
			projects = ps
		}
		d := kindWord(l.Kind)
		if l.Detail != "" {
			d += " (" + l.Detail + ")"
		}
		if why != "" {
			d += ": " + why
		}
		e := bus.AuditEntry{Action: "acl-sync", Actor: a.actor, Typed: a.typed, Target: l.User, Ref: a.ref, Outcome: outcome, Detail: auditDetail(d)}
		for _, p := range projects {
			if err := a.live.Audit(ctx, p, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// failed audits lines as failed with err's reason and returns err, the
// audit's own failure joined to it.
func (a *auditor) failed(ctx context.Context, lines []DriftLine, err error) error {
	if aerr := a.lines(ctx, lines, bus.AuditFailed, err.Error()); aerr != nil {
		return fmt.Errorf("%w (and the failure is not audited: %v)", err, aerr)
	}
	return err
}

// refused audits a refused sync in every project of the broker, with the
// digest it was confirmed with.
func (a *auditor) refused(ctx context.Context, expect string, why error) error {
	ps, err := a.all(ctx)
	if err != nil {
		return err
	}
	if !digestShape.MatchString(expect) {
		expect = "not a digest"
	}
	e := bus.AuditEntry{Action: "acl-sync", Actor: a.actor, Typed: a.typed, Ref: expect, Outcome: bus.AuditRefused,
		Detail: auditDetail("refused: " + why.Error() + " (fresh digest " + a.ref + ")")}
	for _, p := range ps {
		if err := a.live.Audit(ctx, p, e); err != nil {
			return err
		}
	}
	return nil
}
