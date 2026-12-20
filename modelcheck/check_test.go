package modelcheck

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// models check names what uses a profile: claude-fable is architect's
// alternate (fable-profile-architect), so a gone Fable model is not read as
// an unused profile.
func TestModelsCheckNamesAnAlternate(t *testing.T) {
	m, err := rolecfg.Load(filepath.Join("..", "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	rep := ModelsCheckReport(&models.Table{}, models.Config{}, m, time.Now())
	for _, r := range rep.Profiles {
		if r.Profile == "claude-fable" {
			if !slices.Contains(r.UsedBy, "alt of architect") {
				t.Fatalf("claude-fable used by %v", r.UsedBy)
			}
			return
		}
	}
	t.Fatal("no claude-fable row")
}

// A tier profile with a family is judged as the launch resolves it
// (model-follow §3): a google frontier tier filtered to gemini never says ok
// on a Claude row agy serves, and says ok on its own family's row.
func TestModelsCheckTierFamily(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"g\"\n[profiles.g]\nclient = \"agy\"\nprovider = \"google\"\ntier = \"frontier\"\nfamily = \"gemini\"\n[roles.a]\ntier = \"boot\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	tbl := func(rows ...models.Row) *models.Table {
		return &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: now.UnixMilli(), SourceAt: now.UnixMilli(), Rows: rows}}}
	}
	claude := models.Row{Provider: "google", ID: "claude-opus-5-5", Family: "anthropic", Tier: models.Frontier, Default: true}
	rep := ModelsCheckReport(tbl(claude), models.Config{}, m, now)
	if len(rep.Profiles) != 1 || rep.Profiles[0].Verdict != "untiered" || rep.Profiles[0].Family != "gemini" {
		t.Fatalf("a Claude row only: %+v", rep.Profiles)
	}
	rep = ModelsCheckReport(tbl(claude, models.Row{Provider: "google", ID: "gemini-4-hydrogen-high", Tier: models.Frontier}), models.Config{}, m, now)
	if len(rep.Profiles) != 1 || rep.Profiles[0].Verdict != "ok" || rep.Profiles[0].Resolved != "gemini-4-hydrogen-high" {
		t.Fatalf("with a gemini row: %+v", rep.Profiles)
	}
}
