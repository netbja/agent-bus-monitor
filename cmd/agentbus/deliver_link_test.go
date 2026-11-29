package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cleaning-up-agents §8.2 (step 4a): deliver records the delivery link on
// the board request of the delivered subject, by the approve's author; a
// recording onto an accepted request prints the --more hint; a failed
// record leaves the delivery standing; a dry run records nothing.

type recorded struct {
	subject, author string
	link            bus.DeliveredLink
}

func withRecord(w *deliverWorld, state string, err error) *[]recorded {
	var got []recorded
	w.deps.RecordDelivered = func(_ context.Context, subject, author string, l bus.DeliveredLink) (string, string, error) {
		got = append(got, recorded{subject, author, l})
		if state == "" || err != nil {
			return "", "", err
		}
		return subject, state, nil
	}
	return &got
}

func TestDeliverRecordsTheLinkOnTheRequest(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	got := withRecord(w, "review", nil)
	code, out, errw := w.run("master", "coder/x")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 1 {
		t.Fatalf("recorded %d times", len(*got))
	}
	r := (*got)[0]
	if r.subject != "coder/x" || r.author != "coder" || r.link != (bus.DeliveredLink{PR: 12, Head: dlvH, Branch: "coder/x", Base: "main"}) {
		t.Fatalf("recorded %+v", r)
	}
	if strings.Contains(out, "--more") {
		t.Fatalf("the hint on a request in review:\n%s", out)
	}
}

func TestDeliverOntoAnAcceptedRequestPrintsTheMoreHint(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	withRecord(w, "accepted", nil)
	code, out, errw := w.run("master", "coder/x")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	want := "recorded on request coder/x: its merge closes it once its owner is gone; if more steps follow, run agentbus request review coder/x --more"
	if !strings.Contains(out, want) {
		t.Fatalf("out lacks the hint:\n%s", out)
	}
}

func TestDeliverLocalRecordsTheHeadWithoutAPR(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.settings["delivery.forge"] = "local"
	got := withRecord(w, "review", nil)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 1 || (*got)[0].link != (bus.DeliveredLink{Head: dlvH, Branch: "coder/x", Base: "main"}) {
		t.Fatalf("recorded %+v", *got)
	}
}

func TestDeliverStandsWhenTheLinkFails(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	withRecord(w, "", errors.New("board down"))
	code, out, errw := w.run("master", "coder/x")
	if code != 0 || !strings.Contains(out, "delivered coder/x") || !strings.Contains(errw, "the request link was not recorded: board down") {
		t.Fatalf("exit %d out %q err %q", code, out, errw)
	}
}

func TestDeliverDryRunRecordsNothing(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	got := withRecord(w, "review", nil)
	if code, _, errw := w.run("master", "coder/x", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 0 {
		t.Fatalf("a dry run recorded %+v", *got)
	}
}

func TestDeliverRefusalRecordsNothing(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = nil
	got := withRecord(w, "review", nil)
	if code, _, _ := w.run("master", "coder/x"); code == 0 {
		t.Fatal("delivered without an approval")
	}
	if len(*got) != 0 {
		t.Fatalf("a refusal recorded %+v", *got)
	}
}

func TestDeliverLinkModeRecordsTheHead(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	delete(w.r.paths, "gh")
	got := withRecord(w, "review", nil)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 1 || (*got)[0].link.PR != 0 || (*got)[0].link.Head != dlvH {
		t.Fatalf("recorded %+v", *got)
	}
}

func TestDeliverNoneRecordsTheHead(t *testing.T) {
	w := newDeliverWorld(t, "git@git.example.org:team/r.git")
	got := withRecord(w, "review", nil)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 1 || (*got)[0].link != (bus.DeliveredLink{Head: dlvH, Branch: "coder/x", Base: "main"}) {
		t.Fatalf("recorded %+v", *got)
	}
}

// The link names the base delivered into: the project's dev here.
func TestDeliverRecordsTheBaseDeliveredInto(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.deps.ProjectBase = func() (string, bool, error) { return "dev", true, nil }
	w.onBase("dev")
	got := withRecord(w, "review", nil)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(*got) != 1 || (*got)[0].link.Base != "dev" {
		t.Fatalf("recorded %+v", *got)
	}
}
