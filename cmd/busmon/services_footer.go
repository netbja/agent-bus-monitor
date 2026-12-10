package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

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

// serviceFacts are what the Agents footer reads: the conductor's service
// state (serviceFact's words) and the change whose missions run.
type serviceFacts struct {
	missions string
	run      *missionRun
}

// servicesLine is the Agents footer (busmon-agy-p1 item 9, the person: the
// footer repeated the header's dispatch and missions): what the header
// lacks only, while a change's missions run, "N running · <change> · tests
// n/m", the count bold and amber above 0, separators dim. nil otherwise, and
// while the conductor is not running (the header says how it is).
func servicesLine(f serviceFacts) Line {
	if _, ok := serviceWord(f.missions); !ok || f.missions == "" || f.run == nil {
		return nil
	}
	sep := Seg{Text: " " + GlyphNone + " ", Role: RoleDim}
	n := f.run.total - f.run.passed
	count := RoleText
	if n > 0 {
		count = RoleAttention
	}
	return Line{{Text: fmt.Sprintf("%d running", n), Role: count, Bold: true}, sep,
		{Text: f.run.change, Role: RoleText}, sep,
		{Text: fmt.Sprintf("tests %d/%d", f.run.passed, f.run.total), Role: RoleText}}
}
