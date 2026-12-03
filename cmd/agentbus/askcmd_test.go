package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestAskCLIRoundTrip(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.AsksKey(b.Project())) })
	t.Setenv("AGENTBUS_TERM_ID", "")
	in := `{"title":"Opening","id":"forged","questions":[
	  {"id":"date","header":"Date T","question":"When?","answer":{"choice":"Mon"},
	   "options":[{"label":"Mon","recommended":true},{"label":"Wed"}]}]}`
	var out, errw bytes.Buffer
	if code := runAsk(ctx, b, []string{"master"}, strings.NewReader(in), asMaster, &out, &errw); code != 0 {
		t.Fatalf("ask: %d %s", code, errw.String())
	}
	id := strings.Fields(out.String())[0]
	if id == "forged" {
		t.Fatal("the client id was used")
	}
	snaps, _ := b.Agents(ctx)
	if snaps["master"].State != "waiting" || !strings.Contains(snaps["master"].Message, "1 question(s): Opening") {
		t.Fatalf("status %+v", snaps["master"])
	}
	asks, _ := b.Asks(ctx)
	if len(asks) != 1 || asks[0].Questions[0].Answer != nil {
		t.Fatalf("a forged answer was stored: %+v", asks)
	}
	out.Reset()
	if code := runAnswer(ctx, b, []string{id, "date", "--choice", "Mon", "--as", "Charlie"}, func(string) string { return "" }, nil, &out, &errw); code != 0 {
		t.Fatalf("answer: %d %s", code, errw.String())
	}
	out.Reset()
	runAsks(ctx, b, nil, &out, &errw)
	if !strings.Contains(out.String(), "answered") || !strings.Contains(out.String(), "Mon (charlie)") {
		t.Fatalf("asks:\n%s", out.String())
	}
	if code := runAsk(ctx, b, []string{"master"}, strings.NewReader(`{"title":"x","questions":[]}`), asMaster, &out, &errw); code == 0 {
		t.Fatal("an ask with no question was accepted")
	}
}

func TestAskCLITask(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.AsksKey(b.Project())) })
	t.Setenv("AGENTBUS_TERM_ID", "")
	in := `{"title":"Merge roles?","questions":[{"id":"go","header":"Merge","question":"Merge?","options":[{"label":"yes"},{"label":"no"}]}]}`
	var out, errw bytes.Buffer
	if code := runAsk(ctx, b, []string{"master", "--task", "roles"}, strings.NewReader(in), asMaster, &out, &errw); code != 0 {
		t.Fatalf("ask: %d %s", code, errw.String())
	}
	asks, _ := b.Asks(ctx)
	if len(asks) != 1 || asks[0].Task != "roles" {
		t.Fatalf("task not stored: %+v", asks)
	}
	if code := runAsk(ctx, b, []string{"master", "--task", "Bad Task", "--replace", asks[0].ID}, strings.NewReader(in), asMaster, &out, &errw); code == 0 {
		t.Fatal("an invalid task was accepted")
	}
}

// reviewer-codex: agentbus is the bus's own sender (bus.SystemSender): the
// ask CLI refuses it, to ask as to withdraw, before any broker call, so no
// agent can forge a trust reminder or close one.
func TestAskRefusesTheSystemSender(t *testing.T) {
	for _, args := range [][]string{
		{"agentbus"},
		{"agentbus", "--replace", "a1"},
		{"agentbus", "--withdraw", "a1"},
		{"agentbus", "--withdraw", "a1", "--question", "trust-claude-code", "--note", "x"},
	} {
		var out, errw bytes.Buffer
		in := `{"title":"t","questions":[{"id":"trust-claude-code","header":"Folder trust","question":"q?","options":[{"label":"a"}]}]}`
		if code := runAsk(context.Background(), nil, args, strings.NewReader(in), asMaster, &out, &errw); code == 0 || !strings.Contains(errw.String(), "reserved") {
			t.Errorf("%v: exit %d, %q", args, code, errw.String())
		}
	}
}

// asMaster is master's environment: the caller asks as itself.
func asMaster(k string) string {
	if k == "AGENT_BUS_AGENT" {
		return "master"
	}
	return ""
}

// TestUpdaterSenderReservedForAsk: agentbus ask refuses updater, the drain
// ask's sender (quiet-update-drain §4), to ask as to withdraw, before any
// broker call: no agent opens or closes the person's drain question.
func TestUpdaterSenderReservedForAsk(t *testing.T) {
	for _, args := range [][]string{{"updater"}, {"updater", "--replace", "a1"}, {"updater", "--withdraw", "a1"}} {
		var out, errw bytes.Buffer
		in := `{"title":"t","questions":[{"id":"drain-0123456789abcdef","header":"Drain","question":"q?","options":[{"label":"Yes"}]}]}`
		if code := runAsk(context.Background(), nil, args, strings.NewReader(in), asMaster, &out, &errw); code == 0 || !strings.Contains(errw.String(), "reserved") {
			t.Errorf("%v: exit %d, %q", args, code, errw.String())
		}
	}
}
