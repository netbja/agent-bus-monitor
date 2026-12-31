package rolecfg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/remoteurl"
)

// The push lock (docs/superpowers/specs/2026-12-29-push-lock-design.md): a
// role that does not deliver is launched with git configuration, in its
// environment, that sends a push to the project's repository to an address
// where nothing can be. Git itself reads it, so the spelling of the command
// does not matter, as it does for the denies of pushdeny.go. It stops an agent
// that forgets, not one that unsets the variables: no security boundary.

// pushLockTarget is where a locked push goes: git's refusal quotes it, so it
// names what to do. Below /dev/null, a file, nothing can be created. No space:
// tools split git remote -v on them.
const pushLockTarget = "/dev/null/agentbus-push-lock/this-role-does-not-push/ask-master-to-deliver"

const (
	lockPush  = "url." + pushLockTarget + ".pushInsteadOf"
	lockFetch = "url." + pushLockTarget + ".insteadOf" // for a pushurl, which git keeps from pushInsteadOf (§3.3)
)

// pushLockTimeout bounds every git call of one launch's lock together.
const pushLockTimeout = 5 * time.Second

// gitEntry is one GIT_CONFIG_KEY_n and its GIT_CONFIG_VALUE_n.
type gitEntry struct{ key, value string }

func (g gitEntry) isLock() bool { return strings.HasPrefix(g.key, "url."+pushLockTarget+".") }

// gitEntries are e's GIT_CONFIG_* entries, in order; false when git would
// refuse them: a count that is no number, or an entry without its key or value.
func gitEntries(e *envMap) ([]gitEntry, bool) {
	raw := e.or("GIT_CONFIG_COUNT", "")
	if raw == "" {
		return nil, true
	}
	count, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || count > math.MaxInt32 {
		return nil, false
	}
	var out []gitEntry
	for i := range int(count) {
		k, okKey := e.get("GIT_CONFIG_KEY_" + strconv.Itoa(i))
		v, okValue := e.get("GIT_CONFIG_VALUE_" + strconv.Itoa(i))
		if !okKey || !okValue {
			return nil, false
		}
		out = append(out, gitEntry{k, v})
	}
	return out, true
}

// gitVars are entries as the variables git reads, the count first.
func gitVars(entries []gitEntry) [][2]string {
	out := [][2]string{{"GIT_CONFIG_COUNT", strconv.Itoa(len(entries))}}
	for i, g := range entries {
		n := strconv.Itoa(i)
		out = append(out, [2]string{"GIT_CONFIG_KEY_" + n, g.key}, [2]string{"GIT_CONFIG_VALUE_" + n, g.value})
	}
	return out
}

func setGitEntries(e *envMap, entries []gitEntry) {
	for _, kv := range gitVars(entries) {
		e.set(kv[0], kv[1])
	}
}

// stripPushLock removes from e any lock a launch added, wherever it sits: a
// service, a holder or an agent started from a locked agent's terminal
// inherits it. Every other entry stays, in its order.
func stripPushLock(e *envMap) {
	if entries, ok := gitEntries(e); ok {
		kept := slices.DeleteFunc(slices.Clone(entries), gitEntry.isLock)
		if len(kept) < len(entries) {
			for _, kv := range gitVars(entries) {
				e.del(kv[0])
			}
			if len(kept) > 0 {
				setGitEntries(e, kept)
			}
		}
	}
	// What a tool's own, smaller count left behind.
	for _, k := range slices.Clone(e.keys) {
		if n, ok := strings.CutPrefix(k, "GIT_CONFIG_KEY_"); ok && (gitEntry{key: e.vals[k]}).isLock() {
			e.del(k)
			e.del("GIT_CONFIG_VALUE_" + n)
		}
	}
}

// openRemote is a remote the lock does not hold, "" for all of them, and why.
// Never its address, which may hold a secret.
type openRemote struct{ name, reason string }

// applyPushLock adds to e the lock of dir's repository, after the entries
// already there: it returns the rules added and the remotes left open. Neither
// when dir is no repository or has no remote. A git that fails or hangs leaves
// e as it was.
func applyPushLock(dir string, e *envMap) (rules []gitEntry, open []openRemote) {
	fail := func(reason string) ([]gitEntry, []openRemote) { return nil, []openRemote{{"", reason}} }
	had, ok := gitEntries(e)
	if !ok {
		return fail("git refuses the GIT_CONFIG_COUNT entries of this environment")
	}
	bin, err := lookPath("git", e.or("PATH", ""))
	if err != nil {
		return fail("git is not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), pushLockTimeout)
	defer cancel()
	g := lockGit{ctx: ctx, bin: bin, dir: dir}
	gitDir, err := g.run(e, "rev-parse", "--absolute-git-dir")
	if errors.Is(err, errNoRepository) {
		return nil, nil
	}
	if err != nil {
		return fail(g.why())
	}
	top, err := g.run(e, "rev-parse", "--show-toplevel")
	if err != nil { // a bare repository: git reads a relative address from it
		top = gitDir
	}
	remotes, err := g.remotes(e)
	if err != nil {
		return fail(g.why())
	}
	if len(remotes) == 0 {
		return nil, nil
	}

	for i := range remotes {
		if remotes[i].hidden, err = g.hides(e, remotes[i].name); err != nil {
			return fail(g.why())
		}
	}

	rules = lockRules(remotes, strings.TrimSuffix(top, "\n"))
	locked := newEnv(e.list())
	setGitEntries(locked, slices.Concat(had, rules))
	same, err := g.sameFetch(remotes, e, locked)
	if err == nil && !same { // §3.4: reading comes first
		rules = slices.DeleteFunc(rules, func(r gitEntry) bool { return r.key == lockFetch })
		locked = newEnv(e.list())
		setGitEntries(locked, slices.Concat(had, rules))
		if same, err = g.sameFetch(remotes, e, locked); err == nil && !same {
			return fail("it would change what git fetches")
		}
	}
	if err != nil {
		return fail(g.why())
	}
	for _, r := range remotes {
		if r.hidden {
			open = append(open, openRemote{r.name, r.whyOpen(rules)})
			continue
		}
		out, err := g.run(locked, "remote", "get-url", "--push", "--all", "--", r.name)
		if err != nil {
			return fail(g.why())
		}
		for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			if !strings.HasPrefix(line, pushLockTarget) {
				open = append(open, openRemote{r.name, r.whyOpen(rules)})
				break
			}
		}
	}
	if len(rules) > 0 {
		setGitEntries(e, slices.Concat(had, rules))
	}
	return rules, open
}

// lockRules are the rules of remotes, each once, in their order (§3.2, §3.3).
func lockRules(remotes []lockRemote, top string) []gitEntry {
	var out []gitEntry
	add := func(key, address string) {
		if g := (gitEntry{key, address}); !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	for _, r := range remotes {
		for _, u := range r.urls {
			if mayHoldSecret(u) {
				continue
			}
			add(lockPush, u) // as the config holds it: git matches that text
			for _, s := range usualSpellings(u, top) {
				add(lockPush, s)
			}
		}
	}
	for _, r := range remotes {
		if r.hidden { // its fetch cannot be compared
			continue
		}
		for _, p := range r.pushurls {
			// A rule on it also applies to a fetch, and to every address that
			// begins with it.
			read := slices.ContainsFunc(remotes, func(o lockRemote) bool {
				return slices.ContainsFunc(o.urls, func(u string) bool { return strings.HasPrefix(u, p) })
			})
			if strings.HasSuffix(p, ".git") && !mayHoldSecret(p) && !read {
				add(lockFetch, p)
			}
		}
	}
	return out
}

// mayHoldSecret is whether address, as text, may hold a secret (§3.2): a rule
// would copy it to the client's environment and arguments. A token is often
// the user name alone, so only git, over ssh, is a name known to be a login.
// Never by a parser, which may refuse the address or misread where it splits.
func mayHoldSecret(address string) bool {
	if helperAddress.MatchString(address) { // before the path: git reads it first too
		return true
	}
	if _, local := localPath(address, "/"); local {
		return false
	}
	if strings.Contains(address, "?") {
		return true
	}
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return false
	}
	user, ssh := strings.CutPrefix(address[:at], "ssh://")
	return !ssh && strings.Contains(address, "://") || user != "git"
}

// helperAddress is git's <helper>::<address>, with every name git takes for a
// helper (transport.c), the empty one too: ext:: holds a whole command line.
var helperAddress = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9+.-]*)?::`)

// localPath is the absolute path of an address on this machine, a relative one
// counted from top. A file:// address with a host is not one: git gives it no
// meaning, and it may hold anything.
func localPath(address, top string) (string, bool) {
	if p, ok := strings.CutPrefix(address, "file:///"); ok {
		if u, err := url.PathUnescape(p); err == nil { // as git reads it
			p = u
		}
		return filepath.Clean("/" + p), true
	}
	if filepath.IsAbs(address) {
		return filepath.Clean(address), true
	}
	if strings.Contains(address, "://") {
		return "", false
	}
	if _, _, _, local := remoteurl.Parse(address); !local {
		return "", false
	}
	return filepath.Join(top, address), true
}

// usualSpellings are the other ways to write address's repository, each ending
// in .git: a rule is a prefix, and one without it would also stop a push to
// another repository whose name begins alike.
func usualSpellings(address, top string) []string {
	if p, ok := localPath(address, top); ok {
		if !strings.HasSuffix(p, ".git") {
			return nil
		}
		return []string{p, "file://" + p}
	}
	host, owner, repo, _ := remoteurl.Parse(address)
	if host == "" || owner == "" || repo == "" {
		return nil
	}
	if strings.Contains(host, ":") { // IPv6
		host = "[" + host + "]"
	}
	path := owner + "/" + repo + ".git"
	return []string{"https://" + host + "/" + path, "ssh://git@" + host + "/" + path, "git@" + host + ":" + path}
}

// lockRemote is one remote with its addresses as the config holds them.
type lockRemote struct {
	name           string
	urls, pushurls []string
	hidden         bool // git push takes it, git remote get-url does not (lockGit.hides)
}

// whyOpen says why a push to r passes under rules.
func (r lockRemote) whyOpen(rules []gitEntry) string {
	addresses := r.urls
	if len(r.pushurls) > 0 {
		addresses = r.pushurls
	}
	switch {
	case r.hidden:
		return "it is not in this repository's own configuration, so git does not show where a push to it goes"
	case slices.ContainsFunc(addresses, mayHoldSecret):
		return "its address may hold a password or a token, which the lock would copy"
	case slices.ContainsFunc(r.pushurls, func(p string) bool { return !slices.Contains(rules, gitEntry{lockFetch, p}) }):
		return "a lock on its pushurl could stop a fetch too"
	}
	return "a rule of your own git configuration comes first"
}

var errNoRepository = errors.New("not a git repository")

// lockGit asks git about one folder; every call is local.
type lockGit struct {
	ctx      context.Context
	bin, dir string
}

// why is the reason of a call that failed. Not git's own words: they may quote
// an address.
func (g lockGit) why() string {
	if g.ctx.Err() != nil {
		return "git did not answer in " + pushLockTimeout.String()
	}
	return "git failed"
}

func (g lockGit) run(e *envMap, args ...string) (string, error) {
	c := exec.CommandContext(g.ctx, g.bin, append([]string{"-C", g.dir}, args...)...)
	env := newEnv(e.list())
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} { // the folder's repository, as gitIn
		env.del(k)
	}
	env.set("LC_ALL", "C") // its words are read below
	c.Env = env.list()
	c.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	if err != nil && strings.Contains(stderr.String(), "not a git repository") {
		err = errNoRepository
	}
	return stdout.String(), err
}

// remotes are the remotes with an address, in the config's order. One the
// config names without an address (a prune of the person's, for every
// repository) is none.
func (g lockGit) remotes(e *envMap) ([]lockRemote, error) {
	out, err := g.run(e, "config", "-z", "--get-regexp", `^remote\..*\.(url|pushurl)$`)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && out == "" && g.ctx.Err() == nil {
		return nil, nil // no such key
	}
	if err != nil {
		return nil, err
	}
	var remotes []lockRemote
	for _, item := range strings.Split(out, "\x00") {
		key, value, ok := strings.Cut(item, "\n")
		if !ok {
			continue
		}
		key = strings.TrimPrefix(key, "remote.")
		dot := strings.LastIndex(key, ".")
		name, kind := key[:dot], key[dot+1:]
		i := slices.IndexFunc(remotes, func(r lockRemote) bool { return r.name == name })
		if i < 0 {
			i = len(remotes)
			remotes = append(remotes, lockRemote{name: name})
		}
		list := &remotes[i].urls
		if kind == "pushurl" {
			list = &remotes[i].pushurls
		}
		if value == "" { // git's way to forget those before; as a rule it would match every address
			*list = nil
			continue
		}
		*list = append(*list, value)
	}
	return slices.DeleteFunc(remotes, func(r lockRemote) bool { return len(r.urls)+len(r.pushurls) == 0 }), nil
}

// hides is whether git remote get-url refuses a remote the config names: one
// that only the person's own config or the environment holds, which git push
// takes all the same. It says so with exit status 2.
func (g lockGit) hides(e *envMap, name string) (bool, error) {
	_, err := g.run(e, "remote", "get-url", "--", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return true, nil
	}
	return false, err
}

// sameFetch is whether git fetches each remote from the same addresses under a and b.
func (g lockGit) sameFetch(remotes []lockRemote, a, b *envMap) (bool, error) {
	for _, r := range remotes {
		if r.hidden {
			continue
		}
		x, err := g.run(a, "remote", "get-url", "--all", "--", r.name)
		if err != nil {
			return false, err
		}
		y, err := g.run(b, "remote", "get-url", "--all", "--", r.name)
		if err != nil {
			return false, err
		}
		if x != y {
			return false, nil
		}
	}
	return true, nil
}

// pushLock is what a launch did.
type pushLock struct {
	rules []gitEntry
	alone bool // the environment has no other entry
	holds bool // every remote is locked
}

// pushLockProven are the clients whose shell was seen to get the variables
// (§3.5). One that drops a part of them would break every git command.
var pushLockProven = []string{"claude-code", "codex", "grok", "agy"}

// pushLockAtLaunch locks e for role when §3.1 says so, with one line on stderr
// for each remote it could not lock. It never stops the launch.
func pushLockAtLaunch(m *Manifest, role, project, client string, e *envMap, stderr io.Writer) pushLock {
	if m.Delivers(role) || !m.anyDelivers() || !pushLockOn(e, project) || client == "kimi-cli" { // kimi-cli keeps its own note
		return pushLock{}
	}
	dir, err := launchDir()
	if err != nil {
		fmt.Fprintf(stderr, "note: a push is not locked for %s: its folder cannot be read\n", role)
		return pushLock{}
	}
	if !slices.Contains(pushLockProven, client) {
		if rules, open := applyPushLock(dir, newEnv(e.list())); len(rules)+len(open) > 0 {
			fmt.Fprintf(stderr, "note: a push is not locked for %s: the lock was not tried on %s\n", role, client)
		}
		return pushLock{}
	}
	had, _ := gitEntries(e)
	rules, open := applyPushLock(dir, e)
	for _, o := range open {
		to := ""
		if o.name != "" {
			to = " to " + o.name
		}
		fmt.Fprintf(stderr, "note: a push%s is not locked for %s: %s\n", to, role, o.reason)
	}
	return pushLock{rules: rules, alone: len(had) == 0, holds: len(rules) > 0 && len(open) == 0}
}

// anyDelivers is whether some role delivers. Without one, the lock would leave
// a project with nobody who can push.
func (m *Manifest) anyDelivers() bool {
	for role := range m.Roles {
		if m.Delivers(role) {
			return true
		}
	}
	return false
}

// pushLockOn is delivery.push_lock for project; a file that does not parse
// gives the default, on.
func pushLockOn(e *envMap, project string) bool {
	getenv := func(k string) string { v, _ := e.get(k); return v }
	return config.ProjectValue(config.Load(config.Path(getenv), "config.toml"), nil, project, "delivery.push_lock").Value != "off"
}

// codexArgs are the lock again as Codex's own settings (§3.5): under some
// policies of the person's, Codex drops variables named KEY and keeps the
// count, and git then refuses to run. It applies these after its filters.
// Every user of the machine can read arguments, and these number the entries
// from 0: with entries already there, or a path that is not UTF-8 (Codex reads
// its arguments as text), the environment alone holds the lock.
func (l pushLock) codexArgs(client string) []string {
	if client != "codex" || len(l.rules) == 0 || !l.alone {
		return nil
	}
	var out []string
	for _, kv := range gitVars(l.rules) {
		if !utf8.ValidString(kv[1]) {
			return nil
		}
		out = append(out, "-c", "shell_environment_policy.set."+kv[0]+"="+tomlString(kv[1]))
	}
	return out
}
