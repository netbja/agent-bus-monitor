// redis-to-sqlite copies projects of agentbus from Redis to the native broker's
// files (docs/superpowers/specs/2026-12-23-native-broker-design.md §9). It is a
// module of its own: agentbus itself has no migration code.
//
// Today it only rehearses: each project is copied to a private temporary file,
// compared with what was read, and the file is deleted. No project can move while
// a rule of agentbus still needs Redis.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
)

const usage = `usage: redis-to-sqlite [--host <host>] [--dir <folder>] <project>... | --all

A rehearsal: copies each project from Redis to a temporary file of the native
broker, compares every record, and deletes the file. It writes nothing to Redis
and leaves the project where it is. Redis is found as agentbus finds it
(REDIS_URL, or REDIS_HOST, REDIS_PORT and the password file).
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("redis-to-sqlite", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.Usage = func() { fmt.Fprint(errw, usage); fs.PrintDefaults() }
	host := fs.String("host", "", "the Redis host, or its redis:// address")
	dir := fs.String("dir", "", "where the temporary files go (the system's temporary folder)")
	all := fs.Bool("all", false, "every project on this Redis")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	projects := fs.Args()
	if *all == (len(projects) > 0) {
		fs.Usage()
		return 2
	}
	for _, p := range projects {
		if !bus.ValidName(p) {
			fmt.Fprintf(errw, "%q is not a project name\n", p)
			return 2
		}
	}
	r, err := bus.ConnectContext(ctx, *host)
	if err != nil {
		fmt.Fprintf(errw, "Redis: %v\n", err)
		return 1
	}
	defer r.Close()
	if *all {
		if projects, err = bus.ProjectNames(ctx, r); err != nil {
			fmt.Fprintf(errw, "Redis: %v\n", err)
			return 1
		}
		if len(projects) == 0 {
			fmt.Fprintln(errw, "no project on this Redis")
			return 1
		}
	}
	slices.Sort(projects)
	code, left := 0, false
	for _, p := range slices.Compact(projects) {
		report, err := rehearse(ctx, r.Redis(), p, *dir)
		fmt.Fprint(out, report) // only now that the copy is deleted: SIGPIPE can end the program here
		if err != nil {
			fmt.Fprintf(errw, "%s: FAILED: %v\n", p, err)
			code, left = 1, left || errors.Is(err, errLeft)
		}
	}
	if left {
		fmt.Fprintln(out, "a rehearsal: Redis is unchanged, but a temporary folder named above is left: delete it")
	} else {
		fmt.Fprintln(out, "a rehearsal: Redis is unchanged and the temporary files are deleted")
	}
	return code
}

// errLeft: the temporary copy of a project could not be deleted.
var errLeft = errors.New("the temporary folder is left")

var removeAll = os.RemoveAll // replaced in a test

// rehearse copies project to a file it deletes, and says what it took.
func rehearse(ctx context.Context, r *redis.Client, project, dir string) (report string, err error) {
	began := time.Now()
	from, err := bothbrokers.ReadRedis(ctx, r, project)
	if err != nil {
		return "", err
	}
	if len(from) == 0 {
		return "", fmt.Errorf("it is not on this Redis")
	}
	tmp, err := os.MkdirTemp(dir, "redis-to-sqlite-") // 0700
	if err != nil {
		return "", err
	}
	defer func() {
		if rerr := removeAll(tmp); rerr != nil {
			err = errors.Join(err, fmt.Errorf("%w: %s: %w", errLeft, tmp, rerr))
		}
	}()
	path := filepath.Join(tmp, project+".db")
	if err := bothbrokers.WriteFile(ctx, path, project, from); err != nil {
		return "", err
	}
	if err := sqlitebroker.Accept(path, project); err != nil {
		return "", fmt.Errorf("the broker refuses the file: %w", err)
	}
	to, err := bothbrokers.ReadFile(ctx, path)
	if err != nil {
		return "", err
	}
	if diff := bothbrokers.Differences(from, to); len(diff) > 0 {
		return "", fmt.Errorf("the file differs from what was read: %s", list(diff))
	}
	size, _ := sqlitebroker.Size(path)
	report = fmt.Sprintf("%s: OK, %s, %.1f MB, %s\n", project, from.Count(), float64(size)/1e6, time.Since(began).Round(time.Millisecond))
	again, err := bothbrokers.ReadRedis(ctx, r, project)
	if err != nil {
		return report, fmt.Errorf("the second read: %w", err)
	}
	if diff := bothbrokers.Differences(from, again); len(diff) > 0 {
		report += fmt.Sprintf("  changed in Redis meanwhile, as in a project at work: %s\n", list(diff))
	}
	return report, nil
}

func list(keys []string) string {
	const most = 10
	if n := len(keys) - most; n > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(keys[:most], ", "), n)
	}
	return strings.Join(keys, ", ")
}
