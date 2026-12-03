package config

import (
	"slices"
	"testing"
)

// quota-settings §9.2: the Quotas group, after Services, holds the three
// default thresholds and every provider's own; the other quota keys stay in
// Services.
func TestQuotasGroup(t *testing.T) {
	if i := slices.Index(Groups, GroupQuotas); i < 0 || Groups[i-1] != GroupServices {
		t.Fatalf("Groups %v", Groups)
	}
	for _, name := range []string{"dispatch.quota_warn", "dispatch.quota_drain", "dispatch.quota_hold", "quota.openai.warn", "quota.deepseek.hold"} {
		k, ok := Lookup(name)
		if !ok || k.Group() != GroupQuotas {
			t.Errorf("%s: %v", name, k)
		}
	}
	for _, name := range []string{"dispatch.quota", "dispatch.quota_max_age", "dispatch.quota_long_hold", "quota.claude.probe"} {
		if k, _ := Lookup(name); k.Group() != GroupServices {
			t.Errorf("%s left Services: %s", name, k.Group())
		}
	}
	var in []string
	for _, k := range Keys {
		if k.Group() == GroupQuotas {
			in = append(in, k.Name)
		}
	}
	want := []string{"dispatch.quota_warn", "dispatch.quota_drain", "dispatch.quota_hold"}
	for _, p := range QuotaProviders {
		for _, l := range QuotaLevelNames {
			want = append(want, QuotaProviderKey(p, l))
		}
	}
	slices.Sort(in)
	slices.Sort(want)
	if !slices.Equal(in, want) {
		t.Fatalf("Quotas holds %v, want %v", in, want)
	}
}

// With is the file with one machine key set (or removed, nil) in memory:
// what the file would resolve after that write, the file itself unchanged;
// ProjectNames are its [project.<name>] tables.
func TestFileWithAndProjects(t *testing.T) {
	f := Load(writeConfig(t, "[dispatch]\nquota_warn = 80\n\n[project.demo]\ndispatch.quota_hold = 90\n\n[project.alpha.quota.openai]\nwarn = 70\n"), "config.toml")
	g := f.With("dispatch.quota_drain", 88.0)
	if !g.Has("dispatch.quota_drain") || f.Has("dispatch.quota_drain") {
		t.Fatal("With changed the file or did not set")
	}
	h := g.With("dispatch.quota_warn", nil)
	if h.Has("dispatch.quota_warn") || !g.Has("dispatch.quota_warn") {
		t.Fatal("With nil did not remove, or changed its source")
	}
	if v := ProjectValue(h, nil, "demo", "dispatch.quota_hold"); v.Value != 90.0 {
		t.Fatalf("a project's value lost: %+v", v)
	}
	if got := f.ProjectNames(); !slices.Equal(got, []string{"alpha", "demo"}) {
		t.Fatalf("ProjectNames %v", got)
	}
}
