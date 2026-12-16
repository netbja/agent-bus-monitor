package rolecfg

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/models"
)

// model-follow §3, step 2: follow = "generation" needs an exact, versioned
// model (the floor); never with tier, never without model, never on a
// client alias, which already follows; family filters a tier and needs one.
func TestFollowValidation(t *testing.T) {
	head := "schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"kimi-cli\"\nprovider = \"google\"\n"
	roles := "[roles.a]\ntier = \"boot\"\n"
	for body, want := range map[string]string{
		"model = \"gemini-4-hydrogen-high\"\nfollow = \"always\"\n":              "profile main: follow must be \"generation\"",
		"model = \"gemini-4-hydrogen-high\"\nfollow = 1\n":                       "profile main: follow must be \"generation\"",
		"tier = \"frontier\"\nfollow = \"generation\"\n":                         "profile main: follow needs model (the floor), not tier",
		"follow = \"generation\"\n":                                              "profile main: follow needs model (the floor), not tier",
		"model = \"opus\"\nfollow = \"generation\"\n":                            "profile main: follow needs an exact model id with a version: opus is a client alias, which already follows",
		"model = \"gemini-4-hydrogen-high-20261210\"\nfollow = \"generation\"\n": "profile main: follow needs an exact model id with a version: gemini-4-hydrogen-high-20261210 is not one",
		"model = \"gemini-4-hydrogen-high\"\nfamily = \"gemini\"\n":              "profile main: family filters a tier: set tier with it, not model",
		"tier = \"frontier\"\nfamily = \"google\"\n":                             "profile main: family must be one of claude, gemini, gpt, grok, kimi",
		"tier = \"frontier\"\nfamily = \"\"\n":                                   "profile main: family must be one of claude, gemini, gpt, grok, kimi",
	} {
		if _, err := Load(writeConfig(t, head+body+roles)); err == nil || err.Error() != want {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
	m, err := Load(writeConfig(t, head+"model = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n"+roles))
	if err != nil {
		t.Fatalf("a follow profile: %v", err)
	}
	if p, err := m.Resolve("a"); err != nil || p.Follow != "generation" || p.Model != "gemini-4-hydrogen-high" || p.Family != "" {
		t.Fatalf("resolved %+v %v", p, err)
	}
	m, err = Load(writeConfig(t, head+"tier = \"frontier\"\nfamily = \"gemini\"\n"+roles))
	if err != nil {
		t.Fatalf("a tier profile with a family: %v", err)
	}
	if p, _ := m.Resolve("a"); p.Family != "gemini" || p.Tier != "frontier" || p.Follow != "" {
		t.Fatalf("resolved %+v", p)
	}
	if got := m.ProfileFamily("main"); got != "gemini" {
		t.Fatalf("ProfileFamily = %q", got)
	}
	// claude-fable-5-2[1m] carries its own bracket: an exact, versioned id.
	if _, err := Load(writeConfig(t, strings.Replace(head, "google", "anthropic", 1)+"model = \"claude-fable-5-2[1m]\"\nfollow = \"generation\"\n"+roles)); err != nil {
		t.Fatalf("a bracketed floor: %v", err)
	}
}

var followNow = time.UnixMilli(1797000000000)

// gtable is a fresh, complete google read of ids, in source order.
func gtable(ids ...string) *models.Table {
	var rows []models.Row
	for _, id := range ids {
		rows = append(rows, models.Row{Provider: "google", ID: id})
	}
	return &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: followNow.UnixMilli(), Rows: rows}}}
}

// §4's and §5's tables, row by row, with a fake table and fake records: the
// id run, the outcome, and the modelfollow record written on followed only.
func TestDecideFollow(t *testing.T) {
	const floor = "gemini-4-hydrogen-high"
	old := gtable(floor, "gemini-4.1-hydrogen-high")
	old.Providers["google"].ReadAt = followNow.Add(-8 * 24 * time.Hour).UnixMilli()
	partial := gtable("gemini-4.1-hydrogen-low")
	partial.Providers["google"].Partial = true
	yes := func(id, fl string) FollowRecords { return FollowRecords{Yes: &ModelYes{ID: id, Floor: fl}} }
	fol := func(id, fl, base string) FollowRecords {
		return FollowRecords{Follow: &ModelFollow{ID: id, Floor: fl, Base: base}}
	}
	cases := []struct {
		name     string
		floor    string // "" the const floor
		tbl      *models.Table
		rec      FollowRecords
		fallback bool
		run      string
		outcome  FollowOutcome
		proposal string
		detail   string
		record   *ModelFollow
	}{
		{name: "nothing follows, no proposal", tbl: gtable(floor), run: floor},
		{name: "a newer listed id of another variant or family", tbl: gtable(floor, "gemini-4.1-hydrogen-low", "claude-opus-6-0", "gemini-4.1-hydrogen-high[x]", "gemini-4.1-hydrogen-high-20261210", "gemini-4.1-hydrogen-high\x1b", "gemini-4.1-hydrogen-high --flag"), run: floor},
		{name: "c follows", tbl: gtable(floor, "gemini-4.1-hydrogen-high", "gemini-4.2-hydrogen-high"), run: "gemini-4.2-hydrogen-high", outcome: FollowFollowed,
			detail: floor + " → gemini-4.2-hydrogen-high", record: &ModelFollow{ID: "gemini-4.2-hydrogen-high", Floor: floor, Base: floor}},
		{name: "a new generation", tbl: gtable(floor, "gemini-5-helium-high"), run: floor, outcome: FollowHeld, proposal: "gemini-5-helium-high",
			detail: "held " + floor + " (gemini-5-helium-high: new generation)"},
		{name: "a new codename", tbl: gtable(floor, "gemini-4.1-helium-high"), run: floor, outcome: FollowHeld, proposal: "gemini-4.1-helium-high",
			detail: "held " + floor + " (gemini-4.1-helium-high: new codename)"},
		{name: "c follows and a proposal", tbl: gtable(floor, "gemini-4.1-hydrogen-high", "gemini-5-helium-high"), run: "gemini-4.1-hydrogen-high", outcome: FollowFollowed,
			proposal: "gemini-5-helium-high", detail: floor + " → gemini-4.1-hydrogen-high", record: &ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: floor, Base: floor}},
		{name: "stale: an old read", tbl: old, run: floor, outcome: FollowStale, detail: "stale: ran " + floor},
		{name: "stale: no table", tbl: nil, run: floor, outcome: FollowStale, detail: "stale: ran " + floor},
		{name: "stale runs the valid followed id", tbl: nil, rec: fol("gemini-4.1-hydrogen-high", floor, floor), run: "gemini-4.1-hydrogen-high", outcome: FollowStale,
			detail: "stale: ran gemini-4.1-hydrogen-high"},
		{name: "a yes to a new codename is the base", tbl: gtable(floor, "gemini-4.1-helium-high"), rec: yes("gemini-4.1-helium-high", floor), run: "gemini-4.1-helium-high"},
		{name: "a yes over another floor is ignored", tbl: gtable(floor, "gemini-4.1-helium-high"), rec: yes("gemini-4.1-helium-high", "gemini-3-hydrogen-high"), run: floor,
			outcome: FollowHeld, proposal: "gemini-4.1-helium-high", detail: "held " + floor + " (gemini-4.1-helium-high: new codename)"},
		{name: "a yes with a dated tail is ignored", tbl: gtable(floor), rec: yes("gemini-5-helium-high-20261210", floor), run: floor},
		{name: "a yes with a bracket of its own is ignored", tbl: gtable(floor), rec: yes("gemini-5-helium-high[x]", floor), run: floor},
		{name: "a yes holding ESC is ignored", tbl: gtable(floor), rec: yes("gemini-5-helium-high\x1b", floor), run: floor},
		{name: "a valid followed id is accepted", tbl: gtable(floor, "gemini-4.1-hydrogen-high"), rec: fol("gemini-4.1-hydrogen-high", floor, floor), run: "gemini-4.1-hydrogen-high"},
		{name: "a followed id over another floor is ignored (a PR lowered it)", tbl: gtable(floor), rec: fol("gemini-4.1-hydrogen-high", "gemini-4.2-hydrogen-high", "gemini-4.2-hydrogen-high"), run: floor},
		{name: "a followed id of another variant is ignored", tbl: gtable(floor), rec: fol("gemini-4.1-hydrogen-low", floor, floor), run: floor},
		{name: "a followed id of a lower version is ignored", floor: "gemini-4.2-hydrogen-high", tbl: gtable("gemini-4.2-hydrogen-high", "gemini-4.1-hydrogen-high"), rec: fol("gemini-4.1-hydrogen-high", "gemini-4.2-hydrogen-high", "gemini-4.2-hydrogen-high"), run: "gemini-4.2-hydrogen-high"},
		{name: "a followed id whose base is not today's is ignored", tbl: gtable(floor, "gemini-4-helium-high"), rec: FollowRecords{Yes: &ModelYes{ID: "gemini-4-helium-high", Floor: floor}, Follow: &ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: floor, Base: floor}}, run: "gemini-4-helium-high"},
		{name: "stale: a followed id made from another base is ignored", tbl: nil, rec: FollowRecords{Yes: &ModelYes{ID: "gemini-4.1-hydrogen-high", Floor: floor}, Follow: &ModelFollow{ID: "gemini-4.2-hydrogen-high", Floor: floor, Base: floor}},
			run: "gemini-4.1-hydrogen-high", outcome: FollowStale, detail: "stale: ran gemini-4.1-hydrogen-high"},
		{name: "stale: a followed id made over another floor is ignored", tbl: nil, rec: fol("gemini-4.1-hydrogen-high", "gemini-3-hydrogen-high", floor),
			run: floor, outcome: FollowStale, detail: "stale: ran " + floor},
		{name: "a follow from a yes records the yes as its base", tbl: gtable(floor, "gemini-4-helium-high", "gemini-4.1-helium-high"), rec: yes("gemini-4-helium-high", floor),
			run: "gemini-4.1-helium-high", outcome: FollowFollowed, detail: "gemini-4-helium-high → gemini-4.1-helium-high", record: &ModelFollow{ID: "gemini-4.1-helium-high", Floor: floor, Base: "gemini-4-helium-high"}},
		{name: "a followed id with a dated tail is ignored", tbl: gtable(floor), rec: fol("gemini-4.1-hydrogen-high-20261210", floor, floor), run: floor},
		{name: "a followed id of another generation is ignored", tbl: gtable(floor), rec: fol("gemini-5-hydrogen-high", floor, floor), run: floor},
		{name: "gone, and c follows", tbl: gtable("gemini-4.1-hydrogen-high"), run: "gemini-4.1-hydrogen-high", outcome: FollowFollowed,
			detail: floor + " → gemini-4.1-hydrogen-high (" + floor + " gone)", record: &ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: floor, Base: floor}},
		{name: "a gone followed id runs the base", tbl: gtable(floor), rec: fol("gemini-4.1-hydrogen-high", floor, floor), run: floor, outcome: FollowHeld,
			detail: "held: gemini-4.1-hydrogen-high gone, ran " + floor},
		{name: "gone, only a proposal, a fallback profile", tbl: gtable("gemini-5-helium-high"), fallback: true, outcome: FollowFallback, proposal: "gemini-5-helium-high",
			detail: "fallback: " + floor + " gone, only gemini-5-helium-high listed"},
		{name: "gone, only a proposal, no fallback profile", tbl: gtable("gemini-5-helium-high"), outcome: FollowRefused, proposal: "gemini-5-helium-high",
			detail: "refused: " + floor + " gone, only gemini-5-helium-high listed"},
		{name: "gone, nothing listed, a fallback profile", tbl: gtable("gemini-4.1-hydrogen-low"), fallback: true, outcome: FollowFallback, detail: "fallback: " + floor + " gone"},
		{name: "gone, nothing listed, no fallback profile", tbl: gtable("gemini-4.1-hydrogen-low"), outcome: FollowRefused, detail: "refused: " + floor + " gone"},
		{name: "absent from a partial read is not gone", tbl: partial, run: floor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fl := floor
			if c.floor != "" {
				fl = c.floor
			}
			d := DecideFollow(fl, c.rec, c.tbl, "google", c.fallback, followNow)
			if d.Run != c.run || d.Outcome != c.outcome || d.Proposal != c.proposal || d.Detail != c.detail {
				t.Fatalf("got run %q outcome %q proposal %q detail %q\nwant run %q outcome %q proposal %q detail %q", d.Run, d.Outcome, d.Proposal, d.Detail, c.run, c.outcome, c.proposal, c.detail)
			}
			if (d.Record == nil) != (c.record == nil) || d.Record != nil && *d.Record != *c.record {
				t.Fatalf("record %+v, want %+v", d.Record, c.record)
			}
		})
	}
}

// The launch of a follow profile runs the decision's id; a stale table runs
// the floor; with only a proposal and its floor gone, the role's fallback
// profile on every launch (not one-shot), else refused; a pinned profile
// never reads the table, and a tier still fails on a stale one (unchanged).
func TestLaunchFollowsTheGeneration(t *testing.T) {
	f := newLaunchFixture(t)
	body := "schema_version = 2\n[defaults]\nprofile = \"main\"\n" +
		"[profiles.main]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[profiles.pinned]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\n" +
		"[profiles.fb]\nclient = \"kimi-cli\"\nprovider = \"other\"\nmodel = \"fb-model\"\n" +
		"[roles.coder]\ntier = \"boot\"\nskills = [\"test-skill\"]\n%s"
	load := func(extra string) *Manifest {
		must(t, os.WriteFile(f.manifest, []byte(strings.Replace(body, "%s", extra, 1)), 0o644))
		m, err := Load(f.manifest)
		must(t, err)
		return m
	}
	oldTable := ModelTable
	t.Cleanup(func() { ModelTable = oldTable })
	reads := 0
	table := func(tbl *models.Table, err error) {
		ModelTable = func() (*models.Table, error) { reads++; return tbl, err }
	}
	argv := func(m *Manifest, profile string) (string, string) {
		t.Helper()
		out, e, err := f.launchProfile(m, "coder", profile, "AGENT_LAUNCH_DRYRUN=1")
		must(t, err)
		return out, e
	}
	m := load("")
	nowTable := func(ids ...string) *models.Table {
		tbl := gtable(ids...)
		tbl.Providers["google"].ReadAt = time.Now().UnixMilli()
		return tbl
	}
	table(nowTable("gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high"), nil)
	if out, e := argv(m, ""); !strings.HasPrefix(out, "kimi --model gemini-4.1-hydrogen-high ") || !strings.Contains(e, "model-follow: gemini-4-hydrogen-high → gemini-4.1-hydrogen-high") {
		t.Fatalf("followed: %q %q", out, e)
	}
	table(nil, errors.New("no table"))
	if out, e := argv(m, ""); !strings.HasPrefix(out, "kimi --model gemini-4-hydrogen-high ") || !strings.Contains(e, "model-follow: stale: ran gemini-4-hydrogen-high") {
		t.Fatalf("stale: %q %q", out, e)
	}
	table(nowTable("gemini-5-helium-high"), nil)
	if _, _, err := f.launchProfile(m, "coder", "", "AGENT_LAUNCH_DRYRUN=1"); err == nil || !strings.Contains(err.Error(), "gemini-4-hydrogen-high is gone from the model table and only gemini-5-helium-high is listed") {
		t.Fatalf("refused without a fallback: %v", err)
	}
	m = load("fallback_profiles = [\"fb\"]\n")
	for i := range 2 {
		if out, e := argv(m, ""); !strings.HasPrefix(out, "kimi --model fb-model ") || !strings.Contains(e, "model-follow: fallback: gemini-4-hydrogen-high gone, only gemini-5-helium-high listed: runs on fb") {
			t.Fatalf("launch %d on the fallback: %q %q", i+1, out, e)
		}
	}
	reads = 0
	table(nil, errors.New("no table"))
	if out, _ := argv(m, "pinned"); !strings.HasPrefix(out, "kimi --model gemini-4-hydrogen-high ") || reads != 0 {
		t.Fatalf("pinned: %q, %d table reads", out, reads)
	}
}

// A tier profile's family reaches the table's resolution at launch.
func TestLaunchTierFamily(t *testing.T) {
	f := newLaunchFixture(t)
	body := "schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"kimi-cli\"\nprovider = \"google\"\ntier = \"frontier\"\nfamily = \"gemini\"\n[roles.coder]\ntier = \"boot\"\nskills = [\"test-skill\"]\n"
	must(t, os.WriteFile(f.manifest, []byte(body), 0o644))
	m, err := Load(f.manifest)
	must(t, err)
	old := ResolveTier
	t.Cleanup(func() { ResolveTier = old })
	ResolveTier = func(provider, tier, family string) (string, error) {
		if provider == "google" && tier == "frontier" && family == "gemini" {
			return "gemini-4-hydrogen-high", nil
		}
		return "claude-opus-5-5", nil
	}
	out, _, err := f.launch(m, "coder", "AGENT_LAUNCH_DRYRUN=1")
	must(t, err)
	if !strings.HasPrefix(out, "kimi --model gemini-4-hydrogen-high ") {
		t.Fatalf("dry run = %q", out)
	}
}

// ConfiguredModel is the model a launch of the role on a profile runs now
// (foureyes r1 F1: doctor and swap read it, as the launch decides): pinned,
// as declared; a tier, resolved within its family; a follow profile, its
// decision's id; on its fallback outcome, the fallback profile's model; ""
// with why when the launch would run none.
func TestConfiguredModel(t *testing.T) {
	body := "schema_version = 2\n[defaults]\nprofile = \"pin\"\n" +
		"[profiles.pin]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\n" +
		"[profiles.fam]\nclient = \"kimi-cli\"\nprovider = \"google\"\ntier = \"frontier\"\nfamily = \"gemini\"\n" +
		"[profiles.fol]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[profiles.gone]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-helium-high\"\nfollow = \"generation\"\n" +
		"[profiles.fb]\nclient = \"kimi-cli\"\nprovider = \"other\"\nmodel = \"fb-model\"\n" +
		"[profiles.fbgone]\nclient = \"kimi-cli\"\nprovider = \"xai\"\nmodel = \"grok-4.6\"\nfollow = \"generation\"\n" +
		"[roles.a]\ntier = \"boot\"\n[roles.b]\ntier = \"boot\"\nfallback_profiles = [\"fb\"]\n" +
		"[roles.c]\ntier = \"boot\"\nfallback_profiles = [\"fbgone\"]\n"
	m, err := Load(writeConfig(t, body))
	must(t, err)
	tbl := gtable("claude-opus-5-5", "gemini-4-hydrogen-high", "gemini-4.1-hydrogen-high")
	for i, tier := range []string{models.Frontier, models.Frontier, models.Frontier} {
		tbl.Providers["google"].Rows[i].Tier = tier
	}
	tbl.Providers["google"].Rows[0].Family, tbl.Providers["google"].Rows[0].Default = "anthropic", true
	tbl.Providers["xai"] = &models.Provider{OK: true, ReadAt: followNow.UnixMilli(), Rows: []models.Row{{Provider: "xai", ID: "grok-5"}}}
	for _, c := range []struct {
		role, profile string
		tbl           *models.Table
		want, why     string
	}{
		{"a", "pin", tbl, "gemini-4-hydrogen-high", ""},
		{"a", "fam", tbl, "gemini-4-hydrogen-high", ""},
		{"a", "fam", nil, "", "the model table cannot resolve tier frontier"},
		{"a", "fol", tbl, "gemini-4.1-hydrogen-high", ""},
		{"a", "fol", nil, "gemini-4-hydrogen-high", ""}, // stale: the floor, as the launch runs it
		{"b", "gone", tbl, "fb-model", ""},
		{"a", "gone", tbl, "", "refused: gemini-4-helium-high gone, only gemini-4.1-hydrogen-high listed"},
		// a follow fallback decides with no fallback of its own: refused, never its own fallback again
		{"c", "gone", tbl, "", "refused: grok-4.6 gone, only grok-5 listed"},
	} {
		p, err := m.ResolveWith(c.role, c.profile)
		must(t, err)
		run, why := m.ConfiguredModel(c.role, p, c.tbl, followNow, nil)
		if run.Model != c.want || why != c.why {
			t.Errorf("%s on %s: %q %q, want %q %q", c.role, c.profile, run.Model, why, c.want, c.why)
		}
		if wantProv := map[bool]string{true: "other", false: "google"}[c.want == "fb-model"]; c.role != "c" && run.Provider != wantProv {
			t.Errorf("%s on %s: provider %q, want %q", c.role, c.profile, run.Provider, wantProv)
		}
	}
}
