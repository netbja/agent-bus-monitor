package main

import (
	"context"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/memory"
	"github.com/netbja/agent-bus-monitor/mission"
)

// brokerIdeasOf reads the project's ideas from the broker ({p}:ideas, ideas
// slice 1): the same list on every host, a laptop's busmon too. Read-only.
func brokerIdeasOf(ctx context.Context, b *bus.Bus) func() ([]bus.Idea, error) {
	return func() ([]bus.Idea, error) {
		cc, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		return b.Ideas(cc)
	}
}

// localNotesOf reads the idea notes (memory.OpenQuestions) in the project's
// checkout on this machine, the template's working_dir; nil when there is
// none (a laptop's busmon: the broker's ideas only). Read-only.
func localNotesOf(project string, getenv func(string) string) func() ([]memory.Question, error) {
	root := projectCheckout(project, getenv)
	if root == "" {
		return nil
	}
	return func() ([]memory.Question, error) { return memory.OpenQuestions(root) }
}

// wireLocalReaders gives st the readers of this machine's side of project:
// the trust line's, and its checkout's idea notes and releases (nil without
// a checkout here).
func wireLocalReaders(st *shared, project string, getenv func(string) string) {
	st.trustOf, st.notesOf, st.releasesOf = localTrustOf(project, getenv), localNotesOf(project, getenv), localReleasesOf(project, getenv)
	st.sameProviderOf = localSameProviderOf(project, getenv)     // single-approval step 3b
	st.baseOfferOf = localBaseOfferOf(project, getenv)           // delivery-base-ui §4
	st.runStopOf = localRunStopOf(project, getenv)               // team-start-proposal
	st.forge = localForgeOf(project, getenv)                     // plan-lifecycle §A6
	st.codeIntelRolesOf = localCodeIntelRolesOf(project, getenv) // code-intel-4b
	st.lspServersOf = localLspServersOf(getenv)                  // dev-review §E2
}

// localForgeOf is the forge of project's checkout on this machine, as
// deliver resolves it (delivery.forge, the origin remote); the zero Forge
// without a checkout here: no merge command is named then.
func localForgeOf(project string, getenv func(string) string) forge.Forge {
	return forgeOfCheckout(projectCheckout(project, getenv), getenv)
}

// forgeOfCheckout is the forge of the checkout at root ("" none: the zero
// Forge).
func forgeOfCheckout(root string, getenv func(string) string) forge.Forge {
	if root == "" {
		return forge.Forge{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second) // once, at start: never holds it up
	defer cancel()
	origin, err := mission.Git{Repo: root}.Run(ctx, "remote", "get-url", "origin")
	has := err == nil && strings.TrimSpace(origin) != ""
	return forge.Resolve(config.Machine(getenv).String("delivery.forge"), strings.TrimSpace(origin), has)
}

// readIdeas refreshes the shared ideas and idea notes at the requests'
// cadence, each read before the lock. A failed read keeps the last list and
// flags it.
func readIdeas(st *shared) {
	if st.ideasOf != nil {
		ideas, err := st.ideasOf()
		st.mu.Lock()
		st.ideasErr = err != nil
		if err == nil {
			st.ideas = ideas
		}
		st.mu.Unlock()
	}
	if st.notesOf != nil {
		notes, err := st.notesOf()
		st.mu.Lock()
		st.notesErr = err != nil
		if err == nil {
			st.notes = notes
		}
		st.mu.Unlock()
	}
}

// workInput is the model's input from the snapshot and the views refresh
// already computed.
func (m *Model) workInput() workInput {
	s := m.snap
	return workInput{forYou: m.forYou, reqs: m.lists.reqView, requests: s.requests, plan: s.planState,
		agents: s.agents, pilot: s.pilot, ideas: s.ideas, ideasErr: s.ideasErr, notes: s.notes, notesErr: s.notesErr, now: m.now}
}
