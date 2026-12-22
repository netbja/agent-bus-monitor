package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// recHost records every Start's spec on a fake host.
type recHost struct {
	*fake.Host
	specs   []termhost.Spec
	looks   int
	before  func(termhost.Spec) // at each start, before the holder judges it
	err     error               // what each start answers instead
	lookErr error               // what each look answers instead
}

func (h *recHost) Start(ctx context.Context, s termhost.Spec) (termhost.Term, error) {
	h.specs = append(h.specs, s)
	if h.before != nil {
		h.before(s)
	}
	if h.err != nil {
		return termhost.Term{}, h.err
	}
	return h.Host.Start(ctx, s)
}

func (h *recHost) Look(ctx context.Context) (termhost.Look, error) {
	h.looks++
	if h.lookErr != nil {
		return termhost.Look{}, h.lookErr
	}
	return h.Host.Look(ctx)
}

// teamFixture: coder on claude (fallback claude-alt), reviewer-codex on
// codex, master; a template with busmon then the three agent tabs.
func teamFixture(t *testing.T) (*rolecfg.Manifest, upTemplate) {
	t.Helper()
	m, path := cmdtest.TeamManifest(t)
	launch := func(role string) string {
		return "env ROLES_TOML=" + path + " /x/scripts/agent-launch " + role + " demo"
	}
	tpl := upTemplate{Name: "demo", Tabs: []upTab{
		{Name: "busmon", Command: "/x/busmon --project demo"},
		{Name: "master", Command: launch("master")},
		{Name: "coder", Command: launch("coder")},
		{Name: "reviewer-codex", Command: launch("reviewer-codex")},
	}}
	return m, tpl
}

func openFixture(t *testing.T, h *recHost, resumes map[string]bus.ResumeRecord) (string, []string) {
	t.Helper()
	m, tpl := teamFixture(t)
	var out bytes.Buffer
	var notices []string
	if _, err := openTeam(context.Background(), h, m, "demo", tpl.Tabs, resumes, nil, func(s string) { notices = append(notices, s) }, nil, false, &out); err != nil {
		t.Fatal(err)
	}
	return out.String(), notices
}

// started is the roles started, in order.
func (h *recHost) started() []string {
	out := make([]string, len(h.specs))
	for i, s := range h.specs {
		out[i] = s.Name
	}
	return out
}

// startIndex is role's place among the starts, -1 when never started.
func startIndex(h *recHost, role string) int {
	for i, s := range h.specs {
		if s.Name == role {
			return i
		}
	}
	return -1
}

func specOf(h *recHost, role string) (termhost.Spec, bool) {
	for _, s := range h.specs {
		if s.Name == role {
			return s, true
		}
	}
	return termhost.Spec{}, false
}

// herdr exit §4.7: up starts each agent tab's role on the holder (busmon is
// the person's own window), resuming a recorded session through Start's
// resume_session only, and starts nothing a second time.
func TestOpenTeam(t *testing.T) {
	h := &recHost{Host: fake.New()}
	out, notices := openFixture(t, h, map[string]bus.ResumeRecord{"coder": {Session: "5f2b1c3d-aa"}})
	if len(h.specs) != 3 || len(notices) != 0 {
		t.Fatalf("specs %+v, notices %q", h.specs, notices)
	}
	if s, _ := specOf(h, "coder"); s.ResumeSession != "5f2b1c3d-aa" || s.Profile != "" || s.Project != "demo" {
		t.Fatalf("coder %+v", s)
	}
	if s, _ := specOf(h, "master"); s.ResumeSession != "" {
		t.Fatalf("master %+v: no record, fresh", s)
	}
	if !strings.Contains(out, "coder: started, resuming session 5f2b1c3d-aa") || !strings.Contains(out, "busmon --project demo") {
		t.Fatalf("out %q", out)
	}
	m, tpl := teamFixture(t)
	var again bytes.Buffer
	if _, err := openTeam(context.Background(), h, m, "demo", tpl.Tabs, nil, nil, func(string) {}, nil, false, &again); err != nil {
		t.Fatal(err)
	}
	if len(h.specs) != 3 || !strings.Contains(again.String(), "coder: running") {
		t.Fatalf("a second up started %+v: %q", h.specs, again.String())
	}
}

// §4.7's record conditions, checked before Start: an invalid session, a
// profile outside the role's own and its fallbacks, a session of another
// client: up starts fresh and tells the person; a fallback resumes on it.
func TestOpenTeamRecordConditions(t *testing.T) {
	for _, c := range []struct {
		name    string
		role    string
		rec     bus.ResumeRecord
		session string
		profile string
		notice  string
	}{
		{"an injected session", "coder", bus.ResumeRecord{Session: "5f2b1c3d-aa;rm"}, "", "", "coder: its resume record is not used"},
		{"a profile outside the set", "reviewer-codex", bus.ResumeRecord{Session: "5f2b1c3d-aa", Profile: "claude-opus"}, "", "", "claude-opus is neither"},
		{"a fallback resumes on it", "coder", bus.ResumeRecord{Session: "5f2b1c3d-aa", Profile: "claude-alt"}, "5f2b1c3d-aa", "claude-alt", ""},
		{"a client without a verified resume", "reviewer-codex", bus.ResumeRecord{Session: "5f2b1c3d-aa"}, "", "", "has no verified resume"},
		// resume-record-profile (2026-11-16): master swapped with --force to a
		// profile outside its set (claude-sonnet-edits in the field); its own
		// SessionStart hook recorded it, and up refused the record, so master
		// lost its context. Same client: the session resumes, on master's own
		// profile, never the recorded one (the record is a broker key).
		{"our own forced swap, same client", "master", bus.ResumeRecord{Session: "4fa9d0ff-21", Profile: "claude-opus"}, "4fa9d0ff-21", "", "master: its recorded profile claude-opus is neither master's own nor one of its fallback_profiles: session 4fa9d0ff-21 resumes on its own profile claude"},
		{"a profile roles.toml lacks", "master", bus.ResumeRecord{Session: "4fa9d0ff-21", Profile: "gone"}, "", "", "master: its resume record is not used"},
		{"a forced swap with a bad session", "master", bus.ResumeRecord{Session: "4fa9d0ff-21;rm", Profile: "claude-opus"}, "", "", "master: its resume record is not used (its session id is not valid)"},
	} {
		h := &recHost{Host: fake.New()}
		_, notices := openFixture(t, h, map[string]bus.ResumeRecord{c.role: c.rec})
		s, ok := specOf(h, c.role)
		if !ok || s.ResumeSession != c.session || s.Profile != c.profile {
			t.Errorf("%s: started %+v", c.name, s)
		}
		if got := strings.Join(notices, "\n"); c.notice == "" && got != "" || c.notice != "" && !strings.Contains(got, c.notice) {
			t.Errorf("%s: notices %q", c.name, got)
		}
		if got := strings.Join(notices, "\n"); c.session == "" && strings.Contains(got, "resumes on") {
			t.Errorf("%s: a record not used is said to resume: %q", c.name, got)
		}
	}
}

// openRun is one openTeam of the fixture's team: its output, its terminals
// and its error.
func openRun(t *testing.T, h *recHost, intent func(string) (bus.SwapIntent, bool, error), dry bool) (string, map[string]string, error) {
	t.Helper()
	m, tpl := teamFixture(t)
	var out bytes.Buffer
	ids, err := openTeam(context.Background(), h, m, "demo", tpl.Tabs, nil, intent, func(string) {}, func(error) string { return "the way out\n" }, dry, &out)
	return out.String(), ids, err
}

// A role another operation holds is left to that operation. One whose intent
// cannot be read is not started either: a second client could start beside
// that operation's (security N3); it is said, and up fails.
func TestOpenTeamSkipsAHeldOrUnreadIntent(t *testing.T) {
	h := &recHost{Host: fake.New()}
	intent := func(role string) (bus.SwapIntent, bool, error) {
		switch role {
		case "master":
			return bus.SwapIntent{Kind: bus.SwapKindSelfRepair, Nonce: "n1"}, true, nil
		case "coder":
			return bus.SwapIntent{}, false, errors.New("connection refused")
		}
		return bus.SwapIntent{}, false, nil
	}
	for _, dry := range []bool{true, false} {
		out, _, err := openRun(t, h, intent, dry)
		if err == nil || !strings.Contains(err.Error(), "coder: ") {
			t.Fatalf("dry %v: up did not fail for coder: %v", dry, err)
		}
		if !strings.Contains(out, "master: skipped (self-repair in progress)") || !strings.Contains(out, "coder: not started: its intent cannot be read (connection refused)") {
			t.Fatalf("dry %v: %q", dry, out)
		}
	}
	if got := strings.Join(h.started(), ","); got != "reviewer-codex" {
		t.Fatalf("started %s", got)
	}
	for kind, word := range map[string]string{"": "swap", bus.SwapKindPop: "pop"} {
		out, _, _ := openRun(t, &recHost{Host: fake.New()}, func(string) (bus.SwapIntent, bool, error) { return bus.SwapIntent{Kind: kind}, true, nil }, false)
		if !strings.Contains(out, "coder: skipped ("+word+" in progress)") {
			t.Errorf("kind %q: %q", kind, out)
		}
	}
}

// dev-review D.6: with one holder silent (a keyless socket too, security N1)
// up starts no role, says so for each, and says once how to end that holder.
// A role known live on another holder still reads as running.
func TestOpenTeamWithASilentHolder(t *testing.T) {
	h := &recHost{Host: fake.New()}
	if _, err := h.Host.Start(context.Background(), termhost.Spec{Project: "demo", Name: "master"}); err != nil {
		t.Fatal(err)
	}
	h.SetSilent(termhost.SilentHolder{Socket: "/run/agentbus/demo/h-0123.sock", Why: "no answer within 3s"})
	for _, dry := range []bool{true, false} {
		out, ids, err := openRun(t, h, nil, dry)
		if !errors.Is(err, termhost.ErrHoldersUnknown) || len(h.specs) != 0 {
			t.Fatalf("dry %v: %v, started %v", dry, err, h.started())
		}
		if ids["master"] != "fake-1" || len(ids) != 1 || !strings.Contains(out, "master: running (fake-1)") ||
			!strings.Contains(out, "coder: not started: a holder gives no answer, so whether it runs is unknown") ||
			!strings.Contains(out, "reviewer-codex: not started: a holder") || strings.Count(out, "the way out") != 1 ||
			!strings.Contains(out, "busmon: run it in your own terminal") {
			t.Fatalf("dry %v: %v %q", dry, ids, out)
		}
	}
	h = &recHost{Host: fake.New(), lookErr: errors.New("permission denied")}
	if _, _, err := openRun(t, h, nil, false); err == nil || !strings.Contains(err.Error(), "permission denied") || len(h.specs) != 0 {
		t.Fatalf("a look that fails: %v, started %v", err, h.started())
	}
}

// A role another starter began between up's look and its start reads as
// running: the holder refused the second one, and nothing failed.
func TestOpenTeamStartRefusedAsRunning(t *testing.T) {
	h := &recHost{Host: fake.New()}
	h.before = func(s termhost.Spec) {
		if !s.Sole {
			t.Errorf("%s started without sole", s.Name)
		}
		if s.Name == "coder" {
			_, _ = h.Host.Start(context.Background(), termhost.Spec{Project: "demo", Name: "coder"})
		}
	}
	out, ids, err := openRun(t, h, nil, false)
	if err != nil || !strings.Contains(out, "coder: running (fake-2)") || ids["coder"] != "fake-2" || strings.Contains(out, "coder: started") {
		t.Fatalf("%v %v %q", err, ids, out)
	}
}
