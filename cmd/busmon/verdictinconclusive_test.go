package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// roleOf is the role of the first segment of lines holding text.
func roleOf(lines []Line, text string) (Role, bool) {
	for _, l := range lines {
		for _, s := range l {
			if strings.Contains(s.Text, text) {
				return s.Role, true
			}
		}
	}
	return 0, false
}

// verdict-inconclusive §5: an inconclusive verdict is not the person's to act
// on: the recap row and the signal card show INCONCLUSIVE in the muted role,
// where an approve or a reject keeps its role.
func TestVerdictInconclusiveIsMuted(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	vs := []bus.Verdict{
		{ID: "1799999996000-0", Subject: "pr:7", Author: "coder", Reviewer: "foureyes", Decision: "reject", Message: "a finding", TS: 1_799_999_996_000},
		{ID: "1799999997000-0", Subject: "pr:7", Author: "coder", Reviewer: "reviewer-codex", Decision: "inconclusive", Message: "bus-refused", TS: 1_799_999_997_000},
	}
	rm := buildRecap(recapInput{Now: now, Since: now.Add(-time.Hour), Human: "charlie", Verdicts: vs, Errors: map[string]error{}})
	lines, _ := recapBody(rm.Rows, -1, 120)
	if r, ok := roleOf(lines, "INCONCLUSIVE"); !ok || r != RoleMuted {
		t.Fatalf("the recap row: %v %v", r, ok)
	}
	if r, ok := roleOf(lines, "REJECT"); !ok || r != RoleText {
		t.Fatalf("a reject's recap row: %v %v", r, ok)
	}
	for _, c := range []struct {
		id   string
		word string
		role Role
	}{{"1799999997000-0", "INCONCLUSIVE", RoleMuted}, {"1799999996000-0", "REJECT", RoleAttention}} {
		m := fixtureShell(t, 140, 40)
		p := &page{recap: rm, sel: -1}
		for i, r := range rm.Rows {
			if r.Key == "verdict:"+c.id {
				p.sel = i
			}
		}
		if p.sel < 0 {
			t.Fatalf("no row for %s: %+v", c.id, rm.Rows)
		}
		m.activateRecapRow(p)
		top := m.rd.pages[len(m.rd.pages)-1]
		if r, ok := roleOf(top.body, c.word); !ok || r != c.role {
			t.Fatalf("%s's card: %v %v, want %v", c.word, r, ok, c.role)
		}
	}
}

// verdict-inconclusive §4: after verdict … inconclusive on a challenge (its
// writes: the ledger entry, a report to master and its notice, no cmd on the
// challenge's ref, the gate left open), busmon still reads the challenge as
// open: in the open threads and in the gated reviews. A verdict on the ref,
// as approve and reject send, answers it (the test sees the difference).
func TestInconclusiveLeavesTheChallengeOpen(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	const ref = "dn9vi0000002"
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder2", "vi-task", "review vi-task")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "coder2", "reviewer-codex", bus.CmdChallenge, ref, "review vi-task"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "vi-task", Author: "coder2", Reviewer: "reviewer-codex", Decision: bus.Inconclusive, Ref: ref, Message: "bus-refused"}); err != nil {
		t.Fatal(err)
	}
	id, err := b.ReportActions(ctx, "reviewer-codex", bus.ReportNote, "vi-task: INCONCLUSIVE (challenge "+ref+", no head): bus-refused", []string{"master"}, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReportNotice(ctx, "reviewer-codex", "master", id, "Report "+id+" for you: vi-task: INCONCLUSIVE", ""); err != nil {
		t.Fatal(err)
	}
	read := func() ([]bus.Event, map[string]map[string]string) {
		t.Helper()
		cmds, _, err := b.Recent(ctx, []string{"cmd"}, 100)
		if err != nil {
			t.Fatal(err)
		}
		g, err := b.OpenChallenges(ctx, "reviewer-codex")
		if err != nil {
			t.Fatal(err)
		}
		return cmds, map[string]map[string]string{"reviewer-codex": g}
	}
	open := func(cmds []bus.Event) bool {
		for _, o := range openThreads(cmds, nil) {
			if o.ID == ref {
				return true
			}
		}
		return false
	}
	section := func(cmds []bus.Event, gates map[string]map[string]string) reqSection {
		v := requestGroups(reqInput{cmds: cmds, gates: gates, self: "charlie", now: time.Now()})
		for _, gs := range v.groups {
			for _, g := range gs {
				for _, th := range g.Threads {
					if th.ID == ref {
						return th.Section
					}
				}
			}
		}
		for _, th := range v.folded {
			if th.ID == ref {
				return th.Section
			}
		}
		return -1
	}
	cmds, gates := read()
	if !open(cmds) {
		t.Fatalf("the challenge left the open threads: %+v", cmds)
	}
	if s := section(cmds, gates); s != secReviews {
		t.Fatalf("the challenge's section %v, want the gated reviews %v", s, secReviews)
	}
	// The contrast: a verdict on the ref (approve, reject) answers it.
	if _, err := b.Cmd(ctx, "reviewer-codex", "coder2", bus.CmdVerdict, ref, "approve"); err != nil {
		t.Fatal(err)
	}
	if err := b.ResolveChallenge(ctx, "reviewer-codex", ref); err != nil {
		t.Fatal(err)
	}
	cmds, gates = read()
	if open(cmds) || section(cmds, gates) != secFolded {
		t.Fatalf("a verdict on the ref did not answer it: open %v, section %v", open(cmds), section(cmds, gates))
	}
}
