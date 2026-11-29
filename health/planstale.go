package health

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// plan-stale (spec docs/superpowers/specs/2026-11-27-plan-lifecycle-design.md
// §A5, the person's answer to Q3): the safety net that replaced plan-drift
// and the plan's 7-day "stale" label. A warning, never a fail, in exactly
// two cases, both silenced by a draft of the next plan: a plan loaded with
// no open task past plan.stale_after, and a release tag vX.Y.0 that closes
// the loaded plan with no draft past it. It wakes master once per episode.

// ReleaseTag is one tag of the checkout and its creation time.
type ReleaseTag struct {
	Name string
	At   time.Time
}

// ParseReleaseTags reads `git for-each-ref --format=%(refname:short)%09%(creatordate:unix)`
// output; a line of another shape is skipped.
func ParseReleaseTags(out string) []ReleaseTag {
	var tags []ReleaseTag
	for _, l := range strings.Split(out, "\n") {
		name, unix, ok := strings.Cut(strings.TrimSpace(l), "\t")
		if !ok { // TrimSpace leaves no leading tab: a name is never empty here
			continue
		}
		sec, err := strconv.ParseInt(unix, 10, 64)
		if err != nil {
			continue
		}
		tags = append(tags, ReleaseTag{Name: name, At: time.Unix(sec, 0)})
	}
	return tags
}

// PlanOfTag is the plan a release tag closes: v0.34.0 closes v0.34; a patch
// or a pre-release closes none.
func PlanOfTag(tag string) (string, bool) {
	minor, rest, ok := strings.Cut(strings.TrimPrefix(tag, "v"), ".")
	if !ok || !strings.HasPrefix(tag, "v") {
		return "", false
	}
	mid, patch, ok := strings.Cut(rest, ".")
	if !ok || patch != "0" {
		return "", false
	}
	return "v" + minor + "." + mid, true
}

// PlanStaleInput is one read: the loaded plan (its name and load, Redis
// time), how many of its tasks are not done (a task whose state is unknown
// counts as open) and the newest done, whether a draft of the next plan is
// recorded, the checkout's tags, and the setting.
type PlanStaleInput struct {
	Planned  bool
	Plan     string
	LoadedAt time.Time
	Now      time.Time
	After    time.Duration // plan.stale_after
	Open     int
	LastDone time.Time
	Draft    bool
	Tags     []ReleaseTag
	TagsErr  string // the tags could not be read: the release case is not judged
	ReadErr  string // the plan, its tasks or the draft could not be read
}

// staleCase is one case that holds: its detail, its wake line, and its
// episode key (what it holds for, never how long).
type staleCase struct{ detail, wake, key string }

func planStale(in PlanStaleInput) []staleCase {
	var out []staleCase
	if in.Open == 0 {
		since := in.LoadedAt
		if in.LastDone.After(since) {
			since = in.LastDone
		}
		if d := in.Now.Sub(since); d > in.After {
			out = append(out, staleCase{
				detail: fmt.Sprintf("plan %s has had no open task for %s, and no draft of the next plan is recorded", in.Plan, staleAge(d)),
				wake:   fmt.Sprintf("plan %s has no open task: ask the drafter for the next plan", in.Plan),
				key:    fmt.Sprintf("open:%s@%d", in.Plan, in.LoadedAt.UnixMilli())})
		}
	}
	for _, t := range in.Tags { // one tag at most closes the plan: vX.Y.0
		name, ok := PlanOfTag(t.Name)
		if !ok || name != in.Plan || !t.At.After(in.LoadedAt) {
			continue
		}
		if d := in.Now.Sub(t.At); d > in.After {
			out = append(out, staleCase{
				detail: fmt.Sprintf("release %s closed plan %s %s ago, and no draft of the next plan is recorded", t.Name, in.Plan, staleAge(d)),
				wake:   fmt.Sprintf("release %s closed plan %s with no next draft: ask the drafter for the next plan", t.Name, in.Plan),
				key:    fmt.Sprintf("release:%s@%d", t.Name, in.LoadedAt.UnixMilli())})
		}
	}
	return out
}

// staleAge is a duration as the detail says it: hours under two days, days
// after.
func staleAge(d time.Duration) string {
	if d < 48*time.Hour {
		return textfmt.RunDuration(d.Truncate(time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// EvaluatePlanStale is the check plan-stale.
func EvaluatePlanStale(in PlanStaleInput) Outcome {
	switch {
	case in.ReadErr != "":
		return Outcome{Status: Unknown, Detail: in.ReadErr}
	case !in.Planned:
		return Outcome{Status: OK, Detail: "no plan loaded"}
	case in.Draft:
		return Outcome{Status: OK, Detail: fmt.Sprintf("plan %s: a draft of the next plan is recorded", in.Plan)}
	}
	if cases := planStale(in); len(cases) > 0 {
		lines := make([]string, len(cases))
		for i, c := range cases {
			lines[i] = c.detail
		}
		return Outcome{Status: Warn, Detail: "plan-stale: " + strings.Join(lines, "; ")}
	}
	if in.TagsErr != "" {
		return Outcome{Status: Unknown, Detail: "release tags unread: " + in.TagsErr}
	}
	if in.Open > 0 {
		return Outcome{Status: OK, Detail: fmt.Sprintf("plan %s: %s", in.Plan, textfmt.Count(in.Open, "open task"))}
	}
	since := in.LoadedAt
	if in.LastDone.After(since) {
		since = in.LastDone
	}
	return Outcome{Status: OK, Detail: fmt.Sprintf("plan %s: no open task for %s, no draft yet (plan.stale_after %s)",
		in.Plan, staleAge(in.Now.Sub(since)), textfmt.RunDuration(in.After))}
}

// PlanStaleWakes is master's wake (a fixed line per case, as plan-drift's
// was): once per episode, the episode being the cases that hold.
func PlanStaleWakes(in PlanStaleInput, master string) []StallWake {
	if in.ReadErr != "" || !in.Planned || in.Draft {
		return nil
	}
	cases := planStale(in)
	if len(cases) == 0 {
		return nil
	}
	keys, lines := make([]string, len(cases)), make([]string, len(cases))
	for i, c := range cases {
		keys[i], lines[i] = c.key, c.wake
	}
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return []StallWake{{Mark: "plan-stale", Episode: hex.EncodeToString(sum[:8]), Target: master, Text: strings.Join(lines, "; ")}}
}

// PlanStale is whether the dispatcher's plan-stale record reads warn at
// nowMs (its effective status: a record not measured lately is unknown,
// never stale). It is the one rule behind the plan's "stale" label (plan
// show, busmon's header and Plan tab), so the label and the check never
// disagree (plan-lifecycle §A5: plan-stale replaced the 7-day label).
func PlanStale(records map[string]Record, nowMs int64) bool {
	d, _ := ByID("plan-stale")
	rec, ok := records[d.ID]
	return ok && EffectiveStatus(rec, nowMs, d.Interval) == Warn
}
