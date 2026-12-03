package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// threadReport renders a correlation thread: a header plus one chronological
// line per :cmd entry (oldest→newest, as bus.Thread returns them). The entry
// whose id == threadID (the root) is marked "(root)"; an empty message renders
// nothing (not `""`). Pure — no Redis.
func threadReport(threadID string, evs []bus.Event, now time.Time) string {
	return threadReportWith(threadID, evs, nil, "", now)
}

// threadWithArchive is the thread's stream entries with those the stream
// trimmed, read back from the history archive (body-lost-fix), oldest
// first, and which came from the archive. The archive is read only when the
// stream lost the root: trimming takes the oldest entries first, so a root
// still in the stream means the whole thread is. A ref that names no entry
// has no root, so the archive is read. A bare millisecond id, which
// Bus.Thread accepts, names the root <ms>-0: Redis numbers each
// millisecond's entries from 0 (reviewer-codex). A failed read keeps what
// it found and says why in note.
func threadWithArchive(threadID string, stream []bus.Event, read func() ([]bus.Event, error)) (evs []bus.Event, archived map[string]bool, note string) {
	root := threadID
	if threadID != "" && strings.Trim(threadID, "0123456789") == "" {
		root = threadID + "-0"
	}
	have := map[string]bool{}
	for _, e := range stream {
		if e.ID == root {
			return stream, nil, ""
		}
		have[e.ID] = true
	}
	arch, err := read()
	if err != nil {
		note = err.Error()
	}
	evs = append([]bus.Event(nil), stream...)
	for _, e := range arch {
		if !have[e.ID] {
			have[e.ID] = true
			if archived == nil {
				archived = map[string]bool{}
			}
			archived[e.ID] = true
			evs = append(evs, e)
		}
	}
	sort.SliceStable(evs, func(i, j int) bool { return bus.IDLess(evs[i].ID, evs[j].ID) })
	return evs, archived, note
}

// threadReportWith is threadReport with the entries read from the archive
// marked (archived), and note, the archive's failed read, said.
func threadReportWith(threadID string, evs []bus.Event, archived map[string]bool, note string, now time.Time) string {
	var sb strings.Builder
	if len(evs) == 0 {
		fmt.Fprintf(&sb, "thread %s  (no entries) [unknown or removed by retention]\n", threadID)
		if note != "" {
			fmt.Fprintf(&sb, "  archive: %s\n", note)
		}
		return sb.String()
	}
	if len(archived) > 0 {
		fmt.Fprintf(&sb, "thread %s  (%d entries, %d from the archive)\n", threadID, len(evs), len(archived))
	} else {
		fmt.Fprintf(&sb, "thread %s  (%d entries) [retained window only, ~1000 cmd entries]\n", threadID, len(evs))
	}
	for _, e := range evs {
		fmt.Fprintf(&sb, "  %-9s %-9s %s→%s",
			humanAge(now.Sub(time.UnixMilli(idMS(e.ID)))), e.Type, e.From, e.Target)
		if e.Message != "" {
			pre, post := bus.IntentTags(e.Intent, e.Context, e.DraftBy) // status-summary §4.3
			fmt.Fprintf(&sb, "  %q", pre+e.Message+post)
		}
		if e.ID == threadID {
			sb.WriteString("  (root)")
		}
		if archived[e.ID] {
			sb.WriteString("  (archived)")
		}
		sb.WriteByte('\n')
	}
	if note != "" {
		fmt.Fprintf(&sb, "  archive: %s\n", note)
	}
	return sb.String()
}

// idMS parses the millisecond component of a Redis stream id ("<ms>-<seq>").
// The bus package's splitID is unexported, so the CLI parses it locally.
func idMS(id string) int64 {
	s := id
	if i := strings.IndexByte(id, '-'); i >= 0 {
		s = id[:i]
	}
	ms, _ := strconv.ParseInt(s, 10, 64)
	return ms
}
