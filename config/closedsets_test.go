package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// config-closed-sets §3.3: every closed set is declared in the registry, the
// file rule follows from it, and each key refuses what its old hand-written
// rule refused, with the same words.
var closedSetMessages = map[string]string{
	"sound.mode":                "want player, bell or off",
	"display.theme":             "want auto, dark or light",
	"display.icons":             "want off, nerd or agent-font",
	"display.graphs":            "want auto, block, braille or ascii",
	"display.rendering":         "want auto, fine or basic",
	"compose.at_path":           "want absolute or relative",
	"compose.context_key":       "want ctrl+o, ctrl+g or ctrl+k",
	"display.date_format":       "want relative (today 13:59), iso (2026-11-18 13:59) or clock12 (today 1:59 PM)",
	"updates.auto":              "want notify or install",
	"updates.drain":             "want ask or off",
	"dispatch.self_repair":      "want on, off or shadow (development mode only)", // was "(shadow in development mode only)"
	"services.manager":          "want auto, systemd, launchd or none",
	"delivery.forge":            "want auto, github, gitlab, bitbucket, none or local",
	"sentinel.reload":           "want on, propose or off",
	"delivery.single_approval":  "want off or small",
	"review.depth":              "want paths or off",
	"delivery.push_lock":        "want on or off",
	"delivery.same_provider_ok": "want off, docs or small",
	"broker.runtime":            "want docker or podman",
	"broker.new_projects":       "want native or redis",
	"broker.redis":              "want on or off",
	"broker.acl":                "want off or on",
	"backup.schedule":           "want off or daily",
	"notify.detail":             "want summary or full",
	"sound.events":              "want a list of: decision, prompt",
	"notify.events":             "want a list of: decision, stall, fail, blocked, prompt, for-you",
	"notify.quiet_exempt":       "want a list of: decision, stall, fail, blocked, prompt, for-you",
	// A key with Options and a rule of its own keeps its rule: optionsRule
	// would list every code and its label (foureyes F1).
	"person.language": "want an ISO 639-1 code in lower case: en, fr, de...",
}

func TestClosedSetsKeepTheirRule(t *testing.T) {
	for name, want := range closedSetMessages {
		k, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s: not in the registry", name)
		}
		opts := k.Choices()
		if len(opts) == 0 {
			t.Errorf("%s: no Options", name)
			continue
		}
		defaults := []string{k.Default.(string)}
		if k.List {
			defaults = SplitList(k.Default.(string))
		}
		for _, d := range defaults {
			if !slices.ContainsFunc(opts, func(o Option) bool { return o.Value == d }) {
				t.Errorf("%s: the default's %q is not an option", name, d)
			}
		}
		values := make([]any, len(opts))
		for i, o := range opts {
			values[i] = o.Value
		}
		if k.List {
			list := append([]any{}, values...)
			if got, why := k.file(list); why != "" || got != strings.Join(optionValues(opts), ",") {
				t.Errorf("%s: every option: %v %q", name, got, why)
			}
			if got, why := k.file([]any{}); why != "" || got != "" {
				t.Errorf("%s: the empty list: %v %q", name, got, why)
			}
			if _, why := k.file([]any{values[0], values[0]}); why != opts[0].Value+" twice" {
				t.Errorf("%s: an option twice: %q", name, why)
			}
			if _, why := k.file([]any{opts[0].Value + "x"}); why != want {
				t.Errorf("%s: a word that is no option: %q, want %q", name, why, want)
			}
			if _, why := k.file(opts[0].Value); why != want {
				t.Errorf("%s: a string, not a list: %q", name, why)
			}
			continue
		}
		for _, v := range values {
			if got, why := k.file(v); got != v || why != "" {
				t.Errorf("%s: %v refused: %v %q", name, v, got, why)
			}
		}
		for _, bad := range []any{opts[0].Value + "x", strings.ToUpper(opts[0].Value), "", true, int64(1)} {
			if _, why := k.file(bad); why != want {
				t.Errorf("%s: %#v: %q, want %q", name, bad, why, want)
			}
		}
	}
}

// openStringKeys are the String keys that take an open value, each with the
// kind of value it takes (config-closed-sets §3.2). A String key neither here
// nor declaring Options fails TestEveryStringKeyIsClosedOrListedOpen: a closed
// set is never added as free text without a reviewer reading this table.
var openStringKeys = map[string]string{
	"sound.quiet":                "a time window",
	"identity.as":                "a name",
	"person.name":                "a name",
	"updates.window":             "a time window",
	"notify.targets":             "target names from notify.toml (busmon's row offers them; config cannot read notify.toml)",
	"notify.quiet":               "a time window",
	"delivery.base":              "a branch",
	"start.team":                 "a team (roles.toml, checked by start)",
	"backup.dir":                 "a path",
	"delivery.never_small":       "an open list: path globs",
	"dispatch.background_ignore": "an open list: process names",
	"broker.reviewers":           "an open list: role names (a roles.toml checklist is out of scope)",
	"code_intel.roles":           "an open list: role names",
	"code_intel.read_only_roles": "an open list: role names",
	"backup.after_env":           "an open list: environment variable names",
	"limits.holder_memory_max":   "a size",
	"limits.holder_memory_high":  "a size",
	"limits.holder_swap_max":     "a size",
	"limits.holder_self_max":     "a size",
	"limits.agent_memory_max":    "a size",
	"limits.agent_swap_max":      "a size",
	"limits.command_memory":      "a size, or auto",
	"limits.command_slots":       "a number, or auto",
	"code_intel.backend_memory":  "a size",
	"attach.prefix":              "a key chord",
	"broker.image":               "an image reference",
	"backup.age_recipient":       "an age key",
	"backup.after_command":       "a command",
	"sound.file.<event>":         "an embedded sound's name, none, or a path (busmon's row offers the sounds)",
}

func TestEveryStringKeyIsClosedOrListedOpen(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range Keys {
		if k.Kind != String {
			continue
		}
		name := k.Name
		if strings.HasPrefix(name, "sound.file.") {
			name = "sound.file.<event>"
		}
		seen[name] = true
		_, open := openStringKeys[name]
		switch {
		case k.Options != nil && open:
			t.Errorf("%s: declares Options and is listed open", name)
		case k.Options == nil && !open:
			t.Errorf("%s: a String key with no Options and not in openStringKeys: declare its values, or list it open with the kind of its value", name)
		}
	}
	for name := range openStringKeys {
		if !seen[name] {
			t.Errorf("openStringKeys names %s, which is no String key", name)
		}
	}
}

// Guarded keys send data out or weaken a protection: a page never flips them
// with one key (config-closed-sets §3.4).
func TestGuardedKeys(t *testing.T) {
	want := []string{"dispatch.self_repair", "sentinel.reload", "delivery.forge", "broker.redis", "broker.acl", "notify.detail"}
	var got []string
	for _, k := range Keys {
		if k.Guarded {
			got = append(got, k.Name)
			if k.Options == nil {
				t.Errorf("%s: guarded with no Options", k.Name)
			}
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("guarded keys %v, want %v", got, want)
	}
}

func optionValues(opts []Option) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Value
	}
	return out
}

// A closed list refused by its rule (a hand edit: for-youwqwD) keeps its
// values for the page's checklist, which shows each unknown one before
// dropping it (config-closed-sets §3.4); the key still falls back. An open
// list or a single value keeps nothing, and a valid line is no refusal.
func TestRefusedListKeepsAClosedListsValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	text := "[notify]\nevents = [\"decision\", \"for-youwqwD\"]\ndetail = \"summaryx\"\nquiet_exempt = [\"fail\"]\ntargets = [\"bad name!\"]\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f := Load(path, "config.toml")
	if got := strings.Join(f.RefusedList("notify.events"), ","); got != "decision,for-youwqwD" {
		t.Errorf("notify.events refused list %q", got)
	}
	if f.Has("notify.events") {
		t.Error("the refused line applies")
	}
	if !strings.Contains(fmt.Sprint(f.Warnings), "notify.targets") {
		t.Fatalf("notify.targets = [\"bad name!\"] is not refused: %v", f.Warnings)
	}
	// notify.targets is a list with no Options (an open set): its refused
	// line keeps nothing, as any other open list (backup.after_env…).
	for _, key := range []string{"notify.detail", "notify.quiet_exempt", "notify.targets"} {
		if got := f.RefusedList(key); got != nil {
			t.Errorf("%s: refused list %v, want none", key, got)
		}
	}
	var none *File
	if none.RefusedList("notify.events") != nil {
		t.Error("a nil file has a refused list")
	}
}
