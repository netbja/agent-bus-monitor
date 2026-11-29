package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

func runHealth(ctx context.Context, b *bus.Bus, self string, args []string, out, errw io.Writer) int {
	usage := func() int {
		fmt.Fprintln(errw, "usage: health [list | <check>... | detail <id> | log [<after-stream-id>] | note <id> <text...> | warns | accept <id> --as <person> <reason...>]")
		return 2
	}
	if len(args) == 0 || args[0] == "list" {
		records, err := b.Health(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read health records")
			return 1
		}
		now, err := b.ServerTime(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: server time unavailable")
			return 1
		}
		for _, d := range health.Definitions() {
			rec, ok := records[d.ID]
			status := health.Unknown
			if ok {
				status = health.EffectiveStatus(rec, now.UnixMilli(), d.Interval)
			}
			fmt.Fprintf(out, "%-20s %-7s %s\n", d.ID, status, d.Title)
		}
		for _, id := range slices.Sorted(maps.Keys(health.Retired)) {
			fmt.Fprintln(out, health.RetiredLine(id))
		}
		return 0
	}
	switch args[0] {
	case "detail":
		if len(args) != 2 {
			return usage()
		}
		d, ok := health.ByID(args[1])
		if line := health.RetiredLine(args[1]); !ok && line != "" {
			fmt.Fprintln(errw, "health: "+line)
			return 2
		}
		if !ok {
			fmt.Fprintln(errw, "health: unknown check")
			return 2
		}
		records, err := b.Health(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read health records")
			return 1
		}
		notes, err := b.HealthNotes(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read health notes")
			return 1
		}
		now, err := b.ServerTime(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: server time unavailable")
			return 1
		}
		rec, exists := records[d.ID]
		status, since, detail := health.Unknown, "-", "no current measurement"
		if exists {
			status = health.EffectiveStatus(rec, now.UnixMilli(), d.Interval)
			if rec.Since > 0 {
				since = time.UnixMilli(rec.Since).Format(time.RFC3339)
			}
			if rec.Detail != "" {
				detail = rec.Detail
			}
		}
		fmt.Fprintf(out, "%s\nstatus: %s\nsince: %s\ndetail: %s\nremediation: %s\n", d.Title, status, since, detail, d.Remediation)
		if note, ok := notes[d.ID]; ok {
			fmt.Fprintf(out, "sentinel note (%s): %s\n", note.Author, note.Text)
		}
		return 0
	case "log":
		if len(args) > 2 {
			return usage()
		}
		after := ""
		if len(args) == 2 {
			after = args[1]
		}
		rows, floor, err := b.HealthTransitions(ctx, after, 100)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read transition log")
			return 1
		}
		if after != "" && floor != "" && after < floor {
			fmt.Fprintf(out, "history before %s has expired\n", floor)
		}
		for _, row := range rows {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s -> %s\n", row.StreamID, time.UnixMilli(row.At).Format(time.RFC3339), row.ID, row.Previous, row.Status)
		}
		return 0
	case "warns": // sentinel's daily digest of checks in warn over 24 h (sentinel-warn-digest)
		if len(args) != 1 {
			return usage()
		}
		records, err := b.Health(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read health records")
			return 1
		}
		accepts, err := b.HealthAccepts(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: could not read the accepts")
			return 1
		}
		now, err := b.ServerTime(ctx)
		if err != nil {
			fmt.Fprintln(errw, "health: server time unavailable")
			return 1
		}
		d := health.WarnDigest(records, accepts, now.UnixMilli())
		if msg := d.Message(); msg != "" {
			fmt.Fprintln(out, msg)
			return 0
		}
		if d.Accepted > 0 {
			fmt.Fprintf(out, "no check in warn over 24 h (%d accepted by the person this week)\n", d.Accepted)
			return 0
		}
		fmt.Fprintln(out, "no check in warn over 24 h")
		return 0
	case "accept": // the person's explicit accept of a check's current warn
		rest, person := extractFlag(args[1:], "--as")
		if len(rest) < 2 {
			return usage()
		}
		// The CLI cannot prove a person (as reload's --as); it refuses an
		// agent that names itself.
		if self != "" && self != "anonymous" {
			fmt.Fprintf(errw, "health accept: %s is an agent: only the person accepts a warn (--as <person>, from their own shell)\n", self)
			return 1
		}
		if !bus.ValidName(person) {
			fmt.Fprintln(errw, "health accept: name yourself: --as <person>")
			return 2
		}
		text := strings.TrimSpace(strings.Join(rest[1:], " "))
		if err := b.PutHealthAccept(ctx, health.Note{ID: rest[0], Author: person, Text: text}); err != nil {
			fmt.Fprintln(errw, "health accept: not saved (unknown check, empty or unsafe reason, or services are not installed)")
			return 1
		}
		fmt.Fprintf(out, "%s's warn accepted by %s: held out of the daily digest for a week\n", rest[0], person)
		return 0
	case "note":
		if len(args) < 3 {
			return usage()
		}
		text := strings.TrimSpace(strings.Join(args[2:], " "))
		if err := b.PutHealthNote(ctx, health.Note{ID: args[1], Author: self, Text: text}); err != nil {
			fmt.Fprintln(errw, "health: note was not saved (invalid or unsafe note, or services are not installed)")
			return 1
		}
		fmt.Fprintln(out, "health note saved")
		return 0
	default:
		if _, ok := health.ByID(args[0]); ok || health.RetiredLine(args[0]) != "" {
			return healthChecks(ctx, b, args, out, errw)
		}
		return usage()
	}
}

// healthChecks prints only the named checks (agent-brief), each as its id and
// effective status, then its reason (when the record has one) and detail
// lines: what an agent needs, without list's titles or detail's remediation.
func healthChecks(ctx context.Context, b *bus.Bus, ids []string, out, errw io.Writer) int {
	for _, id := range ids {
		if _, ok := health.ByID(id); !ok {
			if line := health.RetiredLine(id); line != "" {
				fmt.Fprintln(errw, "health: "+line)
				return 2
			}
			fmt.Fprintf(errw, "health: unknown check %q\n", id)
			return 2
		}
	}
	records, err := b.Health(ctx)
	if err != nil {
		fmt.Fprintln(errw, "health: could not read health records")
		return 1
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		fmt.Fprintln(errw, "health: server time unavailable")
		return 1
	}
	for _, id := range ids {
		d, _ := health.ByID(id)
		rec, ok := records[id]
		if !ok {
			fmt.Fprintf(out, "%s %s\n  detail: no current measurement\n", id, health.Unknown)
			continue
		}
		fmt.Fprintf(out, "%s %s\n", id, health.EffectiveStatus(rec, now.UnixMilli(), d.Interval))
		if rec.Reason != "" {
			fmt.Fprintf(out, "  reason: %s\n", rec.Reason)
		}
		if rec.Detail != "" {
			fmt.Fprintf(out, "  detail: %s\n", rec.Detail)
		}
	}
	return 0
}
