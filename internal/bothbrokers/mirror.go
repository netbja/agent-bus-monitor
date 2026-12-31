package bothbrokers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
)

// Mirror gives, in the tests of the rules, brokers that do each operation on Redis
// and again on the native engine, on a copy of what Redis had just before, and tell
// what differs: the answer, the error, or what is stored afterwards. A rule is Go
// code over these operations, so where none differs it does the same on both.
//
// An operation that waits is done on Redis alone, and so is one on records the native
// broker does not take (Skipped has why, and how often).
type Mirror struct {
	admin *redis.Client // reads every project
	dir   string
	tell  func(string)

	mu      sync.Mutex
	copies  map[string]*nativeCopy
	Done    int
	Skipped map[string]int
}

type nativeCopy struct {
	k     *sqlitebroker.Store
	db    *sql.DB // to look, and to make it as Redis is
	holds Project
}

// NewMirror keeps its files in dir, and reads Redis with admin.
func NewMirror(admin *redis.Client, dir string, tell func(string)) *Mirror {
	return &Mirror{admin: admin, dir: dir, tell: tell, copies: map[string]*nativeCopy{}, Skipped: map[string]int{}}
}

// Broker is project on r, mirrored.
func (m *Mirror) Broker(r *redis.Client, project string) broker.Broker {
	return &mirrored{Broker: redisbroker.New(r, project), m: m, r: redisbroker.New(m.admin, project), project: project}
}

type mirrored struct {
	broker.Broker               // Redis's, with the caller's rights
	r             broker.Broker // Redis's, to look
	m             *Mirror
	project       string
}

var bg = context.Background()

// ready is project's copy as Redis has it now.
func (m *Mirror) ready(project string) (*nativeCopy, error) {
	now, err := ReadRedis(bg, m.admin, project)
	if err != nil {
		return nil, err
	}
	c := m.copies[project]
	if c == nil {
		path := filepath.Join(m.dir, project+".db")
		if err := WriteFile(bg, path, project, now); err != nil {
			return nil, err
		}
		c = &nativeCopy{holds: now}
		if c.k, err = sqlitebroker.Open(path, project); err != nil {
			return nil, err
		}
		m.copies[project] = c
		c.db, err = open(path)
		return c, err
	}
	if err := c.become(now); err != nil {
		return nil, fmt.Errorf("the copy: %w", err)
	}
	return c, nil
}

// become writes again the records of the copy that are not p's.
func (c *nativeCopy) become(p Project) error {
	differ := Differences(c.holds, p)
	if len(differ) == 0 {
		return nil
	}
	tx, err := c.db.BeginTx(bg, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The store counts its changes in meta: each of these is one.
	var n int64
	if err := tx.QueryRow("SELECT max((SELECT value FROM meta WHERE name='rev'), (SELECT coalesce(max(id), 0) FROM record))").Scan(&n); err != nil {
		return err
	}
	for _, k := range differ {
		for _, table := range []string{"field", "entry", "reader", "pending"} {
			if _, err := tx.Exec("DELETE FROM "+table+" WHERE record=(SELECT id FROM record WHERE key=?)", k); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM record WHERE key=?", k); err != nil {
			return err
		}
		if r := p[broker.Key(k)]; r != nil {
			n++
			if err := writeRecord(bg, tx, n, broker.Key(k), r); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec("UPDATE meta SET value=? WHERE name='rev'", n); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.holds = p
	return nil
}

// both does one operation: on is Redis's, native the same on the copy, after
// prepare, which runs before Redis changes anything. reads: it changes nothing.
func (b *mirrored) both(what string, reads bool, adds []int64, prepare func(*nativeCopy) error, on func() (any, error), native func(broker.Broker) (any, error)) {
	m := b.m
	m.mu.Lock()
	defer m.mu.Unlock()
	skip := func(why string) { m.Skipped[why]++ }
	c, err := m.ready(b.project)
	if err == nil {
		err = prepare(c)
	}
	if err != nil {
		_, _ = on()
		skip(why(err))
		return
	}
	began := time.Now()
	was := c.holds
	x, xerr := on()
	if errors.Is(xerr, broker.ErrDenied) { // the native broker has no rights a record
		skip("denied")
		return
	}
	if xerr != nil && strings.Contains(xerr.Error(), "client is closed") || errors.Is(xerr, context.Canceled) || errors.Is(xerr, context.DeadlineExceeded) {
		skip("cancelled")
		return
	}
	y, yerr := native(c.k)
	stored, err := readRows(bg, c.db)
	if err != nil {
		m.tell(fmt.Sprintf("%s %s: the copy cannot be read: %v", b.project, what, err))
		return
	}
	c.holds = stored
	onRedis, err := ReadRedis(bg, m.admin, b.project)
	if err != nil {
		skip(why(err))
		return
	}
	if reads && len(Differences(was, onRedis)) > 0 {
		skip("another wrote meanwhile")
		return
	}
	m.Done++
	if known := allowed(x, xerr, y, yerr); known != "" {
		skip(known)
		return
	}
	s := &since{from: began.Add(-20 * time.Millisecond), to: time.Now().Add(20 * time.Millisecond), ids: map[string]string{}, adds: adds}
	s.know(was, onRedis, stored)
	if k, l := kind(xerr), kind(yerr); k != l {
		m.tell(fmt.Sprintf("%s %s: Redis: %v; native: %v", b.project, what, xerr, yerr))
	} else if a, z := s.plain(x), s.plain(y); xerr == nil && a != z {
		a, z = apart(a, z)
		m.tell(fmt.Sprintf("%s %s: the answer:\n redis  %s\n native %s", b.project, what, a, z))
	}
	trimmed(onRedis, stored)
	a, z := s.records(onRedis), s.records(stored)
	for _, k := range slices.Sorted(maps.Keys(maps.Collect(union(a, z)))) {
		if a[k] != z[k] {
			x, y := apart(a[k], z[k])
			m.tell(fmt.Sprintf("%s %s: %s is stored as\n redis  %s\n native %s", b.project, what, k, x, y))
		}
	}
}

// allowed names a difference that is known and accepted, "" for none
// (native-broker-design §10). It sets apart what one of the two cannot tell.
func allowed(x any, xerr error, y any, yerr error) string {
	if s, ok := x.(broker.Snapshot); ok && xerr == nil && yerr == nil {
		n := y.(broker.Snapshot)
		for i, f := range s.Found {
			for j, r := range f.Readers {
				if r.Ahead < 0 && j < len(n.Found[i].Readers) {
					n.Found[i].Readers[j].Ahead = r.Ahead
				}
			}
		}
	}
	if es, ok := x.([]broker.Entry); ok && len(es) == 0 && errors.Is(yerr, broker.ErrInvalid) {
		return `the native broker refuses "-" and "+" as an entry's id`
	}
	if _, ok := x.(*broker.Taken); ok && xerr == nil && errors.Is(yerr, broker.ErrConflict) {
		return "the native broker checks the lease for a new entry too"
	}
	return ""
}

// trimmed keeps, of a journal that both cut, the entries that both kept: Redis cuts
// by blocks (XTRIM ~), the native broker once enough are to go.
func trimmed(a, b Project) {
	for k, x := range a {
		y := b[k]
		if y == nil || x.kind != broker.TypeJournal || y.kind != broker.TypeJournal {
			continue
		}
		n := min(len(x.entries), len(y.entries))
		if n < 100 || len(x.entries)-n > 1000 || len(y.entries)-n > 1000 {
			continue
		}
		p, q := *x, *y
		p.entries, q.entries = p.entries[len(p.entries)-n:], q.entries[len(q.entries)-n:]
		a[k], b[k] = &p, &q
	}
}

// apart is where a and b begin to differ, and what is around it.
func apart(a, b string) (string, string) {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	cut := func(s string) string { return fmt.Sprintf("%.240q", s[max(0, i-120):]) }
	return cut(a), cut(b)
}

func union(a, b map[broker.Key]string) func(func(broker.Key, bool) bool) {
	return func(yield func(broker.Key, bool) bool) {
		for _, m := range []map[broker.Key]string{a, b} {
			for k := range m {
				if !yield(k, true) {
					return
				}
			}
		}
	}
}

// why is err with no name in it, to count by.
func why(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return digits.ReplaceAllString(s, "N")
}

var digits = regexp.MustCompile(`[0-9]+`)

// kind names what err is, "" for none. A request that Redis itself refuses has no
// name there.
func kind(err error) string {
	if err == nil {
		return ""
	}
	var c *broker.Conflict
	if errors.As(err, &c) {
		return fmt.Sprintf("conflict %d", c.Guard)
	}
	for _, k := range []error{broker.ErrConflict, broker.ErrWrongType, broker.ErrInvalid, broker.ErrNotNumber, broker.ErrNotPending, broker.ErrUnknown} {
		if errors.Is(err, k) {
			return k.Error()
		}
	}
	return broker.ErrInvalid.Error()
}

// since hides what an operation done twice cannot give twice: the time between from
// and to, and the ids given then, by their order.
type since struct {
	from, to time.Time
	ids      map[string]string
	adds     []int64 // what the operation adds to the time it is done at, in ms
}

// times are what c adds to its own time: an offset of a value, a time to live.
func times(c broker.Change) (out []int64) {
	for _, w := range c.Writes {
		out = append(out, w.Expiry.Milliseconds())
		vs := slices.Concat(w.Field, w.Value)
		for _, f := range w.Entry {
			vs = append(vs, f.Value...)
		}
		for _, v := range vs {
			out = append(out, v.Add, v.Add*1000)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

var number = regexp.MustCompile(`[0-9]{10,}(-[0-9]+)?`)

// know numbers the ids that each engine gave: the last ones of a journal are the
// same entries.
func (s *since) know(was, a, b Project) {
	twice := false
	for _, p := range []Project{a, b} {
		for k, r := range p {
			var new []id
			for _, e := range r.entries {
				if s.within(e.id.ms) && (was[k] == nil || !slices.ContainsFunc(was[k].entries, func(o entry) bool { return o.id == e.id })) {
					new = append(new, e.id)
				}
			}
			for i, at := range new {
				at, as := fmt.Sprintf("%d-%d", at.ms, at.n), fmt.Sprintf("NEW%d", len(new)-i)
				if s.ids[at] != "" && s.ids[at] != as { // two journals gave the same
					twice = true
				}
				s.ids[at] = as
			}
		}
	}
	for at := range s.ids {
		if twice {
			s.ids[at] = "NEW"
		}
	}
}

func (s *since) within(ms int64) bool { return ms >= s.from.UnixMilli() && ms <= s.to.UnixMilli() }

func (s *since) text(t string) string {
	return number.ReplaceAllStringFunc(t, func(n string) string {
		if as, ok := s.ids[n]; ok {
			return as
		}
		head, _, isID := strings.Cut(n, "-")
		v, err := strconv.ParseInt(head, 10, 64)
		switch {
		case err != nil:
		case s.within(v):
			return "NOW"
		case !isID:
			for _, a := range s.adds {
				if s.within(v - a) {
					return fmt.Sprintf("NOW+%d", a)
				}
				if x := v*1000 - a; x+1000 > s.from.UnixMilli() && x <= s.to.UnixMilli() {
					return fmt.Sprintf("NOWs+%d", a)
				}
			}
		}
		return n
	})
}

// plain is an answer as a text, without its Revs, which are each engine's own.
func (s *since) plain(v any) string {
	switch v := v.(type) {
	case broker.Snapshot:
		for i := range v.Found {
			v.Found[i].Rev = ""
		}
		return s.text(show(reflect.ValueOf(v.Found)))
	case broker.Applied:
		return s.text(fmt.Sprintf("%q", v.Results))
	}
	return s.text(show(reflect.ValueOf(v)))
}

// show is %+v through the pointers, an empty map or list as none.
func show(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return "nil"
		}
		return show(v.Elem())
	case reflect.Struct:
		var out []string
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() && !v.Field(i).IsZero() {
				if t := show(v.Field(i)); t != "[]" && t != "map[]" {
					out = append(out, f.Name+":"+t)
				}
			}
		}
		return "{" + strings.Join(out, " ") + "}"
	case reflect.Slice:
		var out []string
		for i := range v.Len() {
			out = append(out, show(v.Index(i)))
		}
		return "[" + strings.Join(out, " ") + "]"
	}
	return fmt.Sprintf("%q", fmt.Sprint(v))
}

// records are p's, each as a text, but for those whose time has come.
func (s *since) records(p Project) map[broker.Key]string {
	out := map[broker.Key]string{}
	for k, r := range p {
		if r.expires != 0 && r.expires <= s.to.UnixMilli()+50 {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s %q", r.kind, r.value)
		if r.expires != 0 {
			fmt.Fprintf(&b, " expires %d", r.expires)
		}
		for _, f := range slices.Sorted(maps.Keys(r.fields)) {
			fmt.Fprintf(&b, " %q=%q", f, r.fields[f])
		}
		fmt.Fprintf(&b, " %q", r.items)
		if r.kind == broker.TypeJournal {
			fmt.Fprintf(&b, " added %d last %d-%d gone %d-%d", r.added, r.last.ms, r.last.n, r.gone.ms, r.gone.n)
			for _, e := range r.entries {
				at := fmt.Sprintf("%d-%d", e.id.ms, e.id.n)
				_, given := s.ids[at]
				fmt.Fprintf(&b, "\n   %s", at)
				for _, f := range slices.Sorted(maps.Keys(e.fields)) {
					v := e.fields[f]
					if given && f == "hash" { // of its time too
						v = "H"
					}
					fmt.Fprintf(&b, " %s=%q", f, v)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(r.readers)) {
				fmt.Fprintf(&b, "\n   reader %s at %d-%d", name, r.readers[name].ms, r.readers[name].n)
			}
			for _, w := range r.pending {
				// Redis does not claim an entry that was removed; the native broker counts
				// that attempt too.
				if !slices.ContainsFunc(r.entries, func(e entry) bool { return e.id == w.id }) {
					w.consumer, w.attempt = "", 0
				}
				fmt.Fprintf(&b, "\n   pending %s %s %d-%d attempt %d", w.reader, w.consumer, w.id.ms, w.id.n, w.attempt)
			}
		}
		out[k] = s.text(b.String())
	}
	return out
}

// revs gives g's Rev, read on Redis, as the copy has it: the same record, unchanged,
// or one that is no longer so.
func (b *mirrored) revs(c *nativeCopy, guards []broker.Guard) ([]broker.Guard, error) {
	out := slices.Clone(guards)
	for i, g := range guards {
		var reads []broker.Read
		switch g.Kind {
		case broker.GuardUnchanged:
			reads = []broker.Read{broker.All(g.Key), broker.Tail(g.Key), broker.Items(g.Key)}
		case broker.GuardReader:
			reads = []broker.Read{broker.Reader(g.Key, g.Field)}
		default:
			continue
		}
		out[i].Value = "not as it was"
		for _, read := range reads {
			x, err := b.r.Get(bg, read)
			if err != nil || string(x.Found[0].Rev) != g.Value {
				continue
			}
			y, err := c.k.Get(bg, read)
			if err != nil {
				return nil, err
			}
			out[i].Value = string(y.Found[0].Rev)
			break
		}
	}
	return out, nil
}

func (b *mirrored) Get(ctx context.Context, reads ...broker.Read) (s broker.Snapshot, err error) {
	b.both(fmt.Sprintf("Get %+v", reads), true, nil, none,
		func() (any, error) { s, err = b.Broker.Get(ctx, reads...); return clone(s), err },
		func(k broker.Broker) (any, error) { return k.Get(bg, reads...) })
	return s, err
}

// clone is s with Founds of its own, as plain takes their Revs.
func clone(s broker.Snapshot) broker.Snapshot {
	s.Found = slices.Clone(s.Found)
	for i := range s.Found {
		s.Found[i].Readers = slices.Clone(s.Found[i].Readers)
	}
	return s
}

func none(*nativeCopy) error { return nil }

func (b *mirrored) List(ctx context.Context, prefix string) (rs []broker.Record, err error) {
	b.both(fmt.Sprintf("List %q", prefix), true, nil, none,
		func() (any, error) { rs, err = b.Broker.List(ctx, prefix); return rs, err },
		func(k broker.Broker) (any, error) { return k.List(bg, prefix) })
	return rs, err
}

func (b *mirrored) Read(ctx context.Context, r broker.ReadRequest) (es []broker.Entry, err error) {
	if r.Wait != 0 { // the lock is for nobody who waits
		return b.Broker.Read(ctx, r)
	}
	b.both(fmt.Sprintf("Read %+v", r), true, nil, none,
		func() (any, error) { es, err = b.Broker.Read(ctx, r); return es, err },
		func(k broker.Broker) (any, error) { return k.Read(bg, r) })
	return es, err
}

func (b *mirrored) Apply(ctx context.Context, c broker.Change) (a broker.Applied, err error) {
	same := c
	b.both(fmt.Sprintf("Apply %+v", c), false, times(c),
		func(k *nativeCopy) (e error) { same.Guards, e = b.revs(k, c.Guards); return e },
		func() (any, error) { a, err = b.Broker.Apply(ctx, c); return a, err },
		func(k broker.Broker) (any, error) { return k.Apply(bg, same) })
	return a, err
}

func (b *mirrored) Take(ctx context.Context, r broker.TakeRequest) (t *broker.Taken, err error) {
	if r.Wait != 0 {
		return b.Broker.Take(ctx, r)
	}
	b.both(fmt.Sprintf("Take %+v", r), false, nil, none,
		func() (any, error) { t, err = b.Broker.Take(ctx, r); return t, err },
		func(k broker.Broker) (any, error) { return k.Take(bg, r) })
	return t, err
}

func (b *mirrored) Ack(ctx context.Context, r broker.AckRequest) (err error) {
	same := r
	b.both(fmt.Sprintf("Ack %+v", r), false, times(r.Change),
		func(k *nativeCopy) (e error) { same.Change.Guards, e = b.revs(k, r.Change.Guards); return e },
		func() (any, error) { err = b.Broker.Ack(ctx, r); return nil, err },
		func(k broker.Broker) (any, error) { return nil, k.Ack(bg, same) })
	return err
}

// Close ends the copies, and says what was done.
func (m *Mirror) Close() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.copies {
		_ = errors.Join(c.db.Close(), c.k.Close())
	}
	var skipped []string
	for _, w := range slices.Sorted(maps.Keys(m.Skipped)) {
		skipped = append(skipped, fmt.Sprintf("%d: %s", m.Skipped[w], w))
	}
	_ = os.RemoveAll(m.dir)
	return fmt.Sprintf("%d operations on both; on Redis alone: %s", m.Done, strings.Join(skipped, "; "))
}
