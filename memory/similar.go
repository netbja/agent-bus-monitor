package memory

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Similar is an existing note whose title shares words with a new one.
type Similar struct{ Path, Title string }

// stopWords do not count as shared: they say nothing about a note's subject.
var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "what": true, "that": true, "this": true,
	"are": true, "every": true, "only": true, "into": true, "its": true, "from": true, "not": true,
	"nothing": true, "else": true, "when": true, "than": true, "then": true, "one": true, "all": true,
	"but": true, "has": true, "have": true, "was": true, "were": true, "who": true, "how": true,
	"why": true, "own": true, "out": true, "any": true, "can": true, "may": true, "must": true,
	"never": true, "before": true, "after": true, "until": true, "still": true, "does": true,
}

// titleWords are a title's significant words: lower case, split on what is
// not a letter or a digit, shorter than three letters, numbers and stop
// words dropped, a final s dropped from a word of more than three letters.
func titleWords(title string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) < 3 || stopWords[w] || strings.IndexFunc(w, unicode.IsLetter) < 0 {
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") {
			w = strings.TrimSuffix(w, "s")
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// alike: two shared words, or one when either title has only one.
func alike(a, b []string) bool {
	shared := 0
	for _, w := range a {
		if slices.Contains(b, w) {
			shared++
		}
	}
	return shared >= 2 || (shared == 1 && (len(a) == 1 || len(b) == 1))
}

// SimilarNotes are the notes under docs/memory (decisions, lessons, open
// questions, journal) whose title, their first "# " heading, else their file
// name without its date, shares words with title (the person's brief §6,
// mem new's duplicate check). No index: every note is read. unread names
// the notes that could not be read: their likeness is unknown, never "not
// alike".
func SimilarNotes(root, title string) (similar []Similar, unread []string) {
	want := titleWords(title) // none: nothing is alike, but an unreadable note is still named
	memDir := filepath.Join(root, "docs", "memory")
	err := filepath.WalkDir(memDir, func(p string, d fs.DirEntry, err error) error {
		rel := "docs/memory/" + filepath.ToSlash(strings.TrimPrefix(p, memDir+string(filepath.Separator)))
		if err != nil {
			if p != memDir {
				unread = append(unread, rel)
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") || !noteDirs[filepath.Base(filepath.Dir(p))] {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			unread = append(unread, rel)
			return nil
		}
		t := noteTitle(string(b), d.Name())
		if alike(want, titleWords(t)) {
			similar = append(similar, Similar{Path: rel, Title: t})
		}
		return nil
	})
	if err != nil {
		unread = append(unread, "docs/memory")
	}
	return similar, unread
}

// noteTitle is a note's first "# " heading, else its file name without the
// date and the extension.
func noteTitle(body, name string) string {
	for _, l := range strings.Split(body, "\n") {
		if t, ok := strings.CutPrefix(l, "# "); ok && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	name = strings.TrimSuffix(name, ".md")
	if len(name) > 11 && name[4] == '-' && name[7] == '-' && name[10] == '-' {
		name = name[11:]
	}
	return strings.ReplaceAll(name, "-", " ")
}
