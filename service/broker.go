package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

// The native broker's service (native-broker §3.1): one per host, no project.
// It runs `agentbus broker run`, starts when the person logs in whatever
// services.start_at_login says (every project waits for it), and stops
// answering what it was sent. Like the updater's, its names are never listed as
// a project's service nor as a holder.

// BrokerUnitName is the broker's systemd unit; BrokerLabel its launchd job.
const (
	BrokerUnitName = "agentbus-broker.service"
	BrokerLabel    = "dev.agentbus.broker"
)

// BrokerDir is where the native broker keeps everything: its socket and one
// file per project.
func (p Paths) BrokerDir() string { return filepath.Join(p.DataHome, "agentbus", "broker") }

// BrokerFile is project's there.
func (p Paths) BrokerFile(project string) string {
	return filepath.Join(p.BrokerDir(), project+".db")
}

// BrokerProjects are the projects the native broker has, by their files. A file
// whose name is no project's is not one, as for the broker.
func (p Paths) BrokerProjects() ([]string, error) {
	if err := livebroker.Refuse(p.BrokerDir()); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(p.BrokerDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".db"); ok && e.Type().IsRegular() && config.ValidProjectName(name) {
			out = append(out, name)
		}
	}
	return out, err
}

// BrokerLog is where the broker's words go without a journal.
func (p Paths) BrokerLog() string {
	return filepath.Join(p.StateHome, "agentbus", "logs", "broker.log")
}

// BrokerSpec is the broker's unit: the agentbus it runs. The directory is named,
// as the manager's environment may resolve the XDG directories differently.
type BrokerSpec struct {
	Exe   string
	Paths Paths
}

// Argv is `<exe> broker <verb> --dir <dir>`.
func (s BrokerSpec) Argv(verb string) []string {
	return []string{s.Exe, "broker", verb, "--dir", s.Paths.BrokerDir()}
}

// BrokerManager is the service manager's side of the broker's unit.
type BrokerManager interface {
	// StartBroker writes the unit and starts it; one that runs is left as it is.
	StartBroker(s BrokerSpec) error
	// StopBroker stops it. Its unit stays: a login or an up starts it again.
	StopBroker() error
	// RemoveBroker stops it and deletes its unit; a missing one is no error.
	RemoveBroker() error
	BrokerState() (State, error)
}

var (
	_ BrokerManager = Systemd{}
	_ BrokerManager = Launchd{}
)

// --- systemd ---

func (m Systemd) brokerPath() string { return filepath.Join(m.dir(), BrokerUnitName) }

func systemdBrokerUnit(s BrokerSpec) string {
	words := make([]string, 0, 5)
	for _, a := range s.Argv("run") {
		words = append(words, systemdQuote(a))
	}
	var b strings.Builder
	b.WriteString("# Written by agentbus (the native broker, one per host); `agentbus broker remove` deletes it.\n")
	b.WriteString("[Unit]\nDescription=agentbus native broker\n")
	fmt.Fprintf(&b, "StartLimitIntervalSec=%d\nStartLimitBurst=%d\n\n", holderStartInterval, holderStartBurst)
	fmt.Fprintf(&b, "[Service]\nType=simple\nExecStart=%s\n", strings.Join(words, " "))
	// Exit 0 is a stop asked for. The stop closes each project's file, which
	// ends its log: it is given time.
	fmt.Fprintf(&b, "Restart=on-failure\nRestartSec=%d\nTimeoutStopSec=60\n", holderRestartSec)
	return b.String() + systemdInstall
}

func (m Systemd) StartBroker(s BrokerSpec) error {
	if err := livebroker.Refuse(m.brokerPath(), s.Paths.BrokerDir()); err != nil {
		return err
	}
	changed, err := writeIfChanged(m.brokerPath(), systemdBrokerUnit(s))
	if err != nil {
		return err
	}
	if changed {
		if err := m.ctl("daemon-reload"); err != nil {
			return err
		}
	}
	if err := m.ctl("enable", BrokerUnitName); err != nil {
		return err
	}
	_ = m.ctl("reset-failed", BrokerUnitName) // a spent start limit would refuse the start
	return m.ctl("start", BrokerUnitName)
}

func (m Systemd) StopBroker() error {
	if err := livebroker.Refuse(m.brokerPath()); err != nil {
		return err
	}
	if _, err := os.Stat(m.brokerPath()); os.IsNotExist(err) {
		return nil
	}
	return m.ctl("stop", BrokerUnitName)
}

func (m Systemd) RemoveBroker() error {
	if err := livebroker.Refuse(m.brokerPath()); err != nil {
		return err
	}
	if _, err := os.Stat(m.brokerPath()); os.IsNotExist(err) {
		return nil
	}
	if err := m.ctl("stop", BrokerUnitName); err != nil {
		return err
	}
	if err := m.ctl("disable", BrokerUnitName); err != nil {
		return err
	}
	if err := os.Remove(m.brokerPath()); err != nil {
		return err
	}
	_ = m.ctl("reset-failed", BrokerUnitName)
	return m.ctl("daemon-reload")
}

func (m Systemd) BrokerState() (State, error) { return m.showState(BrokerUnitName, m.brokerPath()) }

// --- launchd ---

// brokerPath is in LaunchAgents, which launchd loads at login: the job has no
// other place.
func (m Launchd) brokerPath() string {
	return filepath.Join(m.Paths.Home, "Library", "LaunchAgents", BrokerLabel+".plist")
}

func launchdBrokerPlist(s BrokerSpec) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<!-- " + launchdMark + " (the native broker, one per host); `agentbus broker remove` deletes it. -->\n")
	b.WriteString(`<plist version="1.0"><dict>` + "\n")
	fmt.Fprintf(&b, "<key>Label</key><string>%s</string>\n", BrokerLabel)
	b.WriteString("<key>ProgramArguments</key><array>")
	for _, a := range s.Argv("run") {
		fmt.Fprintf(&b, "<string>%s</string>", xmlEscape(a))
	}
	b.WriteString("</array>\n")
	b.WriteString("<key>RunAtLoad</key><true/>\n")
	b.WriteString("<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>\n")
	fmt.Fprintf(&b, "<key>ThrottleInterval</key><integer>%d</integer>\n", holderThrottleSecond)
	b.WriteString("<key>ExitTimeOut</key><integer>60</integer>\n")
	b.WriteString("<key>StandardOutPath</key><string>/dev/null</string>\n")
	fmt.Fprintf(&b, "<key>StandardErrorPath</key><string>%s</string>\n", xmlEscape(s.Paths.BrokerLog()))
	b.WriteString("</dict></plist>\n")
	return b.String()
}

func (m Launchd) StartBroker(s BrokerSpec) error {
	if err := livebroker.Refuse(m.brokerPath(), s.Paths.BrokerDir()); err != nil {
		return err
	}
	if st, err := m.BrokerState(); err != nil || st.Active {
		return err
	}
	if _, err := ours(m.brokerPath()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Paths.BrokerLog()), 0o700); err != nil {
		return err
	}
	changed, err := writeIfChanged(m.brokerPath(), launchdBrokerPlist(s))
	if err != nil {
		return err
	}
	if changed { // a job loaded from the old one keeps it
		if err := m.StopBroker(); err != nil {
			return err
		}
	}
	return m.startJob(BrokerLabel, m.brokerPath())
}

// brokerUnloadIn is a little more than the job's ExitTimeOut.
var brokerUnloadIn = 65 * time.Second

// StopBroker returns once launchd has unloaded the job: a start while it still
// ends would find it running, and start nothing.
func (m Launchd) StopBroker() error {
	if err := livebroker.Refuse(m.brokerPath()); err != nil {
		return err
	}
	if err := m.stopJob(BrokerLabel); err != nil {
		return err
	}
	for end := time.Now().Add(brokerUnloadIn); m.loadedLabel(BrokerLabel); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			return fmt.Errorf("launchd: %s is still loaded %v after its bootout", BrokerLabel, brokerUnloadIn)
		}
	}
	return nil
}

func (m Launchd) RemoveBroker() error {
	if err := livebroker.Refuse(m.brokerPath()); err != nil {
		return err
	}
	mine, err := ours(m.brokerPath())
	if err != nil {
		return err
	}
	if err := m.StopBroker(); err != nil || !mine {
		return err
	}
	return os.Remove(m.brokerPath())
}

func (m Launchd) BrokerState() (State, error) { return m.jobState(BrokerLabel, m.brokerPath()) }
