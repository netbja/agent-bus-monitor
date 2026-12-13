package bus

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// FindingKinds are a reject's finding kinds, in this order
// (code-intel-suggest §4.1). There is no setting for them: a kind added or
// renamed is a reviewed change here and to the reviewers' instructions.
var FindingKinds = []string{"missed-reference", "compile/type", "test-failure", "logic", "design", "style", "other"}

// FindingsUsage is the refusal of a reject without a valid finding.
func FindingsUsage() string {
	return "verdict reject needs --finding <kind>[,<kind>...]: " + strings.Join(FindingKinds, ", ")
}

// errFindingsNotReject refuses a finding on an approve or an inconclusive.
const errFindingsNotReject = "--finding is for a reject only"

// ParseFindings reads --finding's comma-separated kinds: the list's order, a
// kind given twice once. No kind, or an empty or unknown one, is refused.
func ParseFindings(s string) ([]string, error) {
	return checkFindings(strings.Split(s, ","))
}

// checkFindings is ParseFindings on kinds already split: each known, at
// least one; returned in the list's order, each once.
func checkFindings(kinds []string) ([]string, error) {
	if len(kinds) == 0 {
		return nil, fmt.Errorf("%s", FindingsUsage())
	}
	for _, k := range kinds {
		if !slices.Contains(FindingKinds, k) {
			if k == "" {
				return nil, fmt.Errorf("an empty finding kind: %s", FindingsUsage())
			}
			return nil, fmt.Errorf("unknown finding kind %q: %s", k, FindingsUsage())
		}
	}
	var out []string
	for _, k := range FindingKinds {
		if slices.Contains(kinds, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

// encodeFindings is the ledger's field: a JSON array, never a comma-joined
// string (a set of names is encoded as JSON).
func encodeFindings(kinds []string) string {
	raw, _ := json.Marshal(kinds)
	return string(raw)
}

// decodeFindings reads the ledger's or the outbox's field; ok is false when
// it is not a JSON array of strings. An absent field is (nil, true).
func decodeFindings(s string) ([]string, bool) {
	if s == "" {
		return nil, true
	}
	var kinds []string
	if err := json.Unmarshal([]byte(s), &kinds); err != nil {
		return nil, false
	}
	return kinds, true
}

// readFindings is a ledger entry's findings: none when the field is absent
// or does not parse (an old entry, a raw XADD).
func readFindings(s string) []string {
	kinds, ok := decodeFindings(s)
	if !ok || len(kinds) == 0 {
		return nil
	}
	return kinds
}
