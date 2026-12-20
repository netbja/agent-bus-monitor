package bus

import (
	"context"
	"fmt"
	"regexp"
)

// A person's entry may carry an intent (status-summary §4.2, §4.3, spec
// docs/superpowers/specs/2026-11-27-status-summary-design.md): a question
// asks for an answer only, a note is read at the next wake. Both are typed
// (the person typed them), and neither grants authority or starts tracked
// work: every check that grants authority from typed=yes asks Actionable.

const (
	IntentNote     = "note"
	IntentQuestion = "question"
	// IntentUnknown is any other value present, an empty one included: a
	// typo or a future value is never read as "no intent" (fails closed,
	// unlike Needs, which only labels).
	IntentUnknown = "unknown"
)

// intentOf reads field intent: "" only when the field is absent.
func intentOf(fields map[string]string) string {
	v, ok := fields["intent"]
	switch {
	case !ok:
		return ""
	case v == IntentNote || v == IntentQuestion:
		return v
	}
	return IntentUnknown
}

// IntentOf is intentOf for a raw entry's fields (history's archive lines).
func IntentOf(fields map[string]string) string { return intentOf(fields) }

var contextRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}:[A-Za-z0-9][A-Za-z0-9._#-]{0,127}$`)

// ValidContext is a chip's <kind>:<id> (status-summary §4.1): a kind like a
// name, an id of letters, digits and ._#- only.
func ValidContext(s string) bool { return contextRE.MatchString(s) }

// Actionable: the person typed it, and it has no intent field at all (a
// known, unknown or empty-but-present intent makes it false). It is the one
// test for authority from typed=yes; Typed alone is for display and the
// person's words.
func (e Event) Actionable() bool { return e.Typed && e.Intent == "" }

// IntentTags are the marks an entry's line carries where an agent may read
// it alone (subscribe --brief, thread, history): a prefix for its intent and
// draft, a suffix for its context.
func IntentTags(intent, context, draftBy string) (prefix, suffix string) {
	switch intent {
	case IntentNote:
		prefix = "[note] "
	case IntentQuestion:
		prefix = "[question: answer only] "
	case IntentUnknown:
		prefix = "[unknown intent: answer only] "
	}
	if draftBy != "" {
		prefix += "[draft by " + draftBy + "] "
	}
	if context != "" {
		suffix = " [context " + context + "]"
	}
	return prefix, suffix
}

// TypedCmdIntent is TypedCmd with the person's mode (§4.2): intent ""
// (a directive), IntentQuestion (the same directive, intent=question) or
// IntentNote (intent=note and wake=no: read at the next wake); context is
// a chip's <kind>:<id>, "" none. Anything else writes nothing.
func (b *Bus) TypedCmdIntent(ctx context.Context, from, target, command, intent, context string) (string, error) {
	extra, err := typedFields(from, intent, context)
	if err != nil {
		return "", err
	}
	return b.cmd(ctx, from, target, CmdDirective, "", command, extra)
}

// TypedReplyIntent is TypedCmdIntent as a reply on ref, a stream id: the
// chat's answer to the agent's newest message to the person (busmon-future
// §8.3), so it counts as the answer to that message. Anything else writes nothing.
func (b *Bus) TypedReplyIntent(ctx context.Context, from, target, command, ref, intent, context string) (string, error) {
	extra, err := typedFields(from, intent, context)
	if err != nil {
		return "", err
	}
	if !validStreamID(ref) {
		return "", fmt.Errorf("invalid reply ref %q (want a stream id)", ref)
	}
	return b.cmd(ctx, from, target, CmdReply, ref, command, extra)
}

// typedFields are a typed entry's fields: human and typed, the mode and the
// chip; an error for a bad sender, mode or chip.
func typedFields(from, intent, context string) (map[string]interface{}, error) {
	if !ValidName(from) {
		return nil, fmt.Errorf("invalid sender %q", from)
	}
	extra := map[string]interface{}{"human": "yes", "typed": "yes"}
	switch intent {
	case "":
	case IntentQuestion:
		extra["intent"] = intent
	case IntentNote:
		extra["intent"], extra["wake"] = intent, "no"
	default:
		return nil, fmt.Errorf("invalid intent %q (want question or note)", intent)
	}
	if context != "" {
		if !ValidContext(context) {
			return nil, fmt.Errorf("invalid context %q (want <kind>:<id>)", context)
		}
		extra["context"] = context
	}
	return extra, nil
}
