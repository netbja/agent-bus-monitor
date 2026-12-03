package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/plan"
)

const planDraftUsage = "usage: plan draft <path>@<commit> [--build <path>|none] | plan draft --from <file> [--build <path>|none] | plan draft show [--json] | plan draft --drop"

// runPlanDraft is `plan draft` (onboarding §8.1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): record a
// plan file at a commit as the draft awaiting the person's yes, show it, or
// drop it.
func runPlanDraft(ctx context.Context, b *bus.Bus, repo string, getenv func(string) string, args []string, out, errw io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(errw, "plan draft: %v\n", err)
		return 1
	}
	if len(args) >= 1 && args[0] == "show" {
		rest, asJSON := extractBool(args[1:], "--json")
		if len(rest) != 0 {
			fmt.Fprintln(errw, planDraftUsage)
			return 2
		}
		if err := planDraftShow(ctx, b, asJSON, out); err != nil {
			return fail(err)
		}
		return 0
	}
	caller := getenv("AGENT_BUS_AGENT")
	if !bus.PlanDrafters[caller] {
		who := "the person's shell (no AGENT_BUS_AGENT)"
		if caller != "" {
			who = caller + "'s agent environment"
		}
		fmt.Fprintf(errw, "plan draft: drafts are master's or the architect's, and the person approves them (this is %s)\n", who)
		return 2
	}
	rest, drop := extractBool(args, "--drop")
	if drop {
		if len(rest) != 0 {
			fmt.Fprintln(errw, planDraftUsage)
			return 2
		}
		msg, err := planDraftDrop(ctx, b, caller)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, msg)
		return 0
	}
	rest, buildPath := extractFlag(rest, "--build")
	rest, from := extractFlag(rest, "--from")
	g := mission.Git{Repo: repo}
	if from != "" { // plan-lifecycle §A4: <file>@HEAD, committed on any branch
		if len(rest) != 0 {
			fmt.Fprintln(errw, planDraftUsage)
			return 2
		}
		ref, err := draftFromFile(ctx, g, from)
		if err != nil {
			return fail(err)
		}
		rest = []string{ref}
	}
	if len(rest) != 1 {
		fmt.Fprintln(errw, planDraftUsage)
		return 2
	}
	d, err := planDraft(ctx, b, g, caller, rest[0], buildPath)
	if err != nil {
		return fail(err)
	}
	return printJSON(out, struct {
		QID string `json:"question_id"`
		Ask string `json:"ask"`
	}{d.QID, d.Ask})
}

func printJSON(out io.Writer, v any) int {
	if err := json.NewEncoder(out).Encode(v); err != nil {
		return 1
	}
	return 0
}

// draftFromFile is plan draft --from <file>: <file>@HEAD (plan-lifecycle
// §A4, the person's follow-up), refused while the file has uncommitted
// changes (modified, staged or untracked): the draft binds a commit, never
// the working tree. Any branch, pushed or not.
func draftFromFile(ctx context.Context, g mission.Git, file string) (string, error) {
	if file == "" || strings.HasPrefix(file, "-") || strings.Contains(file, "@") {
		return "", fmt.Errorf("--from %q: a file of the repository", file)
	}
	st, err := g.Run(ctx, "status", "--porcelain", "--untracked-files=all", "--", file)
	if err != nil {
		return "", fmt.Errorf("cannot tell whether %s has uncommitted changes: %v", file, err)
	}
	if strings.TrimSpace(st) != "" {
		return "", fmt.Errorf("%s has uncommitted changes: commit it on any branch, then run plan draft again", file)
	}
	return file + "@HEAD", nil
}

// planDraft is §8.1's steps 1 to 7.
func planDraft(ctx context.Context, b *bus.Bus, g mission.Git, caller, ref, buildPath string) (bus.PlanDraft, error) {
	i := strings.LastIndex(ref, "@")
	if i <= 0 || i == len(ref)-1 {
		return bus.PlanDraft{}, fmt.Errorf("%q is not <path>@<commit>", ref)
	}
	path := ref[:i]
	commit, err := g.ResolveCommit(ctx, ref[i+1:])
	if err != nil {
		return bus.PlanDraft{}, err
	}
	data, err := g.Show(ctx, commit, path)
	if err != nil {
		return bus.PlanDraft{}, fmt.Errorf("%s not found at %s", path, commit[:7])
	}
	blob, err := g.Run(ctx, "rev-parse", "--verify", "--quiet", commit+":"+path) // plan load re-reads it (§A4)
	if blob = strings.TrimSpace(blob); err != nil || blob == "" {
		return bus.PlanDraft{}, fmt.Errorf("%s at %s: no blob (%v)", path, commit[:7], err)
	}
	f, err := plan.Parse(data)
	if err != nil {
		return bus.PlanDraft{}, err
	}
	if !utf8.Valid(data) { // stored as JSON text: an invalid byte would never match Git again
		return bus.PlanDraft{}, fmt.Errorf("%s is not valid UTF-8", path)
	}
	if buildPath == "" {
		buildPath = "BUILD.md"
	}
	var build []byte
	switch {
	case buildPath == "none" && f.Checks == plan.ChecksRequired:
		return bus.PlanDraft{}, errors.New("--build none: a plan with checks required needs its build sheet")
	case buildPath == "none": // a project whose BUILD.md is no build sheet (foureyes on b1)
	default:
		if build, err = g.Show(ctx, commit, buildPath); err != nil {
			if f.Checks == plan.ChecksRequired {
				return bus.PlanDraft{}, fmt.Errorf("%s not found at %s: a plan with checks required needs its build sheet", buildPath, commit[:7])
			}
			build = nil
		}
	}
	// Optional without checks required, but a sheet that is there must be
	// readable: the person's question and busmon show it.
	goal := ""
	if build != nil {
		if !utf8.Valid(build) {
			return bus.PlanDraft{}, fmt.Errorf("%s is not valid UTF-8", buildPath)
		}
		bs, err := onboard.ParseBuild(build)
		if err != nil {
			if f.Checks != plan.ChecksRequired {
				return bus.PlanDraft{}, fmt.Errorf("%w (no build sheet here? plan draft --build none)", err)
			}
			return bus.PlanDraft{}, err
		}
		goal = bs.Goal
	}
	if err := planMissions(ctx, g, commit, f); err != nil {
		return bus.PlanDraft{}, err
	}
	// Over an active plan (§8.1 step 4): the file diff, and the state diff
	// derived now, whose stops (in hand, absent from the draft) the qid binds.
	ov, sd, err := draftOver(ctx, b, f)
	if err != nil {
		return bus.PlanDraft{}, err
	}
	carry := ""
	if ov != nil { // plan-lifecycle §A4 (step 3b): context only, never in the qid
		carry = carryContext(ctx, b, f)
	}
	qid := bus.PlanDraftQID(path, data, build, ov.replaces(), ov.stopIDs())
	prev, drafted, err := b.PlanDraft(ctx)
	if err != nil {
		return bus.PlanDraft{}, err
	}
	if drafted && prev.By != caller {
		return bus.PlanDraft{}, fmt.Errorf("the draft is %s's: plan draft --drop it first", prev.By)
	}
	open, err := openAskOf(ctx, b, caller)
	if err != nil {
		return bus.PlanDraft{}, err
	}
	replaces := ""
	switch {
	case drafted && open == prev.Ask: // §8.1 step 6: replace the draft's own open ask
		replaces = prev.Ask
	case open != "":
		return bus.PlanDraft{}, fmt.Errorf("you have ask %s open: wait for its answer or withdraw it, then run plan draft again", open)
	}
	askID, _, err := b.Ask(ctx, draftAskDef(caller, f, path, qid, goal, commit, ov, sd, carry), replaces)
	if err != nil {
		return bus.PlanDraft{}, err
	}
	d := bus.PlanDraft{Plan: f.Plan, Path: path, Commit: commit, Blob: blob, File: string(data), Build: string(build), BuildPath: buildPath,
		Replaces: ov.replaces(), Stops: strings.Join(ov.stopIDs(), ","), QID: qid, Ask: askID, By: caller}
	if err := b.SetPlanDraft(ctx, d, prev); err != nil {
		if werr := b.Withdraw(ctx, caller, askID); werr != nil {
			return bus.PlanDraft{}, fmt.Errorf("%w (and withdrawing ask %s: %v)", err, askID, werr)
		}
		return bus.PlanDraft{}, fmt.Errorf("%w (ask %s withdrawn)", err, askID)
	}
	return d, nil
}

// openAskOf is caller's open ask, "" none.
func openAskOf(ctx context.Context, b *bus.Bus, caller string) (string, error) {
	asks, err := b.Asks(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range asks {
		if a.From == caller && a.State == "open" {
			return a.ID, nil
		}
	}
	return "", nil
}

// draftAskDef is the adoption question (§8.1 step 5), built in code from
// the qid's inputs only, so one qid always has one wording: the state diff
// as derived now, the goal and the commit are in its context, which
// SameQuestion does not compare.
func draftAskDef(from string, f plan.File, path, qid, goal, commit string, ov *overActive, sd plan.StateDiff, carry string) bus.AskDef {
	q := adoptionQuestion(f, path, qid, ov)
	tail := "BUILD.md@" + shortSHA(commit)
	head := ""
	if ov != nil {
		head = clipRunes(stateContext(sd), 1000) + "\n"
	}
	if carry != "" {
		head += clipRunes(carry, 600) + "\n"
	}
	if goal != "" {
		head += "Goal: " + clipRunes(goal, 1900-len([]rune(head))) + "\n"
	}
	q.Context = head + tail
	return bus.AskDef{From: from, Title: clipRunes("Adopt plan "+f.Plan, 100), Task: "onboarding", Questions: []bus.AskQuestion{q}}
}

// stateContext is the state diff, every id under its heading, marked as
// derived at drafting (it moves as work moves; the qid binds only stops).
func stateContext(sd plan.StateDiff) string {
	var b strings.Builder
	b.WriteString("The active plan as derived when drafted (it moves with the work):")
	for _, l := range []struct {
		name string
		ids  []string
	}{{"done", sd.Done}, {"carried", sd.Carried}, {"stops", sd.Stops}, {"kept", sd.Kept}, {"dropped", sd.Dropped}, {"added", sd.Added}} {
		fmt.Fprintf(&b, "\n%s %d", l.name, len(l.ids))
		if len(l.ids) > 0 {
			b.WriteString(": " + strings.Join(l.ids, ", "))
		}
	}
	return b.String()
}

// overActive is what a draft over an active plan binds (§8.1 step 4): the
// active plan's name and <path>@<commit>, the file diff, and the stopped
// ids. nil: no plan is active.
type overActive struct {
	plan, path, commit string
	diff               plan.Diff
	stops              []string
}

func (o *overActive) replaces() string {
	if o == nil {
		return ""
	}
	return o.path + "@" + o.commit
}

func (o *overActive) stopIDs() []string {
	if o == nil {
		return nil
	}
	return o.stops
}

// overOf is overActive from the active plan and a list of stops (a
// record's, at load and show; DraftDiff's, at drafting); nil with none.
func overOf(a plan.Active, active bool, draft plan.File, stops []string) *overActive {
	if !active {
		return nil
	}
	s := slices.Clone(stops)
	slices.Sort(s)
	return &overActive{plan: a.File.Plan, path: a.Record.Path, commit: a.Record.Commit, diff: plan.FileDiff(a.File, draft), stops: s}
}

// draftOver reads the active plan, derives its rows now and diffs them
// against the draft; a row whose read failed refuses (plan.DraftDiff).
func draftOver(ctx context.Context, b *bus.Bus, draft plan.File) (*overActive, plan.StateDiff, error) {
	a, active, err := plan.Load(ctx, b)
	if err != nil || !active {
		return nil, plan.StateDiff{}, err
	}
	in, _ := plan.Read(ctx, b, a.File) // a failed read leaves its rows Unknown, refused below
	sd, err := plan.DraftDiff(a.File, plan.Derive(a.File, in), draft)
	if err != nil {
		return nil, plan.StateDiff{}, err
	}
	return overOf(a, true, draft, sd.Stops), sd, nil
}

// adoptionQuestion is the question a draft's inputs give, without its
// context: plan draft asks it, and the approval checks the ask holds it
// (bus.PlanDraftApproved, LoadPlanDraft). Over an active plan it says what
// it replaces, the file diff, and names every stopped task (STOPS),
// clipped to 300 characters only with "and N more".
func adoptionQuestion(f plan.File, path, qid string, ov *overActive) bus.AskQuestion {
	text := func(p string, named int) string {
		if ov == nil {
			return fmt.Sprintf("Adopt plan %s (%s, %d tasks) as the active plan? id %s", f.Plan, p, len(f.Tasks), qid)
		}
		stops := "stops nothing in progress"
		if n := len(ov.stops); n > 0 {
			names := strings.Join(ov.stops[:named], ", ")
			if named < n {
				if named > 0 {
					names += " "
				}
				names += fmt.Sprintf("and %d more", n-named)
			}
			stops = fmt.Sprintf("STOPS %d in progress: %s", n, names)
		}
		return fmt.Sprintf("Adopt plan %s (%s, %d tasks), replacing %s (%s@%s)? in both %d, added %d, removed %d; %s. id %s",
			f.Plan, p, len(f.Tasks), ov.plan, ov.path, shortSHA(ov.commit), len(ov.diff.Both), len(ov.diff.Added), len(ov.diff.Removed), stops, qid)
	}
	named := len(ov.stopIDs())
	q := text(path, named)
	for ; len([]rune(q)) > 300 && named > 0; q = text(path, named) {
		named--
	}
	if over := len([]rune(q)) - 300; over > 0 {
		q = text(clipRunes(path, len([]rune(path))-over), named)
	}
	return bus.AskQuestion{ID: qid, Header: clipRunes("Adopt "+f.Plan, 16), Question: q,
		Options: []bus.AskOption{{Label: "yes", Description: "adopt this file as the active plan"},
			{Label: "no", Description: "revise it first (say what in your own words)"},
			{Label: "later", Description: "keep the draft, decide later"}}}
}

// clipRunes cuts s to n runes, the last one "…" when cut.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 1 {
		return ""
	}
	return string(r[:n-1]) + "…"
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// planDraftDrop deletes the draft; it withdraws its ask when the caller
// asked it and it is open, and otherwise says it left the ask alone.
func planDraftDrop(ctx context.Context, b *bus.Bus, caller string) (string, error) {
	d, ok, err := b.PlanDraft(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", bus.ErrNoDraft
	}
	open, err := openAskOf(ctx, b, caller)
	if err != nil {
		return "", err
	}
	if err := b.DropPlanDraft(ctx, d); err != nil {
		return "", err
	}
	if d.By == caller && open == d.Ask {
		if err := b.Withdraw(ctx, caller, d.Ask); err != nil {
			return "", fmt.Errorf("draft %s dropped, but withdrawing ask %s: %w", d.QID, d.Ask, err)
		}
		return fmt.Sprintf("draft %s dropped, ask %s withdrawn", d.QID, d.Ask), nil
	}
	return fmt.Sprintf("draft %s dropped; ask %s left alone (%s's, or no longer open): an answer to it approves nothing", d.QID, d.Ask, d.By), nil
}

// planDraftShow prints the record, without its bytes, and TypedApproval's
// result.
// draftApproval is the person's yes that approves d, or why there is none
// (plan draft show, init status): the question its inputs give, over the
// active plan as loaded now. An error wrapping bus.ErrApprovalArchive is a
// failed read, never a "not approved".
func draftApproval(ctx context.Context, b *bus.Bus, d bus.PlanDraft) (string, error) {
	f, err := plan.Parse([]byte(d.File))
	if err != nil {
		return "", err
	}
	a, active, err := plan.Load(ctx, b)
	if err != nil {
		return "", err
	}
	ov := overOf(a, active, f, d.StopIDs())
	if ov.replaces() != d.Replaces {
		return "", fmt.Errorf("the active plan is %q, the draft replaces %q: the architect re-drafts", ov.replaces(), d.Replaces)
	}
	return b.PlanDraftApproved(ctx, d, adoptionQuestion(f, d.Path, d.QID, ov))
}

func planDraftShow(ctx context.Context, b *bus.Bus, asJSON bool, out io.Writer) error {
	d, ok, err := b.PlanDraft(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return bus.ErrNoDraft
	}
	entry, aerr := draftApproval(ctx, b, d)
	if aerr != nil && errors.Is(aerr, bus.ErrApprovalArchive) {
		return aerr // a failed read is an error, never a "not approved"
	}
	if asJSON {
		why := ""
		if aerr != nil {
			why = aerr.Error()
		}
		return json.NewEncoder(out).Encode(struct {
			Plan      string `json:"plan"`
			Path      string `json:"path"`
			Commit    string `json:"commit"`
			BuildPath string `json:"build_path"`
			Replaces  string `json:"replaces"`
			Stops     string `json:"stops"`
			QID       string `json:"qid"`
			Ask       string `json:"ask"`
			By        string `json:"by"`
			At        int64  `json:"at"`
			Approved  string `json:"approved,omitempty"`
			NotYet    string `json:"not_approved,omitempty"`
		}{d.Plan, d.Path, d.Commit, d.BuildPath, d.Replaces, d.Stops, d.QID, d.Ask, d.By, d.At, entry, why})
	}
	fmt.Fprintf(out, "draft plan %s: %s@%s (build sheet %s), by %s at %s\n", d.Plan, d.Path, shortSHA(d.Commit), d.BuildPath, d.By,
		time.UnixMilli(d.At).Format("2006-01-02 15:04"))
	fmt.Fprintf(out, "question %s, ask %s\n", d.QID, d.Ask)
	if aerr != nil {
		fmt.Fprintf(out, "not approved: %v\n", aerr)
	} else {
		fmt.Fprintf(out, "approved: the person's yes %s (plan load adopts it: %s@%s)\n", entry, d.Path, shortSHA(d.Commit))
	}
	return nil
}
