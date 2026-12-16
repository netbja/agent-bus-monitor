package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The one send path of the line and of the compose window (v0.16 §7), in
// three parts, so that the bus calls run in a command (busmon Charm spec,
// "Input"):
// planSend decides from the text and the state (the open-question hint, the
// broadcast warning, an unknown recipient, @all's targets), exec makes the
// bus calls, outcome reads their errors into a result and a flash.

// sendInput is what a send decides from.
type sendInput struct {
	tgt, body                string
	directed, window         bool
	known                    bool     // tgt is a registered agent (the window refuses others)
	holders                  []string // the recipients with an open ask
	targets                  []string // @all's targets
	askDraft, broadcastDraft string   // the warnings already given
	// intent and context: the compose window's mode and chip
	// (status-summary §4.2, §4.1), "" for a plain directive.
	intent, context string
	// ref: the chat's reply target, the agent's newest message to the
	// person (busmon-future §8.3); "" a directive.
	ref string
	// copyTo also gets the text, as a note that wakes nobody, once the
	// directive to tgt is sent (busmon's p, merge-ready §6: master's copy).
	copyTo string
}

// sendPlan is a send decided: held or refused with its flash, or the calls
// to make (result sendSent until they are made).
type sendPlan struct {
	result                   sendResult
	flash                    string
	flashErr                 bool
	askDraft, broadcastDraft string // the warnings after this send
	tgt, body                string
	directed                 bool
	targets                  []string // one TypedCmd each; none with notify
	notify                   bool     // a broadcast
	intent, context          string   // sent with each target's entry (TypedCmdIntent)
	ref                      string   // one named target: a reply on it (TypedReplyIntent); "" a directive
	copyTo                   string   // a note copy after the directive (sendInput.copyTo); "" none
}

func planSend(in sendInput) sendPlan {
	p := sendPlan{result: sendSent, askDraft: in.askDraft, broadcastDraft: in.broadcastDraft, tgt: in.tgt, directed: in.directed,
		intent: in.intent, context: in.context}
	if in.directed && in.tgt != "all" && in.copyTo != in.tgt {
		p.copyTo = in.copyTo
	}
	if in.directed && in.tgt != "all" {
		p.ref = in.ref
	}
	p.body = normalizeCompose(in.body)
	refuse := func(msg string) sendPlan {
		p.result, p.flash, p.flashErr = sendRefused, msg, true
		return p
	}
	if p.body == "" {
		return refuse("nothing to send")
	}
	if in.directed && in.tgt != "all" && (!bus.ValidName(in.tgt) || in.window && !in.known) {
		return refuse("unknown recipient: " + Preview(in.tgt))
	}
	if !in.directed && (in.intent != "" || in.context != "") { // a broadcast's notify carries neither: never dropped silently
		return refuse("a broadcast carries no mode or context: name a recipient, or remove the chip")
	}
	again, answer := "Enter", "Tab"
	if in.window {
		again, answer = "Ctrl+S", "Ctrl+T"
	}
	// v0.15.1 §11.5: a recipient with an open question gets one hint on the
	// first send; sending again sends, Tab (Ctrl+T in the window) answers in
	// its panel.
	if len(in.holders) > 0 && in.askDraft != draftKey(in.tgt, p.body) {
		p.askDraft = draftKey(in.tgt, p.body)
		p.result, p.flash = sendHeld, fmt.Sprintf("%s has an open question. %s: send as a message %s %s: answer in its question panel %s Esc: back to editing",
			strings.Join(in.holders, ", "), again, GlyphNone, answer, GlyphNone)
		return p
	}
	p.askDraft = ""
	if !in.directed && in.broadcastDraft != p.body {
		// Nobody reads a notify and nothing wakes for it: say so once.
		p.broadcastDraft = p.body
		p.result, p.flash, p.flashErr = sendHeld, "nobody reads a broadcast: start with @agent or @all; "+again+" again to broadcast", true
		return p
	}
	p.broadcastDraft = ""
	switch {
	case in.directed && in.tgt == "all":
		if len(in.targets) == 0 {
			return refuse("no agent to send to")
		}
		p.targets = in.targets
	case in.directed:
		p.targets = []string{in.tgt}
	default:
		p.notify = true
	}
	return p
}

// exec makes the plan's calls: every target is tried; the errors are
// index-aligned with the targets (one for a broadcast).
func (p sendPlan) exec(ctx context.Context, w busWriter, self string) []error {
	_, errs := p.execIDs(ctx, w, self)
	return errs
}

// execIDs is exec with each call's entry id, index-aligned with the errors.
func (p sendPlan) execIDs(ctx context.Context, w busWriter, self string) ([]string, []error) {
	if p.notify {
		id, err := w.TypedNotify(ctx, self, p.body)
		return []string{id}, []error{err}
	}
	ids, errs := make([]string, len(p.targets)), make([]error, len(p.targets))
	for i, a := range p.targets {
		switch {
		case p.ref != "" && len(p.targets) == 1:
			ids[i], errs[i] = w.TypedReplyIntent(ctx, self, a, p.body, p.ref, p.intent, p.context)
		case p.intent != "" || p.context != "":
			ids[i], errs[i] = w.TypedCmdIntent(ctx, self, a, p.body, p.intent, p.context)
		default:
			ids[i], errs[i] = w.TypedCmd(ctx, self, a, p.body)
		}
	}
	if p.copyTo != "" && len(p.targets) == 1 && errs[0] == nil { // the copy only after the directive went
		_, err := w.TypedCmdIntent(ctx, self, p.copyTo, p.body, bus.IntentNote, p.context)
		errs = append(errs, err)
	}
	return ids, errs
}

// outcome reads the calls' errors. Nothing sent keeps the draft (a retry is
// safe); some of @all served clears it (a retry would send them twice).
// pauseNote follows a directive's flash (a pause that could not be read).
func (p sendPlan) outcome(errs []error, pauseNote string) (sendResult, string, bool) {
	var failed []string
	var lastErr error
	for i, err := range errs {
		if err != nil {
			lastErr = err
			if i < len(p.targets) {
				failed = append(failed, p.targets[i])
			}
		}
	}
	switch {
	case lastErr != nil && (p.notify || len(failed) == len(p.targets)):
		return sendFailed, "send failed: " + Preview(lastErr.Error()), true
	case len(failed) > 0:
		return sendPartial, fmt.Sprintf("sent to %d of %d agents; failed: %s (%s)", len(p.targets)-len(failed), len(p.targets),
			strings.Join(failed, ", "), Preview(lastErr.Error())), true
	case p.copyTo != "" && len(errs) > len(p.targets) && errs[len(p.targets)] != nil:
		return sendPartial, "sent to " + p.tgt + "; the copy to " + p.copyTo + " failed (" + Preview(errs[len(p.targets)].Error()) + ")", true
	case p.notify:
		return sendSent, "broadcast sent", false
	case p.tgt == "all":
		return sendSent, fmt.Sprintf("%s sent to %d agents", modeWord(p.intent), len(p.targets)) + pauseNote, false
	}
	if p.copyTo != "" && len(errs) > len(p.targets) {
		return sendSent, modeWord(p.intent) + " sent to " + p.tgt + ", a copy to " + p.copyTo + pauseNote, false
	}
	return sendSent, modeWord(p.intent) + " sent to " + p.tgt + pauseNote, false
}
