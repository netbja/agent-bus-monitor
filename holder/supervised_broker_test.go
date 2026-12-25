package holder

import (
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/service"
)

// StopBroker returns once the supervisor has ended, so that a restart does not
// take the old one for the new. This process stands for the supervisor.
func TestSupervisedStopBrokerWaits(t *testing.T) {
	home := t.TempDir()
	m := Supervised{Paths: service.Paths{Home: home, StateHome: home}, StopWait: 10 * time.Second}
	if err := m.StopBroker(); err != nil {
		t.Fatalf("none runs: %v", err)
	}
	lock := BrokerSupervisorLock(m.Paths)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := pidlock.Take(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	defer signal.Stop(term)
	m.StopWait = 100 * time.Millisecond
	if err := m.StopBroker(); err == nil {
		t.Error("one that does not end is said stopped")
	}
	<-term
	m.StopWait = 10 * time.Second
	var ended atomic.Bool
	go func() {
		<-term
		time.Sleep(300 * time.Millisecond)
		ended.Store(true)
		l.Close()
	}()
	if err := m.StopBroker(); err != nil || !ended.Load() {
		t.Errorf("stop: %v, the supervisor had ended: %v", err, ended.Load())
	}
}
