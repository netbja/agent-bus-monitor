package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// agentbus merge-queue [--json] [--live] [--urls] [--strict] [--dropped [--since <d>]]
// (merge-queue spec §5; its output, the person's idea i30): read-only. It
// prints the dispatch service's cache, or with --live derives the queue now in
// the caller's checkout with the same code and writes nothing. Exit 0 with
// a row in any section, 64 with none; an unknown queue (unreadable, a failed pass, not
// computed) is a warning first, and exit 2 only with --strict.
func runMergeQueue(ctx context.Context, b *bus.Bus, self string, args []string, out io.Writer) int {
	if len(args) > 0 && (args[0] == "drop" || args[0] == "undrop") {
		return runMergeDrop(ctx, b, self, mergeDropMay(os.Environ(), deliverRoleCheck(os.Environ())), args, out, os.Stderr)
	}
	var o mqOpts
	args, o.json = extractBool(args, "--json")
	args, live := extractBool(args, "--live")
	args, o.urls = extractBool(args, "--urls")
	args, o.strict = extractBool(args, "--strict")
	args, o.dropped = extractBool(args, "--dropped")
	args, since := extractFlag(args, "--since")
	if since != "" {
		d, err := time.ParseDuration(since)
		if err != nil || d <= 0 || !o.dropped {
			args = append(args, "--since")
		}
		o.since = d
	}
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: merge-queue [--json] [--live] [--urls] [--strict] [--dropped [--since <duration>]] | merge-queue drop <head> \"<reason>\" | merge-queue undrop <head>")
		return 2
	}
	v := mqView{Now: time.Now()}
	if live {
		rec, ok := dispatchsvc.MergeQueueLive(ctx, b, os.Getenv)
		if !ok {
			fmt.Fprintln(os.Stderr, "merge-queue: no working directory")
			return 2
		}
		if now := time.Now().UnixMilli(); rec.Reason == "" {
			rec.AttemptedAt, rec.ItemsAt = now, now
		} else {
			rec.AttemptedAt = now
		}
		v.Rec = rec
	} else {
		rctx, cancel := context.WithTimeout(ctx, mqReadTimeout)
		rec, err := b.MergeQueue(rctx)
		cancel()
		if err != nil { // a warning, never silence (i30): non-zero only with --strict
			v.ReadErr = "the merge queue record could not be read: " + err.Error()
		}
		v.Rec = rec
	}
	dctx, cancel := context.WithTimeout(ctx, mqReadTimeout)
	ds, err := b.DroppedHeads(dctx)
	cancel()
	if err != nil {
		v.DropErr = "the dropped heads could not be read: " + err.Error()
	}
	v.Dropped = ds
	return renderMergeQueue(v, o, out)
}

// mqReadTimeout bounds each read of the cache.
const mqReadTimeout = 5 * time.Second

// mergeDropMay is who may drop or undrop a head: master's act (ACL answer
// e, broker-hardening step 4; docs, though it delivers, asks master). Another
// agent's environment is refused first, defence in depth as run reset; master
// and the person then pass deliver's own check (deliverers).
func mergeDropMay(env []string, deliverers func(string) error) func(string) error {
	return func(self string) error {
		if a, _ := lookupEnv(env, "AGENT_BUS_AGENT"); a != "" && a != "master" {
			return fmt.Errorf("dropping a head is master's (this is %s's agent environment, AGENT_BUS_AGENT): ask master", a)
		}
		return deliverers(self)
	}
}

// runMergeDrop: merge-queue drop <head> "<reason>" withdraws an approved
// head nobody will deliver (master-idle §3.1), undrop puts it back. Only who
// may deliver drops (deliver's own check, may); a short SHA is resolved
// against the approved heads (undrop: the dropped ones), an ambiguous or
// unknown one refused. Exit 0 done, 1 refused, 2 a usage or read error.
func runMergeDrop(ctx context.Context, b *bus.Bus, self string, may func(string) error, args []string, out, errw io.Writer) int {
	usage := func() int {
		fmt.Fprintln(errw, "usage: merge-queue drop <head> \"<reason>\" | merge-queue undrop <head>")
		return 2
	}
	drop := args[0] == "drop"
	if (drop && (len(args) != 3 || strings.TrimSpace(args[2]) == "")) || (!drop && len(args) != 2) {
		return usage()
	}
	if drop {
		if r := strings.TrimSpace(args[2]); !health.SafeText(r) || utf8.RuneCountInString(r) > mergeDropReasonMax {
			fmt.Fprintf(errw, "merge-queue drop: the reason must be plain text of at most %d characters, with no credential\n", mergeDropReasonMax)
			return 2
		}
	}
	if err := may(self); err != nil {
		fmt.Fprintf(errw, "merge-queue %s: %v\n", args[0], err)
		return 1
	}
	var known []string
	if drop {
		vs, err := b.Verdicts(ctx, "")
		if err != nil {
			fmt.Fprintln(errw, "merge-queue drop: verdicts unavailable:", err)
			return 2
		}
		for h := range mergequeue.ApprovedHeads(vs) {
			known = append(known, h)
		}
	} else {
		ds, err := b.DroppedHeads(ctx)
		if err != nil {
			fmt.Fprintln(errw, "merge-queue undrop:", err)
			return 2
		}
		for h := range ds {
			known = append(known, h)
		}
	}
	head, why := resolveHead(strings.ToLower(strings.TrimSpace(args[1])), known)
	if why != "" {
		what := "no approved head"
		if !drop {
			what = "not dropped: no dropped head"
		}
		if why == "ambiguous" {
			what = "ambiguous: several heads"
		}
		fmt.Fprintf(errw, "merge-queue %s: %s %q\n", args[0], what, args[1])
		return 2
	}
	if drop {
		if err := b.DropHead(ctx, head, strings.TrimSpace(args[2]), self); err != nil {
			fmt.Fprintln(errw, "merge-queue drop:", err)
			return 2
		}
		fmt.Fprintf(out, "dropped %s: the stall guard no longer counts it as master's to deliver (undrop puts it back)\n", head[:7])
		return 0
	}
	if _, err := b.UndropHead(ctx, head); err != nil {
		fmt.Fprintln(errw, "merge-queue undrop:", err)
		return 2
	}
	fmt.Fprintf(out, "undropped %s\n", head[:7])
	return 0
}

// mergeDropReasonMax bounds a drop's reason (runes).
const mergeDropReasonMax = 200

// resolveHead finds the one head in known that prefix starts (at least 4
// hex characters); why is "unknown" or "ambiguous" otherwise.
func resolveHead(prefix string, known []string) (string, string) {
	if len(prefix) < 4 || len(prefix) > 40 || strings.Trim(prefix, "0123456789abcdef") != "" {
		return "", "unknown"
	}
	found := ""
	for _, h := range known {
		if strings.HasPrefix(h, prefix) {
			if found != "" && found != h {
				return "", "ambiguous"
			}
			found = h
		}
	}
	if found == "" {
		return "", "unknown"
	}
	return found, ""
}
