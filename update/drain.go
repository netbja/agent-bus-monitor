package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holderdrain"
)

// The drain after an update (quiet-update-drain spec
// docs/superpowers/specs/2026-11-30-quiet-update-drain-design.md): an
// install that restarted a project's dispatcher on the new build opens the
// drain ask (§4) with the binary it installed, auto.json keeps the record
// (§5.1), and the updater's tick runs holder drain --approved while the
// person's typed yes holds (§5), telling master what §8 says.

// DrainSkipped is holder drain's exit when agents were skipped
// (holderdrain.Skipped): the drain ran, and is tried again next tick.
const DrainSkipped = 3

// drainLeftAfter is how long after the yes the agents still on the old
// holder are told, then once a day (§5 step 3).
const drainLeftAfter = 24 * time.Hour

// drainFailTold is the failures in a row that wake master, once (§5 step 2).
const drainFailTold = 3

// DrainRecord is one pending drain, auto.json's drains[<project>] (§5.1).
// It is a convenience, never the gate: holder drain --approved checks the
// person's typed yes itself.
type DrainRecord struct {
	Ask     string           `json:"ask"`
	QID     string           `json:"qid"`
	Tag     string           `json:"tag"`
	Build   string           `json:"build"`
	Agents  []bus.DrainAgent `json:"agents,omitempty"` // on old builds when the ask was opened
	AskedAt time.Time        `json:"asked_at"`
	YesAt   time.Time        `json:"yes_at,omitempty"`
	Choice  string           `json:"choice,omitempty"`
	Fails   int              `json:"fails,omitempty"` // failures in a row
	// LastError is the last failed try's last line, carried by the reports.
	LastError string `json:"last_error,omitempty"`
	// Left are the agents the last try skipped, each with why; Moved every
	// agent moved so far.
	Left []string `json:"left,omitempty"`
	// Command is what moves those of Left that only the person's own yes
	// moves (unread background work, a lost conversation), "" when none is.
	Command string   `json:"command,omitempty"`
	Moved   []string `json:"moved,omitempty"`
	// What master was told: the failures (once), the unanswered ask (once),
	// the agents left (daily).
	ToldFails bool      `json:"told_fails,omitempty"`
	ToldWait  bool      `json:"told_wait,omitempty"`
	ToldLeft  time.Time `json:"told_left,omitempty"`
}

// openDrains is the end of an install (§4, §5 step 4): every record is void
// (a new binary, a new build: no earlier yes can pass the gate), then each
// project whose dispatcher this install restarted green gets the drain ask,
// when updates.drain is ask and it has a terminal on an older build. A
// project the install left on the old build gets none. A failed ask is
// said; the install stands.
func (d Deps) openDrains(ctx context.Context, st *AutoState, restarted []Service) {
	st.Drains = nil
	if d.OpenDrainAsk == nil || d.DrainSetting == nil || d.DrainSetting() != "ask" {
		return
	}
	var projects []string
	for _, s := range restarted {
		if s.Kind == "dispatch" && !slices.Contains(projects, s.Project) {
			projects = append(projects, s.Project)
		}
	}
	sort.Strings(projects)
	for _, p := range projects {
		rec, ok, err := d.OpenDrainAsk(ctx, p)
		if err != nil {
			fmt.Fprintf(d.Err, "agentbus update: the drain ask of %s could not be opened: %v (agentbus holder drain %s moves its agents by hand)\n", p, err, p)
			continue
		}
		if !ok {
			continue
		}
		rec.AskedAt = d.Now()
		if st.Drains == nil {
			st.Drains = map[string]DrainRecord{}
		}
		st.Drains[p] = rec
		d.say("project %s: the drain ask %s is open in busmon (%d agent(s) on an older holder)", p, rec.Ask, len(rec.Agents))
	}
}

// openDrainsAfter is openDrains for agentbus update, which keeps no
// auto.json of its own: read, changed, written, under the update's lock.
func (d Deps) openDrainsAfter(ctx context.Context, restarted []Service) {
	updates := d.updates()
	st := ReadAuto(updates)
	d.openDrains(ctx, &st, restarted)
	if err := WriteAuto(updates, st); err != nil {
		fmt.Fprintln(d.Err, "agentbus update: auto.json cannot be written: "+err.Error()+" (the drain ask is not followed)")
	}
}

// drainLabel is a skipped agent's reason as master reads it (§6): an
// unknown background state is never called busy.
func drainLabel(r holderdrain.Result) string {
	switch r.Kind {
	case holderdrain.KindBackgroundUnknown:
		if strings.HasSuffix(r.Reason, holderdrain.LostConversation) {
			return "background state unknown, and its conversation cannot be resumed"
		}
		return "background state unknown"
	case holderdrain.KindConversation:
		return "its conversation cannot be resumed"
	case holderdrain.KindBackground:
		return "background running (" + strings.TrimPrefix(r.Reason, "background work: ") + ")"
	}
	return r.Reason
}

// parseDrain reads holder drain --json's output (holder-drain-ux): the
// agents moved, those skipped with why, and the last line: the report's
// summary (a failure's with its row's reason), else the last line that is
// no report (a refusal, a timeout). command moves those left that only the
// person's own yes moves.
func parseDrain(out string) (moved, left []string, command, last string) {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		var rep holderdrain.Report
		if !strings.HasPrefix(l, "{") || json.Unmarshal([]byte(l), &rep) != nil {
			last = l
			continue
		}
		last, command = rep.Summary, rep.Command
		for _, r := range rep.Results {
			switch r.Outcome {
			case "moved":
				moved = append(moved, r.Agent)
			case "skipped":
				left = append(left, r.Agent+": "+drainLabel(r))
			case "failed":
				last = rep.Summary + ": " + r.Reason
			}
		}
	}
	return moved, left, command, last
}

// drainJob is a drain the tick runs, the record it was read from.
type drainJob struct {
	project string
	rec     DrainRecord
	code    int
	out     string
}

// DrainPass is agentbus update --drains, the updater's step at every tick
// with a pending record (§5): each record's answer is read (No drops it, a
// typed yes is kept as the record's choice), each approved drain runs as
// holder drain --approved, and its exit and the time decide what master
// hears. auto.json is read and written under the update lock, never held
// while a drain runs: a held lock skips the tick. A record a newer install
// replaced meanwhile is left as that install wrote it. Exit 0, or 1 when
// auto.json cannot be locked or written.
func DrainPass(ctx context.Context, d Deps) int {
	updates := d.updates()
	unlock, err := Lock(updates)
	if errors.Is(err, ErrLocked) {
		d.say("%s: the drains wait for the next tick", err.Error())
		return 0
	} else if err != nil {
		fmt.Fprintln(d.Err, "agentbus update --drains: "+err.Error())
		return 1
	}
	st := ReadAuto(updates)
	now := d.Now()
	var jobs []drainJob
	for _, p := range sortedDrains(st.Drains) {
		rec := st.Drains[p]
		if rec.Choice == "" {
			c, err := d.DrainChoice(ctx, p, rec.Ask, rec.QID)
			switch {
			case err != nil:
				fmt.Fprintf(d.Err, "agentbus update --drains: %s: the drain ask %s cannot be read: %v; tried again next tick\n", p, rec.Ask, err)
				continue
			case c == bus.DrainNo:
				delete(st.Drains, p)
				d.say("project %s: the person answered No: nothing is drained", p)
				continue
			case c == bus.DrainYes || c == bus.DrainYesUnknown:
				rec.Choice, rec.YesAt = c, now
			default:
				d.waitTold(ctx, p, &rec, now)
				st.Drains[p] = rec
				continue
			}
		}
		st.Drains[p] = rec
		jobs = append(jobs, drainJob{project: p, rec: rec})
	}
	werr := WriteAuto(updates, st)
	unlock()
	if werr != nil {
		fmt.Fprintln(d.Err, "agentbus update --drains: auto.json cannot be written: "+werr.Error())
		return 1
	}
	for i := range jobs {
		j := &jobs[i]
		// The gate reads the ask's record; an answered one is swept a week
		// after the answer, the yes holds until a newer install (Q2).
		if d.KeepDrainAsk != nil {
			if err := d.KeepDrainAsk(ctx, j.project, j.rec.Ask); err != nil {
				fmt.Fprintf(d.Err, "agentbus update --drains: %s: the drain ask %s cannot be kept: %v\n", j.project, j.rec.Ask, err)
			}
		}
		d.say("project %s: holder drain --approved %s: starting", j.project, j.rec.Ask)
		j.code, j.out = d.Drain(ctx, j.project, j.rec.Ask)
		d.say("project %s: holder drain: exit %d", j.project, j.code)
	}
	if len(jobs) == 0 {
		return 0
	}
	unlock, err = Lock(updates)
	if err != nil {
		fmt.Fprintln(d.Err, "agentbus update --drains: the drains' results are not recorded ("+err.Error()+"); the next tick runs them again")
		return 1
	}
	defer unlock()
	st = ReadAuto(updates)
	now = d.Now()
	for _, j := range jobs {
		rec, ok := st.Drains[j.project]
		if !ok || rec.Ask != j.rec.Ask {
			continue // a newer install replaced or dropped it
		}
		if d.drainDone(ctx, j, &rec, now) {
			delete(st.Drains, j.project)
			continue
		}
		st.Drains[j.project] = rec
	}
	if err := WriteAuto(updates, st); err != nil {
		fmt.Fprintln(d.Err, "agentbus update --drains: auto.json cannot be written: "+err.Error())
		return 1
	}
	return 0
}

func sortedDrains(m map[string]DrainRecord) []string {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// drainDone records a try's exit in rec and tells master; true when the
// drain is complete and the record goes.
func (d Deps) drainDone(ctx context.Context, j drainJob, rec *DrainRecord, now time.Time) bool {
	moved, left, command, last := parseDrain(j.out)
	for _, m := range moved {
		if !slices.Contains(rec.Moved, m) {
			rec.Moved = append(rec.Moved, m)
		}
	}
	switch j.code {
	case 0:
		d.drainTell(ctx, j.project, false, fmt.Sprintf("holder drain: %d agent(s) of %s moved to %s (build %s), the old holder removed: %s",
			len(rec.Moved), j.project, rec.Tag, rec.Build, orNone(rec.Moved)))
		return true
	case DrainSkipped:
		rec.Fails, rec.LastError = 0, ""
		if len(moved)+len(left) > 0 { // else it looked at nobody: another drain holds the lock
			rec.Left, rec.Command = left, command
		}
	default:
		rec.Fails++
		rec.LastError = last
		if rec.LastError == "" {
			rec.LastError = fmt.Sprintf("exit %d", j.code)
		}
		if rec.Fails >= drainFailTold && !rec.ToldFails {
			rec.ToldFails = true
			d.drainTell(ctx, j.project, true, fmt.Sprintf("holder drain: the drain of %s to %s failed %d times in a row: %s. The tries go on every 5 minutes while %s is installed; by hand: agentbus holder drain %s",
				j.project, rec.Tag, rec.Fails, rec.LastError, rec.Tag, j.project))
		}
	}
	if now.Sub(rec.YesAt) >= drainLeftAfter && (rec.ToldLeft.IsZero() || now.Sub(rec.ToldLeft) >= drainLeftAfter) {
		rec.ToldLeft = now
		d.drainTell(ctx, j.project, false, d.leftText(j.project, *rec))
	}
	return false
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// leftText is the report of the agents still on the old holder (§5 step 3,
// §6, §8): each with why, the manual command, the last error while failing.
func (d Deps) leftText(p string, rec DrainRecord) string {
	left := orNone(rec.Left)
	var b strings.Builder
	fmt.Fprintf(&b, "holder drain: %s, %s: agents still on an older holder since the person's yes (%s): %s.", p, rec.Tag, rec.YesAt.Format(time.RFC3339), left)
	if rec.Fails > 0 {
		fmt.Fprintf(&b, " The last %d tries failed: %s.", rec.Fails, rec.LastError)
	}
	fmt.Fprintf(&b, " The tries go on every 5 minutes. By hand: agentbus holder drain %s --ignore-background (it moves an agent whose background work runs too), or the second option at the next prompt.", p)
	if rec.Command != "" {
		fmt.Fprintf(&b, " For those that only the person's own yes moves (background work that cannot be read ends, a conversation that cannot be resumed starts anew): %s", rec.Command)
	}
	return b.String()
}

// waitTold tells master once of an ask unanswered past updates.max_wait
// (§5 step 1); the ask stays open.
func (d Deps) waitTold(ctx context.Context, p string, rec *DrainRecord, now time.Time) {
	if rec.ToldWait || d.MaxWait == nil {
		return
	}
	max := d.MaxWait()
	if max <= 0 || now.Sub(rec.AskedAt) <= max {
		return
	}
	rec.ToldWait = true
	builds := []string{}
	for _, a := range rec.Agents {
		if !slices.Contains(builds, a.Build) {
			builds = append(builds, a.Build)
		}
	}
	d.drainTell(ctx, p, false, fmt.Sprintf("holder drain: %s: the older holder %s still has %d agent(s); drain ask %s unanswered since %s (updates.max_wait %s): it stays open in busmon; by hand: agentbus holder drain %s",
		p, orNone(builds), len(rec.Agents), rec.Ask, rec.AskedAt.Format(time.RFC3339), max, p))
}

// drainTell sends one report from updater to p's escalation target; a
// failure is said, never retried.
func (d Deps) drainTell(ctx context.Context, p string, wake bool, text string) {
	if d.Notify == nil {
		return
	}
	if err := d.Notify(ctx, Notice{Kind: "drain", Wake: wake, Text: text, Projects: []string{p}}); err != nil {
		fmt.Fprintln(d.Err, "agentbus update --drains: master's notice could not be sent: "+err.Error())
	}
}
