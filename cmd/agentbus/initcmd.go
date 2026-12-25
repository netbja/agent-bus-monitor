package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/plan"
)

// agentbus init (spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md §4). Step
// d1 built init status, read only (§4.2); d2 init itself, --existing,
// --resume, --replace and wrap-up (§4.1, §4.4, initstart.go); d3 the
// answers' verbs, keep, mac, forget-answers and --export-answers (§5.5,
// initanswers.go).

const initUsage = "usage: init [--existing] [--resume | --replace] | init status [--json] [--build] | init grade [--at <commit>] [--json] | init wrap-up | init keep <reply id>... | init mac <reply id> | init forget-answers | init --export-answers [<path>]"

// onboardTask is the task every onboarding ask carries (§5.1).
const onboardTask = "onboarding"

// initStarts: init itself, which begins an onboarding, and none of its verbs.
func initStarts(args []string) bool {
	return len(args) == 0 || strings.HasPrefix(args[0], "--") && args[0] != "--export-answers"
}

// runInit is agentbus init's verbs; d.Repo is the project's repository.
func runInit(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	switch {
	case len(args) > 0 && args[0] == "wrap-up":
		return runInitWrapUp(ctx, b, d, args[1:], out, errw)
	case len(args) > 0 && args[0] == "grade":
		return runInitGrade(ctx, b, d, args[1:], out, errw)
	case len(args) > 0 && args[0] == "keep":
		return runInitKeep(ctx, b, d, args[1:], out, errw)
	case len(args) > 0 && args[0] == "mac":
		return runInitMAC(ctx, b, d, args[1:], out, errw)
	case len(args) > 0 && args[0] == "forget-answers":
		return runInitForget(ctx, b, d, args[1:], out, errw)
	case len(args) > 0 && args[0] == "--export-answers":
		return runInitExport(ctx, b, d, args[1:], out, errw)
	case len(args) == 0 || args[0] != "status":
		return runInitStart(ctx, b, d, args, out, errw)
	}
	repo, getenv := d.Repo, d.Getenv
	rest, asJSON := extractBool(args[1:], "--json")
	rest, build := extractBool(rest, "--build")
	if len(rest) != 0 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	b.SetApprovalArchive(archivedReplies(b.Project(), projectArchive(b, getenv)))
	f, err := readInitFacts(ctx, b, mission.Git{Repo: repo})
	if err != nil {
		fmt.Fprintf(errw, "init status: %v\n", err)
		return 2
	}
	r := initReport(f)
	switch {
	case asJSON:
		if code := printJSON(out, r); code != 0 {
			return 2
		}
	case build:
		if f.Build == "" {
			fmt.Fprintln(errw, "init status --build: no BUILD.md: neither a draft record nor the onboarding's branch holds one")
			return 1
		}
		fmt.Fprint(out, f.Build)
		if !strings.HasSuffix(f.Build, "\n") {
			fmt.Fprintln(out)
		}
	default:
		printInitReport(out, r)
	}
	if !r.Exists {
		return 1
	}
	return 0
}

// initFacts are what init status reads: state.json from the onboarding's
// branch, and the live facts it is held to (§4.2, §6.3: the live fact wins).
type initFacts struct {
	Project string
	Ref     string // the ref state.json was read from; "" when no branch exists
	State   *onboard.State
	Asks    []bus.Ask // every ask kept on the broker, oldest first
	Draft   *bus.PlanDraft
	// Approved is the person's yes approving the draft, NotApproved why not.
	Approved, NotApproved string
	Plan                  *initPlan
	Grade                 *bus.Verdict // the newest verdict on the grade's subject
	GradeSubject          string
	Graded                *onboard.GradeResult // onboard.Grade of that verdict
	GradeErr              string               // why it could not be graded
	Build                 string               // BUILD.md: the draft record's, else the branch's
}

// initPlan is the loaded plan's progress (plan.Derive).
type initPlan struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
	Done   int    `json:"done"`
	InHand int    `json:"in_hand"`
	Total  int    `json:"total"`
}

// onboardRefs are where an onboarding's branch is read: the local branch,
// else origin's copy as last fetched. git show reads either without a fetch.
func onboardRefs(project string) []string {
	return []string{"refs/heads/onboard/" + project, "refs/remotes/origin/onboard/" + project}
}

func readInitFacts(ctx context.Context, b *bus.Bus, g mission.Git) (initFacts, error) {
	f := initFacts{Project: b.Project()}
	for _, ref := range onboardRefs(f.Project) {
		if _, err := g.ResolveCommit(ctx, ref); errors.Is(err, mission.ErrUnknownCommit) {
			continue // git answered: no such branch
		} else if err != nil {
			return f, fmt.Errorf("git: %w", err) // git failed: a read error, never "no onboarding" (both reviewers on d1)
		}
		f.Ref = ref
		raw, err := g.Show(ctx, ref, onboard.StatePath)
		if err != nil {
			return f, fmt.Errorf("branch %s holds no %s: %v", ref, onboard.StatePath, err)
		}
		s, err := onboard.ParseState(raw)
		if err != nil {
			return f, err
		}
		f.State = &s
		if bs, err := g.Show(ctx, ref, "BUILD.md"); err == nil {
			f.Build = string(bs)
		}
		break
	}
	asks, err := b.Asks(ctx)
	if err != nil {
		return f, fmt.Errorf("asks: %w", err)
	}
	f.Asks = asks
	d, ok, err := b.PlanDraft(ctx)
	if err != nil {
		return f, fmt.Errorf("draft: %w", err)
	}
	if ok {
		f.Draft = &d
		if d.Build != "" {
			f.Build = d.Build // what the person's yes binds (§5.5)
		}
		entry, aerr := draftApproval(ctx, b, d)
		if aerr != nil && errors.Is(aerr, bus.ErrApprovalArchive) {
			return f, aerr // a failed read, never a "not approved"
		}
		f.Approved = entry
		if aerr != nil {
			f.NotApproved = aerr.Error()
		}
	}
	a, active, err := plan.Load(ctx, b)
	if err != nil {
		return f, fmt.Errorf("plan: %w", err)
	}
	if active {
		in, errs := plan.Read(ctx, b, a.File)
		if len(errs) > 0 { // a failed read: the progress is unknown, never guessed (reviewer-codex on d1)
			return f, fmt.Errorf("plan %s: %w", a.File.Plan, errors.Join(errs...))
		}
		p := initPlan{Name: a.File.Plan, Commit: a.Record.Commit}
		for _, r := range plan.Derive(a.File, in) {
			p.Total++
			switch {
			case r.State == plan.Done:
				p.Done++
			case plan.InHand(r):
				p.InHand++
			}
		}
		f.Plan = &p
	}
	switch {
	case f.State != nil && f.State.Grade != nil && f.State.Grade.Subject != "":
		f.GradeSubject = f.State.Grade.Subject
	case f.Plan != nil:
		f.GradeSubject = "grade:" + f.Project + "-" + f.Plan.Name // §4.3
	}
	if f.GradeSubject != "" {
		vs, err := b.Verdicts(ctx, f.GradeSubject)
		if err != nil {
			return f, fmt.Errorf("verdicts: %w", err)
		}
		vs = bus.Conclusive(vs) // an inconclusive grades nothing (verdict-inconclusive §3)
		if len(vs) > 0 {
			v := vs[len(vs)-1]
			f.Grade = &v
			planName := strings.TrimPrefix(f.GradeSubject, "grade:"+f.Project+"-")
			if gr, err := initGradeOf(ctx, b, g, planName, v); err != nil {
				f.GradeErr = err.Error()
			} else {
				f.Graded = &gr
			}
		}
	}
	return f, nil
}

// initStatus is init status's report: --json prints it as it is.
type initStatus struct {
	Exists        bool              `json:"exists"`
	Ref           string            `json:"ref,omitempty"`
	Cycle         int               `json:"cycle,omitempty"`
	Phase         string            `json:"phase,omitempty"`
	Mode          string            `json:"mode,omitempty"`
	Base          string            `json:"base,omitempty"`
	Waits         []initWait        `json:"waits"`
	Topics        map[string]string `json:"topics,omitempty"`
	Disagreements []initDisagree    `json:"disagreements"`
	Plan          *initPlan         `json:"plan,omitempty"`
	// Grade is onboard.Grade of the newest verdict on the grade's subject
	// (§11.1); GradeError why it could not be graded.
	Grade      *onboard.GradeResult `json:"grade,omitempty"`
	GradeError string               `json:"grade_error,omitempty"`
}

// initWait is one thing that waits, and on whom.
type initWait struct {
	On   string `json:"on"` // the person, master, the architect, a reviewer, the team
	What string `json:"what"`
}

// initDisagree is state.json against a live fact; the live one is the truth.
type initDisagree struct {
	What  string `json:"what"`
	State string `json:"state_json"`
	Live  string `json:"live"`
}

// initReport holds state.json to the live facts (§4.2, §6.3).
func initReport(f initFacts) initStatus {
	r := initStatus{Exists: f.State != nil, Ref: f.Ref, Plan: f.Plan, Waits: []initWait{}, Disagreements: []initDisagree{}, Grade: f.Graded, GradeError: f.GradeErr}
	s := f.State
	if s != nil {
		r.Cycle, r.Phase, r.Mode, r.Base = s.Cycle, s.Phase, s.Mode, s.Base
		r.Topics = map[string]string{}
		for id, t := range s.Topics {
			r.Topics[id] = t.State
		}
	}
	byID := map[string]bus.Ask{}
	var onboarding, other []bus.Ask // open asks: the person's to answer; the architect's others
	for _, a := range f.Asks {
		byID[a.ID] = a
		if a.State != "open" {
			continue
		}
		if a.Task == onboardTask {
			onboarding = append(onboarding, a)
		} else if a.From == "architect" {
			other = append(other, a)
		}
	}
	for _, a := range onboarding {
		r.Waits = append(r.Waits, initWait{On: "the person", What: fmt.Sprintf("ask %s: %s (busmon, For you)", a.ID, a.Title)})
	}
	if s != nil && s.Phase == onboard.PhaseInterview && len(onboarding) == 0 && len(other) > 0 && len(s.Rounds) < onboard.MaxRounds {
		r.Waits = append(r.Waits, initWait{On: "the architect", What: fmt.Sprintf("round %d waits: architect has ask %s open", len(s.Rounds)+1, other[0].ID)})
	}
	if d := f.Draft; d != nil {
		if f.Approved != "" {
			r.Waits = append(r.Waits, initWait{On: "master", What: fmt.Sprintf("draft %s approved by the person's yes %s: plan load (%s@%s)", d.Plan, f.Approved, d.Path, shortSHA(d.Commit))})
		} else {
			r.Waits = append(r.Waits, initWait{On: "the person", What: fmt.Sprintf("draft %s awaits your typed yes (ask %s): %s", d.Plan, d.Ask, f.NotApproved)})
		}
	}
	if p := f.Plan; p != nil && p.Done < p.Total {
		r.Waits = append(r.Waits, initWait{On: "the team", What: fmt.Sprintf("plan %s: %d of %d done, %d in hand", p.Name, p.Done, p.Total, p.InHand)})
	}
	if s != nil && s.Phase == onboard.PhaseV0 && f.Plan != nil && f.Plan.Total > 0 && f.Plan.Done == f.Plan.Total && f.Grade == nil {
		r.Waits = append(r.Waits, initWait{On: "a reviewer", What: "the grade on " + f.GradeSubject})
	}
	if s == nil {
		return r
	}
	dis := func(what, state, live string) {
		r.Disagreements = append(r.Disagreements, initDisagree{What: what, State: state, Live: live})
	}
	// The draft record against the phase and the recorded draft.
	drafted := s.Phase == onboard.PhaseDrafted || s.Phase == onboard.PhaseApproved
	switch {
	case drafted && f.Draft == nil && (f.Plan == nil || s.Draft == nil || f.Plan.Name != s.Draft.Plan):
		dis("draft", "phase "+s.Phase, "no draft record")
	case s.Phase == onboard.PhaseInterview && f.Draft != nil:
		dis("draft", "phase interview", fmt.Sprintf("draft %s recorded (ask %s)", f.Draft.Plan, f.Draft.Ask))
	}
	if f.Draft != nil && s.Draft != nil && (f.Draft.QID != s.Draft.QID || f.Draft.Ask != s.Draft.Ask) {
		dis("draft", fmt.Sprintf("qid %s, ask %s", s.Draft.QID, s.Draft.Ask), fmt.Sprintf("qid %s, ask %s", f.Draft.QID, f.Draft.Ask))
	}
	if f.Draft != nil {
		switch {
		case s.Phase == onboard.PhaseApproved && f.Approved == "":
			dis("approval", "phase approved", "not approved: "+f.NotApproved)
		case s.Phase == onboard.PhaseDrafted && f.Approved != "":
			dis("approval", "phase drafted", "approved by the person's yes "+f.Approved)
		}
	}
	// The loaded plan against the phase.
	loadedPhase := s.Phase == onboard.PhaseV0 || s.Phase == onboard.PhaseGraded || s.Phase == onboard.PhaseWrapped
	switch {
	case loadedPhase && f.Plan == nil:
		dis("plan", "phase "+s.Phase, "no plan loaded")
	case loadedPhase && s.Loaded != nil && f.Plan.Name != s.Loaded.Plan:
		dis("plan", "loaded "+s.Loaded.Plan, "plan "+f.Plan.Name+" loaded")
	}
	// Each round against its ask.
	for _, rd := range s.Rounds {
		a, ok := byID[rd.Ask]
		switch {
		case !ok:
			if !rd.Answered {
				dis(fmt.Sprintf("round %d", rd.N), "ask "+rd.Ask+" not answered", "ask not on the broker (expired or never opened)")
			}
		case rd.Answered && a.State == "open":
			dis(fmt.Sprintf("round %d", rd.N), "answered", "ask "+rd.Ask+" still open")
		case !rd.Answered && a.State != "open":
			dis(fmt.Sprintf("round %d", rd.N), "not answered", "ask "+rd.Ask+" "+a.State)
		}
	}
	// The grade against the phase.
	if s.Phase == onboard.PhaseGraded || s.Phase == onboard.PhaseWrapped {
		switch {
		case f.Grade == nil:
			dis("grade", "phase "+s.Phase, "no verdict on "+f.GradeSubject)
		case f.Graded == nil:
			dis("grade", "phase "+s.Phase, "verdict "+f.Grade.ID+" not graded: "+f.GradeErr)
		case !f.Graded.Pass:
			dis("grade", "phase "+s.Phase, "the grade does not pass: "+notPassing(*f.Graded))
		}
	}
	return r
}

// printInitReport is init status's text.
func printInitReport(out io.Writer, r initStatus) {
	if !r.Exists {
		fmt.Fprintln(out, "no onboarding: no branch onboard/<project> (locally or as fetched from origin); agentbus init starts one")
	} else {
		fmt.Fprintf(out, "onboarding: cycle %d, phase %s, mode %s, base %s (state.json on %s)\n", r.Cycle, r.Phase, r.Mode, r.Base, r.Ref)
	}
	if p := r.Plan; p != nil {
		fmt.Fprintf(out, "active plan %s@%s: %d done, %d in hand, %d remaining\n", p.Name, shortSHA(p.Commit), p.Done, p.InHand, p.Total-p.Done-p.InHand)
	}
	if r.Grade != nil {
		printGrade(out, *r.Grade)
	}
	if r.GradeError != "" {
		fmt.Fprintf(out, "grade: not read: %s\n", r.GradeError)
	}
	if len(r.Waits) > 0 {
		fmt.Fprintln(out, "waits:")
		for _, w := range r.Waits {
			fmt.Fprintf(out, "  %s: %s\n", w.On, w.What)
		}
	}
	if len(r.Topics) > 0 {
		ids := make([]string, 0, len(r.Topics))
		for id := range r.Topics {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		fmt.Fprintln(out, "topics:")
		for _, id := range ids {
			fmt.Fprintf(out, "  %-14s %s\n", id, r.Topics[id])
		}
	}
	if len(r.Disagreements) > 0 {
		fmt.Fprintln(out, "disagreements (the live fact is the truth):")
		for _, d := range r.Disagreements {
			fmt.Fprintf(out, "  %s: state.json says %s; live: %s\n", d.What, d.State, d.Live)
		}
	}
}
