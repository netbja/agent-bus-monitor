package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/attention"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// For you (busmon Charm spec, decision 2): one list of what waits on the
// person, ranked, oldest first within a rank. Every other surface is a named
// subset of it (decisions, unreadItems), so they can never disagree.

// The ranks are attention's (status-summary §3.2): the broker-only ones are
// built there, rankReport and rankUnread here, from this busmon's marks.
const (
	rankAsk    = attention.RankAsk
	rankHealth = attention.RankHealth
	rankWait   = attention.RankWait
	rankGate   = attention.RankGate
	rankReport = attention.RankReport
	rankMerge  = attention.RankMerge
	rankUnread = attention.RankUnread
)

// forYou is the list: attention's items from the snapshot, then this
// busmon's report and unread rows and the folds (foldLines). The "for you"
// hint (forYouHint) is not a rank: it stays a flag on the agent's row.
func forYou(s snapshot, feed []feedLine) []attentionItem { return forYouAt(s, feed, time.Now()) }

// forYouAt is forYou with the merges that are with master at now left out,
// before the folds: a line that names one is then a row of its own.
func forYouAt(s snapshot, feed []feedLine, now time.Time) []attentionItem {
	var out []attentionItem
	for _, it := range attention.Items(attentionInputs(s), time.Now()) {
		out = append(out, fromAttention(s, it))
	}
	out = foldLines(s, feed, s.mergeYes.asks(out, s.mergeQ, now))
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Rank != b.Rank {
			return a.Rank < b.Rank
		}
		if a.At.IsZero() != b.At.IsZero() { // an undated item (a gate whose ref is not a stream id) last
			return b.At.IsZero()
		}
		if !a.At.Equal(b.At) {
			return a.At.Before(b.At)
		}
		return a.Key < b.Key
	})
	return out
}

// attentionInputs are the snapshot's broker reads, as attention reads them.
// busmon's default identity is no person.
func attentionInputs(s snapshot) attention.Inputs {
	in := attention.Inputs{Person: s.person, Asks: s.asks, PersonGates: s.personGates,
		Health: s.guardianHealth, HealthNow: s.guardianNow, Dispatch: s.dispatch,
		MergeRead: s.mergeQRead, Merge: s.mergeQ, MergeErr: s.mergeQErr,
		Agents: make(map[string]attention.Agent, len(s.agents))}
	if in.Person == defaultHuman {
		in.Person = ""
	}
	for n, a := range s.agents {
		in.Agents[n] = attnAgent(a)
	}
	return in
}

// attnAgent is an agent's broker facts, as attention judges them.
func attnAgent(a *agentState) attention.Agent {
	return attention.Agent{State: a.state, Message: a.message, StateAt: a.stateAt, OpenAsk: a.openAsk,
		AnsweredAt: a.answeredAt, StuckAfter: a.stuckAfter, Gates: a.gates, Obs: attnObs(a), JudgedAt: a.judgedAt}
}

func attnObs(a *agentState) attention.Obs {
	return attention.Obs{State: a.obsState, OwnPID: a.obsOwnPID, Prompt: a.obsPrompt, At: a.obsAt,
		Since: a.obsSince, ScreenSince: a.obsScreenSince}
}

// fromAttention is busmon's row of an attention item: a stuck screen and a
// prompt in busmon's words (the age, the local trust folder), a merge's text
// made safe to draw.
func fromAttention(s snapshot, it attention.Item) attentionItem {
	r := attentionItem{Rank: it.Rank, Key: it.Key, Agent: it.Agent, Text: it.Text, At: it.At, AskID: it.AskID,
		Count: it.Count, By: it.By, Head: it.Head, Branch: it.Branch,
		Number: it.Number, Title: it.Title, Ready: it.Ready, Reasons: it.Reasons}
	switch {
	case it.Kind == attention.KindStuck:
		r.Text = stuckWords(s.agents[it.Agent])
	case it.Kind == attention.KindPrompt:
		r.Text = blockedWords
		if a := s.agents[it.Agent]; a.trustFolder != "" {
			r.Text = blockedWords + ": " + trustPromptText(a.client, a.trustFolder) // the words first, then what it asks
		}
	case it.Rank == rankMerge:
		r.Text = Preview(it.Text)
	}
	return r
}

// foldLines adds the feed's lines to the targets' items (triage-dedupe §2,
// §3; the person's §7 answers): a line naming exactly one live target (a
// merge item by #<n>, PR <n> or its branch, an ask by its id, a waiting
// agent by its own newest report) attaches to it; a report is an item only
// with --needs (answer: until the person writes to its sender; read: until
// read), its own when it names no single live target, replaced by the same
// sender's newer one naming the same targets (one to read never replaces an
// open question: chat-answer-closes); any other unread line for the
// person stays its own row, as before.
func foldLines(s snapshot, feed []feedLine, out []attentionItem) []attentionItem {
	tg := liveTargets(out)
	newest := map[string]string{} // agent -> its newest report's id
	for _, fl := range feed {
		if !fl.sep && fl.ev.Kind == "report" {
			newest[fl.ev.Agent] = fl.ev.ID
		}
	}
	own := map[string]int{} // sender and targets -> its own report item
	for _, fl := range feed {
		if fl.sep {
			continue
		}
		unread := fl.mark == markUnread
		if i, ok := tg.asks[fl.ev.ID]; ok && fl.ev.Type == bus.CmdAsk {
			out[i].Unread = out[i].Unread || unread // listed once: the ask's row carries the mark
			out[i].Held = append(out[i].Held, lineIDs(fl)...)
			continue
		}
		report := fl.ev.Kind == "report" || len(fl.personNotices) > 0
		if !report {
			if _, _, ok := reportSubject(fl.ev.Message); ok && fl.ev.Kind == "cmd" {
				report = true // a notice whose report is not at hand
			}
		}
		needs := lineNeeds(fl)
		if fl.ev.Kind == "report" { // a waiting agent's own newest report is its wait's
			if i, ok := tg.waits[fl.ev.Agent]; ok && newest[fl.ev.Agent] == fl.ev.ID {
				out[i].Unread = out[i].Unread || unread
				out[i].Held = append(out[i].Held, lineIDs(fl)...)
				if foldsInto(fl, tg, newest) == i {
					out[i].Needs = needs
				}
				continue
			}
		}
		switch {
		case report && needs == "": // Activity only (§3), attached to every item it names (reviewer-codex)
			if unread {
				for _, i := range tg.named(lineFullText(fl)) {
					out[i].Unread = true
				}
			}
			continue
		case report && needs == bus.NeedsRead && !unread:
			continue
		case report && needs == bus.NeedsAnswer && fl.answered: // replied to from its page (reviewer-codex)
			continue
		case !report && !unread:
			continue
		}
		ids := []string{fl.ev.ID}
		if len(fl.personNotices) > 0 { // one row per report, holding every notice to the person
			ids = fl.personNotices
		}
		named := tg.named(lineFullText(fl))
		if len(named) == 1 {
			i := named[0]
			out[i].Unread = out[i].Unread || unread
			out[i].Held = append(out[i].Held, lineIDs(fl)...)
			if foldsInto(fl, tg, newest) == i && out[i].Needs != bus.NeedsAnswer { // a later read never hides an open question
				out[i].Needs = needs
			}
			continue
		}
		text := fl.ev.Message
		if report {
			text = lineHeadline(fl.ev) // a report notice reads as its report's headline (report-one-row §4)
		} else if sub, _, ok := reportSubject(text); ok {
			text = sub
		}
		if !report {
			out = append(out, attentionItem{Rank: rankUnread, Key: unreadKey(fl), Agent: sender(fl.ev),
				Text: text, At: fl.at, EventID: ids[0], IDs: ids, Held: lineIDs(fl)})
			continue
		}
		reportID := lineReportID(fl)
		it := attentionItem{Rank: rankReport, Key: "report:" + reportID, Agent: sender(fl.ev), Text: text, At: fl.at, Task: fl.ev.Task,
			EventID: ids[0], IDs: ids, Needs: needs, Unread: unread, Held: lineIDs(fl), Bar: actionBarText(shownActions(fl.ev))}
		sig := sender(fl.ev) + "|" + fmt.Sprint(named)
		if j, ok := own[sig]; ok && needs == bus.NeedsRead && out[j].Needs == bus.NeedsAnswer {
			sig += "|read" // beside the open question, never in its place (chat-answer-closes)
		}
		if j, ok := own[sig]; ok {
			out[j] = it // the feed is in order: the newer replaces
			continue
		}
		own[sig] = len(out)
		out = append(out, it)
	}
	return out
}

// foldsInto is the item a --needs line folds into (triage-dedupe §2, §3),
// foldLines' decision and the Context's (foureyes): a waiting agent's newest
// report into its wait; else, while it still asks (read: unread; answer:
// not answered from its page), the one live target it names; -1 none.
func foldsInto(fl feedLine, tg targets, newest map[string]string) int {
	needs := lineNeeds(fl)
	if needs == "" {
		return -1
	}
	if fl.ev.Kind == "report" {
		if i, ok := tg.waits[fl.ev.Agent]; ok && newest[fl.ev.Agent] == fl.ev.ID {
			return i
		}
	}
	if needs == bus.NeedsRead && fl.mark != markUnread || needs == bus.NeedsAnswer && fl.answered {
		return -1
	}
	if named := tg.named(lineFullText(fl)); len(named) == 1 {
		return named[0]
	}
	return -1
}

// lineNeeds is what a line's report asks of the person: the report's own
// field, else one of its notices' (a notice alone carries it too). Only a
// report addressed to the person asks them anything (foryou-needs-master): its
// notice to them, or its own addressees naming them; one --to master,
// another agent or nobody asks its addressee, never the person.
func lineNeeds(fl feedLine) string {
	if len(fl.personNotices) == 0 && !fl.toPerson {
		return ""
	}
	if fl.ev.Needs != "" {
		return fl.ev.Needs
	}
	for _, n := range fl.notices {
		if n.Needs != "" {
			return n.Needs
		}
	}
	if fl.fromPilot { // master's report to the person: read it (board round 2 item 1)
		return bus.NeedsRead
	}
	return ""
}

// lineFullText is what a line says in full, for the targets it names.
func lineFullText(fl feedLine) string {
	if fl.ev.Full != "" {
		return fl.ev.Full
	}
	return fl.ev.Message
}

// lineReportID is the report a line stands for: its own id, or a notice
// alone's report (its ref); "" for any other line.
func lineReportID(fl feedLine) string {
	switch {
	case fl.ev.Kind == "report":
		return fl.ev.ID
	case fl.ev.Kind == "cmd" && fl.ev.Ref != "":
		if _, _, ok := reportSubject(fl.ev.Message); ok {
			return fl.ev.Ref
		}
	}
	return ""
}

// answeredByFollow are the --needs answer reports, by report id, that the
// person answered on the bus (busmon-needs-answer-popup): by a directive they
// typed (human=yes and typed=yes, from the person) to the report's sender,
// after the report or its notice, or by the chat's typed reply (repliedTo).
// An ask's answer (type=reply with its qid, human and typed too) answers its
// ask, never a report. It holds whichever busmon, window or chat
// sent it; noteAnswered's mark held only a send from the report's open page,
// which the reply key closes first, so the reminder raised the report again
// after every snooze. A text agentbus composed in the person's name
// (human=yes alone) or one to another agent answers nothing.
func answeredByFollow(feed []feedLine, person string) map[string]bool {
	out := map[string]bool{}
	if person == "" {
		return out
	}
	open := map[string]string{}     // report id -> its sender, still unanswered
	replied := map[string]string{}  // agent -> the newest line of its the person replied on
	said := map[string]personLine{} // entry id -> what an agent told the person
	for _, fl := range feed {
		if fl.sep {
			continue
		}
		if e := fl.ev; e.Kind == "cmd" && e.Human && e.Typed && e.From == person {
			switch {
			case e.Type == bus.CmdDirective:
				for id, to := range open {
					if e.Target == to {
						out[id] = true
						delete(open, id)
					}
				}
			case e.Type == bus.CmdReply && e.QID == "":
				l, ok := said[e.Ref]
				if !ok || l.from != e.Target {
					continue // not a message of that agent's to the person: unknown answers nothing
				}
				if id := repliedTo(l, e.Ref, replied[l.from], open); id != "" {
					out[id] = true
					delete(open, id)
				}
				if bus.IDLess(replied[l.from], e.Ref) {
					replied[l.from] = e.Ref
				}
			}
			continue
		}
		l := personLine{from: sender(fl.ev)}
		if lineNeeds(fl) == bus.NeedsAnswer {
			if l.question = lineReportID(fl); l.question != "" && !out[l.question] {
				open[l.question] = l.from
			}
		}
		if e := fl.ev; fl.toPerson || len(fl.personNotices) > 0 ||
			e.Kind == "cmd" && e.Target == person && (e.Type == bus.CmdDirective || e.Type == bus.CmdReply) {
			for _, id := range lineIDs(fl) {
				said[id] = l
			}
		}
	}
	return out
}

// personLine is an agent's message to the person: who wrote it, and the
// --needs answer report it is ("" for any other message).
type personLine struct{ from, question string }

// repliedTo is the open report a chat reply on l (its entry ref) answers, ""
// none (chat-answer-closes): l itself when it is a question; else, the chat
// replying on the agent's newest message whatever it is, the agent's newest
// question the person had not replied past yet, in (since, ref]. Only one:
// an older question left open stays listed.
func repliedTo(l personLine, ref, since string, open map[string]string) string {
	if l.question != "" {
		if _, ok := open[l.question]; ok {
			return l.question
		}
		return ""
	}
	best := ""
	for id, from := range open {
		if from == l.from && bus.IDLess(id, ref) && bus.IDLess(since, id) && bus.IDLess(best, id) {
			best = id
		}
	}
	return best
}

// targets are the live items a line may name, by what names them.
type targets struct {
	prs      map[int]int
	branches map[string]int
	asks     map[string]int
	waits    map[string]int
}

func liveTargets(out []attentionItem) targets {
	t := targets{prs: map[int]int{}, branches: map[string]int{}, asks: map[string]int{}, waits: map[string]int{}}
	for i, it := range out {
		switch {
		case it.Rank == rankAsk:
			t.asks[it.AskID] = i
		case it.Rank == rankWait:
			t.waits[it.Agent] = i
		case it.Rank == rankMerge && it.Key != mergeUnknownKey:
			if n, ok := strings.CutPrefix(it.Key, "merge:pr:"); ok {
				if v, err := strconv.Atoi(n); err == nil {
					t.prs[v] = i
				}
			} else if b, ok := strings.CutPrefix(it.Key, "merge:branch:"); ok {
				t.branches[b] = i
			}
			if it.Branch != "" {
				t.branches[it.Branch] = i
			}
		}
	}
	return t
}

// prRef is a PR named in text: #<n>, PR <n> or PR #<n>.
var prRef = regexp.MustCompile(`(?i)(?:\bPR\s*#?|#)(\d+)\b`)

// named are the live items text names, by index, sorted, once each; a
// number no live item holds names nothing ("#1 priority").
func (t targets) named(text string) []int {
	seen := map[int]bool{}
	for _, m := range prRef.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			if i, ok := t.prs[n]; ok {
				seen[i] = true
			}
		}
	}
	for b, i := range t.branches {
		if containsWord(text, b) {
			seen[i] = true
		}
	}
	for id, i := range t.asks {
		if strings.Contains(text, id) {
			seen[i] = true
		}
	}
	out := make([]int, 0, len(seen))
	for i := range seen {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// containsWord: w in s, not inside a longer name (feat/a is not in feat/ab).
func containsWord(s, w string) bool {
	name := func(r byte) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.IndexByte("-_./", r) >= 0
	}
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		j += i
		end := j + len(w)
		if (j == 0 || !name(s[j-1])) && (end == len(s) || !name(s[end]) || s[end] == '.' && (end+1 == len(s) || !name(s[end+1]))) {
			return true
		}
		i = j + 1
	}
}

// activityUnread is the unread badge (the person's §7 answer 3): Activity's
// unread marks, the plain reports included, apart from For you's items.
func activityUnread(feed []feedLine) int {
	n := 0
	for _, fl := range feed {
		if !fl.sep && fl.mark == markUnread {
			n++
		}
	}
	return n
}

// stallItems are the stall guard's rows for the person (attention's).
func stallItems(records map[string]guardian.Record, now time.Time) []attentionItem {
	var out []attentionItem
	for _, it := range attention.Items(attention.Inputs{Health: records, HealthNow: now}, now) {
		out = append(out, attentionItem{Rank: it.Rank, Key: it.Key, Agent: it.Agent, Text: it.Text, At: it.At})
	}
	return out
}

// decisions are the items that wait on a person's decision: asks, waiting
// agents and gates. The header's for-you badge counts them; the reminder lists
// them; never an unread line, nor a report that asks only to be read (a plain
// report of master's or a --needs read one): only --needs answer is a decision
// (busmon-needs-answer-popup, the person's 1797352101806-0).
func decisions(items []attentionItem) []attentionItem {
	var out []attentionItem
	for _, it := range items {
		if it.Rank != rankUnread && it.Key != mergeUnknownKey && (it.Rank != rankReport || it.Needs == bus.NeedsAnswer) {
			out = append(out, it)
		}
	}
	return out
}

// unreadItems is the header's unread badge: the unread lines of the list,
// an ask's folded line included, so it equals the Activity marks.
func unreadItems(items []attentionItem) int {
	n := 0
	for _, it := range items {
		if it.Rank == rankUnread || it.Unread {
			n++
		}
	}
	return n
}
