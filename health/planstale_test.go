package health

import (
	"strings"
	"testing"
	"time"
)

var staleNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// staleIn is plan v0.34, loaded 10 days ago, two tasks open, no draft, no
// release tag: no case holds.
func staleIn() PlanStaleInput {
	return PlanStaleInput{Planned: true, Plan: "v0.34", LoadedAt: staleNow.Add(-10 * 24 * time.Hour), Now: staleNow,
		After: 24 * time.Hour, Open: 2, Tags: []ReleaseTag{{Name: "v0.33.0", At: staleNow.Add(-12 * 24 * time.Hour)}}}
}

// plan-stale (plan-lifecycle §A5): a warning in exactly two cases, a plan
// with no open task past plan.stale_after and a release tag that closes the
// loaded plan with no draft past it; a draft silences both; never a fail.
func TestEvaluatePlanStale(t *testing.T) {
	cases := []struct {
		name   string
		change func(*PlanStaleInput)
		status Status
		want   []string
	}{
		{"open tasks", func(*PlanStaleInput) {}, OK, []string{"plan v0.34: 2 open tasks"}},
		{"no plan", func(in *PlanStaleInput) { in.Planned = false }, OK, []string{"no plan loaded"}},
		{"a read failed", func(in *PlanStaleInput) { in.ReadErr = "the board unavailable" }, Unknown, []string{"the board unavailable"}},
		{"no open task past the setting", func(in *PlanStaleInput) {
			in.Open, in.LastDone = 0, staleNow.Add(-25*time.Hour)
		}, Warn, []string{"plan-stale: plan v0.34 has had no open task for 25h, and no draft of the next plan is recorded"}},
		{"one open task, the last done long ago", func(in *PlanStaleInput) {
			in.Open, in.LastDone = 1, staleNow.Add(-5*24*time.Hour)
		}, OK, []string{"plan v0.34: 1 open task"}},
		{"no open task, not yet the setting", func(in *PlanStaleInput) {
			in.Open, in.LastDone = 0, staleNow.Add(-23*time.Hour)
		}, OK, []string{"plan v0.34: no open task for 23h, no draft yet (plan.stale_after 24h)"}},
		// The last done older than the load: the episode starts at the load.
		{"no open task, loaded under the setting", func(in *PlanStaleInput) {
			in.Open, in.LoadedAt, in.LastDone = 0, staleNow.Add(-2*time.Hour), staleNow.Add(-40*time.Hour)
		}, OK, []string{"no open task for 2h"}},
		{"no open task, a draft recorded", func(in *PlanStaleInput) {
			in.Open, in.LastDone, in.Draft = 0, staleNow.Add(-72*time.Hour), true
		}, OK, []string{"a draft of the next plan is recorded"}},
		{"a release closes the plan, past the setting", func(in *PlanStaleInput) {
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-3 * 24 * time.Hour)})
		}, Warn, []string{"plan-stale: release v0.34.0 closed plan v0.34 3d ago, and no draft of the next plan is recorded"}},
		{"a release closes the plan, under the setting", func(in *PlanStaleInput) {
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-time.Hour)})
		}, OK, []string{"plan v0.34: 2 open tasks"}},
		{"a release closes the plan, a draft recorded", func(in *PlanStaleInput) {
			in.Draft = true
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-3 * 24 * time.Hour)})
		}, OK, []string{"a draft of the next plan is recorded"}},
		// A tag older than the load closed an earlier load of the same name.
		{"a release before the load", func(in *PlanStaleInput) {
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.0", At: in.LoadedAt.Add(-time.Hour)})
		}, OK, []string{"2 open tasks"}},
		{"a patch release closes nothing", func(in *PlanStaleInput) {
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.1", At: staleNow.Add(-3 * 24 * time.Hour)})
		}, OK, []string{"2 open tasks"}},
		{"another plan's release", func(in *PlanStaleInput) {
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.35.0", At: staleNow.Add(-3 * 24 * time.Hour)})
		}, OK, []string{"2 open tasks"}},
		{"both cases", func(in *PlanStaleInput) {
			in.Open, in.LastDone = 0, staleNow.Add(-4*24*time.Hour)
			in.Tags = append(in.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-3 * 24 * time.Hour)})
		}, Warn, []string{"no open task for 4d", "; release v0.34.0 closed plan v0.34 3d ago"}},
		// The tags unread: the release case cannot be judged, so never ok.
		{"tags unread", func(in *PlanStaleInput) { in.TagsErr = "git for-each-ref failed" }, Unknown, []string{"release tags unread: git for-each-ref failed"}},
		{"tags unread, no open task", func(in *PlanStaleInput) {
			in.TagsErr, in.Open, in.LastDone = "git failed", 0, staleNow.Add(-30*time.Hour)
		}, Warn, []string{"no open task for 30h"}},
		{"tags unread, a draft recorded", func(in *PlanStaleInput) { in.TagsErr, in.Draft = "git failed", true }, OK, []string{"a draft"}},
	}
	for _, c := range cases {
		in := staleIn()
		c.change(&in)
		out := EvaluatePlanStale(in)
		if out.Status != c.status {
			t.Errorf("%s: status %s, want %s (%q)", c.name, out.Status, c.status, out.Detail)
		}
		for _, w := range c.want {
			if !strings.Contains(out.Detail, w) {
				t.Errorf("%s: detail %q, want %q", c.name, out.Detail, w)
			}
		}
	}
}

// One wake to master per episode, its fixed line: the episode is the cases
// that hold and what they hold for (the plan's load, the tag), never the
// durations, so a later pass of the same episode sends nothing new.
func TestPlanStaleWakes(t *testing.T) {
	in := staleIn()
	if w := PlanStaleWakes(in, "master"); len(w) != 0 {
		t.Fatalf("no case, a wake: %+v", w)
	}
	in.Open, in.LastDone = 0, staleNow.Add(-25*time.Hour)
	w := PlanStaleWakes(in, "master")
	if len(w) != 1 || w[0].Target != "master" || w[0].Mark != "plan-stale" || w[0].Episode == "" ||
		w[0].Text != "plan v0.34 has no open task: ask the drafter for the next plan" {
		t.Fatalf("%+v", w)
	}
	later := in
	later.Now = later.Now.Add(6 * time.Hour)
	if again := PlanStaleWakes(later, "master"); len(again) != 1 || again[0].Episode != w[0].Episode {
		t.Fatalf("the same episode later: %+v", again)
	}
	reloaded := in
	reloaded.LoadedAt = reloaded.LoadedAt.Add(time.Hour)
	if other := PlanStaleWakes(reloaded, "master"); len(other) != 1 || other[0].Episode == w[0].Episode {
		t.Fatalf("a new load is a new episode: %+v", other)
	}
	both := in
	both.Tags = append(both.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-3 * 24 * time.Hour)})
	b := PlanStaleWakes(both, "master")
	if len(b) != 1 || b[0].Episode == w[0].Episode ||
		b[0].Text != "plan v0.34 has no open task: ask the drafter for the next plan; release v0.34.0 closed plan v0.34 with no next draft: ask the drafter for the next plan" {
		t.Fatalf("both: %+v", b)
	}
	rel := staleIn() // the release case alone: its episode is the tag and the load
	rel.Tags = append(rel.Tags, ReleaseTag{Name: "v0.34.0", At: staleNow.Add(-3 * 24 * time.Hour)})
	r := PlanStaleWakes(rel, "master")
	if len(r) != 1 || r[0].Text != "release v0.34.0 closed plan v0.34 with no next draft: ask the drafter for the next plan" {
		t.Fatalf("release: %+v", r)
	}
	rel.LoadedAt = rel.LoadedAt.Add(time.Hour)
	if again := PlanStaleWakes(rel, "master"); len(again) != 1 || again[0].Episode == r[0].Episode {
		t.Fatalf("a new load, the same release episode: %+v", again)
	}
	failed := in
	failed.ReadErr = "the board unavailable"
	if w := PlanStaleWakes(failed, "master"); len(w) != 0 {
		t.Fatalf("a failed read, a wake: %+v", w)
	}
	in.Draft = true
	if w := PlanStaleWakes(in, "master"); len(w) != 0 {
		t.Fatalf("a draft recorded, a wake: %+v", w)
	}
	in.Draft, in.Planned = false, false
	if w := PlanStaleWakes(in, "master"); len(w) != 0 {
		t.Fatalf("no plan, a wake: %+v", w)
	}
}

// The plan a release tag closes (busmon's Releases rule): vX.Y.0 closes
// vX.Y; a patch, a pre-release or a name of another shape closes none.
func TestPlanOfTag(t *testing.T) {
	for tag, want := range map[string]string{"v0.34.0": "v0.34", "v1.2.0": "v1.2", "v0.34.1": "", "v0.34.0-rc1": "", "v0.34": "", "0.34.0": "", "x": "", "": ""} {
		got, ok := PlanOfTag(tag)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", tag, got, ok, want)
		}
	}
}

// git for-each-ref's "<name>\t<unix>" lines: a line of another shape is
// skipped, never a tag at time 0.
func TestParseReleaseTags(t *testing.T) {
	got := ParseReleaseTags("v0.34.0\t1795800000\nv0.33.1\t1795700000\nbad line\nv0.1.0\tnotatime\n\t1795800000\n\n")
	if len(got) != 2 || got[0] != (ReleaseTag{Name: "v0.34.0", At: time.Unix(1795800000, 0)}) ||
		got[1] != (ReleaseTag{Name: "v0.33.1", At: time.Unix(1795700000, 0)}) {
		t.Fatalf("%+v", got)
	}
}

// plan-drift is gone from the catalogue and named once as replaced.
func TestPlanDriftRetired(t *testing.T) {
	if _, ok := ByID("plan-drift"); ok {
		t.Fatal("plan-drift still in the catalogue")
	}
	if d, ok := ByID("plan-stale"); !ok || d.Handler != "master" || len(d.Person) != 0 {
		t.Fatalf("plan-stale: %+v %v", d, ok)
	}
	if got := RetiredLine("plan-drift"); got != "plan-drift: replaced by plan-stale" {
		t.Fatalf("%q", got)
	}
	if got := RetiredLine("plan-stale"); got != "" {
		t.Fatalf("a live check named retired: %q", got)
	}
}

// The plan's stale label follows plan-stale's record: warn and measured
// lately is stale; ok, unknown, a fail, no record, or a warn not measured
// for long is not.
func TestPlanStaleLabel(t *testing.T) {
	now := staleNow.UnixMilli()
	rec := func(st Status, observed time.Duration) map[string]Record {
		return map[string]Record{"plan-stale": {ID: "plan-stale", Status: st, Since: now - time.Hour.Milliseconds(), ObservedAt: now - observed.Milliseconds()}}
	}
	if !PlanStale(rec(Warn, time.Minute), now) {
		t.Fatal("a fresh warn is not stale")
	}
	for name, recs := range map[string]map[string]Record{
		"ok": rec(OK, time.Minute), "unknown": rec(Unknown, time.Minute), "fail": rec(Fail, time.Minute),
		"no record": {}, "nil": nil, "a warn not measured for a day": rec(Warn, 24*time.Hour),
		"another check's warn": {"disk": {ID: "disk", Status: Warn, ObservedAt: now}},
	} {
		if PlanStale(recs, now) {
			t.Errorf("%s: stale", name)
		}
	}
}
