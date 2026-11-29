package onboard

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The grade (onboarding §11.1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): read by
// Go, never on a skill's word. A reviewer ran every agent item's check at
// the graded commit; its verdict, recorded with --head <commit>, holds one
// evidence line per item, "dod-<k> check: <check> => exit <n> at <sha>",
// matched by item id, so two items with the same check are told apart. A
// manual item (its check "person: …") passes only on the person's typed
// "passes" to its question, whose id binds the project, the plan, the
// graded commit, the item's id, text and check (GradeQID). The threshold is
// hard: the grade passes only when the verdict approves and every item
// passes.

// GradeMissing: an item the grade holds no result for (no evidence line,
// no typed reply), never a pass.
const GradeMissing = "missing"

// The options of a manual item's question (§11.1, Q4).
const (
	ChoicePasses         = "passes"
	ChoiceFails          = "fails"
	ChoiceCriterionWrong = "criterion is wrong"
)

// ItemResult is one DoD item's result: pass, fail, criterion-wrong or
// missing, its evidence (the verdict's id, or the person's reply entry), and
// why when it is not a pass.
type ItemResult struct {
	ID       string `json:"id"`
	Item     string `json:"item"`
	Check    string `json:"check"`
	Manual   bool   `json:"manual,omitempty"`
	QID      string `json:"qid,omitempty"` // a manual item's question
	Result   string `json:"result"`
	Evidence string `json:"evidence,omitempty"`
	Why      string `json:"why,omitempty"`
}

// GradeResult is the grade of one verdict: its subject, id, decision and
// head (the graded commit), each item, and Pass.
type GradeResult struct {
	Subject  string       `json:"subject"`
	Verdict  string       `json:"verdict"`
	Decision string       `json:"decision"`
	Head     string       `json:"head"`
	Items    []ItemResult `json:"items"`
	Pass     bool         `json:"pass"`
}

// GradeSubject is the grade's verdict subject (§4.3).
func GradeSubject(project, planName string) string { return "grade:" + project + "-" + planName }

// IsManual: the item's check is a manual step owned by the person (§5.4).
func IsManual(it DoDItem) bool { return strings.HasPrefix(strings.TrimSpace(it.Check), "person:") }

// GradeQID is a manual item's question id: "grade-" and 16 hex digits of
// SHA-256(project ‖ 0 ‖ plan ‖ 0 ‖ commit ‖ 0 ‖ item id ‖ 0 ‖ text ‖ 0 ‖
// check). A pass from another grade, commit, text or check answers another
// id.
func GradeQID(project, planName, commit string, it DoDItem) string {
	h := sha256.New()
	for _, f := range []string{project, planName, commit, it.ID, it.Item, it.Check} {
		h.Write([]byte(f))
		h.Write([]byte{0})
	}
	return "grade-" + hex.EncodeToString(h.Sum(nil))[:16]
}

// Grade grades build's definition of done against v, the newest verdict on
// the grade's subject. person reads a manual item's question qid: the
// person's typed choice ("" none) and its reply entry; nil reads none.
func Grade(project, planName string, build Build, v bus.Verdict, person func(qid string) (choice, entry string, err error)) GradeResult {
	g := GradeResult{Subject: GradeSubject(project, planName), Verdict: v.ID, Decision: v.Decision, Head: v.Head}
	lines := map[string]plan.Evidence{}
	text := v.Message // the ledger's one-line copy; Full, when set, is the text as written (plan's evidenceOf, foureyes on f1)
	if v.Full != "" {
		text = v.Full
	}
	for _, e := range plan.EvidenceLines(text) {
		if _, seen := lines[e.Item]; !seen { // the first line for an item is its result; an untagged line is no item's
			lines[e.Item] = e
		}
	}
	pass := v.Decision == "approve" && v.Head != ""
	for _, it := range build.DoD {
		r := ItemResult{ID: it.ID, Item: it.Item, Check: it.Check, Manual: IsManual(it)}
		if r.Manual {
			r.QID = GradeQID(project, planName, v.Head, it)
			r.Result, r.Evidence, r.Why = manualResult(person, r.QID)
		} else {
			r.Result, r.Why = agentResult(lines, it, v)
			if r.Result != GradeMissing {
				r.Evidence = v.ID
			}
		}
		pass = pass && r.Result == GradePass
		g.Items = append(g.Items, r)
	}
	g.Pass = pass && len(g.Items) > 0
	return g
}

// agentResult is an agent item's result from its evidence line.
func agentResult(lines map[string]plan.Evidence, it DoDItem, v bus.Verdict) (result, why string) {
	e, ok := lines[it.ID]
	switch {
	case !ok:
		return GradeMissing, "no evidence line for " + it.ID
	case e.Check != strings.Join(strings.Fields(it.Check), " "):
		return GradeFail, "the line ran another check: " + e.Check
	case e.Exit != 0:
		return GradeFail, "check failed: exit " + strconv.Itoa(e.Exit)
	case e.Head != v.Head:
		return GradeFail, "run at " + e.Head + ", not at the verdict's head " + v.Head
	}
	return GradePass, ""
}

// manualResult is a manual item's result from the person's typed reply to
// its current question.
func manualResult(person func(string) (string, string, error), qid string) (result, entry, why string) {
	if person == nil {
		return GradeMissing, "", "the person's replies were not read"
	}
	choice, entry, err := person(qid)
	switch {
	case err != nil:
		return GradeMissing, "", "the person's reply unread: " + err.Error()
	case choice == ChoicePasses:
		return GradePass, entry, ""
	case choice == ChoiceFails:
		return GradeFail, entry, "the person answered fails"
	case choice == ChoiceCriterionWrong:
		return GradeCriterionWrong, entry, "the person answered the criterion is wrong"
	}
	return GradeMissing, "", "no typed reply from the person to " + qid
}

// Record is the grade's record for state.json (§11.1), next the link to
// the fix draft ("" none). state.json's results are pass, fail and
// criterion-wrong: a missing item is recorded a fail with no evidence.
func (g GradeResult) Record(next string) StateGrade {
	r := StateGrade{Subject: g.Subject, Verdict: g.Verdict, Result: GradeFail, Next: next}
	if g.Pass {
		r.Result = GradePass
	}
	for _, it := range g.Items {
		res := it.Result
		if res == GradeMissing {
			res = GradeFail
		}
		r.Items = append(r.Items, GradeItem{ID: it.ID, Result: res, Evidence: it.Evidence})
	}
	return r
}
