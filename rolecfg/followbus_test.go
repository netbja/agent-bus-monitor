package rolecfg

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/models"
)

// No test of this package reaches a broker: a follow launch that does not
// set its own store finds none (the launch then decides from the floor).
func TestMain(m *testing.M) {
	OpenFollowStore = func(string) (FollowStore, func(), error) {
		return nil, nil, errors.New("no broker in rolecfg's tests")
	}
	os.Exit(m.Run())
}

// fakeStore is a project's bus as a follow launch sees it.
type fakeStore struct {
	project string
	yes     map[string]*bus.ModelYes
	fol     map[string]*bus.ModelFollow
	readErr error
	putErr  error
	puts    []string // profile=id/floor/base
	audits  []bus.AuditEntry
}

func (s *fakeStore) ModelRecords(_ context.Context, profile string) (*bus.ModelYes, *bus.ModelFollow, error) {
	if s.readErr != nil {
		return nil, nil, s.readErr
	}
	return s.yes[profile], s.fol[profile], nil
}

func (s *fakeStore) PutModelFollow(_ context.Context, profile string, f bus.ModelFollow) error {
	if s.putErr != nil {
		return s.putErr
	}
	s.puts = append(s.puts, profile+"="+f.ID+"/"+f.Floor+"/"+f.Base)
	if s.fol == nil {
		s.fol = map[string]*bus.ModelFollow{}
	}
	s.fol[profile] = &f
	return nil
}

func (s *fakeStore) AuditAfter(_ context.Context, e bus.AuditEntry) { s.audits = append(s.audits, e) }

// model-follow §4, §6 (step 3): roles launch reads the profile's two records
// from the project's bus, writes modelfollow on followed only, and one
// model-follow audit line whenever something moved, held, ran stale, fell
// back or was refused; a dry run writes nothing; a bus it cannot reach, or
// records it cannot read, decide from the floor and still launch.
func TestLaunchFollowRecordsOnTheBus(t *testing.T) {
	f := newLaunchFixture(t)
	body := "schema_version = 2\n[defaults]\nprofile = \"main\"\n" +
		"[profiles.main]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[profiles.fb]\nclient = \"kimi-cli\"\nprovider = \"other\"\nmodel = \"fb-model\"\n" +
		"[roles.coder]\ntier = \"boot\"\nskills = [\"test-skill\"]\n%s"
	load := func(extra string) *Manifest {
		must(t, os.WriteFile(f.manifest, []byte(strings.Replace(body, "%s", extra, 1)), 0o644))
		m, err := Load(f.manifest)
		must(t, err)
		return m
	}
	oldTable, oldOpen := ModelTable, OpenFollowStore
	t.Cleanup(func() { ModelTable, OpenFollowStore = oldTable, oldOpen })
	table := func(ids ...string) {
		tbl := gtable(ids...)
		tbl.Providers["google"].ReadAt = time.Now().UnixMilli()
		ModelTable = func() (*models.Table, error) { return tbl, nil }
	}
	var st *fakeStore
	opened, closed := []string{}, 0
	OpenFollowStore = func(project string) (FollowStore, func(), error) {
		opened = append(opened, project)
		return st, func() { closed++ }, nil
	}
	const floor = "gemini-4-hydrogen-high"
	run := func(m *Manifest, env ...string) (string, string, error) {
		t.Helper()
		_, e, err := f.launch(m, "coder", env...)
		model := ""
		for i, a := range f.execed {
			if a == "--model" && i+1 < len(f.execed) {
				model = f.execed[i+1]
			}
		}
		return model, e, err
	}
	audit := func(outcome, detail string) []bus.AuditEntry {
		return []bus.AuditEntry{bus.ModelFollowAudit("coder", "main", outcome, detail)}
	}
	same := func(got, want []bus.AuditEntry) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	m := load("")

	// The person's yes to a new generation is the base; what follows it runs,
	// and is recorded over today's floor and that base.
	st = &fakeStore{yes: map[string]*bus.ModelYes{"main": {ID: "gemini-5-helium-high", Floor: floor}}}
	table(floor, "gemini-5-helium-high", "gemini-5.1-helium-high")
	if got, e, err := run(m); err != nil || got != "gemini-5.1-helium-high" {
		t.Fatalf("followed from the yes: %q %v %s", got, err, e)
	}
	if want := []string{"main=gemini-5.1-helium-high/" + floor + "/gemini-5-helium-high"}; strings.Join(st.puts, ",") != strings.Join(want, ",") {
		t.Fatalf("modelfollow writes %q, want %q", st.puts, want)
	}
	if want := audit("followed", "followed gemini-5-helium-high → gemini-5.1-helium-high"); !same(st.audits, want) {
		t.Fatalf("audit %+v, want %+v", st.audits, want)
	}
	if strings.Join(opened, ",") != "demo" || closed != 1 {
		t.Fatalf("store opened %q, closed %d", opened, closed)
	}

	// The next launch starts from the recorded id: nothing follows it now,
	// nothing moved, nothing written.
	st.puts, st.audits = nil, nil
	if got, _, err := run(m); err != nil || got != "gemini-5.1-helium-high" || st.puts != nil || st.audits != nil {
		t.Fatalf("from the record: %q %v, writes %q, audits %+v", got, err, st.puts, st.audits)
	}

	// A proposal is held: audited, no record.
	st = &fakeStore{}
	table(floor, "gemini-5-helium-high")
	if got, _, err := run(m); err != nil || got != floor || st.puts != nil || !same(st.audits, audit("held", "held "+floor+" (gemini-5-helium-high: new generation)")) {
		t.Fatalf("held: %q %v, writes %q, audits %+v", got, err, st.puts, st.audits)
	}

	// The floor gone, only a proposal, no fallback profile: refused, audited
	// as refused before the launch fails.
	st = &fakeStore{}
	table("gemini-5-helium-high")
	if _, _, err := run(m); err == nil || st.puts != nil || !same(st.audits, audit("refused", "refused: "+floor+" gone, only gemini-5-helium-high listed")) {
		t.Fatalf("refused: %v, writes %q, audits %+v", err, st.puts, st.audits)
	}

	// With a fallback profile: the fallback runs, the line says so.
	mfb := load("fallback_profiles = [\"fb\"]\n")
	st = &fakeStore{}
	if got, _, err := run(mfb); err != nil || got != "fb-model" || !same(st.audits, audit("fallback", "fallback: "+floor+" gone, only gemini-5-helium-high listed")) {
		t.Fatalf("fallback: %q %v, audits %+v", got, err, st.audits)
	}

	// A table that cannot say: stale, audited.
	st = &fakeStore{}
	ModelTable = func() (*models.Table, error) { return nil, errors.New("no table") }
	if got, _, err := run(m); err != nil || got != floor || !same(st.audits, audit("stale", "stale: ran "+floor)) {
		t.Fatalf("stale: %q %v, audits %+v", got, err, st.audits)
	}

	// A dry run reads the records and writes nothing.
	st = &fakeStore{yes: map[string]*bus.ModelYes{"main": {ID: "gemini-5-helium-high", Floor: floor}}}
	table(floor, "gemini-5-helium-high", "gemini-5.1-helium-high")
	out, _, err := f.launch(m, "coder", "AGENT_LAUNCH_DRYRUN=1")
	if err != nil || !strings.HasPrefix(out, "kimi --model gemini-5.1-helium-high ") || st.puts != nil || st.audits != nil {
		t.Fatalf("dry run: %q %v, writes %q, audits %+v", out, err, st.puts, st.audits)
	}

	// Records it cannot read: decided from the floor, said, still launched.
	st = &fakeStore{readErr: errors.New("NOPERM")}
	if got, e, err := run(m); err != nil || got != floor || !strings.Contains(e, "model-follow: records of main unreadable (NOPERM): decided from the floor") {
		t.Fatalf("unreadable records: %q %v %q", got, err, e)
	}

	// A modelfollow it cannot write: said; the launch runs what it decided.
	st = &fakeStore{putErr: errors.New("NOPERM")}
	table(floor, "gemini-4.1-hydrogen-high")
	if got, e, err := run(m); err != nil || got != "gemini-4.1-hydrogen-high" || !strings.Contains(e, "model-follow: modelfollow of main not recorded (NOPERM)") || len(st.audits) != 1 {
		t.Fatalf("unwritable record: %q %v %q, audits %+v", got, err, e, st.audits)
	}

	// No bus: decided from the floor, said, still launched.
	OpenFollowStore = func(string) (FollowStore, func(), error) { return nil, nil, errors.New("connection refused") }
	if got, e, err := run(m); err != nil || got != "gemini-4.1-hydrogen-high" || !strings.Contains(e, "model-follow: the bus is unreachable (connection refused): decided from the floor, no audit line") {
		t.Fatalf("no bus: %q %v %q", got, err, e)
	}
}

// Doctor and swap judge with the records the launch reads (foureyes r1 F1
// on step 2): a yes to a new generation moves the configured model.
func TestConfiguredModelReadsTheRecords(t *testing.T) {
	body := "schema_version = 2\n[defaults]\nprofile = \"fol\"\n" +
		"[profiles.fol]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[roles.a]\ntier = \"boot\"\n"
	m, err := Load(writeConfig(t, body))
	must(t, err)
	p, err := m.ResolveWith("a", "fol")
	must(t, err)
	tbl := gtable("gemini-4-hydrogen-high", "gemini-5-helium-high")
	recs := func(profile string) FollowRecords {
		if profile != "fol" {
			return FollowRecords{}
		}
		return FollowRecords{Yes: &ModelYes{ID: "gemini-5-helium-high", Floor: "gemini-4-hydrogen-high"}}
	}
	if run, why := m.ConfiguredModel("a", p, tbl, followNow, recs); run.Model != "gemini-5-helium-high" || why != "" {
		t.Fatalf("with the yes: %q %q", run.Model, why)
	}
	if run, _ := m.ConfiguredModel("a", p, tbl, followNow, nil); run.Model != "gemini-4-hydrogen-high" {
		t.Fatalf("no records: %q", run.Model)
	}
}
