package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// The team on the holder (herdr exit, spec docs/superpowers/specs/2026-11-10-herdr-exit-design.md
// §4.2, §4.7): up starts each agent tab's role as a terminal of the
// project's holder, resuming its recorded session through Start's
// resume_session only (the holder rebuilds the command from the role's
// launch template), and leaves a role that already runs alone. The
// template's busmon tab is the person's own window now: up says how to
// open it.

// teamHost is what up starts the team through: the strict look, then the
// start its holder refuses for a role live there (dev-review D.6).
type teamHost = termhost.SoleStarter

// openTeam starts every agent tab of tabs whose role has no live terminal:
// on the recorded session when its record holds (resumeChoice), else fresh
// on the tab's own profile, the person told why a record was not used. A
// role already running is left alone. It returns each role's terminal
// (running or started); every start is tried, the failures returned joined.
// dry says what it would start and starts nothing.
//
// While a holder of the project gives no answer, whether a role runs there is
// unknown, so none is started: said for each, and wayOut's text, how to end
// that holder, once.
//
// A role with a swap intent (a swap or a self-repair under way) is skipped:
// that operation starts it. One whose intent cannot be read is not started
// either, for the same reason, and that is a failure (security N3).
func openTeam(ctx context.Context, h teamHost, m *rolecfg.Manifest, project string, tabs []upTab,
	resumes map[string]bus.ResumeRecord, intent func(role string) (bus.SwapIntent, bool, error),
	notice func(string), wayOut func(error) string, dry bool, out io.Writer) (map[string]string, error) {
	look, err := h.Look(ctx)
	if err != nil {
		return nil, fmt.Errorf("the holder: %w", err)
	}
	ids := map[string]string{}
	var failed error
	silent := false // said once
	notStarted := func(role string, err error) {
		if !errors.Is(err, termhost.ErrHoldersUnknown) {
			fmt.Fprintf(out, "%s: not started: %v\n", role, err)
			failed = errors.Join(failed, fmt.Errorf("%s: %w", role, err))
			return
		}
		fmt.Fprintf(out, "%s: not started: a holder gives no answer, so whether it runs is unknown\n", role)
		if !silent {
			silent, failed = true, errors.Join(failed, err)
		}
	}
	for _, tab := range tabs {
		_, role, tabProfile := relaunch.TabLaunch(tab.Command)
		if role == "" {
			if relaunch.IsBusmonTab(tab, project) {
				fmt.Fprintf(out, "busmon: run it in your own terminal: busmon --project %s\n", project)
			}
			continue
		}
		if !slices.Contains(m.RoleNames(), role) { // as agent-launch refused it in its pane
			fmt.Fprintf(out, "%s: not in roles.toml, skipped\n", role)
			continue
		}
		if t, ok := look.Live(role); ok {
			fmt.Fprintf(out, "%s: running (%s)\n", role, t.ID)
			ids[role] = string(t.ID)
			continue
		}
		if err := look.Unknown(); err != nil {
			notStarted(role, err)
			continue
		}
		if intent != nil {
			in, held, err := intent(role)
			switch {
			case err != nil:
				notStarted(role, fmt.Errorf("its intent cannot be read (%w), so another operation may be starting it", err))
				continue
			case held:
				fmt.Fprintf(out, "%s: skipped (%s in progress)\n", role, bus.SwapKindWord(in.Kind))
				continue
			}
		}
		var rec *bus.ResumeRecord
		if r, ok := resumes[role]; ok {
			rec = &r
		}
		profile, session, invalid, note := relaunch.ResumeChoice(m, role, rec)
		if note != "" {
			notice(role + ": " + note)
		}
		if invalid != "" {
			notice(fmt.Sprintf("%s: its resume record is not used (%s); it starts fresh", role, invalid))
			profile = ""
		}
		if session == "" {
			profile = tabProfile
		}
		if dry {
			if session != "" {
				fmt.Fprintf(out, "dry run: %s: would start, resuming session %s\n", role, session)
			} else {
				fmt.Fprintf(out, "dry run: %s: would start fresh\n", role)
			}
			continue
		}
		t, err := termhost.StartSole(ctx, h, termhost.Spec{Project: project, Name: role, Profile: profile, ResumeSession: session})
		var live *termhost.RoleLiveError
		if errors.As(err, &live) { // started meanwhile by another
			fmt.Fprintf(out, "%s: running (%s)\n", role, live.ID)
			ids[role] = string(live.ID)
			continue
		}
		if err != nil {
			notStarted(role, err)
			continue
		}
		ids[role] = string(t.ID)
		if session != "" {
			fmt.Fprintf(out, "%s: started, resuming session %s (%s)\n", role, session, t.ID)
		} else {
			fmt.Fprintf(out, "%s: started (%s)\n", role, t.ID)
		}
	}
	if silent && wayOut != nil {
		fmt.Fprint(out, wayOut(failed))
	}
	return ids, failed
}
