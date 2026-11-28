package onboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
)

// state.json, version 1 (onboarding §6.3): the onboarding's record, written
// by the architect on branch onboard/<project>, read by agentbus init. It is
// a record, not a lock: where it disagrees with a live fact (the board, the
// asks, the draft record, the plan, the ledger) the live fact wins.

// StatePath is where state.json lives on the onboarding's branch.
const StatePath = "docs/onboarding/state.json"

// StateVersion is the version this build reads.
const StateVersion = 1

// The modes (§4.1 step 5).
const (
	ModeGreenfield = "greenfield"
	ModeExisting   = "existing"
)

// The phases (§6.3's table).
const (
	PhaseInterview = "interview"
	PhaseDrafted   = "drafted"
	PhaseApproved  = "approved"
	PhaseV0        = "v0"
	PhaseGraded    = "graded"
	PhaseWrapped   = "wrapped"
)

// Phases are the phases in the order an onboarding moves through them.
var Phases = []string{PhaseInterview, PhaseDrafted, PhaseApproved, PhaseV0, PhaseGraded, PhaseWrapped}

// The topic states (§5.2).
const (
	TopicOpen     = "open"
	TopicAnswered = "answered"
	TopicUnknown  = "unknown"
	TopicRepo     = "repo"
)

// The grade item results (§11.1).
const (
	GradePass           = "pass"
	GradeFail           = "fail"
	GradeCriterionWrong = "criterion-wrong"
)

// MaxRounds is the interview's hard limit (§5.2).
const MaxRounds = 3

// State is state.json.
type State struct {
	Version int              `json:"version"`
	Cycle   int              `json:"cycle"`
	Project string           `json:"project"`
	Mode    string           `json:"mode"`
	Branch  string           `json:"branch"`
	Base    string           `json:"base"`
	Phase   string           `json:"phase"`
	Rounds  []Round          `json:"rounds,omitempty"`
	Topics  map[string]Topic `json:"topics,omitempty"`
	Draft   *StateDraft      `json:"draft,omitempty"`
	Loaded  *StateLoaded     `json:"loaded,omitempty"`
	Grade   *StateGrade      `json:"grade,omitempty"`
	Ideas   []string         `json:"ideas,omitempty"`
	History []StateStep      `json:"history,omitempty"`
}

// Round is one round of questions: its file and its ask.
type Round struct {
	N        int    `json:"n"`
	File     string `json:"file"`
	Ask      string `json:"ask"`
	Answered bool   `json:"answered,omitempty"`
}

// Topic is one topic's state: answered and unknown carry the reply entry
// and the keyed MAC of its said (§5.5), repo the evidence path.
type Topic struct {
	State    string `json:"state"`
	TypedRef string `json:"typed_ref,omitempty"`
	MAC      string `json:"mac,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// StateDraft is the draft the architect recorded (§8.1).
type StateDraft struct {
	Plan   string `json:"plan"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
	QID    string `json:"qid"`
	Ask    string `json:"ask"`
}

// StateLoaded is the plan master loaded from the draft.
type StateLoaded struct {
	Plan   string `json:"plan"`
	Commit string `json:"commit"`
}

// StateGrade is the grade's record (§11.1).
type StateGrade struct {
	Subject string      `json:"subject"`
	Verdict string      `json:"verdict"`
	Result  string      `json:"result"`
	Items   []GradeItem `json:"items,omitempty"`
	Next    string      `json:"next"`
}

// GradeItem is one DoD item's result and its evidence (a verdict or a reply id).
type GradeItem struct {
	ID       string `json:"id"`
	Result   string `json:"result"`
	Evidence string `json:"evidence"`
}

// StateStep is one phase change and the commit that recorded it.
type StateStep struct {
	Phase  string `json:"phase"`
	Commit string `json:"commit"`
}

var (
	topicRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	macRe   = regexp.MustCompile(`^hmac-sha256:[0-9a-f]{64}$`)
)

// ParseState reads state.json strictly: an unknown field, trailing data, a
// version other than this build's (a later one: "upgrade agentbus"), and a
// value outside its fixed set are each refused.
func ParseState(data []byte) (State, error) {
	var s State
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return State{}, fmt.Errorf("state.json: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return State{}, errors.New("state.json: trailing data after the object")
	}
	if err := s.validate(); err != nil {
		return State{}, fmt.Errorf("state.json: %w", err)
	}
	return s, nil
}

func (s State) validate() error {
	switch {
	case s.Version > StateVersion:
		return fmt.Errorf("version %d is newer than this agentbus reads (%d): upgrade agentbus", s.Version, StateVersion)
	case s.Version != StateVersion:
		return fmt.Errorf("version %d: want %d", s.Version, StateVersion)
	case s.Cycle < 1:
		return fmt.Errorf("cycle %d: an onboarding counts from 1", s.Cycle)
	case !bus.ValidName(s.Project):
		return fmt.Errorf("project %q is not a project name", s.Project)
	case s.Branch != "onboard/"+s.Project:
		return fmt.Errorf("branch %q: want onboard/%s", s.Branch, s.Project)
	case s.Mode != ModeGreenfield && s.Mode != ModeExisting:
		return fmt.Errorf("mode %q: want greenfield or existing", s.Mode)
	case !slices.Contains(Phases, s.Phase):
		return fmt.Errorf("phase %q is not one of %v", s.Phase, Phases)
	case s.Base == "":
		return errors.New("no base")
	}
	if len(s.Rounds) > MaxRounds {
		return fmt.Errorf("%d rounds: at most %d", len(s.Rounds), MaxRounds)
	}
	for i, r := range s.Rounds {
		if r.N != i+1 || r.File == "" || r.Ask == "" {
			return fmt.Errorf("round %d: want n %d with its file and ask", r.N, i+1)
		}
	}
	for id, t := range s.Topics {
		if err := t.validate(id, s.Mode); err != nil {
			return err
		}
	}
	if g := s.Grade; g != nil {
		for _, it := range g.Items {
			if it.Result != GradePass && it.Result != GradeFail && it.Result != GradeCriterionWrong {
				return fmt.Errorf("grade item %s: result %q is not pass, fail or criterion-wrong", it.ID, it.Result)
			}
		}
	}
	for _, h := range s.History {
		if !slices.Contains(Phases, h.Phase) {
			return fmt.Errorf("history: phase %q is not one of %v", h.Phase, Phases)
		}
	}
	return nil
}

func (t Topic) validate(id, mode string) error {
	bad := func(why string) error { return fmt.Errorf("topic %s: %s", id, why) }
	if !topicRe.MatchString(id) {
		return bad("not a topic id")
	}
	switch t.State {
	case TopicOpen:
	case TopicAnswered, TopicUnknown: // the person's reply, by its entry and keyed MAC (§5.5)
		if t.TypedRef == "" || !macRe.MatchString(t.MAC) {
			return bad(t.State + " needs typed_ref and mac (hmac-sha256:<64 hex>)")
		}
	case TopicRepo:
		if mode != ModeExisting {
			return bad("repo is existing mode only")
		}
		if t.Evidence == "" {
			return bad("repo needs its evidence path")
		}
	default:
		return bad(fmt.Sprintf("state %q is not open, answered, unknown or repo", t.State))
	}
	return nil
}
