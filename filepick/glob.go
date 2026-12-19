package filepick

import "strings"

// MatchGlob says whether rel (a file, slash-separated, relative to the
// repository root) matches glob, read as one root .gitignore line by this
// package's matcher: a name without a slash at any depth, dir/** what is
// inside dir, ** any depth of directories. A negation, an empty or an
// unreadable pattern never matches. As git reads a .gitignore when it walks,
// a line that matches a directory covers every file under it: "ci/", ".github"
// and "/docs" match ci/deploy.sh, .github/workflows/x.yml and docs/a/b.md
// (foureyes on claude-bp-2, F1). agentbus deliver's small-change classifier
// and the guardrail list rely on it (single-approval §3.2, claude-bp §2.1),
// so it is never small too.
func MatchGlob(glob, rel string) bool {
	set := ignoreSet{}.with("", strings.TrimSpace(glob))
	for i := 0; i < len(rel); i++ {
		if rel[i] == '/' && set.ignored(rel[:i], true) {
			return true
		}
	}
	return set.ignored(rel, false)
}
