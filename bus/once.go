package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Entries written once per episode (v0.15 §3.3): the entry and its mark in
// {p}:quota go together in one change, so a pass that crashes between two
// recipients resends only the missing ones, and a flapping release sends
// nothing more.

// once is an entry of one episode: written unless quota's mark holds episode.
type once struct {
	token         string // the dispatcher's lease
	unfenced      bool   // asks for no lease: an entry no dispatcher sends
	mark, episode string
	recipient     string   // refused while it is being swapped, for the swap sends it; "" is nobody
	also          []string // more marks set to episode with the entry
	at            bool     // <mark>:at takes the entry's id
}

// entryOnce writes o's entry to journal and its marks: the entry's id, "" when
// the episode has it already. A swap is told even then: the caller's release is
// not complete.
func (b *Bus) entryOnce(ctx context.Context, o once, journal broker.Key, entry ...broker.Pair) (id string, err error) {
	if o.mark == "" || o.episode == "" {
		return "", fmt.Errorf("entry once: mark and episode required")
	}
	reads, guards := []broker.Read{broker.Fields(quotaKey, o.mark)}, []broker.Guard(nil)
	if !o.unfenced {
		reads, guards = append(reads, broker.Value(dispatchKey)), append(guards, broker.ValueIs(dispatchKey, o.token))
	}
	if o.recipient != "" {
		reads, guards = append(reads, broker.Value(swapKey(o.recipient))), append(guards, broker.Absent(swapKey(o.recipient)))
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		marks, more := got.Found[0].Fields, got.Found[1:]
		if !o.unfenced {
			if !leaseIs(more[0], o.token) {
				return ErrNotHolder
			}
			more = more[1:]
		}
		if o.recipient != "" && more[0].Exists {
			return ErrSwapInProgress
		}
		if marks[o.mark] == o.episode {
			return nil
		}
		writes := []broker.Write{broker.Append(journal, broker.AppendOptions{Keep: broker.KeepActivity}, entry...)}
		for _, m := range append([]string{o.mark}, o.also...) {
			writes = append(writes, broker.Put(quotaKey, broker.T(m), broker.T(o.episode)))
		}
		if o.at {
			writes = append(writes, broker.Put(quotaKey, broker.T(o.mark+MarkAtSuffix), broker.Ref(0)))
		}
		done, err := b.k.Apply(ctx, broker.Change{Guards: append(guards[:len(guards):len(guards)], broker.FieldWas(quotaKey, o.mark, marks)), Writes: writes})
		if err == nil {
			id = done.Results[0]
		}
		return err
	})
	return id, err
}

// FencedCmdOnce writes a dispatch cmd (empty ref) unless {p}:quota's mark
// already holds episode, and sets the mark in the same change. noWake writes
// wake=no. It reports whether it wrote.
func (b *Bus) FencedCmdOnce(ctx context.Context, token, mark, episode, from, target, typ, command string, noWake bool) (bool, error) {
	return b.FencedCmdOnceMarks(ctx, token, mark, episode, nil, from, target, typ, command, noWake)
}

// onceCmdFields checks a once cmd and builds its entry.
func onceCmdFields(mark, episode, from, target, typ, command string, noWake bool) ([]broker.Pair, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return nil, err
	}
	if !ValidName(target) {
		return nil, fmt.Errorf("invalid target %q", target)
	}
	if !validCmdTypes[typ] {
		return nil, fmt.Errorf("invalid cmd type %q", typ)
	}
	// The episode travels with the entry, so a swap can tell this episode's
	// resume from an older one still in the queue.
	entry := append(cmdOf(from, target, typ, command), broker.F("episode", mark+"="+episode))
	if noWake {
		entry = append(entry, broker.F("wake", "no"))
	}
	return entry, nil
}

// cmdOf is a whole cmd entry of no ref.
func cmdOf(from, target, typ, command string) []broker.Pair {
	return cmdAbout("", from, target, typ, command)
}

// cmdAbout is a whole cmd entry about ref.
func cmdAbout(ref, from, target, typ, command string) []broker.Pair {
	return []broker.Pair{broker.F("from", from), broker.F("target", target), broker.F("type", typ), broker.F("ref", ref),
		broker.F("command", command), broker.F("text_complete", "yes")}
}

// FencedCmdOnceMarks is FencedCmdOnce that also sets extra marks to episode
// when it writes (auto-reload: the agents an update's directive already
// covers get no later hint). Nothing is marked when nothing is written.
func (b *Bus) FencedCmdOnceMarks(ctx context.Context, token, mark, episode string, extra []string, from, target, typ, command string, noWake bool) (bool, error) {
	entry, err := onceCmdFields(mark, episode, from, target, typ, command, noWake)
	if err != nil {
		return false, err
	}
	id, err := b.entryOnce(ctx, once{token: token, mark: mark, episode: episode, recipient: target, also: extra}, cmdKey, entry...)
	return id != "", err
}

// FencedCmdOnceAt is FencedCmdOnce that keeps the wake's time with its mark
// (master-idle §5): when it writes, the field <mark>:at of {p}:quota is set
// to the entry's id (Redis time), in the same change, and the id is
// returned; "" when nothing was written. The stream entry itself is never
// the source of that time: the cmd stream is capped and busmon --reset trims
// it, {p}:quota is neither.
func (b *Bus) FencedCmdOnceAt(ctx context.Context, token, mark, episode, from, target, typ, command string, noWake bool) (string, error) {
	entry, err := onceCmdFields(mark, episode, from, target, typ, command, noWake)
	if err != nil {
		return "", err
	}
	return b.entryOnce(ctx, once{token: token, mark: mark, episode: episode, recipient: target, at: true}, cmdKey, entry...)
}

// MarkAtSuffix names the {p}:quota field FencedCmdOnceAt keeps beside its
// mark: a hash field, not a key.
const MarkAtSuffix = ":at"

// MarkAt reads a <mark>:at field's id as Unix ms; 0 when absent or unreadable.
func MarkAt(marks map[string]string, mark string) int64 {
	ms, _ := splitID(marks[mark+MarkAtSuffix])
	return ms
}

// NotifyMarkField is a person notice's field naming the once-mark of the
// check that wrote it (no-silent-wait S4): the notifier filters by writer,
// not by the text's opening words. Additive; older entries lack it.
const NotifyMarkField = "mark"

// FencedNotifyOnceForPerson is FencedNotifyOnce with for=person, as fenced;
// the entry carries its mark (NotifyMarkField).
func (b *Bus) FencedNotifyOnceForPerson(ctx context.Context, token, mark, episode, from, message string) (bool, error) {
	return b.notifyOnce(ctx, token, mark, episode, from, message, broker.F("for", ForPerson), broker.F(NotifyMarkField, mark))
}

// FencedNotifyOnce is FencedCmdOnce for the notify stream.
func (b *Bus) FencedNotifyOnce(ctx context.Context, token, mark, episode, from, message string) (bool, error) {
	return b.notifyOnce(ctx, token, mark, episode, from, message)
}

func (b *Bus) notifyOnce(ctx context.Context, token, mark, episode, from, message string, more ...broker.Pair) (bool, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return false, err
	}
	id, err := b.entryOnce(ctx, once{token: token, mark: mark, episode: episode}, notifyKey,
		append([]broker.Pair{broker.F("from", from), broker.F("message", message)}, more...)...)
	return id != "", err
}
