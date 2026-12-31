package dispatchsvc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// pop-waiting's reader (undelivered-role R2): what waits on the board and in the
// pop roles' queues, for the roles that no holder of the project runs. A read that
// fails makes the pass unknown, and nobody is told on it. The judgement is
// health.EvaluatePopWaiting; the acts popWaitingAct's.

// popTeam is the installed manifest as the check needs it.
type popTeam struct {
	roles map[string]bool        // every role
	pops  map[string]popTeamRole // the pop roles
	off   bool                   // dispatch.auto_pop_live_max = 0: the dispatcher starts none
}

type popTeamRole struct{ any, onApprove bool } // auto_pop, auto_pop_on_approve

// popWaitingRead is one pass's input, and whether master runs.
type popWaitingRead struct {
	in         health.PopWaitingInput
	masterLive bool
}

// manifestPopTeam reads the installed manifest at each call. The live limit is
// read once, as the dispatch service does (serviceAutoPop).
func manifestPopTeam(getenv func(string) string) func(context.Context) (popTeam, error) {
	off := config.Machine(getenv).Int("dispatch.auto_pop_live_max") <= 0
	return func(context.Context) (popTeam, error) {
		path, err := rolecfg.ManifestPath(getenv)
		if err != nil {
			return popTeam{}, err
		}
		m, err := rolecfg.Load(path)
		if err != nil {
			return popTeam{}, err
		}
		t := popTeam{roles: map[string]bool{}, pops: map[string]popTeamRole{}, off: off}
		for _, r := range m.RoleNames() {
			t.roles[r] = true
		}
		for _, r := range m.RolesByTier("pop") {
			t.pops[r] = popTeamRole{any: m.RoleAutoPop(r) == "any", onApprove: m.RoleAutoPopOnApprove(r)}
		}
		return t, nil
	}
}

// holderAnswers reads which roles have a live terminal, from every holder of the
// project: an error when one is silent or none answers.
func holderAnswers(b *bus.Bus, getenv func(string) string) func(context.Context) (map[string]bool, error) {
	return func(ctx context.Context) (map[string]bool, error) {
		h, err := holder.NewHost(b.Project(), holder.BuildID(), getenv)
		if err != nil {
			return nil, err
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		look, err := h.Look(c)
		if err == nil {
			err = look.Unknown()
		}
		if err == nil && look.Answered == 0 {
			err = errors.New("no holder answers")
		}
		if err != nil {
			return nil, err
		}
		live := map[string]bool{}
		for _, t := range look.Terms {
			if t.Alive {
				live[t.Name] = true
			}
		}
		return live, nil
	}
}

func (s *stallReader) popWaiting(ctx context.Context) (health.Outcome, error) {
	read, phrase := s.readPopWaiting(ctx)
	if phrase != "" {
		read = popWaitingRead{in: health.PopWaitingInput{ReadErr: phrase}}
	}
	s.keep(func() { s.lastWaiting = &read }) // every return: never a stale act
	return health.EvaluatePopWaiting(read.in), nil
}

func (s *stallReader) readPopWaiting(ctx context.Context) (popWaitingRead, string) {
	var read popWaitingRead
	if s.popTeam == nil || s.popLive == nil {
		return read, "the team unavailable"
	}
	live, err := s.popLive(ctx)
	if err != nil {
		return read, "the holder's terminals unavailable"
	}
	team, err := s.popTeam(ctx)
	if err != nil {
		return read, "role manifest unavailable"
	}
	clock := s.redisNow
	if clock == nil {
		clock = s.b.ServerTime
	}
	now, err := clock(ctx)
	if err != nil {
		return read, "broker time unavailable"
	}
	board, err := s.b.Board(ctx)
	if err != nil {
		return read, "board unavailable"
	}
	_, people, err := s.b.CmdTargetsAndHumanSenders(ctx)
	if err != nil {
		return read, "cmd history unavailable"
	}
	// The recorded name counts without the stream, which is capped, as in the dispatcher.
	if g := config.Machine(s.getenv).Get("identity.as"); g.Source != "default" {
		if p, _ := g.Value.(string); p != "" {
			people = append(people, p)
		}
	}
	pause, err := s.b.Pause(ctx)
	if err != nil {
		return read, "pause unavailable"
	}
	read.in.Paused = pause != nil
	holds, err := s.b.PopHolds(ctx)
	if err != nil {
		return read, "the person's holds unavailable"
	}
	waits := map[string][]health.WaitingEntry{}
	wait := func(role, id, task, kind string) {
		waits[role] = append(waits[role], health.WaitingEntry{ID: id, Task: task, Kind: kind, At: time.UnixMilli(idMS(id))})
	}
	for task, e := range board {
		r := e.Request
		// One past its own limit cannot be accepted any more: starting its role is no help.
		if e.State != "requested" || r == nil || r.Availability == "expired" || live[r.Target] ||
			bus.SystemTarget(r.Target) || !team.roles[r.Target] && slices.Contains(people, r.Target) {
			continue
		}
		wait(r.Target, r.ID, task, "request")
	}
	records := map[string]bus.AutoPopRecord{}
	for _, role := range sortedKeys(team.pops) {
		if live[role] {
			continue
		}
		o, err := s.b.Obligation(ctx, role, bus.DefaultHorizon)
		if err != nil {
			return read, "delivery cursors unavailable"
		}
		if len(o.Owed) == 0 && len(waits[role]) == 0 {
			continue
		}
		st, err := s.b.AutoPop(ctx, role)
		if err != nil {
			return read, "auto-pop record unavailable"
		}
		records[role] = st.Record
		for _, e := range o.Owed {
			// A tracked request is the board's, a challenge gate-owed's.
			if e.Task == "" && e.Type != bus.CmdChallenge && dispatch.AutoPopStarts(e, st.LastEnd, team.pops[role].onApprove) {
				wait(role, e.ID, "", e.Type)
			}
		}
	}
	read.in.Now, read.masterLive = now, live[s.escalateTo()]
	for _, role := range sortedKeys(waits) {
		es := waits[role]
		slices.SortFunc(es, func(a, b health.WaitingEntry) int {
			switch {
			case health.StreamIDLess(a.ID, b.ID):
				return -1
			case a.ID == b.ID:
				return strings.Compare(a.Task, b.Task)
			}
			return 1
		})
		rec := records[role]
		w := health.WaitingRole{Role: role, Entries: es, InTeam: team.roles[role], AutoPop: team.pops[role].any && !team.off,
			PersonHeld: holds[role], Record: rec.State, Reason: rec.Reason}
		if rec.At > 0 {
			w.RecordAt = time.UnixMilli(rec.At)
		}
		read.in.Roles = append(read.in.Roles, w)
	}
	return read, ""
}

// popWaitingAct is pop-waiting's hook after its stored record: master's waking
// directive, then the person's notice, which says when master was told, each once
// per episode. While master is being swapped both wait for the next pass. An
// episode that ended, its role running or nothing waiting, leaves its marks, so
// that the same entry waiting again is told again.
func (s *stallReader) popWaitingAct(ctx context.Context, token string) error {
	s.mu.Lock()
	read := s.lastWaiting
	s.mu.Unlock()
	if read == nil || read.in.ReadErr != "" {
		return nil
	}
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		return err
	}
	if over := popWaitingOver(marks, read.in.Roles); len(over) > 0 {
		if err := s.b.FencedQuotaDel(ctx, token, over...); err != nil {
			return err
		}
	}
	if read.in.Paused {
		return nil
	}
	master := s.escalateTo()
	if swapping, err := s.b.Swapping(ctx, master); err != nil || swapping {
		return err
	}
	for _, t := range health.PopWaitingTells(read.in, master, read.masterLive) {
		note := master + " is not running, so it was not told"
		if t.Role == master {
			note = ""
		}
		if t.Master {
			mark := health.PopWaitingMasterMark + t.Role
			id, err := s.b.FencedCmdOnceAt(ctx, token, mark, t.Episode, "dispatch", master, bus.CmdDirective, health.PopWaitingText(read.in, t.Role, ""), false)
			if errors.Is(err, bus.ErrSwapInProgress) {
				return nil
			}
			if err != nil {
				return err
			}
			at := bus.MarkAt(marks, mark)
			if id != "" {
				at = idMS(id)
			}
			note = master + " was told at " + time.UnixMilli(at).Local().Format("15:04")
		}
		if t.Person {
			if _, err := s.b.FencedNotifyOnceForPerson(ctx, token, health.PopWaitingPersonMark+t.Role, t.Episode, "dispatch", health.PopWaitingText(read.in, t.Role, note)); err != nil {
				return err
			}
		}
	}
	return nil
}

// popWaitingOver are the marks of the roles that nothing waits for any more.
func popWaitingOver(marks map[string]string, waiting []health.WaitingRole) (over []string) {
	for _, m := range sortedKeys(marks) {
		role, ok := strings.CutPrefix(m, health.PopWaitingMasterMark)
		if !ok {
			role, ok = strings.CutPrefix(m, health.PopWaitingPersonMark)
		}
		role = strings.TrimSuffix(role, bus.MarkAtSuffix)
		if ok && !slices.ContainsFunc(waiting, func(r health.WaitingRole) bool { return r.Role == role }) {
			over = append(over, m)
		}
	}
	return over
}
