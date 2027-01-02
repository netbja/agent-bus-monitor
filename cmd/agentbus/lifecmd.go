package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/service"
)

// Whose files this machine keeps (internal/life, project-admin §2.3): what each
// command does with it, and agentbus past.

// lifeRunning says what of the project runs on this machine: a service, or a
// terminal of any of its holders. What cannot be read is an error.
func lifeRunning(project string) life.Running {
	return func() (string, error) {
		if m := detectedManager(); m != nil {
			for _, k := range service.Kinds {
				st, err := m.State(project, k)
				if err != nil {
					return "", err
				}
				if st.Active {
					return "its " + k + " service", nil
				}
			}
		}
		h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
		if err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ts, err := h.List(ctx, project)
		if err != nil {
			return "", err
		}
		for _, t := range ts {
			if t.Alive {
				return "the terminal of " + t.Name, nil
			}
		}
		return "", nil
	}
}

// lifeGoOn is what a command that starts something of the project does first.
// take: it may make a free machine this project's (up, start, resume, init).
func lifeGoOn(ctx context.Context, b *bus.Bus, take bool) error {
	project := b.Project()
	h, err := life.On(project, os.Getenv)
	if err != nil {
		return err
	}
	s, err := h.Look(ctx, b)
	if err != nil {
		return fmt.Errorf("%w; nothing done", err)
	}
	if take {
		done, err := s.Interrupted(ctx)
		if err != nil {
			return err
		}
		if done {
			if s, err = h.Look(ctx, b); err != nil {
				return err
			}
		}
		if err := keptName(s); err != nil {
			return err
		}
	}
	return s.Go(ctx, take, lifeRunning(project))
}

// lifeNotAnothers is for a dispatcher or a conductor run in the foreground,
// which marks nothing: it only never serves beside another life's files.
func lifeNotAnothers(ctx context.Context, b *bus.Bus) error {
	project := b.Project()
	h, err := life.On(project, os.Getenv)
	if err != nil {
		return err
	}
	s, err := h.Look(ctx, b)
	if err != nil {
		return err
	}
	if s.State == life.Anothers {
		return s.Refusal()
	}
	return nil
}

// lifeUp is lifeGoOn for up and start, whose broker may be down on this
// machine: broker starts it, as bootstrap does before it writes the template. A new
// project is made on the native broker, which native starts.
func lifeUp(project string, broker func(project string) error, native func() error, out io.Writer) error {
	open := func(ctx context.Context) (c *bus.Conn, b *bus.Bus, err error) {
		if c, err = bus.ConnectContext(ctx, ""); err != nil {
			return nil, nil, err
		}
		if b, err = bus.Open(c, project); err != nil {
			c.Close()
		}
		return c, b, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), brokerWait)
	defer cancel()
	c, b, err := open(ctx)
	if err != nil && broker != nil {
		if err = broker(project); err == nil {
			c, b, err = open(context.Background())
		}
	}
	if err != nil {
		return fmt.Errorf("the broker does not answer: %w; nothing done", err)
	}
	defer c.Close()
	was := b.Native() && !b.Unmade()
	b, now, err := toCreate(context.Background(), c, b, os.Getenv, false, native)
	if err != nil {
		return err
	}
	if err := lifeGoOn(context.Background(), b, true); err != nil {
		return err
	}
	if now && !was {
		fmt.Fprintf(out, "%s: a new project, on the native broker\n", project)
		if c.Off() {
			fmt.Fprintf(out, "  broker.redis is off: whether Redis has an older project of that name was not looked at\n")
		}
	}
	return nil
}

// startBroker runs bootstrap's own start of the broker, then waits for it.
func startBroker(stdout, stderr io.Writer) func(project string) error {
	return func(project string) error {
		repo, err := repoDir(os.Getenv)
		if err != nil {
			return err
		}
		cmd := bootstrapCommand(repo, []string{"broker", "--project", project})
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("starting it: %w", err)
		}
		return waitBroker(pingBroker, nil, nil)
	}
}

// lifeHealth says of a machine that does not serve the project what to do,
// "" when it does, or when nothing of the project is here.
func lifeHealth(ctx context.Context, b *bus.Bus) string {
	project := b.Project()
	h, err := life.On(project, os.Getenv)
	if err != nil {
		return ""
	}
	s, err := h.Look(ctx, b)
	switch {
	case err != nil && strings.Contains(err.Error(), "NOPERM"): // nothing of the project's health
		return ""
	case err != nil:
		return fmt.Sprintf("whose files this machine keeps cannot be told: %v", err)
	case s.State == life.Anothers:
		return fmt.Sprintf("%v; then agentbus up %s", s.Refusal(), project)
	case s.State == life.Free && !s.Served():
		if m := detectedManager(); m != nil {
			for _, k := range service.Kinds {
				if st, err := m.State(project, k); err == nil && st.Installed {
					return fmt.Sprintf("this machine has the services of %s and has not served its life: they stop as they start; agentbus up %s takes it", project, project)
				}
			}
		}
	}
	return ""
}

// lifeUpdate is service restart's part: the update that brings the mark, from
// the broker of the unit's own settings.
func lifeUpdate(m service.Manager, paths service.Paths, project, kind string) error {
	h, err := life.On(project, os.Getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.Update(ctx, kind, life.Unit{
		State:   func() (service.State, error) { return m.State(project, kind) },
		Process: unitProcess(m, parentPID),
		Open: func(ctx context.Context) (*bus.Bus, func(), error) {
			env, err := service.LoadEnvFile(paths.EnvFile(project))
			if err != nil {
				return nil, nil, err
			}
			return bus.OpenEnv(ctx, func(k string) string {
				if v, ok := env[k]; ok {
					return v
				}
				return os.Getenv(k)
			}, "", project)
		},
	})
}

// lifeStep is backup.LifeStep on this machine.
type lifeStep struct {
	*life.Restoring
	project string
	paths   service.Paths
}

func (s lifeStep) Taken(ctx context.Context) (func(string) (string, error), error) {
	return s.Restoring.Taken(ctx, func() error { return removeUnits(detectedManager(), s.paths, s.project) })
}

// removeUnits removes the services' units of the project and their settings,
// as a delete does.
func removeUnits(m service.Manager, paths service.Paths, project string) error {
	if m != nil {
		for _, k := range service.Kinds {
			st, err := m.State(project, k)
			if err != nil {
				return err
			}
			if st.Installed {
				if err := m.Remove(project, k); err != nil {
					return err
				}
			}
		}
	}
	if err := os.Remove(paths.EnvFile(project)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func restoreLife(open func(project string) (*bus.Bus, error), paths service.Paths) func(ctx context.Context, project, id string, dry bool) (backup.LifeStep, error) {
	return func(ctx context.Context, project, id string, dry bool) (backup.LifeStep, error) {
		h, err := life.On(project, os.Getenv)
		if err != nil {
			return nil, err
		}
		b, err := open(project)
		if err != nil {
			return nil, err
		}
		r, err := h.Restoring(ctx, b, id, dry, lifeRunning(project))
		if err != nil {
			return nil, err
		}
		return lifeStep{r, project, paths}, nil
	}
}

const pastUsage = "usage: agentbus [-p <p>] past | agentbus -p <p> past close <id>"

type pastDeps struct {
	Getenv  func(string) string
	Open    func(ctx context.Context, project string) (b *bus.Bus, done func(), err error)
	Running func(project string) life.Running
	Lock    func(project string) (func(), error)
	Holder  func(command string) string               // why not, when a holder is above this process
	Agent   func(ctx context.Context) (string, error) // the agent this runs under, as the broker knows it
	Stdin   io.Reader
}

func realPastDeps(host string) pastDeps {
	return pastDeps{
		Getenv: os.Getenv, Running: lifeRunning,
		Open: func(ctx context.Context, project string) (*bus.Bus, func(), error) {
			return bus.OpenEnv(ctx, os.Getenv, host, project)
		},
		Lock: func(project string) (func(), error) { return upLock(upCacheDir(os.Getenv))(project, false) }, Holder: underHolder(os.Getenv), Agent: agentcaller.Ancestor, Stdin: os.Stdin,
	}
}

// runPast is agentbus past: the lives of a name that are over here, or that
// nobody can tell, and past close, which ends one on this machine.
func runPast(ctx context.Context, project string, args []string, d pastDeps, out, errw io.Writer) int {
	usage := func() int { fmt.Fprintln(errw, pastUsage); return 2 }
	if len(args) == 0 {
		return listPast(ctx, project, d, out, errw)
	}
	if args[0] != "close" {
		return usage()
	}
	fail := func(format string, a ...any) int { fmt.Fprintf(errw, "past close: "+format+"\n", a...); return 1 }
	const act, command = "the close of a life", "agentbus past close"
	if why := agentcaller.Refuse(ctx, d.Getenv, nil, act, command); why != "" { // before any read
		return fail("%s", why)
	}
	// The caller names the broker that says who it is, and an empty one knows
	// nobody (security, S2).
	if why := d.Holder(command); why != "" {
		return fail("%s", why)
	}
	if len(args) != 2 || !bus.ValidName(project) {
		return usage()
	}
	h, err := life.On(project, d.Getenv)
	if err != nil {
		return fail("%v", err)
	}
	unlock, err := d.Lock(project)
	if err != nil {
		return fail("%v; nothing done", err)
	}
	defer unlock()
	// Without a broker nobody can tell who asks, nor whether the life is alive.
	// One that is gone holds no name: any other answers for this machine.
	b, done, err := d.Open(ctx, project)
	if err != nil {
		return fail("the broker does not answer: %v: start it, or set REDIS_URL to the one this machine uses now; nothing done", err)
	}
	defer done()
	if why := agentcaller.Refuse(ctx, d.Getenv, d.Agent, act, command); why != "" {
		return fail("%s", why)
	}
	seen, err := h.Look(ctx, b)
	if err != nil {
		return fail("%v; nothing done", err)
	}
	f, err := h.Find(args[1])
	if err != nil {
		return fail("%v", err)
	}
	if f.ID != "" && seen.ID == f.ID || f.ID == "" && f.Copy.Copy != "" && seen.Copy == f.Copy.Copy {
		return fail("the broker has this life of %s: a delete ends it, busmon --delete %s; nothing done", project, project)
	}
	if f.Marked {
		switch why, err := d.Running(project)(); {
		case err != nil:
			return fail("cannot tell whether something of %s runs here: %v; nothing done", project, err)
		case why != "":
			return fail("%s runs here (%s): agentbus down %s first; nothing done", project, why, project)
		}
	}
	question, err := closeQuestion(h, f, args[1], seen)
	if err != nil {
		return fail("%v; nothing done", err)
	}
	fmt.Fprintf(out, "%s\nType the project's name to close it: ", question)
	line, err := bufio.NewReader(d.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fail("%v; nothing done", err)
	}
	if strings.TrimSpace(line) != project {
		fmt.Fprintln(out)
		return fail("that is not the project's name; nothing done")
	}
	closed, err := h.Close(ctx, f)
	if err != nil {
		return fail("%v; run it again to finish", err)
	}
	fmt.Fprintf(out, "closed: its files are in %s\n", closed.Dir())
	return 0
}

// closeQuestion says what a close does and what nobody checked.
func closeQuestion(h life.Here, f life.Found, name string, seen life.Seen) (string, error) {
	lines := []string{fmt.Sprintf("Close the life %s of %s on this machine.", name, h.P)}
	if f.Marked {
		lines = append(lines,
			"Its conversations go to past/ and can be taken up again. Its run files, its missions' worktrees and its logs go there too: they stay readable, and nothing takes them up.")
		newer, err := h.NewerThanLife(f.ID)
		if err != nil {
			return "", err
		}
		if newer {
			lines = append(lines, "Some of those files are newer than the last entry of that life: they may be of another project made since under its name.")
		}
	} else {
		lines = append(lines, "Its conversations go to past/ and can be taken up again. Nothing else here is known to be its own, and the rest stays.")
	}
	switch {
	case !f.Marked, f.Broker == "":
		lines = append(lines, "Nobody noted its broker, so it was not asked: the life may be alive there.")
	case seen.Broker != f.Broker:
		lines = append(lines, fmt.Sprintf("Its broker, %s, was not asked: the life may be alive there.", f.Broker))
	case f.ID == "" && f.Copy.Copy == "" && (seen.ID != "" || seen.Keys):
		lines = append(lines, fmt.Sprintf("Its broker, %s, has a project of that name, which may be this one.", f.Broker))
	}
	if f.Marked && len(f.M.Earlier) > 0 {
		lines = append(lines, fmt.Sprintf("It may also be alive on %s, which was not asked for it.", life.Brokers(f.M.Earlier)))
	}
	return strings.Join(lines, "\n"), nil
}

func sizeText(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB"}
	v, i := float64(n), 0
	for ; v >= 1024 && i < len(units)-1; i++ {
		v /= 1024
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func listPast(ctx context.Context, project string, d pastDeps, out, errw io.Writer) int {
	fail := func(err error) int { fmt.Fprintf(errw, "past: %v\n", err); return 1 }
	names := []string{project}
	if project == "" {
		var err error
		if names, err = life.Names(d.Getenv); err != nil {
			return fail(err)
		}
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	n, code, answers := 0, 0, true
	for _, p := range names {
		h, err := life.On(p, d.Getenv)
		if err != nil {
			return fail(err)
		}
		var now bus.Life
		if answers {
			b, done, err := d.Open(ctx, p)
			if err != nil {
				answers = false
				fmt.Fprintf(errw, "past: the broker does not answer (%v): the current lives are listed too\n", err)
			} else if now, err = b.Life(ctx); err != nil {
				done()
				code = fail(fmt.Errorf("the current life of %s: %w", p, err))
				continue
			} else {
				done()
			}
		}
		ps, err := h.Pasts(now)
		if err != nil {
			code = fail(fmt.Errorf("%s: %w", p, err))
			continue
		}
		for _, l := range ps {
			if n++; n == 1 {
				fmt.Fprintln(w, "PROJECT\tLIFE\tKIND\tCLOSED\tSIZE\tWHERE\tNOTE")
			}
			closed := "-"
			if !l.Closed.IsZero() {
				closed = l.Closed.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", p, l.Name(), l.Kind, closed, sizeText(l.Size), l.Dir, l.Note)
		}
	}
	if err := w.Flush(); err != nil {
		return fail(err)
	}
	if n == 0 && code == 0 {
		fmt.Fprintln(out, "no past life on this machine")
	}
	return code
}
