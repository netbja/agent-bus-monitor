package dispatchsvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/mergequeue"
	"github.com/netbja/agent-bus-monitor/modelcheck"
	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

const (
	updateCacheMaxAge = 24 * time.Hour
)

type usageBaseline struct {
	at     time.Time
	tokens int
}

// realHealthConfig builds read-only checks for one dispatcher. The scheduler
// runs these outside reconciliation and fences every resulting write.
func realHealthConfig(b *bus.Bus, rt dispatch.Runtime, manager service.Manager, paths service.Paths, clear dispatch.ClearConfig, escalateTo *string, old OldServices) dispatch.HealthConfig {
	stall := newStallReader(b, os.Getenv, clear, escalateTo)
	stall.liveTerms = holderLiveTerms(b, os.Getenv)
	stall.autoPop = manifestAutoPop
	stall.popTeam, stall.popLive = manifestPopTeam(os.Getenv), holderAnswers(b, os.Getenv)
	stall.oldServices = old
	checks := append(realHealthChecks(b, rt, manager, paths), stallChecks(stall)...)
	checks = append(checks, healthOutcomeTask("model-catalogue", realCatalogueReader().run)) // model-detection §3.5
	return dispatch.HealthConfig{Checks: checks, DailyWake: true, StallNotify: stall.stallNotify, HolderNotify: holderNotice(b), StallWake: stall.stallWake,
		GateStarts: stall.gateStarts, UsageRefresh: usageRefresh(b), ModelsRefresh: modelsRefresh(), RedisRefresh: redisRefresh(b),
		MiningSettings: miningSettings(os.Getenv), MiningMerged: func(ctx context.Context, since time.Time) (int, error) {
			return serviceMergeQueueChore(b, os.Getenv).mergedSince(ctx, since) // built at the call: b is nil in a flag check
		}}
}

// miningSettings reads mining.every_days and mining.every_prs at each call
// (claude-bp §6: a change applies live).
func miningSettings(getenv func(string) string) func() (int, int) {
	return func() (int, int) {
		s := config.Machine(getenv)
		return s.Int("mining.every_days"), s.Int("mining.every_prs")
	}
}

// mergedSince is the mining wake's count (claude-bp §6): the PRs the forge
// lists merged into the project's base since since. Only GitHub with gh has
// a reader; any other forge, and any failed read, is an error (an unknown
// count, which never fires on PRs). A list cut at the forge's limit is more
// than any setting: math.MaxInt32.
func (c *mergeQueueChore) mergedSince(ctx context.Context, since time.Time) (int, error) {
	base, _, err := forge.ProjectDeliveryBase(c.getenv, c.b.Project())
	if err != nil {
		return 0, fmt.Errorf("the project's base: %w", err)
	}
	env := mergeQueueEnv(c.environ())
	url, has, err := c.origin(ctx, c.dir, env)
	if err != nil {
		return 0, errors.New("origin unreadable")
	}
	f := forge.Resolve(config.Machine(c.getenv).String("delivery.forge"), url, has)
	if f.Kind != forge.GitHub || !c.hasGH(env) || c.githubMerged == nil {
		return 0, fmt.Errorf("no forge reader for %s", f.Kind)
	}
	prs, err := c.githubMerged(ctx, c.dir, env, base, since)
	if errors.Is(err, mergequeue.ErrIncomplete) {
		return math.MaxInt32, nil
	}
	if err != nil {
		return 0, err
	}
	return len(prs), nil
}

func healthTask(id string, run func(context.Context) (health.Status, string, error)) dispatch.HealthCheck {
	return healthOutcomeTask(id, func(ctx context.Context) (health.Outcome, error) {
		status, detail, err := run(ctx)
		return health.Outcome{Status: status, Detail: detail}, err
	})
}

// healthOutcomeTask is a check whose evaluator's whole outcome is stored,
// its Reason included (services: a spent budget or a Git wait is the person's).
func healthOutcomeTask(id string, run func(context.Context) (health.Outcome, error)) dispatch.HealthCheck {
	d, ok := health.ByID(id)
	if !ok {
		panic("missing health definition: " + id)
	}
	return dispatch.HealthCheck{Definition: d, Run: run}
}

// holderNowOf reads the holder's evidence of b's project: units, sockets and
// binary copies of its builds; an error when any is unavailable.
func holderNowOf(b *bus.Bus, manager service.Manager, paths service.Paths) func() (health.HolderEvidence, error) {
	return func() (health.HolderEvidence, error) {
		e := holderEvidence(manager, paths, b.Project(), holder.BuildID(), realHolderProbe(os.Getenv))
		if !e.Known {
			return e, errors.New("holder units, sockets or binary copies unavailable")
		}
		return e, nil
	}
}

func realHealthChecks(b *bus.Bus, rt dispatch.Runtime, manager service.Manager, paths service.Paths) []dispatch.HealthCheck {
	var usageMu sync.Mutex
	github := newGitHubCheck()
	baselines := map[string]usageBaseline{}
	runawayThresholds, runawayThresholdsOK := runawayThresholdsFromEnv(os.Getenv)
	// The holder's three checks read one evidence (herdr exit 4.4a): units,
	// sockets and binary copies of this project's builds.
	holderNow := holderNowOf(b, manager, paths)
	return []dispatch.HealthCheck{
		healthOutcomeTask("holder", holderCheck(b, holderNow, os.Getenv, holderLiveTerms(b, os.Getenv))),
		// The project and the agents are read when the pass runs: the checks
		// are built before the bus may be (dispatch's flag checks).
		healthOutcomeTask("holder-draining", func(ctx context.Context) (health.Outcome, error) {
			// An approved drain (quiet-update-drain §5.3): the newest drain ask
			// from updater, its qid recomputed from this dispatcher's own build
			// and tag (the restarted dispatcher runs the target binary).
			approval := func(ctx context.Context) (string, error) {
				ask, _, err := b.DrainApprovalNow(ctx, holder.BuildID(), buildinfo.Version)
				return ask, err
			}
			var look func(context.Context, bus.AgentSnapshot) string
			if rt != nil {
				look = drainWhy(rt.Inspect)
			}
			return holderDrainingCheck(b.Project(), b.Agents, holderNow, func() time.Duration {
				return config.Machine(os.Getenv).Duration("limits.holder_drain_stale_after")
			}, approval, look)(ctx)
		}),
		healthOutcomeTask("holder-memory", holderMemoryCheck(holderNow, func() float64 { return config.Machine(os.Getenv).Float("limits.warn_at") }, observedMost(b))),
		healthOutcomeTask("holder-leftovers", func(ctx context.Context) (health.Outcome, error) {
			e, err := holderNow()
			return health.EvaluateHolderLeftovers(e), err
		}),
		healthOutcomeTask("services", func(ctx context.Context) (health.Outcome, error) {
			installed, err := b.ServicesInstalled(ctx)
			if err != nil {
				return health.Outcome{Status: health.Unknown, Detail: "service installation state unavailable"}, err
			}
			inst, records, err := b.ServiceStates(ctx)
			if err != nil {
				return health.Outcome{Status: health.Unknown, Detail: "service state unavailable"}, err
			}
			redisNow, err := b.ServerTime(ctx)
			if err != nil {
				return health.Outcome{Status: health.Unknown, Detail: "server time unavailable"}, err
			}
			if !installed || inst == nil || len(inst.Kinds) == 0 {
				out := health.EvaluateServices(health.ServiceEvidence{Known: true})
				return out, nil
			}
			if manager == nil {
				return health.Outcome{Status: health.Unknown, Detail: "service manager unavailable"}, errors.New("service manager unavailable")
			}
			active, recentError, waitingGit := true, false, false
			failures := map[string]int{} // per kind: each kind has its own budget (reviewer-codex)
			for _, kind := range inst.Kinds {
				if !service.ValidKind(kind) {
					return health.Outcome{Status: health.Unknown, Detail: "service registry contains an unsupported kind"}, errors.New("unsupported service kind")
				}
				state, err := manager.State(b.Project(), kind)
				if err != nil {
					return health.Outcome{Status: health.Unknown, Detail: "service manager state unavailable"}, err
				}
				active = active && state.Installed && state.Active
				count, err := (service.Budget{Path: paths.BudgetFile(b.Project(), kind)}).FailureCountChecked(time.Now())
				if err != nil {
					return health.Outcome{Status: health.Unknown, Detail: "service restart budget unavailable"}, err
				}
				failures[kind] = count
				if rec := records[kind]; rec.Error != "" && rec.At > 0 && redisNow.Sub(time.UnixMilli(rec.At)) <= time.Hour {
					recentError = true // never retain or display the error text
				}
				if rec := records[kind]; rec.State == service.GitWaitState && rec.At > 0 && redisNow.Sub(time.UnixMilli(rec.At)) <= time.Minute {
					waitingGit = true
				}
			}
			out := health.EvaluateServices(health.ServiceEvidence{Known: true, Installed: true, Active: active,
				Failures: failures, RecentError: recentError, WaitingGit: waitingGit})
			return out, nil
		}),
		healthTask("agent-identity", func(ctx context.Context) (health.Status, string, error) {
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent snapshots unavailable", err
			}
			if len(snaps) == 0 {
				out := health.EvaluateIdentity(health.IdentityEvidence{Known: true})
				return out.Status, "no registered agents", nil
			}
			unknown, unverified, conflict, active := false, false, false, false
			for _, snap := range snaps {
				if !healthActive(snap.State) {
					continue
				}
				active = true
				if snap.PID == 0 || snap.PIDStart == 0 {
					unverified = true
					continue
				}
				start, err := dispatch.ProcStart(snap.PID)
				if err != nil {
					unknown = true // an exited process is not positive evidence of PID reuse
					continue
				}
				if start != snap.PIDStart {
					conflict = true
					continue
				}
				if snap.Pane == "" || rt == nil {
					unverified = true
					continue
				}
				in := rt.Inspect(ctx, snap.Pane)
				if ctx.Err() != nil || in.Err != nil || in.Gone {
					unknown = true
					continue
				}
				foundPID := false
				for _, pid := range in.PIDs {
					if pid != snap.PID {
						continue
					}
					foundPID = true
					start, hasStart := in.Starts[pid]
					if !hasStart {
						unknown = true
					} else if start != snap.PIDStart {
						conflict = true
					}
				}
				if !foundPID {
					conflict = true
				}
			}
			out := health.EvaluateIdentity(health.IdentityEvidence{Known: !unknown, Active: active,
				Verified: !unverified && !unknown, Contradiction: conflict})
			return out.Status, out.Detail, nil
		}),
		healthTask("agent-launch", func(ctx context.Context) (health.Status, string, error) {
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent snapshots unavailable", err
			}
			manifestPath, err := rolecfg.ManifestPath(os.Getenv)
			if err != nil {
				return health.Unknown, "role manifest unavailable", err
			}
			manifest, err := rolecfg.Load(manifestPath)
			if err != nil {
				return health.Unknown, "role manifest could not be validated", err
			}
			known, launcher, settings, named := false, true, true, true
			for agent, snap := range snaps {
				if !healthActive(snap.State) {
					continue
				}
				known = true
				if snap.PID <= 0 {
					launcher, named = false, false
					continue
				}
				role, resolveErr := manifest.Resolve(agent)
				if resolveErr != nil {
					return health.Unknown, "active agent role could not be established", resolveErr
				}
				hasSettings, argErr := procHasSettingsArg(snap.PID)
				if argErr != nil {
					return health.Unknown, "active process launch evidence unavailable", errors.New("process evidence unavailable")
				}
				rolePresent, roleEvidence, nameEvidence, evidenceErr := procEnvIdentity(snap.PID, agent, agent)
				if evidenceErr != nil {
					return health.Unknown, "active process identity evidence unavailable", evidenceErr
				}
				// AGENT_BUS_AGENT is the launcher's required role identity. Newer
				// launchers may also expose AGENT_BUS_ROLE; if present it must agree.
				if !nameEvidence || rolePresent && !roleEvidence {
					launcher = false
				}
				if !nameEvidence {
					named = false
				}
				if role.Client == "claude-code" && !role.ToolRules.Empty() && !hasSettings {
					settings = false
				}
			}
			if !known {
				return health.Unknown, "no active role process to inspect", errors.New("no active process")
			}
			out := health.EvaluateLaunch(health.LaunchEvidence{Known: true, Launcher: launcher,
				RequiredSettings: settings, NamedIdentity: named})
			return out.Status, out.Detail, nil
		}),
		healthTask("model-drift", func(ctx context.Context) (health.Status, string, error) {
			rows, err := modelcheck.DoctorRows(ctx, b, modelcheck.RealDoctorDeps(os.Getenv, serviceModelsGetenv))
			if err != nil {
				return health.Unknown, "roles doctor could not complete", err
			}
			_ = recordAliases(models.CachePath(), rows, time.Now()) // G5: news, never the verdict
			verdicts := make([]string, 0, len(rows))
			for _, row := range rows {
				verdicts = append(verdicts, row.Verdict)
			}
			out := health.EvaluateModelDrift(verdicts, true)
			return out.Status, out.Detail, nil
		}),
		healthTask("client-updates", func(ctx context.Context) (health.Status, string, error) {
			now, err := b.ServerTime(ctx)
			if err != nil {
				return health.Unknown, "server time unavailable", err
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent snapshots unavailable", err
			}
			observed, err := b.Observed(ctx)
			if err != nil {
				return health.Unknown, "pane observations unavailable", err
			}
			ev := clientEvidence(snaps, observed, now.UnixMilli())
			clientUpdateRefresh(ctx, ev)
			out := health.EvaluateClientUpdates(ev)
			return out.Status, out.Detail, nil
		}),
		healthOutcomeTask("screen-unknown", func(ctx context.Context) (health.Outcome, error) {
			unknown := func(d string, err error) (health.Outcome, error) {
				return health.Outcome{Status: health.Unknown, Detail: d}, err
			}
			now, err := b.ServerTime(ctx)
			if err != nil {
				return unknown("server time unavailable", err)
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return unknown("agent snapshots unavailable", err)
			}
			observed, err := b.Observed(ctx)
			if err != nil {
				return unknown("pane observations unavailable", err)
			}
			return health.EvaluateScreenUnknown(screenEvidence(snaps, observed, now.UnixMilli()), now.UnixMilli()), nil
		}),
		healthOutcomeTask("bus-refused", func(ctx context.Context) (health.Outcome, error) {
			unknown := func(d string, err error) (health.Outcome, error) {
				return health.Outcome{Status: health.Unknown, Detail: d}, err
			}
			now, err := b.ServerTime(ctx)
			if err != nil {
				return unknown("server time unavailable", err)
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return unknown("agent snapshots unavailable", err)
			}
			observed, err := b.Observed(ctx)
			if err != nil {
				return unknown("pane observations unavailable", err)
			}
			return health.EvaluateBusRefused(busRefusedEvidence(snaps, observed, now.UnixMilli()), now.UnixMilli()), nil
		}),
		healthOutcomeTask("context", func(ctx context.Context) (health.Outcome, error) {
			unknown := func(d string, err error) (health.Outcome, error) {
				return health.Outcome{Status: health.Unknown, Detail: d}, err
			}
			fills, err := b.Context(ctx)
			if err != nil {
				return unknown("context fills unavailable", err)
			}
			// The escalation is the dispatcher's (context-escalation §5): the
			// check reads its marks and the hand-offs, never judges a threshold.
			marks, err := b.QuotaMarks(ctx)
			if err != nil {
				return unknown("context marks unavailable", err)
			}
			handoffs, err := b.Handoffs(ctx)
			if err != nil {
				return unknown("hand-offs unavailable", err)
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return unknown("agent snapshots unavailable", err)
			}
			return health.EvaluateContext(contextEvidence(fills, marks, handoffs, snaps), bus.ContextAlert(os.Getenv)), nil
		}),
		healthTask("runaway", func(ctx context.Context) (health.Status, string, error) {
			now, err := b.ServerTime(ctx)
			if err != nil {
				return health.Unknown, "server time unavailable", err
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent snapshots unavailable", err
			}
			usageRows, err := b.Usage(ctx)
			if err != nil {
				return health.Unknown, "agent usage unavailable", err
			}
			observed, err := b.Observed(ctx)
			if err != nil {
				return health.Unknown, "pane observations unavailable", err
			}
			events, _, err := b.Recent(ctx, []string{"status", "report", "cmd"}, 1000)
			if err != nil {
				return health.Unknown, "recent activity unavailable", err
			}
			latest := make(map[string]int64)
			for _, event := range events {
				id := event.Agent
				if !bus.ValidName(id) {
					continue
				}
				ms := streamIDMillis(event.ID)
				if ms > latest[id] {
					latest[id] = ms
				}
			}
			var warned, unknown, working int
			usageMu.Lock()
			defer usageMu.Unlock()
			for agent, snap := range snaps {
				if snap.State != "working" {
					continue
				}
				working++
				last := snap.TS
				if latest[agent] > last {
					last = latest[agent]
				}
				row := usageRows[agent]
				tokens, tokensKnown := contextTokenCount(row.Ctx)
				known := runawayThresholdsOK && last > 0 && row.TS > 0 && tokensKnown
				age := time.Duration(0)
				if last > 0 {
					age = now.Sub(time.UnixMilli(last))
				}
				base := baselines[agent]
				growth, span := 0, time.Duration(0)
				if base.at.IsZero() || now.Sub(base.at) > runawayThresholds.GrowthSpan {
					baselines[agent] = usageBaseline{at: now, tokens: tokens}
				} else {
					growth, span = tokens-base.tokens, now.Sub(base.at)
					if growth < 0 {
						growth = 0
					}
					baselines[agent] = usageBaseline{at: base.at, tokens: base.tokens}
				}
				repeats := 0
				if o, ok := observed[agent]; ok && o.PID == snap.PID && o.Fresh(now.UnixMilli()) {
					repeats = o.ScreenRepeats
				} else {
					known = false
				}
				out := health.EvaluateRunawayWithThresholds(age, growth, span, repeats, known, runawayThresholds)
				if out.Status == health.Warn {
					warned++
				} else if out.Status == health.Unknown {
					unknown++
				}
			}
			if warned > 0 {
				return health.Warn, fmt.Sprintf("%d working agent(s) show little visible progress", warned), nil
			}
			if unknown > 0 {
				return health.Unknown, "working agent progress evidence is incomplete", errors.New("incomplete progress evidence")
			}
			if working == 0 {
				return health.OK, "no declared working agents", nil
			}
			return health.OK, "working agents show recent progress", nil
		}),
		healthTask("cmd-delivery", func(ctx context.Context) (health.Status, string, error) {
			now, err := b.ServerTime(ctx)
			if err != nil {
				return health.Unknown, "server time unavailable", err
			}
			groups, err := b.CmdDeliveryGroups(ctx)
			if err != nil {
				return health.Unknown, "consumer-group state unavailable", err
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent registry unavailable", err
			}
			ev, ignored := deliveryEvidence(groups, snaps, now)
			out := health.EvaluateDelivery(ev)
			if ignored > 0 {
				out.Detail += fmt.Sprintf(" (%d group(s) of unregistered agents ignored: agentbus agents forget <name>)", ignored)
			}
			return out.Status, out.Detail, nil
		}),
		healthTask("cmd-targets", func(ctx context.Context) (health.Status, string, error) {
			targets, err := b.CmdTargets(ctx)
			if err != nil {
				return health.Unknown, "cmd targets unavailable", err
			}
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent registry unavailable", err
			}
			reserved := map[string]bool{bus.PeopleTarget: true, "dispatch": true, "conductor": true,
				"missions": true, "master": true, "sentinel": true}
			unknown := 0
			for _, target := range targets {
				if !reserved[target] {
					if _, ok := snaps[target]; !ok {
						unknown++
					}
				}
			}
			if unknown > 0 {
				return health.Warn, fmt.Sprintf("%d retained cmd target(s) are not registered", unknown), nil
			}
			return health.OK, "all retained cmd targets are registered or reserved", nil
		}),
		healthTask("quota-freshness", func(ctx context.Context) (health.Status, string, error) {
			snaps, err := b.Agents(ctx)
			if err != nil {
				return health.Unknown, "agent registry unavailable", err
			}
			providers := map[string]bool{}
			unsupported := false
			for _, snap := range snaps {
				if provider := bus.ProviderFor(snap.Client, snap.Provider); provider != "" {
					providers[provider] = true
				} else if healthActive(snap.State) && snap.Client != "" {
					unsupported = true
				}
			}
			if len(providers) == 0 {
				if unsupported {
					return health.Unknown, "an active agent uses an unsupported quota provider", errors.New("unsupported quota provider")
				}
				out := health.EvaluateQuotaFreshness(false, true, 0, time.Now())
				return out.Status, out.Detail, nil
			}
			budgets, err := b.Budgets(ctx)
			if err != nil {
				return health.Unknown, "quota snapshots unavailable", err
			}
			var stale, unknown int
			now, err := b.ServerTime(ctx)
			if err != nil {
				return health.Unknown, "server time unavailable", err
			}
			for provider := range providers {
				row, ok := budgets[provider]
				at := row.ObservedAt
				if at == 0 {
					at = row.CollectedAt
				}
				if at == 0 {
					at = row.TS
				}
				if !ok || row.Unknown || at == 0 {
					unknown++
				} else if now.Sub(time.UnixMilli(at)) > health.QuotaStaleAfter {
					stale++
				}
			}
			if stale > 0 {
				return health.Warn, fmt.Sprintf("%d configured quota reading(s) are stale", stale), nil
			}
			if unknown > 0 {
				return health.Unknown, "one or more configured quota readings are unavailable", errors.New("quota source incomplete")
			}
			if unsupported {
				return health.Unknown, "an active agent uses an unsupported quota provider", errors.New("unsupported quota provider")
			}
			return health.OK, "configured quota readings are fresh", nil
		}),
		healthOutcomeTask("disk", diskCheck(realDiskDeps())),
		healthOutcomeTask("llm-endpoint", llmEndpointCheck(realLLMCheckDeps(b))),
		healthOutcomeTask("pop-done", popDoneCheck(realPopDoneDeps(b))),
		healthOutcomeTask("backup", func(ctx context.Context) (health.Outcome, error) { // b is read at run time, as the others
			return backupCheck(b.Project(), realBackupCheckDeps())(ctx)
		}),
		healthOutcomeTask("notifications", func(ctx context.Context) (health.Outcome, error) { // b is read at run time, as the others
			return notificationsCheck(b.Project(), os.Getenv, time.Now)(ctx)
		}),
		healthOutcomeTask("merge-queue", func(ctx context.Context) (health.Outcome, error) { // the dispatch service's cache
			rec, err := b.MergeQueue(ctx)
			if err != nil {
				return health.EvaluateMergeQueue(health.MergeQueueInput{}, "merge queue unavailable"), nil
			}
			return health.EvaluateMergeQueue(mergequeue.HealthInput(rec), ""), nil
		}),
		healthTask("tracked-secrets", func(ctx context.Context) (health.Status, string, error) {
			root, err := os.Getwd()
			if err != nil {
				return health.Unknown, "repository path unavailable", err
			}
			paths, err := trackedPaths(ctx, root)
			if err != nil {
				return health.Unknown, "tracked file paths unavailable", err
			}
			out := health.EvaluateSecretPaths(paths, true)
			return out.Status, out.Detail, nil
		}),
		healthTask("redis-password", unlessRedisOff(redisPasswordCheck(os.Getenv, realPorts()))),
		healthOutcomeTask("github", func(ctx context.Context) (health.Outcome, error) {
			return github.outcome(ctx), nil
		}),
		healthTask("redis-version", unlessRedisOff(func(ctx context.Context) (health.Status, string, error) {
			info, runErr := b.RedisInfo(ctx)
			path, err := redisLatestPath()
			cache, cacheErr := redisLatest{}, err
			if err == nil {
				cache, cacheErr = readRedisLatest(path)
			}
			out := redisVersionOutcome(info.Version, runErr, cache, cacheErr, time.Now())
			return out.Status, out.Detail, nil
		})),
		healthTask("broker-persistence", unlessRedisOff(func(ctx context.Context) (health.Status, string, error) {
			return persistenceOutcome(b.Persistence(ctx))
		})),
		healthOutcomeTask("native-broker", func(ctx context.Context) (health.Outcome, error) {
			projects, err := paths.BrokerProjects()
			if err != nil {
				return health.Outcome{Status: health.Unknown, Detail: "its directory cannot be read"}, err
			}
			ours := holder.BuildID()
			b, err := client.Ping(ctx, wire.Socket(paths.BrokerDir()), ours)
			if err != nil && len(projects) > 0 { // a restart is no failure
				select {
				case <-ctx.Done():
				case <-time.After(3 * time.Second):
				}
				b, err = client.Ping(ctx, wire.Socket(paths.BrokerDir()), ours)
			}
			return health.EvaluateNativeBroker(health.NativeBroker{Projects: len(projects), Err: err, Build: b.Build, Ours: ours}), nil
		}),
		healthOutcomeTask("native-files", func(ctx context.Context) (health.Outcome, error) {
			projects, err := paths.BrokerProjects()
			if err != nil {
				return health.Outcome{Status: health.Unknown, Detail: "their directory cannot be read"}, err
			}
			var files []health.NativeFile
			if len(projects) > 0 {
				a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), holder.BuildID())
				defer a.Close()
				for _, p := range projects {
					f := health.NativeFile{Project: p}
					f.Inspected, f.Err = a.Inspect(ctx, p)
					files = append(files, f)
				}
			}
			return health.EvaluateNativeFiles(files), nil
		}),
		healthTask("service-env", func(ctx context.Context) (health.Status, string, error) {
			installed, err := b.ServicesInstalled(ctx)
			if err != nil {
				return health.Unknown, "service installation state unavailable", err
			}
			if !installed {
				return health.Unknown, "services are not installed for this project", errors.New("services not installed")
			}
			info, err := os.Stat(paths.EnvFile(b.Project()))
			out := health.EvaluateFileMode(paths.EnvFile(b.Project()), err, infoMode(info))
			return out.Status, out.Detail, nil
		}),
		healthTask("installed-versions", func(ctx context.Context) (health.Status, string, error) {
			problems, known := 0, true
			cache, err := latestReleaseCache()
			if err != nil {
				known = false
			} else if time.Since(cache.CheckedAt) > updateCacheMaxAge || cache.CheckedAt.After(time.Now().Add(5*time.Minute)) {
				known = false
			} else if cache.Tag != "" && !versionAtLeast(buildinfo.Version, cache.Tag) {
				problems++
			}
			manifestPath, err := rolecfg.ManifestPath(os.Getenv)
			if err != nil {
				known = false
			} else if m, err := rolecfg.Load(manifestPath); err != nil {
				known = false
			} else if !skillsMatch(m, os.Getenv) {
				problems++
			}
			out := health.EvaluateVersions(known, problems)
			return out.Status, out.Detail, nil
		}),
	}
}

func healthActive(state string) bool {
	return state == "working" || state == "idle" || state == "blocked" || state == "waiting"
}

func procHasSettingsArg(pid int) (bool, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return false, err
	}
	found := false
	for _, arg := range bytes.Split(raw, []byte{0}) {
		if bytes.Equal(arg, []byte("--settings")) || bytes.HasPrefix(arg, []byte("--settings=")) {
			found = true
			break
		}
	}
	clear(raw)
	return found, nil
}

func procEnvIdentity(pid int, agent, role string) (bool, bool, bool, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return false, false, false, err
	}
	defer clear(raw)
	rolePresent, roleOK, agentOK := false, false, false
	remaining := raw
	for len(remaining) > 0 {
		end := bytes.IndexByte(remaining, 0)
		item := remaining
		if end >= 0 {
			item, remaining = remaining[:end], remaining[end+1:]
		} else {
			remaining = nil
		}
		sep := bytes.IndexByte(item, '=')
		if sep < 0 {
			continue
		}
		key, value := item[:sep], item[sep+1:]
		if bytes.Equal(key, []byte("AGENT_BUS_ROLE")) {
			rolePresent = true
			roleOK = bytes.Equal(value, []byte(role))
		}
		if bytes.Equal(key, []byte("AGENT_BUS_AGENT")) {
			agentOK = bytes.Equal(value, []byte(agent))
		}
	}
	return rolePresent, roleOK, agentOK, nil
}

func streamIDMillis(id string) int64 {
	ms, _, _ := strings.Cut(id, "-")
	n, _ := strconv.ParseInt(ms, 10, 64)
	return n
}

func parseContextTokens(value string) int {
	n, ok := contextTokenCount(value)
	if !ok {
		return 0
	}
	return n
}

func contextTokenCount(value string) (int, bool) {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return 0, false
	}
	value = fields[0]
	multiplier := 1
	if strings.HasSuffix(strings.ToLower(value), "k") {
		multiplier, value = 1000, value[:len(value)-1]
	} else if strings.HasSuffix(strings.ToLower(value), "m") {
		multiplier, value = 1_000_000, value[:len(value)-1]
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > float64(int(^uint(0)>>1))/float64(multiplier) {
		return 0, false
	}
	return int(n * float64(multiplier)), true
}

func runawayThresholdsFromEnv(getenv func(string) string) (health.RunawayThresholds, bool) {
	// The env first (an invalid value makes the check unknown, as always), then
	// config.toml: up never copies these into the services' env file.
	settings := config.Machine(getenv)
	t, valid := health.DefaultRunawayThresholds(), true
	for _, x := range []struct {
		key string
		set func(any)
	}{
		{"health.runaway.silent_after", func(v any) { t.SilentAfter = v.(time.Duration) }},
		{"health.runaway.context_growth", func(v any) { t.FastGrowth = v.(int) }},
		{"health.runaway.growth_span", func(v any) { t.GrowthSpan = v.(time.Duration) }},
		{"health.runaway.screen_repeats", func(v any) { t.RepeatedScreens = v.(int) }},
	} {
		if r := settings.Get(x.key); r.Invalid {
			valid = false
		} else {
			x.set(r.Value)
		}
	}
	return t, valid
}

func trackedPaths(ctx context.Context, root string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z")
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		clear(output)
		return nil, err
	}
	paths := strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00")
	clear(output)
	if len(paths) == 1 && paths[0] == "" {
		return nil, nil
	}
	return paths, nil
}

type releaseCache struct {
	CheckedAt time.Time `json:"checked_at"`
	Tag       string    `json:"tag"`
}

func latestReleaseCache() (releaseCache, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return releaseCache{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "agentbus", "latest.json"))
	if err != nil {
		return releaseCache{}, err
	}
	var cache releaseCache
	err = json.Unmarshal(b, &cache)
	return cache, err
}

var versionPattern = regexp.MustCompile(`v?([0-9]+)\.([0-9]+)\.([0-9]+)`)

func versionAtLeast(got, minimum string) bool {
	a, b := versionPattern.FindStringSubmatch(got), versionPattern.FindStringSubmatch(minimum)
	if len(a) != 4 || len(b) != 4 {
		return false
	}
	for i := 1; i <= 3; i++ {
		av, _ := strconv.Atoi(a[i])
		bv, _ := strconv.Atoi(b[i])
		if av != bv {
			return av > bv
		}
	}
	return true
}

var releaseVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

func readVersion(ctx context.Context, command string) (string, error) {
	cmd := exec.CommandContext(ctx, command, "--version")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	m := versionPattern.Find(out)
	clear(out)
	if len(m) == 0 {
		return "", fmt.Errorf("version unavailable")
	}
	return string(m), nil
}

func skillsMatch(m *rolecfg.Manifest, getenv func(string) string) bool {
	if m == nil {
		return false
	}
	root := os.Getenv("AGENTBUS_REPO")
	if root == "" {
		manifest, err := rolecfg.ManifestPath(getenv)
		if err != nil {
			return false
		}
		root = filepath.Dir(manifest)
	}
	roles := make([]string, 0, len(m.Roles))
	for role := range m.Roles {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		profile, err := m.Resolve(role)
		if err != nil {
			return false
		}
		dest := skillsDestination(profile.Client, getenv)
		for _, name := range profile.Skills {
			target := filepath.Join(dest, name)
			resolved, err := filepath.EvalSymlinks(target)
			if err != nil || filepath.Clean(resolved) != filepath.Clean(filepath.Join(root, "skills", name)) {
				return false
			}
		}
	}
	return true
}

func skillsDestination(client string, getenv func(string) string) string {
	if value := getenv("SKILLS_DEST"); value != "" {
		return value
	}
	home := os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	dir := ".agents/skills"
	if client == "claude-code" {
		dir = ".claude/skills"
	}
	return filepath.Join(home, dir)
}

func infoMode(info os.FileInfo) os.FileMode {
	if info == nil {
		return 0
	}
	return info.Mode()
}

// clientEvidence is every verified agent's client as last observed (client
// reload spec): a reading for another process than the agent's is not fresh.
func clientEvidence(snaps map[string]bus.AgentSnapshot, obs map[string]bus.Observation, nowMs int64) []health.ClientEvidence {
	var ev []health.ClientEvidence
	for a, s := range snaps {
		if s.Pane == "" || s.PID == 0 {
			continue
		}
		o, ok := obs[a]
		e := health.ClientEvidence{Agent: a, Fresh: ok && o.Fresh(nowMs) && o.PID == s.PID, Judged: o.ClientJudged}
		if o.Update != nil {
			e.Outdated, e.Client, e.Running, e.Installed = true, o.Update.Client, o.Update.Running, o.Update.Installed
		}
		ev = append(ev, e)
	}
	return ev
}

// clientUpdateRefresh: an updated client forces its provider's model
// refresh, once per installed version (model-detection §3.5), inside the
// check's own deadline. A failure is the next pass's to retry; it never
// changes the check's outcome.
var clientUpdateRefresh = func(ctx context.Context, ev []health.ClientEvidence) {
	updates := clientUpdates(ev)
	if len(updates) == 0 {
		return
	}
	cfg, _ := models.LoadConfigWithSettings(models.ConfigPath(), serviceModelsGetenv)
	_, _ = refreshForClients(ctx, models.CachePath(), cfg.Tiers, models.Readers(models.RealEnv()), updates, time.Now())
}

// clientUpdates are the installed versions of the clients agents run
// outdated, by client.
func clientUpdates(ev []health.ClientEvidence) map[string]string {
	out := map[string]string{}
	for _, e := range ev {
		if e.Outdated && e.Client != "" && e.Installed != "" {
			out[e.Client] = e.Installed
		}
	}
	return out
}

// contextEvidence is the context check's evidence: one entry per published
// fill, known only when it is not aged.
func contextEvidence(fills map[string]bus.ContextFill, marks map[string]string, handoffs map[string]bus.Handoff, snaps map[string]bus.AgentSnapshot) []health.ContextEvidence {
	ev := make([]health.ContextEvidence, 0, len(fills))
	for a, f := range fills {
		e := health.ContextEvidence{Agent: a, Pct: f.Pct, Known: f.Known()}
		if bus.ContextEscalated(marks, a, f.Session) {
			stands := false
			if h, ok := handoffs[a]; ok {
				snap, known := snaps[a]
				void, _ := h.VoidFor(snap, known)
				stands = !void
			}
			e.Escalated = !stands
			if at := bus.MarkAt(marks, bus.ContextMark(a)); at > 0 && f.At > at {
				e.SinceAlert = time.Duration(f.At-at) * time.Millisecond
			}
		}
		ev = append(ev, e)
	}
	return ev
}

// deliveryEvidence is cmd-delivery's evidence from the consumer groups of the
// agents registered in {p}:agents only (A9): a dead group (a name never
// forgotten) keeps a lag no one will read, and once tripped "fail" for nobody.
// It returns how many groups it ignored.
func deliveryEvidence(groups []bus.CmdDeliveryGroup, registered map[string]bus.AgentSnapshot, now time.Time) (health.DeliveryEvidence, int) {
	ev, ignored := health.DeliveryEvidence{Known: true}, 0
	for _, group := range groups {
		if _, ok := registered[group.Group]; !ok {
			ignored++
			continue
		}
		if group.Pending > 0 && group.OldestAt > 0 {
			if age := now.Sub(time.UnixMilli(group.OldestAt)); age > ev.Pending {
				ev.Pending, ev.HasPending = age, true
			}
		}
		ev.Lag = max(ev.Lag, group.Lag)
	}
	return ev, ignored
}

// unlessRedisOff is check, one of Redis itself, or that there is none to check.
func unlessRedisOff(check func(context.Context) (health.Status, string, error)) func(context.Context) (health.Status, string, error) {
	return func(ctx context.Context) (health.Status, string, error) {
		if bus.RedisOff(os.Getenv) {
			return health.OK, "this machine has no Redis: broker.redis is off", nil
		}
		return check(ctx)
	}
}

// persistenceOutcome judges the broker's persistence: a refused CONFIG is
// unknown and no error (a managed broker may refuse it for good); a broker
// that could not be read is unknown with its error, so the runner sees the
// failure (reviewer-codex).
func persistenceOutcome(p bus.PersistenceConfig, err error) (health.Status, string, error) {
	switch {
	case errors.Is(err, bus.ErrConfigRefused):
		out := health.EvaluateBrokerPersistence(health.PersistenceEvidence{})
		return out.Status, out.Detail, nil
	case err != nil:
		return health.Unknown, "broker persistence unavailable", err
	}
	out := health.EvaluateBrokerPersistence(health.PersistenceEvidence{Known: true, AppendOnly: p.AppendOnly, AppendFsync: p.AppendFsync, Save: p.Save})
	return out.Status, out.Detail, nil
}

// busRefusedEvidence is bus-refused's evidence (codex-sandbox-network part
// 2): each registered agent's observation of its current process, its
// refusal's first reading; another process's reading, or an agent no longer
// registered, is not judged.
func busRefusedEvidence(snaps map[string]bus.AgentSnapshot, observed map[string]bus.Observation, nowMs int64) []health.BusRefusedEvidence {
	var ev []health.BusRefusedEvidence
	for a, s := range snaps {
		o, ok := observed[a]
		if !ok || o.PID != s.PID {
			continue
		}
		ev = append(ev, health.BusRefusedEvidence{Agent: a, Since: o.BusRefused, Fresh: o.Fresh(nowMs)})
	}
	return ev
}

// screenEvidence is screen-unknown's evidence (vt-osc-title): each agent's
// declared state and the dispatcher's last observation of its screen; an
// agent counts only when its client has a ready signature to read a screen
// with (agentstate), so a client that always reads unknown is never named.
func screenEvidence(snaps map[string]bus.AgentSnapshot, observed map[string]bus.Observation, nowMs int64) []health.ScreenEvidence {
	sigs := agentstate.Signatures()
	var ev []health.ScreenEvidence
	for a, s := range snaps {
		o, ok := observed[a]
		if !ok {
			continue
		}
		sig, has := sigs[agentstate.BusClientProfile(s.Client)]
		ev = append(ev, health.ScreenEvidence{Agent: a, Declared: s.State, Observed: o.State, Since: o.Since,
			Fresh: o.Fresh(nowMs), Judged: has && len(sig.Ready) > 0})
	}
	return ev
}

// realPorts is redis-password's reader of the broker's published ports: a
// program and its arguments, its standard output (as the disk check's
// realDiskDeps, the guard reads its call sites).
func realPorts() func(ctx context.Context, name string, args ...string) (string, error) {
	return func(ctx context.Context, name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		return string(out), err
	}
}

// redisPasswordCheck is the redis-password check: a local broker, its port
// published on loopback only, and not on the historical default password.
func redisPasswordCheck(getenv func(string) string, output func(ctx context.Context, name string, args ...string) (string, error)) func(context.Context) (health.Status, string, error) {
	return func(ctx context.Context) (health.Status, string, error) {
		host := getenv("REDIS_HOST")
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if host != "" && host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return health.Unknown, "Redis host is not locally verifiable", errors.New("external Redis host")
		}
		if getenv("REDIS_PASSWORD_FILE") != "" {
			return health.Unknown, "Redis password file cannot be classified without reading its credential", errors.New("file credential source")
		}
		// The broker's published ports, one container a line, with the
		// runtime (broker.runtime, broker-hardening step 3): docker filters on
		// the published port; podman has no publish filter, so it filters on
		// the container's name. Each program a literal: the guard reads it.
		name, out, err := "docker", "", error(nil)
		if brokerrt.Of(getenv) == brokerrt.Podman {
			name = "podman"
			out, err = output(ctx, "podman", "ps", "--filter", "name=^agent-bus-redis$", "--format", "{{.Ports}}")
		} else {
			out, err = output(ctx, "docker", "ps", "--filter", "publish=6380", "--format", "{{.Ports}}")
		}
		if err != nil {
			return health.Unknown, "the broker's port mapping unavailable (" + name + ")", err
		}
		published := strings.TrimSpace(out)
		local := published == ""
		for _, line := range strings.Split(published, "\n") {
			for _, port := range strings.Split(line, ",") {
				port = strings.TrimSpace(port)
				if !strings.Contains(port, "->") {
					continue
				}
				if strings.HasPrefix(port, "127.0.0.1:") || strings.HasPrefix(port, "[::1]:") {
					local = true
				} else {
					return health.Fail, "Redis port is published beyond loopback", nil
				}
			}
		}
		outcome := health.EvaluateRedis(local, bus.LegacyPasswordInUse(getenv))
		return outcome.Status, outcome.Detail, nil
	}
}
