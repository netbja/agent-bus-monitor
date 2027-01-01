package health

import (
	"strings"
	"testing"
	"time"
)

func TestServiceBuild(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	in := ServiceBuildInput{Project: "demo", Installed: "v2", InstalledAt: at, Now: at.Add(59 * time.Minute)}
	if out := EvaluateServiceBuild(in); out.Status != OK {
		t.Errorf("one build: %+v", out)
	}
	in.Old = []OldService{{Kind: "dispatch", Build: "v1"}, {Kind: "missions", Reason: "failed: " + strings.Repeat("é", 700)}}
	out := EvaluateServiceBuild(in)
	for _, want := range []string{"dispatch runs v1, the installed build is v2: the updater has not tried yet", "missions runs an unknown build",
		"agentbus --project demo service restart dispatch", "agentbus --project demo service restart missions"} {
		if out.Status != Warn || !strings.Contains(out.Detail, want) {
			t.Errorf("the warning lacks %q: %+v", want, out)
		}
	}
	if n := len([]rune(out.Detail)); n > detailMax {
		t.Errorf("a detail of %d runes", n)
	}
	if w := ServiceBuildWakes(in, "master"); len(w) != 0 {
		t.Errorf("woken before an hour: %+v", w)
	}
	in.Now = at.Add(time.Hour)
	w := ServiceBuildWakes(in, "boss")
	if len(w) != 2 || w[0].Target != "boss" || w[0].Episode != "v2" || w[0].Mark == w[1].Mark || !strings.Contains(w[1].Text, "restart missions") {
		t.Errorf("wakes %+v", w)
	}
	in.Paused = true
	if out := EvaluateServiceBuild(in); out.Status != Warn || len(ServiceBuildWakes(in, "master")) != 0 {
		t.Errorf("paused: %+v, want the warning and no wake", out)
	}
	in.Paused = false
	in.Old = []OldService{{Kind: "dispatch", Build: "v1", Reason: "failed: a\x1b[31mb"}}
	if out := EvaluateServiceBuild(in); !SafeText(out.Detail) || !strings.Contains(out.Detail, "cannot be shown") {
		t.Errorf("an unsafe reason: %+v", out)
	}
	in.ReadErr = "x"
	if out := EvaluateServiceBuild(in); out.Status != Unknown || len(ServiceBuildWakes(in, "master")) != 0 {
		t.Errorf("an unread pass: %+v", out)
	}
}
