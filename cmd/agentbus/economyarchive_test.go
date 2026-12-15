package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// archive-isolation: economy reads the disk archive only beside the broker
// that names it: on a bare broker (a --test-broker) the live streams only,
// said on stderr; beside its own broker the archive and the live streams.
func TestEconomyReadsOnlyItsBrokersArchive(t *testing.T) {
	at := time.Date(2026, 11, 1, 17, 47, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "history")
	es := archiveFixture(t, dir, at)
	live := []history.Entry{{Stream: "cmd", ID: hid(at.Add(3 * time.Minute)), F: map[string]string{"type": "reply", "command": "queued"}}}
	read := func(broker func(context.Context) (string, error)) ([]history.Entry, string) {
		var errb bytes.Buffer
		hd := historyDeps{Dir: dir, ArchiveID: broker, Live: func(context.Context) ([]history.Entry, error) { return live, nil }}
		got, err := economyHistory(hd, &errb)(context.Background(), at.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return got, errb.String()
	}
	got, errs := read(func(context.Context) (string, error) { return "", nil })
	if len(got) != 1 || got[0].ID != live[0].ID {
		t.Fatalf("a bare broker read the archive: %+v", got)
	}
	if !strings.Contains(errs, "economy: archive not read: this broker names no archive: live streams only") {
		t.Fatalf("stderr: %q", errs)
	}
	got, errs = read(sameArchive)
	if len(got) != len(es)+1 || errs != "" {
		t.Fatalf("its own broker: %d entries (want %d), stderr %q", len(got), len(es)+1, errs)
	}
	// No archive on this host: the live streams, nothing to say.
	hd := historyDeps{Dir: filepath.Join(t.TempDir(), "none"), Live: func(context.Context) ([]history.Entry, error) { return live, nil }}
	var errb bytes.Buffer
	if got, err := economyHistory(hd, &errb)(context.Background(), at); err != nil || len(got) != 1 || errb.Len() != 0 {
		t.Fatalf("no archive: %+v %v %q", got, err, errb.String())
	}
}
