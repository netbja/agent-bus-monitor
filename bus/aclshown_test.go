package bus

import "testing"

// A drift line's user as every screen shows it (acl-sync §6, security S5):
// a known name as is; any other live name escaped on one line and marked.
func TestShownACLUser(t *testing.T) {
	for in, want := range map[string]string{
		"rev:demo:reviewer-codex":        "rev:demo:reviewer-codex",
		"rev:demo:-":                     "rev:demo:-",
		"default":                        "default",
		"admin":                          "admin",
		"concierge":                      "concierge",
		"aclsync-probe-0123456789abcdef": "aclsync-probe-0123456789abcdef",
		"a\nb":                           `"a\nb" ? (unknown)`,
		"rev:Demo:x":                     `"rev:Demo:x" ? (unknown)`,
		"aclsync-probe-0123":             `"aclsync-probe-0123" ? (unknown)`,
		"evil\u202e":                     `"evil\u202e" ? (unknown)`,
	} {
		if got := ShownACLUser(in); got != want {
			t.Errorf("ShownACLUser(%q) = %q, want %q", in, got, want)
		}
	}
}
