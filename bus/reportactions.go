package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A report's suggested actions (status-summary §5.4): report --action
// <kind>:<arg>, up to three, in the entry's additive field actions. busmon
// shows them as a bar under the report and runs one only on its number key.
// open opens a page; reply sends the sender's drafted words to the sender,
// after the person's y, as a directive with human=yes and draft_by, never
// typed=yes: a drafted reply never satisfies a gate that needs the person's
// typed words (TypedApproval reads only Actionable entries).

// The two kinds.
const (
	ActionOpen  = "open"
	ActionReply = "reply"
)

// ReportActionsMax is the most actions one report carries.
const ReportActionsMax = 3

// ActionReplyMax bounds a drafted reply, in runes.
const ActionReplyMax = 200

// ReportAction is one suggested action. Label is always rebuilt from Kind
// and Arg: what a press does is what the person reads.
type ReportAction struct {
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Arg   string `json:"arg"`
}

// openArgRE is an id busmon opens: a PR (#N), a stream entry or ask id, a
// board task's name.
var openArgRE = regexp.MustCompile(`^(#\d{1,6}|\d{13}-\d{1,6}|[a-z][a-z0-9_-]{0,31})$`)

// ParseReportAction reads <kind>:<arg>: open:<id>, or reply:<text> (trimmed,
// one line of at most ActionReplyMax runes, no control character).
func ParseReportAction(s string) (ReportAction, error) {
	kind, arg, ok := strings.Cut(s, ":")
	if !ok {
		return ReportAction{}, fmt.Errorf("action %q: want open:<id> or reply:<text>", s)
	}
	switch kind {
	case ActionOpen:
		if !openArgRE.MatchString(arg) {
			return ReportAction{}, fmt.Errorf("action open:%s: want a PR (#N), an entry or ask id, or a task", arg)
		}
		return ReportAction{Label: "open " + arg, Kind: ActionOpen, Arg: arg}, nil
	case ActionReply:
		arg = strings.TrimSpace(arg)
		switch {
		case arg == "":
			return ReportAction{}, errors.New("action reply: the text is empty")
		case !utf8.ValidString(arg) || strings.ContainsFunc(arg, replyHidden):
			return ReportAction{}, errors.New("action reply: one line, no control, separator or format character")
		case utf8.RuneCountInString(arg) > ActionReplyMax:
			return ReportAction{}, fmt.Errorf("action reply: at most %d characters", ActionReplyMax)
		}
		return ReportAction{Label: `reply "` + arg + `"`, Kind: ActionReply, Arg: arg}, nil
	}
	return ReportAction{}, fmt.Errorf("action %q: the kinds are open and reply", s)
}

// replyHidden is a rune a reply's one line must not hold: a control
// character, a line or paragraph separator (U+2028, U+2029: a second line
// that is not a newline), or a format character (a bidi override or a
// zero-width one, which can make the text read as other words; reviewer-codex).
func replyHidden(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Cf)
}

// encodeReportActions checks actions again and writes the field.
func encodeReportActions(actions []ReportAction) (string, error) {
	if len(actions) > ReportActionsMax {
		return "", fmt.Errorf("at most %d actions", ReportActionsMax)
	}
	out := make([]ReportAction, 0, len(actions))
	for _, a := range actions {
		c, err := ParseReportAction(a.Kind + ":" + a.Arg)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

// Actions are a report's suggested actions: each checked as if new (its
// label rebuilt), one that is not dropped, the first ReportActionsMax kept.
// Event stays comparable: it holds the field as written.
func (e Event) Actions() []ReportAction {
	if e.Kind != "report" {
		return nil
	}
	return parseReportActions(e.RawActions)
}

func parseReportActions(raw string) []ReportAction {
	if raw == "" {
		return nil
	}
	var in []ReportAction
	if json.Unmarshal([]byte(raw), &in) != nil {
		return nil
	}
	var out []ReportAction
	for _, a := range in {
		if c, err := ParseReportAction(a.Kind + ":" + a.Arg); err == nil && len(out) < ReportActionsMax {
			out = append(out, c)
		}
	}
	return out
}

// DraftReply is the person's press of a report's reply action: from (the
// person) to target (the report's sender) with text the sender drafted, on
// ref (the report). human=yes and draft_by mark it as the person's press of
// another's words; it is never typed=yes.
func (b *Bus) DraftReply(ctx context.Context, from, target, text, draftBy, ref string) (string, error) {
	if !ValidName(from) || !ValidName(draftBy) {
		return "", fmt.Errorf("invalid sender %q or drafter %q", from, draftBy)
	}
	if draftBy != target { // the sender's own words, sent back to the sender (reviewer-codex)
		return "", fmt.Errorf("a drafted reply goes to its drafter: %s drafted it, not %s", draftBy, target)
	}
	if !validStreamID(ref) {
		return "", fmt.Errorf("invalid report id %q", ref)
	}
	if _, err := ParseReportAction(ActionReply + ":" + text); err != nil {
		return "", err
	}
	id, err := b.cmd(ctx, from, target, CmdDirective, ref, strings.TrimSpace(text), map[string]interface{}{"human": "yes", "draft_by": draftBy})
	if err != nil {
		return "", err
	}
	b.AuditAfter(ctx, AuditEntry{Action: ActionReply, Actor: from, Human: "yes", Target: target, Ref: ref, Outcome: AuditOK, Detail: "draft by " + draftBy})
	return id, nil
}

// AuditOpen records the person's press of a report's open action (§5.4):
// by, the report's id, the id it opened. Opening reads only; the line is
// the trail of what the person pressed.
func (b *Bus) AuditOpen(ctx context.Context, by, reportID, arg string) error {
	if !ValidName(by) || !validStreamID(reportID) || !openArgRE.MatchString(arg) {
		return fmt.Errorf("audit open: invalid press by %q of %q on %q", by, arg, reportID)
	}
	_, err := b.Audit(ctx, AuditEntry{Action: ActionOpen, Actor: by, Human: "yes", Target: arg, Ref: reportID, Outcome: AuditOK})
	return err
}
