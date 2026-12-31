package bothbrokers

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"

	_ "modernc.org/sqlite" // the driver

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
)

// schemaVersion is the file's format this script knows (broker/sqlitebroker's
// file.go has it in full). Create makes the present one: another is refused.
const schemaVersion = 3

func open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw"}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		db.Close()
		return nil, err
	}
	if version != schemaVersion {
		db.Close()
		return nil, fmt.Errorf("the native broker's format is %d, this script knows %d", version, schemaVersion)
	}
	return db, nil
}

// WriteFile makes name's file at path with these records in it. The broker's own
// operations give new ids and times, so the rows are written here.
func WriteFile(ctx context.Context, path, name string, p Project) (err error) {
	if err := sqlitebroker.Create(path, name); err != nil {
		return err
	}
	db, err := open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rev := int64(0)
	for _, k := range slices.Sorted(maps.Keys(p)) {
		rev++
		if err := writeRecord(ctx, tx, rev, k, p[k]); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE meta SET value=? WHERE name='rev'", rev); err != nil {
		return err
	}
	return tx.Commit()
}

// writeRecord writes k as the row n, its number as a change too.
func writeRecord(ctx context.Context, tx *sql.Tx, n int64, k broker.Key, r *record) error {
	var err error
	do := func(q string, args ...any) {
		if err == nil {
			_, err = tx.ExecContext(ctx, q, args...)
		}
	}
	var expires, value any
	if r.expires != 0 {
		expires = r.expires
	}
	if r.kind == broker.TypeValue {
		value = r.value
	}
	last, length := r.last, len(r.entries)
	if r.kind == broker.TypeList {
		last, length = id{ms: int64(len(r.items))}, len(r.items)
	}
	do("INSERT INTO record(id, key, type, rev, expires, value, last_ms, last_n, length, added, gone_ms, gone_n) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
		n, string(k), string(r.kind), n, expires, value, last.ms, last.n, length, r.added, r.gone.ms, r.gone.n)
	for f, v := range r.fields {
		do("INSERT INTO field VALUES(?,?,?)", n, f, v)
	}
	for i, item := range r.items {
		do("INSERT INTO entry VALUES(?,?,0,?)", n, i+1, item)
	}
	for _, e := range r.entries {
		body, jerr := json.Marshal(e.fields)
		if jerr != nil {
			return jerr
		}
		do("INSERT INTO entry VALUES(?,?,?,?)", n, e.id.ms, e.id.n, string(body))
	}
	for reader, at := range r.readers {
		do("INSERT INTO reader VALUES(?,?,?,?)", n, reader, at.ms, at.n)
	}
	for _, p := range r.pending {
		do("INSERT INTO pending VALUES(?,?,?,?,?,?,?)", n, p.reader, p.id.ms, p.id.n, p.consumer, p.attempt, p.since)
	}
	return err
}

// ReadFile reads the file's records, as ReadRedis does Redis's.
func ReadFile(ctx context.Context, path string) (out Project, err error) {
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return readRows(ctx, db)
}

func readRows(ctx context.Context, db *sql.DB) (out Project, err error) {
	each := func(q string, row func(scan func(...any) error) error) {
		if err != nil {
			return
		}
		rows, qerr := db.QueryContext(ctx, q)
		if err = qerr; err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			if err = row(rows.Scan); err != nil {
				return
			}
		}
		err = rows.Err()
	}
	out = Project{}
	rows := map[int64]*record{}
	lengths := map[int64]int{}
	each("SELECT id, key, type, coalesce(expires, 0), coalesce(value, ''), last_ms, last_n, length, added, gone_ms, gone_n FROM record", func(scan func(...any) error) error {
		var n int64
		var length int
		var key string
		r := &record{}
		err := scan(&n, &key, &r.kind, &r.expires, &r.value, &r.last.ms, &r.last.n, &length, &r.added, &r.gone.ms, &r.gone.n)
		switch r.kind {
		case broker.TypeMap, broker.TypeSet, broker.TypeDated:
			r.fields = map[string]string{}
		case broker.TypeList:
			r.last, r.added = id{}, 0
		}
		out[broker.Key(key)], rows[n], lengths[n] = r, r, length
		return err
	})
	each("SELECT record, name, value FROM field", func(scan func(...any) error) error {
		var n int64
		var name, value string
		err := scan(&n, &name, &value)
		rows[n].fields[name] = value
		return err
	})
	each("SELECT record, ms, n, fields FROM entry ORDER BY record, ms, n", func(scan func(...any) error) error {
		var n int64
		var e entry
		var body string
		if err := scan(&n, &e.id.ms, &e.id.n, &body); err != nil {
			return err
		}
		if rows[n].kind == broker.TypeList {
			rows[n].items = append(rows[n].items, body)
			return nil
		}
		err := json.Unmarshal([]byte(body), &e.fields)
		rows[n].entries = append(rows[n].entries, e)
		return err
	})
	each("SELECT record, name, ms, n FROM reader", func(scan func(...any) error) error {
		var n int64
		var name string
		var at id
		err := scan(&n, &name, &at.ms, &at.n)
		if rows[n].readers == nil {
			rows[n].readers = map[string]id{}
		}
		rows[n].readers[name] = at
		return err
	})
	each("SELECT record, reader, consumer, ms, n, attempt, since FROM pending", func(scan func(...any) error) error {
		var n int64
		var p pending
		err := scan(&n, &p.reader, &p.consumer, &p.id.ms, &p.id.n, &p.attempt, &p.since)
		rows[n].pending = append(rows[n].pending, p)
		return err
	})
	for n, r := range rows {
		r.sortPending()
		// A list's own count is not kept when an item is removed: nothing reads it.
		if have := len(r.entries); err == nil && r.kind == broker.TypeJournal && have != lengths[n] {
			err = fmt.Errorf("a record says %d entries and has %d", lengths[n], have)
		}
	}
	return out, err
}

func (r *record) sortPending() {
	slices.SortFunc(r.pending, func(a, b pending) int {
		return cmp.Or(cmp.Compare(a.reader, b.reader), cmp.Compare(a.id.ms, b.id.ms), cmp.Compare(a.id.n, b.id.n))
	})
}
