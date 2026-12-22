package holder

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// checkWait bounds a check: its program's start and its end.
const checkWait = 5 * time.Second

// checkArgv is what a check runs in place of the role's launch: no client,
// no project code.
var checkArgv = []string{"env", "true"}

// check answers whether start(f) would work (dev-review D.4 step 5): the
// launch resolves, its launcher is executable, its directory exists, and
// checkArgv exits 0 within checkWait through start's own path, its PTY and
// its cgroup or scope. It registers no terminal, tells its program none, and
// does not hold the server's lock while it waits: every List would wait too.
// It takes a terminal number, never given again, to name its scope or
// cgroup, so a crash leaves one the start sweep knows.
func (s *Server) check(f Start) Reply {
	cmd, ws, refused := s.launch(f)
	if refused != nil {
		return *refused
	}
	if err := launchable(cmd); err != nil {
		return errReply(CodeRefused, "check %s: %v", f.Role, err)
	}
	s.mu.Lock()
	if s.stopping() {
		s.mu.Unlock()
		return errReply(CodeDraining, "the holder is stopping")
	}
	id := s.number()
	s.scopeStops.Add(1) // Shutdown waits for it
	s.mu.Unlock()
	defer s.scopeStops.Done()
	wait := s.cfg.checkWait
	if wait <= 0 {
		wait = checkWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	cmd.Argv = checkArgv
	// Blank, not absent: the holder's own environment may name a terminal (an
	// up run from inside one).
	p, err := s.spawn(id, f.Role, cmd, ws, "AGENTBUS_TERM_ID=", "AGENTBUS_HOST=")
	if err != nil {
		return errReply(CodeFailed, "check %s: %v", f.Role, err)
	}
	ended := make(chan error, 1)
	go func() {
		err := p.cmd.Wait()
		track(p.cmd.Process.Pid, false)
		ended <- err
	}()
	kill := func(why error) error {
		_ = p.cmd.Process.Kill() // what it left behind goes with its scope or cgroup, below
		select {
		case <-ended:
		case <-time.After(time.Second): // unkillable: answered all the same
		}
		return why
	}
	select {
	case err = <-ended:
	case <-timer.C:
		err = kill(fmt.Errorf("no end within %v", wait))
	case <-s.stop:
		err = kill(errors.New("the holder is stopping"))
	}
	_ = p.pty.Close()
	s.endHold(id, f.Role, p.scope, p.cgroup)
	if err != nil {
		return errReply(CodeFailed, "check %s: %v did not run as a start would: %v", f.Role, checkArgv, err)
	}
	return Reply{}
}

// launchable: cmd's launcher is an executable file and its directory exists.
func launchable(cmd Command) error {
	prog := cmd.Launcher
	if prog == "" {
		prog = cmd.Argv[0]
	}
	if _, err := exec.LookPath(prog); err != nil {
		return fmt.Errorf("its launcher: %w", err)
	}
	if cmd.Dir == "" {
		return nil
	}
	st, err := os.Stat(cmd.Dir)
	if err != nil {
		return fmt.Errorf("its directory: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("its directory: %s is not one", cmd.Dir)
	}
	return nil
}
