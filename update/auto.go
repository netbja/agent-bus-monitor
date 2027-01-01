package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/files"
	"github.com/netbja/agent-bus-monitor/setup"
)

// The automatic update's reads (quiet-update-auto spec
// docs/superpowers/specs/2026-11-21-quiet-update-auto-design.md, step 4a):
// the quiet test (§4.3 step 4), the state file (§4.5), the releases it must
// not install (§4.3 step 3), and the check pass, update --auto --check.

// FetchTimeout bounds an automatic pass's fetch: a remote that would ask
// for a password fails the pass instead of hanging it (§8).
const FetchTimeout = 2 * time.Minute

// RecentChange is how recent a status change keeps a project in work (§4.3).
const RecentChange = 10 * time.Minute

// AgentFact is an agent of {p}:agents as the quiet test reads it.
type AgentFact struct {
	Name, State string
	Changed     time.Time // its last status change
}

// MissionFact is a conductor's mission as the quiet test reads it.
type MissionFact struct{ Change, ID, State string }

// StartFact is the dispatcher's start of a role under way: its auto-pop record
// says started, at that time.
type StartFact struct {
	Role string
	At   time.Time
}

// Judged is what a project's broker said, read at its Redis TIME.
type Judged struct {
	Now      time.Time
	Agents   []AgentFact
	Missions []MissionFact
	Starts   []StartFact
}

// InWork is why a project is in work (§4.3 step 4), "" when it is quiet: an
// agent working, an agent's status changed less than RecentChange ago, a
// mission checking or integrating (the conductor at work), or a role that the
// dispatcher is starting: no agent shows it before its proof, and a dispatcher
// stopped then counts a good start as a failed one.
func InWork(j Judged) string {
	agents := slices.Clone(j.Agents)
	sort.Slice(agents, func(a, b int) bool { return agents[a].Name < agents[b].Name })
	for _, a := range agents {
		if a.State == "working" {
			return "agent " + a.Name + " is working"
		}
	}
	for _, a := range agents {
		if !a.Changed.IsZero() && j.Now.Sub(a.Changed) < RecentChange {
			return fmt.Sprintf("agent %s changed its status %s ago", a.Name, j.Now.Sub(a.Changed).Round(time.Second))
		}
	}
	for _, m := range j.Missions {
		if m.State == "checking" || m.State == "integrating" {
			return "mission " + m.Change + "/" + m.ID + " is " + m.State
		}
	}
	starts := slices.Clone(j.Starts)
	sort.Slice(starts, func(a, b int) bool { return starts[a].Role < starts[b].Role })
	for _, s := range starts {
		if j.Now.Sub(s.At) < health.PopStartGrace {
			return "the dispatcher is starting " + s.Role
		}
	}
	return ""
}

// ProjectWork is a judged project: why it is in work, "" quiet.
type ProjectWork struct {
	Project string
	Why     string
}

// Quiet judges every project with a running dispatch or missions, or an
// active holder, on this host (§4.3 step 4), sorted by name. It fails
// closed: when the services, a holder or a project's broker cannot be read,
// it returns the error, and the pass is deferred.
func Quiet(ctx context.Context, d Deps) ([]ProjectWork, error) {
	if d.Running == nil || d.Holders == nil || d.Judge == nil {
		return nil, errors.New("the quiet test cannot read this host")
	}
	running, err := d.Running(ctx)
	if err != nil {
		return nil, fmt.Errorf("the services cannot be read: %w", err)
	}
	held, err := d.Holders(ctx)
	if err != nil {
		return nil, fmt.Errorf("the holders cannot be read: %w", err)
	}
	seen := map[string]bool{}
	for _, s := range running {
		seen[s.Project] = true
	}
	for _, p := range held {
		seen[p] = true
	}
	var out []ProjectWork
	for p := range seen {
		j, err := d.Judge(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("project %s cannot be read: %w", p, err)
		}
		out = append(out, ProjectWork{Project: p, Why: InWork(j)})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Project < out[b].Project })
	return out, nil
}

// AutoState is <updates>/auto.json (§4.5), the host's record, its times in
// local wall-clock time with their zone.
type AutoState struct {
	LastPass  *AutoPass         `json:"last_pass,omitempty"`
	LastCheck time.Time         `json:"last_check,omitempty"` // the last fetch that succeeded
	Waiting   *AutoWaiting      `json:"waiting,omitempty"`    // a release found and not installed
	Told      map[string]string `json:"told,omitempty"`       // notice kind -> the tag or snapshot it was sent for
	// Drains are the drain asks an install opened, by project
	// (quiet-update-drain §5.1); a newer install replaces them all.
	Drains map[string]DrainRecord `json:"drains,omitempty"`
	// Services are those left on another build than the installed one, by
	// project and kind (services.go).
	Services map[string]map[string]ServiceHold `json:"services,omitempty"`
}

// AutoPass is when the last pass finished and its result: installed,
// current, deferred, skipped, failed or rolled_back.
type AutoPass struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"`
	Why    string    `json:"why,omitempty"` // why it did not install: the project in work, the error (the max_wait notice names it)
}

// AutoWaiting is the release waiting and since when.
type AutoWaiting struct {
	Tag   string    `json:"tag"`
	Since time.Time `json:"since"`
}

func autoPath(updates string) string { return filepath.Join(updates, "auto.json") }

// ReadAuto is the state file; a missing or unreadable one is empty (§4.5:
// the worst case is one repeated notice).
func ReadAuto(updates string) AutoState {
	var s AutoState
	if b, err := os.ReadFile(autoPath(updates)); err == nil && json.Unmarshal(b, &s) == nil {
		return s
	}
	return AutoState{}
}

// WriteAuto replaces the state file atomically.
func WriteAuto(updates string, s AutoState) error {
	if err := os.MkdirAll(updates, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return files.WriteAtomic(autoPath(updates), append(b, '\n'))
}

// waitingFor keeps since when tag has waited; another tag starts again.
func (s *AutoState) waitingFor(tag string, now time.Time) {
	if s.Waiting == nil || s.Waiting.Tag != tag {
		s.Waiting = &AutoWaiting{Tag: tag, Since: now}
	}
}

// HistoryAuto is the history kind of an automatic install.
const HistoryAuto = "auto"

// Skip is why a pass must not install rel (§4.3 step 3), "" none: the tag
// carries docs/releases/<tag>.migrate (a broker migration, the person's
// update), or its last automatic install failed (never retried; a manual
// update of it still runs). A tag or a history that cannot be read is an
// error: the guard is unknown, so the pass is deferred (reviewer-codex).
func Skip(ctx context.Context, updates string, rel Release) (string, error) {
	why, _, err := skip(ctx, updates, rel, false)
	return why, err
}

// skip is Skip, and the notice its reason is told as (master hears of a
// migration and of an ACL change, §4.6; a failed install was told when it
// failed): NoticeMigrate, NoticeACL or "". With acl (broker.acl on), a tag
// carrying docs/releases/<tag>.acl is the person's too (acl-sync §7).
func skip(ctx context.Context, updates string, rel Release, acl bool) (why, kind string, err error) {
	for _, m := range []struct{ ext, kind, why string }{
		{".migrate", NoticeMigrate, rel.Tag + " needs a broker migration: update it by hand (./setup.sh, with its notes)"},
		{".acl", NoticeACL, aclWhy(rel.Tag, "it carries docs/releases/"+rel.Tag+".acl")},
	} {
		if m.kind == NoticeACL && !acl {
			continue
		}
		path := "docs/releases/" + rel.Tag + m.ext
		out, err := git(ctx, "--git-dir", rel.GitDir, "ls-tree", "--name-only", rel.Tag+"^{commit}", "--", path)
		if err != nil { // the tag itself cannot be read; a missing path is an empty answer
			return "", "", fmt.Errorf("whether %s needs a migration cannot be read: %w", rel.Tag, err)
		}
		if out == path {
			return m.why, m.kind, nil
		}
	}
	hs, err := ReadHistory(updates)
	if err != nil {
		return "", "", fmt.Errorf("the update history cannot be read: %w", err)
	}
	for i := len(hs) - 1; i >= 0; i-- {
		if h := hs[i]; h.Kind == HistoryAuto && h.To == rel.Tag {
			if !h.OK {
				return "the automatic install of " + rel.Tag + " failed: it is not retried (agentbus update installs it by hand)", "", nil
			}
			break
		}
	}
	return "", "", nil
}

// aclWhy is a release that changes the broker ACL: the person's update.
func aclWhy(tag, detail string) string {
	if detail != "" {
		return tag + " needs you (broker ACL rules change: " + detail + ")"
	}
	return tag + " needs you (broker ACL rules change)"
}

// brokerACL is broker.acl = on.
func (d Deps) brokerACL() bool { return d.BrokerACL != nil && d.BrokerACL() }

// aclGate is the unattended install's ACL test (acl-sync §7), on the staged
// build: with broker.acl on, a new build whose wanted users differ from
// this build's is the person's; either one unreadable defers the pass.
func (d Deps) aclGate(tag string) func(ctx context.Context, u *updater) (string, error) {
	return func(ctx context.Context, u *updater) (string, error) {
		if !d.brokerACL() {
			return "", nil
		}
		changes, err := u.aclChanges(ctx)
		if err != nil {
			return "", fmt.Errorf("whether %s changes the broker ACL cannot be read: %w", tag, err)
		}
		if changes {
			return aclWhy(tag, ""), nil
		}
		return "", nil
	}
}

// aclChanges is whether the new build's wanted broker ACL users differ from
// this build's: each one's acl want --json, read with no broker and no
// admin, compared raw (as JSON values, so its layout does not count). Raw
// rules may differ where the broker's canonical forms agree: that errs
// towards needs you, never towards silence. Either side unreadable, or a
// want with no users, is an error.
func (u *updater) aclChanges(ctx context.Context) (bool, error) {
	if u.d.ACLWant == nil {
		return false, errors.New("this build's wanted users are unknown")
	}
	cur, err := u.d.ACLWant(ctx)
	if err != nil {
		return false, fmt.Errorf("this build's wanted users: %w", err)
	}
	now, err := decodeWant(cur)
	if err != nil {
		return false, fmt.Errorf("this build's wanted users: %w", err)
	}
	out, err := u.d.R.Run(ctx, setup.Cmd{Name: filepath.Join(u.tmp, "agentbus"), Args: []string{"acl", "want", "--json"}, Env: u.d.env(), Stdout: true})
	if err != nil {
		return false, fmt.Errorf("the new agentbus's acl want (%v): %s", err, firstLine(out))
	}
	next, err := decodeWant(out)
	if err != nil {
		return false, fmt.Errorf("the new agentbus's acl want: %w", err)
	}
	return !reflect.DeepEqual(now, next), nil
}

// decodeWant is acl want --json's answer as a JSON value: an object with a
// users list, nothing else accepted.
func decodeWant(b []byte) (map[string]any, error) {
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("not JSON (%v)", err)
	}
	if u, ok := v["users"].([]any); !ok || len(u) == 0 {
		return nil, errors.New("no users list") // a real want always holds the fixed roles
	}
	return v, nil
}

// firstLine is out's first line, trimmed, for an error.
func firstLine(out []byte) string {
	l, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return l
}

// CheckPass is agentbus update --auto --check (§4.2 step 4, §4.3 steps 2-4):
// it finds the release with a fetch that never prompts, says why it would
// not be installed, judges each project, and records the check in
// auto.json. It reads only: nothing is staged or installed. Exit 0, or 1
// when the fetch or the quiet test failed.
func CheckPass(ctx context.Context, d Deps) int {
	updates := d.updates()
	st := ReadAuto(updates)
	now := d.Now()
	save := func() {
		if err := WriteAuto(updates, st); err != nil {
			fmt.Fprintln(d.Err, "agentbus update: auto.json cannot be written: "+err.Error())
		}
	}
	fctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	rel, err := Find(fctx, d.Repo, d.Version)
	cancel()
	switch {
	case errors.Is(err, ErrUpToDate):
		st.LastCheck, st.Waiting = now, nil
		save()
		d.say("agentbus %s is up to date", d.Version)
		return 0
	case err != nil:
		fmt.Fprintln(d.Err, "agentbus update: "+err.Error())
		return 1
	}
	st.LastCheck = now
	st.waitingFor(rel.Tag, now)
	// Master hears of a long wait and of a migration only when passes are
	// automatic: with updates.auto = notify, nothing installs by itself.
	auto := d.AutoSetting != nil && d.AutoSetting() == "install"
	if n, ok := d.waitingNotice(ctx, st, now); ok && auto {
		d.tell(ctx, &st, n)
	}
	save()
	d.say("release %s waiting since %s", rel.Tag, st.Waiting.Since.Format(time.RFC3339))
	why, kind, err := skip(ctx, updates, rel, d.brokerACL())
	if err != nil {
		fmt.Fprintln(d.Err, "agentbus update: "+err.Error()+": a pass would be deferred")
		return 1
	}
	if why != "" {
		if n, ok := d.skipNotice(ctx, kind, rel.Tag, why); ok && auto {
			d.tell(ctx, &st, n)
			save()
		}
		d.say("not installed automatically: %s", why)
		return 0
	}
	if d.brokerACL() {
		d.say("broker.acl is on: a pass builds %s and installs it only if its broker ACL rules are this build's", rel.Tag)
	}
	if !auto {
		d.say("updates.auto is not install: agentbus update installs it")
	}
	ps, err := Quiet(ctx, d)
	if err != nil {
		fmt.Fprintln(d.Err, "agentbus update: the quiet test cannot judge this host, a pass would be deferred: "+err.Error())
		return 1
	}
	if len(ps) == 0 {
		d.say("no project runs services or a holder on this host")
	}
	for _, p := range ps {
		if p.Why == "" {
			d.say("project %s: quiet", p.Project)
		} else {
			d.say("project %s: in work (%s): a pass would be deferred", p.Project, p.Why)
		}
	}
	return 0
}

// InstallPass is agentbus update --auto (§4.3): without updates.auto =
// install, the check pass. With it: the guards (a held lock defers, an
// interrupted update changes nothing), the release found with a fetch that
// never prompts, Skip's releases, the quiet test over every project (any
// in work, or any unreadable, defers), then the install of update.Run with
// every running project's services restarted, each project judged again
// right before its first restart (one in work keeps its old services,
// listed). No question is asked. Each pass ends in auto.json's last_pass.
// Exit 0, or 1 when it failed, rolled back or could not judge.
func InstallPass(ctx context.Context, d Deps) int {
	if d.AutoSetting == nil || d.AutoSetting() != "install" {
		return CheckPass(ctx, d)
	}
	updates := d.updates()
	st := ReadAuto(updates)
	why := "" // the pass's reason, for the max_wait notice
	end := func(result string, code int) int {
		st.LastPass = &AutoPass{At: d.Now(), Result: result, Why: why}
		if n, ok := d.waitingNotice(ctx, st, d.Now()); ok {
			d.tell(ctx, &st, n)
		}
		if err := WriteAuto(updates, st); err != nil {
			fmt.Fprintln(d.Err, "agentbus update: auto.json cannot be written: "+err.Error())
		}
		return code
	}
	unlock, err := Lock(updates)
	if errors.Is(err, ErrLocked) {
		why = err.Error()
		d.say("%s: deferred", err.Error())
		return end("deferred", 0)
	} else if err != nil {
		why = err.Error()
		fmt.Fprintln(d.Err, "agentbus update: "+err.Error())
		return end("failed", 1)
	}
	defer unlock()
	if id := Interrupted(updates); id != "" {
		why = "the update that took snapshot " + id + " did not finish"
		fmt.Fprintf(d.Err, "agentbus update: the update that took snapshot %s did not finish: nothing installed automatically until agentbus update --rollback %s\n", id, id)
		d.tell(ctx, &st, d.interruptedNotice(ctx, id))
		return end("failed", 1)
	}
	fctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	rel, err := Find(fctx, d.Repo, d.Version)
	cancel()
	switch {
	case errors.Is(err, ErrUpToDate):
		st.LastCheck, st.Waiting = d.Now(), nil
		d.say("agentbus %s is up to date", d.Version)
		return end("current", 0)
	case err != nil:
		why = err.Error()
		fmt.Fprintln(d.Err, "agentbus update: "+err.Error())
		return end("failed", 1)
	}
	st.LastCheck = d.Now()
	st.waitingFor(rel.Tag, d.Now())
	skipWhy, kind, err := skip(ctx, updates, rel, d.brokerACL())
	if err != nil {
		why = err.Error()
		fmt.Fprintln(d.Err, "agentbus update: "+err.Error()+": deferred")
		return end("deferred", 1)
	}
	if skipWhy != "" {
		why = skipWhy
		if n, ok := d.skipNotice(ctx, kind, rel.Tag, skipWhy); ok {
			d.tell(ctx, &st, n)
		}
		d.say("not installed automatically: %s", skipWhy)
		return end("skipped", 0)
	}
	ps, err := Quiet(ctx, d)
	if err != nil {
		why = "the quiet test cannot judge this host: " + err.Error()
		fmt.Fprintln(d.Err, "agentbus update: the quiet test cannot judge this host: "+err.Error()+": deferred")
		return end("deferred", 1)
	}
	var busy []string
	for _, p := range ps {
		if p.Why != "" {
			d.say("project %s: in work (%s): deferred", p.Project, p.Why)
			busy = append(busy, "project "+p.Project+" in work ("+p.Why+")")
		}
	}
	if len(busy) > 0 {
		why = strings.Join(busy, "; ")
		return end("deferred", 0)
	}
	running, err := d.Running(ctx)
	if err != nil {
		why = "the services cannot be read: " + err.Error()
		fmt.Fprintln(d.Err, "agentbus update: the services cannot be read: "+err.Error()+": deferred")
		return end("deferred", 1)
	}
	mine := slices.Clone(running)
	sort.SliceStable(mine, func(a, b int) bool { return mine[a].Project < mine[b].Project })
	acted := func(outcome, detail string) {
		if d.Acted != nil {
			d.Acted(Act{From: d.Version, To: rel.Tag, Outcome: outcome, Detail: d.Version + " -> " + rel.Tag + ", automatic, " + detail,
				Projects: actProjects("", running)})
		}
	}
	// recheck judges again right before a project's first restart: staging takes
	// minutes.
	id := NewID(d.Now(), d.Version, rel.Tag)
	changed := skillsChanged(ctx, rel)
	out := &installOut{}
	result, code := d.install(ctx, installSpec{rel: rel, tree: d.treeFor(rel.Tag), id: id, mine: mine,
		changed: changed, kind: HistoryAuto, recheck: d.inWork, acted: acted, out: out, gate: d.aclGate(rel.Tag)})
	why = out.why
	switch {
	case result == "skipped":
		d.tell(ctx, &st, d.aclNotice(ctx, rel.Tag, out.why))
	case result == "installed":
		st.Waiting = nil
		d.tell(ctx, &st, d.installedNotice(rel.Tag, id, *out, changed))
		d.openDrains(ctx, &st, out.restarted)
	case result == "rolled_back":
		d.tell(ctx, &st, d.failedNotice(ctx, rel.Tag, *out))
	case len(out.manual) > 0:
		d.tell(ctx, &st, d.rollbackFailedNotice(ctx, rel.Tag, id, *out))
	}
	return end(result, code)
}
