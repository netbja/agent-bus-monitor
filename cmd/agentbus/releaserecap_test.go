package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// plan-lifecycle §A4 (step 3): docs' release recap reaches the architect as
// a report that wakes it (a directive on the cmd stream, never wake=no),
// and the skills say so: docs publishes the recap and never edits the plan,
// the architect drafts with plan draft --from and never loads.
func TestReleaseDraftRecapWakesTheDrafter(t *testing.T) {
	b, ctx := reportTaskWorld(t)
	line := "release v0.36.0 recap: shipped merge-ready, plan-lifecycle-2; off the plan #901; draft v0.37"
	id, err := sendReport(ctx, b, []string{"docs", "--to", "architect", line}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	es, err := client.XRevRangeN(context.Background(), bus.StreamKey(b.Project(), "cmd"), "+", "-", 1).Result()
	if err != nil || len(es) != 1 {
		t.Fatalf("cmd stream: %v %v", es, err)
	}
	v := es[0].Values
	if v["target"] != "architect" || v["type"] != bus.CmdDirective || v["ref"] != id || v["wake"] != nil ||
		!strings.Contains(v["command"].(string), "draft v0.37") {
		t.Fatalf("the architect's notice: %+v", v)
	}

	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for file, want := range map[string][]string{
		"skills/agent-bus-docs/SKILL.md": {"`agentbus report docs --to architect \"release vX.Y.0 recap:", "You never edit the plan."},
		"skills/agent-bus-onboard/SKILL.md": {"## 7. The next plan, at a release", "`agentbus plan draft --from docs/plans/vX.Y+1.json`",
			"`agentbus plan next draft docs/plans/vX.Y+1.json`", "`agentbus plan next --json`", "NEXT-DIRECTIONS.md's first items", "you never load it"},
		"skills/agent-bus-master/SKILL.md": {"`agentbus plan draft\n  --from docs/plans/<name>.json`", "`plan load <path>@<commit>` is refused"},
	} {
		s := read(file)
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("%s lacks %q", file, w)
			}
		}
	}
	// No skill or role teaches the old form.
	for _, dir := range []string{"skills", "roles"} {
		filepath.WalkDir(filepath.Join("..", "..", dir), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
				return err
			}
			data, _ := os.ReadFile(p)
			for _, l := range strings.Split(string(data), "\n") {
				if strings.Contains(l, "plan load ") && strings.Contains(l, "@<commit>") && !strings.Contains(l, "is refused") {
					t.Errorf("%s teaches the old plan load: %s", p, l)
				}
			}
			return nil
		})
	}
}
