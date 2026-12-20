package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/quota"
)

// Quota in busmon (v0.13, spec §8): one gauge per provider in the header, its
// tightest window first, the pace as display only, and "held" on the agents of
// a provider the dispatcher holds.

// quotaMaxAge: older readings are shown with "?" (the policy ignores them).
const quotaMaxAge = 30 * time.Minute

// providerLabels name providers the way people call the tool.
var providerLabels = map[string]string{"anthropic": "claude", "openai": "codex", "xai": "grok", "moonshot": "kimi", "google": "gemini"}

func providerLabel(p string) string {
	if l, ok := providerLabels[p]; ok {
		return l
	}
	return p
}

// quotaHolds turns {p}:quota marks into provider → hold reset.
func quotaHolds(marks map[string]string) map[string]int64 {
	out := map[string]int64{}
	for k, v := range marks {
		if p, ok := strings.CutPrefix(k, "hold:"); ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				out[p] = n
			}
		}
	}
	return out
}

// quotaDrainOf is the provider whose quota drains run, "" when the run is
// not draining for a quota (busmon-quota-hold-mark).
func quotaDrainOf(run *bus.RunRecord) string {
	if run == nil || run.State != bus.RunDraining {
		return ""
	}
	p, ok := strings.CutPrefix(run.Why, "quota:")
	if !ok {
		return ""
	}
	return p
}

// quotaMarks is the header's word for a quota that stops the team
// (busmon-quota-hold-mark, the person 2026-12-15): one mark per held
// provider, "‖ held by quota claude 96% · resets 14:00", and the run's
// quota drain, "‖ drained by quota claude 91% · resets 14:00 (no new task)",
// unless its provider is held already. The use and the reset are the held
// window's (the hold's reset), else the tightest window's; a provider with no
// reading is named alone. Not animated: it reads what the poller read.
func quotaMarks(holds map[string]int64, drain string, budgets map[string]bus.BudgetSnapshot, now time.Time) []Line {
	var out []Line
	names := make([]string, 0, len(holds))
	for p := range holds {
		names = append(names, p)
	}
	sort.Strings(names)
	isHeld := map[string]bool{}
	for _, p := range names {
		until, ok := held(holds, p, now)
		if !ok {
			continue
		}
		isHeld[p] = true
		text := GlyphPause + " held by quota " + Preview(providerLabel(p))
		if w, ok := heldWindow(budgets[p], until); ok {
			text += fmt.Sprintf(" %.0f%%", w.UsedPct)
		}
		out = append(out, Line{{Text: text + " " + GlyphNone + " resets " + until.Local().Format("15:04"), Role: RoleError, Bold: true}})
	}
	if drain != "" && !isHeld[drain] {
		text := GlyphPause + " drained by quota " + Preview(providerLabel(drain))
		var seen []bus.BudgetWindow
		for _, w := range orderedQuotaWindows(budgets[drain].Windows, now) {
			if !windowUnobserved(w) {
				seen = append(seen, w)
			}
		}
		if w, ok := tightestWindow(seen, now); ok {
			text += fmt.Sprintf(" %.0f%% ", w.UsedPct) + GlyphNone + " resets " + time.Unix(w.ResetsAt, 0).Local().Format("15:04")
		}
		out = append(out, Line{{Text: text + " (no new task)", Role: RoleAttention, Bold: true}})
	}
	return out
}

// heldWindow is b's window the hold until names (its reset read a few
// seconds off is the same window), when it was observed.
func heldWindow(b bus.BudgetSnapshot, until time.Time) (bus.BudgetWindow, bool) {
	for _, w := range b.Windows {
		if quota.SameReset(w.ResetsAt, until.Unix()) && !windowUnobserved(w) {
			return w, true
		}
	}
	return bus.BudgetWindow{}, false
}

// held: the agent's provider is held by the dispatcher right now.
func held(holds map[string]int64, provider string, now time.Time) (time.Time, bool) {
	r, ok := holds[provider]
	if !ok || provider == "" || !time.Unix(r, 0).After(now) {
		return time.Time{}, false
	}
	return time.Unix(r, 0), true
}

// tightestWindow is the window closest to its limit among those whose reset
// is ahead; ok is false when none.
func tightestWindow(ws []bus.BudgetWindow, now time.Time) (bus.BudgetWindow, bool) {
	var best bus.BudgetWindow
	ok := false
	for _, w := range ws {
		if !time.Unix(w.ResetsAt, 0).After(now) {
			continue
		}
		if !ok || w.UsedPct > best.UsedPct {
			best, ok = w, true
		}
	}
	return best, ok
}

// quotaSeg shows both account windows where there is room. Wide uses one
// compact bar for short windows and a 10-cell bar for longer ones; medium
// shows percentages only; narrow keeps the tightest window.
func quotaSeg(provider string, b bus.BudgetSnapshot, holdUntil time.Time, isHeld bool, pace map[string]string, now time.Time, tier Tier, bars barView) Line {
	return quotaSegOf(provider, b, holdUntil, isHeld, pace, now, tier, bars, false)
}

// quotaSegOf is quotaSeg; busiest keeps only the window closest to its limit
// at every tier, as narrow does (usage-cards: the header's fallback when both
// windows do not fit).
func quotaSegOf(provider string, b bus.BudgetSnapshot, holdUntil time.Time, isHeld bool, pace map[string]string, now time.Time, tier Tier, bars barView, busiest bool) Line {
	if b.Unlimited {
		return nil
	}
	name := Preview(providerLabel(provider))
	pr := providerRole(provider, RoleMuted) // the provider's own colour on its label, never on the fill
	if b.Unknown {
		return Line{{Text: name, Role: pr}, {Text: " ?", Role: RoleMuted}} // a hold is the quota mark's (quotaMarks)
	}
	windows := orderedQuotaWindows(b.Windows, now)
	if tier == TierNarrow || busiest {
		w, ok := tightestWindow(freshWindows(b, now), now)
		if !ok {
			w, ok = tightestWindow(windows, now)
		}
		if !ok {
			return Line{{Text: name, Role: pr}, {Text: " ?", Role: RoleMuted}}
		}
		windows = []bus.BudgetWindow{w}
	}
	if len(windows) == 0 {
		return Line{{Text: name, Role: pr}, {Text: " ?", Role: RoleMuted}} // a hold is the quota mark's (quotaMarks)
	}
	l := Line{{Text: name, Role: pr}, {Text: " ", Role: RoleMuted}}
	for i, w := range windows {
		if i > 0 {
			l = append(l, Seg{Text: " " + glyphVertical + " ", Role: RoleMuted})
		}
		aged := windowAged(w, b, now)
		holdsWindow := isHeld && quota.SameReset(w.ResetsAt, holdUntil.Unix()) // a reset read a few seconds off is the held window
		role := budgetRole(w.UsedPct) // an aged reading keeps its level colour and says its age (usage-bars)
		if holdsWindow {
			role = RoleError
		}
		l = append(l, Seg{Text: Preview(windowLabel(w)) + " ", Role: RoleMuted})
		if windowUnobserved(w) { // unknown, never a 0 % bar
			l = append(l, Seg{Text: "?", Role: RoleMuted})
			continue
		}
		if tier == TierWide {
			cells := quotaBarCells(w)
			l = append(l, bars.thin(barKey(provider, w.Name), w.UsedPct, windowElapsedPct(w, now), cells, role)...)
			l = append(l, Seg{Text: " "})
		}
		l = append(l, Seg{Text: fmt.Sprintf("%.0f%%", w.UsedPct), Role: role})
		if aged {
			l = append(l, Seg{Text: " " + GlyphNone + " " + windowAge(w, b, now), Role: RoleMuted})
		}
		if !holdsWindow && !aged && pace[quotaWindowKey(provider, w)] != "" {
			l = append(l, Seg{Text: " " + pace[quotaWindowKey(provider, w)], Role: RoleMuted})
		}
	}
	return l
}

func windowLabel(w bus.BudgetWindow) string {
	switch w.Name {
	case "weekly":
		return "7d"
	case "session":
		return "5h"
	default:
		return w.Name
	}
}

func quotaBarCells(w bus.BudgetWindow) int {
	if minutes := windowMinutes(w); minutes > 0 && minutes <= 6*60 {
		return 5
	}
	return 10
}

func orderedQuotaWindows(ws []bus.BudgetWindow, now time.Time) []bus.BudgetWindow {
	out := make([]bus.BudgetWindow, 0, len(ws))
	for _, w := range ws {
		if time.Unix(w.ResetsAt, 0).After(now) {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Minutes > 0 && b.Minutes > 0 && a.Minutes != b.Minutes {
			return a.Minutes < b.Minutes
		}
		if (a.Minutes > 0) != (b.Minutes > 0) {
			return a.Minutes > 0
		}
		if a.ResetsAt != b.ResetsAt {
			return a.ResetsAt < b.ResetsAt
		}
		return windowLabel(a) < windowLabel(b)
	})
	return out
}

// quotaWindowKey is a provider window's key, without its reset: a reset read
// a few seconds off is the same window (quota-repeat), so the pace sample
// keeps the reset it started on and starts over on another window's.
func quotaWindowKey(provider string, w bus.BudgetWindow) string {
	return provider + "|" + w.Name
}

// paceTracker remembers, per provider window, the first reading busmon saw,
// to estimate the time left at the current pace. Display only: the
// dispatcher never acts on it.
type paceTracker struct {
	first map[string]paceSample
	last  map[string]string // provider|window → "~25m"
}

type paceSample struct {
	pct   float64
	at    time.Time
	reset int64 // the window's reset when the sample was taken
}

func (p *paceTracker) observe(budgets map[string]bus.BudgetSnapshot, now time.Time) {
	if p.first == nil {
		p.first, p.last = map[string]paceSample{}, map[string]string{}
	}
	active := map[string]bool{}
	for prov, b := range budgets {
		if b.Unlimited || b.Unknown {
			continue
		}
		for _, w := range orderedQuotaWindows(b.Windows, now) {
			key := quotaWindowKey(prov, w)
			if windowAged(w, b, now) {
				delete(p.first, key)
				delete(p.last, key)
				continue
			}
			active[key] = true
			f, seen := p.first[key]
			if !seen || !quota.SameReset(f.reset, w.ResetsAt) || w.UsedPct < f.pct {
				p.first[key] = paceSample{w.UsedPct, now, w.ResetsAt}
				delete(p.last, key)
				continue
			}
			dt := now.Sub(f.at)
			if dt < 5*time.Minute || w.UsedPct <= f.pct {
				delete(p.last, key)
				continue
			}
			rate := (w.UsedPct - f.pct) / dt.Minutes() // % per minute
			left := time.Duration((100-w.UsedPct)/rate) * time.Minute
			if left > 0 && time.Unix(w.ResetsAt, 0).After(now.Add(left)) {
				p.last[key] = "~" + compactDur(left)
			} else {
				delete(p.last, key)
			}
		}
	}
	for key := range p.first {
		if !active[key] {
			delete(p.first, key)
			delete(p.last, key)
		}
	}
}

// windowAged: the window's own observation (else the reading's) is missing or
// older than quotaMaxAge.
// windowUnobserved: the window was never read (no observation, 0 %), so it
// is unknown, never 0 %: the header and the U page show `?`, and it has no
// bar to slide (barTargets).
func windowUnobserved(w bus.BudgetWindow) bool { return w.ObservedAt == 0 && w.UsedPct == 0 }

// quotaRoomyWidth is the header width from which a provider's 0% secondary
// windows show (busmon-agy-p1 item 5, the person: "hide 0% secondary quota
// windows when tight"; his header at about 190 cells was tight).
const quotaRoomyWidth = 200

// withoutZeroSecondary is b without the windows at 0% that are not its first
// (orderedQuotaWindows'): the first stays, and so does a window with no
// reading yet (its "?" is not a 0%).
func withoutZeroSecondary(b bus.BudgetSnapshot, now time.Time) bus.BudgetSnapshot {
	ordered := orderedQuotaWindows(b.Windows, now)
	if len(ordered) == 0 {
		return b
	}
	first := ordered[0].Name
	out := make([]bus.BudgetWindow, 0, len(b.Windows))
	for _, w := range b.Windows {
		if w.Name == first || windowUnobserved(w) || fmt.Sprintf("%.0f", w.UsedPct) != "0" { // what the header prints (%.0f rounds 0.5 to even: "0")
			out = append(out, w)
		}
	}
	b.Windows = out
	return b
}

// quotaAllUnknown: the provider shows no reading at all, only "?" (the
// dispatcher, which reads them, may be down: unknownWhy).
func quotaAllUnknown(b bus.BudgetSnapshot, now time.Time) bool {
	if b.Unlimited {
		return false
	}
	for _, w := range orderedQuotaWindows(b.Windows, now) {
		if !windowUnobserved(w) {
			return b.Unknown
		}
	}
	return true
}

// windowAge is how old an aged window's reading is, "?" when it has none.
func windowAge(w bus.BudgetWindow, b bus.BudgetSnapshot, now time.Time) string {
	obs := w.ObservedAt
	if obs == 0 {
		obs = b.ObservedAt
	}
	if obs == 0 {
		return "?"
	}
	return humanAge(now.Sub(time.UnixMilli(obs)))
}

func windowAged(w bus.BudgetWindow, b bus.BudgetSnapshot, now time.Time) bool {
	obs := w.ObservedAt
	if obs == 0 {
		obs = b.ObservedAt
	}
	return obs == 0 || now.Sub(time.UnixMilli(obs)) > quotaMaxAge
}

// quotaDetail is the account-scope quota row in an agent's detail. Windows
// are shared by every agent using this provider's account.
func quotaDetail(provider string, b bus.BudgetSnapshot, has bool, holdUntil time.Time, isHeld bool, now time.Time) []Line {
	var bd body
	bd.text("\n").seg(RoleAccent, "Quota").text("\n")
	if provider == "" {
		bd.seg(RoleMuted, "Account  provider not recorded (launched before v0.13): never held").text("\n")
		return bd.Lines()
	}
	label := Preview(providerLabel(provider))
	switch {
	case !has:
		bd.seg(RoleMuted, "Account  "+label+": no reading published (agentbus quota)").text("\n")
		return bd.Lines()
	case b.Unlimited:
		bd.seg(RoleMuted, "Account  "+label+": unlimited (shared by every agent using this provider)").text("\n")
		return bd.Lines()
	case b.Unknown || len(b.Windows) == 0:
		if isHeld {
			bd.seg(RoleMuted, "Account  "+label+": reading unknown now (shared by every agent using this provider)").text("\n")
			bd.seg(RoleAttention, "still held by the dispatcher until "+holdUntil.Local().Format("15:04")+" (the reset it recorded): not woken").text("\n")
		} else {
			bd.seg(RoleMuted, "Account  "+label+": unknown - never holds (shared by every agent using this provider)").text("\n")
		}
		return bd.Lines()
	}
	windows := append([]bus.BudgetWindow(nil), b.Windows...)
	sort.SliceStable(windows, func(i, j int) bool {
		if windows[i].Minutes > 0 && windows[j].Minutes > 0 && windows[i].Minutes != windows[j].Minutes {
			return windows[i].Minutes < windows[j].Minutes
		}
		if windows[i].ResetsAt != windows[j].ResetsAt {
			return windows[i].ResetsAt < windows[j].ResetsAt
		}
		return windowLabel(windows[i]) < windowLabel(windows[j])
	})
	matchedHold := false
	var parts []string
	for _, w := range windows {
		reset := "reset past"
		if d := time.Unix(w.ResetsAt, 0).Sub(now); d > 0 {
			reset = "resets " + time.Unix(w.ResetsAt, 0).Local().Format("Mon 15:04") + " (in " + compactDur(d) + ")"
		}
		part := fmt.Sprintf("%s %.0f%% (%s)", windowLabel(w), w.UsedPct, reset)
		if windowAged(w, b, now) {
			part += " ?"
		}
		if isHeld && quota.SameReset(w.ResetsAt, holdUntil.Unix()) {
			part += " held"
			matchedHold = true
		}
		parts = append(parts, part)
	}
	account := "Account  " + label + ": " + strings.Join(parts, " "+GlyphNone+" ") + " (shared by every agent using this provider)"
	bd.seg(RoleText, account).text("\n")
	if b.Source != "" {
		bd.seg(RoleMuted, "source: "+Preview(b.Source)).text("\n")
	}
	if isHeld && !matchedHold {
		bd.seg(RoleAttention, "held by the dispatcher until "+holdUntil.Local().Format("15:04")+": not woken").text("\n")
	} else if isHeld {
		bd.seg(RoleAttention, "held by the dispatcher until "+holdUntil.Local().Format("15:04")+": not woken").text("\n")
	}
	return bd.Lines()
}

// freshWindows: the windows observed within quotaMaxAge.
func freshWindows(b bus.BudgetSnapshot, now time.Time) []bus.BudgetWindow {
	var out []bus.BudgetWindow
	for _, w := range b.Windows {
		if !windowAged(w, b, now) {
			out = append(out, w)
		}
	}
	return out
}

// loginHoldOf is agent's login hold in the {p}:quota marks: the expiry (Unix
// ms) of hold-login:<agent>, or 0 (login-updates r9 §3.6).
func loginHoldOf(marks map[string]string, agent string) int64 {
	n, err := strconv.ParseInt(marks[bus.LoginHoldField(agent)], 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// loginHoldLines are the login-held agents, one line each, by name:
// "coder: Claude login expired Thu 15:40, held".
func loginHoldLines(agents map[string]*agentState) []Line {
	names := make([]string, 0, len(agents))
	for n, a := range agents {
		if a != nil && a.loginHeld > 0 {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := make([]Line, 0, len(names))
	for _, n := range names {
		at := time.UnixMilli(agents[n].loginHeld).Local().Format("Mon 15:04")
		out = append(out, Line{S(RoleAttention, Preview(n)+": Claude login expired "+at+", held")})
	}
	return out
}
