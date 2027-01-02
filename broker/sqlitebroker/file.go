// Package sqlitebroker runs the eight operations of package broker on one SQLite
// file for each project. It is the engine alone, in the process that opens the
// file; one process at a time may (docs/superpowers/specs/2026-12-23-native-broker-design.md §5).
package sqlitebroker

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	_ "modernc.org/sqlite" // the driver, pure Go
)

const (
	applicationID = 0x41425553 // "ABUS": the file is a project of agentbus
	schemaVersion = 3

	// SQLite writes over its log and never shortens it: one large change would
	// hold its size on the disk until the file is closed. Past this it is cut.
	walKept = 8 << 20
)

// A record is a row of record; a map's fields, a journal's entries, readers and
// entries handed out are rows that name it. A set's members are fields with no
// value, or with their time in a dated set; a list's items are entries whose ms is
// their place and fields their text. Times are ms since the epoch.
const schema = `
CREATE TABLE meta(name TEXT PRIMARY KEY, value) WITHOUT ROWID; -- project, rev: the last one given, life: newLife
CREATE TABLE record(
	id INTEGER PRIMARY KEY, key TEXT UNIQUE NOT NULL, type TEXT NOT NULL,
	rev INTEGER NOT NULL, -- of the project's one counter, given anew at each change
	expires INTEGER,      -- NULL: never
	value TEXT,           -- a value's
	last_ms INTEGER NOT NULL DEFAULT 0, last_n INTEGER NOT NULL DEFAULT 0, -- a journal's last id, its entry removed or not
	length INTEGER NOT NULL DEFAULT 0, added INTEGER NOT NULL DEFAULT 0, -- its number of entries, and of those ever added
	gone_ms INTEGER NOT NULL DEFAULT 0, gone_n INTEGER NOT NULL DEFAULT 0); -- the highest id RemoveEntry took out
CREATE TABLE field(record INTEGER, name TEXT, value TEXT NOT NULL, PRIMARY KEY(record, name)) WITHOUT ROWID;
CREATE TABLE entry(record INTEGER NOT NULL, ms INTEGER NOT NULL, n INTEGER NOT NULL, fields TEXT NOT NULL, UNIQUE(record, ms, n));
CREATE TABLE reader(record INTEGER, name TEXT, ms INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(record, name)) WITHOUT ROWID;
CREATE TABLE pending(
	record INTEGER, reader TEXT, ms INTEGER, n INTEGER, consumer TEXT NOT NULL, attempt INTEGER NOT NULL, since INTEGER NOT NULL,
	PRIMARY KEY(record, reader, ms, n)) WITHOUT ROWID;
CREATE INDEX record_expires ON record(expires) WHERE expires IS NOT NULL;`

// conn is one connection and its prepared statements. One goroutine at a time.
type conn struct {
	db    *sql.DB
	c     *sql.Conn
	stmts map[string]*sql.Stmt
	life  string // the file's, once checked
}

var bg = context.Background()

// dial opens a connection to the file at path, which is there. A power cut takes
// nothing that was committed: FULL flushes at each commit, and fullfsync makes
// that flush empty the drive's cache on macOS, where fsync alone does not.
func dial(path string, readOnly bool) (*conn, error) {
	if err := livebroker.Refuse(path); err != nil {
		return nil, err
	}
	q := url.Values{"mode": {"rw"}, "_pragma": {
		"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)", "fullfsync(1)", "checkpoint_fullfsync(1)",
		"journal_size_limit(" + itoa(walKept) + ")", "secure_delete(1)", "trusted_schema(0)", "query_only(" + map[bool]string{true: "1", false: "0"}[readOnly] + ")"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	c, err := db.Conn(bg)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &conn{db: db, c: c, stmts: map[string]*sql.Stmt{}}, nil
}

func (c *conn) close() error { return errors.Join(c.c.Close(), c.db.Close()) }

func (c *conn) stmt(q string) (*sql.Stmt, error) {
	if s := c.stmts[q]; s != nil {
		return s, nil
	}
	s, err := c.c.PrepareContext(bg, q)
	if err == nil {
		c.stmts[q] = s
	}
	return s, err
}

// exec runs q and gives the number of rows it changed.
func (c *conn) exec(q string, args ...any) (int64, error) {
	s, err := c.stmt(q)
	if err != nil {
		return 0, err
	}
	res, err := s.Exec(args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// one reads q's first row into dest; false when there is none.
func (c *conn) one(q string, args []any, dest ...any) (bool, error) {
	s, err := c.stmt(q)
	if err != nil {
		return false, err
	}
	err = s.QueryRow(args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// each calls row for every row of q.
func (c *conn) each(q string, args []any, row func(scan func(...any) error) error) error {
	s, err := c.stmt(q)
	if err != nil {
		return err
	}
	rows, err := s.Query(args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Create makes project's file at path, which must not be there, for its owner
// alone, with first done in it. Either all of it is there after a power cut, or
// no file. The files SQLite puts beside it take its mode.
func Create(path, project string, first ...broker.Write) (err error) {
	if err := livebroker.Refuse(path); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return &os.PathError{Op: "create", Path: path, Err: os.ErrExist}
	}
	if err := settled(path); err != nil {
		return err
	}
	tmp, err := temporary(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, remove(tmp)) }()
	err = func() error {
		c, err := dial(tmp, false)
		if err != nil {
			return err
		}
		_, err = c.c.ExecContext(bg, "BEGIN IMMEDIATE;"+schema+
			fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=%d;", applicationID, schemaVersion))
		if err == nil {
			_, err = c.exec("INSERT INTO meta VALUES('project', ?), ('rev', 0), ('life', ?)", project, newLife())
		}
		if err == nil {
			_, err = c.exec("COMMIT")
		}
		return errors.Join(err, c.close())
	}()
	if err == nil && len(first) > 0 {
		var b *Store
		if b, err = Open(tmp, project); err == nil {
			_, err = b.Apply(bg, broker.Change{Writes: first})
			err = errors.Join(err, b.Close())
		}
	}
	if err != nil {
		return err
	}
	if err := os.Link(tmp, path); err != nil { // never over a file that is there
		return err
	}
	return syncDir(filepath.Dir(path))
}

// temporary makes an empty file beside path, its owner's alone.
func temporary(path string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), TemporaryPrefix+"*")
	if err != nil {
		return "", err
	}
	return f.Name(), f.Close()
}

// TemporaryPrefix begins the name of a file that is worth nothing once the
// process that made it has ended.
const TemporaryPrefix = ".tmp-"

// syncDir makes a file just made in dir survive a power cut.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// beside are the ends of the names of a file and of what SQLite keeps with it.
var beside = []string{"", "-wal", "-shm", "-journal"}

// remove deletes the file at path and what SQLite keeps beside it.
func remove(path string) error {
	var errs []error
	for _, suffix := range beside {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// claimed are the files this process has a Store on.
var claimed struct {
	sync.Mutex
	files []os.FileInfo
}

// claim takes the file at path, whatever name leads to it, until release.
// Another process is kept out by the broker's own lock, not here.
func claim(path string) (release func(), err error) {
	f, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	same := func(o os.FileInfo) bool { return os.SameFile(f, o) }
	claimed.Lock()
	defer claimed.Unlock()
	if slices.ContainsFunc(claimed.files, same) {
		return nil, errors.New("it is already open in this process")
	}
	claimed.files = append(claimed.files, f)
	return func() {
		claimed.Lock()
		defer claimed.Unlock()
		claimed.files = slices.DeleteFunc(claimed.files, same)
	}, nil
}

// ours refuses a file that is no project before SQLite opens it: SQLite would
// make a database of an empty one. The header is documented (sqlite.org/fileformat).
// Never call it on a file this process has open in SQLite: closing any
// descriptor of a file drops the process's POSIX locks on it (sqlite.org/howtocorrupt).
func ours(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return header(f)
}

// header refuses what does not begin as a project does. A read that fails says nothing
// of the file: only its end, come too soon, does.
func header(f io.Reader) error {
	head := make([]byte, 72)
	_, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if err != nil || string(head[:16]) != "SQLite format 3\x00" || binary.BigEndian.Uint32(head[68:]) != applicationID {
		return notWhole("it is not a project of agentbus")
	}
	return nil
}

// newLife names what a project is from its creation or its restore on. A Rev
// holds it: the counter of a file restored gives again numbers that the one it
// replaced had given to something else.
func newLife() string { return rand.Text() }

// check says why the file c has open is not project's, as this build reads it.
func (c *conn) check(project string) error {
	var version int
	if _, err := c.one("PRAGMA user_version", nil, &version); err != nil {
		return err
	}
	switch {
	case version > schemaVersion:
		return fmt.Errorf("a newer agentbus wrote it (format %d, this one reads %d)", version, schemaVersion)
	case version < schemaVersion:
		return fmt.Errorf("its format is %d, this agentbus reads %d", version, schemaVersion)
	}
	var name string
	if _, err := c.one("SELECT value FROM meta WHERE name='project'", nil, &name); err != nil {
		return err
	}
	if name != project {
		return fmt.Errorf("it is project %q, not %q", name, project)
	}
	ok, err := c.one("SELECT value FROM meta WHERE name='life'", nil, &c.life)
	return said(ok && c.life != "", err, "it does not say which life it is of")
}

// maxCounter is the last number given: a change past it is refused, so that the
// file still opens. No request gives as many as there are left past it.
const maxCounter = math.MaxInt64 / 2

// counter is the last Rev given. A file that does not say it, or that counts fewer
// changes than its records hold, is refused: numbers would be given again.
func (c *conn) counter() (rev int64, err error) {
	ok, err := c.one("SELECT value FROM meta WHERE name='rev'", nil, &rev)
	if err := said(ok && rev >= 0, err, "it does not say how many changes it had"); err != nil {
		return 0, err
	}
	if rev > maxCounter {
		return 0, fmt.Errorf("it counts %d changes, more than a project can have had", rev)
	}
	var last int64
	if _, err := c.one("SELECT coalesce(max(rev), 0) FROM record", nil, &last); err != nil {
		return 0, err
	}
	if last > rev {
		return 0, fmt.Errorf("it counts %d changes and holds the one numbered %d", rev, last)
	}
	return rev, nil
}

func invalid(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + fmt.Sprintf(format, a...)}
}

func wrongType(k broker.Key, have, want broker.Type) error {
	return &broker.Error{Kind: broker.ErrWrongType, Text: fmt.Sprintf("broker: %s is a %s, not a %s", k, have, want)}
}

// asBroker is err as this package answers it: a broker's own error as it is,
// any other, SQLite's or the disk's, as ErrFailed.
func asBroker(err error) error {
	var own *broker.Error
	var conflict *broker.Conflict
	if err == nil || errors.As(err, &own) || errors.As(err, &conflict) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	out := &broker.Error{Kind: broker.ErrFailed, Text: "broker: " + err.Error()}
	if corrupt(err) {
		return damaged{out}
	}
	return out
}

// damaged is a broker's error whose cause is the file.
type damaged struct{ error }

func (d damaged) Unwrap() error { return d.error }

// Damaged is whether err, of this package, says that the project's file is damaged: not
// that another build wrote it, nor that it could not be read this time.
func Damaged(err error) bool { return errors.As(err, new(damaged)) }

// notWhole is what this package itself finds missing in a file, where SQLite finds
// nothing wrong.
type notWhole string

func (n notWhole) Error() string { return string(n) }

// said is what reading something that every project says gives: nothing when it is
// there, or what the file is without it. A read that failed has not looked.
func said(there bool, err error, without notWhole) error {
	if err != nil || there {
		return err
	}
	return without
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
