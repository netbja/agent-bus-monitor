package plan

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The next plan's draft at a release (plan-lifecycle §A4, step 3b): what it
// carries, for the drafter to finish, commit and plan draft --from. Nothing
// here writes the plan: the person's typed yes adopts the draft.

// Direction is one item of NEXT-DIRECTIONS.md: "- <title> — acceptance: <how>".
type Direction struct {
	Title, Acceptance string
}

// Directions are the items of NEXT-DIRECTIONS.md's first "## " section (its
// nearest version), at most max, in file order.
func Directions(md []byte, max int) []Direction {
	var out []Direction
	in := false
	sc := bufio.NewScanner(bytes.NewReader(md))
	for sc.Scan() && len(out) < max {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			in = true
			continue
		}
		item, ok := strings.CutPrefix(line, "- ")
		if !ok {
			item, ok = strings.CutPrefix(line, "* ")
		}
		if !in || !ok {
			continue
		}
		d := Direction{Title: strings.TrimSpace(item)}
		if t, a, ok := strings.Cut(item, "— acceptance:"); ok {
			d = Direction{Title: strings.TrimSpace(t), Acceptance: strings.TrimSpace(a)}
		}
		if d.Title != "" {
			out = append(out, d)
		}
	}
	return out
}

// Carry names the skeleton's tasks by where they came from.
type Carry struct {
	Carried    []string // the current plan's tasks not done, ids kept
	Next       []string // one per plan:next item
	Directions []string // one per NEXT-DIRECTIONS.md item
}

// NextDraft is the next plan's skeleton: f's tasks not done (every field
// kept, after cut of the tasks left behind, groups kept when used), then one
// task per next item, then one per direction. The goal is blank, and a new
// task's owner too (a direction's title and acceptance as its check), for
// the drafter to fill: Validate refuses the skeleton until it is. A task
// with no row, or one whose read failed, refuses: it is never read as done.
func NextDraft(f File, rows []Row, next []bus.PlanNextItem, dirs []Direction) (File, Carry, error) {
	state := make(map[string]State, len(rows))
	for _, r := range rows {
		state[r.Task.ID] = r.State
	}
	out := File{Plan: NextPlanName(f.Plan), Checks: f.Checks}
	var c Carry
	taken := map[string]bool{}
	for _, t := range f.Tasks {
		s, ok := state[t.ID]
		switch {
		case !ok || s == Unknown:
			return File{}, Carry{}, fmt.Errorf("cannot tell whether %s is done: a read failed", t.ID)
		case s == Done:
			continue
		}
		taken[t.ID] = true
		c.Carried = append(c.Carried, t.ID)
		out.Tasks = append(out.Tasks, t)
	}
	used := map[string]bool{}
	for i := range out.Tasks {
		t := &out.Tasks[i]
		var after []string
		for _, a := range t.After {
			if taken[a] {
				after = append(after, a)
			}
		}
		t.After = after
		used[t.Group] = true
	}
	for _, g := range f.Groups {
		if used[g.ID] {
			out.Groups = append(out.Groups, g)
		}
	}
	ids, all := nextTaskIDs(f, next)
	for i, it := range next {
		c.Next = append(c.Next, ids[i])
		out.Tasks = append(out.Tasks, Task{ID: ids[i], Title: clipLine(it.Title, maxTitle)})
	}
	for k := range all {
		taken[k] = true
	}
	for i, d := range dirs {
		id := slug(d.Title)
		if id == "" {
			id = "direction-" + strconv.Itoa(i+1)
		}
		id = freeID(id, taken)
		c.Directions = append(c.Directions, id)
		t := Task{ID: id, Title: clipLine(d.Title, maxTitle)}
		if a := clipLine(d.Acceptance, maxCheck); validCheck(a) {
			t.Check = a
		}
		out.Tasks = append(out.Tasks, t)
	}
	return out, c, nil
}

// NextTaskIDs are the task ids the next items become, in order: each
// item's NextItemID, suffixed when it is any task id of f (done or not) or
// an earlier item's. The draft and its question both call it, so an item
// renamed for a collision is still found (reviewer-codex on f1f449fa).
func NextTaskIDs(f File, next []bus.PlanNextItem) []string {
	ids, _ := nextTaskIDs(f, next)
	return ids
}

func nextTaskIDs(f File, next []bus.PlanNextItem) ([]string, map[string]bool) {
	taken := make(map[string]bool, len(f.Tasks)+len(next))
	for _, t := range f.Tasks {
		taken[t.ID] = true
	}
	ids := make([]string, len(next))
	for i, it := range next {
		ids[i] = freeID(NextItemID(it.Item), taken)
	}
	return ids, taken
}

// NextItemID is the task id a plan:next item becomes: pr:<n> is pr-<n>,
// req:<task> is the task.
func NextItemID(item string) string {
	if n, ok := strings.CutPrefix(item, "pr:"); ok {
		return "pr-" + n
	}
	return strings.TrimPrefix(item, "req:")
}

// freeID is id, or id-2, id-3… the first not taken, within 32 characters;
// it marks the one returned taken.
func freeID(id string, taken map[string]bool) string {
	if !bus.ValidName(id) { // never from a valid item: a suffix could not mend it
		id = "item"
	}
	try := id
	for n := 2; taken[try]; n++ {
		suffix := "-" + strconv.Itoa(n)
		base := id
		if len(base)+len(suffix) > 32 {
			base = base[:32-len(suffix)]
		}
		try = base + suffix
	}
	taken[try] = true
	return try
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug is a direction's title as an id: lower case, runs of anything else
// a dash, cut at a dash within 32 characters; "" when it starts with no
// letter.
func slug(title string) string {
	s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 32 {
		s = s[:32]
		if i := strings.LastIndex(s, "-"); i > 0 {
			s = s[:i]
		}
	}
	if !bus.ValidName(s) {
		return ""
	}
	return s
}

// clipLine is s on one line (line breaks and tabs a space), cut to n runes.
func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

var versionName = regexp.MustCompile(`^v([0-9]+)(?:\.([0-9]+))?`)

// NextPlanName is the plan after name: v0.36 is v0.37, v1 is v2, any other
// name <name>-next.
func NextPlanName(name string) string {
	if m := versionName.FindStringSubmatch(name); m != nil {
		major, err1 := strconv.Atoi(m[1])
		if m[2] == "" && err1 == nil {
			return "v" + strconv.Itoa(major+1)
		}
		if minor, err2 := strconv.Atoi(m[2]); err1 == nil && err2 == nil {
			return "v" + m[1] + "." + strconv.Itoa(minor+1)
		}
	}
	if len(name) > 27 {
		name = name[:27]
	}
	return name + "-next"
}

// Unsorted are the unplanned items nobody sorted, or whose sort was undone:
// the draft's question lists them, never as tasks (the person sorts them).
func Unsorted(items []bus.UnplannedItem) []bus.UnplannedItem {
	var out []bus.UnplannedItem
	for _, it := range items {
		if it.Sort == nil {
			out = append(out, it)
			continue
		}
		switch it.Sort.Action {
		case bus.SortUnattach, bus.SortUnnext, bus.SortUnignore:
			out = append(out, it)
		}
	}
	return out
}
