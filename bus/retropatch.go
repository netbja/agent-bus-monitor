package bus

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// A retro row's exact patch (retro-peer-approval §4.1, §5, §10 step 2): the
// proposer writes the text as a unified diff of the row's file against its
// blob, so what the person (later the peers) approves is what lands.
// ParseRetroPatch is the one parser: retro propose, retro show and retro
// apply use it, and the class check (step 3) will.

// RetroMaxPatch bounds a row's patch in bytes: the patch is shown in the
// retro ask's context (askMaxContext), beside the root cause and the row.
const RetroMaxPatch = 1000

// RetroPatch is what ParseRetroPatch read: whether the file is new (a diff
// from /dev/null), its hunk count, and the added and removed lines without
// their prefix.
type RetroPatch struct {
	New     bool
	Hunks   int
	Added   []string
	Removed []string
}

var hunkHeaderRE = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// CleanRetroPath reports whether file is a clean repository path: its own
// path.Clean form, relative, with no "." or ".." component, no backslash,
// no control character or DEL (git apply ends a header's name at a tab, so
// "a.md<TAB>b.md" would write a.md: foureyes on 1be2fc94), and no leading
// double quote (git un-quotes a "..." name).
func CleanRetroPath(file string) bool {
	if file == "" || path.Clean(file) != file || strings.HasPrefix(file, "/") || strings.HasPrefix(file, `"`) || strings.Contains(file, `\`) {
		return false
	}
	for _, r := range file {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(file, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// RetroPatchDigest is a row's digest: hex SHA-256 of file "\n" blob "\n"
// patch (§4.1). A file or blob holds no newline (ValidateRetro), so no byte
// moves from one field into its neighbour.
func RetroPatchDigest(file, blob, patch string) string {
	sum := sha256.Sum256([]byte(file + "\n" + blob + "\n" + patch))
	return hex.EncodeToString(sum[:])
}

// ParseRetroPatch reads patch as a change to file (§5's one parser). It
// refuses: an unclean file path; a patch that is empty, does not end with a
// newline, or holds a CR; a diff --git, --- or +++ path other than file
// (a/<file>, b/<file>, or /dev/null on the --- side for a new file); a
// second file section; rename, copy, mode, index, similarity or binary
// lines; a "\ No newline at end of file" marker; a deletion of the file; a
// hunk whose counts are not its lines; a bare line; a patch that changes
// nothing; a new file with old lines.
func ParseRetroPatch(file, patch string) (RetroPatch, error) {
	var p RetroPatch
	if !CleanRetroPath(file) {
		return p, fmt.Errorf("retro patch: %q is not a clean repository path (no ./, .., leading / or //)", file)
	}
	if patch == "" {
		return p, errors.New("retro patch: empty")
	}
	if !strings.HasSuffix(patch, "\n") {
		return p, errors.New("retro patch: it must end with a newline")
	}
	if strings.Contains(patch, "\r") {
		return p, errors.New("retro patch: a CR (\\r): line ends are LF only")
	}
	lines := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	i := 0
	// The file section's header: an optional diff --git line, then --- and +++.
	if strings.HasPrefix(lines[i], "diff --git ") {
		if lines[i] != "diff --git a/"+file+" b/"+file {
			return p, fmt.Errorf("retro patch: %q names another file than %s", lines[i], file)
		}
		i++
	}
	for ; i < len(lines) && !strings.HasPrefix(lines[i], "--- "); i++ {
		if err := extendedHeader(lines[i]); err != nil {
			return p, err
		}
		return p, fmt.Errorf("retro patch: %q before the --- line", lines[i])
	}
	if i+1 >= len(lines) {
		return p, errors.New("retro patch: no --- and +++ lines, so no hunk")
	}
	switch lines[i] {
	case "--- a/" + file:
	case "--- /dev/null":
		p.New = true
	default:
		return p, fmt.Errorf("retro patch: %q names another file than %s", lines[i], file)
	}
	switch lines[i+1] {
	case "+++ b/" + file:
	case "+++ /dev/null":
		return p, fmt.Errorf("retro patch: it deletes %s", file)
	default:
		return p, fmt.Errorf("retro patch: %q names another file than %s", lines[i+1], file)
	}
	i += 2
	if i == len(lines) {
		return p, errors.New("retro patch: no hunk")
	}
	for i < len(lines) {
		l := lines[i]
		m := hunkHeaderRE.FindStringSubmatch(l)
		if m == nil {
			if strings.HasPrefix(l, "diff --git ") || strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "+++ ") {
				return p, errors.New("retro patch: a second file section: one row, one file")
			}
			if err := extendedHeader(l); err != nil {
				return p, err
			}
			if strings.HasPrefix(l, "@@") {
				return p, fmt.Errorf("retro patch: %q is not a hunk header", l)
			}
			return p, fmt.Errorf("retro patch: %q outside a hunk (or a hunk's counts are short)", l)
		}
		oldN, newN := hunkCount(m[2]), hunkCount(m[4])
		if oldN < 0 || newN < 0 {
			return p, fmt.Errorf("retro patch: %q is not a hunk header", l)
		}
		if p.New && (m[1] != "0" || oldN != 0) {
			return p, errors.New("retro patch: a new file has no old lines")
		}
		p.Hunks++
		i++
		for oldN > 0 || newN > 0 {
			if i == len(lines) {
				return p, fmt.Errorf("retro patch: hunk %d ends before its count of lines", p.Hunks)
			}
			l := lines[i]
			switch {
			case l == "":
				return p, fmt.Errorf("retro patch: a bare empty line in hunk %d (a context line starts with a space)", p.Hunks)
			case l[0] == ' ':
				if p.New {
					return p, errors.New("retro patch: a new file has no old lines")
				}
				oldN--
				newN--
			case l[0] == '-':
				if p.New {
					return p, errors.New("retro patch: a new file has no old lines")
				}
				p.Removed = append(p.Removed, l[1:])
				oldN--
			case l[0] == '+':
				p.Added = append(p.Added, l[1:])
				newN--
			case l[0] == '\\':
				return p, errors.New(`retro patch: a "\ No newline at end of file" marker`)
			default:
				return p, fmt.Errorf("retro patch: %q in hunk %d is no context, addition or removal", l, p.Hunks)
			}
			if oldN < 0 || newN < 0 {
				return p, fmt.Errorf("retro patch: hunk %d holds more lines than its header's count", p.Hunks)
			}
			i++
		}
	}
	if i < len(lines) || p.Hunks == 0 {
		return p, errors.New("retro patch: no hunk")
	}
	if len(p.Added) == 0 && len(p.Removed) == 0 {
		return p, errors.New("retro patch: it changes nothing")
	}
	return p, nil
}

// extendedHeader refuses git's extended header lines (and binary patches):
// a row's patch is a text change of its one file, nothing else.
func extendedHeader(l string) error {
	for _, w := range []struct{ prefix, what string }{
		{"rename ", "rename"}, {"copy ", "copy"}, {"old mode", "mode"}, {"new mode", "mode"},
		{"new file mode", "mode"}, {"deleted file mode", "mode"}, {"index ", "index"},
		{"similarity index", "similarity"}, {"dissimilarity index", "similarity"},
		{"Binary files", "binary"}, {"GIT binary patch", "binary"},
	} {
		if strings.HasPrefix(l, w.prefix) {
			return fmt.Errorf("retro patch: a %s line (%q): a text change of one file only", w.what, l)
		}
	}
	if strings.HasPrefix(l, `\`) {
		return errors.New(`retro patch: a "\ No newline at end of file" marker`)
	}
	return nil
}

// hunkCount is a hunk header's count: absent means 1.
func hunkCount(s string) int {
	if s == "" {
		return 1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}
