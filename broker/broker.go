// Package broker is the one way to a project's data: eight operations over
// records, with no trace of the engine behind them. Redis runs them today
// (broker/redisbroker); a native broker will later. Rules live in the callers
// (bus/): they read, decide in Go, then Apply their writes guarded on what
// they read. The design is docs/superpowers/specs/2026-12-23-broker-interface-design.md.
package broker

import (
	"context"
	"regexp"
	"time"
)

// Key names a record inside its project, without the project: "ideas",
// "gate:coder". A Broker is bound to one project.
type Key string

var keyRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:.-]*$`)

// Valid reports whether k can name a record.
func (k Key) Valid() bool { return keyRE.MatchString(string(k)) }

// Type is what a record holds.
type Type string

const (
	TypeValue   Type = "value"   // one string
	TypeMap     Type = "map"     // fields, each a string
	TypeJournal Type = "journal" // entries in order, each with an id and fields
	TypeSet     Type = "set"     // members, each once, in no order
	TypeList    Type = "list"    // items in the order they were pushed
	TypeDated   Type = "dated"   // members, each once, with the time it was put there
	TypeOther   Type = "other"   // a type no operation writes yet
)

// Broker is a project's data. Its errors are this package's (errors.go), a
// context's or a connection's; never an engine's own type.
type Broker interface {
	// Hello says which protocol answers, for which project, and to whom.
	Hello(ctx context.Context) (Hello, error)
	// Get reads records at one instant, with the broker's time.
	Get(ctx context.Context, reads ...Read) (Snapshot, error)
	// List names the project's records whose key starts with prefix, sorted.
	List(ctx context.Context, prefix string) ([]Record, error)
	// Read reads journal entries from a position, waiting for one if asked.
	Read(ctx context.Context, r ReadRequest) ([]Entry, error)
	// Apply checks every guard, then does every write, or none of them.
	Apply(ctx context.Context, c Change) (Applied, error)
	// Take hands a reader its next entry, which stays pending until Ack.
	Take(ctx context.Context, r TakeRequest) (*Taken, error)
	// Ack confirms a taken entry, with the writes that go with it.
	Ack(ctx context.Context, r AckRequest) error
	// Export is a copy of the project's records at one instant.
	Export(ctx context.Context) (Copy, error)
}

// Protocol is the version of these operations.
const Protocol = 1

// Hello is the broker's answer to a new caller.
type Hello struct {
	Protocol int       `json:"protocol,omitzero"`
	Project  string    `json:"project,omitzero"`
	Time     time.Time `json:"time,omitzero"`
	// Caller is who the broker sees, "" when it cannot tell: Redis never says.
	Caller string `json:"caller,omitzero"`
	// PersonOnly: the broker itself lets nobody but the person write what is the
	// person's alone, such as the proof of a yes.
	PersonOnly bool `json:"person_only,omitzero"`
	// Agent is the external agent this connection is of, whatever its environment
	// says; "" for a process of this machine.
	Agent string `json:"agent,omitzero"`
}

// Read is one record of a Get; build it with Value, Fields, All, Tail,
// Entries, Members, Items, Span, Reader or Readers.
type Read struct {
	Key   Key      `json:"key,omitzero"`
	What  ReadKind `json:"what,omitzero"`
	Names []string `json:"names,omitzero"` // Fields' names, Entries' ids, Reader's name
}

// ReadKind is what a Read takes from its record.
type ReadKind int

const (
	ReadValue ReadKind = iota
	ReadFields
	ReadAll
	ReadTail
	ReadEntries
	ReadMembers
	ReadItems
	ReadSpan
	ReadReader
	ReadReaders
)

// Value reads a value record.
func Value(k Key) Read { return Read{Key: k, What: ReadValue} }

// Fields reads the named fields of a map record.
func Fields(k Key, names ...string) Read { return Read{Key: k, What: ReadFields, Names: names} }

// All reads every field of a map record, with its Rev.
func All(k Key) Read { return Read{Key: k, What: ReadAll} }

// Tail reads a journal's last entry, with the journal's Rev and what it says of
// the entries it holds and of those it lost.
func Tail(k Key) Read { return Read{Key: k, What: ReadTail} }

// Entries reads the entries of a journal that have these ids, those still there.
func Entries(k Key, ids ...string) Read { return Read{Key: k, What: ReadEntries, Names: ids} }

// Members reads every member of a set.
func Members(k Key) Read { return Read{Key: k, What: ReadMembers} }

// Items reads every item of a list, with its Rev.
func Items(k Key) Read { return Read{Key: k, What: ReadItems} }

// Span reads every entry of a journal.
func Span(k Key) Read { return Read{Key: k, What: ReadSpan} }

// Reader reads where a journal's named reader is, with a Rev for ReaderIs.
func Reader(k Key, name string) Read { return Read{Key: k, What: ReadReader, Names: []string{name}} }

// Readers reads where every reader of a journal is.
func Readers(k Key) Read { return Read{Key: k, What: ReadReaders} }

// Snapshot is what a Get read: Found in the order asked. Time is the broker's,
// at the instant of the read. For a caller who may only read, it can be a little
// after it, never before.
type Snapshot struct {
	Time  time.Time `json:"time,omitzero"`
	Found []Found   `json:"found,omitzero"`
}

// Found is one record as read. An absent record is a zero Found: a map with no
// field, a journal with no entry.
type Found struct {
	Exists bool              `json:"exists,omitzero"` // ReadValue: the record is there
	Value  string            `json:"value,omitzero"`  // ReadValue
	Fields map[string]string `json:"fields,omitzero"` // ReadFields (those present) and ReadAll
	Last   *Entry            `json:"last,omitzero"`   // ReadTail
	Rev    Rev               `json:"rev,omitzero"`    // ReadAll, ReadTail, ReadItems and ReadReader
	// Entries, by id (ReadEntries): an id with none was removed or never there.
	Entries map[string]Entry `json:"entries,omitzero"`
	Members map[string]bool  `json:"members,omitzero"` // ReadMembers: true for each
	Items   []string         `json:"items,omitzero"`   // ReadItems, the first pushed first
	// ReadTail: the last id given, its entry still there or not, and how many
	// entries were ever added; how many are there, the id of the oldest ("" for
	// none), and the highest id that RemoveEntry took out ("0-0" for none).
	LastID  string  `json:"lastId,omitzero"`
	Added   int64   `json:"added,omitzero"`
	Length  int64   `json:"length,omitzero"`
	FirstID string  `json:"firstId,omitzero"`
	Removed string  `json:"removed,omitzero"`
	Span    []Entry `json:"span,omitzero"` // ReadSpan, the oldest first
	// ReadReader: the last entry handed out ("0-0" when none was, "" for a reader
	// that is not there), and those not acknowledged yet, removed or not, the
	// oldest first.
	Cursor  string     `json:"cursor,omitzero"`
	Pending []string   `json:"pending,omitzero"`
	Readers []ReaderAt `json:"readers,omitzero"` // ReadReaders, by name
}

// ReaderAt is where one reader of a journal is.
type ReaderAt struct {
	Name    string `json:"name,omitzero"`
	Cursor  string `json:"cursor,omitzero"`  // as Found's
	Pending int64  `json:"pending,omitzero"` // how many entries it has not acknowledged
	Ahead   int64  `json:"ahead,omitzero"`   // how many are past its cursor, -1 when the engine cannot tell
}

// Rev is a record's state as its engine tells it apart, for Unchanged. It is
// opaque: compare it only through a guard.
type Rev string

// Record is one record as listed.
type Record struct {
	Key  Key  `json:"key,omitzero"`
	Type Type `json:"type,omitzero"`
}

// Entry is one journal entry.
type Entry struct {
	Journal Key               `json:"journal,omitzero"`
	ID      string            `json:"id,omitzero"` // "<ms>-<n>", growing within a journal
	Fields  map[string]string `json:"fields,omitzero"`
}

// From is a position in a journal: after the entry ID, or from its start when
// ID is "".
type From struct {
	Journal Key    `json:"journal,omitzero"`
	ID      string `json:"id,omitzero"`
}

// ReadRequest is a Read. Exactly one of After, Range and Newest is set.
type ReadRequest struct {
	After  []From        `json:"after,omitzero"`  // entries after each position
	Range  *Range        `json:"range,omitzero"`  // one journal's entries between two ids
	Newest Key           `json:"newest,omitzero"` // one journal's last Limit entries, oldest first
	Limit  int           `json:"limit,omitzero"`  // most entries, per journal; 0 is no limit
	Wait   time.Duration `json:"wait,omitzero"`   // with After, how long to wait when there is none; 0 does not wait
}

// Range is an inclusive span of a journal; "" is an open end.
type Range struct {
	Journal Key    `json:"journal,omitzero"`
	First   string `json:"first,omitzero"`
	Last    string `json:"last,omitzero"`
}

// TakeRequest asks for the next entry of a journal for a named reader: its
// oldest pending one, else the next it never had.
type TakeRequest struct {
	Journal  Key           `json:"journal,omitzero"`
	Reader   string        `json:"reader,omitzero"`   // whose cursor and pending entries
	Consumer string        `json:"consumer,omitzero"` // which process of it
	Lease    Guard         `json:"lease,omitzero"`    // checked, its Left too, as a pending entry is handed out again
	Wait     time.Duration `json:"wait,omitzero"`
}

// Taken is an entry handed to a reader. Entry.Fields is nil when the entry was
// removed from the journal while it was pending: its id is all that is left.
type Taken struct {
	Entry
	Attempt int64 `json:"attempt,omitzero"` // 1 the first time
	Again   bool  `json:"again,omitzero"`   // it was pending already
}

// AckRequest confirms ID for Reader; Change's guards and writes go with it, all
// or none. An ID not pending with Reader is ErrNotPending: a second Ack of one
// entry writes nothing more.
type AckRequest struct {
	Journal Key    `json:"journal,omitzero"`
	Reader  string `json:"reader,omitzero"`
	ID      string `json:"id,omitzero"`
	Change  Change `json:"change,omitzero"`
}

// Copy is a project's records at one instant. Data is the engine's own format:
// only the same engine reads it back.
type Copy struct {
	Time    time.Time `json:"time,omitzero"`
	Records []Copied  `json:"records,omitzero"`
}

// Copied is one record of a Copy.
type Copied struct {
	Record
	Expires bool   `json:"expires,omitzero"` // it had an expiry
	Data    []byte `json:"data,omitzero"`
}
