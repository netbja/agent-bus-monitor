// Package wire is what the native broker and its clients say to each other over
// the socket: one JSON object a line, a request then its answer. The operations
// are broker's, their Go types written as JSON, durations in nanoseconds.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// MaxRequest is the longest request line. An answer has no limit: the broker has
// it in memory already, and a client trusts its broker.
const MaxRequest = 16 << 20

// Op names a request.
type Op string

const (
	OpHello  Op = "hello" // first on a connection, which it binds to one project
	OpGet    Op = "get"
	OpList   Op = "list"
	OpRead   Op = "read"
	OpApply  Op = "apply"
	OpTake   Op = "take"
	OpAck    Op = "ack"
	OpExport Op = "export"
	OpSave   Op = "save" // the project's whole file: answers with a Part each, then one with Saved

	// On a connection whose hello named no project: the projects themselves.
	OpProjects Op = "projects"
	OpCreate   Op = "create"
	OpDelete   Op = "delete"
	OpPart     Op = "part"    // the next bytes of the file that restore will take
	OpRestore  Op = "restore" // with the parts sent before it on this connection
	OpInspect  Op = "inspect"
	OpWatch    Op = "watch"

	// On the same connection: the agents that agentbus did not start, which the
	// person lets in (broker/external).
	OpExternals Op = "externals"
)

// MaxPart is the most bytes in one part of a file.
const MaxPart = 1 << 20

// Request is one line to the broker. Only the member of its Op counts.
type Request struct {
	Op    Op                  `json:"op"`
	Hello *Greeting           `json:"hello,omitempty"`
	Get   []broker.Read       `json:"get,omitempty"`
	List  string              `json:"list,omitempty"`
	Read  *broker.ReadRequest `json:"read,omitempty"`
	Apply *broker.Change      `json:"apply,omitempty"`
	Take  *broker.TakeRequest `json:"take,omitempty"`
	Ack   *broker.AckRequest  `json:"ack,omitempty"`

	Create  *Create  `json:"create,omitempty"`
	Delete  *Delete  `json:"delete,omitempty"`
	Part    []byte   `json:"part,omitempty"`
	Restore *Restore `json:"restore,omitempty"`
	Inspect string   `json:"inspect,omitempty"`
	Watch   *Watch   `json:"watch,omitempty"`

	Externals *ExternalsChange `json:"externals,omitempty"`
}

// ExternalsChange lets an agent in, or no longer; with neither, it changes nothing.
type ExternalsChange struct {
	Allow *ExternalAgent `json:"allow,omitempty"` // its name, projects and right
	// Replace lets Allow take the place of one already let in, whose pass then ends.
	Replace bool   `json:"replace,omitempty"`
	Remove  string `json:"remove,omitempty"` // a name
}

// ExternalAgent is one the person lets in.
type ExternalAgent struct {
	Name     string    `json:"name"`
	Projects []string  `json:"projects"`
	Right    string    `json:"right"`
	Added    time.Time `json:"added,omitzero"`
	Seen     time.Time `json:"seen,omitzero"`  // its last request since the broker started
	Open     int       `json:"open,omitempty"` // its connections now
}

// Externals are those let in, and where they connect.
type Externals struct {
	Agents  []ExternalAgent `json:"agents,omitempty"`
	Address string          `json:"address,omitempty"` // "" while nobody is let in
	Trouble string          `json:"trouble,omitempty"` // why none of them can connect
	Pass    json.RawMessage `json:"pass,omitempty"`    // after an Allow: the file of that agent, kept nowhere else
}

// Writes are the writes that the request asks for, whatever carries them.
func (r Request) Writes() (out []broker.Write) {
	if r.Apply != nil {
		out = append(out, r.Apply.Writes...)
	}
	if r.Ack != nil {
		out = append(out, r.Ack.Change.Writes...)
	}
	if r.Create != nil {
		out = append(out, r.Create.First...)
	}
	return out
}

// Create makes a project that is not there, with First already in it.
type Create struct {
	Project string         `json:"project"`
	First   []broker.Write `json:"first,omitempty"`
}

// Delete deletes a project; with Empty, only one that has no record left.
type Delete struct {
	Project string `json:"project"`
	Empty   bool   `json:"empty,omitempty"`
}

// Restore puts the file received in the place of the project's.
type Restore struct {
	Project string `json:"project"`
	Bytes   int64  `json:"bytes"`             // of the file, so that none of it is missing
	Replace bool   `json:"replace,omitempty"` // a project that is there; else it is refused
}

// Watch asks which projects changed after Since, a Changes' Until, waiting for
// one if none did.
type Watch struct {
	Since int64         `json:"since,omitempty"`
	Wait  time.Duration `json:"wait,omitempty"`
}

// Changes are the projects changed, created and deleted ones among them. A Since
// of 0, or from before the broker started, has every project in it.
type Changes struct {
	Projects []string `json:"projects,omitempty"`
	Until    int64    `json:"until"`
}

// Project is one project's file. Kept is what a restore replaced, still there.
type Project struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Kept  int64  `json:"kept,omitempty"`
}

// Inspected is what the whole of a project's file says.
type Inspected struct {
	Bytes   int64   `json:"bytes"`
	Kept    int64   `json:"kept,omitempty"`
	Damage  string  `json:"damage,omitempty"`  // "" for none
	Largest []Sized `json:"largest,omitempty"` // the largest records, the first the largest
}

// Sized is a record and the bytes of its text.
type Sized struct {
	Key   broker.Key `json:"key"`
	Bytes int64      `json:"bytes"`
}

// Saved ends a save: the bytes sent.
type Saved struct {
	Bytes int64 `json:"bytes"`
}

// Greeting is who calls, and for which project.
type Greeting struct {
	Protocol int    `json:"protocol"`
	Project  string `json:"project"`
	Build    string `json:"build"`
}

// Socket is where the broker of the directory dir listens.
func Socket(dir string) string { return filepath.Join(dir, "broker.sock") }

// ClosingLine is the whole line of an Answer that is Closing.
const ClosingLine = `{"closing":true}` + "\n"

// Answer is one line from the broker: Error, or the member of the request's Op.
type Answer struct {
	// Closing, alone, is the last line of a broker that stops: it read no request
	// after those it answered, so none of them was done.
	Closing  bool             `json:"closing,omitzero"`
	Error    *Error           `json:"error,omitempty"`
	Hello    *broker.Hello    `json:"hello,omitempty"`
	Build    string           `json:"build,omitempty"` // the broker's, with Hello
	Snapshot *broker.Snapshot `json:"snapshot,omitempty"`
	Records  []broker.Record  `json:"records,omitempty"`
	Entries  []broker.Entry   `json:"entries,omitempty"`
	Applied  *broker.Applied  `json:"applied,omitempty"`
	Taken    *broker.Taken    `json:"taken,omitempty"`
	Copy     *broker.Copy     `json:"copy,omitempty"`

	Part      []byte     `json:"part,omitempty"`
	Saved     *Saved     `json:"saved,omitempty"`
	Projects  []Project  `json:"projects,omitempty"`
	Inspected *Inspected `json:"inspected,omitempty"`
	Changes   *Changes   `json:"changes,omitempty"`
	Externals *Externals `json:"externals,omitempty"`
}

// Error is a broker's error as it travels.
type Error struct {
	Kind  string `json:"kind"`
	Text  string `json:"text,omitempty"`
	Guard int    `json:"guard,omitempty"` // conflict: which guard failed first
}

const conflict = "conflict"

var kinds = map[string]error{
	"wrongtype": broker.ErrWrongType, "denied": broker.ErrDenied, "invalid": broker.ErrInvalid, "notnumber": broker.ErrNotNumber,
	"notpending": broker.ErrNotPending, "noproject": broker.ErrNoProject, "failed": broker.ErrFailed, "unknown": broker.ErrUnknown,
}

// ErrorOf is err for the wire. One that is not of the broker package is "failed".
func ErrorOf(err error) *Error {
	var c *broker.Conflict
	if errors.As(err, &c) {
		return &Error{Kind: conflict, Guard: c.Guard}
	}
	for name, kind := range kinds {
		if errors.Is(err, kind) {
			return &Error{Kind: name, Text: err.Error()}
		}
	}
	return &Error{Kind: "failed", Text: err.Error()}
}

// Err is the broker's error again. A kind this build does not know is ErrFailed.
func (e *Error) Err() error {
	if e == nil {
		return nil
	}
	if e.Kind == conflict {
		return &broker.Conflict{Guard: e.Guard}
	}
	kind := kinds[e.Kind]
	if kind == nil {
		kind = broker.ErrFailed
	}
	text := e.Text
	if text == "" {
		text = kind.Error()
	}
	return &broker.Error{Kind: kind, Text: text}
}

// Line is r's line, or why no broker would take it. JSON would replace a byte
// that is not UTF-8, so such a text is refused here.
func (r Request) Line() ([]byte, error) {
	if !valid(reflect.ValueOf(r)) {
		return nil, &broker.Error{Kind: broker.ErrInvalid, Text: "broker: a text is not UTF-8"}
	}
	line, err := json.Marshal(r)
	if err != nil {
		return nil, &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + err.Error()}
	}
	if len(line) >= MaxRequest {
		return nil, TooLong(MaxRequest)
	}
	return append(line, '\n'), nil
}

// TooLong is the refusal of a request past MaxRequest.
func TooLong(most int) error {
	return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: a request is over %d MiB", most>>20)}
}

// Parse reads a request's line. A member this build does not know is an error: a
// guard ignored would be a write unguarded.
func Parse(line []byte) (Request, error) {
	var r Request
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return Request{}, &broker.Error{Kind: broker.ErrInvalid, Text: "broker: not a request this broker knows: " + err.Error()}
	}
	if _, err := d.Token(); err != io.EOF {
		return Request{}, &broker.Error{Kind: broker.ErrInvalid, Text: "broker: more than one request on a line"}
	}
	return r, nil
}

var timeType = reflect.TypeFor[time.Time]()

// valid is whether every string under v is UTF-8.
func valid(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Pointer:
		return v.IsNil() || valid(v.Elem())
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 { // bytes travel in base64
			return true
		}
		for i := range v.Len() {
			if !valid(v.Index(i)) {
				return false
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type() != timeType && !valid(v.Field(i)) {
				return false
			}
		}
	}
	return true
}
