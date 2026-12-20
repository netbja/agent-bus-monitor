// Package plan is a batch's plan as the person reads it in busmon: a versioned
// docs/plans/<name>.json published to Redis at a commit, whose task states are
// derived from the board, the verdict ledger, asks and missions, plus the few
// facts master records (spec
// docs/superpowers/specs/2026-10-22-plan-view-design.md).
package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
)

// MaxTasks bounds a plan: it is a batch the person reads, not a backlog.
const MaxTasks = 50

// Person is the owner of the person's own steps.
const Person = "person"

const maxTitle = 120

// MaxGroups and maxGroupTitle bound a plan's chantiers (plan-chantier §2.1).
const (
	MaxGroups     = 12
	maxGroupTitle = 40
)

var (
	planName    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	subjectForm = regexp.MustCompile(`^[a-z][a-z0-9_-]*:[A-Za-z0-9_./@-]+$`)
)

// File is docs/plans/<name>.json.
type File struct {
	Plan string `json:"plan"`
	Goal string `json:"goal"`
	// Groups are the plan's chantiers (efforts), listed once, in the order
	// busmon draws them; optional: a plan without them is drawn as before
	// (plan-chantier §2.1).
	Groups []Group `json:"groups,omitempty"`
	Tasks  []Task  `json:"tasks"`
	// Checks is "" (a check is optional) or ChecksRequired: every agent
	// task carries one (onboarding §7.1).
	Checks string `json:"checks,omitempty"`
}

// ChecksRequired is File.Checks when every agent task must carry a check.
const ChecksRequired = "required"

// maxCheck is a check's length in characters.
const maxCheck = 200

// Group is one chantier: an id its tasks name, and its title.
type Group struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Task is one line of the plan.
type Task struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Owner   string   `json:"owner"`
	Board   string   `json:"board,omitempty"`
	Review  string   `json:"review,omitempty"`
	Merge   *bool    `json:"merge,omitempty"`
	After   []string `json:"after,omitempty"`
	Mission string   `json:"mission,omitempty"`
	Group   string   `json:"group,omitempty"` // a listed group's id, or "" (Other)
	// Priority is high, low or "" (normal; "normal" in the file reads as "").
	// NEXT and NOW sort by it; a low task waits in LATER (views-redesign §4).
	Priority string `json:"priority,omitempty"`
	// Check is the command or manual step that proves the task done: one
	// line of 1 to 200 characters, no control character (onboarding §7.1).
	Check string `json:"check,omitempty"`
	// Command is what the person runs to do a person task, shown as "Run:"
	// (plan-lifecycle §A6): one line of 1 to 200 printable characters, on a
	// person task only.
	Command string `json:"command,omitempty"`
	// Spec is the path of the task's spec file in the checkout, shown on
	// its page (plan-lifecycle §B4), additive: relative, plain characters
	// ([A-Za-z0-9._-] per segment, never "." or ".."), at most 200.
	Spec string `json:"spec,omitempty"`
	// Paths are the files the task touches (claude-bp §5), additive: the
	// globs master passes as request send --paths, each a path request
	// send takes (bus.ValidPath), at most bus.PathsMax.
	Paths []string `json:"paths,omitempty"`
}

// MergeTask reports whether the task ends with a merge by the person: an
// agent's task, unless it says merge:false; a mission is integrated by the
// conductor instead.
func (t Task) MergeTask() bool {
	if t.Owner == Person || t.Mission != "" {
		return false
	}
	return t.Merge == nil || *t.Merge
}

// ReviewSubject is the verdict subject of the task's review: its review
// field, else its board task, else, for a task the team reviews (not the
// person's, not a mission's), its id: how this team names subjects
// (board-plan refinements §1.5, G8: a plan naming neither read no verdict).
func (t Task) ReviewSubject() string {
	switch {
	case t.Review != "":
		return t.Review
	case t.Board != "":
		return t.Board
	case t.Owner == Person || t.Mission != "":
		return ""
	}
	return t.ID
}

// Parse reads a plan strictly (unknown fields refused) and validates it.
func Parse(data []byte) (File, error) {
	var f File
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("plan: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return File{}, fmt.Errorf("plan: data after the top-level object")
	}
	for i := range f.Tasks { // one spelling of normal: none
		if f.Tasks[i].Priority == bus.PriorityNormal {
			f.Tasks[i].Priority = ""
		}
	}
	return f, Validate(f)
}

// Validate checks names, sizes, references and the absence of cycles.
func Validate(f File) error {
	if !planName.MatchString(f.Plan) {
		return fmt.Errorf("plan: invalid plan name %q", f.Plan)
	}
	if !oneLine(f.Goal, 200) {
		return fmt.Errorf("plan: the goal must be one line of at most 200 characters")
	}
	if f.Checks != "" && f.Checks != ChecksRequired {
		return fmt.Errorf("plan: checks %q is not %q", f.Checks, ChecksRequired)
	}
	if len(f.Tasks) == 0 || len(f.Tasks) > MaxTasks {
		return fmt.Errorf("plan: 1 to %d tasks, got %d", MaxTasks, len(f.Tasks))
	}
	ids := map[string]bool{}
	for _, t := range f.Tasks {
		if !bus.ValidName(t.ID) {
			return fmt.Errorf("plan: invalid task id %q", t.ID)
		}
		if ids[t.ID] {
			return fmt.Errorf("plan: duplicate task id %q", t.ID)
		}
		ids[t.ID] = true
		if t.Title == "" || !oneLine(t.Title, maxTitle) {
			return fmt.Errorf("plan: task %s: the title must be one line of 1 to %d characters", t.ID, maxTitle)
		}
		if t.Owner != Person && !bus.ValidName(t.Owner) {
			return fmt.Errorf("plan: task %s: invalid owner %q", t.ID, t.Owner)
		}
		for _, n := range []string{t.Board, t.Review} {
			if n != "" && !validSubject(n) {
				return fmt.Errorf("plan: task %s: invalid name %q", t.ID, n)
			}
		}
		if t.Check != "" && !validCheck(t.Check) {
			return fmt.Errorf("plan: task %s: the check must be one line of 1 to %d printable characters, not only spaces", t.ID, maxCheck)
		}
		if t.Command != "" && t.Owner != Person {
			return fmt.Errorf("plan: task %s: a command is the person's to run: only a person task has one", t.ID)
		}
		if t.Command != "" && !validCheck(t.Command) {
			return fmt.Errorf("plan: task %s: the command must be one line of 1 to %d printable characters, not only spaces", t.ID, maxCheck)
		}
		if t.Spec != "" && !validSpec(t.Spec) {
			return fmt.Errorf("plan: task %s: the spec must be a relative path of at most %d characters, segments of A-Z a-z 0-9 . _ - (no . or ..)", t.ID, maxCheck)
		}
		if len(t.Paths) > bus.PathsMax {
			return fmt.Errorf("plan: task %s: %d paths, at most %d", t.ID, len(t.Paths), bus.PathsMax)
		}
		for _, p := range t.Paths {
			if err := bus.ValidPath(p); err != nil {
				return fmt.Errorf("plan: task %s: paths: %v", t.ID, err)
			}
		}
		if f.Checks == ChecksRequired && t.Owner != Person && t.Check == "" {
			return fmt.Errorf("plan: task %s: a check is required (checks: required)", t.ID)
		}
		switch t.Priority {
		case "", bus.PriorityHigh, bus.PriorityLow:
		default:
			return fmt.Errorf("plan: task %s: priority %q is not high, normal or low", t.ID, t.Priority)
		}
		if t.Mission != "" {
			c, id, ok := strings.Cut(t.Mission, "/")
			if !ok || !bus.ValidName(c) || !bus.ValidName(id) {
				return fmt.Errorf("plan: task %s: mission must be <change>/<id>", t.ID)
			}
			if t.Board != "" || t.Owner == Person {
				return fmt.Errorf("plan: task %s: a mission task has no board task and is not the person's", t.ID)
			}
		}
	}
	if err := validateGroups(f); err != nil {
		return err
	}
	for _, t := range f.Tasks {
		for _, a := range t.After {
			if !ids[a] {
				return fmt.Errorf("plan: task %s waits for unknown task %q", t.ID, a)
			}
		}
	}
	if c := cycle(f.Tasks); c != "" {
		return fmt.Errorf("plan: a cycle through %s", c)
	}
	return nil
}

// validateGroups: at most MaxGroups, each id a ValidName and unique, each
// title one line of 1 to maxGroupTitle characters; every task's group
// listed, and every listed group used by a task (a typo would hide it).
func validateGroups(f File) error {
	if len(f.Groups) > MaxGroups {
		return fmt.Errorf("plan: at most %d groups, got %d", MaxGroups, len(f.Groups))
	}
	used := map[string]bool{}
	for _, t := range f.Tasks {
		if t.Group != "" {
			used[t.Group] = true
		}
	}
	listed := map[string]bool{}
	for _, g := range f.Groups {
		switch {
		case !bus.ValidName(g.ID):
			return fmt.Errorf("plan: invalid group id %q", g.ID)
		case listed[g.ID]:
			return fmt.Errorf("plan: duplicate group id %q", g.ID)
		case g.Title == "" || !oneLine(g.Title, maxGroupTitle):
			return fmt.Errorf("plan: group %s: the title must be one line of 1 to %d characters", g.ID, maxGroupTitle)
		case !used[g.ID]:
			return fmt.Errorf("plan: group %s has no task", g.ID)
		}
		listed[g.ID] = true
	}
	for _, t := range f.Tasks {
		if t.Group != "" && !listed[t.Group] {
			return fmt.Errorf("plan: task %s: unknown group %q", t.ID, t.Group)
		}
	}
	return nil
}

// validSubject accepts a board task or verdict subject: a ValidName, or the
// subject forms the ledger uses (pr:<n>, mission:<c>/<id>@<sha>).
func validSubject(s string) bool {
	if bus.ValidName(s) {
		return true
	}
	return len(s) <= 128 && subjectForm.MatchString(s)
}

// ValidCheck is the rule a task's check obeys (onboarding §7.1), for BUILD.md's
// items too (onboard.ParseBuild).
func ValidCheck(s string) bool { return validCheck(s) }

// validCheck: at most maxCheck characters (an empty check is none), not
// only spaces, and every character graphic: no control (C0, DEL, C1), no
// format character (a bidi override or isolate, a zero-width space), no line
// separator, no private use. What a reader draws is then what runs
// (reviewer-codex on onboarding-a1).
func validCheck(s string) bool {
	return len([]rune(s)) <= maxCheck && strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) })
}

// specSegment is one segment of a spec path: plain characters, never
// starting with "-" (a value can be a flag).
var specSegment = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)

// validSpec: a relative path, its segments plain, none "." or "..".
func validSpec(s string) bool {
	if len(s) > maxCheck {
		return false
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "." || seg == ".." || !specSegment.MatchString(seg) {
			return false
		}
	}
	return true
}

func oneLine(s string, max int) bool {
	return len([]rune(s)) <= max && !strings.ContainsAny(s, "\r\n\t")
}

// cycle returns a task on a cycle of after edges, or "".
func cycle(tasks []Task) string {
	after := map[string][]string{}
	for _, t := range tasks {
		after[t.ID] = t.After
	}
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(string) bool
	visit = func(id string) bool {
		switch state[id] {
		case 1:
			return true
		case 2:
			return false
		}
		state[id] = 1
		for _, a := range after[id] {
			if visit(a) {
				return true
			}
		}
		state[id] = 2
		return false
	}
	for _, t := range tasks {
		if visit(t.ID) {
			return t.ID
		}
	}
	return ""
}
