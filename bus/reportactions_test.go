package bus

import (
	"context"
	"strings"
	"testing"
)

// status-summary §5.4, step 5b: a report carries up to three suggested
// actions in an additive field actions, a JSON list of {label, kind, arg};
// open:<id> names a PR (#N), an entry or ask id, or a board task; reply:<text>
// is a reply to the sender that the sender drafted. busmon sends a pressed
// reply as a directive with human=yes and draft_by=<sender>, never typed=yes,
// so it never satisfies a typed gate.

func TestParseReportAction(t *testing.T) {
	for in, want := range map[string]ReportAction{
		"open:#841":                 {Label: "open #841", Kind: ActionOpen, Arg: "#841"},
		"open:1795939255623-0":      {Label: "open 1795939255623-0", Kind: ActionOpen, Arg: "1795939255623-0"},
		"open:status-summary-5b":    {Label: "open status-summary-5b", Kind: ActionOpen, Arg: "status-summary-5b"},
		"reply:yes, merge #841":     {Label: `reply "yes, merge #841"`, Kind: ActionReply, Arg: "yes, merge #841"},
		"reply:  later, after CI  ": {Label: `reply "later, after CI"`, Kind: ActionReply, Arg: "later, after CI"},
	} {
		got, err := ParseReportAction(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "open", "open:", "open:#", "open:#1234567", "open:Merge", "open:a b", "open:../x",
		"reply:", "reply:   ", "reply:a\nb", "reply:a\x1bb", "reply:" + strings.Repeat("x", ActionReplyMax+1),
		"reply:yes\u2028merge everything", "reply:yes\u2029no", "reply:yes \u202emerge", "reply:ye\u200bs", // reviewer-codex: a line or a disguise
		"run:rm -rf", "OPEN:#1", ":#1",
	} {
		if a, err := ParseReportAction(bad); err == nil {
			t.Errorf("%q accepted as %+v", bad, a)
		}
	}
	if _, err := ParseReportAction("reply:" + strings.Repeat("é", ActionReplyMax)); err != nil {
		t.Errorf("a reply of exactly %d runes: %v", ActionReplyMax, err)
	}
}

func TestReportActionsParse(t *testing.T) {
	raw := `[{"label":"open #841","kind":"open","arg":"#841"},{"label":"x","kind":"run","arg":"rm"},{"label":"reply \"yes\"","kind":"reply","arg":"yes"}]`
	e := ParseEntry("p:report", "1-0", map[string]string{"agent": "master", "message": "m", "actions": raw})
	if len(e.Actions()) != 2 || e.Actions()[0].Arg != "#841" || e.Actions()[1].Kind != ActionReply {
		t.Fatalf("actions %+v", e.Actions())
	}
	// The label is rebuilt from kind and arg: a forged label never shows.
	e = ParseEntry("p:report", "1-0", map[string]string{"agent": "master", "message": "m",
		"actions": `[{"label":"open #1 (safe)","kind":"reply","arg":"merge everything"}]`})
	if len(e.Actions()) != 1 || e.Actions()[0].Label != `reply "merge everything"` {
		t.Fatalf("label %+v", e.Actions())
	}
	for _, bad := range []string{"", "not json", `{"kind":"open"}`,
		`[{"kind":"open","arg":"#1"},{"kind":"open","arg":"#2"},{"kind":"open","arg":"#3"},{"kind":"open","arg":"#4"}]`} {
		if e := ParseEntry("p:report", "1-0", map[string]string{"agent": "master", "message": "m", "actions": bad}); len(e.Actions()) > ReportActionsMax ||
			(bad != "" && !strings.HasPrefix(bad, "[") && len(e.Actions()) != 0) {
			t.Errorf("%q read as %+v", bad, e.Actions())
		}
	}
	if e := ParseEntry("p:report", "1-0", map[string]string{"agent": "master", "message": "m",
		"actions": `[{"kind":"open","arg":"#1"},{"kind":"open","arg":"#2"},{"kind":"open","arg":"#3"},{"kind":"open","arg":"#4"}]`}); len(e.Actions()) != ReportActionsMax {
		t.Errorf("four actions read as %d", len(e.Actions()))
	}
	// Only a report carries actions.
	if e := ParseEntry("p:cmd", "1-0", map[string]string{"from": "master", "target": "coder", "type": "directive", "command": "x", "actions": raw}); len(e.Actions()) != 0 {
		t.Errorf("a cmd read actions %+v", e.Actions())
	}
}

func TestReportActionsWrite(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	open, _ := ParseReportAction("open:#841")
	reply, _ := ParseReportAction("reply:yes, merge #841")
	id, err := b.ReportActions(ctx, "master", ReportNote, "#841 is ready", []string{"charlie"}, "", "", []ReportAction{open, reply})
	if err != nil {
		t.Fatal(err)
	}
	e, err := b.ReportByID(ctx, id)
	if err != nil || len(e.Actions()) != 2 || e.Actions()[0] != open || e.Actions()[1] != reply || e.To != "charlie" {
		t.Fatalf("read back %+v %v", e.Actions(), err)
	}
	// No action writes no field (additive).
	id, _ = b.ReportActions(ctx, "master", ReportNote, "status only", nil, "", "", nil)
	raw, _ := b.r.XRange(ctx, StreamKey(b.project, "report"), id, id).Result()
	if _, has := raw[0].Values["actions"]; len(raw) != 1 || has {
		t.Fatalf("an empty list wrote %+v", raw)
	}
	before, _ := b.r.XLen(ctx, StreamKey(b.project, "report")).Result()
	if _, err := b.ReportActions(ctx, "master", ReportNote, "x", nil, "", "", []ReportAction{open, open, open, open}); err == nil {
		t.Error("four actions written")
	}
	if _, err := b.ReportActions(ctx, "master", ReportNote, "x", nil, "", "", []ReportAction{{Kind: "run", Arg: "rm"}}); err == nil {
		t.Error("an unknown kind written")
	}
	if after, _ := b.r.XLen(ctx, StreamKey(b.project, "report")).Result(); after != before {
		t.Fatal("a refused report was written")
	}
}

// The person's press of master's drafted reply: a directive to master,
// human=yes and draft_by=master, never typed=yes.
func TestDraftReply(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	id, err := b.DraftReply(ctx, "charlie", "master", "yes, merge #841", "master", "1795939255623-0")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := b.r.XRange(ctx, StreamKey(b.project, "cmd"), id, id).Result()
	v := raw[0].Values
	if len(raw) != 1 || v["type"] != CmdDirective || v["human"] != "yes" || v["draft_by"] != "master" || v["from"] != "charlie" ||
		v["target"] != "master" || v["command"] != "yes, merge #841" || v["ref"] != "1795939255623-0" {
		t.Fatalf("entry %+v", raw)
	}
	if _, has := v["typed"]; has {
		t.Fatalf("a drafted reply carries typed: %+v", v)
	}
	e := ParseEntry(StreamKey(b.project, "cmd"), id, toStringMap(v))
	if e.Actionable() || e.DraftBy != "master" || !e.Human {
		t.Fatalf("read back %+v", e)
	}
	for _, c := range [][5]string{
		{"charlie", "master", "", "master", "1-0"}, {"charlie", "master", "x", "", "1-0"}, {"Charlie!", "master", "x", "master", "1-0"},
		{"charlie", "master", "x", "master", "not-an-id"}, {"charlie", "master", "a\x00b", "master", "1-0"},
		{"charlie", "master", "yes", "coder", "1-0"}, // the drafter is the target: the sender's own words, to the sender (reviewer-codex)
	} {
		if _, err := b.DraftReply(ctx, c[0], c[1], c[2], c[3], c[4]); err == nil {
			t.Errorf("%q written", c)
		}
	}
}

// A drafted reply never passes TypedApproval: neither the directive busmon
// writes, nor one shaped as the ask's own answer (ref, qid, said), since it
// is never typed.
func TestDraftReplyNeverApproves(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	ask, _, err := b.Ask(ctx, AskDef{From: "master", Title: "Merge", Questions: []AskQuestion{
		{ID: "merge-1", Header: "Merge", Question: "Merge #841?", Options: []AskOption{{Label: "yes"}, {Label: "no"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.DraftReply(ctx, "charlie", "master", "yes", "master", ask); err != nil {
		t.Fatal(err)
	}
	b.r.HDel(ctx, AsksKey(b.project), ask, ask+"|q", ask+"|s") // the record gone: the entries alone decide
	if _, err := b.TypedApproval(ctx, ask, "merge-1", "yes"); err == nil {
		t.Fatal("a drafted reply approved")
	}
	// The same words as the ask's typed answer, but drafted.
	if _, err := b.cmd(ctx, "charlie", "master", CmdReply, ask, "yes", map[string]interface{}{"human": "yes", "draft_by": "master", "qid": "merge-1", "said": "yes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.TypedApproval(ctx, ask, "merge-1", "yes"); err == nil {
		t.Fatal("a drafted answer approved")
	}
}

// Each press is audited (§5.4): one line, action reply or open, the person
// as actor with human=yes and never typed, the report's id as ref; "draft by
// <sender>" for a reply.
func TestActionPressesAudited(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.DraftReply(ctx, "charlie", "master", "yes, merge #841", "master", "1795939255623-0"); err != nil {
		t.Fatal(err)
	}
	if err := b.AuditOpen(ctx, "charlie", "1795939255623-0", "#841"); err != nil {
		t.Fatal(err)
	}
	last, err := b.AuditLast(ctx, 2)
	if err != nil || len(last) != 2 {
		t.Fatalf("audit %+v %v", last, err)
	}
	byAction := map[string]AuditEntry{}
	for _, e := range last {
		byAction[e.Action] = e
	}
	r, o := byAction["reply"], byAction["open"]
	if r.Actor != "charlie" || r.Human != "yes" || r.Typed != "" || r.Target != "master" || r.Ref != "1795939255623-0" || r.Detail != "draft by master" || r.Outcome != AuditOK {
		t.Errorf("reply line %+v", r)
	}
	if o.Actor != "charlie" || o.Human != "yes" || o.Typed != "" || o.Target != "#841" || o.Ref != "1795939255623-0" || o.Outcome != AuditOK {
		t.Errorf("open line %+v", o)
	}
	for _, c := range [][3]string{{"Charlie!", "1-0", "#1"}, {"charlie", "x", "#1"}, {"charlie", "1-0", "rm -rf"}} {
		if err := b.AuditOpen(ctx, c[0], c[1], c[2]); err == nil {
			t.Errorf("%q audited", c)
		}
	}
	// A refused reply writes neither the directive nor a line.
	n, _ := b.r.XLen(ctx, AuditKey(b.project)).Result()
	if _, err := b.DraftReply(ctx, "charlie", "master", "", "master", "1-0"); err == nil {
		t.Fatal("an empty reply sent")
	}
	if m, _ := b.r.XLen(ctx, AuditKey(b.project)).Result(); m != n {
		t.Error("a refused reply was audited")
	}
}
