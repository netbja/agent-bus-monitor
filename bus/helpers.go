package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The code-intel relay's state per agent (code-intel §8): {p}:helpers, field
// <agent>, {state, backends:[{worktree, branch, head, server, pid,
// started, phase}], error, at}, written by the relay at each start, stop,
// phase change, refusal and exit; at is Redis TIME. busmon and doctor read
// it. It never touches {p}:agents: putSnapshot stays that hash's one writer.

// HelpersKey is the relays' states.
func HelpersKey(project string) string { return project + ":helpers" }

const helpersKey broker.Key = "helpers"

// The relay's states.
const (
	HelperOn      = "on"      // serving its tools
	HelperRefused = "refused" // serving no tool: Error says why (an unverified launch)
	HelperOff     = "off"     // exited with its client
)

// The relay's memory bound (code-intel §6): hard in a delegated cgroup
// mode, soft otherwise; "" when it has no backend pool.
const (
	HelperMemoryHard = "hard"
	HelperMemorySoft = "soft"
)

// Why the relay serves no tool, or its last backend did not start
// (code-intel §8's reasons); Error says it in full.
const (
	HelperReasonCap      = "cap"      // memory cap reached
	HelperReasonSoft     = "soft"     // soft bound not allowed (code_intel.soft_memory_ok)
	HelperReasonStart    = "start"    // the last start failed
	HelperReasonIdentity = "identity" // launch identity not verified
)

// Where a backend's server stands (dev-review §E1). An older relay's record
// says none: read it as ready.
const (
	HelperPhaseStarting = "starting" // its process runs, not initialized yet
	HelperPhaseIndexing = "indexing" // initialized, work it reports is open
	HelperPhaseReady    = "ready"    // initialized, no work open
)

// HelperErrorMax bounds a record's error, in runes.
const HelperErrorMax = 300

// HelperRecord is one agent's relay.
type HelperRecord struct {
	State    string          `json:"state"`
	Backends []HelperBackend `json:"backends"`
	Error    string          `json:"error,omitempty"`
	Memory   string          `json:"memory,omitempty"` // HelperMemoryHard or HelperMemorySoft
	Reason   string          `json:"reason,omitempty"` // a HelperReason*, with Error
	At       int64           `json:"at"`               // Redis TIME, Unix ms, at the write: last, the stamp rewrites it
}

// HelperBackend is one backend, from the start of its process.
type HelperBackend struct {
	Worktree string `json:"worktree"`
	Branch   string `json:"branch,omitempty"` // "" when detached
	Head     string `json:"head"`
	Server   string `json:"server"`
	PID      int    `json:"pid"`
	Started  int64  `json:"started"`         // Unix ms
	Phase    string `json:"phase,omitempty"` // a HelperPhase*, "" from an older relay
}

var (
	helperHeadRE   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	helperServerRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,31}$`)
)

func helperText(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsFunc(s, unicode.IsControl)
}

// Valid refuses what the relay must not write, and what a reader must not
// take as a healthy relay (busmon shows such a record as unreadable).
func (r HelperRecord) Valid() error { return r.valid() }

// valid refuses what the relay must not write.
func (r HelperRecord) valid() error {
	if r.State != HelperOn && r.State != HelperRefused && r.State != HelperOff {
		return fmt.Errorf("helpers: state %q, want on, refused or off", r.State)
	}
	switch r.Memory {
	case "", HelperMemoryHard, HelperMemorySoft:
	default:
		return fmt.Errorf("helpers: memory %q, want hard or soft", r.Memory)
	}
	switch r.Reason {
	case "":
	case HelperReasonCap, HelperReasonSoft, HelperReasonStart, HelperReasonIdentity:
		if r.Error == "" {
			return fmt.Errorf("helpers: reason %q with no error", r.Reason)
		}
	default:
		return fmt.Errorf("helpers: reason %q, want cap, soft, start or identity", r.Reason)
	}
	if !helperText(r.Error, HelperErrorMax) {
		return fmt.Errorf("helpers: an error of at most %d runes, one line", HelperErrorMax)
	}
	for _, be := range r.Backends {
		if err := be.Valid(); err != nil {
			return err
		}
	}
	return nil
}

// Valid refuses a backend the record must not hold.
func (be HelperBackend) Valid() error {
	switch {
	case !filepath.IsAbs(be.Worktree) || !helperText(be.Worktree, 4096):
		return fmt.Errorf("helpers: worktree %q is not an absolute path", be.Worktree)
	case !helperText(be.Branch, 255):
		return errors.New("helpers: a branch of one line")
	case !helperHeadRE.MatchString(be.Head):
		return fmt.Errorf("helpers: head %q is not a commit id", be.Head)
	case !helperServerRE.MatchString(be.Server):
		return fmt.Errorf("helpers: server %q is not a name", be.Server)
	case be.PID <= 0 || be.Started <= 0:
		return errors.New("helpers: a backend's pid and start")
	}
	switch be.Phase {
	case "", HelperPhaseStarting, HelperPhaseIndexing, HelperPhaseReady:
		return nil
	}
	return fmt.Errorf("helpers: phase %q, want starting, indexing or ready", be.Phase)
}

// WriteHelper records agent's relay; rec.At is replaced by the server's time.
func (b *Bus) WriteHelper(ctx context.Context, agent string, rec HelperRecord) error {
	if !ValidName(agent) {
		return fmt.Errorf("helpers: invalid agent %q", agent)
	}
	if err := rec.valid(); err != nil {
		return err
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return relayRecord(ctx, b, "helpers", "record", rec)
	}
	if rec.Backends == nil {
		rec.Backends = []HelperBackend{}
	}
	v, err := stamped(rec)
	if err != nil {
		return err
	}
	_, err = b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Put(helpersKey, broker.T(agent), v.JSON())}})
	return err
}

// Helpers reads every agent's relay; a field that does not decode is left
// out.
func (b *Bus) Helpers(ctx context.Context) (map[string]HelperRecord, error) {
	all, err := b.fields(ctx, helpersKey)
	if err != nil {
		return nil, err
	}
	out := map[string]HelperRecord{}
	for agent, raw := range all {
		var r HelperRecord
		if ValidName(agent) && json.Unmarshal([]byte(raw), &r) == nil {
			out[agent] = r
		}
	}
	return out, nil
}
