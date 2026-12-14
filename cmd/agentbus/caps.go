package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// capWarnSink prints CheckBody's line on w once per type (the text before
// the first ':'): a verdict checks its ledger text and its cmd, one verdict.
func capWarnSink(w io.Writer) func(string) {
	seen := map[string]bool{}
	return func(line string) {
		label, _, _ := strings.Cut(line, ":")
		if seen[label] {
			return
		}
		seen[label] = true
		fmt.Fprintln(w, line)
	}
}

// relayedCapCheck measures a reviewer's relayed body as the relay will
// (bus.planVerdict, planReply, planReport), here, and prints the line on
// errw, the command's own stderr (the relay runs in the dispatcher).
func relayedCapCheck(ctx context.Context, verb string, args map[string]string, errw io.Writer) error {
	old := bus.CapWarn
	bus.CapWarn = capWarnSink(errw)
	defer func() { bus.CapWarn = old }()
	switch verb {
	case "verdict":
		msg := args["decision"]
		if args["message"] != "" {
			msg += ": " + args["message"]
		}
		return bus.CheckBody(ctx, bus.CapVerdict, "verdict", msg, false)
	case "reply":
		return bus.CheckBody(ctx, bus.CapDirective, "reply", args["message"], false)
	case "report":
		return bus.CheckBody(ctx, bus.CapReport, "report", args["message"], false)
	}
	return nil
}
