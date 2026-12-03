package bus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// ACLFile is the broker's users.acl (broker-hardening step 4b, part 2,
// written by ./setup.sh acl on): one line per user of ACLRoles, its rules
// from ACLRules and its password as a SHA-256 hash (the file never holds
// one in clear), then each reviewer user pw names (rev:<p>:<role>, in name
// order, its rules from ReviewerACLRules), then "user default off". pw
// holds every user's password; a key that is neither a role nor a valid
// reviewer user is an error.
func ACLFile(pw map[string]string) ([]byte, error) {
	var b strings.Builder
	for _, role := range ACLRoles {
		p := pw[role]
		if p == "" {
			return nil, fmt.Errorf("users.acl: no password for %s", role)
		}
		sum := sha256.Sum256([]byte(p))
		b.WriteString("user " + role + " reset on #" + hex.EncodeToString(sum[:]) + " " + strings.Join(ACLRules(role), " ") + "\n")
	}
	var rev []string
	for user := range pw {
		if slices.Contains(ACLRoles, user) {
			continue
		}
		if _, _, ok := ParseReviewerUser(user); !ok {
			return nil, fmt.Errorf("users.acl: %q is no broker user", user)
		}
		rev = append(rev, user)
	}
	slices.Sort(rev)
	for _, user := range rev {
		p, role, _ := ParseReviewerUser(user)
		if pw[user] == "" {
			return nil, fmt.Errorf("users.acl: no password for %s", user)
		}
		sum := sha256.Sum256([]byte(pw[user]))
		b.WriteString("user " + user + " reset on #" + hex.EncodeToString(sum[:]) + " " + strings.Join(ReviewerACLRules(p, role), " ") + "\n")
	}
	b.WriteString("user default off\n")
	return []byte(b.String()), nil
}
