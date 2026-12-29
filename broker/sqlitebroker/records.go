package sqlitebroker

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// record is a row of record.
type record struct {
	id           int64
	kind         broker.Type
	rev          int64
	life         string // the file's
	expires      *int64
	value        *string
	lastMS, last int64 // a journal's last id
	length       int64
	added        int64
	gone         entryID
}

// find is record k at the time now, nil when there is none or its time is past.
func (c *conn) find(k broker.Key, now int64) (*record, error) {
	r := &record{life: c.life}
	ok, err := c.one("SELECT id, type, rev, expires, value, last_ms, last_n, length, added, gone_ms, gone_n FROM record WHERE key=?", []any{string(k)},
		&r.id, &r.kind, &r.rev, &r.expires, &r.value, &r.lastMS, &r.last, &r.length, &r.added, &r.gone.ms, &r.gone.n)
	if err != nil || !ok || r.expires != nil && *r.expires <= now {
		return nil, err
	}
	return r, nil
}

// typed is find, for a record that must be of a type when it is there.
func (c *conn) typed(k broker.Key, want broker.Type, now int64) (*record, error) {
	r, err := c.find(k, now)
	if r != nil && r.kind != want {
		return nil, wrongType(k, r.kind, want)
	}
	return r, err
}

func (r *record) state() broker.Rev {
	if r == nil {
		return ""
	}
	return broker.Rev(r.life + "." + itoa(r.rev))
}

// drop deletes the record whose row is id, with all that names it.
func (t *txn) drop(id int64) error {
	for _, table := range []string{"field", "entry", "reader", "pending"} {
		if _, err := t.exec("DELETE FROM "+table+" WHERE record=?", id); err != nil {
			return err
		}
	}
	_, err := t.exec("DELETE FROM record WHERE id=?", id)
	return err
}

func (t *txn) dropKey(k broker.Key) error {
	var id int64
	ok, err := t.one("SELECT id FROM record WHERE key=?", []any{string(k)}, &id)
	if err != nil || !ok {
		return err
	}
	return t.drop(id)
}

// sweep deletes the records whose time is past. They are absent already, for
// every read and guard: this gives their room back.
func (t *txn) sweep(now int64) error {
	var ids []int64
	if err := t.each("SELECT id FROM record WHERE expires<=?", []any{now}, func(scan func(...any) error) error {
		var id int64
		err := scan(&id)
		ids = append(ids, id)
		return err
	}); err != nil {
		return err
	}
	for _, id := range ids {
		if err := t.drop(id); err != nil {
			return err
		}
	}
	return nil
}

// ensure is record k, made when it is not there.
func (t *txn) ensure(k broker.Key, kind broker.Type) (*record, error) {
	r, err := t.typed(k, kind, t.now)
	if err != nil || r != nil {
		return r, err
	}
	if err := t.dropKey(k); err != nil { // one whose time is past
		return nil, err
	}
	r = &record{kind: kind, rev: t.nextRev()}
	_, err = t.one("INSERT INTO record(key, type, rev) VALUES(?,?,?) RETURNING id", []any{string(k), string(kind), r.rev}, &r.id)
	return r, err
}

func (t *txn) changed(r *record) error {
	_, err := t.exec("UPDATE record SET rev=? WHERE id=?", t.nextRev(), r.id)
	return err
}

func (c *conn) field(r *record, name string) (value string, ok bool, err error) {
	if r == nil {
		return "", false, nil
	}
	ok, err = c.one("SELECT value FROM field WHERE record=? AND name=?", []any{r.id, name}, &value)
	return value, ok, err
}

// holds reports whether g holds.
func (t *txn) holds(g broker.Guard) (bool, error) {
	switch g.Kind {
	case broker.GuardNotAfter:
		return t.now <= g.Time.UnixMilli(), nil
	case broker.GuardAbsent, broker.GuardPresent:
		r, err := t.find(g.Key, t.now)
		return (r != nil) == (g.Kind == broker.GuardPresent), err
	case broker.GuardNoExpiry:
		r, err := t.find(g.Key, t.now)
		return r == nil || r.expires == nil, err
	case broker.GuardValue:
		r, err := t.typed(g.Key, broker.TypeValue, t.now)
		if err != nil || r == nil || r.value == nil || *r.value != g.Value {
			return false, err
		}
		// One with no expiry has no time left to count, as in Redis.
		return g.Left == 0 || r.expires != nil && *r.expires-t.now >= g.Left.Milliseconds(), nil
	case broker.GuardField, broker.GuardNoField, broker.GuardHasField:
		r, err := t.typed(g.Key, broker.TypeMap, t.now)
		if err != nil {
			return false, err
		}
		v, ok, err := t.field(r, g.Field)
		switch g.Kind {
		case broker.GuardField:
			return ok && v == g.Value, err
		case broker.GuardNoField:
			return !ok, err
		}
		return ok, err
	case broker.GuardUnchanged:
		r, err := t.find(g.Key, t.now)
		if r != nil && (r.kind == broker.TypeValue || r.kind == broker.TypeSet || r.kind == broker.TypeDated) {
			return false, wrongType(g.Key, r.kind, broker.TypeMap)
		}
		return err == nil && r.state() == broker.Rev(g.Value), err
	case broker.GuardMember, broker.GuardNoMember:
		r, err := t.find(g.Key, t.now)
		if err != nil {
			return false, err
		}
		if r != nil && r.kind != broker.TypeSet && r.kind != broker.TypeDated {
			return false, wrongType(g.Key, r.kind, broker.TypeSet)
		}
		_, in, err := t.field(r, g.Value)
		return in == (g.Kind == broker.GuardMember), err
	case broker.GuardReader:
		r, err := t.typed(g.Key, broker.TypeJournal, t.now)
		if err != nil {
			return false, err
		}
		f, err := t.reader(r, g.Field)
		return f.Rev == broker.Rev(g.Value), err
	case broker.GuardNames:
		recs, err := t.list(string(g.Key), t.now, nil)
		return broker.NamesAre(g.Key, recs).Value == g.Value, err
	case broker.GuardEntry:
		r, err := t.typed(g.Key, broker.TypeJournal, t.now)
		if err != nil || r == nil {
			return false, err
		}
		id, ok := parseID(g.Value)
		if !ok {
			return false, invalid("guard: %q is no entry id", g.Value)
		}
		return t.one("SELECT 1 FROM entry WHERE record=? AND ms=? AND n=?", []any{r.id, id.ms, id.n}, new(int))
	}
	return false, invalid("unknown guard %q", g.Kind)
}

// apply is a whole change, and an ack with it: the guards, the entry
// acknowledged, the writes in their order. An error undoes them, by the
// savepoint around the request.
func (t *txn) apply(c broker.Change, ack *broker.AckRequest) (broker.Applied, error) {
	for i, g := range c.Guards {
		if ok, err := t.holds(g); err != nil {
			return broker.Applied{}, err
		} else if !ok {
			return broker.Applied{}, &broker.Conflict{Guard: i}
		}
	}
	if ack != nil {
		if err := t.ack(ack); err != nil {
			return broker.Applied{}, err
		}
	}
	results := make([]string, len(c.Writes))
	for i, w := range c.Writes {
		var err error
		if results[i], err = t.write(i, w, results); err != nil {
			return broker.Applied{}, err
		}
	}
	return broker.Applied{Time: time.UnixMilli(t.now), Results: results}, nil
}

func (t *txn) ack(r *broker.AckRequest) error {
	id, _ := parseID(r.ID)
	j, err := t.typed(r.Journal, broker.TypeJournal, t.now)
	if err != nil {
		return err
	}
	var n int64
	if j != nil {
		if n, err = t.exec("DELETE FROM pending WHERE record=? AND reader=? AND ms=? AND n=?", j.id, r.Reader, id.ms, id.n); err != nil {
			return err
		}
	}
	if n == 0 {
		return &broker.Error{Kind: broker.ErrNotPending, Text: "broker: " + r.ID + " is not pending with " + r.Reader}
	}
	return nil
}

// text is x with what only the broker knows filled in.
func (t *txn) text(x broker.Text, results []string) string {
	var b strings.Builder
	for _, p := range x {
		switch p.Kind {
		case broker.PartNow:
			b.WriteString(itoa(t.now + p.Add))
		case broker.PartSeconds:
			b.WriteString(itoa(t.now / 1000))
		case broker.PartRef:
			b.WriteString(results[p.Ref])
		default:
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func (t *txn) write(i int, w broker.Write, results []string) (string, error) {
	switch w.Kind {
	case broker.WritePut:
		r, err := t.ensure(w.Key, broker.TypeMap)
		if err != nil {
			return "", err
		}
		return "", t.put(r, t.text(w.Field, results), t.text(w.Value, results))
	case broker.WriteRemove:
		return "", t.remove(w.Key, broker.TypeMap, "field", "name=?", t.text(w.Field, results))
	case broker.WriteAddMember:
		r, err := t.ensure(w.Key, broker.TypeSet)
		if err != nil {
			return "", err
		}
		return "", t.put(r, t.text(w.Value, results), "")
	case broker.WriteRemoveMember:
		return "", t.remove(w.Key, broker.TypeSet, "field", "name=?", t.text(w.Value, results))
	case broker.WriteAddDated:
		r, err := t.ensure(w.Key, broker.TypeDated)
		if err != nil {
			return "", err
		}
		m := t.text(w.Value, results)
		if _, in, err := t.field(r, m); err != nil || in {
			return "", err
		}
		return "", t.put(r, m, itoa(t.now))
	case broker.WriteRemoveOlder:
		return "", t.remove(w.Key, broker.TypeDated, "field", "CAST(value AS INTEGER)<=?", t.now-w.Expiry.Milliseconds())
	case broker.WritePush:
		r, err := t.ensure(w.Key, broker.TypeList)
		if err != nil {
			return "", err
		}
		return "", t.insertRow(r, entryID{r.lastMS + 1, 0}, t.text(w.Value, results))
	case broker.WriteRemoveItem:
		return "", t.remove(w.Key, broker.TypeList, "entry", "fields=?", t.text(w.Value, results))
	case broker.WriteRemoveEntry:
		return "", t.removeEntry(w.Key, t.text(w.Value, results))
	case broker.WriteEmpty:
		return t.empty(w.Key)
	case broker.WriteOpenReader:
		r, err := t.ensure(w.Key, broker.TypeJournal)
		if err != nil {
			return "", err
		}
		from, _ := parseID(w.Value[0].Text)
		_, err = t.exec("INSERT OR IGNORE INTO reader VALUES(?,?,?,?)", r.id, w.Field[0].Text, from.ms, from.n)
		return "", err
	case broker.WriteMoveReader, broker.WriteDropReader, broker.WriteSettle:
		return "", t.reads(w)
	case broker.WriteAdd:
		r, err := t.ensure(w.Key, broker.TypeMap)
		if err != nil {
			return "", err
		}
		name := t.text(w.Field, results)
		v, ok, err := t.field(r, name)
		if err != nil {
			return "", err
		}
		if !ok {
			v = "0"
		}
		n, whole := number(v)
		if !whole {
			return "", &broker.Error{Kind: broker.ErrNotNumber, Text: fmt.Sprintf("broker: %s %s holds no whole number", w.Key, name)}
		}
		sum := itoa(n + w.N)
		return sum, t.put(r, name, sum)
	case broker.WriteSet:
		r, err := t.ensure(w.Key, broker.TypeValue)
		if err != nil {
			return "", err
		}
		var expires *int64
		if w.Expiry > 0 {
			at := t.now + w.Expiry.Milliseconds()
			expires = &at
		}
		_, err = t.exec("UPDATE record SET value=?, expires=?, rev=? WHERE id=?", t.text(w.Value, results), expires, t.nextRev(), r.id)
		return "", err
	case broker.WriteDrop:
		return "", t.dropKey(w.Key)
	case broker.WriteExpire, broker.WriteExpireIfNone:
		r, err := t.find(w.Key, t.now)
		if err != nil || r == nil || w.Kind == broker.WriteExpireIfNone && r.expires != nil {
			return "", err
		}
		_, err = t.exec("UPDATE record SET expires=? WHERE id=?", t.now+w.Expiry.Milliseconds(), r.id)
		return "", err
	case broker.WriteAppend:
		if w.Append.Chain {
			return t.appendLink(w, results)
		}
		return t.append(w, results)
	}
	return "", invalid("write %d: unknown kind %q", i, w.Kind)
}

func errOr(err error, next func() error) error {
	if err != nil {
		return err
	}
	return next()
}

// remove takes out of record k its rows of table that which, a constant, picks by v. A record
// with none left is no record.
func (t *txn) remove(k broker.Key, kind broker.Type, table, which string, v any) error {
	r, err := t.typed(k, kind, t.now)
	if err != nil || r == nil {
		return err
	}
	n, err := t.exec("DELETE FROM "+table+" WHERE record=? AND "+which, r.id, v)
	if err != nil || n == 0 {
		return err
	}
	if some, err := t.one("SELECT 1 FROM "+table+" WHERE record=? LIMIT 1", []any{r.id}, new(int)); err != nil || some {
		return errOr(err, func() error { return t.changed(r) })
	}
	return t.drop(r.id)
}

// reads does a write on a reader that is there, or none.
func (t *txn) reads(w broker.Write) error {
	r, err := t.typed(w.Key, broker.TypeJournal, t.now)
	if err != nil || r == nil {
		return err
	}
	name := w.Field[0].Text
	switch w.Kind {
	case broker.WriteMoveReader:
		to, _ := parseID(w.Value[0].Text)
		_, err = t.exec("UPDATE reader SET ms=?, n=? WHERE record=? AND name=?", to.ms, to.n, r.id, name)
	case broker.WriteSettle:
		id, _ := parseID(w.Value[0].Text)
		_, err = t.exec("DELETE FROM pending WHERE record=? AND reader=? AND ms=? AND n=?", r.id, name, id.ms, id.n)
	default:
		if _, err = t.exec("DELETE FROM pending WHERE record=? AND reader=?", r.id, name); err == nil {
			_, err = t.exec("DELETE FROM reader WHERE record=? AND name=?", r.id, name)
		}
	}
	return err
}

// removeEntry takes the entry id out of the journal k, which stays one with none
// left: its ids go on.
func (t *txn) removeEntry(k broker.Key, id string) error {
	r, err := t.typed(k, broker.TypeJournal, t.now)
	at, ok := parseID(id)
	if err == nil && !ok {
		err = invalid("%q is no entry id", id)
	}
	if err != nil || r == nil {
		return err
	}
	n, err := t.exec("DELETE FROM entry WHERE record=? AND ms=? AND n=?", r.id, at.ms, at.n)
	if err != nil || n == 0 {
		return err
	}
	if _, err := t.exec("UPDATE record SET length=length-? WHERE id=?", n, r.id); err != nil {
		return err
	}
	if _, err := t.exec("UPDATE record SET gone_ms=?2, gone_n=?3 WHERE id=?1 AND (gone_ms, gone_n) < (?2, ?3)", r.id, at.ms, at.n); err != nil {
		return err
	}
	return t.changed(r)
}

// empty takes every entry out of the journal k, as trim does, and says how many.
func (t *txn) empty(k broker.Key) (string, error) {
	r, err := t.typed(k, broker.TypeJournal, t.now)
	if err != nil || r == nil || r.length == 0 {
		return "0", err
	}
	n, err := t.exec("DELETE FROM entry WHERE record=?", r.id)
	if err != nil {
		return "", err
	}
	if _, err := t.exec("UPDATE record SET length=0 WHERE id=?", r.id); err != nil {
		return "", err
	}
	return itoa(n), t.changed(r)
}

func (t *txn) put(r *record, name, value string) error {
	if _, err := t.exec("INSERT INTO field VALUES(?,?,?) ON CONFLICT DO UPDATE SET value=excluded.value", r.id, name, value); err != nil {
		return err
	}
	return t.changed(r)
}

// number is the whole number v holds, of 15 characters at most: every sum is
// then exact, and every engine agrees on what an Add takes.
func number(v string) (int64, bool) {
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && len(v) <= 15 && itoa(n) == v
}

// kept is about how many entries each retention keeps; 0 keeps all, but for
// KeepFor, which goes by age, and KeepLast, which says how many.
var kept = map[broker.Retention]int64{broker.KeepActivity: 1000, broker.KeepAll: 0, broker.KeepEvents: 10000, broker.KeepReadings: 2000, broker.KeepFor: 0, broker.KeepLast: 0}

// slack is how many entries past its retention a journal may hold, so that not
// every Append has to trim.
const slack = 100

// appendLink appends an audit's link. A trail that cannot be written never stops
// the act it records: the link alone is undone, and its result is "".
func (t *txn) appendLink(w broker.Write, results []string) (string, error) {
	if _, err := t.exec("SAVEPOINT link"); err != nil {
		return "", err
	}
	rev := t.rev
	id, err := t.append(w, results)
	if err != nil {
		if !linkAlone(err) {
			return "", err
		}
		if _, err := t.exec("ROLLBACK TO link"); err != nil { // SQLite undid the whole
			return "", err
		}
		id, t.rev = "", rev
	}
	_, err = t.exec("RELEASE link")
	return id, err
}

// linkAlone is whether err says something of the link and not of the disk, the
// file or the connection, which would fail the batch's other writes as well.
func linkAlone(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return true
	}
	switch e.Code() & 0xff {
	case sqlite3.SQLITE_CONSTRAINT, sqlite3.SQLITE_ERROR, sqlite3.SQLITE_TOOBIG, sqlite3.SQLITE_MISMATCH:
		return true
	}
	return false
}

func (t *txn) append(w broker.Write, results []string) (string, error) {
	r, err := t.ensure(w.Key, broker.TypeJournal)
	if err != nil {
		return "", err
	}
	fields := make(map[string]string, len(w.Entry)+3)
	for _, p := range w.Entry {
		fields[p.Name] = t.text(p.Value, results)
	}
	if w.Append.Chain {
		if err := t.link(r, w, fields); err != nil {
			return "", err
		}
	}
	id := entryID{t.now, 0}
	if id.ms <= r.lastMS { // the same millisecond, or a clock that went back
		id = entryID{r.lastMS, r.last + 1}
	}
	if err := t.insert(r, id, fields); err != nil {
		return "", err
	}
	if err := t.trim(r, w.Append); err != nil {
		return "", err
	}
	t.touched[w.Key] = true
	return id.String(), nil
}

// link makes fields an audit's next link: its time, the hash of the entry before
// it, and its own, of that hash, the time and the entry's values, one a line.
func (t *txn) link(r *record, w broker.Write, fields map[string]string) error {
	var last string
	if _, err := t.one("SELECT fields FROM entry WHERE record=? ORDER BY ms DESC, n DESC LIMIT 1", []any{r.id}, &last); err != nil {
		return err
	}
	before := map[string]string{}
	if last != "" {
		if err := json.Unmarshal([]byte(last), &before); err != nil {
			return err
		}
	}
	lines := []string{before["hash"], itoa(t.now)}
	for _, p := range w.Entry {
		lines = append(lines, fields[p.Name])
	}
	sum := sha1.Sum([]byte(strings.Join(lines, "\n")))
	fields["at"], fields["prev"], fields["hash"] = lines[1], lines[0], hex.EncodeToString(sum[:])
	return nil
}

func (t *txn) insert(r *record, id entryID, fields map[string]string) error {
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return t.insertRow(r, id, string(body))
}

func (t *txn) insertRow(r *record, id entryID, body string) error {
	if _, err := t.exec("INSERT INTO entry VALUES(?,?,?,?)", r.id, id.ms, id.n, body); err != nil {
		return err
	}
	r.length++
	r.added++
	_, err := t.exec("UPDATE record SET last_ms=?, last_n=?, length=?, added=?, rev=? WHERE id=?", id.ms, id.n, r.length, r.added, t.nextRev(), r.id)
	return err
}

// trim drops the entries o no longer keeps. One that is pending goes too: its
// reader is told its id alone.
func (t *txn) trim(r *record, o broker.AppendOptions) (err error) {
	var gone int64
	most := kept[o.Keep] + o.Last
	switch {
	case o.Keep == broker.KeepFor:
		gone, err = t.exec("DELETE FROM entry WHERE record=? AND ms<?", r.id, t.now-o.For.Milliseconds())
	case most > 0 && r.length > most+slack:
		gone, err = t.exec("DELETE FROM entry WHERE record=?1 AND (ms, n) <= (SELECT ms, n FROM entry WHERE record=?1 ORDER BY ms DESC, n DESC LIMIT 1 OFFSET ?2)", r.id, most)
	}
	if err != nil || gone == 0 {
		return err
	}
	_, err = t.exec("UPDATE record SET length=length-? WHERE id=?", gone, r.id)
	return err
}

// entryID is an entry's id, "<ms>-<n>".
type entryID struct{ ms, n int64 }

func (id entryID) String() string { return itoa(id.ms) + "-" + itoa(id.n) }

var firstID, lastID = entryID{0, 0}, entryID{math.MaxInt64, math.MaxInt64}

// parseID reads a whole id.
func parseID(s string) (entryID, bool) {
	ms, n, ok := strings.Cut(s, "-")
	a, err1 := strconv.ParseUint(ms, 10, 63)
	b, err2 := strconv.ParseUint(n, 10, 63)
	return entryID{int64(a), int64(b)}, ok && err1 == nil && err2 == nil
}

// parseEnd reads one end of a span: a whole id, or its ms alone, which stands
// for the first entry of that millisecond, or for the last at the far end.
func parseEnd(s string, open entryID) (entryID, error) {
	if s == "" {
		return open, nil
	}
	if id, ok := parseID(s); ok {
		return id, nil
	}
	ms, err := strconv.ParseUint(s, 10, 63)
	if err != nil {
		return entryID{}, invalid("%q is no entry id", s)
	}
	return entryID{int64(ms), open.n}, nil
}
