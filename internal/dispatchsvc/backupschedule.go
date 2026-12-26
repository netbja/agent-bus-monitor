package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// The daily backup (backup spec, "Schedule"): the dispatch service's chore
// calls scheduledBackupPass every hour while it holds its lease. With
// backup.schedule = daily it makes one archive of every project of this
// host when any of them has no archive covering it younger than a day, under
// a host-local try-lock, the coverage judged again once the lock is held:
// every project's service runs the chore, one archive is made.

// backupDueAfter is how old the newest archive covering a project may be.
const backupDueAfter = 24 * time.Hour

func serviceBackup(log io.Writer) dispatch.BackupConfig {
	d := backup.RealDeps("")
	return dispatch.BackupConfig{Pass: func(ctx context.Context) error { return scheduledBackupPass(ctx, d, log) }}
}

func scheduledBackupPass(ctx context.Context, d backup.Deps, log io.Writer) error {
	r := config.Machine(d.Getenv)
	if r.String("backup.schedule") != "daily" {
		return nil
	}
	dir, _, err := config.BackupDir(r, d.Getenv)
	if err != nil {
		return err
	}
	paths, err := service.PathsFrom(d.Getenv)
	if err != nil {
		return err
	}
	c, err := d.Dial()
	if err != nil {
		return fmt.Errorf("the broker: %w", err)
	}
	defer c.Close() // the service runs for days: one client per pass, closed (foureyes)
	projectsDir := rolecfg.ProjectsDir(d.Getenv)
	projects, err := d.HostProjects(ctx, c, projectsDir)
	if err != nil || len(projects) == 0 {
		return err
	}
	now := d.Now().UTC()
	if due, err := backupDue(dir, d.Host, projects, now); err != nil || !due {
		return err
	}
	unlock, err := backupLock(filepath.Join(paths.StateHome, "agentbus"))
	if errors.Is(err, errBackupLocked) {
		return nil // another project's chore is making it
	}
	if err != nil {
		return err
	}
	defer unlock()
	if due, err := backupDue(dir, d.Host, projects, now); err != nil || !due {
		return err // made by the chore that held the lock before
	}
	run := backup.ScheduledRun{At: now, Projects: projects}
	record := func() {
		if err := backup.RecordScheduled(backup.LastPath(paths), run); err != nil {
			fmt.Fprintf(log, "backup: recording the scheduled run: %v\n", err)
		}
	}
	files, left, notes := backup.Gather(projects, backup.Locations{
		ConfigDir: filepath.Dir(config.Path(d.Getenv)), ProjectsDir: projectsDir,
		PasswordFile: bus.PasswordFile(d.Getenv), EnvFile: paths.EnvFile})
	job := backup.Job{Projects: projects, Dir: dir, Now: now, Files: files, Left: left, Scheduled: true,
		Notes: append(notes, "made by the daily schedule (backup.schedule = daily)")}
	// Secrets unattended only with a recipient: no private key, no prompt.
	// With one and no age, the archive is still made without them, and the
	// run records the error (a backup without its secrets beats none).
	if recipient := r.String("backup.age_recipient"); recipient != "" {
		if age, err := d.LookPath("age"); err != nil {
			run.SecretsError = "age is not on the service's PATH: the secrets were left out"
		} else {
			job.Secrets, job.Recipient, job.Age = backup.Secrets(projects, backup.Locations{
				PasswordFile: bus.PasswordFile(d.Getenv), EnvFile: paths.EnvFile}), recipient, age
			job.Left = nil
		}
	}
	awaitNative(ctx, paths)
	res, err := backup.MakeArchive(ctx, c, d, r, paths, job, log, log)
	if err != nil {
		run.Error = err.Error()
		record()
		return err
	}
	run.Archive, run.Exec = res.Name, map[string]string{}
	for p, e := range res.Exec {
		run.Exec[p] = e.Round(time.Microsecond).String()
	}
	if err := res.Err(); err != nil {
		run.Error = err.Error()
	}
	record()
	if run.Error != "" {
		return errors.New(run.Error)
	}
	if run.SecretsError != "" {
		return errors.New(run.SecretsError)
	}
	return nil
}

// nativeWait is how long a backup waits for the native broker to answer.
var nativeWait = 2 * time.Minute

// awaitNative waits for the native broker when this host has a project on it: one
// left out because the broker was restarting would have its backup a day later.
func awaitNative(ctx context.Context, paths service.Paths) {
	if on, err := paths.BrokerProjects(); err != nil || len(on) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, nativeWait)
	defer cancel()
	for {
		if _, err := client.Ping(ctx, wire.Socket(paths.BrokerDir()), buildinfo.Version); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// backupDue: some project has no archive younger than a day that covers it, or
// that says it could not be read.
func backupDue(dir, host string, projects []string, now time.Time) (bool, error) {
	list, err := backup.List(dir, host)
	if err != nil {
		return false, err
	}
	for i := range list {
		c := &list[i].Coverage
		c.Projects = append(c.Projects, c.Unread...)
	}
	cov := backup.NewestCovering(list)
	for _, p := range projects {
		if a, ok := cov[p]; !ok || now.Sub(a.At) >= backupDueAfter {
			return true, nil
		}
	}
	return false, nil
}

var errBackupLocked = errors.New("another backup holds the lock")

// backupLock takes <state>/backup.lock without waiting (LOCK_NB), as the
// model refresh's lock: held elsewhere is errBackupLocked.
func backupLock(stateDir string) (func(), error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(stateDir, "backup.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errBackupLocked
		}
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
