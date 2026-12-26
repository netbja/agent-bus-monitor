package codeintel

import (
	"regexp"
	"testing"
)

// dev-review §E2: a language shows in busmon's badge once the relay can
// launch its server, so every server it launches and every pinned binary has
// its word, one of its own.
func TestEveryServerHasALanguage(t *testing.T) {
	pins, err := LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range DefaultServers {
		names[s.Name] = true
	}
	for _, b := range pins.Binaries {
		names[b.Name] = true
	}
	if len(names) == 0 {
		t.Fatal("no server")
	}
	word, seen := regexp.MustCompile(`^[a-z]{2,4}$`), map[string]string{}
	for n := range names {
		w := Languages[n]
		if !word.MatchString(w) {
			t.Errorf("%s has the word %q, want 2 to 4 letters", n, w)
		}
		if other, dup := seen[w]; dup {
			t.Errorf("%s and %s share the word %q", n, other, w)
		}
		seen[w] = n
	}
	for n := range Languages {
		if !names[n] {
			t.Errorf("%s has a word, and the relay cannot launch it", n)
		}
	}
}
