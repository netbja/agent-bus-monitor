package main

import (
	"strings"
	"testing"
	"time"

	guardian "github.com/netbja/agent-bus-monitor/health"
)

func TestGuardianSummaryNeverCallsUnknownHealthy(t *testing.T) {
	now := time.Unix(10_000_000, 0)
	n := len(guardian.Definitions())
	if got := summarizeGuardian(nil, now); got.Unmeasured != n || got.Fine != 0 {
		t.Fatalf("empty records summarized as %+v", got)
	}
	pill := func(g guardianSummary) string { return checksState(g, "ready").line("", true).text() }
	if got := pill(summarizeGuardian(nil, now)); got != "? Health" { // unknown only: "?", not a problem
		t.Fatalf("unknown health pill=%q", got)
	}
	rows := allOK(now)
	if got := summarizeGuardian(rows, now); got.Fine != n || got.Unmeasured != 0 {
		t.Fatalf("healthy records summarized as %+v", got)
	}
	if got := pill(summarizeGuardian(rows, now)); got != "● Health" {
		t.Fatalf("healthy health pill=%q", got)
	}
	rows["services"] = guardian.Record{ID: "services", Status: guardian.OK, ObservedAt: now.Add(-3 * time.Minute).UnixMilli()}
	if got := summarizeGuardian(rows, now); got.Unmeasured != 1 || got.Fine != n-1 {
		t.Fatalf("stale record summarized as %+v", got)
	}
}

func allOK(now time.Time) map[string]guardian.Record {
	rows := map[string]guardian.Record{}
	for _, d := range guardian.Definitions() {
		rows[d.ID] = guardian.Record{ID: d.ID, Status: guardian.OK, ObservedAt: now.UnixMilli()}
	}
	return rows
}

// The header counts only what the person must do (the person: "in hand" is not
// counted there): to do first, then not measured, then in hand without a
// number, and the green dot only when every check is measured ok.
func TestHealthPillSaysWhatThePersonMustDo(t *testing.T) {
	now := time.Unix(10_000_000, 0)
	rec := func(id string, s guardian.Status) guardian.Record {
		return guardian.Record{ID: id, Status: s, ObservedAt: now.UnixMilli(), Since: now.UnixMilli()}
	}
	rows := allOK(now)
	pill := func() svcState { return checksState(summarizeGuardian(rows, now), "ready") }
	rows["context"] = rec("context", guardian.Warn) // in hand
	if got := pill(); got.sign != signFine || got.role != RoleMuted {
		t.Errorf("in hand only: pill %+v", got)
	}
	delete(rows, "model-drift") // not measured wins over in hand
	if got := pill(); got.sign != signUnknown {
		t.Errorf("unmeasured: pill %+v", got)
	}
	rows["redis-version"] = rec("redis-version", guardian.Warn) // for you
	rows["redis-password"] = rec("redis-password", guardian.Warn)
	s := summarizeGuardian(rows, now)
	if s.ToDo != 2 || s.InHand != 1 || s.Unmeasured != 1 {
		t.Fatalf("summary %+v", s)
	}
	if got := pill(); got.sign != signProblem || got.word != "2 to do" || got.role != RoleAttention {
		t.Errorf("to do: pill %+v", got)
	}
	rows["tracked-secrets"] = rec("tracked-secrets", guardian.Fail)
	if got := pill(); got.word != "3 to do" || got.role != RoleError {
		t.Errorf("a failing to-do: pill %+v", got)
	}
	rows = allOK(now)
	rows["services"] = rec("services", guardian.Fail) // in hand, even failing
	if got := pill(); got.sign != signFine || got.role != RoleMuted {
		t.Errorf("failing service in hand: pill %+v", got)
	}
}

func TestHealthPageEscapesText(t *testing.T) {
	now := time.Unix(10_000_000, 0)
	_, body, _, _ := healthPage(map[string]guardian.Record{"tracked-secrets": {ID: "tracked-secrets", Status: guardian.Fail, Detail: "tracked private-key path: [candidate]", ObservedAt: now.UnixMilli(), Since: now.UnixMilli()}},
		nil, now, "demo", healthView{open: map[string]bool{"tracked-secrets": true}}, 120)
	if !strings.Contains(drawnText(body), "[candidate]") {
		t.Fatalf("health detail injected a tview tag: %q", drawnText(body))
	}
}

func TestHealthPillFitsSupportedHeaderWidths(t *testing.T) {
	now := time.Now()
	for _, width := range []int{30, 40, 60, 79, 80, 100, 119, 120, 160} {
		d := headerData{project: "demo", health: health{ok: true}, guardian: guardianSummary{ToDo: 2, Unmeasured: 11, Total: 13}, dispatch: "ready", now: now}
		if got := headerLines(d, width, tierOf(width))[1].text(); !strings.Contains(got, "! Health") {
			t.Errorf("width %d lost the health pill: %q", width, got)
		}
	}
}
