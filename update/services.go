package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/setup"
)

// The services an install left on the old build (undelivered-role R3, spec
// docs/superpowers/specs/2026-12-30-undelivered-role-design.md): the updater's
// step at every tick, agentbus update --services, restarts each one on the
// installed build once its project is quiet. It judges what is installed and
// what runs, never who installed it.

// Why a service is left on another build than the installed one.
const (
	ServicePostponed = "postponed" // asked again at the next tick
	ServiceFailed    = "failed"    // restarted once for this build: not tried again
)

// ServiceHold is one such service, auto.json's services[<project>][<kind>].
type ServiceHold struct {
	Build  string    `json:"build"` // the installed one, which it does not run
	State  string    `json:"state"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// Hold is what the last step kept of project's kind for build, ok false when it
// has nothing of that build.
func (s AutoState) Hold(project, kind, build string) (ServiceHold, bool) {
	h, ok := s.Services[project][kind]
	return h, ok && h.Build == build
}

func (s *AutoState) hold(v Service, build, state, reason string, now time.Time) {
	if was, ok := s.Hold(v.Project, v.Kind, build); ok && was.State == state {
		now = was.Since
	}
	if s.Services == nil {
		s.Services = map[string]map[string]ServiceHold{}
	}
	if s.Services[v.Project] == nil {
		s.Services[v.Project] = map[string]ServiceHold{}
	}
	s.Services[v.Project][v.Kind] = ServiceHold{Build: build, State: state, Reason: reason, Since: now}
}

func (s *AutoState) release(project, kind string) {
	delete(s.Services[project], kind)
	if len(s.Services[project]) == 0 {
		delete(s.Services, project)
	}
}

// ServicesPass is agentbus update --services. Exit 0, or 1 when a restart failed
// or the host cannot be read.
func ServicesPass(ctx context.Context, d Deps) int {
	bad := func(err error) int {
		fmt.Fprintln(d.Err, "agentbus update --services: "+err.Error())
		return 1
	}
	updates := d.updates()
	unlock, err := Lock(updates)
	if errors.Is(err, ErrLocked) {
		d.say("%s: the services wait for the next step", err.Error())
		return 0
	} else if err != nil {
		return bad(err)
	}
	defer unlock()
	if id := Interrupted(updates); id != "" {
		d.say("the update that took snapshot %s did not finish: no service restarts before agentbus update --rollback %s", id, id)
		return 0
	}
	running, err := d.Running(ctx)
	if err != nil {
		return bad(fmt.Errorf("the services cannot be read: %w", err))
	}
	st := ReadAuto(updates)
	was := len(st.Services)
	var old []Service
	for _, s := range running {
		if s.Build == d.Build {
			st.release(s.Project, s.Kind)
		} else {
			old = append(old, s)
		}
	}
	for p, kinds := range st.Services { // of an earlier install
		for k, h := range kinds {
			if h.Build != d.Build {
				st.release(p, k)
			}
		}
	}
	save := func() error {
		if err := WriteAuto(updates, st); err != nil {
			return fmt.Errorf("auto.json cannot be written: %w", err)
		}
		return nil
	}
	if was > 0 || len(old) > 0 {
		if err := save(); err != nil { // before any restart: a failed one must be kept
			return bad(err)
		}
	}
	code := 0
	rules := d.rulesReady()
	why := map[string]string{} // per project, read once, right before its first restart
	for _, s := range old {
		if h, ok := st.Hold(s.Project, s.Kind, d.Build); ok && h.State == ServiceFailed {
			d.say("%s %s: failed: %s (not tried again for this build)", s.Project, s.Kind, h.Reason)
			continue
		}
		w, read := why[s.Project]
		if !read {
			if w = rules(ctx, s.Project); w == "" {
				w = d.inWork(ctx, s.Project)
			}
			w = textfmt.OneLine(w)
			why[s.Project] = w
		}
		if w != "" {
			st.hold(s, d.Build, ServicePostponed, w, d.Now())
			d.say("%s %s: postponed: %s", s.Project, s.Kind, w)
		} else if err := restartGreen(ctx, d, s); err != nil {
			reason := textfmt.OneLine(err.Error())
			st.hold(s, d.Build, ServiceFailed, reason, d.Now())
			d.say("%s %s: failed: %s", s.Project, s.Kind, reason)
			code = 1
		} else {
			st.release(s.Project, s.Kind)
			d.say("%s %s: restarted on %s", s.Project, s.Kind, d.Build)
		}
		if err := save(); err != nil {
			return bad(err)
		}
	}
	return code
}

// inWork is why project is in work now, "" quiet: one that cannot be read is.
func (d Deps) inWork(ctx context.Context, project string) string {
	j, err := d.Judge(ctx, project)
	if err != nil {
		return "cannot be read: " + err.Error()
	}
	return InWork(j)
}

// rulesReady is why a project's broker is not ready for the installed build, ""
// ready: a new build on old rules is refused by the broker. On Redis with
// broker.acl, its rules must be this build's; the native broker must run it.
// Each broker is asked once.
func (d Deps) rulesReady() func(ctx context.Context, project string) string {
	var redis, native *string
	once := func(kept **string, read func() string) string {
		if *kept == nil {
			w := read()
			*kept = &w
		}
		return **kept
	}
	return func(ctx context.Context, project string) string {
		on, err := d.Native(project)
		switch {
		case err != nil:
			return "cannot be read: " + err.Error()
		case on:
			return once(&native, func() string { return d.nativeReady(ctx) })
		case !d.brokerACL():
			return ""
		}
		return once(&redis, func() string { return d.aclReady(ctx) })
	}
}

func (d Deps) nativeReady(ctx context.Context) string {
	build, err := d.NativeBuild(ctx)
	switch {
	case err != nil:
		return "the native broker does not answer: " + err.Error()
	case build != d.Build:
		return "the native broker runs " + build + ", not the installed build: agentbus broker restart"
	}
	return ""
}

func (d Deps) aclReady(ctx context.Context) string {
	const then = ": agentbus acl check"
	out, err := d.R.Run(ctx, setup.Cmd{Name: filepath.Join(d.BinDir, "agentbus"), Args: []string{"acl", "want", "--json"}, Env: d.env(), Stdout: true})
	if err != nil {
		return "the broker's rules for this build cannot be told (" + err.Error() + ")" + then
	}
	sum := sha256.Sum256(out)
	if hex.EncodeToString(sum[:]) != setup.ReadACLSynced(d.Getenv) {
		return "the broker's rules are not this build's" + then
	}
	return ""
}
