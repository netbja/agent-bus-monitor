package holder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/service"
)

// Supervised is also the native broker's manager where there is none
// (native-broker §3.1): a detached `agentbus broker supervise`. It has no
// record: it holds BrokerSupervisorLock as long as it lives, and its pid is
// written there.
var _ service.BrokerManager = Supervised{}

// BrokerSupervisorLock is the lock the broker's supervisor holds.
func BrokerSupervisorLock(p service.Paths) string {
	return filepath.Join(p.StateHome, "agentbus", "broker-supervisor.lock")
}

func (m Supervised) StartBroker(s service.BrokerSpec) error {
	if err := livebroker.Refuse(BrokerSupervisorLock(m.Paths), s.Paths.BrokerDir()); err != nil {
		return err
	}
	lock, log := BrokerSupervisorLock(m.Paths), m.Paths.BrokerLog()
	if pid, err := pidlock.Holder(lock); err != nil || pid != 0 {
		return err
	}
	for _, f := range []string{lock, log} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			return err
		}
	}
	spawn := m.Spawn
	if spawn == nil {
		spawn = spawnDetached
	}
	// Of two started at once, the second finds the lock held and ends.
	_, err := spawn(s.Argv("supervise"), m.Paths.Home, log)
	return err
}

func (m Supervised) StopBroker() error {
	if err := livebroker.Refuse(BrokerSupervisorLock(m.Paths)); err != nil {
		return err
	}
	lock := BrokerSupervisorLock(m.Paths)
	pid, err := pidlock.Holder(lock)
	if err != nil || pid == 0 {
		return err
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("supervisor: stopping the broker (pid %d): %w", pid, err)
	}
	wait := m.StopWait
	if wait == 0 {
		wait = 60 * time.Second // it closes each project's file
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if now, err := pidlock.Holder(lock); err != nil || now != pid {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("supervisor: the broker (pid %d) still runs %v after SIGTERM", pid, wait)
		}
	}
}

// RemoveBroker is StopBroker: nothing is installed.
func (m Supervised) RemoveBroker() error { return m.StopBroker() }

func (m Supervised) BrokerState() (service.State, error) {
	pid, err := pidlock.Holder(BrokerSupervisorLock(m.Paths))
	if err != nil || pid == 0 {
		return service.State{Status: "not running"}, err
	}
	return service.State{Installed: true, Active: true, Status: "supervised", PID: pid}, nil
}
