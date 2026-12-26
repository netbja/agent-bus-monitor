package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"

	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/service"
)

// A project on the native broker is archived as its file (native-broker §7).

func nativeMember(project string) string { return "native/" + project + ".db" }

func nativeProject(member string) (string, bool) {
	p, ok := strings.CutPrefix(member, "native/")
	if !ok || !strings.HasSuffix(p, ".db") {
		return "", false
	}
	p = strings.TrimSuffix(p, ".db")
	return p, bus.ValidName(p)
}

// saveNative writes the copy of a project of this host's native broker on w.
// Its id is never replaced, so the same one before and after is the copy's: a
// project deleted and made again meanwhile has another. One claimed meanwhile is
// for the next backup.
func saveNative(paths service.Paths) func(ctx context.Context, project string, w io.Writer) (string, error) {
	return func(ctx context.Context, project string, w io.Writer) (string, error) {
		c := client.Open(wire.Socket(paths.BrokerDir()), project, buildinfo.Version)
		defer c.Close()
		before, err := bus.NativeID(ctx, c)
		if err != nil {
			return "", err
		}
		if err := c.SaveTo(ctx, w); err != nil {
			return "", err
		}
		after, err := bus.NativeID(ctx, c)
		if err == nil && before != "" && before != after {
			err = bus.ErrOtherProject
		}
		return before, err
	}
}

// DryNative is what a run would take of a native project: its file's size, near
// that of the copy, and its id.
func DryNative(ctx context.Context, paths service.Paths, project string) (size int64, id string, err error) {
	c := client.Open(wire.Socket(paths.BrokerDir()), project, buildinfo.Version)
	defer c.Close()
	if id, err = bus.NativeID(ctx, c); err != nil {
		return 0, "", err
	}
	st, err := os.Stat(paths.BrokerFile(project))
	if err != nil {
		return 0, "", err
	}
	return st.Size(), id, nil
}

// restoreNative is restoreRedis for a project the archive holds as a file, its
// copy at path. native: the project is on this host's native broker.
func restoreNative(ctx context.Context, p, path string, native bool, o RestoreOptions, d RestoreDeps, out io.Writer, refuse func(p, why string), rep *Report) (named, bool) {
	var is named
	no := func(why string) (named, bool) { refuse(p, why); return is, false }
	if !native { // else its keys on Redis, if any, are of before
		keys, err := d.Broker.Keys(ctx, p)
		if err != nil {
			return no("cannot tell whether it is on Redis: " + err.Error())
		}
		if len(keys) > 0 {
			return no("it is on Redis here (" + textfmt.Count(len(keys), "key") + "), and the archive is of a native broker: delete it there first")
		}
	}
	c, err := d.Native.Prepare(ctx, path, p, o.WithRuntime)
	if err != nil {
		return no("the backup's copy: " + err.Error())
	}
	is.has = c.ID != ""
	dropped := make([]string, 0, len(c.Dropped))
	for k := range c.Dropped {
		dropped = append(dropped, k)
	}
	sort.Strings(dropped)
	for _, k := range dropped {
		fmt.Fprintf(out, "native %s: skip (%s)\n", k, c.Dropped[k])
	}
	var present []string
	damage := ""
	if native {
		if present, damage, err = d.Native.Keys(ctx, p); err != nil {
			return no("cannot read its keys: " + err.Error())
		}
		if damage != "" {
			damage = "nobody can read what the file here holds, nor who is at work on it: " + damage
			fmt.Fprintf(out, "%s: %s\n", p, damage)
		}
		if !o.Force {
			return no("its file is there (" + textfmt.Count(len(present), "key") + "); --force replaces it")
		}
	}
	step, err := d.Native.Life(ctx, p, c.ID, o.DryRun)
	if err != nil {
		return no(err.Error())
	}
	says := step.Says()
	if says != "" {
		fmt.Fprintf(out, "%s: %s\n", p, says)
	}
	forced := func(outcome string) {
		if native {
			rep.Forced = append(rep.Forced, Forced{Project: p, Keys: len(present), Outcome: outcome, Native: true})
		}
	}
	if damage != "" && says != "" {
		damage += "; "
	}
	if native && !o.DryRun && !d.Confirm(p, len(present), damage+says) {
		forced(bus.AuditRefused)
		return no("not confirmed")
	}
	for _, k := range c.Kept {
		fmt.Fprintf(out, "native %s: write\n", k)
	}
	if o.DryRun {
		if native {
			fmt.Fprintf(out, "%s: --force would replace its file (%s)\n", p, textfmt.Count(len(present), "key"))
		}
		return is, true
	}
	if err := step.Begin(ctx); err != nil {
		return no(errors.Join(err, step.Undo()).Error())
	}
	err = d.Native.Restore(ctx, p, path, native)
	if errors.Is(err, broker.ErrUnknown) { // the answer was lost: the project says
		look, end := context.WithTimeout(context.WithoutCancel(ctx), time.Minute) // an interruption loses it too
		done, rerr := d.Native.Done(look, p, c.Restore)
		end()
		if rerr != nil {
			forced(bus.AuditFailed)
			return no("nobody can tell whether it was restored: " + err.Error() + "; once agentbus broker status answers, run the restore again")
		}
		if done {
			err = nil
		}
	}
	if err != nil {
		forced(bus.AuditFailed)
		return no(errors.Join(err, step.Undo()).Error())
	}
	forced(bus.AuditOK)
	is.id = c.ID
	if is.aside, err = step.Taken(ctx); err != nil {
		return no("its file is restored, its other files are not, and this host's are not settled: " + err.Error() + "; agentbus up " + p + " settles them, then restore --files-only brings the files")
	}
	fmt.Fprintf(out, "%s: %s restored", p, textfmt.Count(len(c.Kept), "key"))
	if native {
		fmt.Fprint(out, "; the file it had is kept 14 days beside the new one, as "+p+".db.replaced")
	}
	fmt.Fprintln(out)
	return is, true
}
