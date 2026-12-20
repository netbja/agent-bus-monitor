package main

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/history"
)

const showUsage = "usage: show <id>"

// showID is a full stream id: <ms>-<seq>. A bare millisecond is refused, as
// is anything that could be read as a flag.
var showID = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,20}$`)

// runShow is agentbus show <id> (context-economy §8.3): one entry, whole,
// from what history reads (historyRead: the archive of the id's day on this
// host, then the live streams). Its stream, kind and time; who sent it and
// to whom; its ref, task, subject, head and decision when it has them; then
// its full text (a report's or a ledger entry's full, a cmd's command).
// Exit 1 when no stream holds the id.
func runShow(args []string, d historyDeps, stdout, stderr io.Writer) int {
	if len(args) != 1 || !showID.MatchString(args[0]) {
		fmt.Fprintln(stderr, showUsage)
		return 2
	}
	id := args[0]
	at := idTime(id)
	found := 0
	for _, e := range historyRead(d, at, at, 0, stderr) {
		if e.ID != id || e.Stream == history.GapStream {
			continue
		}
		if found > 0 {
			fmt.Fprintln(stdout)
		}
		found++
		fmt.Fprint(stdout, showEntry(e, d.Loc))
	}
	if found == 0 {
		fmt.Fprintf(stderr, "no entry %s in the archive on this host or the live streams\n", id)
		return 1
	}
	return 0
}

// showEntry is one entry as show prints it.
func showEntry(e history.Entry, loc *time.Location) string {
	f := e.F
	var from, to, text string
	switch e.Stream {
	case "cmd":
		from, to, text = f["from"], f["target"], f["command"]
	case "report":
		from, to, text = f["agent"], f["to"], f["message"]
	case "verdicts":
		from, to, text = f["reviewer"], f["author"], f["message"]
	default:
		var who string
		who, text = history.WhoText(e)
		from = strings.SplitN(who, " → ", 2)[0]
	}
	if f["full"] != "" { // the whole text, where the preview was cut
		text = f["full"]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s  %s\n", e.ID, e.Stream, history.Kind(e), history.At(e).In(loc).Format("Mon 01-02 15:04"))
	for _, kv := range [][2]string{{"from", from}, {"to", to}, {"ref", f["ref"]}, {"task", f["task"]}, {"subject", f["subject"]}, {"head", f["head"]}, {"decision", f["decision"]}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s: %s\n", kv[0], showSafe(kv[1]))
		}
	}
	fmt.Fprintf(&b, "\n%s\n", showSafe(text))
	return b.String()
}

// showSafe keeps a text's newlines and tabs and every printable rune, and
// writes each other control rune and each bidi control as a visible escape
// (\x1b, ‮), so a body cannot drive the terminal or reorder the lines
// that follow it.
func showSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x80 && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
