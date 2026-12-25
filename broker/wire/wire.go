// Package wire is what the native broker and its clients say to each other over
// the socket: one JSON object a line, a request then its answer. The operations
// are broker's, their Go types written as JSON, durations in nanoseconds.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"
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
)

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
		return nil, TooLong()
	}
	return append(line, '\n'), nil
}

// TooLong is the refusal of a request past MaxRequest.
func TooLong() error {
	return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: a request is over 16 MiB"}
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
