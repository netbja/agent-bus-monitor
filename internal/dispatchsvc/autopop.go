package dispatchsvc

import (
	"context"
	"os"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// serviceAutoPop is the dispatch service's auto-pop (spec
// docs/superpowers/specs/2026-12-08-auto-pop-design.md, step 2): the team read from the installed
// manifest at each pass that needs it, the live list and the start on the
// project's holder (the same as agentbus pop: the strict look, then a start
// its holder refuses for a live role, dev-review D.6). Off when
// dispatch.auto_pop_live_max is 0, or with no holder.
func serviceAutoPop(b *bus.Bus, getenv func(string) string, host termhost.Host) dispatch.AutoPopConfig {
	max := config.Machine(getenv).Int("dispatch.auto_pop_live_max")
	if max <= 0 || host == nil {
		return dispatch.AutoPopConfig{}
	}
	project := b.Project()
	return dispatch.AutoPopConfig{
		LiveMax:   max,
		ProcStart: dispatch.ProcStart,
		Team: func(ctx context.Context) (map[string]dispatch.AutoPopRole, error) {
			path, err := rolecfg.ManifestPath(os.Getenv)
			if err != nil {
				return nil, err
			}
			m, err := rolecfg.Load(path)
			if err != nil {
				return nil, err
			}
			recs, err := b.ResumeRecords(ctx)
			if err != nil {
				return nil, err
			}
			return autoPopTeam(m, recs), nil
		},
		Live: func(ctx context.Context) (map[string][]string, error) {
			look, err := host.Look(ctx)
			if err == nil {
				err = look.Unknown() // a silent holder's roles are not known: never "none live"
			}
			if err != nil {
				return nil, err
			}
			live := map[string][]string{}
			for _, t := range look.Terms {
				if t.Alive {
					live[t.Name] = append(live[t.Name], string(t.ID))
				}
			}
			return live, nil
		},
		Start: func(ctx context.Context, role, profile, session string, fence func() error) error {
			_, err := termhost.StartSole(ctx, fencedStarter{host, fence}, termhost.Spec{Project: project, Name: role, Profile: profile, ResumeSession: session})
			return err
		},
	}
}

// autoPopTeam is the manifest's pop roles: each one's auto_pop and
// auto_pop_on_approve, and the profile a start uses: its resume record's
// when the record passes §4.7's conditions (relaunch.ResumeChoice: the
// role's own or a fallback profile, a verified client's valid session),
// else its own. A role that does not resolve has no profile: the dispatcher
// records that master starts it.
func autoPopTeam(m *rolecfg.Manifest, recs map[string]bus.ResumeRecord) map[string]dispatch.AutoPopRole {
	team := map[string]dispatch.AutoPopRole{}
	for _, role := range m.RolesByTier("pop") {
		r := dispatch.AutoPopRole{AutoPop: m.RoleAutoPop(role), OnApprove: m.RoleAutoPopOnApprove(role)}
		if own, err := m.Resolve(role); err == nil {
			r.Profile, r.Provider = own.Profile, own.Provider
		}
		if rec, ok := recs[role]; ok {
			if profile, session, invalid, _ := relaunch.ResumeChoice(m, role, &rec); invalid == "" {
				r.Session = session
				if profile != "" {
					if p, err := m.ResolveWith(role, profile); err == nil {
						r.Profile, r.Provider = profile, p.Provider
					}
				}
			}
		}
		team[role] = r
	}
	return team
}
