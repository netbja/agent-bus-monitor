package setup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The broker's ACL kept in sync (acl-sync spec, PR 1): Want is the users
// this host's broker should hold, Live what it holds (read as admin), Plan
// the drift between the two, compared in the broker's canonical form
// (ACL GETUSER's), never as rule strings. Read only, plus the reviewer
// additions (SyncAdds).

// WantUser is one user the broker should hold: its rules as ACL SETUSER
// takes them, and their canonical form (Canonicalize; nil before).
type WantUser struct {
	Name  string
	Rules []string
	Canon []string
	Flags []string // the broker's other flags for these rules (Canon.Flags)
	Fixed bool     // one of bus.ACLRoles: never added unattended
}

// ACLWant is the users this host's broker should hold, sorted by name.
type ACLWant struct{ Users []WantUser }

// Want is the users this host's broker should hold (spec §3): every fixed
// role with bus.ACLRules, and the reviewer users (ReviewerUsers, the
// manifest's observers and delivering roles dropped) with
// bus.ReviewerACLRules. m is nil when no reviewer is named; with one named,
// a nil m is an error (no user is made blind). No broker is read.
func Want(getenv func(string) string, m *rolecfg.Manifest) (ACLWant, error) {
	var w ACLWant
	for _, r := range bus.ACLRoles {
		w.Users = append(w.Users, WantUser{Name: r, Rules: bus.ACLRules(r), Fixed: true})
	}
	if roles, _ := bus.Reviewers(getenv, nil, nil); len(roles) > 0 {
		if m == nil {
			return ACLWant{}, errors.New("broker.reviewers names reviewers, but no roles manifest says which are observers or deliver")
		}
		users, err := ReviewerUsers(getenv, m.IsObserver, m.Delivers)
		if err != nil {
			return ACLWant{}, err
		}
		for _, u := range users {
			p, role, ok := bus.ParseReviewerUser(u)
			if rules := bus.ReviewerACLRules(p, role); ok && rules != nil {
				w.Users = append(w.Users, WantUser{Name: u, Rules: rules})
			}
		}
	}
	sort.Slice(w.Users, func(i, j int) bool { return w.Users[i].Name < w.Users[j].Name })
	return w, nil
}

// Canon is a live user as ACL GETUSER shows it: its canonical rules, its
// flag, whether it logs in without a password, its other flags (sorted:
// sanitize-payload...) and its password hashes (read for a re-rule only:
// never printed).
type Canon struct {
	Rules  []string
	On     bool
	NoPass bool
	Flags  []string
	Hashes []string
}

// A login that is not one password (security r1 F1): never re-ruled in
// place, which keeps the hashes it has. ./setup.sh acl on run again sets a
// reviewer user's from its file.
const (
	BlockNoPass    = "nopass: fix by hand"
	BlockPasswords = "not one password: fix by hand"
)

// LiveUser is one of the broker's users.
type LiveUser struct {
	Name string
	Canon
}

// ActiveProjects is the guard's reading (reviewer-acl-template-guard): the
// projects active on the broker with no template here; Err when that
// could not be told (removals are then blocked too: a project is never
// assumed absent).
type ActiveProjects struct {
	Untemplated []string
	Err         error
}

// Drift kinds.
const (
	DriftAdd     = "+"
	DriftRemove  = "-"
	DriftRules   = "~"
	DriftUnknown = "?"
)

// DriftLine is one user to add, remove or re-rule, or an unknown one.
type DriftLine struct {
	Kind    string   `json:"kind"`
	User    string   `json:"user"`             // the broker's name, as is
	Detail  string   `json:"detail,omitempty"` // a re-rule's token difference
	Want    []string `json:"-"`                // the canonical wanted rules (none for a removal)
	Auto    bool     `json:"auto,omitempty"`   // a reviewer addition: applied without the person
	Blocked string   `json:"blocked,omitempty"`
}

// Drift is Plan's answer: the lines, what blocks acting at all, and the
// digest that binds both (with the acting build).
type Drift struct {
	Lines   []DriftLine `json:"lines"`
	Blocked []string    `json:"blocked,omitempty"`
	Digest  string      `json:"digest"`
}

// probeName is a canonicalizing probe's user: never acted on when found.
var probeName = regexp.MustCompile(`^aclsync-probe-[0-9a-f]{16}$`)

// Plan is the drift between want (canonicalized) and live (spec §3, §5);
// pure. Only a reviewer user is ever a removal; a fixed role, default or
// an unknown user never is. A missing admin is blocked, never an addition.
// An automatic addition is a rev:<ValidName>:<ValidName or -> user with
// the binary's own reviewer rules, nothing else (security S4). build is the
// acting build's id, bound into the digest (security S1).
func Plan(want ACLWant, live []LiveUser, active ActiveProjects, build string) Drift {
	var d Drift
	have := map[string]LiveUser{}
	for _, l := range live {
		have[l.Name] = l
	}
	wanted := map[string]bool{}
	for _, w := range want.Users {
		wanted[w.Name] = true
		l, ok := have[w.Name]
		switch {
		case !ok && w.Name == bus.ACLAdmin:
			d.Blocked = append(d.Blocked, "admin missing: ./setup.sh acl off, then acl on")
		case !ok:
			d.Lines = append(d.Lines, DriftLine{Kind: DriftAdd, User: w.Name, Want: w.Canon, Auto: autoAddition(w)})
		case !l.On || !slices.Equal(l.Rules, w.Canon) || !slices.Equal(l.Flags, w.Flags) || l.NoPass || len(l.Hashes) != 1:
			line := DriftLine{Kind: DriftRules, User: w.Name, Want: w.Canon, Detail: ruleDiff(w, l)}
			switch {
			case l.NoPass:
				line.Blocked = BlockNoPass
			case len(l.Hashes) != 1:
				line.Blocked = BlockPasswords
			}
			d.Lines = append(d.Lines, line)
		}
	}
	for _, l := range live {
		if wanted[l.Name] || l.Name == "default" {
			continue
		}
		if _, _, ok := bus.ParseReviewerUser(l.Name); ok {
			line := DriftLine{Kind: DriftRemove, User: l.Name}
			switch {
			case active.Err != nil:
				line.Blocked = "which projects are active cannot be told (" + active.Err.Error() + ")"
			case len(active.Untemplated) > 0:
				line.Blocked = "no template here for " + strings.Join(active.Untemplated, ", ")
			}
			d.Lines = append(d.Lines, line)
			continue
		}
		d.Lines = append(d.Lines, DriftLine{Kind: DriftUnknown, User: l.Name})
	}
	if l, ok := have["default"]; ok && l.On {
		d.Blocked = append(d.Blocked, "the default user is on: ./setup.sh acl on turns it off")
	}
	sort.Slice(d.Lines, func(i, j int) bool {
		if d.Lines[i].Kind != d.Lines[j].Kind {
			return d.Lines[i].Kind < d.Lines[j].Kind
		}
		return d.Lines[i].User < d.Lines[j].User
	})
	d.Digest = digest(build, d)
	return d
}

// autoAddition is the invariant an unattended addition holds to (spec §6,
// S4): a reviewer user named rev:<ValidName>:<ValidName or ->, never
// master's or the concierge's (bus.Reviewers drops them), with exactly
// bus.ReviewerACLRules: weaker than any agent user, whatever its role's
// name.
func autoAddition(w WantUser) bool {
	p, role, ok := bus.ParseReviewerUser(w.Name)
	if w.Fixed || !ok || role == bus.ACLMaster || role == bus.ConciergeAgent {
		return false
	}
	rules := bus.ReviewerACLRules(p, role)
	return rules != nil && slices.Equal(rules, w.Rules)
}

// ruleDiff is a re-rule's tokens: + the wanted ones the live user lacks,
// - the live ones not wanted; +on when it is off; -nopass, the count of
// its passwords when not one, and its other flags' difference.
func ruleDiff(w WantUser, l LiveUser) string {
	want := w.Canon
	var out []string
	if !l.On {
		out = append(out, "+on")
	}
	if l.NoPass {
		out = append(out, "-nopass")
	}
	if n := len(l.Hashes); n != 1 {
		out = append(out, strconv.Itoa(n)+" passwords")
	}
	for _, f := range w.Flags {
		if !slices.Contains(l.Flags, f) {
			out = append(out, "+"+f)
		}
	}
	for _, f := range l.Flags {
		if !slices.Contains(w.Flags, f) {
			out = append(out, "-"+f)
		}
	}
	for _, t := range want {
		if !slices.Contains(l.Rules, t) {
			out = append(out, "+"+t)
		}
	}
	for _, t := range l.Rules {
		if !slices.Contains(want, t) {
			out = append(out, "-"+t)
		}
	}
	if len(out) == 0 {
		out = append(out, "same rules, another order")
	}
	return strings.Join(out, " ")
}

// digest is the first 16 hex of SHA-256 over the build and each line, in
// order: its kind, user, full canonical wanted rules and block; then the
// global blocks.
func digest(build string, d Drift) string {
	h := sha256.New()
	fmt.Fprintf(h, "build %q\n", build)
	for _, l := range d.Lines {
		fmt.Fprintf(h, "%s %q %q %q %q\n", l.Kind, l.User, l.Want, l.Detail, l.Blocked)
	}
	for _, b := range d.Blocked {
		fmt.Fprintf(h, "blocked %q\n", b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Count is the lines of kind.
func (d Drift) Count(kind string) int {
	n := 0
	for _, l := range d.Lines {
		if l.Kind == kind {
			n++
		}
	}
	return n
}

// Summary is the one drift line shown everywhere (spec §2).
func (d Drift) Summary() string {
	if len(d.Lines) == 0 && len(d.Blocked) == 0 {
		return "ACL in sync"
	}
	if len(d.Lines) == 0 {
		return "ACL blocked: " + strings.Join(d.Blocked, "; ")
	}
	s := "ACL out of sync: +" + strconv.Itoa(d.Count(DriftAdd)) + " to add, -" + strconv.Itoa(d.Count(DriftRemove)) + " to remove, ~" + strconv.Itoa(d.Count(DriftRules)) + " rules to update"
	if n := d.Count(DriftUnknown); n > 0 {
		s += ", ?" + strconv.Itoa(n) + " unknown"
	}
	return s
}

// Text is the exact lines under the summary, then each global block; every
// name shown through ShownUser (security S5).
func (d Drift) Text() []string {
	var out []string
	for _, l := range d.Lines {
		s := l.Kind + " " + ShownUser(l.User)
		if l.Detail != "" {
			s += " (" + l.Detail + ")"
		}
		if l.Kind == DriftUnknown {
			s += " (unknown: left alone)"
		}
		if l.Blocked != "" {
			s += " [blocked: " + l.Blocked + "]"
		}
		out = append(out, s)
	}
	for _, b := range d.Blocked {
		out = append(out, "blocked: "+b)
	}
	return out
}

// ShownUser is a user's name as a drift line shows it: as is when it is a
// fixed role, default, a probe or a reviewer user of valid names; escaped
// and marked otherwise (a live name is arbitrary text, security S5).
func ShownUser(u string) string {
	if _, _, ok := bus.ParseReviewerUser(u); ok || u == "default" || slices.Contains(bus.ACLRoles, u) || probeName.MatchString(u) {
		return u
	}
	return strconv.Quote(u) + " ? (unknown)"
}

// Canonicalize fills each wanted user's Canon with the broker's own form
// of its rules (spec §3: a probe user set, read and deleted in one
// transaction). A refusal is an error: reviewer users need Redis 7.
func Canonicalize(ctx context.Context, live ACLUsers, w *ACLWant) error {
	for i := range w.Users {
		c, err := live.Probe(ctx, w.Users[i].Rules)
		if err != nil {
			return fmt.Errorf("the broker refused %s's rules (%v; reviewer users need Redis 7 or later)", ShownUser(w.Users[i].Name), err)
		}
		w.Users[i].Canon, w.Users[i].Flags = c.Rules, c.Flags
	}
	return nil
}

// ReadLive is every user of the broker, as GETUSER shows it. A failed read
// is an error: a user is never assumed absent.
func ReadLive(ctx context.Context, live ACLUsers) ([]LiveUser, error) {
	names, err := live.Users(ctx)
	if err != nil {
		return nil, fmt.Errorf("the broker's users cannot be listed (%v)", err)
	}
	var out []LiveUser
	for _, n := range names {
		c, ok, err := live.Rules(ctx, n)
		if err != nil {
			return nil, fmt.Errorf("%s's rules cannot be read (%v)", ShownUser(n), err)
		}
		if ok { // deleted between the listing and its read: gone
			out = append(out, LiveUser{Name: n, Canon: c})
		}
	}
	return out, nil
}

// newProbeName is a fresh probe user's name.
func newProbeName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "aclsync-probe-" + hex.EncodeToString(b), nil
}
