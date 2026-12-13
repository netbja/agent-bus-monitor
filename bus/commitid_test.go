package bus

import (
	"strings"
	"testing"
)

// ValidCommitID: 7 to 64 lower hex digits.
func TestValidCommitID(t *testing.T) {
	for c, want := range map[string]bool{"abcdef1": true, "abcdef": false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false, "ABCDEF1": false, "abcdefg": false, "": false} {
		if got := ValidCommitID(c); got != want {
			t.Errorf("ValidCommitID(%q) = %v, want %v", c, got, want)
		}
	}
}
