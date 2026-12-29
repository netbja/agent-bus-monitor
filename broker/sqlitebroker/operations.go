package sqlitebroker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Hello answers with the broker's time. Nobody is seen here: the caller is in
// the same process.
func (b *Store) Hello(ctx context.Context) (broker.Hello, error) {
	if err := ctx.Err(); err != nil {
		return broker.Hello{}, err
	}
	return broker.Hello{Protocol: broker.Protocol, Project: b.project, Time: time.Now()}, nil
}

// view runs f on a reading connection, in one transaction: what f reads is of
// one instant, and was committed, hence on the disk. now is just after that
// instant, never before what f reads.
func (b *Store) view(ctx context.Context, f func(c *conn, now time.Time) error) error {
	return b.borrow(ctx, func(c *conn) error {
		if _, err := c.exec("BEGIN"); err != nil {
			return err
		}
		defer c.exec("ROLLBACK")
		// The transaction's instant is that of its first read.
		if _, err := c.one("SELECT 1 FROM meta LIMIT 1", nil, new(int)); err != nil {
			return err
		}
		return f(c, time.Now())
	})
}

// borrow runs f on a reading connection.
func (b *Store) borrow(ctx context.Context, f func(c *conn) error) error {
	var c *conn
	for c == nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case <-b.quit:
			return ErrClosed
		default:
		}
		select {
		case c = <-b.readers:
		case <-b.stopped:
			return ErrClosed
		case <-ctx.Done():
			return ctx.Err()
		}
		if c == nil { // the file could not be opened again: the writer tries once more
			b.readers <- nil
			if err := b.do(ctx, &request{run: func(*txn, bool) (bool, error) { return false, nil }}, 0); err != nil {
				return err
			}
		}
	}
	defer func() { b.readers <- c }()
	return asBroker(f(c))
}

// Get reads records at one instant.
func (b *Store) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	for _, r := range reads {
		if !r.Key.Valid() || (r.What == broker.ReadFields || r.What == broker.ReadEntries || r.What == broker.ReadReader) && len(r.Names) == 0 {
			return broker.Snapshot{}, invalid("get: a read of %q is not valid", r.Key)
		}
	}
	snap := broker.Snapshot{Found: make([]broker.Found, len(reads))}
	err := b.view(ctx, func(c *conn, now time.Time) (err error) {
		snap.Time = now
		for i, r := range reads {
			if snap.Found[i], err = c.read(r, now.UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return broker.Snapshot{}, err
	}
	return snap, nil
}

func (c *conn) read(r broker.Read, now int64) (f broker.Found, err error) {
	switch r.What {
	case broker.ReadValue:
		rec, err := c.typed(r.Key, broker.TypeValue, now)
		if err == nil && rec != nil && rec.value != nil {
			f.Exists, f.Value = true, *rec.value
		}
		return f, err
	case broker.ReadFields:
		f.Fields = map[string]string{}
		rec, err := c.typed(r.Key, broker.TypeMap, now)
		for _, name := range r.Names {
			if err != nil {
				return f, err
			}
			var v string
			var ok bool
			if v, ok, err = c.field(rec, name); ok {
				f.Fields[name] = v
			}
		}
		return f, err
	case broker.ReadAll:
		f.Fields = map[string]string{}
		rec, err := c.typed(r.Key, broker.TypeMap, now)
		if err != nil || rec == nil {
			return f, err
		}
		f.Rev = rec.state()
		return f, c.each("SELECT name, value FROM field WHERE record=?", []any{rec.id}, func(scan func(...any) error) error {
			var name, value string
			err := scan(&name, &value)
			f.Fields[name] = value
			return err
		})
	case broker.ReadTail:
		rec, err := c.typed(r.Key, broker.TypeJournal, now)
		if err != nil || rec == nil {
			return f, err
		}
		f.Rev, f.LastID, f.Added = rec.state(), entryID{rec.lastMS, rec.last}.String(), rec.added
		f.Length, f.Removed = rec.length, rec.gone.String()
		last, err := c.entries(r.Key, rec, "ORDER BY ms DESC, n DESC LIMIT 1")
		if err != nil || len(last) == 0 {
			return f, err
		}
		var first entryID
		_, err = c.one("SELECT ms, n FROM entry WHERE record=? ORDER BY ms, n LIMIT 1", []any{rec.id}, &first.ms, &first.n)
		f.Last, f.FirstID = &last[0], first.String()
		return f, err
	case broker.ReadSpan:
		rec, err := c.typed(r.Key, broker.TypeJournal, now)
		if err != nil || rec == nil {
			return f, err
		}
		f.Span, err = c.entries(r.Key, rec, "ORDER BY ms, n")
		return f, err
	case broker.ReadReader:
		rec, err := c.typed(r.Key, broker.TypeJournal, now)
		if err != nil {
			return f, err
		}
		return c.reader(rec, r.Names[0])
	case broker.ReadReaders:
		rec, err := c.typed(r.Key, broker.TypeJournal, now)
		if err != nil || rec == nil {
			return f, err
		}
		return f, c.each(`SELECT name, ms, n, (SELECT count(*) FROM pending p WHERE p.record=r.record AND p.reader=r.name),
			(SELECT count(*) FROM entry e WHERE e.record=r.record AND (e.ms, e.n) > (r.ms, r.n)) FROM reader r WHERE record=? ORDER BY name`,
			[]any{rec.id}, func(scan func(...any) error) error {
				var at broker.ReaderAt
				var id entryID
				err := scan(&at.Name, &id.ms, &id.n, &at.Pending, &at.Ahead)
				at.Cursor = id.String()
				f.Readers = append(f.Readers, at)
				return err
			})
	case broker.ReadMembers:
		f.Members = map[string]bool{}
		rec, err := c.typed(r.Key, broker.TypeSet, now)
		if err != nil || rec == nil {
			return f, err
		}
		return f, c.each("SELECT name FROM field WHERE record=?", []any{rec.id}, func(scan func(...any) error) error {
			var m string
			err := scan(&m)
			f.Members[m] = true
			return err
		})
	case broker.ReadItems:
		rec, err := c.typed(r.Key, broker.TypeList, now)
		if err != nil || rec == nil {
			return f, err
		}
		f.Rev = rec.state()
		return f, c.each("SELECT fields FROM entry WHERE record=? ORDER BY ms, n", []any{rec.id}, func(scan func(...any) error) error {
			var item string
			err := scan(&item)
			f.Items = append(f.Items, item)
			return err
		})
	case broker.ReadEntries:
		f.Entries = map[string]broker.Entry{}
		rec, err := c.typed(r.Key, broker.TypeJournal, now)
		if err != nil || rec == nil {
			return f, err
		}
		for _, name := range r.Names {
			id, ok := parseID(name)
			if !ok {
				return f, invalid("get: %q is no entry id", name)
			}
			found, err := c.entries(r.Key, rec, "AND ms=? AND n=?", id.ms, id.n)
			if err != nil {
				return f, err
			}
			for _, e := range found {
				f.Entries[e.ID] = e
			}
		}
		return f, nil
	}
	return f, invalid("get: unknown read %d", r.What)
}

// reader is where the reader name of rec is: nothing when there is none. Its
// Rev is its cursor and which entries are pending.
func (c *conn) reader(rec *record, name string) (f broker.Found, err error) {
	if rec == nil {
		return f, nil
	}
	var at entryID
	ok, err := c.one("SELECT ms, n FROM reader WHERE record=? AND name=?", []any{rec.id, name}, &at.ms, &at.n)
	if err != nil || !ok {
		return f, err
	}
	err = c.each("SELECT ms, n FROM pending WHERE record=? AND reader=? ORDER BY ms, n", []any{rec.id, name}, func(scan func(...any) error) error {
		var id entryID
		err := scan(&id.ms, &id.n)
		f.Pending = append(f.Pending, id.String())
		return err
	})
	f.Cursor = at.String()
	f.Rev = broker.Rev(f.Cursor + " " + strings.Join(f.Pending, " "))
	return f, err
}

// entries are rec's that the rest of the query, a constant, picks.
func (c *conn) entries(journal broker.Key, rec *record, rest string, args ...any) (out []broker.Entry, err error) {
	err = c.each("SELECT ms, n, fields FROM entry WHERE record=? "+rest, append([]any{rec.id}, args...), func(scan func(...any) error) error {
		var id entryID
		var body string
		if err := scan(&id.ms, &id.n, &body); err != nil {
			return err
		}
		e := broker.Entry{Journal: journal, ID: id.String()}
		if err := json.Unmarshal([]byte(body), &e.Fields); err != nil {
			return err
		}
		out = append(out, e)
		return nil
	})
	return out, err
}

// List names the records whose key starts with prefix.
func (b *Store) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	if prefix != "" && !broker.Key(prefix).Valid() {
		return nil, invalid("list: invalid prefix %q", prefix)
	}
	var out []broker.Record
	err := b.view(ctx, func(c *conn, now time.Time) (err error) {
		out, err = c.list(prefix, now.UnixMilli(), nil)
		return err
	})
	return out, err
}

// list gives the records under prefix, sorted, and tells each which has an expiry.
func (c *conn) list(prefix string, now int64, expires func(bool)) (out []broker.Record, err error) {
	// A key is of ASCII, so none under prefix is past prefix and a DEL.
	err = c.each("SELECT key, type, expires IS NOT NULL FROM record WHERE key>=? AND key<? AND (expires IS NULL OR expires>?) ORDER BY key",
		[]any{prefix, prefix + "\x7f", now}, func(scan func(...any) error) error {
			var r broker.Record
			var ends bool
			if err := scan(&r.Key, &r.Type, &ends); err != nil {
				return err
			}
			out = append(out, r)
			if expires != nil {
				expires(ends)
			}
			return nil
		})
	return out, err
}

// Read reads entries, waiting for one to be committed if asked.
func (b *Store) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	asked := 0
	for _, set := range []bool{len(r.After) > 0, r.Range != nil, r.Newest != ""} {
		if set {
			asked++
		}
	}
	if asked != 1 || r.Limit < 0 || r.Newest != "" && r.Limit == 0 || r.Wait != 0 && len(r.After) == 0 {
		return nil, invalid("read: want one of After, Range and Newest (with a Limit), and Wait only with After")
	}
	if r.Wait <= 0 {
		return b.readNow(ctx, r)
	}
	// Listening first, so that no entry falls between the read and the wait.
	grown := make(chan struct{}, 1)
	b.mu.Lock()
	for _, f := range r.After {
		b.watches[f.Journal] = append(b.watches[f.Journal], grown)
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, f := range r.After {
			if left := slices.DeleteFunc(b.watches[f.Journal], func(w chan struct{}) bool { return w == grown }); len(left) > 0 {
				b.watches[f.Journal] = left
			} else {
				delete(b.watches, f.Journal)
			}
		}
	}()
	over := time.NewTimer(r.Wait)
	defer over.Stop()
	for {
		if out, err := b.readNow(ctx, r); err != nil || len(out) > 0 {
			return out, err
		}
		select {
		case <-grown:
		case <-over.C:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-b.quit:
			return nil, ErrClosed
		}
	}
}

func (b *Store) readNow(ctx context.Context, r broker.ReadRequest) (out []broker.Entry, err error) {
	most := -1 // no limit
	if r.Limit > 0 {
		most = r.Limit
	}
	err = b.view(ctx, func(c *conn, now time.Time) error {
		add := func(k broker.Key, rest string, args ...any) error {
			rec, err := c.typed(k, broker.TypeJournal, now.UnixMilli())
			if err != nil || rec == nil {
				return err
			}
			es, err := c.entries(k, rec, rest, args...)
			out = append(out, es...)
			return err
		}
		switch {
		case r.Newest != "":
			err := add(r.Newest, "ORDER BY ms DESC, n DESC LIMIT ?", most)
			slices.Reverse(out)
			return err
		case r.Range != nil:
			first, err1 := parseEnd(r.Range.First, firstID)
			last, err2 := parseEnd(r.Range.Last, lastID)
			if err := errors.Join(err1, err2); err != nil {
				return errOr(err1, func() error { return err2 })
			}
			return add(r.Range.Journal, "AND (ms, n) >= (?, ?) AND (ms, n) <= (?, ?) ORDER BY ms, n LIMIT ?", first.ms, first.n, last.ms, last.n, most)
		}
		for _, f := range r.After {
			after, err := parseEnd(f.ID, firstID)
			if err != nil {
				return err
			}
			if err := add(f.Journal, "AND (ms, n) > (?, ?) ORDER BY ms, n LIMIT ?", after.ms, after.n, most); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// maxPairs is how many fields an entry may have, the same on every engine.
const maxPairs = 1000

// check refuses what this engine cannot store as it was given.
func check(c broker.Change) error {
	if err := c.Check(); err != nil {
		return err
	}
	text := func(i int, x broker.Text) error {
		for _, p := range x {
			if !utf8.ValidString(p.Text) {
				return invalid("write %d: a text is not UTF-8", i)
			}
		}
		return nil
	}
	for i, w := range c.Writes {
		if _, ok := kept[w.Append.Keep]; w.Kind == broker.WriteAppend && (!ok || len(w.Entry) > maxPairs) {
			return invalid("write %d: retention %q, %d fields", i, w.Append.Keep, len(w.Entry))
		}
		if err := errors.Join(text(i, w.Field), text(i, w.Value)); err != nil {
			return invalid("write %d: a text is not UTF-8", i)
		}
		for _, p := range w.Entry {
			if !utf8.ValidString(p.Name) || text(i, p.Value) != nil {
				return invalid("write %d: a text is not UTF-8", i)
			}
		}
	}
	return nil
}

// Apply checks every guard, then does every write, or none.
func (b *Store) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	return b.change(ctx, c, nil)
}

// Ack is a change that also takes an entry off its reader's pending ones. The
// guards are told first, then an entry that is not pending.
func (b *Store) Ack(ctx context.Context, r broker.AckRequest) error {
	if _, ok := parseID(r.ID); !r.Journal.Valid() || r.Reader == "" || !ok {
		return invalid("ack: want a journal, a reader and an entry id, not %q", r.ID)
	}
	_, err := b.change(ctx, r.Change, &r)
	return err
}

func (b *Store) change(ctx context.Context, c broker.Change, ack *broker.AckRequest) (broker.Applied, error) {
	if err := check(c); err != nil {
		return broker.Applied{}, err
	}
	var done broker.Applied
	err := b.do(ctx, &request{run: func(t *txn, _ bool) (_ bool, err error) {
		done, err = t.apply(c, ack)
		return false, err
	}}, 0)
	if err != nil {
		return broker.Applied{}, err
	}
	return done, nil
}

// Take hands a reader its oldest pending entry, else its next one, under its
// lease as it is when the entry is handed out: a caller that lost it while it
// waited gets a conflict and no entry.
func (b *Store) Take(ctx context.Context, r broker.TakeRequest) (*broker.Taken, error) {
	if !r.Journal.Valid() || r.Reader == "" || r.Lease.Kind != broker.GuardValue || !r.Lease.Key.Valid() {
		return nil, invalid("take: want a journal, a reader and its lease (ValueIs)")
	}
	var got *broker.Taken
	req := &request{run: func(t *txn, waited bool) (_ bool, err error) {
		got, err = t.take(r, waited)
		return got == nil, err
	}}
	if r.Wait > 0 {
		req.journal = r.Journal
	}
	if err := b.do(ctx, req, r.Wait); err != nil {
		if errors.Is(err, broker.ErrUnknown) {
			// Handed out or not, it comes back: nothing is lost by asking again.
			return nil, &broker.Error{Kind: broker.ErrFailed, Text: err.Error()}
		}
		return nil, err
	}
	if got == nil {
		return nil, ctx.Err() // it may have ended while the writer looked
	}
	return got, nil
}

// take is Take in the writer. One that waited looks at new entries only: one
// that is pending by now was just handed to another consumer of the reader.
func (t *txn) take(r broker.TakeRequest, waited bool) (*broker.Taken, error) {
	j, err := t.typed(r.Journal, broker.TypeJournal, t.now)
	if err != nil {
		return nil, err
	}
	var at entryID
	known := false
	if j != nil {
		if known, err = t.one("SELECT ms, n FROM reader WHERE record=? AND name=?", []any{j.id, r.Reader}, &at.ms, &at.n); err != nil {
			return nil, err
		}
	}
	if !known {
		return nil, &broker.Error{Kind: broker.ErrFailed, Text: "broker: " + string(r.Journal) + " has no reader " + r.Reader}
	}
	leased := func() error {
		if ok, err := t.holds(r.Lease); err != nil || !ok {
			return errOr(err, func() error { return &broker.Conflict{} })
		}
		return nil
	}
	if !waited {
		var id entryID
		var attempt int64
		found, err := t.one("SELECT ms, n, attempt FROM pending WHERE record=? AND reader=? ORDER BY ms, n LIMIT 1", []any{j.id, r.Reader}, &id.ms, &id.n, &attempt)
		if err != nil {
			return nil, err
		}
		if found {
			if err := leased(); err != nil {
				return nil, err
			}
			if _, err := t.exec("UPDATE pending SET attempt=attempt+1, consumer=?, since=? WHERE record=? AND reader=? AND ms=? AND n=?",
				r.Consumer, t.now, j.id, r.Reader, id.ms, id.n); err != nil {
				return nil, err
			}
			out := &broker.Taken{Entry: broker.Entry{Journal: r.Journal, ID: id.String()}, Attempt: attempt + 1, Again: true}
			body, err := t.entries(r.Journal, j, "AND ms=? AND n=?", id.ms, id.n)
			if len(body) > 0 {
				out.Fields = body[0].Fields
			}
			return out, err
		}
	}
	next, err := t.entries(r.Journal, j, "AND (ms, n) > (?, ?) ORDER BY ms, n LIMIT 1", at.ms, at.n)
	if err != nil || len(next) == 0 {
		return nil, err
	}
	if err := leased(); err != nil {
		return nil, err
	}
	id, _ := parseID(next[0].ID)
	if _, err := t.exec("INSERT INTO pending VALUES(?,?,?,?,?,1,?)", j.id, r.Reader, id.ms, id.n, r.Consumer, t.now); err != nil {
		return nil, err
	}
	if _, err := t.exec("UPDATE reader SET ms=?, n=? WHERE record=? AND name=?", id.ms, id.n, j.id, r.Reader); err != nil {
		return nil, err
	}
	return &broker.Taken{Entry: next[0], Attempt: 1}, nil
}

// Export lists the records at one instant. Their data is the whole file: SaveTo.
func (b *Store) Export(ctx context.Context) (broker.Copy, error) {
	var out broker.Copy
	err := b.view(ctx, func(c *conn, now time.Time) error {
		out.Time = now
		var ends []bool
		recs, err := c.list("", now.UnixMilli(), func(e bool) { ends = append(ends, e) })
		for i, r := range recs {
			out.Records = append(out.Records, broker.Copied{Record: r, Expires: ends[i]})
		}
		return err
	})
	return out, err
}
