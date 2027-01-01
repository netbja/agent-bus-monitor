package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/sound"
)

// The settings page (spec docs/superpowers/specs/2026-11-01-busmon-config-page-mockups.md):
// the registry's keys by group, one row each, saying what value applies and
// where it comes from, in agentbus config's words.

// settingFrom is where a row's value comes from, as the page draws it.
type settingFrom int

const (
	fromDefault   settingFrom = iota
	fromFile                  // config.toml
	fromElsewhere             // a flag, the env or busmon.toml: drawn muted
	fromRefused               // a value its rule refuses: drawn in the attention colour
)

// settingRow is one key on the page.
type settingRow struct {
	Key      string
	From     settingFrom
	Set      bool // config.toml sets it to other than its default: marked •
	Label    string
	Value    string // the value that applies, in the person's words
	Source   string
	Editable bool // the page may write it: nothing above config.toml sets it
	// PersonOnly is a person's own setting (backup.after_*): shown, never
	// written here (edit config.toml yourself).
	PersonOnly bool
	InFile     bool // config.toml's line is the one that applies or is refused: d may unset it
	// FileHeld: config.toml holds a line for the key, whatever applies above
	// it (a flag, the env): D removes it (reviewer-codex).
	FileHeld bool
	// AfterUnset is what applies once config.toml's line is gone ("busmon.toml's
	// light", "the default auto"): d's confirmation names it (spec).
	AfterUnset string
	Default    string // the default, in the person's words (the detail zone)
	ReadBy     string // who reads it (the registry's words)
	Applies    string // when a change applies (settings-read-when)
	Kind       config.Kind
	List       bool
	// Note, when set, is the row's help, said instead of its kind's or its
	// key's (single-approval's per-project rows).
	Note string
	// Choices are the values ←→ picks among when they depend on the
	// settings (dispatch.self_repair's shadow, in development mode only);
	// nil = the key's Options (rowChoices).
	Choices []string
	// Items are a list key's values as config.toml holds them, its refused
	// closed list's included (a hand edit's for-youwqwD), for the checklist.
	Items []string
}

// settingGroup is one group's rows, in the registry's order.
type settingGroup struct {
	Group config.Group
	Rows  []settingRow
	Quota *quotaTable // the Quotas group, drawn as one table (quota_table.go)
}

// settingLabels are the page's words for a key; one missing reads as the key.
var settingLabels = map[string]string{
	"display.theme": "Theme", "display.confirm_quit": "Ask before q quits", "display.icons": "Icons", "display.graphs": "Sparklines (old)", "display.rendering": "Rendering", "display.limit": "Activity lines at start", "display.idle_hint_after": "Idle? hint after", "display.bg_warn_after": "bgN badge warns after", "display.idle_view_after": "Screensaver (idle view) after", "board.no_accept_after": "Alert: no acceptance after", "board.no_reply_after": "Alert: no reply after", "board.stall_after": "Stalled after", "compose.at_path": "@ inserts paths as", "compose.context_key": "Context chip key", "input.enter_sends": "Enter sends", "display.date_format": "Date format", "display.follow": "Activity auto-scroll", "display.animations": "Board animations", "chat.width": "Chat width (% of the screen)", "chat.timestamps": "Chat times", "chat.backgrounds": "Chat backgrounds", "chat.history_days": "Chat history (days)", "display.follow_resume_after": "Back to auto-scroll after", "attach.prefix": "Attach prefix key", "attach.bar": "Way out on the last row",
	"waiting.fade": "Fade and slide", "waiting.popup_after": "Reminder after", "waiting.snooze": "Reminder snooze",
	"sound.mode": "Sounds", "sound.volume": "Sound volume", "sound.events": "Events that sound", "sound.quiet": "Quiet hours for sounds",
	"sound.file.decision": "Sound: a decision for you", "sound.file.prompt": "Sound: a pane on its prompt",
	"waiting.bell": "Bell", "busmon.propose_team_start": "Propose starting the team", "dispatch.focus_notice": "Focused pane notice after", "updates.check": "Update check", "updates.auto": "Automatic update", "updates.window": "Automatic update window", "updates.max_wait": "Tell master after waiting", "updates.drain": "Move agents after an update", "updates.drain_timeout": "Agent move time limit", "identity.as": "Your name on the bus", "person.name": "Your name", "person.language": "Your language", "start.team": "Default team", "code_intel.enabled": "Code intelligence", "code_intel.roles": "Code intelligence roles",
	"sentinel.reload":      "Auto-restart on update",
	"broker.redis":         "Redis on this machine",
	"dispatch.self_repair": "Self-repair", "dispatch.self_repair_every": "Self-repair at most once per", "dispatch.self_repair_per_day": "Self-repairs a day per agent", "dispatch.auto_pop_live_max": "Auto-pop: pops running at most",
	"services.start_at_login": "Start services at login", "dev": "Development mode",
	"notify.on": "Send notifications", "notify.targets": "Targets", "notify.events": "Events", "notify.detail": "Detail",
	"notify.delay": "Delay", "notify.max_per_hour": "At most per hour", "notify.quiet": "Quiet hours", "notify.quiet_exempt": "Sent in quiet hours",
	"projects.delete_files": "Delete also its template and worktrees", "projects.delete_backups": "Delete also its backups",
	"board.wip_limit":      "Requests per agent at once (wip limit)",
	"backup.after_command": "Command after each backup", "backup.after_env": "Variables it keeps", "backup.after_timeout": "Its time limit",
	"backup.dir":               "Destination folder", // backup-dest-folder
	"delivery.single_approval": "One approval for a small change", "delivery.small_max_lines": "Small: lines at most",
	"delivery.small_max_files": "Small: files at most", "delivery.never_small": "Never small (globs added)", "delivery.same_provider_ok": "One approval of the author's provider",
}

// settingOnPage: the Backup group shows its person-only keys, read-only
// (backup spec), and the destination folder, edited here (backup-dest-folder);
// Services only servicesOnPage; every key of the other groups shows.
func settingOnPage(k *config.Key) bool {
	switch k.Group() {
	case config.GroupBackup:
		return k.PersonOnly || k.Name == "backup.dir"
	case config.GroupServices:
		return servicesOnPage[k.Name]
	}
	return true
}

// servicesOnPage are the Services keys the page shows: auto-reload's, and
// self-repair's (the person: the mode, the budgets and the login option).
var servicesOnPage = map[string]bool{"sentinel.reload": true, "dispatch.self_repair": true, "dispatch.self_repair_every": true,
	"dispatch.self_repair_per_day": true, "services.start_at_login": true, "dev": true, "dispatch.auto_pop_live_max": true,
	"delivery.base":   true, // with the project's own above it (delivery-base-ui §2: projectBaseRows)
	"board.wip_limit": true, // the person's alone, set here (wip-limit r2 §3.3)
	// the person's, with this project's own above each (code-intel-busmon-toggle: projectCodeIntelRows)
	"code_intel.enabled": true, "code_intel.roles": true,
	// single-approval's, per project, shown read-only (step 3b: projectDeliveryRows)
	"delivery.single_approval": true, "delivery.small_max_lines": true, "delivery.small_max_files": true,
	"delivery.never_small": true, "delivery.same_provider_ok": true,
	"broker.redis": true} // off once no project is left there (redisLeft)

// settingFlags are the flags above a key's env: busmon's own, read-only here.
var settingFlags = map[string]string{"display.theme": "busmon --theme", "display.limit": "busmon --limit", "identity.as": "busmon --as"}

// settingsGroups resolves the keys of groups as busmon does (flag, env,
// config.toml, busmon.toml, the default) and lays out one row each.
func settingsGroups(getenv func(string) string, flags settingsFlags, groups []config.Group) []settingGroup {
	cfg := config.Load(config.Path(getenv), "config.toml")
	legacy := config.LoadLegacy(config.LegacyPath(getenv), "busmon.toml")
	r := config.Resolver{Getenv: getenv, Files: []*config.File{cfg, legacy}}
	below := config.Resolver{Getenv: getenv, Files: []*config.File{legacy}} // without config.toml
	refused := map[string]int{}                                             // config.toml's refused lines, by key
	for _, w := range cfg.Warnings {
		if w.Key != "" {
			refused[w.Key] = w.Line
		}
	}
	flagged := map[string]any{}
	if flags.Theme != "" {
		flagged["display.theme"] = flags.Theme
	}
	if flags.LimitSet {
		flagged["display.limit"] = flags.Limit
	}
	if flags.As != "" {
		flagged["identity.as"] = flags.As
	}
	var out []settingGroup
	readers := quotaReaders(getenv)
	for _, g := range groups {
		sg := settingGroup{Group: g}
		for _, k := range settingKeys(cfg) {
			if k.Group() != g || !settingOnPage(k) {
				continue
			}
			row := settingRow{Key: k.Name, Label: settingLabels[k.Name], Editable: !k.PersonOnly, PersonOnly: k.PersonOnly}
			if l := quotaSettingLabel(k.Name, readers); l != "" {
				row.Label = l
			}
			if row.Label == "" {
				row.Label = k.Name
			}
			res := r.Get(k.Name)
			value := res.Value
			switch v, isFlag := flagged[k.Name]; {
			case isFlag:
				row.From, row.Source, row.Editable, value = fromElsewhere, "flag "+settingFlags[k.Name], false, v
			case res.Invalid && res.Source == "config.toml": // a DevOnly value outside dev: the person may set it here
				row.From, row.Source, row.InFile = fromRefused, fmt.Sprintf("config.toml line %d refused", res.Line), true
			case res.Invalid:
				row.From, row.Source, row.Editable = fromRefused, res.Source+" refused", false
			case res.Source != "default" && res.Source != "config.toml" && res.Source != "busmon.toml":
				row.From, row.Source, row.Editable = fromElsewhere, res.Source, false // the env: only unsetting it lets a file apply
			case refused[k.Name] > 0:
				row.From, row.Source, row.InFile = fromRefused, fmt.Sprintf("config.toml line %d refused", refused[k.Name]), true
			case res.Source == "config.toml":
				row.From, row.Source, row.InFile = fromFile, "config.toml", true
				row.Set = config.Format(value) != config.Format(k.Default)
			case res.Source == "busmon.toml":
				row.From, row.Source = fromElsewhere, "busmon.toml (legacy)"
			default:
				row.From, row.Source = fromDefault, "default"
			}
			row.Default, row.ReadBy, row.Kind, row.List = settingValue(k, k.Default), k.ReadBy, k.Kind, k.List
			row.Applies = k.Applies().String()
			if k.Name == "dispatch.self_repair" {
				row.Choices = selfRepairChoices(r.Bool("dev"))
			}
			row.FileHeld = cfg.Has(k.Name) || refused[k.Name] > 0
			row.Value = settingValue(k, value)
			if k.List {
				row.Items = listItems(value)
				if raw := cfg.RefusedList(k.Name); raw != nil && row.From == fromRefused {
					row.Items = raw
				}
			}
			switch after := below.Get(k.Name); after.Source {
			case "default":
				row.AfterUnset = "the default " + settingValue(k, after.Value)
			case "busmon.toml":
				row.AfterUnset = "busmon.toml's " + settingValue(k, after.Value)
			default:
				row.AfterUnset = after.Source + "'s " + settingValue(k, after.Value)
			}
			sg.Rows = append(sg.Rows, row)
		}
		out = append(out, sg)
	}
	return out
}

// settingValue is v in the person's words: on/off, a duration as written, 0
// as off where the key reads it so, display.limit at or below 0 as all.
func settingValue(k *config.Key, v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "on"
		}
		return "off"
	case time.Duration:
		if x == 0 {
			return "off"
		}
	case int:
		if k.Name == "display.limit" && x <= 0 {
			return "all" // busmon's backfill replays all history for limit <= 0
		}
	case string:
		if event, ok := strings.CutPrefix(k.Name, "sound.file."); ok && x == "" { // busmon-sounds: unset plays its kind's default
			if d := sound.DefaultFile(event); d != "" {
				return d + " (default)"
			}
			return "none (no " + sound.Family(event) + " sound embedded)"
		}
		if x == "" {
			return "none"
		}
		if k.List {
			return strings.ReplaceAll(x, ",", ", ")
		}
	}
	return config.Format(v)
}

// listItems are a list value's items ("a,b", the resolver's form).
func listItems(v any) []string {
	out := []string{}
	if s, ok := v.(string); ok {
		for _, it := range strings.Split(s, ",") {
			if it = strings.TrimSpace(it); it != "" {
				out = append(out, it)
			}
		}
	}
	return out
}

// selfRepairChoices: shadow is offered in development mode only (4.5).
func selfRepairChoices(dev bool) []string {
	if dev {
		return []string{"on", "off", "shadow"}
	}
	return []string{"on", "off"}
}

// choiceMax is the most values ←→ cycles among; a longer fixed list
// (person.language) opens as a filtered list (config-closed-sets §3.4).
const choiceMax = 6

// rowChoices are the values ←→ picks among for r: its own (self-repair's,
// shadow in development mode only), else its key's Options when they are
// few and the key is no list (a list's checklist is its own editor); nil
// when it has none.
func rowChoices(r settingRow) []string {
	if r.Choices != nil {
		return r.Choices
	}
	k, ok := config.Lookup(r.Key)
	if !ok || k.List {
		return nil
	}
	opts := k.Choices()
	if len(opts) == 0 || len(opts) > choiceMax {
		return nil
	}
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Value
	}
	return out
}
