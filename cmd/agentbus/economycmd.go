package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/economy"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// agentbus economy (context-economy §5): read-only, run on the project's
// host by the person or master. It reads the sessions {p}:sessions records
// for this project (Claude Code transcripts under the client's own
// directory, Codex rollouts under its own), the board's requests, the verdict
// ledger and the bus history, and prints counts, sizes, role names, task ids,
// entry types and command classes: never a body, a tool result, a prompt or
// a command line (§5.4). It writes nothing to the broker or the repository.

const economyUsage = "usage: economy [--since 7d] [--by role|task|type] [--top 10] [--json]"

// economyReader is what the measure reads from the broker (a *bus.Bus).
type economyReader interface {
	Sessions(ctx context.Context) (map[string]bus.SessionRecord, error)
	Agents(ctx context.Context) (map[string]bus.AgentSnapshot, error)
	Board(ctx context.Context) (map[string]bus.BoardEntry, error)
	VerdictsSince(ctx context.Context, ms int64, count int64) ([]bus.Verdict, error)
}

type economyDeps struct {
	Bus        economyReader
	History    func(ctx context.Context, since time.Time) ([]history.Entry, error)
	Now        func() time.Time
	ClaudeRoot string // ~/.claude/projects: "" reads no transcript
	CodexRoot  string // $CODEX_HOME/sessions: "" reads no rollout
	Open       func(path string) (io.ReadCloser, error)
}

func realEconomyDeps(b *bus.Bus, host, project string, stderr io.Writer) economyDeps {
	return economyDeps{
		Bus:        b,
		History:    economyHistory(realHistoryDeps(host, project), stderr),
		Now:        time.Now,
		ClaudeRoot: clientRoots().claude,
		CodexRoot:  clientRoots().codex,
		Open:       func(p string) (io.ReadCloser, error) { return os.Open(p) },
	}
}

// economyHistory reads the bus history for the measure: the archive's days
// since then, from the archive the project's id names on that broker (a
// --test-broker reads the live streams only, said on stderr), merged with
// the live streams.
func economyHistory(hd historyDeps, stderr io.Writer) func(ctx context.Context, since time.Time) ([]history.Entry, error) {
	return func(ctx context.Context, since time.Time) ([]history.Entry, error) {
		var archive []history.Entry
		a, err := history.Open(ctx, hd.Dir, hd.ProjectID)
		if err != nil {
			fmt.Fprintln(stderr, "economy: "+archiveNotRead(err))
		}
		if archive, _, err = a.ReadDays(since, time.Now(), 512<<20); err != nil {
			return nil, err
		}
		live, err := hd.Live(ctx)
		if err != nil {
			return nil, err
		}
		return history.Merge(archive, live), nil
	}
}

// roots are the clients' own directories: Claude Code's projects and
// Codex's sessions ($CLAUDE_CONFIG_DIR, $CODEX_HOME, else under home).
type roots struct{ claude, codex string }

func clientRoots() roots {
	home, _ := os.UserHomeDir()
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	return roots{claude: filepath.Join(claude, "projects"), codex: filepath.Join(codex, "sessions")}
}

func runEconomy(ctx context.Context, args []string, d economyDeps, stdout, stderr io.Writer) int {
	args, asJSON := extractBool(args, "--json")
	args, sinceS := extractFlag(args, "--since")
	args, by := extractFlag(args, "--by")
	args, topS := extractFlag(args, "--top")
	if len(args) > 0 || (by != "" && by != "role" && by != "task" && by != "type") {
		fmt.Fprintln(stderr, economyUsage)
		return 64
	}
	since := 7 * 24 * time.Hour
	if sinceS != "" {
		var err error
		if since, err = parseSince(sinceS); err != nil {
			fmt.Fprintln(stderr, "economy: --since: "+err.Error()+"\n"+economyUsage)
			return 64
		}
	}
	top := 10
	if topS != "" {
		n, err := strconv.Atoi(topS)
		if err != nil || n < 0 {
			fmt.Fprintln(stderr, "economy: --top takes a count\n"+economyUsage)
			return 64
		}
		top = n
	}
	now := d.Now()
	from := now.Add(-since)
	src, err := economySources(ctx, d, from, now)
	if err != nil {
		fmt.Fprintln(stderr, "economy: "+err.Error())
		return 1
	}
	rep := economy.Measure(src, from, now, top)
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", " ")
		if err := enc.Encode(rep); err != nil {
			return 1
		}
		return 0
	}
	printEconomy(stdout, rep, by)
	return 0
}

// economySources reads the measure's sources. A session is read only when
// {p}:sessions records it and its id is valid; its files are found under
// the client's own directory (tokens.SessionFiles), its main transcript
// only (a subagent's is another context). A task's session is a claim that
// Measure checks against the record (§5.2); no path is built from it.
func economySources(ctx context.Context, d economyDeps, from, to time.Time) (economy.Sources, error) {
	var src economy.Sources
	recs, err := d.Bus.Sessions(ctx)
	if err != nil {
		return src, fmt.Errorf("sessions: %w", err)
	}
	src.Recorded = map[string]string{}
	unread := map[economy.Unread]bool{}
	for id, rec := range recs {
		if !bus.ValidSessionID(id) || !bus.ValidName(rec.Agent) {
			continue
		}
		src.Recorded[id] = rec.Agent
		if time.UnixMilli(rec.Last).Before(from) {
			continue
		}
		if u := unreadClient(rec.Client); u != "" {
			unread[economy.Unread{Role: rec.Agent, Client: u}] = true
			continue
		}
		s := economy.Session{ID: id, Agent: rec.Agent, Client: rec.Client}
		if rec.Client == "codex" && d.CodexRoot != "" {
			files, err := tokens.CodexSessionFiles(d.CodexRoot, id) // by start date: the running total in order
			if err != nil {
				continue
			}
			var cs economy.CodexSession
			for _, f := range files {
				if lg, err := readLog(d, f, cs.Read); err == nil {
					s.Log = appendLog(s.Log, lg)
				}
			}
		}
		if rec.Client != "codex" && d.ClaudeRoot != "" {
			if s.Client == "" {
				s.Client = "claude"
			}
			files, err := tokens.SessionFiles(d.ClaudeRoot, id)
			if err != nil {
				continue
			}
			for _, f := range files {
				if strings.Contains(f, string(filepath.Separator)+"subagents"+string(filepath.Separator)) {
					continue
				}
				if lg, err := readLog(d, f, economy.ReadClaude); err == nil {
					s.Log = appendLog(s.Log, lg)
				}
			}
		}
		src.Sessions = append(src.Sessions, s)
	}
	// Kimi, Grok and agy prove no session, so none is recorded for them: the
	// roles that run them now come from the agents' snapshots.
	agents, err := d.Bus.Agents(ctx)
	if err != nil {
		return src, fmt.Errorf("agents: %w", err)
	}
	for name, a := range agents {
		if u := unreadClient(a.Client); u != "" && bus.ValidName(name) {
			unread[economy.Unread{Role: name, Client: u}] = true
		}
	}
	src.Unread = slices.SortedFunc(maps.Keys(unread), func(a, b economy.Unread) int {
		return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.Client, b.Client))
	})
	verdicts, err := d.Bus.VerdictsSince(ctx, from.UnixMilli(), 100000)
	if err != nil {
		return src, fmt.Errorf("verdicts: %w", err)
	}
	rounds := map[string]map[string]bool{} // subject → its challenges' refs
	verdictOf := map[[2]string]bus.Verdict{}
	for _, v := range verdicts {
		if v.Ref == "" {
			continue
		}
		if rounds[v.Subject] == nil {
			rounds[v.Subject] = map[string]bool{}
		}
		rounds[v.Subject][v.Ref] = true
		verdictOf[[2]string{v.Reviewer, v.Ref}] = v
	}
	board, err := d.Bus.Board(ctx)
	if err != nil {
		return src, fmt.Errorf("board: %w", err)
	}
	for id, e := range board {
		r := e.Request
		if r == nil || r.AcceptedAt == 0 {
			continue
		}
		end := to
		if r.RespondedAt > 0 {
			end = time.UnixMilli(r.RespondedAt)
		}
		start := time.UnixMilli(r.AcceptedAt)
		if end.Before(from) || !bus.ValidName(r.Target) {
			continue
		}
		w := economy.Window{Task: id, Agent: r.Target, From: start, To: end, Rounds: len(rounds[id])}
		if r.AcceptedBy != nil {
			w.Session = r.AcceptedBy.Session
		}
		src.Windows = append(src.Windows, w)
	}
	resolved := map[[2]string]bool{}
	review := func(e history.Entry, at time.Time) { // a reviewer's window, to its verdict on this challenge: Measure clips it
		k := [2]string{e.F["target"], e.F["ref"]}
		v, ok := verdictOf[k]
		if !ok || resolved[k] || e.Stream != "cmd" || e.F["type"] != bus.CmdChallenge || !bus.ValidName(v.Reviewer) {
			return
		}
		resolved[k] = true
		src.Windows = append(src.Windows, economy.Window{Task: v.Subject, Agent: v.Reviewer, From: at, To: time.UnixMilli(v.TS), Reviewer: true, Rounds: 1})
	}
	entries, err := d.History(ctx, from.Add(-reviewLookback))
	if err != nil {
		return src, fmt.Errorf("history: %w", err)
	}
	for _, e := range entries {
		at := history.At(e)
		if at.After(to) {
			continue
		}
		if !at.Before(from) {
			src.Entries = append(src.Entries, economyEntry(e, at))
		}
		review(e, at)
	}
	if len(resolved) < len(verdictOf) { // a verdict in range whose challenge lies past the lookback: read once more, for it alone (reviewer-codex r2)
		older, err := d.History(ctx, time.Time{})
		if err != nil {
			return src, fmt.Errorf("history: %w", err)
		}
		for _, e := range older {
			review(e, history.At(e))
		}
	}
	for k, v := range verdictOf { // its challenge gone from the history: its start is unknown, and the review not counted.
		// A ref proves no time: --ref lets the caller choose one (reviewer-codex r4).
		if !resolved[k] && bus.ValidName(v.Reviewer) {
			src.ReviewsWithoutStart++
		}
	}
	return src, nil
}

// unreadClient is the name of a client whose log economy does not read
// ("other" when this build does not know it), "" for one it reads. A record
// with no client is an old one, Claude Code's.
func unreadClient(client string) string {
	switch client {
	case "", "claude", "claude-code", "codex":
		return ""
	case "kimi-cli", "grok", "agy":
		return client
	}
	return "other"
}

// reviewLookback is how far before the measure a challenge is looked for in
// the first read: a review challenged before --since whose verdict falls
// inside it (reviewer-codex r1). Its hours are clipped to the measure. An
// older challenge costs a second read of the whole history (same byte cap);
// one pruned from it leaves its review uncounted, and said so.
const reviewLookback = 7 * 24 * time.Hour

func readLog(d economyDeps, path string, read func(io.Reader) (economy.Log, error)) (economy.Log, error) {
	f, err := d.Open(path)
	if err != nil {
		return economy.Log{}, err
	}
	defer f.Close()
	return read(f)
}

// appendLog is a session's log with one more file's.
func appendLog(a, b economy.Log) economy.Log {
	a.Requests = append(a.Requests, b.Requests...)
	a.Tools = append(a.Tools, b.Tools...)
	a.Compactions = append(a.Compactions, b.Compactions...)
	a.Wakes = append(a.Wakes, b.Wakes...)
	a.Calls = append(a.Calls, b.Calls...)
	return a
}

// economyEntry is a history entry as the measure counts it: its type, who
// wrote it and to whom, its fields' bytes. Names that are not ValidName are
// dropped.
func economyEntry(e history.Entry, at time.Time) economy.Entry {
	f := e.F
	out := economy.Entry{At: at, Type: e.Stream}
	switch e.Stream {
	case "cmd":
		out.Type, out.From, out.To = "cmd, "+f["type"], f["from"], f["target"]
	case "report":
		out.From, out.To = f["agent"], f["to"]
	case "status":
		out.From = f["agent"]
	case "verdicts":
		out.From, out.To = f["reviewer"], f["author"]
	case "notify":
		out.From = f["from"]
	}
	if !bus.ValidName(out.From) {
		out.From = ""
	}
	if !bus.ValidName(out.To) {
		out.To = ""
	}
	if !bus.ValidName(strings.TrimPrefix(out.Type, "cmd, ")) {
		out.Type = "cmd, other"
	}
	for _, v := range f {
		out.Bytes += int64(len(v))
	}
	return out
}

// economyCell is a text cell as the terminal may show it (§5.4, security
// S1): line breaks as the brief drain escapes them, then every other control
// or format rune (ESC, BEL, C1, a bidi override) as \xNN or \uNNNN. A
// verdict subject is free text an agent chose.
func economyCell(s string) string {
	var b strings.Builder
	for _, r := range briefEscaper.Replace(s) {
		switch {
		case r < 0x100 && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unreadLog is what stands for the figures of a role whose client's log is
// not read (bus-ease §3).
const unreadLog = "unknown: this client's log is not read"

// printPipes prints, per role, the shell calls that run agentbus and how
// many pipe it, by what follows; agentbus run apart.
func printPipes(w io.Writer, rows []economy.PipeRow) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(w, "\nPIPED\tbus calls\tpiped\t%s\trun calls\trun piped\tcalls not read\n", strings.Join(economy.PipeNames, "\t"))
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%d\t%d", economyCell(r.Role), r.Calls, r.Piped)
		for _, n := range economy.PipeNames {
			fmt.Fprintf(w, "\t%d", r.By[n])
		}
		fmt.Fprintf(w, "\t%d\t%d\t%d\n", r.RunCalls, r.RunPiped, r.NotRead)
	}
}

// printEconomy prints §5.3's tables (one with --by) and the ranking. A task
// id is printed through the brief drain's escaper (§5.4).
func printEconomy(w io.Writer, rep economy.Report, by string) {
	k := func(n float64) string {
		switch {
		case n >= 1e9:
			return fmt.Sprintf("%.2fG", n/1e9)
		case n >= 1e6:
			return fmt.Sprintf("%.1fM", n/1e6)
		case n >= 1e3:
			return fmt.Sprintf("%.0fk", n/1e3)
		}
		return fmt.Sprintf("%.0f", n)
	}
	fmt.Fprintf(w, "economy %s to %s · cache read %s\n", rep.From.Format("2006-01-02 15:04"), rep.To.Format("2006-01-02 15:04"), k(float64(rep.CacheRead)))
	if rep.ReviewsWithoutStart > 0 {
		fmt.Fprintf(w, "%d review(s) in range not counted: the challenge is gone from the history and its ref holds no time\n", rep.ReviewsWithoutStart)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if by == "" || by == "role" {
		fmt.Fprintln(tw, "\nROLE\tsessions\trequests\tboot\tctx p50\tctx p90\tctx max\tcache read\twakes\treq/wake\tcompactions")
		for _, r := range rep.Roles {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%d\t%.1f\t%d\n", economyCell(r.Role), r.Sessions, r.Requests, k(float64(r.Boot)), k(float64(r.P50)),
				k(float64(r.P90)), k(float64(r.Max)), k(float64(r.CacheRead)), r.Wakes, r.PerWake, r.Compactions)
		}
		tw.Flush() // the sentence below is no column
		for _, u := range rep.Unread {
			fmt.Fprintf(w, "%s  %s (%s)\n", economyCell(u.Role), unreadLog, u.Client)
		}
		printPipes(tw, rep.Pipes)
	}
	if by == "" || by == "task" {
		fmt.Fprintln(tw, "\nTASK\trole\thours\trequests\tcontext\toutput\tbus read\trounds")
		for _, t := range rep.Tasks {
			id := economyCell(t.Task)
			if t.Shared {
				id += " ~"
			}
			if t.NotProved {
				fmt.Fprintf(tw, "%s\t%s\tsession not proved\t\t\t\t\t\n", id, economyCell(t.Role))
				continue
			}
			if t.Unread {
				fmt.Fprintf(tw, "%s\t%s\t%.1f\tunknown\tunknown\tunknown\tunknown\t%d\n", id, economyCell(t.Role), t.Hours, t.Rounds)
				continue
			}
			fmt.Fprintf(tw, "%s\t%s\t%.1f\t%s\t%s\t%s\t%s\t%d\n", id, economyCell(t.Role), t.Hours, k(t.Requests), k(t.Context), k(t.Output), k(t.BusRead), t.Rounds)
		}
		for _, r := range rep.Roles {
			if r.NoTask && r.Wakes > 0 {
				fmt.Fprintf(tw, "per wake\t%s\t\t%.1f\t%s\t\t\t\n", economyCell(r.Role), r.PerWake, k(float64(r.CacheRead)/float64(r.Wakes)))
			}
		}
	}
	if by == "" || by == "type" {
		fmt.Fprintln(tw, "\nTYPE\trole\twritten\tbytes\taddressed\tbytes\tread")
		for _, t := range rep.Types {
			read := k(float64(t.ReadBytes))
			if t.Unread {
				read = "unknown"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%d\t%s\t%s\n", economyCell(t.Type), economyCell(t.Role), t.Written, k(float64(t.WrittenBytes)), t.Addressed, k(float64(t.AddressedBytes)), read)
		}
	}
	if len(rep.Top) > 0 {
		fmt.Fprintln(tw, "\nSOURCE\tcarried\tfresh bytes\tshare of cache read")
		for _, s := range rep.Top {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%.1f%%\n", economyCell(s.Source), k(float64(s.Carried)), k(float64(s.Fresh)), 100*s.Share)
		}
	}
	tw.Flush()
}
