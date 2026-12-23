package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
)

// An agent's background work (progress-line §4): "2 checks running", in its
// own record, {p}:background:<agent>, which expires on the Redis clock. Not
// the status message (an agent's turn hooks rewrite that at every turn), not
// the {p}:agents snapshot, not the board.

// BackgroundKey is the agent's background record: a hash of text, since
// (Unix ms, Redis TIME) and by.
func BackgroundKey(project, agent string) string { return project + ":background:" + agent }

func backgroundKey(agent string) broker.Key { return broker.Key("background:" + agent) }

const (
	BackgroundTextMax    = 60
	BackgroundMaxFor     = 24 * time.Hour
	BackgroundDefaultFor = 30 * time.Minute
)

// Background is one agent's background work.
type Background struct {
	Text  string
	Since time.Time
	By    string
}

// SetBackground sets or replaces agent's background work for d (0 < d <=
// 24h); text is one line of at most BackgroundTextMax characters.
func (b *Bus) SetBackground(ctx context.Context, agent, text, by string, d time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return errors.New("empty background text: say what runs, or use --clear")
	case strings.ContainsFunc(text, unicode.IsControl):
		return errors.New("the background text is one line, with no control characters")
	case d < time.Millisecond: // PEXPIRE takes whole ms: 0 would expire it at once (reviewer-codex)
		return fmt.Errorf("--for %v: give how long it may run (at least 1ms)", d)
	case d > BackgroundMaxFor:
		return fmt.Errorf("--for %v: at most 24h", d)
	}
	if err := ValidateText(text, BackgroundTextMax); err != nil {
		return err
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return b.viaRelay(ctx, "background", map[string]string{"text": text, "for": d.String()})
	}
	k := backgroundKey(agent)
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{
		broker.Drop(k),
		broker.Put(k, broker.T("text"), broker.T(text)),
		broker.Put(k, broker.T("since"), broker.Now()),
		broker.Put(k, broker.T("by"), broker.T(by)),
		broker.Expire(k, d),
	}})
	return err
}

// ClearBackground removes agent's background work: it ended.
func (b *Bus) ClearBackground(ctx context.Context, agent string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return b.viaRelay(ctx, "background", map[string]string{"clear": "yes"})
	}
	return b.drop(ctx, backgroundKey(agent))
}

// Backgrounds reads the background work of each agent, in one round trip (an
// observer: one per agent); an agent with none, or whose record expired, is
// absent.
func (b *Bus) Backgrounds(ctx context.Context, agents []string) (map[string]Background, error) {
	var names []string
	var reads []broker.Read
	for _, a := range agents {
		if ValidName(a) {
			names, reads = append(names, a), append(reads, broker.All(backgroundKey(a)))
		}
	}
	out := map[string]Background{}
	if len(reads) == 0 {
		return out, nil
	}
	got, err := b.k.Get(ctx, reads...)
	if errors.Is(err, broker.ErrDenied) && len(reads) > 1 {
		// An observer may read one record at a time, not several at one instant,
		// which this does not need.
		got.Found, err = nil, nil
		for _, r := range reads {
			one, err := b.k.Get(ctx, r)
			if err != nil {
				return nil, err
			}
			got.Found = append(got.Found, one.Found...)
		}
	}
	if err != nil {
		return nil, err
	}
	for i, a := range names {
		h := got.Found[i].Fields
		if h["text"] == "" {
			continue
		}
		ms, _ := strconv.ParseInt(h["since"], 10, 64)
		out[a] = Background{Text: h["text"], Since: time.UnixMilli(ms), By: h["by"]}
	}
	return out, nil
}
