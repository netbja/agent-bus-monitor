// Package cmdtest holds the test fixtures cmd/agentbus and the dispatch
// service's tests share (dispatchsvc spec §5, rule 4; architect's decision).
package cmdtest

import (
	"errors"
	"strings"

	"github.com/netbja/agent-bus-monitor/service"
)

// Manager is a service manager in memory: installed specs, active set,
// and every call.
type Manager struct {
	Specs     map[string]service.Spec
	Active    map[string]bool
	Calls     []string
	FailStart bool
	FailState bool                    // every State read fails
	StopErr   func(p, k string) error // nil = every stop succeeds
	FailList  bool                    // List fails after the first removal
	Removed   int
	OnCall    func(call string) // nil = nothing; told each start and stop as it happens
	Updater   *service.UpdaterSpec
	UpdaterOn bool
	Broker    *service.BrokerSpec // nil: its service is not installed
	BrokerOn  bool
}

func NewManager() *Manager {
	return &Manager{Specs: map[string]service.Spec{}, Active: map[string]bool{}}
}

func (f *Manager) Name() string { return "fake" }

func (f *Manager) Install(s service.Spec) (bool, error) {
	f.Calls = append(f.Calls, "install "+s.Project+" "+s.Kind)
	key := s.Project + "/" + s.Kind
	old, had := f.Specs[key]
	f.Specs[key] = s
	return !had || strings.Join(old.Args, " ") != strings.Join(s.Args, " ") || old.Exe != s.Exe, nil
}

func (f *Manager) Start(p, k string) error {
	f.Calls = append(f.Calls, "start "+p+" "+k)
	if f.OnCall != nil {
		f.OnCall("start " + p + " " + k)
	}
	if f.FailStart {
		return errors.New("start refused")
	}
	f.Active[p+"/"+k] = true
	return nil
}

func (f *Manager) Stop(p, k string) error {
	f.Calls = append(f.Calls, "stop "+p+" "+k)
	if f.OnCall != nil {
		f.OnCall("stop " + p + " " + k)
	}
	if f.StopErr != nil {
		if err := f.StopErr(p, k); err != nil {
			return err
		}
	}
	f.Active[p+"/"+k] = false
	return nil
}

func (f *Manager) Remove(p, k string) error {
	f.Calls = append(f.Calls, "remove "+p+" "+k)
	delete(f.Specs, p+"/"+k)
	f.Removed++
	delete(f.Active, p+"/"+k)
	return nil
}

func (f *Manager) State(p, k string) (service.State, error) {
	if f.FailState {
		return service.State{}, errors.New("cannot read the unit")
	}
	_, inst := f.Specs[p+"/"+k]
	st := service.State{Installed: inst, Status: "inactive (dead)"}
	if f.Active[p+"/"+k] {
		st.Active, st.Status, st.PID = true, "active (running)", 99
	}
	return st, nil
}

func (f *Manager) List() ([]service.Unit, error) {
	if f.FailList && f.Removed > 0 {
		return nil, errors.New("cannot list units")
	}
	var out []service.Unit
	for _, k := range service.Kinds {
		for key := range f.Specs {
			if p, kind, _ := strings.Cut(key, "/"); kind == k {
				out = append(out, service.Unit{Project: p, Kind: kind})
			}
		}
	}
	return out, nil
}

func (f *Manager) Saw(c string) bool {
	for _, x := range f.Calls {
		if x == c {
			return true
		}
	}
	return false
}

// The updater's unit (quiet-update-auto §4.1): Updater is its spec, nil
// while it is not installed; UpdaterOn whether it runs.

func (f *Manager) InstallUpdater(s service.UpdaterSpec) (bool, error) {
	f.Calls = append(f.Calls, "install updater")
	changed := f.Updater == nil || *f.Updater != s
	f.Updater = &s
	return changed, nil
}

func (f *Manager) StartUpdater() error {
	f.Calls = append(f.Calls, "start updater")
	if f.FailStart {
		return errors.New("start refused")
	}
	f.UpdaterOn = true
	return nil
}

func (f *Manager) StopUpdater() error {
	f.Calls = append(f.Calls, "stop updater")
	f.UpdaterOn = false
	return nil
}

func (f *Manager) RemoveUpdater() error {
	f.Calls = append(f.Calls, "remove updater")
	f.Updater, f.UpdaterOn = nil, false
	return nil
}

func (f *Manager) UpdaterState() (service.State, error) {
	if f.FailState {
		return service.State{}, errors.New("cannot read the unit")
	}
	st := service.State{Installed: f.Updater != nil, Status: "inactive (dead)"}
	if f.UpdaterOn {
		st.Active, st.Status = true, "active (running)"
	}
	return st, nil
}

// The native broker's unit (native-broker §3.1). OnCall may start a real one.

func (f *Manager) StartBroker(s service.BrokerSpec) error {
	f.Calls = append(f.Calls, "start broker")
	if f.FailStart {
		return errors.New("start refused")
	}
	f.Broker, f.BrokerOn = &s, true
	if f.OnCall != nil {
		f.OnCall("start broker")
	}
	return nil
}

func (f *Manager) StopBroker() error {
	f.Calls = append(f.Calls, "stop broker")
	f.BrokerOn = false
	if f.OnCall != nil {
		f.OnCall("stop broker")
	}
	return nil
}

func (f *Manager) RemoveBroker() error {
	err := f.StopBroker()
	f.Broker = nil
	return err
}

func (f *Manager) BrokerState() (service.State, error) {
	return service.State{Installed: f.Broker != nil, Active: f.BrokerOn, Status: "fake"}, nil
}
