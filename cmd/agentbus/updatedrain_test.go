package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/update"
)

// The updater reads holder drain's skip exit as its own constant.
func TestDrainSkippedIsHolderDrains(t *testing.T) {
	if update.DrainSkipped != holderdrain.Skipped {
		t.Fatalf("update.DrainSkipped %d, holderdrain.Skipped %d", update.DrainSkipped, holderdrain.Skipped)
	}
}

func fakeBin(t *testing.T, script string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agentbus")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// The drain child (quiet-update-drain §5 step 1): the installed binary,
// holder drain <p> --approved <ask>, with the updater's environment and no
// agent identity, bounded by updates.drain_timeout; its exit and output.
func TestUpdaterDrainChild(t *testing.T) {
	bin := fakeBin(t, `echo "args: $*"; echo "agent=[$AGENT_BUS_AGENT] term=[$AGENTBUS_TERM_ID] keep=[$KEEP]"; exit 3`+"\n")
	var log bytes.Buffer
	env := []string{"AGENT_BUS_AGENT=coder", "AGENTBUS_TERM_ID=t1", "KEEP=yes"}
	code, out := runDrainChild(context.Background(), bin, "demo", "1-1", time.Minute, env, &log)
	if code != 3 || !strings.Contains(out, "args: --project demo holder drain demo --approved 1-1") ||
		!strings.Contains(out, "agent=[] term=[] keep=[yes]") || !strings.Contains(log.String(), "args:") {
		t.Fatalf("exit %d out %q log %q", code, out, log.String())
	}
	slow := fakeBin(t, "sleep 5\n")
	start := time.Now()
	code, out = runDrainChild(context.Background(), slow, "demo", "1-1", 200*time.Millisecond, nil, &log)
	if code != 1 || !strings.Contains(out, "timed out after 200ms") || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout: exit %d out %q after %s", code, out, time.Since(start))
	}
	if code, _ := runDrainChild(context.Background(), filepath.Join(t.TempDir(), "none"), "demo", "1-1", time.Minute, nil, &log); code != 1 {
		t.Fatalf("a missing binary: exit %d", code)
	}
}

// The ask child: holder drain <p> --ask, its record or none; a failed child
// or an unreadable record is an error (no record, the install stands).
func TestUpdaterDrainAskChild(t *testing.T) {
	bin := fakeBin(t, `echo '{"ask":"1-1","qid":"drain-aaaa","tag":"v1","build":"v1+b","agents":[{"name":"coder","build":"v0+a"}]}'`+"\n")
	rec, ok, err := runDrainAsk(context.Background(), bin, "demo", nil)
	if err != nil || !ok || rec.Ask != "1-1" || rec.QID != "drain-aaaa" || rec.Tag != "v1" || rec.Build != "v1+b" || len(rec.Agents) != 1 {
		t.Fatalf("%+v %v %v", rec, ok, err)
	}
	if _, ok, err := runDrainAsk(context.Background(), fakeBin(t, `echo '{"none":true}'`+"\n"), "demo", nil); ok || err != nil {
		t.Fatalf("none: %v %v", ok, err)
	}
	for name, script := range map[string]string{
		"failed":   "echo 'holder drain --ask: broker down' >&2; exit 1\n",
		"garbage":  "echo hello\n",
		"no qid":   `echo '{"ask":"1-1","tag":"v1","build":"b"}'` + "\n",
		"no ask":   `echo '{"qid":"drain-a","tag":"v1","build":"b"}'` + "\n",
		"args":     `echo '{"ask":"1-1","qid":"drain-a","tag":"v1","build":"b"}'; test "$*" = "--project demo holder drain demo --ask" || exit 1` + "\n",
		"refusing": "exit 2\n",
	} {
		_, ok, err := runDrainAsk(context.Background(), fakeBin(t, script), "demo", nil)
		if name == "args" {
			if err != nil || !ok {
				t.Errorf("args: %v %v", ok, err)
			}
			continue
		}
		if err == nil || ok {
			t.Errorf("%s: ok %v err %v", name, ok, err)
		}
	}
}

// The loop runs update --drains as a child of the installed binary.
func TestUpdaterDrainsRunTheInstalledBinary(t *testing.T) {
	bin := fakeBin(t, `echo "args: $*"`+"\n")
	var log bytes.Buffer
	if code := updaterChild(context.Background(), bin, []string{"update", "--drains"}, &log); code != 0 || !strings.Contains(log.String(), "args: update --drains") {
		t.Fatalf("exit %d log %q", code, log.String())
	}
}
