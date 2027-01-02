// Package agentcaller tells whether a registered agent runs the calling
// process: the one rule both binaries apply before an act that is the
// person's alone (notify-guided-setup §2: writing notify.toml, showing a
// topic, a test message). Defence in depth, not a boundary: the bus is no
// boundary against the local user.
package agentcaller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// ErrNoAncestry: this host has no /proc to read the caller's ancestors.
var ErrNoAncestry = errors.New("no process ancestry on this host")

// Ancestor is "<project>/<agent>" for the registered agent, in any project
// of the broker, whose verified pid and start are an ancestor of this
// process ("" when none is): clearing AGENT_BUS_AGENT is no way out of the
// agent refusal (reviewer-codex, master).
//
// A process with an external agent's pass is that agent, "external/<agent>", without a
// look at its ancestors, which its sandbox may hide.
func Ancestor(ctx context.Context) (string, error) {
	self, err := bus.External(os.Getenv)
	if err != nil {
		return "", err
	}
	if self != "" {
		return "external/" + self, nil
	}
	chain := dispatch.Ancestors(os.Getpid())
	if len(chain) == 0 {
		return "", ErrNoAncestry
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := bus.ConnectContext(ctx, "")
	if err != nil {
		return "", err
	}
	defer r.Close()
	projects, err := ancestryProjects(r.Username(), func() ([]string, error) { return bus.ProjectNames(ctx, r) })
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		b, err := bus.Open(r, p)
		if err != nil {
			return "", err
		}
		snaps, err := b.Agents(ctx)
		if err != nil {
			return "", err
		}
		for _, name := range slices.Sorted(maps.Keys(snaps)) {
			s := snaps[name]
			if s.PID == 0 || s.PIDStart == 0 {
				continue // no verified identity to match
			}
			for _, a := range chain {
				if a.PID == s.PID && a.Start == s.PIDStart {
					return p + "/" + name, nil
				}
			}
		}
	}
	return "", nil
}

// ancestryProjects are the projects whose agents the ancestry reads: every
// project on the broker, except for a reviewer's user, which reads its own
// project alone (reviewer-acl-user §4: "the ancestry's own read of
// {p}:agents"; its ACL denies SCAN and every other project's keys, so the
// listing would fail and the reviewer fall to rev:<p>:-).
func ancestryProjects(user string, all func() ([]string, error)) ([]string, error) {
	if p, _, ok := bus.ParseReviewerUser(user); ok {
		return []string{p}, nil
	}
	return all()
}

// Refuse is the refusal of an agent caller before the person's act what
// (run as command from the person's shell), "" for the person: AGENT_BUS_AGENT
// set, or a registered agent among the ancestors (ancestor, nil = not
// checked). An ancestry that cannot be read refuses, except on a host with
// none (ErrNoAncestry), where the env rule alone applies.
func Refuse(ctx context.Context, getenv func(string) string, ancestor func(context.Context) (string, error), what, command string) string {
	if self := getenv("AGENT_BUS_AGENT"); self != "" {
		return fmt.Sprintf("%s is the person's act, not %s's (run %s from your own shell)", what, self, command)
	}
	if ancestor == nil {
		return ""
	}
	switch caller, err := ancestor(ctx); {
	case errors.Is(err, ErrNoAncestry):
	case err != nil:
		return fmt.Sprintf("cannot check that no registered agent runs this (%v)", err)
	case caller != "":
		return what + " is the person's act, and this runs under the agent " + caller
	}
	return ""
}

// AncestorOrNone is Ancestor for bus.SetConnectEntry (broker-hardening step
// 4b): a host with no process ancestry reads as none ("", nil), as Refuse
// reads it; another failure stays an error (the CLI is then agent, the admin
// entry refused).
func AncestorOrNone(ctx context.Context) (string, error) {
	a, err := Ancestor(ctx)
	if errors.Is(err, ErrNoAncestry) {
		return "", nil
	}
	return agentOf(a), err
}

// AncestorIn is AncestorOrNone keeping the project, "<project>/<agent>",
// for bus.SetConnectEntry: a reviewer's user is selected only for its
// registered process in the project it connects to (reviewer-acl-cli 3a).
func AncestorIn(ctx context.Context) (string, error) {
	a, err := Ancestor(ctx)
	if errors.Is(err, ErrNoAncestry) {
		return "", nil
	}
	return a, err
}

// agentOf is the agent of Ancestor's "<project>/<agent>"; the broker user
// follows the agent, whatever its project.
func agentOf(ancestor string) string {
	if _, name, ok := strings.Cut(ancestor, "/"); ok {
		return name
	}
	return ancestor
}
