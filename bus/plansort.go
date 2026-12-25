package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Sorting unplanned work (plan-lifecycle §A3, Q4; step 2b): the person in
// busmon and master by the CLI attach an item to a task, add it to the next
// plan, or mark it not plan work, and undo each. Every sort is a record on
// the item in {p}:plan:unplanned: who, whether the person, when (Redis TIME)
// and why. Master never changes what the person sorted.

// PlanNextKey is {p}:plan:next: the items added to the next plan, a list of
// JSON records the release draft reads (§A4). A load keeps it: it is the
// next draft's, never the active plan's.
func PlanNextKey(project string) string { return project + ":plan:next" }

const planNextKey broker.Key = "plan:next"

// The sorts, and their undos.
const (
	SortAttach   = "attach"   // plan attach <task> <item>: a fact on the task
	SortNext     = "next"     // plan next add <item>: appended to plan:next
	SortIgnore   = "ignore"   // plan ignore <pr>: not plan work
	SortUnattach = "unattach" // plan attach --undo <task> <item>
	SortUnnext   = "unnext"   // plan next drop <item>
	SortUnignore = "unignore" // plan ignore --undo <pr>
)

var sortActions = map[string]bool{SortAttach: true, SortNext: true, SortIgnore: true, SortUnattach: true, SortUnnext: true, SortUnignore: true}

// Sort is one sort as asked: Task only for attach and unattach; Person says
// By is the person (busmon, or the person's own CLI), else master, whose
// sort needs a Reason.
type Sort struct {
	Action string
	Item   string // req:<task> or pr:<n>
	Task   string
	By     string
	Person bool
	Reason string
}

// PlanNextItem is one item of plan:next. Times are Unix ms.
type PlanNextItem struct {
	Item   string `json:"item"`
	Title  string `json:"title,omitempty"`
	PR     int    `json:"pr,omitempty"`
	By     string `json:"by"`
	Person bool   `json:"person,omitempty"`
	At     int64  `json:"at"`
	Reason string `json:"reason,omitempty"`
}

var (
	// ErrPersonSorted: master's sort of an item the person sorted or undid.
	ErrPersonSorted = errors.New("only busmon changes it")
	// ErrSortNotDone: an undo of what was not done.
	ErrSortNotDone = errors.New("nothing to undo")
	// ErrSortNoPR: ignore of a request item that merged no PR.
	ErrSortNoPR = errors.New("it merged no PR to ignore")
)

// SortUnplanned does one sort and records it (§A3): changed is false when
// the act was already done (attached, in the next plan, ignored), and then
// nothing is recorded. Refused before any write: an unknown action, an
// invalid item or author, a task given or missing against the action, a
// reason not one line, master's sort with no reason, a task not in the plan,
// no plan, master's on an item the person sorted (ErrPersonSorted), an undo
// of what was not done (ErrSortNotDone), and an ignore with no PR
// (ErrSortNoPR).
func (b *Bus) SortUnplanned(ctx context.Context, s Sort) (changed bool, err error) {
	if !sortActions[s.Action] {
		return false, fmt.Errorf("unknown sort %q", s.Action)
	}
	if !validAttachment(s.Item) {
		return false, fmt.Errorf("an item is req:<task> or pr:<n>, not %q", s.Item)
	}
	if !ValidName(s.By) {
		return false, fmt.Errorf("invalid author %q", s.By)
	}
	withTask := s.Action == SortAttach || s.Action == SortUnattach
	switch {
	case withTask && s.Task == "":
		return false, fmt.Errorf("%s names a task", s.Action)
	case !withTask && s.Task != "":
		return false, fmt.Errorf("%s names no task", s.Action)
	case withTask && !ValidName(s.Task):
		return false, fmt.Errorf("invalid task %q", s.Task)
	case len([]rune(s.Reason)) > PlanNoteMax || strings.ContainsAny(s.Reason, "\r\n"):
		return false, fmt.Errorf("a reason is one line of at most %d characters", PlanNoteMax)
	case !s.Person && strings.TrimSpace(s.Reason) == "":
		return false, errors.New("master's sort needs a reason (--reason)")
	}
	act, extra := s.act()
	err = broker.Retry(ctx, func() error {
		changed = false
		got, err := b.k.Get(ctx, broker.Value(planKey), broker.Fields(planUnplannedKey, unplannedMeta, s.Item), extra)
		if err != nil {
			return err
		}
		plan, ok, err := planOf(got.Found[0])
		switch {
		case err != nil:
			return err
		case !ok:
			return errors.New("no plan is loaded")
		case withTask && !slices.Contains(plan.Tasks, s.Task):
			return fmt.Errorf("task %q is not in the loaded plan", s.Task)
		}
		listed := got.Found[1].Fields
		entry, err := s.listed(plan, listed)
		if err != nil {
			return err
		}
		if s.overPerson(entry.Obj("sort")) {
			return s.personSorted()
		}
		c, err := act(entry, got.Found[2])
		if changed = len(c.Writes) > 0; err != nil || !changed {
			return err
		}
		if entry != nil {
			rec, err := stamped(UnplannedSort{Action: s.Action, Task: s.Task, By: s.By, Person: s.Person, Reason: s.Reason})
			if err != nil {
				return err
			}
			entry["sort"] = rec.JSON()
			c.Writes = append(c.Writes, broker.Put(planUnplannedKey, broker.T(s.Item), entry.JSON()))
		}
		c.Guards = append([]broker.Guard{broker.ValueWas(planKey, got.Found[0]),
			broker.FieldWas(planUnplannedKey, unplannedMeta, listed), broker.FieldWas(planUnplannedKey, s.Item, listed)}, c.Guards...)
		_, err = b.k.Apply(ctx, c)
		return err
	})
	return changed && err == nil, err
}

// act is what s does, and the record it reads for it. Given the item's entry, nil
// when it is not listed, and that record, it answers the writes, none when s was
// done already, guarded on what it went by. The person's mark is on the item's
// entry and on the records that outlive a load, the task's attachment and the
// plan:next item (foureyes on 4b4b4b10): master's act on any of them is refused.
func (s Sort) act() (func(entry broker.Object, found broker.Found) (broker.Change, error), broker.Read) {
	switch s.Action {
	case SortAttach, SortUnattach:
		return s.attach, broker.Fields(planFactsKey, s.Task)
	case SortNext, SortUnnext:
		return s.next, broker.Items(planNextKey)
	}
	return s.ignore, broker.Members(planIgnoreKey)
}

// listed is the item's entry among fields, the unplanned work as read; nil when it
// is not there, or was judged for another load. A corrupt meta or entry refuses:
// who sorted it is unknown, never "nobody".
func (s Sort) listed(plan PlanRecord, fields map[string]string) (broker.Object, error) {
	unreadable := func(what string) error {
		return fmt.Errorf("plan:unplanned's %s is unreadable: its sort is unknown, nothing sorted (the next pass rewrites it)", what)
	}
	raw, ok := fields[unplannedMeta]
	if !ok {
		return nil, nil
	}
	meta, err := broker.ParseObject(raw)
	if err != nil {
		return nil, unreadable(unplannedMeta)
	}
	if raw, ok = fields[s.Item]; !ok || meta.Int("loaded_at") != plan.LoadedAt {
		return nil, nil
	}
	entry, err := broker.ParseObject(raw)
	if _, sorted := entry["sort"]; err != nil || sorted && entry.Obj("sort") == nil {
		return nil, unreadable(s.Item)
	}
	return entry, nil
}

// overPerson is whether s is master's, on what the person made.
func (s Sort) overPerson(made broker.Object) bool { return !s.Person && made.Bool("person") }

func (s Sort) personSorted() error {
	return fmt.Errorf("the person sorted %s: %w", s.Item, ErrPersonSorted)
}

func (s Sort) notDone(what string) error {
	return fmt.Errorf("%s is not %s: %w", s.Item, what, ErrSortNotDone)
}

// pr is the item's PR, by its key, else by its entry; 0 when it has none.
func (s Sort) pr(entry broker.Object) int64 {
	if n, ok := strings.CutPrefix(s.Item, "pr:"); ok {
		pr, _ := strconv.ParseInt(n, 10, 64)
		return pr
	}
	return max(entry.Int("pr"), 0)
}

// attach adds the item to the task's facts, or takes it off them.
func (s Sort) attach(_ broker.Object, facts broker.Found) (c broker.Change, err error) {
	f, err := factOf(facts, s.Task)
	if err != nil {
		return c, err
	}
	var attached []broker.Text
	at := -1
	for i, a := range f.Objs("attached") {
		if attached = append(attached, a.JSON()); a.Str("item") != s.Item {
			continue
		}
		if at = i; s.overPerson(a) {
			return c, s.personSorted()
		}
	}
	switch {
	case s.Action == SortAttach && at >= 0:
		return c, nil
	case s.Action == SortAttach:
		a, err := stamped(PlanAttachment{Item: s.Item, By: s.By, Person: s.Person})
		if err != nil {
			return c, err
		}
		attached = append(attached, a.JSON())
	case at < 0:
		return c, s.notDone("attached to " + s.Task)
	default:
		attached = slices.Delete(attached, at, at+1)
	}
	if f["attached"] = broker.Array(attached...); len(attached) == 0 {
		delete(f, "attached")
	}
	f["at"] = broker.Now()
	c.Guards = []broker.Guard{broker.FieldWas(planFactsKey, s.Task, facts.Fields)}
	c.Writes = []broker.Write{broker.Put(planFactsKey, broker.T(s.Task), f.JSON())}
	return c, nil
}

// next adds the item to the next plan, with its title and PR when it is listed, or
// drops it.
func (s Sort) next(entry broker.Object, next broker.Found) (c broker.Change, err error) {
	found := ""
	for _, raw := range next.Items {
		it, _ := broker.ParseObject(raw)
		if it.Str("item") != s.Item {
			continue
		}
		if found = raw; s.overPerson(it) {
			return c, s.personSorted()
		}
	}
	c.Guards = []broker.Guard{broker.Unchanged(planNextKey, next.Rev)}
	switch {
	case s.Action == SortNext && found != "":
		return c, nil
	case s.Action == SortNext:
		it, err := stamped(PlanNextItem{Item: s.Item, Title: entry.Str("title"), PR: int(s.pr(entry)), By: s.By, Person: s.Person, Reason: s.Reason})
		if err != nil {
			return c, err
		}
		c.Writes = []broker.Write{broker.Push(planNextKey, it.JSON())}
	case found == "":
		return c, s.notDone("in the next plan")
	default:
		c.Writes = []broker.Write{broker.RemoveItem(planNextKey, found)}
	}
	return c, nil
}

// ignore says the item's PR is not plan work, or takes that back. The person's
// mark is beside the PR, <pr>:person in the same set, which PlanIgnored skips: it
// holds with no entry to carry it, and goes with the set at a load (codex on
// 5263c3a1).
func (s Sort) ignore(entry broker.Object, ignored broker.Found) (c broker.Change, err error) {
	n := s.pr(entry)
	if n == 0 {
		return c, fmt.Errorf("%s: %w", s.Item, ErrSortNoPR)
	}
	pr := strconv.FormatInt(n, 10)
	mark, in := pr+":person", ignored.Members
	c.Guards = []broker.Guard{broker.MemberWas(planIgnoreKey, pr, in), broker.MemberWas(planIgnoreKey, mark, in)}
	switch {
	case !s.Person && in[mark]:
		return c, s.personSorted()
	case s.Action == SortUnignore && !in[pr]:
		return c, s.notDone("ignored")
	case s.Action == SortUnignore:
		c.Writes = []broker.Write{broker.RemoveMember(planIgnoreKey, pr), broker.RemoveMember(planIgnoreKey, mark)}
	default:
		for _, m := range []string{pr, mark} {
			if !in[m] && (m == pr || s.Person) {
				c.Writes = append(c.Writes, broker.AddMember(planIgnoreKey, m))
			}
		}
	}
	return c, nil
}

// ErrPlanNextCorrupt: a record of plan:next does not read; the list is
// unknown, never read as shorter.
var ErrPlanNextCorrupt = errors.New("plan:next holds an unreadable record")

// PlanNext reads plan:next in the order added. A corrupt record fails the
// read (ErrPlanNextCorrupt): the next draft must not lose an item unseen.
func (b *Bus) PlanNext(ctx context.Context) ([]PlanNextItem, error) {
	got, err := b.k.Get(ctx, broker.Items(planNextKey))
	if err != nil {
		return nil, err
	}
	var out []PlanNextItem
	for i, v := range got.Found[0].Items {
		var it PlanNextItem
		if json.Unmarshal([]byte(v), &it) != nil || !validAttachment(it.Item) {
			return nil, fmt.Errorf("%w (#%d)", ErrPlanNextCorrupt, i+1)
		}
		out = append(out, it)
	}
	return out, nil
}
