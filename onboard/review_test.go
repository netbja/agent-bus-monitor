package onboard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// claude-bp §3.1: REVIEW.md, rendered (goldens): a new project with no
// drafts, and an existing one with the README's headings and recent
// changes, which Drafts names.
func TestRenderReviewGoldens(t *testing.T) {
	for _, c := range []struct {
		name string
		in   ReviewInput
	}{
		{"new", ReviewInput{Project: "acme-shop", Risky: []string{".agentbus/**", "scripts/check.sh", "REVIEW.md"}}},
		{"existing", ReviewInput{Project: "acme-shop", Risky: []string{".agentbus/**", "REVIEW.md"}, Vendored: []string{"vendor/**"},
			Areas: []string{"Install", "Checkout"}, Recent: []string{"cart: keep the coupon on reload (#41)", "checkout copy (#40)"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := RenderReview(c.in)
			path := filepath.Join("testdata", "review-"+c.name+".md")
			if *updateCheck {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("rendered REVIEW.md differs from %s:\n%s", path, got)
			}
		})
	}
	if d := (ReviewInput{}).Drafts(); len(d) != 0 {
		t.Errorf("no drafts expected: %q", d)
	}
	if d := (ReviewInput{Areas: []string{"a"}, Recent: []string{"b"}}).Drafts(); len(d) != 2 {
		t.Errorf("two drafts expected: %q", d)
	}
}

// The generic rules and the failure classes are in every REVIEW.md.
func TestRenderReviewRules(t *testing.T) {
	s := string(RenderReview(ReviewInput{Project: "p"}))
	for _, want := range []string{"Data loss", "Security", "User-visible breakage", "cites `file:line`", "is a pattern", "At most 5 nits",
		"removed or skipped test is a failure", "`go.sum`", "Code generated", "at the base branch"} {
		if !strings.Contains(s, want) {
			t.Errorf("REVIEW.md lacks %q", want)
		}
	}
}

// Vendored: the vendored directories BUILD.md's sections name, none else.
func TestVendored(t *testing.T) {
	b := Build{Sections: map[string]string{"Layout": "Code in cmd/, deps in vendor/ (checked in).", "Notes": "third_party/ is upstream."}}
	if got := Vendored(b); !slices.Equal(got, []string{"vendor/**", "third_party/**"}) {
		t.Fatalf("%q", got)
	}
	if got := Vendored(Build{Sections: map[string]string{"Layout": "no vendoring"}}); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}
