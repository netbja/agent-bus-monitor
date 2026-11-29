package plan

import "fmt"

// DoneRefusal is why plan done is refused on t (plan-lifecycle §A2): a task
// with linked work found by provenance or attachment (newWorkLinks) takes
// its state from that work, so master's done is for a step done outside
// the bus only. A task found by its board field or its id is derived as
// before, so plan done stays its record. One exception (foureyes r3, r4):
// linked work that cannot be judged, every linked request done with no
// recorded commit (nothing can show it merged). An open request, a request
// with a commit, or an attachment keeps the refusal. nil: plan done may
// record it.
func DoneRefusal(t Task, fact Fact, in Inputs) error {
	links := newWorkLinks(t, fact, in)
	for _, l := range links {
		e, ok := in.Board[l.Task]
		if l.Rule == LinkAttached || l.PR > 0 || !ok || e.State != "done" || (e.Request != nil && e.Request.Commit != "") {
			return fmt.Errorf("%s has linked work: its state comes from it", t.ID)
		}
	}
	return nil
}
