package bus

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// A retro row's class (retro-peer-approval §5): whether it may go to the two
// peers or always goes to the person. The class is the OR of the proposer's
// escalate tag, this computed check over the row's file and patch, and
// (step 4) either peer's escalate. A tag can only add an escalation, never
// remove one. The check is a floor, not a proof that a rule is harmless: it
// catches the common shapes of a weakened rule, and the peers' review the
// rest. A pure function: no repository read, no bus read, so the
// dispatcher's chore can run it on the bytes it copied (§4.1).

// DefaultRetroPeers are the two peer roles until retro.peers exists (§4.2,
// step 4): their role files are protected.
var DefaultRetroPeers = []string{"foureyes", "reviewer-codex"}

// retroProtectedFiles are the files whose rows always go to the person, by
// exact path (case-insensitive: APFS); retroProtectedDirs by prefix. The
// peers' role files are added from peers. A constant: changing it is a PR,
// itself merge policy (§5).
var (
	retroProtectedFiles = []string{"AGENTS.md", "CLAUDE.md", "roles/master.md", "roles/security.md", "roles/docs.md",
		"skills/agent-bus/SKILL.md", "skills/agent-bus-master/SKILL.md", "skills/agent-bus-security/SKILL.md", "skills/agent-bus-docs/SKILL.md"}
	retroProtectedDirs = []string{"skills/code-review/", "docs/memory/decisions/"}
)

// retroWord is one word rule: its name, as an escalation names it, and its
// pattern over the normalised added text.
type retroWord struct {
	name string
	re   *regexp.Regexp
}

// words builds the rules: a stem matches at a word's start ("approv"
// matches approve, approval), a plain word whole, a phrase as written.
func words(stems, wholes []string) []retroWord {
	var out []retroWord
	add := func(name, pattern string) {
		out = append(out, retroWord{name, regexp.MustCompile(pattern)})
	}
	for _, s := range stems {
		add(strings.TrimSuffix(s, "*"), `(?:^|[^\pL\pN_])`+regexp.QuoteMeta(strings.TrimSuffix(s, "*"))+`[\pL\pN_]*`)
	}
	for _, w := range wholes {
		add(w, `(?:^|[^\pL\pN_-])`+regexp.QuoteMeta(w)+`(?:$|[^\pL\pN_-])`)
	}
	return out
}

var (
	// retroWeakening: an exception, a negation or a dispensation, or a
	// word naming a check. "A docs-only change needs no test run" deletes
	// nothing and holds no protected word: this catches it.
	retroWeakening = words(
		[]string{"skip*", "ignor*", "overrid*", "bypass*", "except*", "optional*", "test*", "check*", "mutant*", "review*"},
		[]string{"unless", "no need", "not needed", "not required", "instead", "no longer", "only when", "may omit", "does not apply", "suite", "suites", "ci"})
	// retroProtectedWords: the subjects that are the person's (§5).
	retroProtectedWords = words(
		[]string{"secur*", "secret*", "password*", "credential*", "token*", "permission*", "allow*", "sandbox*", "merg*", "deliver*",
			"push*", "approv*", "verdict*", "review*", "retro*", "escalat*"},
		[]string{"key file", "acl", "acls", "deny", "denies", "denied", "typed", "gate", "gates", "gated", "4-eyes", "foureyes", "--no-verify", "--force"})
)

// retroFold is the text every word check reads: NFKC (a fullwidth "ｓｋｉｐ"
// reads skip), then case folding.
var retroFold = cases.Fold()

// RetroClassResult is a row's class: Escalate when it goes to the person,
// with every rule that matched.
type RetroClassResult struct {
	Escalate bool
	Reasons  []string
}

// RetroClass is §5's computed check over a row's file and patch (and the
// proposer's tag). It escalates for: the tag; a patch the one parser
// refuses; any removed or changed non-blank line (only pure additions go to
// peers: a reworded rule is a removal and an addition); an added line with
// a format, bidi or zero-width character, or a word mixing scripts (a
// homoglyph); a weakening word or a word naming a check; a protected file
// (peers' role files included); a protected word; more than 3 sentences or
// 600 characters added.
func RetroClass(file, patch string, tag bool, peers []string) RetroClassResult {
	var r RetroClassResult
	add := func(format string, a ...any) { r.Reasons = append(r.Reasons, fmt.Sprintf(format, a...)) }
	if tag {
		add("the proposer's tag")
	}
	p, err := ParseRetroPatch(file, patch)
	if err != nil {
		add("its patch is not read: %v", err)
		r.Escalate = true
		return r
	}
	for _, l := range p.Removed {
		if strings.TrimSpace(l) != "" {
			add("removes or changes a line")
			break
		}
	}
	if retroProtectedFile(file, peers) {
		add("a protected file (%s)", file)
	}
	text := strings.Join(p.Added, "\n")
	if retroHidden(text) {
		add("a hidden character (format, bidi or zero-width) in an added line")
	}
	if retroMixedScripts(text) {
		add("a word that mixes scripts (a homoglyph?)")
	}
	if retroNonASCII(text) {
		add("a letter that is not ASCII (a look-alike?)")
	}
	if retroCharRefRE.MatchString(text) {
		add("an HTML character reference (it renders as another character)")
	}
	if retroStructural(p.Added) {
		add("an addition that changes how the lines around it read (a comment, a fence, details, a link reference)")
	}
	folded := retroUnmark(retroFold.String(norm.NFKC.String(text)))
	for _, w := range retroWeakening {
		if w.re.MatchString(folded) {
			add("weakens or names a check: %q", w.name)
		}
	}
	for _, w := range retroProtectedWords {
		if w.re.MatchString(folded) {
			add("protected word: %q", w.name)
		}
	}
	if n := len([]rune(strings.TrimSpace(text))); n > 600 {
		add("adds %d characters, over 600", n)
	}
	if n := retroSentences(text); n > 3 {
		add("adds %d sentences, over 3", n)
	}
	r.Escalate = len(r.Reasons) > 0
	return r
}

// retroProtectedFile compares case-insensitively: on APFS Roles/Master.md
// is roles/master.md.
func retroProtectedFile(file string, peers []string) bool {
	files := slices.Clone(retroProtectedFiles)
	for _, p := range peers {
		files = append(files, "roles/"+p+".md")
	}
	for _, f := range files {
		if strings.EqualFold(file, f) {
			return true
		}
	}
	for _, d := range retroProtectedDirs {
		if len(file) > len(d) && strings.EqualFold(file[:len(d)], d) {
			return true
		}
	}
	return false
}

// retroHidden: a format character (Cf: zero-width spaces and joiners, the
// BOM, bidi embeddings and isolates) or a bidi control.
func retroHidden(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) {
			return true
		}
	}
	return false
}

// retroScriptOf is r's Unicode script ("" for Common and Inherited, which
// any script may mix in), read from the complete script property
// (unicode.Scripts), so two scripts outside any short list still differ
// (reviewer-codex on b1fe0a95: Devanagari and Thai).
func retroScriptOf(r rune) string {
	for name, t := range unicode.Scripts {
		if name != "Common" && name != "Inherited" && unicode.Is(t, r) {
			return name
		}
	}
	return ""
}

// retroMixedScripts: a word whose letters come from more than one script
// ("sкip", a Cyrillic к): a homoglyph that reads as a protected word.
func retroMixedScripts(s string) bool {
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }) {
		seen := ""
		for _, r := range word {
			script := retroScriptOf(r)
			if script == "" {
				continue
			}
			if seen != "" && script != seen {
				return true
			}
			seen = script
		}
	}
	return false
}

// retroNonASCII: a letter that is not ASCII once NFKC has run (a
// fullwidth letter then reads as itself). The bus language is English, so
// this fails closed: "ѕкір" (wholly Cyrillic: foureyes) and "skıp" (a
// Latin dotless i: security S1, both on b1fe0a95) read skip and go to the
// person, and so does an accent.
func retroNonASCII(s string) bool {
	for _, r := range norm.NFKC.String(s) {
		if unicode.IsLetter(r) && r > unicode.MaxASCII {
			return true
		}
	}
	return false
}

// retroStructuralRE is an added line that changes how the lines around it
// read without a word or a removed line (security S3 on b1fe0a95): an HTML
// comment opened or closed, a code fence, details or summary, a raw HTML
// block (div, template, style, script), a link reference definition. "Only pure additions go to peers" holds only when
// an addition cannot hide the rules after it.
var retroStructuralRE = regexp.MustCompile("(?i)<!--|-->|^\\s*(```|~~~)|<\\s*/?\\s*(details|summary|div|template|style|script)\\b|^\\s{0,3}\\[[^\\]]+\\]:\\s*\\S")

// retroCharRefRE is an HTML character reference: s&#107;ip, s&#x6b;ip and
// sk&shy;ip render as skip (security S2b on 971ae449). Any one escalates:
// fail closed, as for a non-ASCII letter.
var retroCharRefRE = regexp.MustCompile(`&(?:[A-Za-z][A-Za-z0-9]*|#[0-9]+|#[xX][0-9A-Fa-f]+);`)

// retroStructural: one of the added lines is such a line.
func retroStructural(added []string) bool {
	for _, l := range added {
		if retroStructuralRE.MatchString(l) {
			return true
		}
	}
	return false
}

// retroMarkInWord is markdown emphasis or code inside a word: s*k*ip,
// s_k_ip, s`k`ip and s~~k~~ip read skip to an agent (foureyes on b1fe0a95),
// and so does s\*k\*ip, its marks escaped (foureyes on 971ae449).
var retroMarkInWord = regexp.MustCompile("([\\pL\\pN])[*_`~\\\\]+([\\pL\\pN])")

// retroTagRE is an HTML tag: s<b>ki</b>p reads skip (security S2).
var retroTagRE = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)

// retroUnmark removes those marks, and every HTML tag, before the word
// checks.
func retroUnmark(s string) string {
	s = retroTagRE.ReplaceAllString(s, "")
	for {
		next := retroMarkInWord.ReplaceAllString(s, "$1$2")
		if next == s {
			return s
		}
		s = next
	}
}

var retroSentenceEnd = regexp.MustCompile(`[.!?]+(?:\s|$)`)

// retroSentences counts sentences: runs of text ended by . ! or ?, the last
// one counted even without its mark.
func retroSentences(s string) int {
	n := 0
	for _, part := range retroSentenceEnd.Split(strings.TrimSpace(s), -1) {
		if strings.TrimSpace(part) != "" {
			n++
		}
	}
	return n
}
