package main

import (
	"context"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

const recapHistoryLimit = 1000

type healthTransitionReader interface {
	HealthTransitions(context.Context, string, int64) ([]guardian.Transition, string, error)
}

// sinceReader reads the since-left sources (busmon-kanban §6).
type sinceReader interface {
	Recent(context.Context, []string, int) ([]bus.Event, map[string]string, error)
	ServiceStates(context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error)
	Pause(context.Context) (*bus.PauseRecord, error)
	Verdicts(context.Context, string) ([]bus.Verdict, error)
	SwapLog(context.Context, string, int) ([]bus.SwapEvent, error)
}

// readSinceLeft reads what happened since the last visit: the bus's
// histories, the shared copy for what a read fails on.
func readSinceLeft(ctx context.Context, r sinceReader, st *shared, since, now time.Time, human string) sinceLeft {
	input := recapInput{Now: now, Since: since, Human: human, Errors: map[string]error{}}
	st.mu.Lock()
	input.Services = copyServices(st.svcRecs)
	input.Pause = st.pause
	input.Agents = copyAgentStates(st.agents) // the summary's target: registered, held
	input.Holds = copyHolds(st.holds)
	st.mu.Unlock()
	if pause, err := r.Pause(ctx); err != nil {
		input.Errors["Pause"] = err
	} else {
		input.Pause = pause
	}
	if _, services, err := r.ServiceStates(ctx); err != nil {
		input.Errors["Services"] = err
	} else {
		input.Services = services
	}
	if events, _, err := r.Recent(ctx, []string{"cmd"}, recapHistoryLimit); err != nil {
		input.Errors["cmd"] = err
	} else {
		input.Commands = events
	}
	if events, _, err := r.Recent(ctx, []string{"report"}, recapHistoryLimit); err != nil {
		input.Errors["report"] = err
	} else {
		input.Reports = events
	}
	if verdicts, err := r.Verdicts(ctx, ""); err != nil {
		input.Errors["verdict"] = err
	} else {
		input.Verdicts = verdicts
	}
	if swaps, err := r.SwapLog(ctx, "", recapHistoryLimit); err != nil {
		input.Errors["swap"] = err
	} else {
		input.Swaps = swaps
	}
	if hr, ok := r.(healthTransitionReader); ok {
		after := ""
		if !since.IsZero() {
			after = fmt.Sprintf("%d-0", since.UnixMilli()-1)
		}
		if rows, floor, err := hr.HealthTransitions(ctx, after, recapHistoryLimit); err != nil {
			input.Errors["Health"] = err
		} else {
			input.Health, input.HealthFloor = rows, floor
		}
	}
	return buildSinceLeft(input)
}

func copyAgentStates(src map[string]*agentState) map[string]*agentState {
	out := make(map[string]*agentState, len(src))
	for name, a := range src {
		if a != nil {
			copy := *a
			out[name] = &copy
		}
	}
	return out
}

func copyServices(src map[string]bus.ServiceRecord) map[string]bus.ServiceRecord {
	out := make(map[string]bus.ServiceRecord, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}

func copyHolds(src map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}
