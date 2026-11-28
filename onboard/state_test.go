package onboard

import (
	"strings"
	"testing"
)

// state.json, version 1 (onboarding §6.3): parsed strictly, its version
// checked, each value of the fixed sets refused when unknown.

const mac64 = "hmac-sha256:9f2c000000000000000000000000000000000000000000000000000000000001"

// stateFixture is §6.3's example, its elided values filled.
func stateFixture() string {
	return `{
  "version": 1,
  "cycle": 1,
  "project": "notes-app",
  "mode": "greenfield",
  "branch": "onboard/notes-app",
  "base": "dev",
  "phase": "drafted",
  "rounds": [
    {"n": 1, "file": "docs/onboarding/rounds/1.json", "ask": "1795900000000-0", "answered": true},
    {"n": 2, "file": "docs/onboarding/rounds/2.json", "ask": "1795905000000-0", "answered": true}
  ],
  "topics": {
    "goal": {"state": "answered", "typed_ref": "1795900100000-0", "mac": "` + mac64 + `"},
    "stack": {"state": "unknown", "typed_ref": "1795905100000-0", "mac": "` + mac64 + `"},
    "risks": {"state": "open"}
  },
  "draft": {"plan": "v0", "path": "docs/plans/v0.json", "commit": "3f9c2ab0123456789abcdef0123456789abcdef0", "qid": "plan-5be0aa11bb22cc33", "ask": "1795901234567-0"},
  "loaded": {"plan": "v0", "commit": "3f9c2ab0123456789abcdef0123456789abcdef0"},
  "grade": {"subject": "grade:notes-app-v0", "verdict": "", "result": "", "items": [{"id": "dod-1", "result": "pass", "evidence": "1795990000000-0"}], "next": ""},
  "ideas": [],
  "history": [{"phase": "interview", "commit": "a1b2c3d"}, {"phase": "drafted", "commit": "3f9c2ab"}]
}`
}

func TestParseStateReadsTheExample(t *testing.T) {
	s, err := ParseState([]byte(stateFixture()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != 1 || s.Cycle != 1 || s.Project != "notes-app" || s.Mode != ModeGreenfield || s.Phase != PhaseDrafted || s.Base != "dev" {
		t.Fatalf("state %+v", s)
	}
	if len(s.Rounds) != 2 || s.Rounds[1].Ask != "1795905000000-0" || !s.Rounds[1].Answered {
		t.Fatalf("rounds %+v", s.Rounds)
	}
	if g := s.Topics["goal"]; g.State != TopicAnswered || g.TypedRef != "1795900100000-0" || g.MAC != mac64 {
		t.Fatalf("goal %+v", g)
	}
	if s.Draft == nil || s.Draft.QID != "plan-5be0aa11bb22cc33" || s.Loaded == nil || s.Loaded.Plan != "v0" {
		t.Fatalf("draft %+v loaded %+v", s.Draft, s.Loaded)
	}
	if s.Grade == nil || len(s.Grade.Items) != 1 || s.Grade.Items[0].Result != GradePass {
		t.Fatalf("grade %+v", s.Grade)
	}
	if len(s.History) != 2 || s.History[1].Phase != PhaseDrafted {
		t.Fatalf("history %+v", s.History)
	}
}

// The minimal state the architect's first commit writes.
func TestParseStateMinimal(t *testing.T) {
	s, err := ParseState([]byte(`{"version":1,"cycle":1,"project":"p","mode":"existing","branch":"onboard/p","base":"main","phase":"interview",
		"topics":{"stack":{"state":"repo","evidence":"go.mod"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Topics["stack"].Evidence != "go.mod" || s.Draft != nil || s.Grade != nil {
		t.Fatalf("state %+v", s)
	}
}

func TestParseStateRefuses(t *testing.T) {
	edit := func(old, new string) string {
		s := stateFixture()
		if !strings.Contains(s, old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return strings.Replace(s, old, new, 1)
	}
	for _, c := range []struct {
		name, doc, want string
	}{
		{"unknown field", edit(`"cycle": 1,`, `"cycle": 1, "extra": true,`), "unknown field"},
		{"unknown nested field", edit(`"answered": true}`, `"answered": true, "x": 1}`), "unknown field"},
		{"version 2", edit(`"version": 1`, `"version": 2`), "upgrade agentbus"},
		{"version 0", edit(`"version": 1`, `"version": 0`), "version"},
		{"no version", edit(`"version": 1,`, ``), "version"},
		{"cycle 0", edit(`"cycle": 1`, `"cycle": 0`), "cycle"},
		{"bad project", edit(`"project": "notes-app"`, `"project": "Notes App"`), "project"},
		{"another branch", edit(`"branch": "onboard/notes-app"`, `"branch": "onboard/other"`), "branch"},
		{"bad mode", edit(`"mode": "greenfield"`, `"mode": "brownfield"`), "mode"},
		{"bad phase", edit(`"phase": "drafted"`, `"phase": "done"`), "phase"},
		{"no base", edit(`"base": "dev"`, `"base": ""`), "base"},
		{"bad topic state", edit(`"risks": {"state": "open"}`, `"risks": {"state": "maybe"}`), "topic risks"},
		{"answered without its ref", edit(`"state": "answered", "typed_ref": "1795900100000-0",`, `"state": "answered",`), "topic goal"},
		{"answered without its mac", edit(`"typed_ref": "1795900100000-0", "mac": "`+mac64+`"`, `"typed_ref": "1795900100000-0"`), "topic goal"},
		{"a plain hash for a mac", edit(`"mac": "`+mac64+`"}`, `"mac": "sha256:9f2c"}`), "topic goal"},
		{"a short mac", edit(`"mac": "`+mac64+`"}`, `"mac": "hmac-sha256:9f2c"}`), "topic goal"},
		{"repo in greenfield", edit(`"risks": {"state": "open"}`, `"risks": {"state": "repo", "evidence": "go.mod"}`), "topic risks"},
		{"repo without evidence", strings.Replace(edit(`"risks": {"state": "open"}`, `"risks": {"state": "repo"}`), `"mode": "greenfield"`, `"mode": "existing"`, 1), "topic risks"},
		{"a round out of order", edit(`{"n": 2,`, `{"n": 3,`), "round"},
		{"a fourth round", edit(`"answered": true}
  ],`, `"answered": true},
    {"n": 3, "file": "docs/onboarding/rounds/3.json", "ask": "1-0"},
    {"n": 4, "file": "docs/onboarding/rounds/4.json", "ask": "2-0"}
  ],`), "round"},
		{"bad grade result", edit(`"result": "pass"`, `"result": "ok"`), "grade"},
		{"bad history phase", edit(`{"phase": "interview", "commit": "a1b2c3d"}`, `{"phase": "start", "commit": "a1b2c3d"}`), "history"},
		{"trailing data", stateFixture() + ` {}`, "trailing"},
	} {
		if _, err := ParseState([]byte(c.doc)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// The phases in the order §6.3's table moves through them.
func TestPhases(t *testing.T) {
	want := []string{PhaseInterview, PhaseDrafted, PhaseApproved, PhaseV0, PhaseGraded, PhaseWrapped}
	if len(Phases) != len(want) {
		t.Fatalf("phases %v", Phases)
	}
	for i := range want {
		if Phases[i] != want[i] {
			t.Fatalf("phases %v", Phases)
		}
	}
}
