package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
)

// board-plan-refinements §5.1: the diagnosis's causes, the first that
// holds, one sentence each; B6 (no gate, a stale accept, reassignment
// never offered when no expected reviewer is eligible) and a filter's
// visible/total.
func TestDiagnoseCauses(t *testing.T) {
	ago := func(d time.Duration) time.Time { return shellNow.Add(-d) }
	fresh := []diagReviewer{{Name: "foureyes"}, {Name: "reviewer-codex", Why: whyBusy}}
	review := func(id string, since time.Duration, rs ...diagReviewer) diagTask {
		return diagTask{ID: id, Name: id, Agent: "coder", Stage: dsReview, Since: ago(since), Progress: ago(5 * time.Minute), Reviewers: rs}
	}
	for _, c := range []struct {
		name  string
		scope diagScope
		want  string
	}{
		{"empty", diagScope{}, ""},
		{"1. a human dependency, over a blocker", diagScope{Tasks: []diagTask{
			{ID: "q", Name: "q", Agent: "coder", Stage: dsBlocked, Reason: "no key"},
			{ID: "ta", Name: "ta", Agent: "coder", Stage: dsReview, Need: &attnItem{Agent: "coder", Need: "ask", Jump: "!", Since: ago(10 * time.Minute)}},
		}}, "Waits on you · coder needs an answer · !"},
		{"1. the oldest item leads", diagScope{Tasks: []diagTask{
			{ID: "a", Stage: dsReview, Need: &attnItem{Agent: "coder", Need: "merge", Jump: "m", Since: ago(time.Minute)}},
			{ID: "b", Stage: dsProgress, Need: &attnItem{Agent: "coder2", Need: "wait", Jump: "t", Since: ago(time.Hour)}},
		}}, "Waits on you · coder2 needs you in its terminal · t"},
		{"2. a blocker", diagScope{Tasks: []diagTask{{ID: "q", Name: "quota-fix", Agent: "coder", Stage: dsBlocked, Reason: "no API key"},
			review("ta", time.Hour, fresh...)}}, "Blocked · quota-fix: no API key · w nudge coder"},
		{"2. a stall: no progress past the threshold, the agent's activity beside it (B6 stale accept)", diagScope{StallAfter: 8 * time.Hour, Tasks: []diagTask{
			{ID: "ta", Name: "ta", Agent: "coder", Stage: dsProgress, Progress: ago(9 * time.Hour), Activity: ago(20 * time.Minute)}}},
			"Stalled · ta no progress for 9h · last activity coder 20m ago · w nudge coder"},
		{"2. no stall: a gate opened 5 minutes ago is progress (P1)", diagScope{StallAfter: 8 * time.Hour, Tasks: []diagTask{review("ta", 20*time.Hour, fresh...)}},
			"Reviewing · 1 with foureyes, reviewer-codex, oldest 20h"},
		{"2. no stall: unknown progress", diagScope{StallAfter: time.Hour, Tasks: []diagTask{{ID: "ta", Name: "ta", Stage: dsProgress}}}, "Moving · 1 in progress · 0 ready"},
		{"2. no stall: the threshold off", diagScope{Tasks: []diagTask{{ID: "ta", Name: "ta", Stage: dsProgress, Progress: ago(99 * time.Hour)}}}, "Moving · 1 in progress · 0 ready"},
		{"3. no eligible reviewer: busy and unknown, no reassignment (B6)", diagScope{Tasks: []diagTask{
			review("ta", time.Hour, diagReviewer{"foureyes", whyBusy}, diagReviewer{"reviewer-codex", whyUnknown})}},
			"No eligible reviewer · ta waits for foureyes (busy), reviewer-codex (unknown) · w nudge foureyes"},
		{"3. awaiting approval", diagScope{Tasks: []diagTask{review("ta", time.Hour, diagReviewer{"foureyes", whyAwaiting})}},
			"No eligible reviewer · ta waits for foureyes (awaiting approval) · w nudge foureyes"},
		{"3. undispatched: the author is nudged (B6 no gate)", diagScope{Tasks: []diagTask{review("ta", time.Hour, diagReviewer{"foureyes", whyUndispatched})}},
			"No eligible reviewer · ta waits for foureyes (undispatched) · w nudge coder"},
		{"3. no reviewer at all", diagScope{Tasks: []diagTask{review("ta", time.Hour)}},
			"No eligible reviewer · ta: review asked, no reviewer dispatched · w nudge coder"},
		{"4. reviewing, the tasks behind it once each, across groups", diagScope{Tasks: []diagTask{review("ta", 3*time.Hour, fresh...),
			{ID: "x", Stage: dsWaiting, After: []string{"ta"}}, {ID: "y", Stage: dsWaiting, After: []string{"x"}},
			{ID: "z", Stage: dsReady, After: []string{"ta", "x"}}, {ID: "old", Stage: dsDone, After: []string{"ta"}}}},
			"Reviewing · 1 with foureyes, reviewer-codex, oldest 3h · 3 tasks wait behind it"},
		{"4. a cycle behind ends", diagScope{Tasks: []diagTask{review("ta", 3*time.Hour, fresh...),
			{ID: "c1", Stage: dsWaiting, After: []string{"ta", "c2"}}, {ID: "c2", Stage: dsWaiting, After: []string{"c1"}}}},
			"Reviewing · 1 with foureyes, reviewer-codex, oldest 3h · 2 tasks wait behind it"},
		{"4. next to land", diagScope{Tasks: []diagTask{{ID: "a", Stage: dsMerge}, {ID: "b", Stage: dsMerge}, {ID: "c", Stage: dsProgress}}}, "Next to land · 2"},
		{"4. moving", diagScope{Tasks: []diagTask{{ID: "a", Stage: dsProgress}, {ID: "b", Stage: dsProgress}, {ID: "c", Stage: dsReady}}}, "Moving · 2 in progress · 1 ready"},
		{"4. waiting only", diagScope{Tasks: []diagTask{{ID: "a", Stage: dsWaiting}, {ID: "b", Stage: dsDone}}}, "Waiting only"},
		{"4. done", diagScope{Tasks: []diagTask{{ID: "a", Stage: dsDone}}}, "Done"},
		{"the scope named when not the project", diagScope{Name: "v0.37", Tasks: []diagTask{{ID: "a", Stage: dsDone}}}, "v0.37 · Done"},
		{"a filter: visible/total, the sentence kept", diagScope{Filtered: true, Tasks: []diagTask{review("ta", 3*time.Hour, fresh...),
			func() diagTask { t := review("tb", time.Hour, fresh...); t.Hidden = true; return t }()}},
			"Reviewing · 1/2 with foureyes, reviewer-codex, oldest 3h"},
	} {
		if got := diagText(diagnose(c.scope, shellNow)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// The diagnosis's fields (§5.1): the cause's tasks, its agent, its action
// and its impact, not only the sentence.
func TestDiagnoseFields(t *testing.T) {
	d := diagnose(diagScope{StallAfter: time.Hour, Tasks: []diagTask{
		{ID: "ta", Name: "ta", Agent: "coder", Stage: dsReview, Progress: shellNow.Add(-2 * time.Hour)},
		{ID: "x", Stage: dsWaiting, After: []string{"ta"}}}}, shellNow)
	if d.Cause != "Stalled" || d.Agent != "coder" || d.Action != "w nudge coder" || len(d.IDs) != 1 || d.IDs[0] != "ta" || d.Oldest != 2*time.Hour || d.Impact != 1 {
		t.Errorf("%+v", d)
	}
}

// A queued merge is never a stall: it waits on CI or the person, and
// nudging its agent would not move it.
func TestDiagnoseMergeIsNoStall(t *testing.T) {
	d := diagnose(diagScope{StallAfter: time.Hour, Tasks: []diagTask{{ID: "a", Stage: dsMerge, Agent: "coder", Progress: shellNow.Add(-9 * time.Hour)}}}, shellNow)
	if got := diagText(d); got != "Next to land · 1" {
		t.Errorf("%q", got)
	}
}

// board.stall_after (§5.1 cause 2): 8 hours by default, read by busmon
// from config.toml, 0 off, on the settings page, applied at once.
func TestStallAfterSetting(t *testing.T) {
	if got := loadBusmonSettings(settingsDir(t, "", "", nil), settingsFlags{}); got.StallAfter != 8*time.Hour {
		t.Fatalf("default: %v", got.StallAfter)
	}
	if got := loadBusmonSettings(settingsDir(t, "[board]\nstall_after = \"0\"\n", "", nil), settingsFlags{}); got.StallAfter != 0 {
		t.Fatalf("0 off: %v", got.StallAfter)
	}
	k, ok := config.Lookup("board.stall_after")
	if !ok || k.Kind != config.Duration || !strings.Contains(k.ReadBy, "busmon") || settingLabels[k.Name] == "" || settingHelps[k.Name] == "" {
		t.Fatalf("registry or page: %+v", k)
	}
	m := &Model{cfg: shellConfig{getenv: settingsDir(t, "[board]\nstall_after = \"3h\"\n", "", nil)}}
	if w := m.applySettings("board.stall_after"); w != "applied and saved" || m.cfg.settings.StallAfter != 3*time.Hour {
		t.Fatalf("applied: %q %v", w, m.cfg.settings.StallAfter)
	}
}
