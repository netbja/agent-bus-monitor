package undelivered

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
)

// What the tests of a waiting role (R1, R2) add to a world.

// pass is the longest a rule may take to act once its time has come: a health
// check runs every minute, on a loaded machine.
const pass = 100 * time.Second

// Team is a project at work: master and coder on the holder, each role of
// retired started once and ended by hand since, its dispatcher stopped.
func (w *World) Team(retired ...string) {
	w.t.Helper()
	w.Must(w.Up(noMissions))
	w.Online("master", "coder")
	for _, r := range retired {
		w.Must(w.Run("pop", r))
		w.Online(r)
		w.Must(w.Run("retire", r, "--now"))
		w.Until(20*time.Second, r+" is stopped", func() bool { return len(w.Live(r)) == 0 })
	}
	w.Must(w.Run("service", "stop", "dispatch"))
	w.remove("state/agentbus/" + w.Project + "/dispatch.log")
}

// Dispatch starts the project's dispatcher.
func (w *World) Dispatch() {
	w.t.Helper()
	w.Must(w.Run("service", "start", "dispatch"))
	w.Until(20*time.Second, "the dispatcher holds its lease", func() bool {
		ok, err := w.Bus.DispatchAlive(context.Background())
		return err == nil && ok
	})
}

// Request sends a tracked request from master to role, dated age ago. No service
// may run yet.
func (w *World) Request(task, role string, age time.Duration) (id string) {
	w.t.Helper()
	ctx := context.Background()
	was, err := w.Bus.Request(ctx, task, "master", role, "", "do "+task+" "+secret, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	id = w.date(was, role, age)
	raw, err := w.R.HGet(ctx, w.Project+":board", task).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	var entry map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&entry); err != nil {
		w.t.Fatal(err)
	}
	ms, _ := strconv.ParseInt(strings.TrimSuffix(id, "-0"), 10, 64)
	req := entry["request"].(map[string]any)
	req["id"], req["thread"], req["created_at"], entry["updated"] = id, id, ms, ms/1000
	b, err := json.Marshal(entry)
	if err == nil {
		err = w.R.HSet(ctx, w.Project+":board", task, b).Err()
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// secret is in every entry the tests send: no notice may quote one.
const secret = "SECRET-TEXT"

// Send sends role an entry of type typ that no board tracks, dated age ago. A
// verdict is a reject.
func (w *World) Send(typ, role string, age time.Duration) (id string) {
	w.t.Helper()
	text := "see " + secret
	if typ == bus.CmdVerdict {
		text = "reject: " + secret
	}
	was, err := w.Bus.Cmd(context.Background(), "master", role, typ, "", text)
	if err != nil {
		w.t.Fatal(err)
	}
	return w.date(was, role, age)
}

// date gives role's entry was the date of age ago, unread. The stream takes no
// entry older than its last: it is written again, in order, with its groups.
func (w *World) date(was, role string, age time.Duration) (id string) {
	w.t.Helper()
	ctx := context.Background()
	cmd := w.Project + ":cmd"
	now, err := w.R.Time(ctx).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	entries, err1 := w.R.XRange(ctx, cmd, "-", "+").Result()
	for at := now.Add(-age); ; at = at.Add(-time.Millisecond) { // two entries of one age
		id = fmt.Sprintf("%d-0", at.UnixMilli())
		if !slices.ContainsFunc(entries, func(e redis.XMessage) bool { return e.ID == id }) {
			break
		}
	}
	groups, err2 := w.R.XInfoGroups(ctx, cmd).Result()
	if err1 != nil || err2 != nil {
		w.t.Fatal(err1, err2)
	}
	for i := range entries {
		if entries[i].ID == was {
			entries[i].ID = id
		}
	}
	slices.SortFunc(entries, func(a, b redis.XMessage) int { return strings.Compare(a.ID, b.ID) }) // all of one length
	pipe := w.R.TxPipeline()
	pipe.Del(ctx, cmd)
	for _, e := range entries {
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: cmd, ID: e.ID, Values: e.Values})
	}
	for _, g := range groups {
		from := g.LastDeliveredID
		if g.Name == role {
			from = "0"
		}
		pipe.XGroupCreate(ctx, cmd, g.Name, from)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// Refuse takes the dispatcher's right to write kind away, with every other right
// left: what a build that asks for a right it does not have meets.
// "" gives them all back.
func (w *World) Refuse(kind string) {
	w.t.Helper()
	args := []any{"ACL", "SETUSER", bus.ACLDispatcher, "resetkeys"}
	found := kind == ""
	for _, r := range bus.ACLRules(bus.ACLDispatcher) {
		switch {
		case kind != "" && r == "~*:"+kind:
			found = true
		case strings.HasPrefix(r, "~"), strings.HasPrefix(r, "%"):
			args = append(args, r)
		}
	}
	if !found {
		w.t.Fatalf("setup: the dispatcher has no right on %s", kind)
	}
	if err := w.R.Do(context.Background(), args...).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// RefuseBoth has the broker refuse docs's start and the record of that, each
// with its own words, so that neither error can stand for the other: the start
// asks for the swaps ledger, a key it may not name; the record may name its key
// (through a second set of rights) and is refused at the write itself.
func (w *World) RefuseBoth() {
	w.t.Helper()
	w.Refuse("autopop")
	set := []string{"+@all", "-@dangerous", "-hset"}
	for _, r := range bus.ACLRules(bus.ACLDispatcher) {
		if strings.HasPrefix(r, "~") && r != "~*:swaps" {
			set = append(set, r)
		}
	}
	if err := w.R.Do(context.Background(), "ACL", "SETUSER", bus.ACLDispatcher, "("+strings.Join(set, " ")+")").Err(); err != nil {
		w.t.Fatal(err)
	}
}

// Told is one message to master (woken by it) or to the person (it rings).
type Told struct{ ID, To, Text string }

// Told are the messages about role that the dispatcher sent since the world
// began: to master, those that wake it; to the person, their notices.
func (w *World) Told(role string) (out []Told) {
	w.t.Helper()
	ctx := context.Background()
	about := regexp.MustCompile(`\b` + role + ` is not running\b`)
	for _, m := range w.R.XRange(ctx, w.Project+":cmd", "-", "+").Val() {
		text, _ := m.Values["command"].(string)
		if m.Values["from"] == "dispatch" && about.MatchString(text) {
			to, _ := m.Values["target"].(string)
			if nw, _ := m.Values["wake"].(string); nw == "no" {
				to += " without a wake"
			}
			out = append(out, Told{m.ID, to, text})
		}
	}
	for _, m := range w.R.XRange(ctx, w.Project+":notify", "-", "+").Val() {
		text, _ := m.Values["message"].(string)
		if about.MatchString(text) {
			to, _ := m.Values["for"].(string)
			out = append(out, Told{m.ID, to, text})
		}
	}
	return out
}

func to(told []Told) (out []string) {
	for _, t := range told {
		out = append(out, t.To)
	}
	slices.Sort(out)
	return out
}

// OnlyTold waits until exactly the readers of want were told that role is not
// running, "master" or "person", then for one more pass of the check, in which
// nobody else is told and nobody again; and returns the messages in want's order.
func (w *World) OnlyTold(role string, want ...string) (out []Told) {
	w.t.Helper()
	sorted := slices.Sorted(slices.Values(want))
	w.Until(pass, fmt.Sprintf("%v told that %s is not running", want, role), func() bool {
		return slices.Equal(to(w.Told(role)), sorted)
	})
	w.Passes("pop-waiting", 1)
	got := w.Told(role)
	if !slices.Equal(to(got), sorted) {
		w.t.Fatalf("%s: told %v, want %v once each:\n%v", role, to(got), sorted, got)
	}
	for _, r := range want {
		for _, t := range got {
			if t.To == r {
				out = append(out, t)
			}
		}
	}
	for _, t := range out {
		if strings.Contains(t.Text, secret) {
			w.t.Errorf("a notice quotes the entry: %s", t.Text)
		}
	}
	return out
}

// Passes waits until check id was run n more times.
func (w *World) Passes(id string, n int) {
	w.t.Helper()
	for range n {
		last := w.Health(id).ObservedAt
		w.Until(pass, id+" is run", func() bool { return w.Health(id).ObservedAt > last })
	}
}

// Check is one health check's stored record.
type Check struct {
	Status, Detail string
	ObservedAt     int64 `json:"observed_at"`
}

// Health is id's record, zero before the first.
func (w *World) Health(id string) (c Check) {
	raw := w.R.HGet(context.Background(), w.Project+":health", id).Val()
	_ = json.Unmarshal([]byte(raw), &c)
	return c
}

// Warns waits until check id warns with every one of res in its detail.
func (w *World) Warns(id string, res ...string) {
	w.t.Helper()
	w.Until(pass, fmt.Sprintf("%s warns with %q", id, res), func() bool {
		c := w.Health(id)
		return c.Status == "warn" && !slices.ContainsFunc(res, func(re string) bool { return !regexp.MustCompile(re).MatchString(c.Detail) })
	})
}

// has fails the test unless text matches every one of res.
func (w *World) has(text string, res ...string) {
	w.t.Helper()
	for _, re := range res {
		if !regexp.MustCompile(re).MatchString(text) {
			w.t.Errorf("%q does not say %s", text, re)
		}
	}
}

// clock is entry id's time as a notice writes it.
func (w *World) clock(id string) string {
	return time.UnixMilli(idTime(id)).Format("15:04")
}

// idTime is entry id's time, in milliseconds.
func idTime(id string) int64 {
	ms, _ := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	return ms
}

// ago is the broker's time d ago, in milliseconds.
func (w *World) ago(d time.Duration) string {
	now, err := w.R.Time(context.Background()).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return strconv.FormatInt(now.Add(-d).UnixMilli(), 10)
}

func (w *World) read(rel string) string {
	b, _ := os.ReadFile(w.path(rel))
	return string(b)
}

func (w *World) remove(rel string) {
	w.t.Helper()
	if err := os.Remove(w.path(rel)); err != nil {
		w.t.Fatal(err)
	}
}
