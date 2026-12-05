package sound

import (
	"embed"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The embedded sounds (busmon-sounds): WAV files under sounds/, each named
// in sounds/CREDITS with its original, its author and its own licence (six
// Kenney CC0, four of the freedesktop sound theme under GPL or CC-BY-SA, the
// person's choice: the repository's MIT does not relicense them). A file's name is its
// family (request, alert, soft, done) followed by an optional number:
// request, request2, request3...
//
//go:embed sounds/*.wav sounds/CREDITS
var embedded embed.FS

// Builtins are the embedded sounds a sound.file.<event> setting may name,
// sorted: what busmon's settings offer to pick from.
func Builtins() []string {
	entries, _ := embedded.ReadDir("sounds")
	var out []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".wav"); ok {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// Data is the embedded sound name's WAV bytes, nil when there is none.
func Data(name string) []byte {
	if !slices.Contains(Builtins(), name) {
		return nil
	}
	b, err := embedded.ReadFile(path.Join("sounds", name+".wav"))
	if err != nil {
		return nil
	}
	return b
}

// Credits is sounds/CREDITS: each embedded file's source and licence.
func Credits() string {
	b, _ := embedded.ReadFile("sounds/CREDITS")
	return string(b)
}

// defaultIn is the sound event plays by default among builtins: its
// family's unnumbered file, else that family's lowest numbered one, else ""
// (none: the event is silent until the person picks one).
func defaultIn(builtins []string, event string) string {
	fam := Family(event)
	if fam == "" {
		return ""
	}
	best, bestN := "", 0
	for _, b := range builtins {
		if b == fam {
			return b
		}
		rest, ok := strings.CutPrefix(b, fam)
		if n, err := strconv.Atoi(rest); ok && err == nil && n > 0 && (best == "" || n < bestN) {
			best, bestN = b, n
		}
	}
	return best
}
