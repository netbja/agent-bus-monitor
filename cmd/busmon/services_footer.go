package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The Agents panel's Services footer (agents-services-footer, the person:
// "do not hide the conductor, restyle it"): the conductor is no agent row,
// the panel's count leaves it out, and one dim line under the table says how
// the project's services are.

// isService: name is a project service writing on the bus, never an agent
// row: the missions conductor (its reports and its receiver lease made it
// one).
func isService(name string) bool { return name == bus.ConductorAgent }

// missionRun is a change with missions still to integrate: its name, and of
// its missions not aborted, how many passed their tests.
type missionRun struct {
	change        string
	passed, total int
}

// missionHashReader reads a change's missions hash (the bus; tests' fakes).
type missionHashReader interface {
	Project() string
	ReadMissionHash(ctx context.Context, key string) (map[string]string, error)
}

// readMissionRun is the first change, by name, with a mission neither
// integrated nor aborted; false when none. A read that fails is an error.
func readMissionRun(ctx context.Context, b busReader) (missionRun, bool, error) {
	mr, ok := b.(missionHashReader)
	if !ok {
		return missionRun{}, false, nil
	}
	names, err := b.ChangeNames(ctx)
	if err != nil {
		return missionRun{}, false, err
	}
	names = append([]string(nil), names...)
	sort.Strings(names)
	for _, c := range names {
		h, err := mr.ReadMissionHash(ctx, bus.MissionsKey(mr.Project(), c))
		if err != nil {
			return missionRun{}, false, err
		}
		run, live := missionRun{change: c}, false
		for id, v := range h {
			var r struct {
				State    string `json:"state"`
				TestedOK bool   `json:"tested_ok"`
			}
			if err := json.Unmarshal([]byte(v), &r); err != nil {
				return missionRun{}, false, fmt.Errorf("mission %s/%s: %w", c, id, err)
			}
			if r.State == "aborted" {
				continue
			}
			run.total++
			if r.TestedOK || r.State == "integrated" {
				run.passed++
			}
			if r.State != "integrated" {
				live = true
			}
		}
		if live {
			return run, true, nil
		}
	}
	return missionRun{}, false, nil
}

// serviceWord is a service state in one word or two: "ok" while it runs,
// else what it is (serviceSeg's words); "" unknown.
func serviceWord(state string) (string, bool) {
	switch state {
	case "":
		return "", true
	case "up", "ready", "busy", "idle":
		return "ok", true
	case "waiting-holder":
		return "waiting for the holder", false
	case "holder-behind":
		return "no holder of its build", false
	case "waiting-git":
		return "waiting git", false
	case "gave-up":
		return "gave up", false
	}
	return state, false
}

// serviceFacts are what the Services footer shows: the dispatcher's and
// the conductor's service states (serviceFact's words), the conductor
// armed, the change whose missions run, and the project paused or a quota
// held (the dispatcher runs, but holds its wakes).
type serviceFacts struct {
	dispatch, missions string
	armed              bool
	run                *missionRun
	paused             bool
	held               []string // the providers whose quota the dispatcher holds now, sorted
}

// serviceDot is a service state's dot role: green ok, amber starting or
// waiting, red down, failed or gave up (agents-footer-dots).
func serviceDot(state string) Role {
	switch state {
	case "up", "ready", "busy", "idle":
		return RoleOK
	case "failed", "gave-up", "down", "stopped":
		return RoleError
	}
	return RoleAttention
}

// servicesLine is the footer (agents-footer-dots, the person): each
// service a coloured dot and its label, '● dispatch ok · ● missions armed ·
// 0 running', or '· 3 running · <change> · tests n/m' while missions run.
// dispatch: green ok, amber paused (the project paused, a quota held) or
// waiting, red down; missions: the accent dot armed, a gray hollow dot
// disarmed, the count bold, amber when above 0. Labels in the text colour,
// separators dim; the words carry the state without colour (NO_COLOR).
// nil when no service state is known.
func servicesLine(f serviceFacts) Line {
	var l Line
	sep := func() {
		if len(l) > 0 {
			l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleDim})
		}
	}
	part := func(dot string, role Role, label string) {
		sep()
		l = append(l, Seg{Text: dot, Role: role}, Seg{Text: " " + label, Role: RoleText})
	}
	if w, ok := serviceWord(f.dispatch); w != "" {
		role := serviceDot(f.dispatch)
		switch {
		case ok && f.paused:
			role, w = RoleAttention, "paused"
		case ok && len(f.held) > 0:
			role, w = RoleAttention, "held ("+strings.Join(f.held, ", ")+" quota)"
		}
		part(GlyphDotFull, role, "dispatch "+w)
	}
	w, ok := serviceWord(f.missions)
	switch {
	case w == "":
	case !ok:
		part(GlyphDotFull, serviceDot(f.missions), "missions "+w)
	case f.armed || f.run != nil:
		part(GlyphDotFull, RoleAccent, "missions armed")
		n := 0
		if f.run != nil {
			n = f.run.total - f.run.passed
		}
		count := RoleText
		if n > 0 {
			count = RoleAttention
		}
		sep()
		l = append(l, Seg{Text: fmt.Sprintf("%d running", n), Role: count, Bold: true})
		if f.run != nil {
			sep()
			l = append(l, Seg{Text: f.run.change, Role: RoleText})
			sep()
			l = append(l, Seg{Text: fmt.Sprintf("tests %d/%d", f.run.passed, f.run.total), Role: RoleText})
		}
	default:
		part(GlyphDotEmpty, RoleMuted, "missions disarmed")
	}
	return l
}
