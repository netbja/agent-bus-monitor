package models

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Profiles that follow their model's line (model-follow §3, step 1), pure:
// the well-formed id check, a row's family, the split of an id into its
// generation, codename and variant, and the two comparisons, follows (the
// launch moves by itself) and line-newer (a card for the person). The
// gemini tier rule of §3 waits on the person's answer to §11 Q2.

// ProviderFamily is a provider's own model family.
var ProviderFamily = map[string]string{"anthropic": "claude", "openai": "gpt", "google": "gemini", "xai": "grok", "moonshot": "kimi"}

// familyName is a provider's family, the provider itself when unknown.
func familyName(provider string) string {
	if f, ok := ProviderFamily[provider]; ok {
		return f
	}
	return provider
}

// FamilyOf is r's family: its maker's (Row.Family, another maker's row on
// agy, holds that maker's provider), else its provider's.
func FamilyOf(r Row) string {
	if r.Family != "" {
		return familyName(r.Family)
	}
	return familyName(r.Provider)
}

var (
	wellFormedBase    = regexp.MustCompile(`^[a-z0-9][a-z0-9./-]{0,63}$`)
	wellFormedBracket = regexp.MustCompile(`^(\[[a-z0-9]{1,8}\])?$`)
)

// bracket is id's own context tail ("[1m]"), "" for none.
func bracket(id string) string {
	if i := strings.Index(id, "["); i > 0 {
		return id[i:]
	}
	return ""
}

// WellFormed is security r3 S1's check on an id taken from the table or a
// record, against accepted, the id the profile runs: no dated tail, no
// bracket accepted does not carry, a base of 1-64 of [a-z0-9./-] that
// starts on a letter or digit, accepted's bracket of 1-8 of [a-z0-9].
func WellFormed(id, accepted string) bool {
	base, br := BaseID(id), bracket(accepted)
	return id == base+br && wellFormedBase.MatchString(base) && wellFormedBracket.MatchString(br)
}

// IDParts is versionSplit's split of a base id: Generation is the version's
// first component, Variant the suffix's last "-" word (what a profile
// keeps: -high never becomes -low), Codename the suffix before it.
type IDParts struct {
	Prefix, Version, Suffix string
	Generation              int
	Variant, Codename       string
}

// SplitID splits BaseID(id); ok false for an id with no version (opus).
func SplitID(id string) (IDParts, bool) {
	m := versionSplit.FindStringSubmatch(BaseID(id))
	if m == nil {
		return IDParts{}, false
	}
	p := IDParts{Prefix: m[1], Version: m[2], Suffix: m[3]}
	p.Generation, _ = strconv.Atoi(strings.FieldsFunc(m[2], func(r rune) bool { return r == '.' || r == '-' })[0])
	p.Variant = p.Suffix
	if i := strings.LastIndex(p.Suffix, "-"); i >= 0 {
		p.Codename, p.Variant = p.Suffix[:i], p.Suffix[i+1:]
	}
	return p, true
}

// Follows is §3's automatic move a → c: both well-formed, c VersionNewer
// than a (the same prefix and whole suffix, a higher version) and of the
// same generation.
func Follows(a, c string) bool {
	if !WellFormed(a, a) || !WellFormed(c, a) || !VersionNewer(a, c) {
		return false
	}
	pa, _ := SplitID(a)
	pc, _ := SplitID(c)
	return pa.Generation == pc.Generation
}

// LineNewer is §3's card a → c, never automatic: both well-formed, the same
// prefix and variant, a higher version, the codename free. The family is
// the caller's to compare (Table.Follow does): an id does not carry it.
func LineNewer(a, c string) bool {
	if !WellFormed(a, a) || !WellFormed(c, a) {
		return false
	}
	pa, oka := SplitID(a)
	pc, okc := SplitID(c)
	return oka && okc && pa.Prefix == pc.Prefix && pa.Variant == pc.Variant && versionCmp(pa.Version, pc.Version) < 0
}

// Follow is what a fresh read says of an accepted id: Follows, the highest
// listed id that follows it; Proposal, the highest line-newer one of its
// family that does not follow (a new generation or codename). "" for none.
type Follow struct {
	Follows, Proposal string
}

// Follow reads provider's fresh rows for a; ok false when the table cannot
// say (§5: a failed, old or missing read). a's family is its listed row's,
// else the provider's. Ties of one version go to the source's default,
// then source order (Resolve's tiebreak).
func (t *Table) Follow(provider, a string, now time.Time) (Follow, bool) {
	p, fresh := t.Fresh(provider, now)
	if !fresh {
		return Follow{}, false
	}
	fam := familyName(provider)
	if r, ok := p.Find(a); ok {
		fam = FamilyOf(r)
	}
	var follows, proposal *Row
	higher := func(best *Row, r Row) bool {
		if best == nil {
			return true
		}
		pb, _ := SplitID(best.ID)
		pr, _ := SplitID(r.ID)
		d := versionCmp(pb.Version, pr.Version)
		return d < 0 || d == 0 && r.Default && !best.Default
	}
	for i := range p.Rows {
		r := p.Rows[i]
		if FamilyOf(r) != fam {
			continue
		}
		switch {
		case Follows(a, r.ID):
			if higher(follows, r) {
				follows = &p.Rows[i]
			}
		case LineNewer(a, r.ID):
			if higher(proposal, r) {
				proposal = &p.Rows[i]
			}
		}
	}
	var f Follow
	if follows != nil {
		f.Follows = follows.ID
	}
	if proposal != nil {
		f.Proposal = proposal.ID
	}
	return f, true
}
