// Package sound plays a distinct sound per busmon event (busmon-sounds,
// proposition-sons-evenements.md): the events, the choice between a native
// player, the terminal bell and silence, the player argv per platform, and a
// bounded asynchronous play through an injected runner. It never reads the
// environment or the config itself: busmon hands it the values.
package sound

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
)

// Events are config.SoundEvents: the notify events (one vocabulary) plus
// done (an agent back to idle after work) and merged (the merge queue pushed
// a PR), both off by default.
var Events = config.SoundEvents

// DefaultEvents are the events that sound unless the person says otherwise.
var DefaultEvents = []string{"decision", "prompt", "blocked", "stall", "fail", "for-you"}

var rank = map[string]int{
	"fail": 5, "stall": 5,
	"blocked":  4,
	"decision": 3, "prompt": 3,
	"for-you": 2,
	"done":    1, "merged": 1,
}

// family is the kind of sound each event plays (the spec's table).
var family = map[string]string{
	"decision": "request", "prompt": "request",
	"blocked": "alert", "stall": "alert", "fail": "alert",
	"for-you": "soft",
	"done":    "done", "merged": "done",
}

// Rank orders events for the one sound a poll may play: fail/stall >
// blocked > decision/prompt > for-you > done/merged; 0 for an unknown event.
func Rank(event string) int { return rank[event] }

// Pick is the event that sounds when several fire in one poll: the highest
// rank, the first given on a tie; "" when none is known.
func Pick(events []string) string {
	best := ""
	for _, e := range events {
		if Rank(e) > Rank(best) {
			best = e
		}
	}
	return best
}

// Family is the kind of sound event plays: request, alert, soft or done.
func Family(event string) string { return family[event] }

// DefaultFile is the builtin an event plays when sound.file.<event> is
// unset: its family's embedded file (defaultIn), "" when none is embedded.
func DefaultFile(event string) string { return defaultIn(Builtins(), event) }

// Mode is how busmon makes a sound.
type Mode int

const (
	Off Mode = iota
	Bell
	Player
)

func (m Mode) String() string {
	switch m {
	case Bell:
		return "bell"
	case Player:
		return "player"
	}
	return "off"
}

// ModeInput is what decides the mode: the sound.mode setting ("" unset),
// the legacy waiting.bell=false, the AGENT_BUS_SOUND value, whether busmon
// runs over SSH, and whether a player was found.
type ModeInput struct {
	Mode          string
	LegacyBellOff bool
	Env           string
	SSH           bool
	HavePlayer    bool
}

// ResolveMode: the env "off" beats the file; sound.mode off (or, unset, the
// legacy waiting.bell=false) is off; bell is bell; otherwise player, which
// falls back to the bell over SSH (a player would play on the remote host)
// or when no player is found.
func ResolveMode(in ModeInput) Mode {
	if strings.EqualFold(strings.TrimSpace(in.Env), "off") {
		return Off
	}
	switch strings.TrimSpace(in.Mode) {
	case "off":
		return Off
	case "bell":
		return Bell
	case "":
		if in.LegacyBellOff {
			return Off
		}
	}
	if in.SSH || !in.HavePlayer {
		return Bell
	}
	return Player
}

// PlayableExts are the formats a custom sound file may have.
var PlayableExts = []string{".wav", ".ogg", ".mp3"}

// FileKind is what a sound.file.<event> setting names.
type FileKind int

const (
	Builtin FileKind = iota
	None
	Path
)

// ResolveFile reads a sound.file.<event> value: a builtin name, "none", or
// the absolute path of a file CheckFile accepts. Any other value (empty, a
// relative path, a file gone or refused) is the event's default builtin, or
// none when its family has no embedded file.
func ResolveFile(event, val string) (FileKind, string) {
	v := strings.TrimSpace(val)
	if v == "none" {
		return None, ""
	}
	if slices.Contains(Builtins(), v) {
		return Builtin, v
	}
	if v != "" && CheckFile(v) == "" {
		return Path, v
	}
	if d := DefaultFile(event); d != "" {
		return Builtin, d
	}
	return None, "" // no sound of its family is embedded
}

// MaxFileSize bounds a sound file of the person's own: a notification sound
// is short, and the player is given nothing larger.
const MaxFileSize = 4 << 20

// CheckFile is why p cannot be played as a sound of the person's own, ""
// when it can (sound-settings-fix): the value comes from config.toml, so it
// is untrusted input to the player's argv. It must be an absolute, plain
// path (so it never reads as a player's option), with no control character,
// a playable extension, and lead through no symbolic link to a regular,
// readable, non-empty file of at most MaxFileSize. The player opens the path
// itself later: a file swapped in between needs write access to the
// person's own directories.
func CheckFile(p string) string {
	switch {
	case !filepath.IsAbs(p):
		return "want an absolute path, starting with /"
	case strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return "the path holds a control character"
	case filepath.Clean(p) != p:
		return "want a plain path: no ., .., doubled or trailing /"
	case !slices.Contains(PlayableExts, strings.ToLower(filepath.Ext(p))):
		return "want a .wav, .ogg or .mp3 file"
	}
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "no such file"
	case err != nil:
		return "the file cannot be read"
	case fi.Mode()&os.ModeSymlink != 0:
		return "a symbolic link: give the file's own path"
	case !fi.Mode().IsRegular():
		return "not a regular file"
	case fi.Size() == 0:
		return "the file is empty"
	case fi.Size() > MaxFileSize:
		return fmt.Sprintf("larger than %d MiB: a sound is short", MaxFileSize>>20)
	}
	if real, err := filepath.EvalSymlinks(p); err != nil || real != p {
		return "the path goes through a symbolic link: give the file's own path"
	}
	// Non-blocking: a FIFO swapped in after Lstat never hangs busmon.
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "the file cannot be read"
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(fi, opened) {
		return "the file changed while it was checked"
	}
	return ""
}

// Materialize writes an embedded sound to <cacheDir>/agentbus/sounds/<name>.wav
// once (rewritten only when its content changed) and returns that path.
func Materialize(cacheDir, name string, data []byte) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return "", errors.New("sound: bad name " + name)
	}
	dir := filepath.Join(cacheDir, "agentbus", "sounds")
	p := filepath.Join(dir, name+".wav")
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return p, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, name+".*.tmp")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return p, nil
}

// MinGap is the least time between two sounds.
const MinGap = 3 * time.Second

// Throttle lets a sound through at most once per MinGap; the zero value is
// ready. Not safe for concurrent use: busmon calls it from Update.
type Throttle struct{ last time.Time }

// Allow reports whether a sound may play at now, and if so records it.
func (t *Throttle) Allow(now time.Time) bool {
	if !t.last.IsZero() && now.Sub(t.last) < MinGap {
		return false
	}
	t.last = now
	return true
}
