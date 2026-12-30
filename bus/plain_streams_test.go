package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// streaming is the family as both builds have it.
type streaming interface {
	add(ctx context.Context, kind string, values map[string]string) (string, error)
	addVoidingHandoff(ctx context.Context, kind, agent string, values map[string]string) (string, error)
	AppendVerdict(ctx context.Context, v Verdict) (string, error)
	Verdicts(ctx context.Context, subject string) ([]Verdict, error)
	VerdictsAfter(ctx context.Context, after string, count int64) ([]Verdict, error)
	VerdictsSince(ctx context.Context, ms int64, count int64) ([]Verdict, error)
	Thread(ctx context.Context, threadID string) ([]Event, error)
	TailFrom(ctx context.Context, start map[string]string, kinds []string, fn func(Event)) error
	Recent(ctx context.Context, kinds []string, n int) ([]Event, map[string]string, error)
	Reports(ctx context.Context, n int) ([]Event, error)
	EntryByID(ctx context.Context, kind, id string) (Event, bool, error)
	Purge(ctx context.Context, kinds []string) (int64, error)
	CmdLag(ctx context.Context) (map[string]int64, error)
	RecentEvents(ctx context.Context, n int64) ([]TermEvent, error)
	TaskFriction(ctx context.Context, task string) ([]FrictionSignal, error)
	boardRequest(ctx context.Context, task string) (BoardEntry, error)
	FindRetro(ctx context.Context, task string) (name, owner string, err error)
	SignalText(ctx context.Context, s FrictionSignal) (string, error)
	CmdDeliveryGroups(ctx context.Context) ([]CmdDeliveryGroup, error)
	GroupNames(ctx context.Context) ([]string, error)
	CmdTargetsAndHumanSenders(ctx context.Context) (targets, humanSenders []string, err error)
	Obligation(ctx context.Context, agent string, horizon time.Duration) (Obligation, error)
	StreamLostBefore(ctx context.Context, kind string) (string, error)
	lastStreamTS(ctx context.Context) (int64, error)
	Keys(ctx context.Context) ([]string, error)
	hasProjectKind(ctx context.Context) (bool, error)
}

var _, _ streaming = (*Bus)(nil), oldBus{}

// streamState is what the streams hold: how to make it on a project.
type streamState func(b *Bus)

const streamDay = 24 * time.Hour

var newStreamID = regexp.MustCompile(`1[0-9]{12}(-[0-9]+)?`)

// streamStates are made with ids of base, ms since the epoch, a while ago.
func streamStates(base int64) map[string]streamState {
	id := func(at int64, n int) string { return fmt.Sprintf("%d-%d", base+at, n) }
	old := func(n int) string { return fmt.Sprintf("%d-%d", base-3*streamDay.Milliseconds(), n) }
	type fields = map[string]any
	ctx := context.Background()
	put := func(b *Bus, kind, id string, f fields) {
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: b.project + ":" + kind, ID: id, Values: f}).Err(); err != nil {
			panic(err)
		}
	}
	work := func(b *Bus) {
		b.r.HSet(ctx, b.project+":board", map[string]any{
			"t":        fmt.Sprintf(`{"owner":"coder","state":"done","request":{"target":"coder","accepted_at":%d,"responded_at":%d}}`, base+2, base+8),
			"open":     fmt.Sprintf(`{"owner":"coder","state":"working","request":{"target":"coder","accepted_at":%d}}`, base+2),
			"waiting":  `{"owner":"coder","state":"open","request":{"target":"coder"}}`,
			"retro-t":  `{"owner":"coder","state":"open","request":{"target":"docs","retro_of":"t"}}`,
			"retro-t2": `{"owner":"coder","state":"done","request":{"target":"docs","retro_of":"open"}}`,
			"plain":    `{"owner":"coder","state":"working"}`, "bad": "{", "none": "null",
		})
		b.r.HSet(ctx, b.project+":handoff", "coder", `{"report":"1-1"}`, "docs", "x")
		for i, f := range []fields{
			{"from": "master", "target": "coder", "type": "directive", "command": "too old"},
			{"from": "charlie", "target": "docs", "type": "directive", "command": "é", "human": "yes"},
		} {
			put(b, "cmd", old(i+1), f)
		}
		for i, f := range []fields{
			{"from": "master", "target": "coder", "type": "directive", "command": "go"},
			{"from": "docs", "target": "coder", "type": "verdict", "ref": id(0, 1), "command": " approve : fine"},
			{"from": "docs", "target": "coder", "type": "verdict", "command": "rejected"},
			{"from": "docs", "target": "coder", "type": "reply", "ref": id(0, 1), "command": "x", "wake": "no"},
			{"from": "Bad Name", "target": "Bad Name", "type": "reply", "command": "x", "human": "yes"},
			{"from": "dispatch", "target": "coder", "type": "directive", "episode": "ci:x", "command": "red"},
			{"from": "dispatch", "target": "coder", "type": "directive", "episode": "ci:x", "command": "red", "wake": "no"},
			{"from": "dispatch", "target": "master", "type": "escalation", "agent": "coder", "command": "stuck"},
			{"from": "kimi", "target": "people", "type": "reply", "command": "x", "expires_at": "5"},
			{"from": "charlie", "target": "coder", "type": "directive", "command": "do", "human": "yes", "typed": "yes"},
			{"from": "dispatch", "target": "docs", "type": "directive", "episode": "ci:x", "command": "red"},
			{"from": "dispatch", "target": "master", "type": "escalation", "agent": "docs", "command": "stuck"},
		} {
			put(b, "cmd", id(int64(i), 1), f)
			if i == 5 {
				put(b, "cmd", id(int64(i), 2), f) // two of one millisecond
			}
		}
		for i, f := range []fields{
			{"subject": "t", "author": "coder", "reviewer": "docs", "decision": "reject", "message": "m", "full": "m\nmore", "findings": "missed-ref", "head": "h"},
			{"subject": "pr-t", "author": "coder", "reviewer": "kimi", "decision": "reject", "message": "short"},
			{"subject": "other", "author": "coder", "reviewer": "kimi", "decision": "reject", "message": "z"},
			{"subject": "t", "author": "docs", "reviewer": "kimi", "decision": "approve", "message": "z", "ref": "r", "author_provider": "a", "reviewer_provider": "b", "text_complete": "yes"},
			{"subject": "t", "author": "docs", "reviewer": "kimi", "decision": "reject", "message": "z"},
			{"subject": "t", "author": "coder", "reviewer": "kimi", "decision": "approve", "message": "z"},
			{"subject": "t", "author": "coder", "reviewer": "kimi", "decision": "reject", "message": "after its done"},
		} {
			put(b, "verdicts", id([]int64{2, 4, 6, 7, 8, 9, 10}[i], 1), f)
		}
		for i, f := range []fields{{"kind": "blocked", "agent": "coder", "detail": "d é"}, {"kind": "wake", "agent": "coder"}, {"kind": "wake-not-landed", "agent": "docs", "term": "x", "by": "me"}, {"kind": "wake-not-landed", "agent": "coder"},
			{"kind": "blocked", "agent": "docs"}, {"kind": "blocked", "agent": "coder"}, {"kind": "unblocked", "agent": "coder"}, {"kind": "blocked", "agent": "coder"}} {
			put(b, "events", id(int64(3+i), 1), f)
		}
		for i := range 4 {
			put(b, "report", id(int64(2*i), 1), fields{"agent": "coder", "kind": "done", "message": fmt.Sprint("r", i), "full": "a\nb", "to": "docs"})
			put(b, "status", id(int64(3*i+1), 1), fields{"agent": "coder", "state": "idle", "message": "s"})
		}
		put(b, "notify", id(4, 1), fields{"from": "coder", "message": "n"})
	}
	read := func(b *Bus, group string, n int64) {
		b.r.XGroupCreateMkStream(ctx, b.project+":cmd", group, "0")
		if n > 0 {
			b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: "c", Streams: []string{b.project + ":cmd", ">"}, Count: n})
		}
	}
	out := map[string]streamState{"nothing": func(*Bus) {}, "nobody reads": work}
	each := func(name string, change func(b *Bus)) { out[name] = func(b *Bus) { work(b); change(b) } }
	each("read by two", func(b *Bus) { read(b, "coder", 6); read(b, "archi", 0) })
	each("read whole", func(b *Bus) { read(b, "coder", 50); b.r.XAck(ctx, b.project+":cmd", "coder", id(0, 1)) })
	each("read and removed", func(b *Bus) {
		read(b, "coder", 6)
		read(b, "archi", 2)
		b.r.XDel(ctx, b.project+":cmd", id(1, 1), old(1))
	})
	each("one removed unread", func(b *Bus) { read(b, "coder", 4); b.r.XDel(ctx, b.project+":cmd", id(7, 1)) })
	each("trimmed past the reader", func(b *Bus) {
		read(b, "coder", 4)
		for _, k := range []string{"cmd", "report", "verdicts", "events"} {
			b.r.XTrimMaxLen(ctx, b.project+":"+k, 3)
		}
	})
	each("trimmed behind it", func(b *Bus) { read(b, "coder", 9); b.r.XTrimMaxLen(ctx, b.project+":cmd", 6) })
	each("emptied", func(b *Bus) {
		read(b, "coder", 4)
		for _, k := range ResetKinds {
			b.r.XTrimMaxLen(ctx, b.project+":"+k, 0)
		}
	})
	each("emptied, all read", func(b *Bus) { read(b, "coder", 50); b.r.XTrimMaxLen(ctx, b.project+":cmd", 0) })
	each("set back", func(b *Bus) { read(b, "coder", 9); b.r.XGroupSetID(ctx, b.project+":cmd", "coder", id(2, 1)) })
	out["readers alone"] = func(b *Bus) { read(b, "coder", 0); read(b, "docs", 0) }
	out["no kind of a project"] = func(b *Bus) { b.r.Set(ctx, b.project+":unheard", "x", 0) }
	out["of other types"] = func(b *Bus) {
		for _, k := range []string{"cmd", "report", "verdicts", "events", "status", "board", "handoff"} {
			b.r.Set(ctx, b.project+":"+k, "x", 0)
		}
	}
	return out
}

// streamRules are the family's, on ids of base.
func streamRules(base int64) map[string]func(s streaming) (any, error) {
	ctx := context.Background()
	id := func(at int64, n int) string { return fmt.Sprintf("%d-%d", base+at, n) }
	out := map[string]func(s streaming) (any, error){
		"add": func(s streaming) (any, error) {
			return s.add(ctx, "notify", map[string]string{"from": "x", "message": "é\n"})
		},
		"add, to commands": func(s streaming) (any, error) { return s.add(ctx, "cmd", map[string]string{"from": "x", "ref": ""}) },
		"add, voiding": func(s streaming) (any, error) {
			return s.addVoidingHandoff(ctx, "report", "coder", map[string]string{"agent": "coder"})
		},
		"add, nothing to void": func(s streaming) (any, error) {
			return s.addVoidingHandoff(ctx, "status", "kimi", map[string]string{"agent": "kimi"})
		},
		"a verdict": func(s streaming) (any, error) {
			return s.AppendVerdict(ctx, Verdict{Subject: "t", Author: "coder", Reviewer: "docs", Decision: "approve", Message: "a\nb", Ref: "r"})
		},
		"a verdict refused": func(s streaming) (any, error) { return s.AppendVerdict(ctx, Verdict{Subject: "t"}) },
		"lag":               func(s streaming) (any, error) { return s.CmdLag(ctx) },
		"delivery":          func(s streaming) (any, error) { return s.CmdDeliveryGroups(ctx) },
		"groups":            func(s streaming) (any, error) { return s.GroupNames(ctx) },
		"targets": func(s streaming) (any, error) {
			t, h, err := s.CmdTargetsAndHumanSenders(ctx)
			return []any{t, h}, err
		},
		"last":       func(s streaming) (any, error) { return s.lastStreamTS(ctx) },
		"keys":       func(s streaming) (any, error) { return s.Keys(ctx) },
		"known":      func(s streaming) (any, error) { return s.hasProjectKind(ctx) },
		"purge":      func(s streaming) (any, error) { return s.Purge(ctx, ResetKinds) },
		"purge, one": func(s streaming) (any, error) { return s.Purge(ctx, []string{"cmd", "cmd", "none"}) },
		"signal, none": func(s streaming) (any, error) {
			return s.SignalText(ctx, FrictionSignal{Kind: FrictionPerson, ID: "-"})
		},
	}
	for _, x := range []string{"", "t", "nobody's"} {
		out["verdicts of "+x] = func(s streaming) (any, error) { return s.Verdicts(ctx, x) }
	}
	for _, x := range []string{"", "0", id(2, 1), id(3, 0), strconv.FormatInt(base+4, 10), id(99, 1), "x"} {
		for _, n := range []int64{2, 100} {
			out[fmt.Sprint("verdicts after ", x, " ", n)] = func(s streaming) (any, error) { return s.VerdictsAfter(ctx, x, n) }
		}
	}
	for _, at := range []int64{1, base + 2, base + 3, base + 99} {
		out[fmt.Sprint("verdicts since ", at)] = func(s streaming) (any, error) { return s.VerdictsSince(ctx, at, 2) }
	}
	for _, x := range []string{id(0, 1), id(3, 1), strconv.FormatInt(base+5, 10), "none", ""} {
		out["thread "+x] = func(s streaming) (any, error) { return s.Thread(ctx, x) }
	}
	for _, n := range []int{1, 5, 500} {
		out[fmt.Sprint("recent ", n)] = func(s streaming) (any, error) {
			es, cur, err := s.Recent(ctx, []string{"status", "report", "notify", "cmd"}, n)
			slices.SortStableFunc(es, func(a, b Event) int { // the older build left entries of one id in any order
				if a.ID == b.ID {
					return strings.Compare(a.Kind, b.Kind)
				}
				return 0
			})
			if n == 1 || n == 5 { // which of two of one id is cut is any too
				es = slices.DeleteFunc(es, func(e Event) bool { return e.ID == es[0].ID })
			}
			return []any{es, cur}, err
		}
		out[fmt.Sprint("reports ", n)] = func(s streaming) (any, error) { return s.Reports(ctx, n) }
	}
	for _, n := range []int64{-1, 0, 2, 50} {
		out[fmt.Sprint("events ", n)] = func(s streaming) (any, error) { return s.RecentEvents(ctx, n) }
	}
	for _, x := range []string{id(0, 1), id(5, 2), id(5, 9), strconv.FormatInt(base+5, 10), "", "x", "-", "+", "$"} {
		out["entry "+x] = func(s streaming) (any, error) {
			e, ok, err := s.EntryByID(ctx, "cmd", x)
			return []any{e, ok}, err
		}
	}
	for _, x := range []string{"t", "open", "waiting", "retro-t", "plain", "bad", "none", "not there"} {
		out["friction "+x] = func(s streaming) (any, error) { return s.TaskFriction(ctx, x) }
		out["request "+x] = func(s streaming) (any, error) { return s.boardRequest(ctx, x) }
		out["retro of "+x] = func(s streaming) (any, error) {
			n, o, err := s.FindRetro(ctx, x)
			return []any{n, o}, err
		}
	}
	for _, sig := range []FrictionSignal{{FrictionReject, id(2, 1), SignalVerdicts}, {FrictionReject, id(4, 1), SignalVerdicts}, {FrictionCI, id(5, 1), SignalCmd},
		{FrictionStall, id(3, 1), SignalEvents}, {FrictionStall, id(4, 1), SignalEvents}, {FrictionStall, id(2, 1), SignalEvents}} {
		out["signal "+sig.String()] = func(s streaming) (any, error) { return s.SignalText(ctx, sig) }
	}
	for _, a := range []string{"coder", "docs", "archi", "nobody", "Bad"} {
		for _, h := range []time.Duration{streamDay, 100 * streamDay, 0} {
			out[fmt.Sprint("owed ", a, " ", h)] = func(s streaming) (any, error) { return s.Obligation(ctx, a, h) }
		}
	}
	for _, k := range []string{"cmd", "report", "status", "none"} {
		out["lost of "+k] = func(s streaming) (any, error) { return s.StreamLostBefore(ctx, k) }
	}
	for name, start := range map[string]string{"start": "0", "": "", "id": id(3, 1), "now": "$"} {
		out["tail from "+name] = func(s streaming) (any, error) {
			// It ends once it has told what there is, however slow the machine; one with
			// nothing to tell, after a while. TestTailTellsOnce has what it tells next.
			there, _, err := s.Recent(ctx, []string{"cmd", "report"}, 10_000)
			left, limit := 0, 20*time.Second
			for _, e := range there {
				if e.Kind != "cmd" || start != "$" && (start == "" || idLess(start, e.ID)) {
					left++
				}
			}
			if err == nil && left == 0 {
				limit = 40 * time.Millisecond
			}
			ctx, stop := context.WithTimeout(ctx, limit)
			defer stop()
			got := map[string][]Event{}
			err = s.TailFrom(ctx, map[string]string{StreamKey(projectOf(s), "cmd"): start}, []string{"cmd", "report"}, func(e Event) {
				got[e.Kind] = append(got[e.Kind], e)
				if left--; left == 0 {
					stop()
				}
			})
			if ctx.Err() != nil || err != nil && strings.Contains(err.Error(), "i/o timeout") { // its end, however the driver says it
				err = nil
			}
			return got, err
		}
	}
	out["tail of nothing"] = func(s streaming) (any, error) { return nil, s.TailFrom(ctx, nil, nil, nil) }
	return out
}

func projectOf(s streaming) string {
	if o, ok := s.(oldBus); ok {
		return o.project
	}
	return s.(*Bus).project
}

// streamTold is what f tells s's caller; an id given since base+a minute is new.
func streamTold(b *Bus, base int64, f func(streaming) (any, error), s streaming) string {
	v, err := f(s)
	if err != nil {
		for _, kind := range []string{"WRONGTYPE", "NOPERM", "EXECABORT", "Invalid stream ID", "an entry's id is needed"} {
			if strings.Contains(err.Error(), kind) {
				err = errors.New(strings.NewReplacer("an entry's id is needed", "Invalid stream ID", "EXECABORT", "NOPERM").Replace(kind))
			}
		}
		return "refused: " + err.Error()
	}
	raw, _ := json.Marshal(v)
	if string(raw) == "null" { // none, as []
		raw = []byte("[]")
	}
	return onlyNew(unnamed(b, strings.ReplaceAll(string(raw), `"Project":"`+b.project+`"`, "")), base)
}

func onlyNew(s string, base int64) string {
	return newStreamID.ReplaceAllStringFunc(s, func(m string) string {
		if ms, _ := splitID(m); ms > base+time.Minute.Milliseconds() {
			return "NEW"
		}
		return m
	})
}

// streamStored is every stream of b with its ids and readers, and its hand-offs.
func streamStored(b *Bus, base int64) string {
	ctx := context.Background()
	var out strings.Builder
	keys := b.r.Keys(ctx, b.project+":*").Val()
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprint(&out, k, " ")
		if b.r.Type(ctx, k).Val() != "stream" {
			fmt.Fprintln(&out, b.r.HGetAll(ctx, k).Val(), b.r.Get(ctx, k).Val())
			continue
		}
		info := b.r.XInfoStream(ctx, k).Val()
		if strings.HasSuffix(k, ":audit") { // each entry holds its time and its hash
			fmt.Fprintln(&out, info.Length)
			continue
		}
		fmt.Fprintln(&out, info.Length, info.EntriesAdded, info.LastGeneratedID, info.MaxDeletedEntryID, b.r.XRange(ctx, k, "-", "+").Val(), b.r.XInfoGroups(ctx, k).Val())
	}
	return onlyNew(unnamed(b, out.String()), base)
}

// Each rule, on every state, tells its caller and stores what the plain commands did.
func TestStreamsLikeBefore(t *testing.T) {
	base := time.Now().Add(-10 * time.Minute).UnixMilli()
	rules, n, done := streamRules(base), 0, 0
	was, is := dialMerge(t), dialMerge(t)
	empty := agentState{read: -1}
	for state, set := range streamStates(base) {
		for name, f := range rules {
			if state == "of other types" && strings.HasPrefix(name, "verdicts after x") {
				continue // both are refused: which reason comes first is the engine's
			}
			for _, b := range []*Bus{was, is} {
				empty.set(b)
				set(b)
			}
			a, z := streamTold(was, base, f, oldBus{was}), streamTold(is, base, f, is)
			if a != z {
				t.Errorf("%s on %s: told\n%s\nwant\n%s", name, state, z, a)
			}
			if a, z := streamStored(was, base), streamStored(is, base); a != z {
				t.Errorf("%s on %s: holds\n%s\nwant\n%s", name, state, z, a)
			}
			if n++; !strings.HasPrefix(z, "refused") {
				done++
			}
		}
	}
	t.Logf("%d cases, %d done", n, done)
	if n < 1500 || done < 1000 {
		t.Fatal("too few")
	}
}

// Each user of the broker, a reviewer's too, may do what it could with the plain
// commands, no less and no more.
func TestACLStreams(t *testing.T) {
	b := dialMerge(t)
	base := time.Now().Add(-10 * time.Minute).UnixMilli()
	rules, set := streamRules(base), streamStates(base)["read and removed"]
	maps.DeleteFunc(rules, func(name string, _ func(streaming) (any, error)) bool {
		return strings.HasPrefix(name, "tail from ") && name != "tail from id"
	})
	users := map[string]*Bus{}
	for _, role := range []string{ACLDispatcher, ACLBusmon, ACLMaster, ACLAgent, ACLConcierge, ACLObserver} {
		users[role] = aclPromoteAs(t, b, role)
	}
	for _, role := range []string{"reviewer-codex", ReviewerAnonymous} {
		as, err := Open(OnRedis(revClientAs(t, b.r, b.project, role)), b.project)
		if err != nil {
			t.Fatal(err)
		}
		users["reviewer "+role] = as
	}
	did, empty := map[string]bool{}, agentState{read: -1}
	for role, as := range users {
		for name, f := range rules {
			outcome := func(s streaming) string {
				empty.set(b)
				set(b)
				return streamTold(b, base, f, s) + "\n" + streamStored(b, base)
			}
			was, is := outcome(oldBus{as}), outcome(as)
			if is != was {
				t.Errorf("%s, as %s:\n%s\nwant\n%s", name, role, is, was)
			}
			did[role+" "+name] = !strings.HasPrefix(is, "refused")
		}
	}
	for what, want := range map[string]bool{"agent add": true, "agent add, voiding": true, "observer add": false, "reviewer reviewer-codex add": false, "reviewer reviewer-codex lag": true,
		"reviewer - owed coder 24h0m0s": true, "observer owed coder 24h0m0s": true, "busmon purge": true, "reviewer reviewer-codex purge": false} {
		if did[what] != want {
			t.Errorf("%s: %v", what, did[what])
		}
	}
}

// Each stream of a tail has a place of its own: the reads that follow tell no entry
// again and miss none, whichever stream has the newest.
func TestTailTellsOnce(t *testing.T) {
	b := dialMerge(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	put := func(kind string, ms int) {
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, kind), ID: fmt.Sprintf("%d-1", ms), Values: []string{"message", "x"}}).Err(); err != nil {
			t.Error(err)
		}
	}
	put("cmd", 9)
	put("report", 2)
	var got []string
	next := []func(){1: func() { put("report", 3) }, 2: func() { put("cmd", 10) }, 3: func() { put("report", 4) }, 4: stop}
	err := b.TailFrom(ctx, nil, []string{"cmd", "report"}, func(e Event) {
		got = append(got, e.Kind+" "+e.ID)
		if n := len(got) - 1; n < len(next) && next[n] != nil {
			next[n]()
		}
	})
	if want := []string{"cmd 9-1", "report 2-1", "report 3-1", "cmd 10-1", "report 4-1"}; !errors.Is(err, context.Canceled) || !slices.Equal(got, want) {
		t.Errorf("%v %v, want %v", got, err, want)
	}
}

// A tail has each entry once, in its stream's order, those written as it starts and
// between two of its reads too, whoever writes them.
func TestTailMissesNothing(t *testing.T) {
	b := dialMerge(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	before, err := b.Notify(ctx, "x", "before")
	if err != nil {
		t.Fatal(err)
	}
	const n = 200
	var want []string
	started, done := make(chan struct{}), make(chan error, 1)
	got := map[string][]string{} // the tail's until done
	go func() {
		close(started)
		done <- b.TailFrom(ctx, map[string]string{StreamKey(b.project, "notify"): "$"}, []string{"notify", "report"}, func(e Event) {
			got[e.Kind] = append(got[e.Kind], e.ID)
			if e.Message == "last" {
				stop()
			}
		})
	}()
	<-started
	builds := []streaming{b, oldBus{b}}
	for i := range n {
		id, err := builds[i%2].add(ctx, "report", map[string]string{"message": fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := b.Notify(ctx, "x", "last"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !slices.Equal(got["report"], want) || len(got["notify"]) != 1 || got["notify"][0] == before {
		t.Fatalf("%d of %d reports, notices %v (not %s)", len(got["report"]), n, got["notify"], before)
	}
}

// Many at once, half of them the older build: each entry is added, a hand-off is void
// after any, and a stream emptied meanwhile says how many it lost, each once.
func TestStreamsManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	builds := []streaming{b, oldBus{b}}
	b.r.HSet(ctx, HandoffKey(b.project), "coder", "{}")
	const n = 40
	took := make([]int64, n)
	for i, err := range together(n, func(i int) (err error) {
		s := builds[i%2]
		if i%5 == 0 {
			took[i], err = s.Purge(ctx, []string{"report"})
			return err
		}
		_, err = s.addVoidingHandoff(ctx, "report", "coder", map[string]string{"n": fmt.Sprint(i)})
		return err
	}) {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	var sum int64
	for _, x := range took {
		sum += x
	}
	if left := b.r.XLen(ctx, StreamKey(b.project, "report")).Val(); sum+left != n-n/5 {
		t.Fatalf("%d taken and %d left of %d", sum, left, n-n/5)
	}
	if b.r.HExists(ctx, HandoffKey(b.project), "coder").Val() {
		t.Error("the hand-off stands")
	}
}

// The cap of each stream is what it was, a pending list past a thousand is counted
// whole and read in part, and an id is needed for an entry.
func TestStreamsAtTheEdges(t *testing.T) {
	was, is, ctx := dialMerge(t), dialMerge(t), context.Background()
	for _, b := range []*Bus{was, is} {
		pipe := b.r.Pipeline()
		for i := range streamMaxLen + 150 {
			f := []string{"target", "coder", "command", fmt.Sprint(i)}
			for _, k := range []string{"cmd", "notify"} {
				pipe.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, k), ID: fmt.Sprintf("%d-1", i+1), Values: f})
			}
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
		b.r.XGroupCreate(ctx, StreamKey(b.project, "cmd"), "coder", "0")
		b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "c", Streams: []string{StreamKey(b.project, "cmd"), ">"}, Count: 1200})
	}
	a, err1 := oldBus{was}.Obligation(ctx, "coder", 1e6*time.Hour)
	z, err2 := is.Obligation(ctx, "coder", 1e6*time.Hour)
	if x, y := fmt.Sprintf("%+v", a), fmt.Sprintf("%+v", z); err1 != nil || err2 != nil || x != y || z.PendingTotal != streamMaxLen+150 || len(z.PendingIDs) != 1000 {
		t.Errorf("%v %v %d %d", err1, err2, z.PendingTotal, len(z.PendingIDs))
	}
	for _, s := range []streaming{oldBus{was}, is} {
		if _, err := s.add(ctx, "notify", map[string]string{"a": "b"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.addVoidingHandoff(ctx, "cmd", "x", map[string]string{"a": "b"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"cmd", "notify"} {
		if x, y := was.r.XLen(ctx, StreamKey(was.project, k)).Val(), is.r.XLen(ctx, StreamKey(is.project, k)).Val(); x != y || y > streamMaxLen+100 {
			t.Errorf("%s keeps %d, kept %d", k, y, x)
		}
	}
	t.Setenv("AGENT_BUS_VERDICT_MAX", "100")
	for _, b := range []*Bus{was, is} {
		pipe := b.r.Pipeline()
		for range 350 {
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(b.project), Values: []string{"subject", "t"}})
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	v := Verdict{Subject: "t", Author: "coder", Reviewer: "docs", Decision: "approve", Message: "m"}
	_, err1 = oldBus{was}.AppendVerdict(ctx, v)
	_, err2 = is.AppendVerdict(ctx, v)
	if x, y := was.r.XLen(ctx, VerdictsKey(was.project)).Val(), is.r.XLen(ctx, VerdictsKey(is.project)).Val(); err1 != nil || err2 != nil || x != y || y > 250 {
		t.Errorf("the ledger keeps %d, kept %d: %v %v", y, x, err1, err2)
	}
	// The driver's own "redis: nil" was the answer here.
	if vs, err := is.VerdictsAfter(ctx, "", 0); len(vs) != 0 || err != nil {
		t.Errorf("no verdict asked: %v %v", vs, err)
	}
	if es, _, err := is.Recent(ctx, []string{"cmd"}, 0); len(es) != 0 || err != nil {
		t.Errorf("no entry asked: %v %v", es, err)
	}
	if _, _, err := is.EntryByID(ctx, "cmd", ""); err == nil {
		t.Error("no id is the first entry")
	}
	if _, err := is.SignalText(ctx, FrictionSignal{Kind: FrictionCI, Stream: SignalCmd}); err == nil {
		t.Error("a signal of no id is the first entry")
	}
	// An entry is stale past the horizon, not at it.
	late, base := *is, time.Now().UnixMilli()
	late.k = atTime{is.k, time.UnixMilli(base)}
	is.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(is.project, "cmd"), ID: fmt.Sprintf("%d-7", base+1000), Values: []string{"target", "docs"}})
	for _, c := range []struct {
		horizon time.Duration
		owed    int
	}{{-time.Second, 1}, {-1001 * time.Millisecond, 0}} {
		if o, err := late.Obligation(ctx, "docs", c.horizon); err != nil || o.Unread != c.owed || o.Stale != 1-c.owed {
			t.Errorf("%v: %+v %v", c.horizon, o, err)
		}
	}
	is.k = lostReader{is.k}
	if gs, err := is.CmdDeliveryGroups(ctx); err != nil || len(gs) != 1 || gs[0].Pending != 0 {
		t.Errorf("a reader dropped once listed: %+v %v", gs, err)
	}
}

// atTime reads as of its own time.
type atTime struct {
	broker.Broker
	now time.Time
}

func (a atTime) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	s, err := a.Broker.Get(ctx, reads...)
	s.Time = a.now
	return s, err
}

// A tail from now asks for what is after the last entry of then, once, or from the start of a
// stream with none; and it waits.
func TestTailFromNow(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	id, err := b.Notify(ctx, "x", "m")
	if err != nil {
		t.Fatal(err)
	}
	asked := &asking{Broker: b.k}
	b.k = asked
	now := map[string]string{StreamKey(b.project, "notify"): "$", StreamKey(b.project, "report"): "$"}
	if err := b.TailFrom(ctx, now, []string{"notify", "report"}, nil); !errors.Is(err, errAsked) {
		t.Fatal(err)
	}
	if want := []broker.From{{Journal: "notify", ID: id}, {Journal: "report"}}; !slices.Equal(asked.r.After, want) || asked.r.Wait != time.Second {
		t.Fatalf("%+v, want %v", asked.r, want)
	}
}

var errAsked = errors.New("asked")

// asking answers a wait with errAsked, and keeps it.
type asking struct {
	broker.Broker
	r broker.ReadRequest
}

func (a *asking) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	if len(r.After) == 0 {
		return a.Broker.Read(ctx, r)
	}
	a.r = r
	return nil, errAsked
}

// lostReader finds no reader by its name.
type lostReader struct{ broker.Broker }

func (l lostReader) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	s, err := l.Broker.Get(ctx, reads...)
	for i, r := range reads {
		if r.What == broker.ReadReader {
			s.Found[i] = broker.Found{}
		}
	}
	return s, err
}
