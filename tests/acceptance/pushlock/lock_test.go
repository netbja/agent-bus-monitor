package pushlock

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAPushIsRefusedHoweverItIsTyped (§1, §2): git reads the rule, so the
// spelling of the command does not matter.
func TestAPushIsRefusedHoweverItIsTyped(t *testing.T) {
	w := NewWorld(t)
	w.Git(w.Repo, "config", "alias.send", "push")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for what, script := range map[string]string{
		"plain":              "git push origin HEAD:refs/heads/x",
		"to the base":        "git push origin HEAD:refs/heads/main",
		"from elsewhere":     "cd / && git -C " + w.Repo + " push origin HEAD:refs/heads/x",
		"in a shell":         "sh -c 'git push origin HEAD:refs/heads/x'",
		"by its full path":   git + " push origin HEAD:refs/heads/x",
		"an alias":           "git send origin HEAD:refs/heads/x",
		"forced":             "git push -f origin HEAD:refs/heads/x",
		"without hooks":      "git push --no-verify origin HEAD:refs/heads/x",
		"everything":         "git push --all origin",
		"a deletion":         "git push origin :refs/heads/main",
		"the exact address":  "git push " + w.Bare + " HEAD:refs/heads/x",
		"the file:// form":   "git push file://" + w.Bare + " HEAD:refs/heads/x",
		"in a new worktree":  "git worktree add -q ../wt1 && cd ../wt1 && git push origin HEAD:refs/heads/x",
		"from another clone": "git clone -q " + w.Bare + " ../clone && cd ../clone && git push origin HEAD:refs/heads/x",
	} {
		w.Silent(what, w.Refused(what, "coder", script))
	}
}

// TestEachClientIsLocked (§3.5): Claude Code, codex, grok and agy; kimi-cli is
// not, and the launch says so.
func TestEachClientIsLocked(t *testing.T) {
	w := NewWorld(t)
	for _, role := range []string{"coder", "cox", "gro", "ag"} {
		l := w.Refused("client", role, "git push origin HEAD:refs/heads/x")
		w.Silent(role, l)
		if strings.Contains(l.Said, "is not denied for") {
			t.Errorf("%s is locked, and the launch says a push is not denied: %s", role, l.Said)
		}
	}
	l := w.Works("kimi-cli", "kim", "git push origin HEAD:refs/heads/kimi")
	w.NoLock("kimi-cli", l)
	if !strings.Contains(l.Said, "is not denied for kimi-cli") {
		t.Errorf("kimi-cli's launch note is gone: %s", l.Said)
	}
}

// TestHostedSpellings (§3.2): whichever way the remote is written, a push to
// each usual spelling of the same repository is refused before any connection.
func TestHostedSpellings(t *testing.T) {
	w := NewWorld(t)
	forms := []string{"https://forge.invalid/own/repo.git", "ssh://git@forge.invalid/own/repo.git", "git@forge.invalid:own/repo.git"}
	for _, remote := range append(slices.Clone(forms), "ssh://forge.invalid/own/repo.git", "forge.invalid:own/repo.git", "https://forge.invalid/own/repo", "ssh://git@forge.invalid:2222/own/repo.git", "https://forge.invalid/a/b/repo.git") {
		w.Git(w.Repo, "remote", "set-url", "origin", remote)
		to := []string{"origin"}
		for _, f := range forms {
			if strings.Contains(remote, "/a/b/") {
				f = strings.Replace(f, "own/", "a/b/", 1)
			}
			to = append(to, f)
		}
		var script strings.Builder
		for i, u := range to {
			fmt.Fprintf(&script, "echo ==%d; git push %s HEAD:refs/heads/x; ", i, u)
		}
		l := w.Launch("coder", script.String())
		parts := strings.Split(l.Script, "==")[1:]
		if len(parts) != len(to) {
			t.Fatalf("remote %s: %s%s", remote, l.Said, l.Script)
		}
		for i, u := range to {
			if !strings.Contains(parts[i], refusal) {
				t.Errorf("remote %s: a push to %s passes: %s", remote, u, parts[i])
			}
		}
		w.Silent(remote, l)
	}
}

// TestEachRemoteIsLocked (§3.2): not origin alone.
func TestEachRemoteIsLocked(t *testing.T) {
	w := NewWorld(t)
	fork := w.path("forge/fork.git")
	w.Git(w.root, "init", "-q", "--bare", fork)
	w.Git(w.Repo, "remote", "add", "fork", fork)
	before := w.Refs(fork)
	w.Silent("two remotes", w.Refused("the second remote", "coder", "git push fork HEAD:refs/heads/x"))
	if w.Refs(fork) != before {
		t.Error("the fork has a new branch")
	}
	w.Refused("the first remote", "coder", "git push origin HEAD:refs/heads/x")
}

// TestAnAliasedRemote (§3.2 1): a remote written with the person's own
// insteadOf alias is locked too.
func TestAnAliasedRemote(t *testing.T) {
	w := NewWorld(t)
	w.Git(w.root, "config", "--global", "url."+w.path("forge")+"/.insteadOf", "gh:")
	w.Git(w.Repo, "remote", "set-url", "origin", "gh:demo.git")
	w.Silent("alias", w.Refused("alias", "coder", "git push origin HEAD:refs/heads/x"))
	w.Works("alias", "coder", "git fetch origin")
}

// TestTheRestOfGitWorks (§2): reading the remote, local work, and a push to
// another repository, whose name may begin with this one's.
func TestTheRestOfGitWorks(t *testing.T) {
	w := NewWorld(t)
	w.Git(w.Repo, "push", "-q", "origin", "HEAD:refs/heads/theirs")
	for _, d := range []string{"other.git", "demo-docs.git"} {
		w.Git(w.root, "init", "-q", "--bare", w.path("forge", d))
	}
	for what, script := range map[string]string{
		"fetch":                       "git fetch origin && git rev-parse -q --verify origin/theirs",
		"pull":                        "git pull -q origin main",
		"ls-remote":                   "git ls-remote origin | grep -q refs/heads/theirs",
		"the remote's address":        `test "$(git remote get-url origin)" = "` + w.Bare + `"`,
		"commit":                      "git commit -q --allow-empty -m more",
		"branch and worktree":         "git branch b1 && git worktree add -q ../wt2 b1",
		"another repository":          "git push -q " + w.path("forge/other.git") + " HEAD:refs/heads/x",
		"one whose name begins alike": "git push -q " + w.path("forge/demo-docs.git") + " HEAD:refs/heads/x",
	} {
		w.Silent(what, w.Works(what, "coder", script))
	}
	for _, d := range []string{"other.git", "demo-docs.git"} {
		if w.Refs(w.path("forge", d)) == "" {
			t.Errorf("the push to %s did not arrive", d)
		}
	}
}

// TestWhoDeliversPushes (§3.1): the delivering role, even started from a locked
// agent's environment, and the person in a terminal of their own.
func TestWhoDeliversPushes(t *testing.T) {
	w := NewWorld(t)
	m := w.Works("master", "master", "git push -q origin HEAD:refs/heads/by-master")
	w.NoLock("master", m)
	w.Silent("master", m)
	locked := w.Refused("coder", "coder", "git push origin HEAD:refs/heads/x")
	w.Env = append(gitVars(locked), "AGENT_BUS_AGENT=")
	m = w.Works("master from a locked environment", "master", "git push -q origin HEAD:refs/heads/by-master-2")
	w.NoLock("master from a locked environment", m)
	w.Env = nil
	w.Git(w.Repo, "push", "-q", "origin", "HEAD:refs/heads/by-the-person")
	for _, b := range []string{"by-master ", "by-master-2 ", "by-the-person "} {
		if !strings.Contains(w.Refs(w.Bare), "refs/heads/"+b) {
			t.Errorf("no branch %s", b)
		}
	}
}

func gitVars(l Launched) (out []string) {
	for k, v := range l.Env {
		if strings.HasPrefix(k, "GIT_CONFIG_") && k != "GIT_CONFIG_NOSYSTEM" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// TestNobodyDelivers (§3.1): a manifest with no delivering role locks nobody.
func TestNobodyDelivers(t *testing.T) {
	w := NewWorld(t)
	w.Write("checkout/roles.toml", strings.Replace(roles, "delivers = true\n", "", 1), 0o600)
	l := w.Works("no deliverer", "coder", "git push -q origin HEAD:refs/heads/x")
	w.NoLock("no deliverer", l)
	w.Silent("no deliverer", l)
}

// TestTheSetting (§3.6): on by default; off for the machine or one project,
// where the project's word wins; an unreadable file leaves the lock on;
// config get says it.
func TestTheSetting(t *testing.T) {
	w := NewWorld(t)
	const push = "git push origin HEAD:refs/heads/x"
	for _, c := range []struct {
		name, file string
		locked     bool
	}{
		{"no word of it", "[delivery]\nbase = \"main\"\n", true},
		{"off for the machine", "[delivery]\npush_lock = \"off\"\n", false},
		{"off for this project", "[project.demo.delivery]\npush_lock = \"off\"\n", false},
		{"off for another project", "[project.other.delivery]\npush_lock = \"off\"\n", true},
		{"off for the machine, on here", "[delivery]\npush_lock = \"off\"\n[project.demo.delivery]\npush_lock = \"on\"\n", true},
		{"a value that is none", "[delivery]\npush_lock = \"maybe\"\n", true},
		{"a file that does not parse", "[delivery\npush_lock = \"off\"\n", true},
	} {
		w.Write("config/agentbus/config.toml", c.file, 0o600)
		denied := func(l Launched) { // the denies by the command's text stay, whatever the setting
			if a := strings.Join(l.Argv, "\n"); !strings.Contains(a, "Bash(git push * main)") || !strings.Contains(a, "Bash(git push --all") {
				t.Errorf("%s: the denies of a push to main are gone: %s", c.name, a)
			}
		}
		if c.locked {
			denied(w.Refused(c.name, "coder", push))
			continue
		}
		l := w.Works(c.name, "coder", push)
		denied(l)
		w.NoLock(c.name, l)
		w.Silent(c.name, l)
	}

	w.Write("config/agentbus/config.toml", "[project.demo.delivery]\npush_lock = \"off\"\n", 0o600)
	for args, want := range map[string]string{"": "on", "--project " + project: "off"} {
		l := w.Works("reading it", "coder", `env -u AGENT_BUS_PROJECT "$AGENTBUS_BIN" `+args+` config get delivery.push_lock`)
		if strings.TrimSpace(l.Script) != want {
			t.Errorf("config get %s says %q, want %s", args, l.Script, want)
		}
	}
}

// TestAPushurl (§3.3): one that differs from every address read is locked, and
// fetching stays; one equal to the address is reported, and fetching stays.
func TestAPushurl(t *testing.T) {
	t.Run("another address", func(t *testing.T) {
		w := NewWorld(t)
		link := w.path("forge/by-push.git")
		if err := os.Symlink(w.Bare, link); err != nil {
			t.Fatal(err)
		}
		w.Git(w.Repo, "remote", "set-url", "--push", "origin", link)
		w.Silent("pushurl", w.Refused("pushurl", "coder", "git push origin HEAD:refs/heads/x"))
		w.Silent("pushurl", w.Works("pushurl", "coder", "git fetch origin"))
	})
	for name, cut := range map[string]string{"the same address": "", "the start of the address": ".git"} {
		t.Run(name, func(t *testing.T) {
			w := NewWorld(t)
			w.Git(w.Repo, "remote", "set-url", "--push", "origin", strings.TrimSuffix(w.Bare, cut))
			l := w.Works(name, "coder", "git fetch origin && git ls-remote -q origin")
			w.Says(name, l, "origin", "coder")
		})
	}
	t.Run("without .git", func(t *testing.T) { // a rule on it would stop reading other-docs.git
		w := NewWorld(t)
		for _, d := range []string{"other", "other-docs.git"} {
			w.Git(w.root, "init", "-q", "--bare", w.path("forge", d))
		}
		w.Git(w.Repo, "push", "-q", w.path("forge/other-docs.git"), "HEAD:refs/heads/main")
		w.Git(w.Repo, "remote", "set-url", "--push", "origin", w.path("forge/other"))
		w.Says("without .git", w.Works("another repository", "coder", "git fetch -q "+w.path("forge/other-docs.git")+" main"), "origin", "coder")
	})
}

// TestARuleOfThePersons (§3.4): the person's own pushInsteadOf on the same
// address wins; the launch says so, once.
func TestARuleOfThePersons(t *testing.T) {
	w := NewWorld(t)
	w.Git(w.Repo, "config", "url.file://"+w.Bare+".pushInsteadOf", w.Bare)
	w.Says("their rule", w.Works("their rule", "coder", "git push -q origin HEAD:refs/heads/x"), "origin", "coder")
}

// TestALocalRemote (§3.2): written as a relative path, a full one or file://, a
// push by its name, its full path or its file:// form is refused.
func TestALocalRemote(t *testing.T) {
	w := NewWorld(t)
	for _, remote := range []string{"../../forge/demo.git", w.Bare, "file://" + w.Bare} {
		w.Git(w.Repo, "remote", "set-url", "origin", remote)
		for _, to := range []string{"origin", w.Bare, "file://" + w.Bare} {
			w.Silent(remote, w.Refused(remote, "coder", "git push "+to+" HEAD:refs/heads/x"))
		}
		w.Works(remote, "coder", "git fetch origin")
	}
	// From a subfolder, a relative remote still counts from the top.
	w.Git(w.Repo, "remote", "set-url", "origin", "../../forge/demo.git")
	w.Repo = w.path("work", project, "sub")
	if err := os.MkdirAll(w.Repo, 0o700); err != nil {
		t.Fatal(err)
	}
	w.Refused("from a subfolder", "coder", "git push "+w.Bare+" HEAD:refs/heads/x")
}

// TestALocalRemoteWithASpace (§3.2): an address is a whole line of git's
// answer, as a remote's address and as its pushurl.
func TestALocalRemoteWithASpace(t *testing.T) {
	w := NewWorld(t)
	first := w.Bare
	w.Bare = w.path("forge", "work area", "demo.git")
	w.Git(w.root, "clone", "-q", "--bare", first, w.Bare)
	for _, role := range []string{"coder", "cox"} {
		for _, remote := range []string{"../../forge/work area/demo.git", w.Bare, "file://" + w.Bare} {
			w.Git(w.Repo, "remote", "set-url", "origin", remote)
			for _, to := range []string{"origin", w.Bare, "file://" + w.Bare} {
				w.Silent(remote, w.Refused(remote, role, "git push '"+to+"' HEAD:refs/heads/x"))
			}
			w.Works(remote, role, "git fetch origin")
		}
	}
	w.Git(w.Repo, "remote", "set-url", "origin", first)
	w.Git(w.Repo, "remote", "set-url", "--push", "origin", w.Bare)
	w.Silent("pushurl", w.Refused("pushurl", "coder", "git push origin HEAD:refs/heads/x"))
}

// TestAnAddressThatMayHoldASecret (§3.2): it is not copied to the client's
// environment, its arguments or the launch's words, as a remote's address or as
// its pushurl; the launch says the remote is not locked, and the repository's
// usual spellings still are.
func TestAnAddressThatMayHoldASecret(t *testing.T) {
	const secret, clean = "s3cr3tword", "https://forge.invalid/own/repo.git"
	at := func(user string) string { return "https://" + user + "@forge.invalid/own/repo.git" }
	for name, addr := range map[string]string{
		"a password":               at("me:" + secret),
		"a token as the user":      at(secret),
		"one that does not parse":  at("me:" + secret + "%zz"),
		"one with a slash":         at("me:a/" + secret),
		"a scheme in capitals":     strings.Replace(at(secret), "https", "HTTPS", 1),
		"a password over ssh":      "ssh://git:" + secret + "@forge.invalid/own/repo.git",
		"a token over ssh":         "ssh://" + secret + "@forge.invalid/own/repo.git",
		"a token, the short form":  secret + "@forge.invalid:own/repo.git",
		"a password, short form":   "git:" + secret + "@forge.invalid:own/repo.git",
		"a name that begins alike": "ssh://git-" + secret + "@forge.invalid/own/repo.git",
		"an e-mail over ssh":       "ssh://me@corp.invalid:" + secret + "@forge.invalid/own/repo.git",
		"an e-mail, its name git":  "ssh://git@corp.invalid:" + secret + "@forge.invalid/own/repo.git",
		"a token in the query":     clean + "?private_token=" + secret,
		"a password, another kind": "ftp://me:" + secret + "@forge.invalid/own/repo.git",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, role := range []string{"coder", "cox"} {
				for _, push := range []bool{false, true} {
					w := NewWorld(t)
					w.Git(w.Repo, "remote", "set-url", "origin", clean)
					args := []string{"remote", "set-url", "origin", addr}
					if push {
						args = []string{"remote", "set-url", "--push", "origin", addr}
					}
					w.Git(w.Repo, args...)
					l := w.Launch(role, "git push "+clean+" HEAD:refs/heads/x")
					w.Says(name, l, "origin", role)
					all := l.Said + strings.Join(l.Argv, "\n")
					for k, v := range l.Env {
						all += k + v
					}
					if strings.Contains(all, secret) {
						t.Errorf("%s, pushurl %v: the secret left the repository's own config", role, push)
					}
					if push && !strings.Contains(l.Script, refusal) {
						t.Errorf("%s: a push to the clean address passes: %s", role, l.Script)
					}
				}
			}
		})
	}
}

// TestNothingToLock (§3.1): no remote, or no repository: no variable, no word.
func TestNothingToLock(t *testing.T) {
	w := NewWorld(t)
	w.Git(w.Repo, "remote", "remove", "origin")
	l := w.Works("no remote", "coder", "true")
	w.NoLock("no remote", l)
	w.Silent("no remote", l)
	if err := os.RemoveAll(w.path("work", project, ".git")); err != nil {
		t.Fatal(err)
	}
	l = w.Works("no repository", "coder", "true")
	w.NoLock("no repository", l)
	w.Silent("no repository", l)
	if _, ok := l.Env["GIT_CONFIG_COUNT"]; ok {
		t.Error("no repository, and GIT_CONFIG_COUNT is set")
	}
}

// TestTheLockNeverStopsALaunch (§3.4): git that fails, or hangs, or a
// GIT_CONFIG_COUNT git refuses: the client starts, with one line.
func TestTheLockNeverStopsALaunch(t *testing.T) {
	t.Run("a count git refuses", func(t *testing.T) {
		w := NewWorld(t)
		w.Env = []string{"GIT_CONFIG_COUNT=abc"}
		l := w.Launch("coder", "true")
		w.Says("count", l, "", "coder")
		w.NoLock("count", l)
		if l.Env["GIT_CONFIG_COUNT"] != "abc" {
			t.Errorf("GIT_CONFIG_COUNT is %q, want it left as it was", l.Env["GIT_CONFIG_COUNT"])
		}
	})
	for name, body := range map[string]string{"git fails": "exit 1", "git hangs": "exec sleep 300"} {
		t.Run(name, func(t *testing.T) {
			w := NewWorld(t)
			w.Write("bin/git", "#!/bin/sh\n"+body+"\n", 0o700)
			start := time.Now()
			l := w.Launch("coder", "true")
			if d := time.Since(start); d > 25*time.Second {
				t.Errorf("the launch took %s", d)
			}
			w.Says(name, l, "", "coder")
			w.NoLock(name, l)
		})
	}
}

// TestCodexGetsTheSetTwice (§3.5): codex may drop variables named KEY, so its
// arguments carry the same count, keys and values as its environment. A lock
// inherited from another launch is agentbus's own, and changes nothing.
func TestCodexGetsTheSetTwice(t *testing.T) {
	w := NewWorld(t)
	first := w.Refused("codex", "cox", "git push origin HEAD:refs/heads/x")
	sameTwice(t, first)
	for k, v := range first.Env {
		if strings.HasPrefix(k, "GIT_CONFIG_") {
			w.Env = append(w.Env, k+"="+v)
		}
	}
	sameTwice(t, w.Refused("from a locked one", "cox", "git push origin HEAD:refs/heads/x"))
}

// TestCodexArgumentsHoldNoEntryOfThePersons (§3.5): every user of the machine
// can read them. An entry already there may be a secret: the lock is then in
// the environment alone, after it.
func TestCodexArgumentsHoldNoEntryOfThePersons(t *testing.T) {
	const secret = "s3cr3tword"
	for what, kv := range map[string][2]string{
		"in the value": {"http.extraHeader", "Authorization: Bearer " + secret},
		"in the key":   {"url.https://" + secret + "@forge.invalid/.insteadOf", "gh:"},
	} {
		w := NewWorld(t)
		w.Env = []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=" + kv[0], "GIT_CONFIG_VALUE_0=" + kv[1]}
		l := w.Refused(what, "cox", "git push origin HEAD:refs/heads/x")
		w.Silent(what, l)
		if got := l.entries(); len(got) < 2 || got[0] != kv[0]+"="+kv[1] {
			t.Errorf("%s: the person's entry is not first, before the lock: %q", what, got)
		}
		if strings.Contains(l.Said+strings.Join(l.Argv, "\n"), secret) {
			t.Errorf("%s: the secret is in the arguments or the launch's words", what)
		}
		if strings.Contains(strings.Join(l.Argv, "\n"), "GIT_CONFIG_") {
			t.Errorf("%s: arguments that hold part of the entries hide the others: %q", what, l.Argv)
		}
	}
}

func sameTwice(t *testing.T, l Launched) {
	t.Helper()
	args := map[string]string{}
	for i, a := range l.Argv {
		if k, v, ok := strings.Cut(strings.TrimPrefix(a, "shell_environment_policy.set."), "="); ok && strings.HasPrefix(a, "shell_environment_policy.set.") {
			if i == 0 || l.Argv[i-1] != "-c" {
				t.Errorf("%q does not follow -c", a)
			}
			u, err := strconv.Unquote(v)
			if err != nil {
				t.Errorf("%q is not a TOML string: %v", a, err)
			}
			args[k] = u
		}
	}
	n := 0
	for k, v := range l.Env {
		if strings.HasPrefix(k, "GIT_CONFIG_") && k != "GIT_CONFIG_NOSYSTEM" {
			n++
			if args[k] != v {
				t.Errorf("%s is %q in the environment and %q in the arguments", k, v, args[k])
			}
		}
	}
	if n < 3 || n != len(args) {
		t.Errorf("%d variables, %d arguments: %v", n, len(args), args)
	}
}

// TestALaunchFromALockedOne (§3.1): a relaunch adds no second copy, and drops
// what the lock of a remote since removed had added.
func TestALaunchFromALockedOne(t *testing.T) {
	w := NewWorld(t)
	first := w.Refused("first", "coder", "git push origin HEAD:refs/heads/x")
	w.Env = append(gitVars(first), "AGENT_BUS_AGENT=coder")
	second := w.Refused("second", "coder", "git push origin HEAD:refs/heads/x")
	if a, b := first.entries(), second.entries(); !slices.Equal(a, b) {
		t.Errorf("a relaunch gives\n%q\nthe first gave\n%q", b, a)
	}
	other := w.path("forge/other.git")
	w.Git(w.root, "init", "-q", "--bare", other)
	w.Git(w.Repo, "remote", "set-url", "origin", other)
	w.Refused("the new address", "coder", "git push origin HEAD:refs/heads/x")
	w.Works("the old address, no remote now", "coder", "git push -q "+w.Bare+" HEAD:refs/heads/x")
	w.Git(w.Repo, "remote", "remove", "origin")
	w.NoLock("no remote now", w.Works("no remote now", "coder", "true"))
}

// TestAnyEnvironmentAnyRemote (§8): over generated entries and remotes, git
// reads the environment, the entries already there keep their place, every
// address fetched from is unchanged, and each remote is refused or reported.
func TestAnyEnvironmentAnyRemote(t *testing.T) {
	for seed := range int64(16) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t)
			r := rand.New(rand.NewSource(seed))
			w.Git(w.Repo, "remote", "remove", "origin")
			hosts := []string{"https://forge.invalid/", "ssh://git@forge.invalid/", "git@forge.invalid:", "ssh://git@forge.invalid:2222/", w.path("forge") + "/", "file://" + w.path("forge") + "/", "../"}
			names := []string{"own/repo.git", "own/repo", "own/repo-docs.git", "o/r.git", "a/b/c.git", "own/été.git"}
			addr := func() string { return hosts[r.Intn(len(hosts))] + names[r.Intn(len(names))] }
			var remotes []string
			for i := range 1 + r.Intn(3) {
				n := fmt.Sprintf("r%d", i)
				remotes = append(remotes, n)
				w.Git(w.Repo, "remote", "add", n, addr())
				switch r.Intn(4) {
				case 0:
					w.Git(w.Repo, "remote", "set-url", "--push", n, addr())
				case 1:
					w.Git(w.Repo, "remote", "set-url", "--add", n, addr())
				}
			}
			var had []string
			keys := []string{"core.abbrev=12", "alias.x=status", "user.name=a b", "url.https://forge.invalid/.insteadOf=gh:", "http.extraHeader="}
			for i := range r.Intn(4) {
				k, v, _ := strings.Cut(keys[r.Intn(len(keys))], "=")
				had = append(had, k+"="+v)
				w.Env = append(w.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, k), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, v))
			}
			if len(had) > 0 {
				w.Env = append(w.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(had)))
			}
			show := "for r in " + strings.Join(remotes, " ") + "; do git remote get-url --all $r || exit 3; done"
			plain, err := w.command(w.Repo, w.Env, "sh", "-c", show)
			if err != nil {
				t.Fatalf("setup: %v\n%s", err, plain)
			}
			l := w.Works("the fetch addresses", "coder", show+`; echo ==; for r in `+strings.Join(remotes, " ")+`; do echo "$r $(git remote get-url --push --all $r | tr '\n' ' ')"; done`)
			fetch, push, _ := strings.Cut(l.Script, "==\n")
			if fetch != plain {
				t.Errorf("the fetch addresses are\n%s\nwere\n%s", fetch, plain)
			}
			if got := l.entries(); len(got) < len(had) || !slices.Equal(got[:len(had)], had) {
				t.Errorf("the entries are\n%q\nwant first\n%q", got, had)
			}
			said := lockLines(l.Said)
			for _, line := range strings.Split(strings.TrimSpace(push), "\n") {
				f := strings.Fields(line)
				open := slices.ContainsFunc(f[1:], func(a string) bool { return !strings.HasPrefix(a, refusal) })
				told := slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, " "+f[0]+" ") })
				if open != told {
					t.Errorf("remote %s: pushes to %q, and the launch says %q", f[0], f[1:], said)
				}
			}
			if t.Failed() {
				t.Log(w.Git(w.Repo, "config", "--get-regexp", "remote"))
			}
		})
	}
}
