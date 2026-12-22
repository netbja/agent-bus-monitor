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
)

// The grade in the CLI (onboarding §4.3, §11.1): init grade prints it,
// init status shows it, init wrap-up and the architect's v0 → graded step
// (init grade --json) refuse unless it passes. Always onboard.Grade on the
// newest verdict of the live plan's subject: never a skill's word, never
// state.json's subject for a gate.

// errGradeNoHead: the verdict names no graded commit, so no BUILD.md can be
// read at it: the grade does not pass (exit 1, not a read error).
var errGradeNoHead = errors.New("the grade's verdict names no head (verdict --head <graded commit>)")

// initGradeOf grades v against BUILD.md at its head and the person's typed
// replies to the manual items' current questions.
func initGradeOf(ctx context.Context, b *bus.Bus, g mission.Git, planName string, v bus.Verdict) (onboard.GradeResult, error) {
	if v.Head == "" {
		return onboard.GradeResult{}, errGradeNoHead
	}
	raw, err := g.Show(ctx, v.Head, "BUILD.md")
	if err != nil {
		return onboard.GradeResult{}, fmt.Errorf("BUILD.md at the graded commit %s: %v", shortSHA(v.Head), err)
	}
	build, err := onboard.ParseBuild(raw)
	if err != nil {
		return onboard.GradeResult{}, fmt.Errorf("BUILD.md at the graded commit %s: %v", shortSHA(v.Head), err)
	}
	return onboard.Grade(b.Project(), planName, build, v, gradePerson(ctx, b)), nil
}

// gradePerson reads a manual item's question qid: the person's typed
// answer on the newest ask holding a question of that id (bus.TypedApproval,
// each option in turn), with its reply entry; "" when none. A failed read of
// the archive is an error, never "not answered".
func gradePerson(ctx context.Context, b *bus.Bus) func(qid string) (string, string, error) {
	return func(qid string) (string, string, error) {
		asks, err := b.Asks(ctx)
		if err != nil {
			return "", "", err
		}
		sort.SliceStable(asks, func(i, j int) bool { return asks[i].CreatedAt > asks[j].CreatedAt })
		for _, a := range asks {
			holds := false
			for _, q := range a.Questions {
				holds = holds || q.ID == qid
			}
			if !holds {
				continue
			}
			for _, choice := range []string{onboard.ChoicePasses, onboard.ChoiceFails, onboard.ChoiceCriterionWrong} {
				e, err := b.TypedApproval(ctx, a.ID, qid, choice)
				if err == nil {
					return choice, e, nil
				}
				if errors.Is(err, bus.ErrApprovalArchive) {
					return "", "", err
				}
			}
		}
		return "", "", nil
	}
}

// notPassing says what keeps g from passing.
func notPassing(g onboard.GradeResult) string {
	var why []string
	if g.Decision != "approve" {
		why = append(why, "verdict "+g.Verdict+" is "+g.Decision)
	}
	for _, it := range g.Items {
		if it.Result != onboard.GradePass {
			why = append(why, it.ID+" "+it.Result)
		}
	}
	if len(g.Items) == 0 {
		why = append(why, "no item")
	}
	return strings.Join(why, ", ")
}

// printGrade is the grade's lines, as init grade and init status print it.
func printGrade(out io.Writer, g onboard.GradeResult) {
	word := "FAIL"
	if g.Pass {
		word = "PASS"
	}
	if g.Verdict == "" {
		fmt.Fprintf(out, "grade %s at %s: no verdict yet: %s\n", g.Subject, shortSHA(g.Head), word)
	} else {
		fmt.Fprintf(out, "grade %s: verdict %s (%s) at %s: %s\n", g.Subject, g.Verdict, g.Decision, shortSHA(g.Head), word)
	}
	for _, it := range g.Items {
		if it.Manual {
			defer fmt.Fprintf(out, "  %s asks question %s\n", it.ID, it.QID)
		}
	}
	for _, it := range g.Items {
		line := fmt.Sprintf("  %s %s  %s", it.ID, it.Result, it.Item)
		if it.Why != "" {
			line += " — " + it.Why
		}
		fmt.Fprintln(out, line)
	}
}

// runInitGrade is init grade [--at <commit>] [--json]: read only, anyone's.
// Exit 0 when every item passes, 1 when one does not (or nothing can be
// graded yet), 2 on a read error. --at grades that commit: the newest
// verdict naming it, else none, so the architect reads the manual items'
// question ids (items[].qid) before the verdict exists (§11.1: the
// reviewer's verdict cites the person's replies).
func runInitGrade(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	rest, asJSON := extractBool(args, "--json")
	rest, at := extractFlag(rest, "--at")
	if len(rest) != 0 || (at != "" && !commitRE.MatchString(at)) {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errw, "init grade: "+format+"\n", a...)
		return code
	}
	p := b.Project()
	b.SetApprovalArchive(archivedReplies(p, projectArchive(b, d.Getenv)))
	f, err := readInitFacts(ctx, b, mission.Git{Repo: d.Repo})
	if err != nil {
		return fail(2, "%v", err)
	}
	if f.Plan == nil {
		return fail(1, "no plan loaded: the grade is of the loaded plan")
	}
	subject := onboard.GradeSubject(p, f.Plan.Name)
	vs, err := b.Verdicts(ctx, subject)
	if err != nil {
		return fail(2, "verdicts: %v", err)
	}
	vs = bus.Conclusive(vs) // an inconclusive grades nothing (verdict-inconclusive §3)
	var v bus.Verdict
	switch {
	case at != "":
		head, err := mission.Git{Repo: d.Repo}.ResolveCommit(ctx, at)
		if err != nil {
			return fail(2, "--at %s: %v", at, err)
		}
		v = bus.Verdict{Subject: subject, Head: head}
		for _, x := range vs {
			if x.Head == head {
				v = x // the newest naming it
			}
		}
	case len(vs) == 0:
		return fail(1, "no verdict on %s yet", subject)
	default:
		v = vs[len(vs)-1]
	}
	g, err := initGradeOf(ctx, b, mission.Git{Repo: d.Repo}, f.Plan.Name, v)
	switch {
	case errors.Is(err, errGradeNoHead):
		return fail(1, "%s on %s: %v", v.ID, subject, err)
	case err != nil:
		return fail(2, "%v", err)
	}
	if asJSON {
		if code := printJSON(out, g); code != 0 {
			return 2
		}
	} else {
		printGrade(out, g)
	}
	if !g.Pass {
		return 1
	}
	return 0
}
