package health

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/service"
)

// The holder's checks (herdr exit spec 4.4, 4.4a). Each build of the
// project's holder, as the service manager and its socket report it.
type HolderBuild struct {
	Key, Raw string
	Current  bool          // the build of the agentbus that measures
	Unit     bool          // its unit (or launchd job) is installed
	Active   bool          // the manager runs it, or is starting it
	Answers  bool          // its socket answers
	Terms    int           // its live terminals, when it answers
	Since    time.Duration // how long its socket has existed, when it answers
	Started  time.Time     // its socket's modification time, when it answers: the holder's start (an episode of §6.2)
	Binary   bool          // its binary copy is on disk
	Memory   *HolderMemory // its unit's memory, when it answers from one (agent-resource-limits §3.1)
	Most     *HolderTop    // its agent using the most memory, when observed (step 3e)
}

// HolderAgent is an agent whose last proved identity is a holder terminal
// (its pane "<build key>/<terminal>"), with that proof's age on Redis's clock.
type HolderAgent struct {
	Name, Key, Term string
	ProvedAgo       time.Duration
	IdentTS         int64 // the proof's time (ms, Redis time): the agent's incarnation
	// Presence is bus.Presence's word for it (cleaning-up-agents §3),
	// judged by the caller; "" not judged.
	Presence string
}

// HolderProof is an agent's last proved identity as {p}:agents records it:
// its pane, its verified pid (0: unproved) and when (ms, Redis time), its
// declared state, and whether that process still runs on this host (same
// pid and start time, same boot).
type HolderProof struct {
	Name, Pane, State string
	PID               int
	IdentTS           int64
	Alive             bool
	Presence          string // bus.Presence's word, "" not judged
}

// WithHolderAgents adds to e the agents proved in a holder terminal (their
// pane "<build key>/<terminal>") whose proved process no longer runs, each
// with its proof's age on Redis's clock (redisNow), for holder_restarted.
// Left out: an agent whose process still runs (a restart kills every
// process the holder held, so a live one was not lost; a terminal id reused
// after the restart changes nothing), one declared done (its terminal ended
// by itself), and any other.
func WithHolderAgents(e HolderEvidence, proofs []HolderProof, redisNow time.Time) HolderEvidence {
	e.AgentsKnown = true
	sorted := slices.Clone(proofs)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, p := range sorted {
		key, term, ok := HolderPane(p.Pane)
		if !ok || p.PID <= 0 || p.IdentTS <= 0 || p.Alive || p.State == "done" {
			continue
		}
		e.Agents = append(e.Agents, HolderAgent{Name: p.Name, Key: key, Term: term, ProvedAgo: redisNow.Sub(time.UnixMilli(p.IdentTS)), IdentTS: p.IdentTS, Presence: p.Presence})
	}
	return e
}

// HolderPane splits an agent's pane into a holder's build key and terminal
// id; ok is false for anything else.
func HolderPane(pane string) (key, term string, ok bool) {
	key, term, found := strings.Cut(pane, "/")
	if !found || !service.ValidBuildKey(key) || !holderTermID.MatchString(term) {
		return "", "", false
	}
	return key, term, true
}

var holderTermID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// HolderEvidence is every build found: units, sockets and binary copies.
type HolderEvidence struct {
	Known  bool
	Builds []HolderBuild
	// The agents proved in a holder terminal (holder_restarted); unread
	// when AgentsKnown is false.
	AgentsKnown bool
	Agents      []HolderAgent
	// RelaunchPace is self-repair's wait between two relaunches of the
	// project (selfrepair.ProjectPause), for the warn's queue; 0: not said.
	RelaunchPace time.Duration
}

func (e HolderEvidence) current() (HolderBuild, bool) {
	for _, b := range e.Builds {
		if b.Current {
			return b, true
		}
	}
	return HolderBuild{}, false
}

// EvaluateHolder: fail when the current build's unit is installed and no
// holder of the project answers (every agent it held is gone; sentinel may
// start it once). No unit for the current build: nothing to measure.
func EvaluateHolder(e HolderEvidence) Outcome {
	if !e.Known {
		return Outcome{Status: Unknown, Detail: "holder units or sockets unavailable"}
	}
	cur, ok := e.current()
	if !ok || !cur.Unit {
		return Outcome{Status: OK, Detail: "no holder service for this build"}
	}
	if cur.Answers {
		w := holderRestarted(e)
		g, lost := holderGone(e)
		switch {
		case w != "" && g != "":
			return Outcome{Status: Warn, Detail: w + "; " + g}
		case w != "":
			return Outcome{Status: Warn, Detail: w}
		case g != "" && lost:
			return Outcome{Status: Warn, Detail: g}
		}
		detail := fmt.Sprintf("holder build %s answers, %d terminal(s)", cur.Raw, cur.Terms)
		if g != "" { // every agent of a gone build stopped: recorded, no fault
			detail += "; " + g
		}
		return Outcome{Status: OK, Detail: detail}
	}
	for _, b := range e.Builds {
		if b.Answers {
			return Outcome{Status: Fail, Detail: fmt.Sprintf("the current build %s's holder does not answer (build %s still does)", cur.Raw, b.Raw)}
		}
	}
	return Outcome{Status: Fail, Detail: fmt.Sprintf("the holder service of build %s is installed and no holder answers", cur.Raw)}
}

// holderRestarted is the holder_restarted warning (spec 4.4a), "" when
// none: a holder that answers started after an agent's last proof in one of
// its terminals, and that agent's process is gone (WithHolderAgents keeps
// only those), so it died with the holder's old process. The socket's age (this host's clock) and the proof's
// (Redis's) are each measured on their own clock.
func holderRestarted(e HolderEvidence) string {
	if !e.AgentsKnown {
		return ""
	}
	var parts []string
	for _, b := range e.Builds {
		if !b.Answers {
			continue
		}
		var lost []string
		for _, a := range e.Agents {
			if a.Key == b.Key && a.ProvedAgo > b.Since {
				lost = append(lost, a.Name)
			}
		}
		if len(lost) > 0 {
			sort.Strings(lost)
			part := fmt.Sprintf("holder build %s restarted %s ago: %d agent(s) lost: %s", b.Raw, b.Since.Round(time.Second), len(lost), strings.Join(lost, ", "))
			if e.RelaunchPace > 0 { // H3: the queue self-repair works through
				part += fmt.Sprintf("; %d waiting for self-repair, one relaunch every %s, master first", len(lost), e.RelaunchPace)
				if len(lost) > 1 {
					part += fmt.Sprintf(", the last in about %s", time.Duration(len(lost)-1)*e.RelaunchPace)
				}
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "; ") + " (agentbus up or self-repair brings them back; nothing is relaunched by itself)"
}

// holderGone is §6.1's line (cleaning-up-agents, step 3), "" when none: a
// build no holder of the project answers, whose agents' proved process is
// gone and not done (WithHolderAgents keeps only those), each named with its
// presence: "holder build <K> gone: 2 agent(s): docs lost, architect
// stopped". A parked or running agent is not counted (it was not lost with
// the build). lost: one of them is lost, or its presence was not judged
// (never taken for stopped). Read only while a holder answers: with none,
// no presence can be judged, and the fail says it.
func holderGone(e HolderEvidence) (string, bool) {
	if !e.AgentsKnown {
		return "", false
	}
	answers, raw := map[string]bool{}, map[string]string{}
	for _, b := range e.Builds {
		answers[b.Key] = answers[b.Key] || b.Answers
		if b.Raw != "" {
			raw[b.Key] = b.Raw
		}
	}
	byKey := map[string][]HolderAgent{}
	for _, a := range e.Agents {
		if answers[a.Key] || a.Presence == PresenceParked || a.Presence == PresenceRunning {
			continue
		}
		byKey[a.Key] = append(byKey[a.Key], a)
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	lost := false
	for _, k := range keys {
		as := byKey[k]
		sort.Slice(as, func(i, j int) bool { return as[i].Name < as[j].Name })
		names := make([]string, len(as))
		for i, a := range as {
			word := a.Presence
			if word == "" {
				word = "presence unknown"
			}
			if word != PresenceStopped {
				lost = true
			}
			names[i] = a.Name + " " + word
		}
		name := k
		if r, ok := raw[k]; ok {
			name = r
		}
		parts = append(parts, fmt.Sprintf("holder build %s gone: %d agent(s): %s", name, len(as), strings.Join(names, ", ")))
	}
	return strings.Join(parts, "; "), lost
}

// EvaluateHolderDraining: warn while an older build still holds terminals
// (an upgrade drains, never restarts; spec 4.4). One that answers with none
// is about to exit. The drain's age is the current build's socket age (it
// began when that holder came), the old build's own when the current one
// does not answer. Past staleAfter it fails (agent-resource-limits §3.2),
// naming held[key], the agents still in that build, and what ends the drain
// (agentbus holder drain); nothing ends it by itself.
func EvaluateHolderDraining(e HolderEvidence, staleAfter time.Duration, held map[string][]string, project string) Outcome {
	return EvaluateHolderDrainingApproved(e, staleAfter, held, project, nil)
}

// DrainApproved is a drain the person approved by a typed yes to the
// updater's drain ask for this build, which the updater retries every 5
// minutes (quiet-update-drain §5.3): the ask, and why an agent is still on
// the old holder (nil: not said).
type DrainApproved struct {
	Ask string
	Why func(agent string) string
}

// EvaluateHolderDrainingApproved is EvaluateHolderDraining, except that past
// staleAfter an approved drain keeps it warn (amber) until every agent has
// moved, each agent left named with why. nil approved: as before.
func EvaluateHolderDrainingApproved(e HolderEvidence, staleAfter time.Duration, held map[string][]string, project string, approved *DrainApproved) Outcome {
	if !e.Known {
		return Outcome{Status: Unknown, Detail: "holder sockets unavailable"}
	}
	cur, curOK := e.current()
	var old, stale, tags []string
	terms := 0
	for _, b := range e.Builds {
		if b.Current || !b.Answers || b.Terms == 0 {
			continue
		}
		terms += b.Terms
		tags = append(tags, buildTag(b.Raw))
		age := b.Since
		if curOK && cur.Answers {
			age = cur.Since
		}
		old = append(old, fmt.Sprintf("build %s: %d terminal(s), draining for %s", b.Raw, b.Terms, textfmt.RunDuration(age)))
		if age < staleAfter {
			continue
		}
		if names, ok := held[b.Key]; ok && len(names) > 0 {
			if approved != nil && approved.Why != nil {
				names = slices.Clone(names)
				for i, n := range names {
					if w := approved.Why(n); w != "" {
						names[i] = n + " (" + w + ")"
					}
				}
			}
			stale = append(stale, fmt.Sprintf("build %s holds %s", b.Raw, strings.Join(names, ", ")))
		} else {
			stale = append(stale, fmt.Sprintf("build %s: agents unknown", b.Raw))
		}
	}
	if len(old) == 0 {
		return Outcome{Status: OK, Detail: "no older holder build holds a terminal"}
	}
	// The first line is short, for busmon's alert line (busmon-future step
	// 1b: busmon never parses the prose); the full text follows for Health.
	first := textfmt.Count(terms, "terminal") + " still on old build " + tags[0]
	if len(tags) > 1 {
		first = textfmt.Count(terms, "terminal") + " still on " + strconv.Itoa(len(tags)) + " old builds"
	}
	detail := first + "\nan older holder still holds agents: " + strings.Join(old, "; ")
	if len(stale) == 0 {
		return Outcome{Status: Warn, Detail: detail}
	}
	if approved != nil {
		return Outcome{Status: Warn, Detail: fmt.Sprintf("%s; the person approved the drain (ask %s): it is retried every 5 minutes until every agent has moved: %s",
			detail, approved.Ask, strings.Join(stale, "; "))}
	}
	// holder drain relaunches each agent onto the current build, one at a
	// time; reload does one. Never service restart holder: it restarts the
	// current build and kills its agents (foureyes).
	return Outcome{Status: Fail, Detail: fmt.Sprintf("%s; past limits.holder_drain_stale_after (%s): %s: agentbus holder drain %s relaunches them onto the current build (agentbus --project %s reload <agent> for one)",
		detail, textfmt.RunDuration(staleAfter), strings.Join(stale, "; "), project, project)}
}

// EvaluateHolderLeftovers: warn when an older build that neither runs nor
// answers still has its unit or binary copy: a gc did not remove it.
func EvaluateHolderLeftovers(e HolderEvidence) Outcome {
	if !e.Known {
		return Outcome{Status: Unknown, Detail: "holder units or binary copies unavailable"}
	}
	var left []string
	for _, b := range e.Builds {
		if b.Current || b.Active || b.Answers || (!b.Unit && !b.Binary) {
			continue
		}
		var what []string
		if b.Unit {
			what = append(what, "unit")
		}
		if b.Binary {
			what = append(what, "binary")
		}
		left = append(left, "build "+b.Raw+" ("+strings.Join(what, ", ")+")")
	}
	if len(left) == 0 {
		return Outcome{Status: OK, Detail: "no older holder build left"}
	}
	return Outcome{Status: Warn, Detail: "older holder builds left after the gc: " + strings.Join(left, "; ")}
}

// gitSuffix is git describe's suffix on a build: -<n>-g<sha>, and a +<meta>.
var gitSuffix = regexp.MustCompile(`(-[0-9]+-g[0-9a-f]+)?(\+.*)?$`)

// buildTag is a build's tag: raw cut before git describe's suffix
// ("v0.35.0-2-gaf348865+af3488658bd8" is v0.35.0).
func buildTag(raw string) string { return gitSuffix.ReplaceAllString(raw, "") }
