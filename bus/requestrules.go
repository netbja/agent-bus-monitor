package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The moves of a tracked request (requests.go says what each is for): each
// reads the task's entry, decides here, and writes it back guarded as read,
// with what else it judged (spec 2026-12-23-broker-interface, §9 family 11).

// sameRequest binds a rule to the request it met first, bound (or the entry its
// caller named): a task dropped and sent again since is another request, which
// this act was not for.
func sameRequest(rec *boardRecord, bound *string) error {
	id := rec.req.Str("id")
	if *bound != "" && id != *bound {
		return refusal{msg: "request replaced: " + rec.task + " was sent again meanwhile; read it, then run it again", replaced: true}
	}
	*bound = id
	return nil
}

// move runs one of agent's rules on task's request. entry, when not "", is the
// cmd entry the act is for. bySender lets the request's sender act too, while
// nobody accepted it. A request already done is refused, except by done.
func (b *Bus) move(ctx context.Context, task, agent, entry string, bySender bool, more []broker.Read,
	rule func(rec *boardRecord, got broker.Snapshot) (*decision, error)) (broker.Applied, error) {
	if !ValidName(task) || !ValidName(agent) {
		return broker.Applied{}, fmt.Errorf("invalid task or agent")
	}
	return b.changeTask(ctx, task, more, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		if err := tracked(rec); err != nil {
			return nil, err
		}
		if err := sameRequest(rec, &entry); err != nil {
			return nil, err
		}
		if rec.req.Str("target") != agent && (!bySender || rec.req.Str("from") != agent || rec.req.Has("accepted_at")) {
			return nil, refuseRequest("only the target agent may accept/block/complete this request")
		}
		if rec.state() == "done" && !bySender {
			return nil, refuseRequest("request already completed")
		}
		return rule(rec, got)
	})
}

// note is report --task's: reportID "" checks only, and with done, done's
// refusals too.
func (b *Bus) note(ctx context.Context, task, agent, reportID string, done bool) error {
	_, err := b.move(ctx, task, agent, "", false, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		if done && !rec.req.Has("accepted_at") {
			return nil, refuseRequest(mustAccept)
		}
		if done && rec.state() == "blocked" {
			return nil, refuseRequest(mustResume)
		}
		if reportID == "" {
			return nil, nil
		}
		rec.req["reported_at"], rec.req["report_id"] = broker.Now(), broker.String(reportID)
		return &decision{}, nil
	})
	return err
}

const (
	mustAccept = "request must be explicitly accepted before completion"
	mustResume = "blocked request: accept to resume before completion"
	closeIt    = "(its target or sender closes it: agentbus request done <task> <why>)"
)

// recordBranch is request branch.
func (b *Bus) recordBranch(ctx context.Context, task, agent, branch string) error {
	_, err := b.move(ctx, task, agent, "", false, []broker.Read{broker.All(boardKey)}, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		if rec.state() != "accepted" {
			return nil, refuseRequest("only an accepted request records a work branch")
		}
		board := got.Found[1]
		if err := branchFree(scanBoard(board.Fields), agent, branch); err != nil {
			return nil, err
		}
		rec.req["work_branch"] = broker.String(branch)
		rec.moved()
		return &decision{guards: []broker.Guard{broker.Unchanged(boardKey, board.Rev)}}, nil
	})
	return err
}

// accept is request accept, first or a resume. What only a first accept judges
// (the deadline, the body, the limits, the paths) is guarded on a first accept
// alone; the whole board is read and guarded only when it is searched.
func (b *Bus) accept(ctx context.Context, task, agent string, o AcceptOpts) error {
	body := b.bodyOf(task)
	_, err := b.move(ctx, task, agent, o.Entry, false, []broker.Read{broker.Fields(agentsKey, agent)}, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		r, id, d := rec.req, rec.req.Str("id"), &decision{}
		first := !r.Has("accepted_at")
		expires := r.Int("expires_at")
		if first && expires > 0 {
			if expires <= got.Time.UnixMilli() {
				return nil, refuseRequest("request expired; cannot accept %s", closeIt)
			}
			d.guards = append(d.guards, broker.NotAfter(time.UnixMilli(expires-1)))
		}
		if first {
			where, err := body(ctx, id)
			if err != nil {
				return nil, err
			}
			if where == bodyMissing {
				return nil, refuseRequest("request body missing (id %s); cannot accept %s", id, closeIt)
			}
			d.guards = append(d.guards, where.guard(id)...)
		}
		limits := first && o.limitsApply(r, agent)
		if limits || o.Branch != "" {
			s, err := b.k.Get(ctx, broker.All(boardKey))
			if err != nil {
				return nil, err
			}
			board := scanBoard(s.Found[0].Fields)
			if limits {
				if err := o.judge(task, agent, r, board); err != nil {
					return nil, err
				}
			}
			if o.Branch != "" {
				if err := branchFree(board, agent, o.Branch); err != nil {
					return nil, err
				}
				r["work_branch"] = broker.String(o.Branch)
			}
			d.guards = append(d.guards, broker.Unchanged(boardKey, s.Found[0].Rev))
		}
		if first {
			r["accepted_at"] = broker.Now()
		}
		// The accepting process (cleaning-up-agents §8.1): from a verified
		// snapshot only, else none (an unverified resume clears the old one).
		snaps := got.Found[1].Fields
		delete(r, "accepted_by")
		if by := acceptingProcess(snaps[agent]); by != nil {
			r["accepted_by"] = by.JSON()
		}
		d.guards = append(d.guards, broker.FieldWas(agentsKey, agent, snaps))
		rec.e["state"] = broker.String("accepted")
		delete(r, "blocked_reason")
		rec.moved()
		return d, nil
	})
	return err
}

// wholeNumber: a start already printed as a float is not proof.
var wholeNumber = regexp.MustCompile(`^[0-9]+$`)

// acceptingProcess is the process snap verified, nil when it verified none.
// pid_start is kept as its digits in a string: an older build's scripts print
// 14 significant digits, and a macOS start (µs since the epoch) has 16.
func acceptingProcess(snap string) broker.Object {
	s, err := broker.ParseObject(snap)
	if err != nil {
		return nil
	}
	var id struct {
		Start json.Number `json:"pid_start"`
	}
	if json.Unmarshal([]byte(snap), &id) != nil || s.Int("pid") <= 0 || !wholeNumber.MatchString(id.Start.String()) {
		return nil
	}
	by := broker.Object{"pid": broker.Int(s.Int("pid")), "pid_start": broker.String(id.Start.String())}
	if s.Has("ident_session") {
		by["session"] = s["ident_session"]
	}
	return by
}

// byPerson: the person set r high, which no limit refuses.
func byPerson(r broker.Object) bool {
	return r.Str("priority") == PriorityHigh && r.Str("priority_by") != ""
}

// limitsApply: a first accept of r by agent is judged on the rest of the board.
func (o AcceptOpts) limitsApply(r broker.Object, agent string) bool {
	return !byPerson(r) && (o.Limit > 0 || o.capped(agent)) || len(r.List("prefixes")) > 0
}

func (o AcceptOpts) capped(agent string) bool {
	return o.CoderCap > 0 && slices.Contains(o.Gated, agent)
}

// judge refuses a first accept of task over the WIP limit, over the coder cap,
// or whose declared paths another accepted request's overlap (claude-bp §5).
func (o AcceptOpts) judge(task, agent string, r broker.Object, board []scanned) error {
	const finish = "finish one, or mark it review (agentbus request review <task>) or blocked; then accept "
	held := func(which func(target string) bool, name func(s scanned) string) (out []string) {
		for _, s := range board {
			if s.state == "accepted" && s.req != nil && which(str(s.req.Target)) {
				out = append(out, name(s))
			}
		}
		slices.Sort(out)
		return out
	}
	if o.Limit > 0 && !byPerson(r) {
		mine := held(func(t string) bool { return t == agent }, func(s scanned) string { return s.task })
		if len(mine) >= o.Limit {
			return refuseRequest("wip limit reached for %s (%d of %d accepted: %s): %s%s", agent, len(mine), o.Limit, strings.Join(mine, ", "), finish, task)
		}
	}
	if o.capped(agent) && !byPerson(r) {
		if bad := unreadable(board, ""); bad != "" {
			return refuseRequest("board entry %s unreadable: cannot count the coder cap; repair or drop it (agentbus board drop %s), then accept %s", bad, bad, task)
		}
		all := held(func(t string) bool { return slices.Contains(o.Gated, t) }, func(s scanned) string { return s.task + " (" + str(s.req.Target) + ")" })
		if len(all) >= o.CoderCap {
			return refuseRequest("coder cap reached (%d of %d accepted by check-gated roles: %s): %s%s", len(all), o.CoderCap, strings.Join(all, ", "), finish, task)
		}
	}
	return pathsFree(task, board)
}

// unreadable is the first entry but task's own that does not decode, "" none.
func unreadable(board []scanned, task string) string {
	for _, s := range board {
		if s.bad && s.task != task {
			return s.task
		}
	}
	return ""
}

// pathsFree refuses task while an accepted request declares a path one of whose
// literal prefixes is a prefix of one of task's, or the reverse. It names the first
// by task, then by path.
func pathsFree(task string, board []scanned) error {
	i := slices.IndexFunc(board, func(s scanned) bool { return s.task == task })
	if i < 0 || board[i].req == nil || len(items(board[i].req.Prefixes)) == 0 {
		return nil
	}
	own := board[i].req
	if bad := unreadable(board, task); bad != "" {
		return refuseRequest("board entry %s unreadable: cannot judge %s's paths; repair or drop it (agentbus board drop %s), then accept %s", bad, task, bad, task)
	}
	for _, s := range board {
		if s.task == task || s.state != "accepted" || s.req == nil {
			continue
		}
		var hits [][2]string
		for i, p := range items(own.Prefixes) {
			for j, q := range items(s.req.Prefixes) {
				p, ok1 := p.(string)
				q, ok2 := q.(string)
				if ok1 && ok2 && (strings.HasPrefix(p, q) || strings.HasPrefix(q, p)) {
					hits = append(hits, [2]string{own.path(i, p), s.req.path(j, q)})
				}
			}
		}
		if len(hits) > 0 {
			slices.SortFunc(hits, func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
			return refuseRequest("paths overlap %s's accepted request %s (%s against %s): wait for %s, or narrow %s's paths",
				str(s.req.Target), s.task, hits[0][0], hits[0][1], s.task, task)
		}
	}
	return nil
}

// scanned is one entry of the board as a search reads it: bad when it does not
// decode, req nil when it is no tracked request.
type scanned struct {
	task, state string
	bad         bool
	req         *scannedRequest
}

// scannedRequest is what the searches read of a request. A member of another
// type than expected is no error: it matches nothing.
type scannedRequest struct {
	Target     any `json:"target"`
	Branch     any `json:"branch"`
	WorkBranch any `json:"work_branch"`
	RetroOf    any `json:"retro_of"`
	Provenance any `json:"provenance"`
	Paths      any `json:"paths"`
	Prefixes   any `json:"prefixes"`
}

// scanBoard reads every entry, in the order of the tasks' names.
func scanBoard(fields map[string]string) []scanned {
	out := make([]scanned, 0, len(fields))
	for _, task := range slices.Sorted(maps.Keys(fields)) {
		var e struct {
			State   any             `json:"state"`
			Request json.RawMessage `json:"request"`
		}
		s := scanned{task: task}
		if json.Unmarshal([]byte(fields[task]), &e) != nil {
			s.bad = true
		}
		s.state = str(e.State)
		if len(e.Request) > 0 && e.Request[0] == '{' {
			s.req = &scannedRequest{}
			_ = json.Unmarshal(e.Request, s.req) // it decoded once already
		}
		out = append(out, s)
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func items(v any) []any { l, _ := v.([]any); return l }

// path is the declared path of prefix i, the prefix itself when there is none.
func (r *scannedRequest) path(i int, prefix string) string {
	if paths := items(r.Paths); i < len(paths) && str(paths[i]) != "" {
		return str(paths[i])
	}
	return prefix
}

// branchFree refuses a branch another agent's open request declares, as its work
// branch or its review branch (code-intel §7).
func branchFree(board []scanned, agent, branch string) error {
	for _, s := range board {
		open := s.state == "accepted" || s.state == "review" || s.state == "blocked"
		if open && s.req != nil && str(s.req.Target) != agent && (str(s.req.WorkBranch) == branch || str(s.req.Branch) == branch) {
			return refuseRequest("branch %s belongs to %s's request %s", branch, str(s.req.Target), s.task)
		}
	}
	return nil
}

// review is request review: the steps judged merged leave the open ones, and
// this review's facts replace the last one's.
func (b *Bus) review(ctx context.Context, task, agent string, o ReviewOpts) error {
	_, err := b.move(ctx, task, agent, "", false, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		if rec.state() != "accepted" {
			return nil, refuseRequest("only an accepted request goes to review")
		}
		r := rec.req
		rest, err := o.Steps.rest(r)
		if err != nil {
			return nil, err
		}
		if len(rest) > 0 && o.Branch == "" {
			s := rest[0].Str("branch")
			return nil, refuseRequest("a step is open on %s: name the branch (--branch %s for %s itself)", s, s, s)
		}
		if other := rest.without(o.Branch); len(other) > 0 && r.Obj("parallel") == nil {
			return nil, refuseRequest("step %s of %s is not merged yet: sibling steps run in series (merge-conflicts §3); take another task, or ask %s for agentbus request parallel %s",
				other[0].Str("branch"), task, r.Str("from"), task)
		}
		o.Steps.apply(r, rest)
		rec.e["state"] = broker.String("review")
		for _, n := range []string{"commit", "review_base", "review_more"} {
			delete(r, n)
		}
		r["review_n"] = broker.Int(r.Int("review_n") + 1)
		for n, v := range map[string]string{"branch": o.Branch, "review_note": o.Note, "commit": o.Commit, "review_base": o.ReviewBase} {
			if v != "" {
				r[n] = broker.String(v)
			}
		}
		if o.More {
			r["review_more"] = broker.T("true")
		}
		if branch := r.Str("branch"); branch != "" {
			steps := openStepsOf(r).without(branch)
			if o.More && o.ReviewBase != "" {
				step := broker.Object{"branch": broker.String(branch)}
				if o.Commit != "" {
					step["commit"] = broker.String(o.Commit)
				}
				steps = append(steps, step)
			}
			steps.set(r)
		}
		rec.moved()
		return &decision{}, nil
	})
	return err
}

// block is request block: its sender is told, once per reason.
func (b *Bus) block(ctx context.Context, task, agent, reason string) error {
	if err := ValidateText(reason, CmdMaxRunes); err != nil {
		return err
	}
	_, err := b.move(ctx, task, agent, "", false, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		r, d := rec.req, &decision{}
		if rec.state() != "blocked" || r.Str("blocked_reason") != reason {
			d.writes = append(d.writes, appendCmd(broker.F("from", agent), broker.F("target", r.Str("from")), broker.F("type", CmdBlocked),
				broker.F("ref", r.Str("thread")), broker.F("command", reason), broker.F("task", task), broker.F("text_complete", "yes")))
		}
		rec.e["state"], r["blocked_reason"] = broker.String("blocked"), broker.String(reason)
		rec.moved()
		return d, nil
	})
	return err
}

// completion is what request done says; entry is the cmd entry it answers, ""
// whatever request the task holds.
type completion struct {
	entry, body, commit, branch string
	steps                       StepsJudged
}

// complete is request done. The reply goes to the sender, or, when the sender
// closes a request nobody accepted, to its target. A repeated done answers with
// the first one's reply.
func (b *Bus) complete(ctx context.Context, task, agent string, c completion) (string, error) {
	if err := ValidateText(c.body, CmdMaxRunes); err != nil {
		return "", err
	}
	body, first := b.bodyOf(task), ""
	done, err := b.move(ctx, task, agent, c.entry, true, nil, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		r := rec.req
		if rec.state() == "done" {
			first = r.Str("response_id")
			return nil, nil
		}
		if r.Has("accepted_at") {
			if rec.state() == "blocked" {
				return nil, refuseRequest(mustResume)
			}
		} else {
			why, err := closedUnaccepted(ctx, r, got.Time, body)
			if err != nil {
				return nil, err
			}
			r["closed_unaccepted"] = broker.String(why)
		}
		to := r.Str("target") // the sender's own close
		if to == agent {
			to = r.Str("from")
			rest, err := c.steps.rest(r)
			if err != nil {
				return nil, err
			}
			if len(rest) > 0 {
				return nil, refuseRequest("step %s of %s is not merged yet: done once it merges, or ask %s to abandon it", rest[0].Str("branch"), task, to)
			}
			c.steps.apply(r, rest)
		}
		r["response_id"], r["responded_at"], rec.e["state"] = broker.Quoted(broker.Ref(0)), broker.Now(), broker.String("done")
		if c.commit != "" {
			r["commit"] = broker.String(c.commit)
		}
		if c.branch != "" {
			r["branch"] = broker.String(c.branch)
		}
		rec.moved()
		return &decision{writes: []broker.Write{appendCmd(broker.F("from", agent), broker.F("target", to), broker.F("type", CmdReply),
			broker.F("ref", r.Str("thread")), broker.F("command", c.body), broker.F("text_complete", "yes"))}}, nil
	})
	if err != nil {
		return "", err
	}
	if len(done.Results) == 0 {
		return first, nil
	}
	return done.Results[0], nil
}

// closedUnaccepted is why a request nobody accepted may be closed: it expired,
// or its body is lost. Neither needs a guard: a deadline stays passed, and an
// entry that left the stream does not come back. Any other must be accepted.
func closedUnaccepted(ctx context.Context, r broker.Object, now time.Time, body func(context.Context, string) (bodyPlace, error)) (string, error) {
	if at := r.Int("expires_at"); at > 0 && at <= now.UnixMilli() {
		return "expired", nil
	}
	where, err := body(ctx, r.Str("id"))
	if err != nil {
		return "", err
	}
	if where != bodyMissing {
		return "", refuseRequest(mustAccept)
	}
	return "body missing", nil
}
