package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// swap --back compares the agent's model with its own profile's now, as its
// launch would run it (rolecfg.ConfiguredModel): a pinned model as declared;
// a tier within its family, "" when the table cannot resolve it; a follow
// profile's followed id, "" when its launch would run none; no table at
// all leaves a pinned profile as declared.
func TestSwapOwnModelNow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"pin\"\n" +
		"[profiles.pin]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\n" +
		"[profiles.fam]\nclient = \"kimi-cli\"\nprovider = \"google\"\ntier = \"frontier\"\nfamily = \"gemini\"\n" +
		"[profiles.any]\nclient = \"kimi-cli\"\nprovider = \"google\"\ntier = \"workhorse\"\n" +
		"[profiles.fol]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[roles.a]\ntier = \"boot\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	old := rolecfg.ModelTable
	t.Cleanup(func() { rolecfg.ModelTable = old })
	table := func(rows ...models.Row) {
		for i := range rows {
			rows[i].Provider = "google"
		}
		tbl := &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: time.Now().UnixMilli(), Rows: rows}}}
		rolecfg.ModelTable = func() (*models.Table, error) { return tbl, nil }
	}
	own := func(profile string) string {
		p, err := m.ResolveWith("a", profile)
		if err != nil {
			t.Fatal(err)
		}
		return ownModelNow(m, "a", p, nil)
	}
	table(models.Row{ID: "claude-opus-5-5", Family: "anthropic", Tier: models.Frontier, Default: true},
		models.Row{ID: "gemini-4-hydrogen-high", Tier: models.Frontier}, models.Row{ID: "gemini-4.1-hydrogen-high", Tier: models.Frontier})
	for profile, want := range map[string]string{"pin": "gemini-4-hydrogen-high", "fam": "gemini-4-hydrogen-high", "any": "", "fol": "gemini-4.1-hydrogen-high"} {
		if got := own(profile); got != want {
			t.Errorf("%s: %q, want %q", profile, got, want)
		}
	}
	table(models.Row{ID: "gemini-5-helium-high"})
	if got := own("fol"); got != "" {
		t.Errorf("a follow profile whose launch would run none: %q", got)
	}
	rolecfg.ModelTable = func() (*models.Table, error) { return nil, errors.New("no table") }
	if got := own("pin"); got != "gemini-4-hydrogen-high" {
		t.Errorf("pinned without a table: %q", got)
	}
}
