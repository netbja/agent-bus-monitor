package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"os/user"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"

	"github.com/netbja/agent-bus-monitor/service"
)

// upLinger is up's linger line (resource-limits §12.1 item 5, the person's
// option 1): one status line, linger: enabled or disabled. Off, --yes runs
// loginctl enable-linger (the holder then starts at boot and survives
// logout); without it nothing changes and the line names how. A refused
// enable (polkit) is said, and up goes on: it fails no unit. Linger is never
// disabled. Only under the systemd user manager, which linger concerns.
func upLinger(d upDeps, m service.Manager, yes bool, stdout io.Writer) {
	if d.Linger == nil || m.Name() != "systemd" {
		return
	}
	switch d.Linger() {
	case "yes":
		fmt.Fprintln(stdout, "linger: enabled")
		return
	case "no":
	default:
		fmt.Fprintln(stdout, "linger: unknown (loginctl did not say)")
		return
	}
	if !yes {
		fmt.Fprintln(stdout, "linger: disabled; run: agentbus up --yes (or loginctl enable-linger $USER)")
		return
	}
	if err := d.EnableLinger(); err != nil {
		fmt.Fprintf(stdout, "linger: disabled: loginctl enable-linger failed: %s; run it yourself: loginctl enable-linger $USER\n", textfmt.OneLine(err.Error()))
		return
	}
	fmt.Fprintln(stdout, "linger: enabled (by --yes)")
}

// realLinger reads loginctl on Linux, bounded; nil elsewhere.
func realLinger(goos string) func() string {
	if goos != "linux" {
		return nil
	}
	return func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return cgroot.Linger(ctx)
	}
}

// lingerArgv is loginctl's: never a password prompt, so a refusal that
// wants authentication is printed and up goes on (foureyes on 4d-3).
func lingerArgv(user string) []string {
	return []string{"--no-ask-password", "enable-linger", user}
}

// enableLinger runs loginctl enable-linger for this user; its own words on
// a failure.
func enableLinger() error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	out, err := exec.Command("loginctl", lingerArgv(u.Username)...).CombinedOutput()
	if err != nil {
		if s := textfmt.OneLine(string(out)); s != "" {
			return fmt.Errorf("%s", s)
		}
		return err
	}
	return nil
}
